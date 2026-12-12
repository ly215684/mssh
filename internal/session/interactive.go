package session

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	// maxInteractivePerSSH 是单个 SSH 会话最多允许的交互式会话数
	maxInteractivePerSSH = 4
	// maxInteractiveBuffer 是单会话缓冲上限（字符），超出保留尾部
	maxInteractiveBuffer = 512 * 1024
	// interactiveLifetime 是会话最长存活时间，超时自动关闭
	interactiveLifetime = 30 * time.Minute
	// interactiveIdleMS 是判定输出静默的间隔
	interactiveIdle = 300 * time.Millisecond

	defaultInteractiveCols = 120
	defaultInteractiveRows = 40
	defaultInteractiveTerm = "xterm-256color"
)

// interactiveKeySequences 是按键名 → 控制序列。
var interactiveKeySequences = map[string]string{
	"enter":     "\r",
	"tab":       "\t",
	"esc":       "\x1b",
	"backspace": "\x7f",
	"space":     " ",
	"ctrl-c":    "\x03",
	"ctrl-d":    "\x04",
	"ctrl-z":    "\x1a",
	"ctrl-l":    "\x0c",
	"up":        "\x1b[A",
	"down":      "\x1b[B",
	"left":      "\x1b[D",
	"right":     "\x1b[C",
}

// InteractiveKeyNames 返回可用按键名（顺序固定，用于工具 schema 的 enum）。
func InteractiveKeyNames() []string {
	return []string{
		"enter", "tab", "esc", "backspace", "space",
		"ctrl-c", "ctrl-d", "ctrl-z", "ctrl-l",
		"up", "down", "left", "right",
	}
}

// InteractiveStartOptions 是启动交互式会话的选项（零值取默认）。
type InteractiveStartOptions struct {
	Term   string
	Cols   int
	Rows   int
	WaitMs int
	// WaitMsSet 表示 WaitMs 已显式指定（否则按 800 处理）
	WaitMsSet bool
}

// InteractiveResult 是一次交互式会话读取结果。
type InteractiveResult struct {
	ID string `json:"id"`
	// Output delta 为新增纯文本，screen 为当前屏幕快照
	Output    string `json:"output"`
	Running   bool   `json:"running"`
	ExitCode  *int   `json:"exitCode"`
	Truncated bool   `json:"truncated"`
	Mode      string `json:"mode"`
}

// interactiveEntry 是一条交互式命令会话（独立 PTY 通道，不复用终端 shell）。
type interactiveEntry struct {
	id           string
	sshSessionID string
	sess         *ssh.Session
	stdin        io.WriteCloser
	writeMu      sync.Mutex

	mu               sync.Mutex
	screen           *ScreenBuffer
	pending          string
	pendingTruncated bool
	dataSeq          int
	running          bool
	exitCode         *int
	lastDataAt       time.Time
	lifetime         *time.Timer
}

// InteractiveManager 管理交互式命令会话（由 MCP 工具驱动）。
type InteractiveManager struct {
	sessions *Manager
	mu       sync.Mutex
	entries  map[string]*interactiveEntry
}

// NewInteractive 创建交互式会话管理器，并在 SSH 会话断开时自动回收其会话。
func NewInteractive(m *Manager) *InteractiveManager {
	im := &InteractiveManager{sessions: m, entries: make(map[string]*interactiveEntry)}
	m.OnClosed(im.CloseBySSH)
	return im
}

// Start 启动交互式命令，返回会话 id 与初始输出。
func (im *InteractiveManager) Start(sshSessionID, command string, opts InteractiveStartOptions) (InteractiveResult, error) {
	if im.countForSSH(sshSessionID) >= maxInteractivePerSSH {
		return InteractiveResult{}, fmt.Errorf(
			"同一 SSH 会话最多同时运行 %d 个交互式会话，请先关闭不再需要的会话", maxInteractivePerSSH)
	}

	cols := opts.Cols
	if cols <= 0 {
		cols = defaultInteractiveCols
	}
	cols = clampInt(cols, 20, 300)
	rows := opts.Rows
	if rows <= 0 {
		rows = defaultInteractiveRows
	}
	rows = clampInt(rows, 5, 100)
	term := strings.TrimSpace(opts.Term)
	if term == "" {
		term = defaultInteractiveTerm
	}
	waitMs := 800
	if opts.WaitMsSet {
		waitMs = opts.WaitMs
	}
	waitMs = clampInt(waitMs, 0, 15000)

	client, err := im.sessions.Client(sshSessionID)
	if err != nil {
		return InteractiveResult{}, err
	}
	sess, err := client.NewSession()
	if err != nil {
		return InteractiveResult{}, err
	}
	if err := sess.RequestPty(term, rows, cols, ssh.TerminalModes{}); err != nil {
		sess.Close()
		return InteractiveResult{}, err
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		sess.Close()
		return InteractiveResult{}, err
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		sess.Close()
		return InteractiveResult{}, err
	}
	stderr, err := sess.StderrPipe()
	if err != nil {
		sess.Close()
		return InteractiveResult{}, err
	}
	if err := sess.Start(command); err != nil {
		sess.Close()
		return InteractiveResult{}, err
	}

	entry := &interactiveEntry{
		id:           newID(),
		sshSessionID: sshSessionID,
		sess:         sess,
		stdin:        stdin,
		screen:       NewScreenBuffer(cols, rows),
		running:      true,
		lastDataAt:   time.Now(),
	}
	entry.lifetime = time.AfterFunc(interactiveLifetime, func() { im.destroy(entry, true) })

	go entry.pump(stdout)
	go entry.pump(stderr)
	go entry.wait()

	im.mu.Lock()
	im.entries[entry.id] = entry
	im.mu.Unlock()

	entry.collect(waitMs, true)
	return entry.result("delta"), nil
}

// Send 向交互式会话写入文本 / 按键，返回新增输出。
func (im *InteractiveManager) Send(id, text string, keys []string, waitMs int) (InteractiveResult, error) {
	entry := im.get(id)
	if entry == nil {
		return InteractiveResult{}, fmt.Errorf("交互式会话不存在或已关闭：%s", id)
	}
	entry.mu.Lock()
	running := entry.running
	exitCode := entry.exitCode
	entry.mu.Unlock()
	if !running {
		return InteractiveResult{}, fmt.Errorf("交互式会话已结束（退出码 %s），无法继续输入", exitCodeText(exitCode))
	}
	if text == "" && len(keys) == 0 {
		return InteractiveResult{}, errors.New("参数 text 与 keys 至少需要提供一个")
	}
	var extra strings.Builder
	for _, key := range keys {
		seq, ok := interactiveKeySequences[key]
		if !ok {
			return InteractiveResult{}, fmt.Errorf("未知按键：%s，可用按键：%s",
				key, strings.Join(InteractiveKeyNames(), ", "))
		}
		extra.WriteString(seq)
	}
	if err := entry.write(text + extra.String()); err != nil {
		return InteractiveResult{}, fmt.Errorf("写入交互式会话失败：%v", err)
	}

	entry.collect(clampInt(waitMs, 0, 10000), true)
	return entry.result("delta"), nil
}

// Read 读取输出：delta 为自上次读取以来的增量，screen 为当前屏幕快照。
func (im *InteractiveManager) Read(id string, waitMs int, mode string) (InteractiveResult, error) {
	entry := im.get(id)
	if entry == nil {
		return InteractiveResult{}, fmt.Errorf("交互式会话不存在或已关闭：%s", id)
	}
	entry.collect(clampInt(waitMs, 0, 15000), true)
	if mode != "screen" {
		mode = "delta"
	}
	return entry.result(mode), nil
}

// Close 关闭交互式会话，返回关闭前的最终输出。
func (im *InteractiveManager) Close(id string) (InteractiveResult, error) {
	entry := im.get(id)
	if entry == nil {
		return InteractiveResult{}, fmt.Errorf("交互式会话不存在或已关闭：%s", id)
	}
	result := entry.result("delta")
	im.destroy(entry, true)
	time.Sleep(150 * time.Millisecond)
	entry.mu.Lock()
	exitCode := entry.exitCode
	entry.mu.Unlock()
	result.Running = false
	result.ExitCode = exitCode
	return result, nil
}

// CloseBySSH 关闭某个 SSH 会话下的全部交互式会话（SSH 断开时兜底清理）。
func (im *InteractiveManager) CloseBySSH(sshSessionID string) {
	im.mu.Lock()
	entries := make([]*interactiveEntry, 0, len(im.entries))
	for _, e := range im.entries {
		if e.sshSessionID == sshSessionID {
			entries = append(entries, e)
		}
	}
	im.mu.Unlock()
	for _, e := range entries {
		im.destroy(e, true)
	}
}

// CloseAll 关闭全部交互式会话（应用退出时调用）。
func (im *InteractiveManager) CloseAll() {
	im.mu.Lock()
	entries := make([]*interactiveEntry, 0, len(im.entries))
	for _, e := range im.entries {
		entries = append(entries, e)
	}
	im.mu.Unlock()
	for _, e := range entries {
		im.destroy(e, true)
	}
}

func (im *InteractiveManager) get(id string) *interactiveEntry {
	im.mu.Lock()
	defer im.mu.Unlock()
	return im.entries[id]
}

func (im *InteractiveManager) countForSSH(sshSessionID string) int {
	im.mu.Lock()
	defer im.mu.Unlock()
	n := 0
	for _, e := range im.entries {
		if e.sshSessionID == sshSessionID {
			n++
		}
	}
	return n
}

// destroy 关闭并回收会话（同步，不等待输出）。
func (im *InteractiveManager) destroy(entry *interactiveEntry, sendCtrlC bool) {
	im.mu.Lock()
	_, exists := im.entries[entry.id]
	delete(im.entries, entry.id)
	im.mu.Unlock()
	if !exists {
		return
	}
	if entry.lifetime != nil {
		entry.lifetime.Stop()
	}
	entry.mu.Lock()
	running := entry.running
	entry.running = false
	entry.mu.Unlock()
	if sendCtrlC && running {
		_ = entry.write("\x03")
	}
	// 部分服务器不支持 signal 请求，关闭通道即可
	_ = entry.sess.Signal(ssh.SIGTERM)
	_ = entry.sess.Close()
}

// pump 把通道输出（UTF-8 增量解码）追加到缓冲与屏幕。
func (e *interactiveEntry) pump(r io.Reader) {
	d := &decoder{}
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			e.appendOutput(d.Write(buf[:n]))
		}
		if err != nil {
			e.appendOutput(d.End())
			return
		}
	}
}

// wait 等待命令结束并记录退出码。
func (e *interactiveEntry) wait() {
	err := e.sess.Wait()
	code := 0
	var exitErr *ssh.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitStatus()
	}
	e.mu.Lock()
	e.running = false
	e.exitCode = &code
	e.lastDataAt = time.Now()
	e.mu.Unlock()
	if e.lifetime != nil {
		e.lifetime.Stop()
	}
}

func (e *interactiveEntry) write(data string) error {
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	_, err := e.stdin.Write([]byte(data))
	return err
}

func (e *interactiveEntry) appendOutput(chunk string) {
	if chunk == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.dataSeq++
	e.lastDataAt = time.Now()
	e.screen.Feed(chunk)
	e.pending += chunk
	if len(e.pending) > maxInteractiveBuffer {
		e.pending = e.pending[len(e.pending)-maxInteractiveBuffer:]
		e.pendingTruncated = true
	}
}

// collect 等待输出静默：至少收到新数据后静默 interactiveIdle，或到达 waitMs 上限。
func (e *interactiveEntry) collect(waitMs int, requireData bool) {
	if waitMs <= 0 {
		return
	}
	e.mu.Lock()
	startSeq := e.dataSeq
	e.mu.Unlock()
	deadline := time.Now().Add(time.Duration(waitMs) * time.Millisecond)
	for {
		e.mu.Lock()
		gotData := e.dataSeq > startSeq
		idle := time.Since(e.lastDataAt) >= interactiveIdle
		running := e.running
		e.mu.Unlock()
		if !running || !time.Now().Before(deadline) || (idle && (!requireData || gotData)) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// result 读取并（delta 模式）消费缓冲。
func (e *interactiveEntry) result(mode string) InteractiveResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	result := InteractiveResult{
		ID:       e.id,
		Running:  e.running,
		ExitCode: e.exitCode,
		Mode:     mode,
	}
	if mode == "screen" {
		result.Output = e.screen.Snapshot()
		return result
	}
	result.Output = toPlainText(e.pending)
	result.Truncated = e.pendingTruncated
	e.pending = ""
	e.pendingTruncated = false
	return result
}

// exitCodeText 把退出码转成展示文本。
func exitCodeText(code *int) string {
	if code == nil {
		return "未知"
	}
	return fmt.Sprintf("%d", *code)
}

// clampInt 把 v 限制在 [lo, hi]。
func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

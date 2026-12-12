package sftp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	pkgsftp "github.com/pkg/sftp"

	"github.com/ly215684/mssh/internal/events"
	"github.com/ly215684/mssh/internal/model"
)

const (
	// watchdogTimeout 是无进展超时：连接静默断开时 SFTP 请求永远得不到响应
	watchdogTimeout = 30 * time.Second
	// watchdogInterval 是看门狗检查间隔
	watchdogInterval = 5 * time.Second
	// progressInterval 是进度事件最小间隔
	progressInterval = 300 * time.Millisecond
	// defaultConcurrency 是传输并发默认值（部分服务器的 sftp 实现无法承受高并发写）
	defaultConcurrency = 4
	// maxConcurrency 是并发请求数上限
	maxConcurrency = 64
)

// errUserCancelled 标记用户主动取消，状态显示为 cancelled。
var errUserCancelled = errors.New("已取消")

// 冲突处理动作
const (
	actionOverwrite = "overwrite"
	actionRename    = "rename"
	actionSkip      = "skip"
	actionCancel    = "cancel"
)

// transferManager 管理传输任务：每会话串行队列、取消、进度广播与冲突询问。
type transferManager struct {
	svc *Service

	mu      sync.Mutex
	items   map[string]*transferCtl
	queues  map[string]*taskQueue
	pending map[string]chan model.ConflictResult
}

// taskQueue 是每会话的串行任务队列。
type taskQueue struct {
	mu      sync.Mutex
	tasks   []func()
	running bool
}

// transferCtl 是单个传输任务的控制块。
type transferCtl struct {
	sessionID string
	ctx       context.Context
	cancel    context.CancelCauseFunc

	mu        sync.Mutex
	item      model.TransferItem
	lastEmit  time.Time
	lastBytes int64

	lastProgressNs atomic.Int64
	userCancelled  atomic.Bool
	active         atomic.Bool
	finished       atomic.Bool
}

// newTransferManager 创建传输管理器并启动看门狗。
func newTransferManager(s *Service) *transferManager {
	tm := &transferManager{
		svc:     s,
		items:   make(map[string]*transferCtl),
		queues:  make(map[string]*taskQueue),
		pending: make(map[string]chan model.ConflictResult),
	}
	go tm.watchdog()
	return tm
}

// watchdog 定期中止长时间无进展的传输，避免任务永久卡在“传输中”。
func (tm *transferManager) watchdog() {
	ticker := time.NewTicker(watchdogInterval)
	defer ticker.Stop()
	for range ticker.C {
		now := time.Now()
		tm.mu.Lock()
		ctls := make([]*transferCtl, 0, len(tm.items))
		for _, c := range tm.items {
			ctls = append(ctls, c)
		}
		tm.mu.Unlock()
		for _, c := range ctls {
			if !c.active.Load() {
				continue
			}
			last := time.Unix(0, c.lastProgressNs.Load())
			if now.Sub(last) > watchdogTimeout {
				c.cancel(errors.New("传输无响应，连接可能已中断"))
			}
		}
	}
}

// sessionClosed 立即中断该会话的全部传输任务。
func (tm *transferManager) sessionClosed(sessionID string) {
	tm.mu.Lock()
	ctls := make([]*transferCtl, 0, len(tm.items))
	for _, c := range tm.items {
		if c.sessionID == sessionID {
			ctls = append(ctls, c)
		}
	}
	tm.mu.Unlock()
	for _, c := range ctls {
		c.cancel(errors.New("SSH 连接已断开，传输中断"))
	}
}

// enqueue 把任务追加到会话队列，队列空闲时立即启动。
func (tm *transferManager) enqueue(sessionID string, task func()) {
	tm.mu.Lock()
	q := tm.queues[sessionID]
	if q == nil {
		q = &taskQueue{}
		tm.queues[sessionID] = q
	}
	tm.mu.Unlock()

	q.mu.Lock()
	q.tasks = append(q.tasks, task)
	if q.running {
		q.mu.Unlock()
		return
	}
	q.running = true
	q.mu.Unlock()

	go func() {
		for {
			q.mu.Lock()
			if len(q.tasks) == 0 {
				q.running = false
				q.mu.Unlock()
				return
			}
			next := q.tasks[0]
			q.tasks = q.tasks[1:]
			q.mu.Unlock()
			next()
		}
	}()
}

// add 注册任务并立即广播初始状态。
func (tm *transferManager) add(c *transferCtl) {
	tm.mu.Lock()
	tm.items[c.item.ID] = c
	tm.mu.Unlock()
	c.emit()
}

// get 返回任务控制块。
func (tm *transferManager) get(id string) *transferCtl {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return tm.items[id]
}

// remove 注销任务。
func (tm *transferManager) remove(id string) {
	tm.mu.Lock()
	delete(tm.items, id)
	tm.mu.Unlock()
}

// newCtl 创建任务控制块。
func newCtl(sessionID string, item model.TransferItem) *transferCtl {
	ctx, cancel := context.WithCancelCause(context.Background())
	c := &transferCtl{
		sessionID: sessionID,
		ctx:       ctx,
		cancel:    cancel,
		item:      item,
		lastEmit:  time.Now(),
	}
	c.lastProgressNs.Store(time.Now().UnixNano())
	return c
}

// snapshot 返回任务状态副本。
func (c *transferCtl) snapshot() model.TransferItem {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.item
}

// emit 广播当前进度。
func (c *transferCtl) emit() {
	events.TransferProgressEvent.Broadcast(c.snapshot())
}

// touch 标记有进展（看门狗判定用）。
func (c *transferCtl) touch() { c.lastProgressNs.Store(time.Now().UnixNano()) }

// setStatus 更新状态并广播。
func (c *transferCtl) setStatus(status string) {
	if c.finished.Load() {
		return
	}
	c.mu.Lock()
	c.item.Status = status
	c.item.Speed = 0
	item := c.item
	c.mu.Unlock()
	events.TransferProgressEvent.Broadcast(item)
	if status == "cancelled" || status == "error" {
		c.finished.Store(true)
	}
}

// setError 记录失败原因并广播。
func (c *transferCtl) setError(msg string) {
	if c.finished.Load() {
		return
	}
	c.mu.Lock()
	c.item.Status = "error"
	c.item.Speed = 0
	c.item.Error = msg
	item := c.item
	c.mu.Unlock()
	c.finished.Store(true)
	events.TransferProgressEvent.Broadcast(item)
}

// finish 标记完成。
func (c *transferCtl) finish() {
	c.mu.Lock()
	c.item.Transferred = c.item.Size
	c.item.Speed = 0
	c.item.Status = "done"
	item := c.item
	c.mu.Unlock()
	c.finished.Store(true)
	events.TransferProgressEvent.Broadcast(item)
}

// begin 开始传输一个新文件：已完成字节记为 base。
func (c *transferCtl) begin(base int64) {
	c.mu.Lock()
	c.item.Transferred = base
	c.lastBytes = base
	c.lastEmit = time.Now()
	c.mu.Unlock()
}

// setTransferred 直接设置已完成字节（文件传输完成后校准）。
func (c *transferCtl) setTransferred(n int64) {
	if c.finished.Load() {
		return
	}
	c.mu.Lock()
	c.item.Transferred = n
	c.mu.Unlock()
}

// addProgress 累加进度并按 0.3s 节流广播（速度做指数平滑）。
func (c *transferCtl) addProgress(n int64) {
	if n <= 0 || c.finished.Load() {
		return
	}
	c.touch()
	c.mu.Lock()
	c.item.Transferred += n
	now := time.Now()
	elapsed := now.Sub(c.lastEmit)
	if elapsed < progressInterval {
		c.mu.Unlock()
		return
	}
	ms := elapsed.Milliseconds()
	if ms <= 0 {
		ms = 1
	}
	instant := float64(c.item.Transferred-c.lastBytes) * 1000 / float64(ms)
	if c.item.Speed > 0 {
		c.item.Speed = c.item.Speed*0.6 + instant*0.4
	} else {
		c.item.Speed = instant
	}
	c.lastBytes = c.item.Transferred
	c.lastEmit = now
	item := c.item
	c.mu.Unlock()
	events.TransferProgressEvent.Broadcast(item)
}

// askConflict 请求渲染进程弹出同名冲突询问，并等待回复。
func (tm *transferManager) askConflict(target, name, dir string, showCheckbox bool) model.ConflictResult {
	token := newID()
	ch := make(chan model.ConflictResult, 1)
	tm.mu.Lock()
	tm.pending[token] = ch
	tm.mu.Unlock()
	events.SftpConflictRequestEvent.Broadcast(model.ConflictRequest{
		Token:        token,
		Target:       target,
		Name:         name,
		Dir:          dir,
		ShowCheckbox: showCheckbox,
	})
	return <-ch
}

// resolve 回复冲突询问。
func (tm *transferManager) resolve(token string, result model.ConflictResult) {
	tm.mu.Lock()
	ch := tm.pending[token]
	delete(tm.pending, token)
	tm.mu.Unlock()
	if ch != nil {
		ch <- result
	}
}

// ConflictReply 回复同名冲突询问（由绑定层调用）。
func (s *Service) ConflictReply(token string, result model.ConflictResult) {
	s.transfers.resolve(token, result)
}

// CancelTransfer 取消传输任务（等待中立即取消；进行中的中断后续写入）。
func (s *Service) CancelTransfer(id string) bool {
	c := s.transfers.get(id)
	if c == nil {
		return false
	}
	status := c.snapshot().Status
	if status != "pending" && status != "active" {
		return false
	}
	c.userCancelled.Store(true)
	c.cancel(errUserCancelled)
	if status == "pending" {
		c.setStatus("cancelled")
	}
	return true
}

// Upload 上传文件/目录（目录递归），返回传输任务 id 列表。
func (s *Service) Upload(sessionID string, localPaths []string, remoteDir string) ([]string, error) {
	connID, err := s.connID(sessionID)
	if err != nil {
		return nil, err
	}
	c, err := s.client(sessionID)
	if err != nil {
		return nil, err
	}

	// ---------- 同名冲突处理 ----------
	unify := ""
	type planned struct {
		localPath  string
		remoteName string
	}
	plans := make([]planned, 0, len(localPaths))
	for _, lp := range localPaths {
		original := filepath.Base(lp)
		remoteName := original
		if remoteExists(c, joinRemote(remoteDir, original)) {
			action := unify
			if action == "" {
				r := s.transfers.askConflict("remote", original, remoteDir, len(localPaths) > 1)
				if r.Cancel || r.Action == actionCancel {
					return []string{}, nil // 用户取消整个上传
				}
				action = r.Action
				if r.ApplyAll {
					unify = action
				}
			}
			if action == actionSkip {
				continue
			}
			if action == actionRename {
				remoteName, err = uniqueRemoteName(c, remoteDir, original)
				if err != nil {
					return nil, err
				}
			}
		}
		plans = append(plans, planned{localPath: lp, remoteName: remoteName})
	}
	if len(plans) == 0 {
		return []string{}, nil
	}

	ids := make([]string, 0, len(plans))
	for _, p := range plans {
		id := newID()
		ctl := newCtl(sessionID, model.TransferItem{
			ID:           id,
			Direction:    "upload",
			ConnectionID: connID,
			LocalPath:    p.localPath,
			RemotePath:   joinRemote(remoteDir, p.remoteName),
			Name:         p.remoteName,
			Size:         localTotalSize(p.localPath),
			Status:       "pending",
		})
		s.transfers.add(ctl)
		ids = append(ids, id)
	}
	s.transfers.enqueue(sessionID, func() { s.transfers.run(sessionID, ids) })
	return ids, nil
}

// Download 下载文件/目录（目录递归），返回传输任务 id 列表。
func (s *Service) Download(sessionID string, remotePaths []string, localDir string) ([]string, error) {
	connID, err := s.connID(sessionID)
	if err != nil {
		return nil, err
	}
	c, err := s.client(sessionID)
	if err != nil {
		return nil, err
	}

	// ---------- 本地同名冲突处理 ----------
	unify := ""
	type planned struct {
		remotePath string
		localName  string
	}
	plans := make([]planned, 0, len(remotePaths))
	for _, rp := range remotePaths {
		original := basenameRemote(rp)
		localName := original
		if localExists(joinLocal(localDir, original)) {
			action := unify
			if action == "" {
				r := s.transfers.askConflict("local", original, localDir, len(remotePaths) > 1)
				if r.Cancel || r.Action == actionCancel {
					return []string{}, nil // 用户取消整个下载
				}
				action = r.Action
				if r.ApplyAll {
					unify = action
				}
			}
			if action == actionSkip {
				continue
			}
			if action == actionRename {
				localName = uniqueLocalName(localDir, original)
			}
		}
		plans = append(plans, planned{remotePath: rp, localName: localName})
	}
	if len(plans) == 0 {
		return []string{}, nil
	}

	ids := make([]string, 0, len(plans))
	for _, p := range plans {
		id := newID()
		ctl := newCtl(sessionID, model.TransferItem{
			ID:           id,
			Direction:    "download",
			ConnectionID: connID,
			LocalPath:    joinLocal(localDir, p.localName),
			RemotePath:   p.remotePath,
			Name:         p.localName,
			Size:         remoteTotalSize(c, p.remotePath),
			Status:       "pending",
		})
		s.transfers.add(ctl)
		ids = append(ids, id)
	}
	s.transfers.enqueue(sessionID, func() { s.transfers.run(sessionID, ids) })
	return ids, nil
}

// run 串行执行一批任务，单个任务失败不影响后续任务。
func (tm *transferManager) run(sessionID string, ids []string) {
	for _, id := range ids {
		c := tm.get(id)
		if c == nil {
			continue
		}
		if c.userCancelled.Load() {
			if c.snapshot().Status != "cancelled" {
				c.setStatus("cancelled")
			}
			tm.remove(id)
			continue
		}
		tm.runOne(sessionID, c)
		tm.remove(id)
	}
}

// runOne 执行单个任务并归类结果。
//
// 与外层中止信号竞速：连接静默断开时底层 SFTP 请求可能永不返回，
// 这里先结束任务状态，避免队列永久卡住（残留 goroutine 随连接关闭自然退出）。
func (tm *transferManager) runOne(sessionID string, c *transferCtl) {
	done := make(chan error, 1)
	go func() { done <- tm.execute(sessionID, c) }()

	select {
	case err := <-done:
		if err == nil {
			c.finish()
			return
		}
		tm.fail(c, err)
	case <-c.ctx.Done():
		tm.fail(c, ctxErr(c.ctx))
	}
}

// fail 按中止原因归类失败状态。
func (tm *transferManager) fail(c *transferCtl, err error) {
	cause := context.Cause(c.ctx)
	if errors.Is(cause, errUserCancelled) || c.userCancelled.Load() {
		c.setStatus("cancelled")
		return
	}
	msg := err.Error()
	if cause != nil && !errors.Is(cause, context.Canceled) {
		msg = cause.Error()
	}
	c.setError(msg)
}

// execute 按方向执行上传或下载。
func (tm *transferManager) execute(sessionID string, c *transferCtl) error {
	c.active.Store(true)
	defer c.active.Store(false)
	c.touch()

	item := c.snapshot()
	base := int64(0)
	if item.Direction == "upload" {
		return tm.uploadEntry(c, &base, item.LocalPath, item.RemotePath)
	}
	return tm.downloadEntry(c, &base, item.RemotePath, item.LocalPath)
}

// uploadEntry 上传单个条目（目录递归）。
func (tm *transferManager) uploadEntry(c *transferCtl, base *int64, localPath, remotePath string) error {
	if err := c.ctx.Err(); err != nil {
		return ctxErr(c.ctx)
	}
	client, err := tm.svc.client(c.sessionID)
	if err != nil {
		return err
	}
	st, err := os.Stat(localPath)
	if err != nil {
		return err
	}
	if st.IsDir() {
		if err := ensureRemoteDirCtx(c.ctx, client, remotePath); err != nil {
			return err
		}
		children, err := os.ReadDir(localPath)
		if err != nil {
			return err
		}
		for _, child := range children {
			if err := tm.uploadEntry(c, base, filepath.Join(localPath, child.Name()), joinRemote(remotePath, child.Name())); err != nil {
				return err
			}
		}
		return nil
	}

	c.setStatus("active")
	if err := c.ctx.Err(); err != nil {
		return ctxErr(c.ctx)
	}
	c.begin(*base)
	if err := tm.putFile(c, client, localPath, remotePath, st.Size()); err != nil {
		return err
	}
	*base += st.Size()
	c.setTransferred(*base)
	return nil
}

// downloadEntry 下载单个条目（目录递归）。
func (tm *transferManager) downloadEntry(c *transferCtl, base *int64, remotePath, localPath string) error {
	if err := c.ctx.Err(); err != nil {
		return ctxErr(c.ctx)
	}
	client, err := tm.svc.client(c.sessionID)
	if err != nil {
		return err
	}
	st, err := client.Lstat(remotePath)
	if err != nil {
		return err
	}
	if st.IsDir() {
		if err := os.MkdirAll(localPath, 0o755); err != nil {
			return err
		}
		entries, err := client.ReadDirContext(c.ctx, remotePath)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := tm.downloadEntry(c, base, joinRemote(remotePath, e.Name()), joinLocal(localPath, e.Name())); err != nil {
				return err
			}
		}
		return nil
	}

	c.setStatus("active")
	if err := c.ctx.Err(); err != nil {
		return ctxErr(c.ctx)
	}
	c.begin(*base)
	if err := tm.getFile(c, client, remotePath, localPath, st.Size()); err != nil {
		return err
	}
	*base += st.Size()
	c.setTransferred(*base)
	return nil
}

// putFile 管道式上传（并发写 + 断点续传 + 取消 + 限速 + 进度）。
func (tm *transferManager) putFile(c *transferCtl, client *pkgsftp.Client, localPath, remotePath string, size int64) error {
	existing := int64(0)
	if st, err := client.Stat(remotePath); err == nil && st.Size() > 0 {
		existing = st.Size()
	}
	if existing > 0 && existing == size {
		c.addProgress(size)
		return nil
	}
	resume := int64(0)
	if existing > 0 && existing < size {
		resume = existing
	}

	flags := os.O_WRONLY | os.O_CREATE
	if resume == 0 {
		flags |= os.O_TRUNC
	}
	remote, err := client.OpenFile(remotePath, flags)
	if err != nil {
		return err
	}
	defer remote.Close()

	local, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer local.Close()

	if resume > 0 {
		if _, err := remote.Seek(resume, 0); err != nil {
			return err
		}
		if _, err := local.Seek(resume, 0); err != nil {
			return err
		}
		c.addProgress(resume)
	}
	reader := &progressReader{
		r:       local,
		ctx:     c.ctx,
		ctl:     c,
		limiter: tm.svc.newLimiter(),
	}
	_, err = remote.ReadFromWithConcurrency(reader, tm.svc.concurrency())
	if err != nil {
		return err
	}
	if cause := context.Cause(c.ctx); cause != nil {
		return cause
	}
	return nil
}

// getFile 管道式下载（并发读 + 断点续传 + 取消 + 限速 + 进度）。
func (tm *transferManager) getFile(c *transferCtl, client *pkgsftp.Client, remotePath, localPath string, size int64) error {
	existing := int64(0)
	if st, err := os.Stat(localPath); err == nil && st.Size() > 0 {
		existing = st.Size()
	}
	if existing > 0 && existing == size {
		c.addProgress(size)
		return nil
	}
	resume := int64(0)
	if existing > 0 && existing < size {
		resume = existing
	}

	remote, err := client.Open(remotePath)
	if err != nil {
		return err
	}
	defer remote.Close()

	flags := os.O_WRONLY | os.O_CREATE
	if resume == 0 {
		flags |= os.O_TRUNC
	}
	local, err := os.OpenFile(localPath, flags, 0o644)
	if err != nil {
		return err
	}
	defer local.Close()

	if resume > 0 {
		if _, err := remote.Seek(resume, 0); err != nil {
			return err
		}
		if _, err := local.Seek(resume, 0); err != nil {
			return err
		}
		c.addProgress(resume)
	}
	writer := &progressWriter{
		w:       local,
		ctx:     c.ctx,
		ctl:     c,
		limiter: tm.svc.newLimiter(),
	}
	if _, err := remote.WriteTo(writer); err != nil {
		return err
	}
	if cause := context.Cause(c.ctx); cause != nil {
		return cause
	}
	return nil
}

// connID 返回会话对应的连接 id，会话不存在时返回可读错误。
func (s *Service) connID(sessionID string) (string, error) {
	connID := s.sessions.ConnectionID(sessionID)
	if connID == "" {
		return "", errors.New("SSH 会话不存在或已断开")
	}
	return connID, nil
}

// localExists 判断本地路径是否存在。
func localExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// newLimiter 按设置创建单任务限速器（0 表示不限速）。
func (s *Service) newLimiter() *rateLimiter {
	kb := s.sshSettings().TransferSpeedLimitKBps
	if kb <= 0 {
		return nil
	}
	return &rateLimiter{bytesPerMs: float64(kb) * 1024 / 1000}
}

// ctxErr 返回上下文中止原因（保证非 nil）。
func ctxErr(ctx context.Context) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return context.Canceled
}

// rateLimiter 是单任务限速器：按 KB/s 均匀放行数据块。
type rateLimiter struct {
	mu         sync.Mutex
	bytesPerMs float64
	next       time.Time
}

// wait 等待到允许发送 n 字节的时刻。
func (l *rateLimiter) wait(ctx context.Context, n int) error {
	l.mu.Lock()
	now := time.Now()
	start := l.next
	if start.Before(now) {
		start = now
	}
	l.next = start.Add(time.Duration(float64(n) / l.bytesPerMs * float64(time.Millisecond)))
	delay := time.Until(start)
	l.mu.Unlock()
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctxErr(ctx)
	case <-timer.C:
		return nil
	}
}

// progressReader 是带取消、限速与进度的本地读取器。
type progressReader struct {
	r       *os.File
	ctx     context.Context
	ctl     *transferCtl
	limiter *rateLimiter
}

// Read 读取一块数据并上报进度。
func (p *progressReader) Read(b []byte) (int, error) {
	if err := p.ctx.Err(); err != nil {
		return 0, ctxErr(p.ctx)
	}
	n, err := p.r.Read(b)
	if n > 0 {
		if p.limiter != nil {
			if lerr := p.limiter.wait(p.ctx, n); lerr != nil {
				return 0, lerr
			}
		}
		p.ctl.addProgress(int64(n))
	}
	return n, err
}

// progressWriter 是带取消、限速与进度的本地写入器。
type progressWriter struct {
	w       *os.File
	ctx     context.Context
	ctl     *transferCtl
	limiter *rateLimiter
}

// Write 写入一块数据并上报进度。
func (p *progressWriter) Write(b []byte) (int, error) {
	if err := p.ctx.Err(); err != nil {
		return 0, ctxErr(p.ctx)
	}
	if p.limiter != nil {
		if err := p.limiter.wait(p.ctx, len(b)); err != nil {
			return 0, err
		}
	}
	n, err := p.w.Write(b)
	if n > 0 {
		p.ctl.addProgress(int64(n))
	}
	return n, err
}

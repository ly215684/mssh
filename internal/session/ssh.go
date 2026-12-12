package session

import (
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ly215684/mssh/internal/events"
	"github.com/ly215684/mssh/internal/model"
)

const (
	// sshKeepaliveMax 是允许连续丢失的心跳次数，超过即判定断线（短暂网络抖动不轻易断开）
	sshKeepaliveMax = 5
	// 打开 shell 时的初始窗口大小（终端挂载后会立即按实际尺寸 resize）
	defaultCols = 80
	defaultRows = 24
	// outputBufferLimit 是渲染进程接管前的输出缓冲上限（正常只缓冲登录提示，几十毫秒内即被取走）
	outputBufferLimit = 1 << 20
	// reasonKeepaliveTimeout 是心跳超时的可读原因
	reasonKeepaliveTimeout = "心跳超时：连续多次未收到服务器回应（网络不稳定或连接已被静默丢弃）"
	// reasonShellExited 是 shell 正常结束的可读原因
	reasonShellExited = "Shell 会话已结束（服务器端退出）"
)

// sshSession 是一个已建立 shell 的 SSH 会话。
type sshSession struct {
	ID       string
	Cfg      model.Connection
	Settings model.SshSettings
	// info 是连接成功后回传的会话信息（SFTP 编辑历史按主机隔离需要）
	info model.SshSessionInfo

	client *ssh.Client
	sess   *ssh.Session
	stdin  io.WriteCloser

	// 渲染进程的终端组件挂载晚于连接建立，Attach 之前先缓冲输出，避免丢失登录提示
	bufMu    sync.Mutex
	buf      []byte
	attached bool
}

// stream 是一条流式命令（长任务的输出通道）。
type stream struct {
	sess *ssh.Session
}

// Connect 按连接协议建立会话（protocol 缺省为 ssh）。
func (m *Manager) Connect(cfg model.Connection, settings model.SshSettings) (model.SshSessionInfo, error) {
	switch cfg.Protocol {
	case model.ProtocolTelnet:
		return m.connectTelnet(cfg, settings)
	case model.ProtocolVNC:
		return m.connectVNC(cfg, settings)
	default:
		return m.connectSSH(cfg, settings)
	}
}

// connectSSH 建立 SSH 连接并打开交互式 shell，输出经 ssh-data 事件推送。
func (m *Manager) connectSSH(cfg model.Connection, settings model.SshSettings) (model.SshSessionInfo, error) {
	id := newID()
	info := model.SshSessionInfo{
		SessionID: id,
		Host:      cfg.Host,
		Port:      cfg.Port,
		Username:  cfg.Username,
	}

	client, err := dialSSH(cfg, settings, &info)
	if err != nil {
		return model.SshSessionInfo{}, humanizeAuthError(err, cfg)
	}

	sess, err := client.NewSession()
	if err != nil {
		client.Close()
		return model.SshSessionInfo{}, humanizeAuthError(err, cfg)
	}

	// X11 转发：远端 X 客户端经 SSH 通道回连，桥接到本地 X 服务器（VcXsrv/Xming 等）。
	// 本地 X 服务器不可达时每会话只提示一次，避免远程程序重试造成弹窗刷屏。
	if cfg.X11Forwarding {
		fwd := newX11Forwarder(client, settings.X11Display, func() {
			events.SshX11ErrorEvent.Broadcast(events.SshX11Error{
				SessionID: id,
				Target:    x11TargetLabel(settings.X11Display),
			})
		})
		// 认证成功后主动探测一次本地 X 服务器，尽早提示而不是等用户启动 GUI 程序才失败
		fwd.Probe()
		fwd.Start()
		if err := requestX11(sess); err != nil {
			fwd.NotifyError()
		}
	}

	if err := sess.RequestPty("xterm-256color", defaultRows, defaultCols, ssh.TerminalModes{}); err != nil {
		sess.Close()
		client.Close()
		return model.SshSessionInfo{}, humanizeAuthError(err, cfg)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		sess.Close()
		client.Close()
		return model.SshSessionInfo{}, err
	}
	stderr, err := sess.StderrPipe()
	if err != nil {
		sess.Close()
		client.Close()
		return model.SshSessionInfo{}, err
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		sess.Close()
		client.Close()
		return model.SshSessionInfo{}, err
	}
	if err := sess.Shell(); err != nil {
		sess.Close()
		client.Close()
		return model.SshSessionInfo{}, humanizeAuthError(err, cfg)
	}

	s := &sshSession{
		ID:       id,
		Cfg:      cfg,
		Settings: settings,
		info:     info,
		client:   client,
		sess:     sess,
		stdin:    stdin,
	}
	m.add(s)

	go func() {
		d := &decoder{}
		buf := make([]byte, 32<<10)
		for {
			n, err := stdout.Read(buf)
			if n > 0 {
				s.emit(d.Write(buf[:n]))
			}
			if err != nil {
				s.emit(d.End())
				return
			}
		}
	}()
	// PTY 模式下 stderr 与 stdout 是同一终端流，这里只需排空以免阻塞通道
	go io.Copy(io.Discard, stderr)

	m.startKeepalive(s)
	m.watchExit(s)
	return info, nil
}

// dialSSH 完成 TCP 连接与 SSH 握手，同时填充协商算法信息。
func dialSSH(cfg model.Connection, settings model.SshSettings, info *model.SshSessionInfo) (*ssh.Client, error) {
	methods, err := authMethods(cfg)
	if err != nil {
		return nil, err
	}

	timeout := time.Duration(settings.ConnectTimeout) * time.Second
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	// 注意：x/crypto/ssh 不支持 zlib 压缩，设置中的"启用压缩"当前不生效
	clientCfg := &ssh.ClientConfig{
		User:            cfg.Username,
		Auth:            methods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         timeout,
		// 仅借认证回调拿到协商结果（返回 nil 表示继续使用 Auth 列表）
		AuthCallback: func(ctx *ssh.ClientAuthContext) (ssh.AuthMethod, error) {
			info.Cipher = ctx.Algorithms.Read.Cipher
			info.Kex = ctx.Algorithms.KeyExchange
			return nil, nil
		},
	}

	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		conn.Close()
		return nil, err
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, clientCfg)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		conn.Close()
		return nil, err
	}
	return ssh.NewClient(c, chans, reqs), nil
}

// authMethods 按连接配置生成认证方式：密码认证附带 keyboard-interactive 应答，
// 私钥认证附带口令应答（服务器仅开启 keyboard-interactive 时可继续登录）。
func authMethods(cfg model.Connection) ([]ssh.AuthMethod, error) {
	if cfg.AuthType == model.AuthPassword {
		password := cfg.Password
		return []ssh.AuthMethod{
			ssh.Password(password),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = password
				}
				return answers, nil
			}),
		}, nil
	}

	signer, err := loadSigner(cfg)
	if err != nil {
		return nil, err
	}
	passphrase := cfg.KeyPassphrase
	return []ssh.AuthMethod{
		ssh.PublicKeys(signer),
		ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for i := range answers {
				answers[i] = passphrase
			}
			return answers, nil
		}),
	}, nil
}

// loadSigner 解析连接中保存的私钥内容（旧版配置回退到私钥文件路径）。
func loadSigner(cfg model.Connection) (ssh.Signer, error) {
	raw := strings.TrimSpace(cfg.PrivateKey)
	if raw == "" && cfg.PrivateKeyPath != "" {
		data, err := os.ReadFile(cfg.PrivateKeyPath)
		if err != nil {
			return nil, fmt.Errorf("无法读取私钥文件: %v", err)
		}
		raw = string(data)
	}
	if raw == "" {
		return nil, errors.New("未配置私钥：请编辑该连接并重新选择私钥文件")
	}
	if cfg.KeyPassphrase != "" {
		return ssh.ParsePrivateKeyWithPassphrase([]byte(raw), []byte(cfg.KeyPassphrase))
	}
	return ssh.ParsePrivateKey([]byte(raw))
}

// startKeepalive 按设置发送心跳，连续丢失超过阈值即判定断线。
func (m *Manager) startKeepalive(s *sshSession) {
	interval := time.Duration(s.Settings.KeepaliveInterval) * time.Second
	if interval <= 0 {
		return
	}
	go func() {
		failures := 0
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for range ticker.C {
			if m.getSSH(s.ID) == nil {
				return
			}
			if _, _, err := s.client.SendRequest("keepalive@openssh.com", true, nil); err == nil {
				failures = 0
				continue
			}
			failures++
			if failures >= sshKeepaliveMax {
				m.remove(s.ID, reasonKeepaliveTimeout)
				return
			}
		}
	}()
}

// watchExit 等待 shell 通道与传输层结束，并把最先到达的原因透出给渲染进程。
func (m *Manager) watchExit(s *sshSession) {
	connDone := make(chan struct{})
	go func() {
		err := s.client.Wait()
		close(connDone)
		if err != nil {
			m.remove(s.ID, humanizeExitReason(err))
			return
		}
		m.remove(s.ID, "连接已断开")
	}()
	go func() {
		err := s.sess.Wait()
		var exitErr *ssh.ExitError
		var missingStatus *ssh.ExitMissingError
		if err == nil || errors.As(err, &exitErr) || errors.As(err, &missingStatus) {
			// 正常退出或服务器未回传退出状态，均视为 shell 结束
			m.remove(s.ID, reasonShellExited)
			return
		}
		// 通道异常：连接层错误通常更能说明原因，给它一点时间先报
		select {
		case <-connDone:
		case <-time.After(150 * time.Millisecond):
		}
		m.remove(s.ID, humanizeExitReason(err))
	}()
}

// emit 把终端输出推给渲染进程；Attach 之前先缓冲。
func (s *sshSession) emit(text string) {
	if text == "" {
		return
	}
	s.bufMu.Lock()
	if !s.attached {
		// 缓冲上限内保留（正常几十毫秒内即被取走，超限只会出现在异常场景）
		if len(s.buf) < outputBufferLimit {
			s.buf = append(s.buf, text...)
		}
		s.bufMu.Unlock()
		return
	}
	s.bufMu.Unlock()
	events.SshDataEvent.Broadcast(events.SshData{SessionID: s.ID, Data: text})
}

// Attach 开始向渲染进程推送该会话的输出，并返回此前缓冲的内容。
// Telnet/VNC 不缓冲输出（与旧版一致），直接返回空串。
func (m *Manager) Attach(sessionID string) (string, error) {
	s := m.getSSH(sessionID)
	if s == nil {
		if m.get(sessionID) != nil {
			return "", nil
		}
		return "", errors.New("SSH session not found")
	}
	s.bufMu.Lock()
	defer s.bufMu.Unlock()
	s.attached = true
	early := string(s.buf)
	s.buf = nil
	return early, nil
}

// Write 向会话写入键盘输入。
func (m *Manager) Write(sessionID, data string) {
	if s := m.get(sessionID); s != nil {
		s.write(data)
	}
}

// Resize 调整远端终端尺寸（SSH 为 PTY 窗口，Telnet 为 NAWS 上报）。
func (m *Manager) Resize(sessionID string, cols, rows int) {
	if s := m.get(sessionID); s != nil {
		s.resize(cols, rows)
	}
}

// Disconnect 主动断开会话。
func (m *Manager) Disconnect(sessionID string) { m.disconnect(sessionID) }

// client 返回会话的 SSH 客户端（供 SFTP 复用同一连接）。
func (m *Manager) client(sessionID string) (*ssh.Client, error) {
	s := m.getSSH(sessionID)
	if s == nil {
		return nil, errors.New("SSH session not found")
	}
	return s.client, nil
}

// 以实现 terminal 接口，供 Manager 按 sessionId 统一路由。

func (s *sshSession) id() string { return s.ID }

func (s *sshSession) write(data string) {
	_, _ = s.stdin.Write([]byte(data))
}

func (s *sshSession) resize(cols, rows int) {
	_ = s.sess.WindowChange(rows, cols)
}

func (s *sshSession) shutdown() {
	s.client.Close()
}

// execOutput 执行命令并返回 stdout（非交互模式，忽略退出码）。
func (m *Manager) execOutput(sessionID, command string) (string, error) {
	client, err := m.client(sessionID)
	if err != nil {
		return "", err
	}
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()

	out, err := sess.Output(command)
	if err != nil {
		var exitErr *ssh.ExitError
		if !errors.As(err, &exitErr) {
			return "", err
		}
	}
	return string(out), nil
}

// Exec 执行一次性命令，返回 stdout / stderr / 退出码。
func (m *Manager) Exec(sessionID, command string) (model.ExecResult, error) {
	result := model.ExecResult{}
	client, err := m.client(sessionID)
	if err != nil {
		return result, err
	}
	sess, err := client.NewSession()
	if err != nil {
		return result, err
	}
	defer sess.Close()

	stdout, err := sess.StdoutPipe()
	if err != nil {
		return result, err
	}
	stderr, err := sess.StderrPipe()
	if err != nil {
		return result, err
	}
	if err := sess.Start(command); err != nil {
		return result, err
	}

	var out, errOut strings.Builder
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		out.WriteString(readAll(stdout))
	}()
	go func() {
		defer wg.Done()
		errOut.WriteString(readAll(stderr))
	}()
	wg.Wait()

	err = sess.Wait()
	var exitErr *ssh.ExitError
	if errors.As(err, &exitErr) {
		result.Code = exitErr.ExitStatus()
	}
	result.Stdout = out.String()
	result.Stderr = errOut.String()
	return result, nil
}

// ExecStream 启动流式命令并返回 streamId，输出经 ssh-stream-* 事件推送。
func (m *Manager) ExecStream(sessionID, command string) (string, error) {
	client, err := m.client(sessionID)
	if err != nil {
		return "", err
	}
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		sess.Close()
		return "", err
	}
	stderr, err := sess.StderrPipe()
	if err != nil {
		sess.Close()
		return "", err
	}
	if err := sess.Start(command); err != nil {
		sess.Close()
		return "", err
	}

	streamID := newID()
	m.mu.Lock()
	m.streams[streamID] = &stream{sess: sess}
	m.mu.Unlock()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		pumpStream(streamID, stdout, "stdout")
	}()
	go func() {
		defer wg.Done()
		pumpStream(streamID, stderr, "stderr")
	}()
	go func() {
		err := sess.Wait()
		// 先等输出排空，保证 close 事件在全部数据之后到达
		wg.Wait()
		m.mu.Lock()
		delete(m.streams, streamID)
		m.mu.Unlock()
		code := 0
		var exitErr *ssh.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitStatus()
		}
		events.SshStreamCloseEvent.Broadcast(events.SshStreamClose{StreamID: streamID, Code: code})
	}()
	return streamID, nil
}

// StreamKill 终止流式命令（关闭通道，远端进程收到 SIGHUP）。
func (m *Manager) StreamKill(streamID string) {
	m.mu.Lock()
	st := m.streams[streamID]
	delete(m.streams, streamID)
	m.mu.Unlock()
	if st == nil {
		return
	}
	// 部分服务器不支持 signal 请求，直接关闭通道即可
	_ = st.sess.Signal(ssh.SIGTERM)
	_ = st.sess.Close()
}

// Stats 获取远程服务器资源占用：两次采样 /proc/stat 算实时 CPU，同时取内存与磁盘。
func (m *Manager) Stats(sessionID string) (model.SysStats, error) {
	output, err := m.execOutput(sessionID,
		"head -1 /proc/stat; sleep 1; head -1 /proc/stat; "+
			"grep -E '^(MemTotal|MemAvailable):' /proc/meminfo; "+
			"df -B1 / | tail -1")
	if err != nil {
		return model.SysStats{}, err
	}

	lines := make([]string, 0, 8)
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) < 2 {
		return model.SysStats{}, errors.New("无法解析服务器资源信息")
	}

	busy1, total1 := parseCPULine(lines[0])
	busy2, total2 := parseCPULine(lines[1])
	cpu := 0.0
	if total2 != total1 {
		cpu = math.Min(100, (busy2-busy1)/(total2-total1)*100)
	}

	memTotal := 0.0
	memAvailable := 0.0
	for _, line := range lines[2:] {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		kb, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			memTotal = kb
		case "MemAvailable:":
			memAvailable = kb
		}
	}
	memUsedKB := math.Max(0, memTotal-memAvailable)
	mem := 0.0
	if memTotal > 0 {
		mem = memUsedKB / memTotal * 100
	}

	// df 输出在命令末尾，取最后一行即可
	disk := 0.0
	diskTotal := 0.0
	diskUsed := 0.0
	if fields := strings.Fields(lines[len(lines)-1]); len(fields) >= 3 {
		diskTotal, _ = strconv.ParseFloat(fields[1], 64)
		diskUsed, _ = strconv.ParseFloat(fields[2], 64)
		if diskTotal > 0 {
			disk = diskUsed / diskTotal * 100
		}
	}

	return model.SysStats{
		CPU:       math.Round(cpu),
		Mem:       math.Round(mem),
		MemUsed:   math.Round(memUsedKB / 1024),
		MemTotal:  math.Round(memTotal / 1024),
		Disk:      math.Round(disk),
		DiskUsed:  math.Round(diskUsed/1024/1024/1024*10) / 10,
		DiskTotal: math.Round(diskTotal/1024/1024/1024*10) / 10,
	}, nil
}

// parseCPULine 解析 /proc/stat 的 cpu 行，返回 [busy, total]。
func parseCPULine(line string) (float64, float64) {
	fields := strings.Fields(line)
	if len(fields) < 5 {
		return 0, 0
	}
	values := make([]float64, 0, 8)
	for _, f := range fields[1:] {
		v, err := strconv.ParseFloat(f, 64)
		if err != nil {
			v = 0
		}
		values = append(values, v)
	}
	for len(values) < 8 {
		values = append(values, 0)
	}
	idle := values[3] + values[4]
	total := values[0] + values[1] + values[2] + values[3] + values[4] + values[5] + values[6] + values[7]
	return total - idle, total
}

// readAll 读取管道全部内容（按 UTF-8 边界增量解码）。
func readAll(r io.Reader) string {
	d := &decoder{}
	buf := make([]byte, 32<<10)
	var out strings.Builder
	for {
		n, err := r.Read(buf)
		if n > 0 {
			out.WriteString(d.Write(buf[:n]))
		}
		if err != nil {
			out.WriteString(d.End())
			return out.String()
		}
	}
}

// pumpStream 把流式命令输出广播给渲染进程。
func pumpStream(streamID string, r io.Reader, kind string) {
	d := &decoder{}
	buf := make([]byte, 32<<10)
	emit := func(text string) {
		if text == "" {
			return
		}
		events.SshStreamDataEvent.Broadcast(events.SshStreamData{
			StreamID: streamID,
			Data:     text,
			Kind:     kind,
		})
	}
	for {
		n, err := r.Read(buf)
		if n > 0 {
			emit(d.Write(buf[:n]))
		}
		if err != nil {
			emit(d.End())
			return
		}
	}
}

// humanizeAuthError 把晦涩的 SSH 错误转换为可操作的提示。
func humanizeAuthError(err error, cfg model.Connection) error {
	msg := err.Error()
	addr := fmt.Sprintf("%s@%s:%d", cfg.Username, cfg.Host, cfg.Port)

	switch {
	case strings.Contains(msg, "unable to authenticate"),
		strings.Contains(msg, "no supported methods remain"):
		if cfg.AuthType == model.AuthPassword {
			return fmt.Errorf("认证失败：服务器拒绝了登录。\n"+
				"请检查用户名与密码是否正确；若服务器已禁用密码登录（PasswordAuthentication no），请改用私钥认证。\n\n%s", addr)
		}
		return fmt.Errorf("认证失败：私钥被服务器拒绝。\n"+
			"请确认：1) 公钥已添加到服务器 ~/.ssh/authorized_keys；2) 私钥为 OpenSSH/PEM 格式（不支持 PuTTY 的 .ppk）；3) 私钥口令正确。\n\n%s", addr)

	case isKeyParseError(msg):
		return fmt.Errorf("无法解析私钥文件。\n"+
			"仅支持 OpenSSH/PEM 格式（PuTTY 的 .ppk 需先用 PuTTYgen 转换为 OpenSSH 格式）；若私钥已加密，请填写正确的私钥口令。\n\n"+
			"详细信息: %s", msg)

	// 连接层错误：给出中文原因，比 Go 原始错误更易读
	case strings.Contains(msg, "connection refused"), strings.Contains(msg, "actively refused"):
		return errors.New("连接被拒绝：服务器端口未开放")
	case strings.Contains(msg, "no route to host"), strings.Contains(msg, "unreachable"):
		return errors.New("网络不可达")
	case strings.Contains(msg, "i/o timeout"), strings.Contains(msg, "timed out"),
		strings.Contains(msg, "did not properly respond"):
		return errors.New("连接超时：服务器长时间无响应")
	}
	return err
}

// isKeyParseError 判断错误是否由私钥解析失败导致。
func isKeyParseError(msg string) bool {
	for _, s := range []string{
		"no key found",
		"this private key is passphrase protected",
		"incorrect passphrase",
		"cannot decode encrypted private keys",
		"unsupported key type",
		"failed to parse private key",
	} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// humanizeExitReason 把连接层断开错误转成用户可读的原因。
func humanizeExitReason(err error) string {
	if err == nil {
		return "连接已断开"
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "connection reset"):
		return "连接被重置：服务器或中间网络设备中断了 TCP 连接（若传输文件时反复出现，请在设置中把\"传输并发数\"调低至 1 后重试）"
	case strings.Contains(msg, "i/o timeout"), strings.Contains(msg, "connection timed out"),
		strings.Contains(msg, "did not properly respond"):
		return "网络超时：数据无法到达服务器"
	case strings.Contains(msg, "no route to host"), strings.Contains(msg, "unreachable"):
		return "网络不可达"
	case strings.Contains(msg, "connection refused"), strings.Contains(msg, "actively refused"):
		return "连接被拒绝：服务器端口未开放"
	case errors.Is(err, io.EOF), strings.Contains(msg, "EOF"):
		return "连接已断开"
	}
	return msg
}

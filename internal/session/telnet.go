package session

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ly215684/mssh/internal/events"
	"github.com/ly215684/mssh/internal/model"
)

/* ---------------- Telnet 协议常量（RFC 854） ---------------- */

const (
	iac  = 255
	dont = 254
	do   = 253
	wont = 252
	will = 251
	sb   = 250
	se   = 240

	// 选项：回显 / 抑制前进信号 / 终端类型 / 窗口大小
	optEcho  = 1
	optSGA   = 3
	optTTYPE = 24
	optNAWS  = 31

	// TTYPE 子协商命令
	ttypeIs   = 0
	ttypeSend = 1

	telnetTerminalType = "xterm-256color"
)

// telnetSession 是一个已连通的 Telnet 会话（会话 API 与 SSH 对称，
// 终端输出复用 ssh-data / ssh-exit 事件通道，渲染层无需区分协议）。
type telnetSession struct {
	ID   string
	Cfg  model.Connection
	conn net.Conn

	// writeMu 串行化所有出站写（用户输入、协商应答、NAWS 上报）
	writeMu sync.Mutex

	mu           sync.Mutex
	cols         int
	rows         int
	nawsAccepted bool

	autoLogin *autoLogin
}

// connectTelnet 建立 Telnet 连接：TCP 连通即视为成功（登录由终端交互或自动登录完成）。
func (m *Manager) connectTelnet(cfg model.Connection, settings model.SshSettings) (model.SshSessionInfo, error) {
	timeout := time.Duration(settings.ConnectTimeout) * time.Second
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		if isTimeoutError(err) {
			return model.SshSessionInfo{}, errors.New(timeoutMessage(cfg, settings.ConnectTimeout))
		}
		return model.SshSessionInfo{}, errors.New(humanizeDialReason(err, "Telnet"))
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
		if settings.KeepaliveInterval > 0 {
			_ = tcp.SetKeepAlive(true)
			_ = tcp.SetKeepAlivePeriod(time.Duration(settings.KeepaliveInterval) * time.Second)
		}
	}

	s := &telnetSession{ID: newID(), Cfg: cfg, conn: conn, cols: 80, rows: 24}
	// 自动登录仅在配置了凭据时启用
	if cfg.Username != "" || cfg.Password != "" {
		s.autoLogin = newAutoLogin(cfg.Username, cfg.Password, s.writeText)
	}
	m.add(s)
	go s.readLoop(m)

	return model.SshSessionInfo{
		SessionID: s.ID,
		Host:      cfg.Host,
		Port:      cfg.Port,
		Username:  cfg.Username,
	}, nil
}

// readLoop 解析入站数据：IAC 协商自动应答，其余作为终端输出推送。
func (s *telnetSession) readLoop(m *Manager) {
	parser := newTelnetParser(s.rawWrite, func() {
		s.mu.Lock()
		s.nawsAccepted = true
		cols, rows := s.cols, s.rows
		s.mu.Unlock()
		s.sendNaws(cols, rows)
	})
	var d decoder
	buf := make([]byte, 32<<10)
	for {
		n, err := s.conn.Read(buf)
		if n > 0 {
			var out bytes.Buffer
			parser.feed(buf[:n], &out)
			if text := d.Write(out.Bytes()); text != "" {
				if s.autoLogin != nil {
					s.autoLogin.feed(text)
				}
				events.SshDataEvent.Broadcast(events.SshData{SessionID: s.ID, Data: text})
			}
		}
		if err != nil {
			if s.autoLogin != nil {
				s.autoLogin.stop()
			}
			m.remove(s.ID, humanizeDialReason(err, "Telnet"))
			return
		}
	}
}

// write 向服务器发送键盘输入：CR 规范化为 CR LF，0xFF 转义。
func (s *telnetSession) write(data string) {
	s.writeText(data)
}

func (s *telnetSession) id() string { return s.ID }

// writeText 与 write 相同（自动登录也走这里）。
func (s *telnetSession) writeText(text string) {
	buf := []byte(normalizeCR(text))
	if bytes.IndexByte(buf, iac) >= 0 {
		escaped := make([]byte, 0, len(buf)*2)
		for _, b := range buf {
			escaped = append(escaped, b)
			if b == iac {
				escaped = append(escaped, iac)
			}
		}
		buf = escaped
	}
	s.rawWrite(buf)
}

// resize 记录新尺寸，NAWS 协商成功后立即上报服务器。
func (s *telnetSession) resize(cols, rows int) {
	s.mu.Lock()
	s.cols = cols
	s.rows = rows
	accepted := s.nawsAccepted
	s.mu.Unlock()
	if accepted {
		s.sendNaws(cols, rows)
	}
}

// shutdown 主动断开（发送 FIN）。
func (s *telnetSession) shutdown() {
	_ = s.conn.Close()
}

// rawWrite 串行写字节到 TCP 连接。
func (s *telnetSession) rawWrite(buf []byte) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, _ = s.conn.Write(buf)
}

// sendNaws 上报窗口尺寸（0xFF 需转义）。
func (s *telnetSession) sendNaws(cols, rows int) {
	buf := []byte{iac, sb, optNAWS}
	for _, v := range []byte{byte(cols >> 8), byte(cols), byte(rows >> 8), byte(rows)} {
		buf = append(buf, v)
		if v == iac {
			buf = append(buf, iac)
		}
	}
	buf = append(buf, iac, se)
	s.rawWrite(buf)
}

// telnetParser 是入站 IAC 解析器：剥离协商序列并自动应答，产出纯终端数据。
// 支持的选项：ECHO / SGA（接受服务端 WILL），TTYPE / NAWS（接受服务端 DO），
// 其余一律拒绝；子协商仅应答 TTYPE SEND。
type telnetParser struct {
	write  func([]byte)
	onNaws func()
	// 已应答的服务端选项（避免重复应答）
	agreedWill map[byte]bool
	agreedDo   map[byte]bool
	// pending 是跨包未解析完的残留（IAC 序列被 TCP 分片截断）
	pending []byte
}

func newTelnetParser(write func([]byte), onNaws func()) *telnetParser {
	return &telnetParser{
		write:      write,
		onNaws:     onNaws,
		agreedWill: make(map[byte]bool),
		agreedDo:   make(map[byte]bool),
	}
}

// feed 喂入一段 TCP 数据，把非协商字节写入 out。
func (p *telnetParser) feed(chunk []byte, out *bytes.Buffer) {
	buf := chunk
	if len(p.pending) > 0 {
		buf = append(p.pending, chunk...)
		p.pending = nil
	}
	start, i := 0, 0
	for i < len(buf) {
		if buf[i] != iac {
			i++
			continue
		}
		// 找到 IAC：先把之前的数据段收进 out
		if i > start {
			out.Write(buf[start:i])
		}
		if i+1 >= len(buf) {
			// IAC 是包尾，留到下一包处理
			p.pending = append(p.pending, buf[i:]...)
			return
		}
		cmd := buf[i+1]
		if cmd == iac {
			// IAC IAC → 字面 0xFF
			out.WriteByte(iac)
			i += 2
			start = i
			continue
		}
		if cmd == will || cmd == wont || cmd == do || cmd == dont {
			if i+2 >= len(buf) {
				p.pending = append(p.pending, buf[i:]...)
				return
			}
			p.negotiate(cmd, buf[i+2])
			i += 3
			start = i
			continue
		}
		if cmd == sb {
			// 子协商：找到 IAC SE 结束
			end := -1
			for j := i + 2; j+1 < len(buf); j++ {
				if buf[j] == iac && buf[j+1] == se {
					end = j
					break
				}
			}
			if end == -1 {
				// 子协商未收完，整体留到下一包
				p.pending = append(p.pending, buf[i:]...)
				return
			}
			p.sub(buf[i+2 : end])
			i = end + 2
			start = i
			continue
		}
		// 其他双字节命令（NOP/GA 等）：直接跳过
		i += 2
		start = i
	}
	if len(p.pending) == 0 && start < len(buf) {
		out.Write(buf[start:])
	}
}

func (p *telnetParser) negotiate(cmd, opt byte) {
	switch cmd {
	case will:
		// 服务端回显 / 抑制 GA：接受；其余拒绝
		if opt == optEcho || opt == optSGA {
			if !p.agreedWill[opt] {
				p.agreedWill[opt] = true
				p.write([]byte{iac, do, opt})
			}
		} else {
			p.write([]byte{iac, dont, opt})
		}
	case wont:
		delete(p.agreedWill, opt)
	case do:
		// 终端类型 / 窗口大小：接受；其余拒绝
		if opt == optTTYPE || opt == optNAWS {
			if !p.agreedDo[opt] {
				p.agreedDo[opt] = true
				p.write([]byte{iac, will, opt})
				if opt == optNAWS {
					p.onNaws()
				}
			}
		} else {
			p.write([]byte{iac, wont, opt})
		}
	case dont:
		delete(p.agreedDo, opt)
	}
}

// sub 处理子协商：仅应答 TTYPE SEND，其余忽略。
func (p *telnetParser) sub(payload []byte) {
	if len(payload) >= 2 && payload[0] == optTTYPE && payload[1] == ttypeSend {
		buf := []byte{iac, sb, optTTYPE, ttypeIs}
		buf = append(buf, telnetTerminalType...)
		buf = append(buf, iac, se)
		p.write(buf)
	}
}

// autoLogin 的提示匹配（仅在行尾匹配，避免误响应登录后的命令输出）。
var (
	autoLoginUserRe = regexp.MustCompile(`(?i)(?:login|username)\s*[:：]?\s*$`)
	autoLoginPassRe = regexp.MustCompile(`(?i)pass(?:word|code)?\s*[:：]?\s*$`)
)

// autoLogin 是自动登录状态机：配置了 username/password 时，监听登录阶段输出，
// 尾部匹配 login:/username: 提示则发送用户名，匹配 password: 提示则发送密码。
// 各只应答一次，应答完毕或超时后停止监听（避免误响应登录后的 passwd/su 提示）。
type autoLogin struct {
	mu       sync.Mutex
	username string
	password string
	send     func(string)
	tail     string
	needUser bool
	needPass bool
	stopped  bool
	timer    *time.Timer
}

func newAutoLogin(username, password string, send func(string)) *autoLogin {
	a := &autoLogin{
		username: username,
		password: password,
		send:     send,
		needUser: username != "",
		needPass: password != "",
	}
	// 最多监听 60 秒；未出现提示则停止（正常交互登录）
	a.timer = time.AfterFunc(60*time.Second, a.stop)
	return a
}

func (a *autoLogin) feed(text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped || (!a.needUser && !a.needPass) {
		return
	}
	a.tail += text
	if len(a.tail) > 300 {
		a.tail = a.tail[len(a.tail)-300:]
	}
	if a.needUser && autoLoginUserRe.MatchString(a.tail) {
		a.needUser = false
		a.tail = ""
		a.send(a.username + "\r")
		return
	}
	if a.needPass && autoLoginPassRe.MatchString(a.tail) {
		a.needPass = false
		a.tail = ""
		a.send(a.password + "\r")
	}
}

func (a *autoLogin) stop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.needUser = false
	a.needPass = false
	a.stopped = true
	a.timer.Stop()
}

// normalizeCR 把裸 CR（后面不是 LF）规范化为 CR LF（Telnet 行结束约定）。
func normalizeCR(text string) string {
	if !strings.ContainsRune(text, '\r') {
		return text
	}
	var b strings.Builder
	b.Grow(len(text) + 8)
	for i := 0; i < len(text); i++ {
		if text[i] == '\r' && (i+1 >= len(text) || text[i+1] != '\n') {
			b.WriteString("\r\n")
			continue
		}
		b.WriteByte(text[i])
	}
	return b.String()
}

// isTimeoutError 判断错误是否为连接超时。
func isTimeoutError(err error) bool {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "i/o timeout") || strings.Contains(msg, "timed out")
}

// timeoutMessage 生成连接阶段超时的可读提示（与旧版一致）。
func timeoutMessage(cfg model.Connection, seconds int) string {
	return fmt.Sprintf("连接超时：%s:%d 在 %ds 内无响应", cfg.Host, cfg.Port, seconds)
}

// humanizeDialReason 把 TCP 层错误转成用户可读的断开原因，proto 为协议名（Telnet / VNC）。
func humanizeDialReason(err error, proto string) string {
	if err == nil || errors.Is(err, io.EOF) {
		return "连接已断开"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "connection reset"):
		return "连接被重置：对端或中间网络设备中断了 TCP 连接"
	case strings.Contains(msg, "i/o timeout"), strings.Contains(msg, "timed out"),
		strings.Contains(msg, "did not properly respond"):
		return "网络超时：数据无法到达服务器"
	case strings.Contains(msg, "no route to host"), strings.Contains(msg, "unreachable"):
		return "网络不可达"
	case strings.Contains(msg, "connection refused"), strings.Contains(msg, "actively refused"):
		return "连接被拒绝：目标主机未开放 " + proto + " 端口"
	}
	return err.Error()
}

package session

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/ly215684/mssh/internal/model"
)

// vncWSReadLimit 与旧版 WS 服务的 maxPayload 一致（noVNC 剪贴板/大帧需要）。
const vncWSReadLimit = 64 << 20

// vncSession 是一个 VNC 桥接会话：noVNC 只能连 WebSocket，无法直连 VNC 的裸 TCP，
// 因此为每个会话在 127.0.0.1 起一个随机端口的 WS→TCP 桥。
// RFB 握手/认证/编码全部由渲染进程的 noVNC 完成，本服务只做字节透传。
type vncSession struct {
	ID  string
	Cfg model.Connection
	// conn 是到 VNC 服务器的裸 TCP 连接
	conn     net.Conn
	listener net.Listener
	server   *http.Server

	mu     sync.Mutex
	ws     *websocket.Conn
	closed bool
}

// connectVNC 先直连 VNC 服务器 TCP（尽早暴露连接被拒绝等错误），
// 再起本地 WS 桥并把 wsUrl 交给渲染进程的 noVNC。
func (m *Manager) connectVNC(cfg model.Connection, settings model.SshSettings) (model.SshSessionInfo, error) {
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
		return model.SshSessionInfo{}, errors.New(humanizeDialReason(err, "VNC"))
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
		if settings.KeepaliveInterval > 0 {
			_ = tcp.SetKeepAlive(true)
			_ = tcp.SetKeepAlivePeriod(time.Duration(settings.KeepaliveInterval) * time.Second)
		}
	}

	// 每会话一个 WS 服务，仅绑定回环地址 + 随机端口
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = conn.Close()
		return model.SshSessionInfo{}, fmt.Errorf("WS 桥启动失败：%v", err)
	}

	s := &vncSession{ID: newID(), Cfg: cfg, conn: conn, listener: listener}
	s.server = &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.serveWS(m, w, r)
		}),
	}
	m.add(s)
	go func() {
		if err := s.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.remove(s.ID, "WS 桥接通道异常")
		}
	}()

	port := listener.Addr().(*net.TCPAddr).Port
	return model.SshSessionInfo{
		SessionID: s.ID,
		Host:      cfg.Host,
		Port:      cfg.Port,
		WSURL:     fmt.Sprintf("ws://127.0.0.1:%d", port),
	}, nil
}

// serveWS 接受 noVNC 的 WS 连接并在 WS 与 VNC TCP 之间双向透传字节。
func (s *vncSession) serveWS(m *Manager, w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	busy := s.ws != nil || s.closed
	s.mu.Unlock()
	// 仅接受一个客户端（noVNC）；重复接入直接拒绝
	if busy {
		http.Error(w, "busy", http.StatusConflict)
		return
	}

	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	c.SetReadLimit(vncWSReadLimit)
	s.mu.Lock()
	if s.closed || s.ws != nil {
		s.mu.Unlock()
		c.CloseNow()
		return
	}
	s.ws = c
	s.mu.Unlock()

	// TCP → WS：先起读循环再让渲染进程发数据，避免 RFB 版本串丢失
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 32<<10)
		for {
			n, rerr := s.conn.Read(buf)
			if n > 0 {
				if werr := c.Write(context.Background(), websocket.MessageBinary, buf[:n]); werr != nil {
					return
				}
			}
			if rerr != nil {
				m.remove(s.ID, humanizeDialReason(rerr, "VNC"))
				return
			}
		}
	}()

	// WS → TCP：noVNC 的输入与认证数据
	for {
		_, data, rerr := c.Read(r.Context())
		if rerr != nil {
			if websocket.CloseStatus(rerr) < 0 {
				m.remove(s.ID, "WS 桥接通道异常")
			} else {
				m.remove(s.ID, "渲染端已断开")
			}
			break
		}
		if _, werr := s.conn.Write(data); werr != nil {
			m.remove(s.ID, humanizeDialReason(werr, "VNC"))
			break
		}
	}
	c.CloseNow()
	<-done
}

func (s *vncSession) id() string { return s.ID }

// write/resize 由 noVNC 经 WS 直接送入 TCP，这里无需处理。
func (s *vncSession) write(string) {}

func (s *vncSession) resize(int, int) {}

// shutdown 关闭 WS 桥与 VNC 连接（幂等）。
func (s *vncSession) shutdown() {
	s.mu.Lock()
	s.closed = true
	ws := s.ws
	s.ws = nil
	s.mu.Unlock()

	if ws != nil {
		ws.CloseNow()
	}
	if s.server != nil {
		_ = s.server.Close()
	}
	_ = s.conn.Close()
}

// Package session 管理终端会话（SSH）与流式命令的生命周期。
package session

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"

	"golang.org/x/crypto/ssh"

	"github.com/ly215684/mssh/internal/events"
	"github.com/ly215684/mssh/internal/model"
)

// terminal 是终端类会话（SSH / Telnet / VNC）的公共操作，
// 渲染进程按 sessionId 路由时无需区分协议。
type terminal interface {
	id() string
	write(data string)
	resize(cols, rows int)
	// shutdown 主动断开并释放资源（不广播退出事件）
	shutdown()
}

// Manager 是会话注册表：渲染进程按 sessionId 路由写入、调整大小与断开。
type Manager struct {
	mu       sync.Mutex
	sessions map[string]terminal
	streams  map[string]*stream
	// closeHooks 在会话关闭时触发（供 SFTP 传输等依赖方清理）
	closeHooks []func(sessionID string)
}

// NewManager 创建会话管理器。
func NewManager() *Manager {
	return &Manager{
		sessions: make(map[string]terminal),
		streams:  make(map[string]*stream),
	}
}

// OnClosed 注册会话关闭回调（断开、出错与通道关闭时触发）。
func (m *Manager) OnClosed(hook func(sessionID string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closeHooks = append(m.closeHooks, hook)
}

// get 返回任意协议的会话，不存在时返回 nil。
func (m *Manager) get(id string) terminal {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[id]
}

// getSSH 返回 SSH 会话，不存在或不是 SSH 会话（telnet/vnc）时返回 nil。
func (m *Manager) getSSH(id string) *sshSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, _ := m.sessions[id].(*sshSession)
	return s
}

// add 注册会话。
func (m *Manager) add(s terminal) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[s.id()] = s
}

// remove 注销会话并广播退出事件；重复调用无副作用（先到的原因优先）。
func (m *Manager) remove(id string, reason string) {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	delete(m.sessions, id)
	hooks := append([]func(string){}, m.closeHooks...)
	m.mu.Unlock()

	for _, h := range hooks {
		h(id)
	}
	events.SshExitEvent.Broadcast(events.SshExit{SessionID: id, Reason: reason})
	// 关闭传输层（已达 EOF 时无副作用）
	s.shutdown()
}

// disconnect 主动断开：注销会话并关闭连接，不广播退出事件。
func (m *Manager) disconnect(id string) {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	delete(m.sessions, id)
	hooks := append([]func(string){}, m.closeHooks...)
	m.mu.Unlock()

	for _, h := range hooks {
		h(id)
	}
	s.shutdown()
}

// DisconnectAll 断开所有会话（应用退出时调用），服务器端立即回收。
func (m *Manager) DisconnectAll() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.sessions))
	for id := range m.sessions {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.disconnect(id)
	}
}

// Client 返回会话的 SSH 客户端（供 SFTP 复用同一连接）。
func (m *Manager) Client(sessionID string) (*ssh.Client, error) {
	return m.client(sessionID)
}

// Info 返回会话信息（主机、端口、用户名等）。
func (m *Manager) Info(sessionID string) (model.SshSessionInfo, error) {
	s := m.getSSH(sessionID)
	if s == nil {
		return model.SshSessionInfo{}, errors.New("SSH 会话不存在或已断开")
	}
	return s.info, nil
}

// ConnectionID 返回会话对应的连接 id，会话不存在时返回空串。
func (m *Manager) ConnectionID(sessionID string) string {
	if s := m.getSSH(sessionID); s != nil {
		return s.Cfg.ID
	}
	return ""
}

// newID 生成随机会话/流标识（16 字节随机数的十六进制，替代 Node 的 randomUUID）。
func newID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

package api

import (
	"github.com/ly215684/mssh/internal/model"
	"github.com/ly215684/mssh/internal/session"
)

// SshService 提供 SSH 会话、一次性命令、流式命令与资源统计。
type SshService struct {
	sessions *session.Manager
}

// Connect 建立会话（按 connection.protocol 分发 ssh/telnet/vnc），返回会话信息。
func (s *SshService) Connect(cfg model.Connection, settings model.SshSettings) (model.SshSessionInfo, error) {
	return s.sessions.Connect(cfg, settings)
}

// Attach 开始推送该会话的终端输出，并返回此前缓冲的内容（终端组件挂载前产生的输出）。
func (s *SshService) Attach(sessionID string) (string, error) {
	return s.sessions.Attach(sessionID)
}

// Write 向会话写入键盘输入。
func (s *SshService) Write(sessionID, data string) {
	s.sessions.Write(sessionID, data)
}

// Resize 调整远端 PTY 尺寸。
func (s *SshService) Resize(sessionID string, cols, rows int) {
	s.sessions.Resize(sessionID, cols, rows)
}

// Disconnect 断开会话。
func (s *SshService) Disconnect(sessionID string) {
	s.sessions.Disconnect(sessionID)
}

// Stats 返回远程服务器 CPU/内存/磁盘占用（阻塞约 1.5 秒）。
func (s *SshService) Stats(sessionID string) (model.SysStats, error) {
	return s.sessions.Stats(sessionID)
}

// Exec 执行一次性命令，返回 stdout/stderr/退出码。
func (s *SshService) Exec(sessionID, command string) (model.ExecResult, error) {
	return s.sessions.Exec(sessionID, command)
}

// ExecStream 启动流式命令并返回 streamId。
func (s *SshService) ExecStream(sessionID, command string) (string, error) {
	return s.sessions.ExecStream(sessionID, command)
}

// StreamKill 终止流式命令。
func (s *SshService) StreamKill(streamID string) {
	s.sessions.StreamKill(streamID)
}

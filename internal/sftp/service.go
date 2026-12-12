// Package sftp 实现远程文件浏览、文本编辑、传输队列与打包传输。
package sftp

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	pkgsftp "github.com/pkg/sftp"

	"github.com/ly215684/mssh/internal/edithistory"
	"github.com/ly215684/mssh/internal/localfs"
	"github.com/ly215684/mssh/internal/model"
	"github.com/ly215684/mssh/internal/session"
)

// Service 提供 SFTP 能力：SFTP 子系统按会话懒加载并缓存，会话关闭时释放。
type Service struct {
	sessions  *session.Manager
	settings  func() model.AppSettings
	history   *edithistory.Store
	transfers *transferManager

	mu      sync.Mutex
	clients map[string]*pkgsftp.Client
}

// New 创建 SFTP 服务，settings 用于读取最新设置（并发、限速、编辑器上限），
// historyRoot 为编辑历史根目录。
func New(sessions *session.Manager, settings func() model.AppSettings, historyRoot string) *Service {
	s := &Service{
		sessions: sessions,
		settings: settings,
		history:  edithistory.New(historyRoot),
		clients:  make(map[string]*pkgsftp.Client),
	}
	s.transfers = newTransferManager(s)
	sessions.OnClosed(func(sessionID string) {
		s.forgetClient(sessionID)
		s.transfers.sessionClosed(sessionID)
	})
	return s
}

// client 返回（并缓存）会话的 SFTP 子系统。
func (s *Service) client(sessionID string) (*pkgsftp.Client, error) {
	s.mu.Lock()
	if c, ok := s.clients[sessionID]; ok {
		s.mu.Unlock()
		return c, nil
	}
	s.mu.Unlock()

	conn, err := s.sessions.Client(sessionID)
	if err != nil {
		return nil, errors.New("SSH 会话不存在或已断开")
	}
	c, err := pkgsftp.NewClient(conn)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.clients[sessionID]; ok {
		_ = c.Close()
		return old, nil
	}
	s.clients[sessionID] = c
	return c, nil
}

// forgetClient 释放会话缓存的 SFTP 子系统（连接已断开时可能阻塞在关闭请求上）。
func (s *Service) forgetClient(sessionID string) {
	s.mu.Lock()
	c := s.clients[sessionID]
	delete(s.clients, sessionID)
	s.mu.Unlock()
	if c != nil {
		go func() { _ = c.Close() }()
	}
}

// settingsOr 返回当前设置，未注入时使用默认值。
func (s *Service) settingsOr() model.AppSettings {
	if s.settings == nil {
		return model.DefaultSettings()
	}
	return s.settings()
}

// sshSettings 返回 SSH 设置。
func (s *Service) sshSettings() model.SshSettings { return s.settingsOr().SSH }

// editorMaxBytes 返回编辑器允许的最大文件大小（字节）。
func (s *Service) editorMaxBytes() int64 {
	mb := s.settingsOr().Terminal.EditorMaxSizeMB
	if mb < 1 {
		mb = 1
	}
	if mb > 1024 {
		mb = 1024
	}
	return int64(mb) * 1024 * 1024
}

// concurrency 返回传输并发请求数。
func (s *Service) concurrency() int {
	n := s.sshSettings().TransferConcurrency
	if n < 1 {
		return defaultConcurrency
	}
	if n > maxConcurrency {
		return maxConcurrency
	}
	return n
}

// newID 生成随机标识（16 字节随机数的十六进制）。
func newID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// timeNowMillis 返回当前毫秒时间戳。
func timeNowMillis() int64 { return time.Now().UnixMilli() }

// joinLocal 拼接本地路径。
func joinLocal(dir, name string) string { return filepath.Join(dir, name) }

// joinRemote 拼接远程路径（POSIX）。
func joinRemote(dir, name string) string {
	return strings.TrimRight(dir, "/") + "/" + name
}

// basenameRemote 返回远程路径的最后一段。
func basenameRemote(p string) string {
	clean := strings.TrimRight(p, "/")
	if i := strings.LastIndex(clean, "/"); i >= 0 {
		return clean[i+1:]
	}
	return clean
}

// remoteDirname 返回远程路径的父目录。
func remoteDirname(p string) string {
	clean := strings.TrimRight(p, "/")
	i := strings.LastIndex(clean, "/")
	if i <= 0 {
		return "/"
	}
	return clean[:i]
}

// sq 是 POSIX 单引号转义（远程命令参数）。
func sq(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// sortEntries 按目录优先、名称次序排序。
func sortEntries(infos []model.FileInfo) {
	localfs.SortEntries(infos)
}

// localTotalSize 递归计算本地路径总大小。
func localTotalSize(p string) int64 {
	var total int64
	_ = filepath.Walk(p, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// remoteTotalSize 递归计算远程路径总大小。
func remoteTotalSize(c *pkgsftp.Client, p string) int64 {
	st, err := c.Lstat(p)
	if err != nil {
		return 0
	}
	if !st.IsDir() {
		return st.Size()
	}
	entries, err := c.ReadDir(p)
	if err != nil {
		return 0
	}
	var total int64
	for _, e := range entries {
		total += remoteTotalSize(c, joinRemote(p, e.Name()))
	}
	return total
}

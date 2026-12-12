// Package api 是绑定到前端的服务层：方法名经 `mygo generate` 变成渲染层的小驼峰调用，
// 一处对应一个原 Electron IPC 通道，错误文案与旧版保持一致。
package api

import (
	"path/filepath"

	"github.com/ly215684/mssh/internal/ai"
	"github.com/ly215684/mssh/internal/session"
	"github.com/ly215684/mssh/internal/sftp"
	"github.com/ly215684/mssh/internal/store"
)

// API 聚合所有绑定服务。
type API struct {
	App    *AppService
	Config *ConfigService
	Local  *LocalService
	Ssh    *SshService
	Sftp   *SftpService
	Ai     *AiService
	Sync   *SyncService
	Update *UpdateService

	store       *store.Store
	sessions    *session.Manager
	interactive *session.InteractiveManager
}

// New 创建 API，st 为配置存储。
func New(st *store.Store) *API {
	sessions := session.NewManager()
	interactive := session.NewInteractive(sessions)
	sftpSvc := sftp.New(sessions, st.Settings, filepath.Join(st.Dir(), "edit-history"))
	return &API{
		App:         &AppService{},
		Config:      &ConfigService{store: st},
		Local:       &LocalService{},
		Ssh:         &SshService{sessions: sessions},
		Sftp:        &SftpService{svc: sftpSvc},
		Ai:          &AiService{svc: ai.New(sessions, sftpSvc, interactive, st.Settings)},
		Sync:        &SyncService{store: st},
		Update:      &UpdateService{},
		store:       st,
		sessions:    sessions,
		interactive: interactive,
	}
}

// Close 释放资源（应用退出时调用）：断开会话，让服务器端立即回收。
func (a *API) Close() {
	a.interactive.CloseAll()
	a.sessions.DisconnectAll()
}

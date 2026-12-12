package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/ly215684/mssh/internal/model"
	"github.com/ly215684/mssh/internal/store"
	syncer "github.com/ly215684/mssh/internal/sync"
)

// SyncService 提供配置同步：本地加密文件与 WebDAV。
type SyncService struct {
	store *store.Store
}

// ExportFile 导出加密备份文件，取消时 canceled=true。
func (s *SyncService) ExportFile(ctx context.Context, password, scope string) (model.SyncFileResult, error) {
	if err := syncer.RequirePassword(password); err != nil {
		return model.SyncFileResult{}, err
	}
	data := s.store.BuildSyncData(scope)
	envelope, err := syncer.Encrypt(data, password)
	if err != nil {
		return model.SyncFileResult{}, err
	}

	connectionsOnly := scope == "connections"
	title := "导出配置备份"
	prefix := "mssh-sync"
	if connectionsOnly {
		title = "导出连接列表备份"
		prefix = "mssh-conns"
	}
	documents, err := mygo.App.Path(mygo.PathDocuments)
	if err != nil || documents == "" {
		documents, _ = mygo.App.Path(mygo.PathHome)
	}
	target, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:      mygo.CallerWindow(ctx),
		Title:       title,
		DefaultPath: filepath.Join(documents, fmt.Sprintf("%s-%s.mssh", prefix, dateStamp())),
		Filters: []mygo.FileFilter{
			{Name: "mssh 配置备份", Extensions: []string{"mssh"}},
			{Name: "所有文件", Extensions: []string{"*"}},
		},
	})
	if err != nil {
		return model.SyncFileResult{}, err
	}
	if target == "" {
		return model.SyncFileResult{Canceled: true}, nil
	}
	if !strings.HasSuffix(target, ".mssh") {
		target += ".mssh"
	}

	raw, err := json.Marshal(envelope)
	if err != nil {
		return model.SyncFileResult{}, err
	}
	if err := os.WriteFile(target, raw, 0o644); err != nil {
		return model.SyncFileResult{}, err
	}
	return model.SyncFileResult{
		Canceled:    false,
		Path:        target,
		Connections: len(data.Connections),
		Groups:      len(data.Groups),
	}, nil
}

// ImportFile 从备份文件导入并按连接 ID 合并，取消时返回 nil。
func (s *SyncService) ImportFile(ctx context.Context, password string) (*model.AllConfig, error) {
	if err := syncer.RequirePassword(password); err != nil {
		return nil, err
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: mygo.CallerWindow(ctx),
		Title:  "导入配置备份",
		Filters: []mygo.FileFilter{
			{Name: "mssh 配置备份", Extensions: []string{"mssh"}},
			{Name: "所有文件", Extensions: []string{"*"}},
		},
	})
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, nil
	}

	raw, err := os.ReadFile(paths[0])
	if err != nil {
		return nil, fmt.Errorf("读取文件失败：%v", err)
	}
	_, plain, err := syncer.Decrypt(string(raw), password)
	if err != nil {
		return nil, err
	}
	if _, err := s.store.ApplySync(plain); err != nil {
		return nil, err
	}
	s.rememberPassword(password)
	all := s.store.GetAll()
	return &all, nil
}

// TestWebdav 测试 WebDAV 连通性。
func (s *SyncService) TestWebdav(webdav model.WebDavSettings) model.WebDavTestResult {
	return syncer.TestWebDav(webdav)
}

// UploadWebdav 加密并上传配置到 WebDAV。
func (s *SyncService) UploadWebdav(password string, webdav model.WebDavSettings, scope string) (model.SyncUploadResult, error) {
	return syncer.Upload(password, webdav, scope, s.store.BuildSyncData(scope))
}

// DownloadWebdav 从 WebDAV 下载并合并配置。
func (s *SyncService) DownloadWebdav(password string, webdav model.WebDavSettings, scope string) (*model.AllConfig, error) {
	_, plain, err := syncer.Download(password, webdav, scope)
	if err != nil {
		return nil, err
	}
	if _, err := s.store.ApplySync(plain); err != nil {
		return nil, err
	}
	s.rememberPassword(password)
	all := s.store.GetAll()
	return &all, nil
}

// rememberPassword 在本机尚未设置同步口令时，成功后自动记住本次输入的口令。
func (s *SyncService) rememberPassword(password string) {
	current := s.store.Settings()
	if strings.TrimSpace(current.Sync.Password) != "" {
		return
	}
	current.Sync.Password = password
	if err := s.store.SaveSettings(current); err != nil {
		// 记住口令失败不影响导入结果
		return
	}
}

// dateStamp 返回用于默认文件名的日期（YYYY-MM-DD）。
func dateStamp() string {
	now := time.Now()
	return fmt.Sprintf("%04d-%02d-%02d", now.Year(), int(now.Month()), now.Day())
}

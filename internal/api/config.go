package api

import (
	"github.com/ly215684/mssh/internal/model"
	"github.com/ly215684/mssh/internal/store"
)

// ConfigService 提供配置、连接、分组与布局的读写。
type ConfigService struct {
	store *store.Store
}

// Get 返回完整配置（敏感字段为明文）。
func (s *ConfigService) Get() model.AllConfig { return s.store.GetAll() }

// SaveSettings 保存设置。
func (s *ConfigService) SaveSettings(settings model.AppSettings) error {
	return s.store.SaveSettings(settings)
}

// SaveConnection 新增或更新连接。
func (s *ConfigService) SaveConnection(conn model.Connection) error {
	return s.store.SaveConnection(conn)
}

// DeleteConnection 删除连接。
func (s *ConfigService) DeleteConnection(id string) error {
	return s.store.DeleteConnection(id)
}

// SaveGroup 新增或更新分组。
func (s *ConfigService) SaveGroup(group model.ConnGroup) error {
	return s.store.SaveGroup(group)
}

// DeleteGroup 删除分组（组内连接移至未分组）。
func (s *ConfigService) DeleteGroup(id string) error {
	return s.store.DeleteGroup(id)
}

// SaveLayout 保存布局（会话恢复）。
func (s *ConfigService) SaveLayout(layout model.LayoutState) error {
	return s.store.SaveLayout(layout)
}

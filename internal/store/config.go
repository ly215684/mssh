// Package store 负责 ~/.ssh-hub 下的配置读写、凭据加解密与同步数据合并。
package store

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ly215684/mssh/internal/model"
)

const (
	configFileName = "config.json"
	layoutFileName = "layout.json"
)

// StoredConfig 是 config.json 的结构（凭据字段为密文）。
type StoredConfig struct {
	Settings    model.AppSettings  `json:"settings"`
	Connections []model.Connection `json:"connections"`
	Groups      []model.ConnGroup  `json:"groups"`
}

// Store 提供配置的并发安全读写。
type Store struct {
	mu      sync.Mutex
	dir     string
	boxOnce sync.Once
	box     *cipherBox
}

// New 创建 Store，dir 为数据目录（通常为 ~/.ssh-hub）。
// 目录与主密钥在首次读写时惰性初始化，避免 `mygo generate` 阶段触碰系统凭据库。
func New(dir string) *Store {
	return &Store{dir: dir}
}

// cipher 返回凭据加解密器（首次调用时读取/创建主密钥）。
func (s *Store) cipher() *cipherBox {
	s.boxOnce.Do(func() { s.box = newCipherBox(s.dir) })
	return s.box
}

// Dir 返回数据目录。
func (s *Store) Dir() string { return s.dir }

// configPath 返回 config.json 路径。
func (s *Store) configPath() string { return filepath.Join(s.dir, configFileName) }

// layoutPath 返回 layout.json 路径。
func (s *Store) layoutPath() string { return filepath.Join(s.dir, layoutFileName) }

// readLocked 读取配置并还原明文，调用方需持有锁。
// 第二个返回值表示是否解密了旧格式凭据（需要立刻以新格式重写）。
func (s *Store) readLocked() (StoredConfig, bool) {
	cfg := StoredConfig{Settings: model.DefaultSettings()}
	if raw, err := os.ReadFile(s.configPath()); err == nil {
		// 预填默认值后再解码，缺失字段自动保留默认值
		if err := json.Unmarshal(raw, &cfg); err != nil {
			log.Printf("解析 config.json 失败，使用默认配置：%v", err)
			cfg = StoredConfig{Settings: model.DefaultSettings()}
		}
	}
	cfg.Settings.Toolbar = model.NormalizeToolbar(&cfg.Settings.Toolbar)
	cfg.Settings.Terminal.Highlight = model.NormalizeHighlight(cfg.Settings.Terminal.Highlight)
	migrated := s.decryptLocked(&cfg)
	return cfg, migrated
}

// decryptLocked 还原敏感字段并返回是否存在旧格式迁移。
func (s *Store) decryptLocked(cfg *StoredConfig) bool {
	migrated := false
	restore := func(v *string) {
		if strings.HasPrefix(*v, "enc:") {
			plain := s.cipher().decrypt(*v)
			if plain != "" {
				migrated = true
			}
			*v = plain
			return
		}
		*v = s.cipher().decrypt(*v)
	}
	restore(&cfg.Settings.AI.APIKey)
	restore(&cfg.Settings.Sync.Password)
	restore(&cfg.Settings.Sync.WebDav.Password)
	for i := range cfg.Connections {
		c := &cfg.Connections[i]
		restore(&c.Password)
		restore(&c.KeyPassphrase)
		restore(&c.PrivateKey)
	}
	return migrated
}

// writeLocked 加密敏感字段并落盘，调用方需持有锁。
func (s *Store) writeLocked(cfg StoredConfig) error {
	stored := StoredConfig{
		Settings:    cfg.Settings,
		Connections: make([]model.Connection, len(cfg.Connections)),
		Groups:      cfg.Groups,
	}
	stored.Settings.AI.APIKey = s.cipher().encrypt(cfg.Settings.AI.APIKey)
	stored.Settings.Sync.Password = s.cipher().encrypt(cfg.Settings.Sync.Password)
	stored.Settings.Sync.WebDav.Password = s.cipher().encrypt(cfg.Settings.Sync.WebDav.Password)
	for i, c := range cfg.Connections {
		c.Password = s.cipher().encrypt(c.Password)
		c.KeyPassphrase = s.cipher().encrypt(c.KeyPassphrase)
		c.PrivateKey = s.cipher().encrypt(c.PrivateKey)
		stored.Connections[i] = c
	}
	raw, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(s.configPath(), raw, 0o644)
}

// readLayout 读取 layout.json，不存在时返回 nil。
func (s *Store) readLayout() *model.LayoutState {
	raw, err := os.ReadFile(s.layoutPath())
	if err != nil {
		return nil
	}
	var layout model.LayoutState
	if err := json.Unmarshal(raw, &layout); err != nil {
		return nil
	}
	return &layout
}

// GetAll 返回完整配置（敏感字段为明文）。
func (s *Store) GetAll() model.AllConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, migrated := s.readLocked()
	if migrated {
		// 旧 enc: 凭据解密成功，立刻以 k1: 重写，避免每次启动重复尝试
		if err := s.writeLocked(cfg); err != nil {
			log.Printf("迁移旧凭据失败：%v", err)
		}
	}
	return model.AllConfig{
		Settings:    cfg.Settings,
		Connections: cfg.Connections,
		Groups:      cfg.Groups,
		Layout:      s.readLayout(),
		DataDir:     s.dir,
	}
}

// Settings 仅返回设置（供主进程内部服务使用，如 AI 读取最新 Key）。
func (s *Store) Settings() model.AppSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, _ := s.readLocked()
	return cfg.Settings
}

// SaveSettings 保存设置。
func (s *Store) SaveSettings(settings model.AppSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, _ := s.readLocked()
	cfg.Settings = settings
	return s.writeLocked(cfg)
}

// SaveConnection 按 id 新增或覆盖连接。
func (s *Store) SaveConnection(conn model.Connection) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, _ := s.readLocked()
	// 私钥内容已保存时不再保存文件路径
	if conn.PrivateKey != "" {
		conn.PrivateKeyPath = ""
	}
	if idx := indexConnection(cfg.Connections, conn.ID); idx >= 0 {
		cfg.Connections[idx] = conn
	} else {
		cfg.Connections = append(cfg.Connections, conn)
	}
	return s.writeLocked(cfg)
}

// DeleteConnection 删除连接。
func (s *Store) DeleteConnection(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, _ := s.readLocked()
	kept := cfg.Connections[:0]
	for _, c := range cfg.Connections {
		if c.ID != id {
			kept = append(kept, c)
		}
	}
	cfg.Connections = kept
	return s.writeLocked(cfg)
}

// SaveGroup 按 id 新增或覆盖分组。
func (s *Store) SaveGroup(group model.ConnGroup) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, _ := s.readLocked()
	idx := -1
	for i, g := range cfg.Groups {
		if g.ID == group.ID {
			idx = i
			break
		}
	}
	if idx >= 0 {
		cfg.Groups[idx] = group
	} else {
		cfg.Groups = append(cfg.Groups, group)
	}
	return s.writeLocked(cfg)
}

// DeleteGroup 删除分组，组内连接移至未分组。
func (s *Store) DeleteGroup(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, _ := s.readLocked()
	kept := cfg.Groups[:0]
	for _, g := range cfg.Groups {
		if g.ID != id {
			kept = append(kept, g)
		}
	}
	cfg.Groups = kept
	for i := range cfg.Connections {
		if cfg.Connections[i].GroupID != nil && *cfg.Connections[i].GroupID == id {
			cfg.Connections[i].GroupID = nil
		}
	}
	return s.writeLocked(cfg)
}

// SaveLayout 保存布局。
func (s *Store) SaveLayout(layout model.LayoutState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := json.Marshal(layout)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(s.layoutPath(), raw, 0o644)
}

// indexConnection 返回连接在切片中的下标，不存在返回 -1。
func indexConnection(list []model.Connection, id string) int {
	for i, c := range list {
		if c.ID == id {
			return i
		}
	}
	return -1
}

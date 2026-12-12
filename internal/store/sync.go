package store

import (
	"bytes"
	"encoding/json"
	"os"

	"github.com/ly215684/mssh/internal/model"
)

// BuildSyncData 收集用于导入/导出的明文配置（含连接密码与 AI Key，不含本机同步凭据）。
func (s *Store) BuildSyncData(scope string) model.SyncData {
	all := s.GetAll()
	// 仅连接列表：只带连接与分组，不带设置 / 布局 / AI Key
	if scope == "connections" {
		return model.SyncData{
			Scope:       "connections",
			Connections: all.Connections,
			Groups:      all.Groups,
		}
	}
	settings := all.Settings
	// 本机同步凭据不随载荷外传
	settings.Sync = model.SyncSettings{WebDav: model.DefaultSettings().Sync.WebDav}
	return model.SyncData{
		Scope:       "all",
		Settings:    &settings,
		Connections: all.Connections,
		Groups:      all.Groups,
		Layout:      all.Layout,
	}
}

// ApplySync 将解密后的同步载荷按 ID 合并到本地并落盘，返回合并后的完整配置。
// raw 为原始明文 JSON，以保留"字段缺失 = 沿用本地默认值"的合并语义。
func (s *Store) ApplySync(raw []byte) (model.AllConfig, error) {
	var payload struct {
		Scope       string             `json:"scope"`
		Settings    json.RawMessage    `json:"settings"`
		Connections []model.Connection `json:"connections"`
		Groups      []model.ConnGroup  `json:"groups"`
		Layout      json.RawMessage    `json:"layout"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return model.AllConfig{}, err
	}
	connectionsOnly := payload.Scope == "connections"

	s.mu.Lock()
	local, _ := s.readLocked()

	// 设置：逐节合并（同步源优先），本机同步凭据保持不变；
	// 仅连接列表的备份不包含设置，直接沿用本机设置
	settings := local.Settings
	if !connectionsOnly && len(payload.Settings) > 0 {
		merged, err := mergeImportedSettings(local.Settings, payload.Settings)
		if err != nil {
			s.mu.Unlock()
			return model.AllConfig{}, err
		}
		settings = merged
	}

	// 分组：按 id 覆盖合并，本地独有保留
	groups := local.Groups
	for _, g := range payload.Groups {
		idx := -1
		for i, cur := range groups {
			if cur.ID == g.ID {
				idx = i
				break
			}
		}
		if idx >= 0 {
			groups[idx] = g
		} else {
			groups = append(groups, g)
		}
	}

	// 连接：按 id 覆盖合并，本地独有保留；敏感字段由 writeLocked 重新加密
	connections := local.Connections
	for _, c := range payload.Connections {
		// 私钥内容已保存时不再保存文件路径
		if c.PrivateKey != "" {
			c.PrivateKeyPath = ""
		}
		idx := indexConnection(connections, c.ID)
		if idx >= 0 {
			connections[idx] = c
		} else {
			connections = append(connections, c)
		}
	}

	if err := s.writeLocked(StoredConfig{
		Settings:    settings,
		Connections: connections,
		Groups:      groups,
	}); err != nil {
		s.mu.Unlock()
		return model.AllConfig{}, err
	}
	// 布局仅覆盖落盘，由下次启动的会话恢复读取，不打断当前会话
	if !connectionsOnly && len(payload.Layout) > 0 && !bytes.Equal(bytes.TrimSpace(payload.Layout), []byte("null")) {
		if err := os.MkdirAll(s.dir, 0o755); err == nil {
			_ = os.WriteFile(s.layoutPath(), payload.Layout, 0o644)
		}
	}
	s.mu.Unlock()

	return s.GetAll(), nil
}

// mergeImportedSettings 把导入的设置深合并到默认值上（缺失字段保留默认值），
// 本机同步凭据不做覆盖。
func mergeImportedSettings(local model.AppSettings, raw json.RawMessage) (model.AppSettings, error) {
	baseRaw, err := json.Marshal(model.DefaultSettings())
	if err != nil {
		return local, err
	}
	merged := make(map[string]any)
	if err := json.Unmarshal(baseRaw, &merged); err != nil {
		return local, err
	}
	var imported map[string]any
	if err := json.Unmarshal(raw, &imported); err != nil {
		return local, err
	}
	deepMerge(merged, imported)

	out, err := json.Marshal(merged)
	if err != nil {
		return local, err
	}
	var settings model.AppSettings
	if err := json.Unmarshal(out, &settings); err != nil {
		return local, err
	}
	// 本机同步口令/WebDAV 凭据始终保留
	settings.Sync = local.Sync
	settings.Toolbar = model.NormalizeToolbar(&settings.Toolbar)
	return settings, nil
}

// deepMerge 递归合并 map（src 优先，数组整体覆盖）。
func deepMerge(dst, src map[string]any) {
	for k, v := range src {
		if srcMap, ok := v.(map[string]any); ok {
			if dstMap, ok := dst[k].(map[string]any); ok {
				deepMerge(dstMap, srcMap)
				continue
			}
		}
		dst[k] = v
	}
}

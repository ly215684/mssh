// Package edithistory 保存远程文件保存前的历史版本（仅本机存储，不参与同步）。
package edithistory

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/ly215684/mssh/internal/model"
)

const (
	// maxVersions 是每个远程路径最多保留的版本数
	maxVersions = 30
	// metaFileName 是版本索引文件名
	metaFileName = "meta.json"
)

// entryIDPattern 校验版本 id，避免读取时路径穿越
var entryIDPattern = regexp.MustCompile(`^[0-9]{13}-[0-9a-f]{8}$`)

// storedEntry 是索引中的版本条目（含内容摘要，用于跳过重复快照）。
type storedEntry struct {
	ID      string `json:"id"`
	SavedAt int64  `json:"savedAt"`
	Size    int64  `json:"size"`
	Sha256  string `json:"sha256"`
}

// meta 是某个远程路径的版本索引。
type meta struct {
	Version  int           `json:"version"`
	Host     string        `json:"host"`
	Port     int           `json:"port"`
	Username string        `json:"username"`
	Path     string        `json:"path"`
	Entries  []storedEntry `json:"entries"`
}

// Store 管理历史版本目录。
type Store struct {
	root string
}

// New 创建 Store，root 为历史版本根目录（~/.ssh-hub/edit-history）。
func New(root string) *Store {
	return &Store{root: root}
}

// nowMillis 返回当前毫秒时间戳。
func nowMillis() int64 { return time.Now().UnixMilli() }

// hash 返回字符串 sha256 的前 n 个十六进制字符。
func hash(value string, n int) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])[:n]
}

// serverKey 是主机标识：同一服务器的不同连接共享历史。
func serverKey(info model.SshSessionInfo) string {
	return hash(fmt.Sprintf("%s@%s:%d", info.Username, info.Host, info.Port), 16)
}

// fileDir 返回远程绝对路径对应的历史目录。
func (s *Store) fileDir(info model.SshSessionInfo, remotePath string) string {
	return filepath.Join(s.root, serverKey(info), hash(remotePath, 20))
}

// readMeta 读取版本索引，缺失或损坏时返回 nil。
func readMeta(dir string) *meta {
	raw, err := os.ReadFile(filepath.Join(dir, metaFileName))
	if err != nil {
		return nil
	}
	var m meta
	if err := json.Unmarshal(raw, &m); err != nil || m.Version != 1 || m.Entries == nil {
		return nil
	}
	return &m
}

// writeMeta 写入版本索引。
func writeMeta(dir string, m *meta) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, metaFileName), raw, 0o644)
}

// Record 记录一次保存前的文件内容（空内容或与上一版本相同则跳过）。
func (s *Store) Record(info model.SshSessionInfo, remotePath, content string) error {
	if remotePath == "" || content == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(content))
	sha := hex.EncodeToString(sum[:])
	dir := s.fileDir(info, remotePath)
	m := readMeta(dir)
	if m == nil {
		m = &meta{Version: 1, Entries: []storedEntry{}}
	}
	if len(m.Entries) > 0 && m.Entries[0].Sha256 == sha {
		return nil
	}

	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	id := fmt.Sprintf("%d-%s", nowMillis(), hex.EncodeToString(suffix))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, id+".txt"), []byte(content), 0o644); err != nil {
		return err
	}

	m.Host = info.Host
	m.Port = info.Port
	m.Username = info.Username
	m.Path = remotePath
	m.Entries = append([]storedEntry{{
		ID:      id,
		SavedAt: nowMillis(),
		Size:    int64(len(content)),
		Sha256:  sha,
	}}, m.Entries...)

	// 超出上限的旧版本连同文件一起删除
	if len(m.Entries) > maxVersions {
		for _, old := range m.Entries[maxVersions:] {
			_ = os.Remove(filepath.Join(dir, old.ID+".txt"))
		}
		m.Entries = m.Entries[:maxVersions]
	}
	return writeMeta(dir, m)
}

// List 列出某远程文件的历史版本（新 → 旧）。
func (s *Store) List(info model.SshSessionInfo, remotePath string) []model.EditHistoryEntry {
	m := readMeta(s.fileDir(info, remotePath))
	out := make([]model.EditHistoryEntry, 0, maxVersions)
	if m == nil {
		return out
	}
	for _, e := range m.Entries {
		out = append(out, model.EditHistoryEntry{ID: e.ID, SavedAt: e.SavedAt, Size: e.Size})
	}
	return out
}

// Read 读取指定历史版本的内容。
func (s *Store) Read(info model.SshSessionInfo, remotePath, entryID string) (string, error) {
	if !entryIDPattern.MatchString(entryID) {
		return "", fmt.Errorf("无效的历史版本 id")
	}
	dir := s.fileDir(info, remotePath)
	m := readMeta(dir)
	found := false
	if m != nil {
		for _, e := range m.Entries {
			if e.ID == entryID {
				found = true
				break
			}
		}
	}
	if !found {
		return "", fmt.Errorf("历史版本不存在或已被清理")
	}
	data, err := os.ReadFile(filepath.Join(dir, entryID+".txt"))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// Clear 清空某远程文件的全部历史版本。
func (s *Store) Clear(info model.SshSessionInfo, remotePath string) error {
	return os.RemoveAll(s.fileDir(info, remotePath))
}

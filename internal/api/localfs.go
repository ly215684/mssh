package api

import (
	"github.com/ly215684/mssh/internal/localfs"
	"github.com/ly215684/mssh/internal/model"
)

// LocalService 提供本地文件系统操作（SFTP 本地面板）。
type LocalService struct{}

// List 列出本地目录。
func (s *LocalService) List(dir string) ([]model.FileInfo, error) { return localfs.ListDir(dir) }

// Home 返回用户主目录。
func (s *LocalService) Home() (string, error) { return localfs.HomeDir() }

// Desktop 返回桌面目录。
func (s *LocalService) Desktop() (string, error) { return localfs.DesktopDir() }

// Drives 返回盘符列表。
func (s *LocalService) Drives() []string { return localfs.Drives() }

// Mkdir 创建目录。
func (s *LocalService) Mkdir(dir string) error { return localfs.Mkdir(dir) }

// Rm 递归删除。
func (s *LocalService) Rm(target string) error { return localfs.Remove(target) }

// Rename 重命名/移动。
func (s *LocalService) Rename(from, to string) error { return localfs.Rename(from, to) }

// Touch 创建空文件。
func (s *LocalService) Touch(p string) error { return localfs.Touch(p) }

// Extract 本地解压到同目录。
func (s *LocalService) Extract(p string) error { return localfs.Extract(p) }

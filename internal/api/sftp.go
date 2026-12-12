package api

import (
	"github.com/ly215684/mssh/internal/model"
	"github.com/ly215684/mssh/internal/sftp"
)

// SftpService 提供远程文件浏览、文本读写、编辑历史与传输。
type SftpService struct {
	svc *sftp.Service
}

// List 列出远程目录内容。
func (s *SftpService) List(sessionID, dir string) ([]model.FileInfo, error) {
	return s.svc.List(sessionID, dir)
}

// Mkdir 递归创建远程目录。
func (s *SftpService) Mkdir(sessionID, dir string) error { return s.svc.Mkdir(sessionID, dir) }

// Rm 递归删除远程文件或目录。
func (s *SftpService) Rm(sessionID, target string) error { return s.svc.Rm(sessionID, target) }

// Rename 重命名/移动远程路径。
func (s *SftpService) Rename(sessionID, from, to string) error {
	return s.svc.Rename(sessionID, from, to)
}

// Move 远程批量移动，返回实际完成移动的条目数。
func (s *SftpService) Move(sessionID string, paths []string, targetDir string) (int, error) {
	return s.svc.Move(sessionID, paths, targetDir)
}

// ChmodExec 批量添加执行权限，返回成功条目数。
func (s *SftpService) ChmodExec(sessionID string, paths []string) (int, error) {
	return s.svc.ChmodExec(sessionID, paths)
}

// Realpath 返回远程路径的绝对路径。
func (s *SftpService) Realpath(sessionID, p string) (string, error) {
	return s.svc.Realpath(sessionID, p)
}

// Home 返回远程用户主目录。
func (s *SftpService) Home(sessionID string) (string, error) { return s.svc.Home(sessionID) }

// ReadFile 读取远程文本文件（过大或二进制时拒绝）。
func (s *SftpService) ReadFile(sessionID, remotePath string) (string, error) {
	return s.svc.ReadFile(sessionID, remotePath)
}

// WriteFile 写入文本到远程文件（覆盖），previousContent 留存为历史版本。
func (s *SftpService) WriteFile(sessionID, remotePath, content, previousContent string) error {
	return s.svc.WriteFile(sessionID, remotePath, content, previousContent)
}

// HistoryList 列出远程文件的历史版本（新 → 旧）。
func (s *SftpService) HistoryList(sessionID, remotePath string) ([]model.EditHistoryEntry, error) {
	return s.svc.HistoryList(sessionID, remotePath)
}

// HistoryRead 读取指定历史版本内容。
func (s *SftpService) HistoryRead(sessionID, remotePath, entryID string) (string, error) {
	return s.svc.HistoryRead(sessionID, remotePath, entryID)
}

// HistoryClear 清空远程文件的全部历史版本。
func (s *SftpService) HistoryClear(sessionID, remotePath string) error {
	return s.svc.HistoryClear(sessionID, remotePath)
}

// Touch 创建空远程文件。
func (s *SftpService) Touch(sessionID, remotePath string) error {
	return s.svc.Touch(sessionID, remotePath)
}

// Extract 远程解压到同目录。
func (s *SftpService) Extract(sessionID, remotePath string) (string, error) {
	return s.svc.Extract(sessionID, remotePath)
}

// HasUnzip 检测远程是否已安装 unzip。
func (s *SftpService) HasUnzip(sessionID string) bool { return s.svc.HasUnzip(sessionID) }

// HasTar 检测远程是否已安装 tar（打包传输依赖）。
func (s *SftpService) HasTar(sessionID string) bool { return s.svc.HasTar(sessionID) }

// InstallUnzipStream 远程流式安装 unzip，返回 streamId。
func (s *SftpService) InstallUnzipStream(sessionID string) (string, error) {
	return s.svc.InstallUnzipStream(sessionID)
}

// InstallTarStream 远程流式安装 tar，返回 streamId。
func (s *SftpService) InstallTarStream(sessionID string) (string, error) {
	return s.svc.InstallTarStream(sessionID)
}

// Upload 上传文件/目录，返回传输任务 id 列表。
func (s *SftpService) Upload(sessionID string, localPaths []string, remoteDir string) ([]string, error) {
	return s.svc.Upload(sessionID, localPaths, remoteDir)
}

// Download 下载文件/目录，返回传输任务 id 列表。
func (s *SftpService) Download(sessionID string, remotePaths []string, localDir string) ([]string, error) {
	return s.svc.Download(sessionID, remotePaths, localDir)
}

// UploadPack 打包上传，返回传输任务 id。
func (s *SftpService) UploadPack(sessionID string, localPaths []string, remoteDir string) (string, error) {
	return s.svc.UploadPack(sessionID, localPaths, remoteDir)
}

// DownloadPack 打包下载，返回传输任务 id 列表。
func (s *SftpService) DownloadPack(sessionID string, remotePaths []string, localDir string) ([]string, error) {
	return s.svc.DownloadPack(sessionID, remotePaths, localDir)
}

// CancelTransfer 取消传输任务。
func (s *SftpService) CancelTransfer(id string) bool { return s.svc.CancelTransfer(id) }

// ConflictReply 回复同名冲突询问。
func (s *SftpService) ConflictReply(token string, result model.ConflictResult) {
	s.svc.ConflictReply(token, result)
}

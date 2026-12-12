package sftp

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ly215684/mssh/internal/model"
)

// stampName 返回传输显示用的时间戳（UTC，形如 20261212-173005）。
func stampName() string {
	return time.Now().UTC().Format("20060102-150405")
}

// UploadPack 打包上传：本地 tar.gz → 上传到远程临时文件 → 远程解压并清理。
//
// 适用于大量小文件/深层目录，避免逐文件往返开销。返回传输任务 id。
func (s *Service) UploadPack(sessionID string, localPaths []string, remoteDir string) (string, error) {
	connID, err := s.connID(sessionID)
	if err != nil {
		return "", err
	}
	if len(localPaths) == 0 {
		return "", errors.New("没有需要上传的文件")
	}

	id := newID()
	archive := filepath.Join(os.TempDir(), fmt.Sprintf("mssh-pack-%s.tar.gz", id))
	// 逐个路径用 -C 指定父目录，兼容 GNU tar 与 Windows 自带 bsdtar
	args := []string{"-czf", archive}
	for _, p := range localPaths {
		args = append(args, "-C", filepath.Dir(p), filepath.Base(p))
	}
	if out, err := exec.Command("tar", args...).CombinedOutput(); err != nil {
		_ = os.Remove(archive)
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	st, err := os.Stat(archive)
	if err != nil {
		_ = os.Remove(archive)
		return "", err
	}
	if st.Size() <= 0 {
		_ = os.Remove(archive)
		return "", errors.New("打包失败：生成的文件为空")
	}

	remoteTmp := joinRemote(remoteDir, ".mssh-pack-"+id+".tar.gz")
	packName := "pack-" + stampName() + ".tar.gz"
	ctl := newCtl(sessionID, model.TransferItem{
		ID:           id,
		Direction:    "upload",
		ConnectionID: connID,
		LocalPath:    archive,
		RemotePath:   joinRemote(remoteDir, packName),
		Name:         packName,
		Size:         st.Size(),
		Status:       "pending",
	})
	s.transfers.add(ctl)

	s.transfers.enqueue(sessionID, func() {
		defer func() {
			s.transfers.remove(id)
			_ = os.Remove(archive)
		}()
		if ctl.userCancelled.Load() {
			ctl.setStatus("cancelled")
			return
		}
		client, err := s.client(sessionID)
		if err != nil {
			ctl.setError(err.Error())
			return
		}
		ctl.setStatus("active")
		if err := s.transfers.putFile(ctl, client, archive, remoteTmp, st.Size()); err != nil {
			s.transfers.fail(ctl, err)
			return
		}
		if ctl.userCancelled.Load() {
			ctl.setStatus("cancelled")
			return
		}
		ctl.touch()
		res, err := s.sessions.Exec(sessionID, fmt.Sprintf(
			"mkdir -p %s && tar -xzf %s -C %s && rm -f %s",
			sq(remoteDir), sq(remoteTmp), sq(remoteDir), sq(remoteTmp)))
		if err != nil {
			ctl.setError(err.Error())
			return
		}
		if res.Code != 0 {
			msg := strings.TrimSpace(res.Stderr)
			if msg == "" {
				msg = strings.TrimSpace(res.Stdout)
			}
			if msg == "" {
				msg = fmt.Sprintf("解压失败（退出码 %d）", res.Code)
			}
			ctl.setError(msg)
			return
		}
		ctl.finish()
	})

	return id, nil
}

// DownloadPack 打包下载：远程 tar.gz 到临时文件 → 下载到本地目录。
//
// 目录/多文件一次压缩，最终得到压缩包；返回传输任务 id 列表（取消/跳过时为空）。
func (s *Service) DownloadPack(sessionID string, remotePaths []string, localDir string) ([]string, error) {
	if _, err := s.connID(sessionID); err != nil {
		return nil, err
	}
	if len(remotePaths) == 0 {
		return []string{}, nil
	}

	id := newID()
	baseName := "pack-" + stampName() + ".tar.gz"
	localName := baseName
	if localExists(joinLocal(localDir, baseName)) {
		r := s.transfers.askConflict("local", baseName, localDir, false)
		if r.Cancel || r.Action == actionCancel || r.Action == actionSkip {
			return []string{}, nil
		}
		if r.Action == actionRename {
			localName = uniqueLocalName(localDir, baseName)
		}
	}
	localPath := joinLocal(localDir, localName)

	remoteTmp := "/tmp/mssh-pack-" + id + ".tar.gz"
	// 面板一次只会选中同一目录下的条目，统一用首个路径的父目录
	srcDir := remoteDirname(remotePaths[0])
	names := make([]string, 0, len(remotePaths))
	for _, p := range remotePaths {
		names = append(names, sq(basenameRemote(p)))
	}
	packCmd := fmt.Sprintf("tar -czf %s -C %s %s", sq(remoteTmp), sq(srcDir), strings.Join(names, " "))
	res, err := s.sessions.Exec(sessionID, packCmd)
	if err != nil {
		return nil, err
	}
	if res.Code != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = strings.TrimSpace(res.Stdout)
		}
		if msg == "" {
			msg = fmt.Sprintf("打包失败（退出码 %d）", res.Code)
		}
		return nil, errors.New(msg)
	}

	client, err := s.client(sessionID)
	if err != nil {
		return nil, err
	}
	st, err := client.Stat(remoteTmp)
	if err != nil {
		return nil, err
	}
	size := st.Size()

	// 覆盖下载时清空旧文件，避免断点续传把旧内容拼进新压缩包
	_ = os.Remove(localPath)

	ctl := newCtl(sessionID, model.TransferItem{
		ID:           id,
		Direction:    "download",
		ConnectionID: s.sessions.ConnectionID(sessionID),
		LocalPath:    localPath,
		RemotePath:   remoteTmp,
		Name:         localName,
		Size:         size,
		Status:       "pending",
	})
	s.transfers.add(ctl)

	s.transfers.enqueue(sessionID, func() {
		defer func() {
			s.transfers.remove(id)
			_, _ = s.sessions.Exec(sessionID, "rm -f "+sq(remoteTmp))
		}()
		if ctl.userCancelled.Load() {
			ctl.setStatus("cancelled")
			return
		}
		ctl.setStatus("active")
		if err := s.transfers.getFile(ctl, client, remoteTmp, localPath, size); err != nil {
			s.transfers.fail(ctl, err)
			return
		}
		ctl.finish()
	})

	return []string{id}, nil
}

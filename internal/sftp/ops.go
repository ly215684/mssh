package sftp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	pkgsftp "github.com/pkg/sftp"

	"github.com/ly215684/mssh/internal/model"
)

// List 列出远程目录内容（目录优先、名称不区分大小写）。
func (s *Service) List(sessionID, dir string) ([]model.FileInfo, error) {
	c, err := s.client(sessionID)
	if err != nil {
		return nil, err
	}
	entries, err := c.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	infos := make([]model.FileInfo, 0, len(entries))
	for _, e := range entries {
		mode := uint32(e.Mode().Perm())
		switch {
		case e.IsDir():
			mode |= 0o040000
		case e.Mode()&os.ModeSymlink != 0:
			mode |= 0o120000
		default:
			mode |= 0o100000
		}
		m := mode
		infos = append(infos, model.FileInfo{
			Name:    e.Name(),
			Path:    joinRemote(dir, e.Name()),
			IsDir:   e.IsDir(),
			Size:    e.Size(),
			Mtime:   e.ModTime().UnixMilli(),
			Mode:    &m,
			Symlink: e.Mode()&os.ModeSymlink != 0,
		})
	}
	sortEntries(infos)
	return infos, nil
}

// Mkdir 递归创建远程目录。
func (s *Service) Mkdir(sessionID, dir string) error {
	c, err := s.client(sessionID)
	if err != nil {
		return err
	}
	return ensureRemoteDir(c, dir)
}

// Rm 递归删除远程文件或目录。
func (s *Service) Rm(sessionID, target string) error {
	c, err := s.client(sessionID)
	if err != nil {
		return err
	}
	st, err := c.Lstat(target)
	if err != nil {
		return err
	}
	if st.IsDir() {
		return rmRemoteDir(c, target)
	}
	return c.Remove(target)
}

// rename 重命名远程路径。
func (s *Service) Rename(sessionID, from, to string) error {
	c, err := s.client(sessionID)
	if err != nil {
		return err
	}
	return c.Rename(from, to)
}

// Move 远程批量移动（文件与目录均可），返回实际完成移动的条目数。
//
// 同名文件：询问覆盖/重命名/跳过（支持批量统一）；同名目录：覆盖为递归合并；
// 禁止把目录移入其自身或子目录（防止循环）。
func (s *Service) Move(sessionID string, srcPaths []string, targetDir string) (int, error) {
	c, err := s.client(sessionID)
	if err != nil {
		return 0, err
	}
	unify := ""
	moved := 0
	for _, raw := range srcPaths {
		src := strings.TrimRight(raw, "/")
		name := basenameRemote(src)
		dst := joinRemote(targetDir, name)
		if src == dst {
			continue
		}
		srcIsDir, err := remoteIsDir(c, src)
		if err != nil {
			return moved, err
		}
		if srcIsDir && strings.HasPrefix(dst, src+"/") {
			return moved, fmt.Errorf("不能将文件夹「%s」移动到它自身或其子文件夹中", name)
		}
		if !remoteExists(c, dst) {
			if err := c.Rename(src, dst); err != nil {
				return moved, err
			}
			moved++
			continue
		}
		dstIsDir, err := remoteIsDir(c, dst)
		if err != nil {
			return moved, err
		}
		action := unify
		if action == "" {
			r := s.transfers.askConflict("remote", name, targetDir, len(srcPaths) > 1)
			if r.Cancel || r.Action == actionCancel {
				return moved, nil
			}
			action = r.Action
			if r.ApplyAll {
				unify = action
			}
		}
		if action == actionSkip {
			continue
		}
		if action == actionRename {
			nn, err := uniqueRemoteName(c, targetDir, name)
			if err != nil {
				return moved, err
			}
			if err := c.Rename(src, joinRemote(targetDir, nn)); err != nil {
				return moved, err
			}
		} else if srcIsDir && dstIsDir {
			if err := mergeRemoteDir(c, src, dst); err != nil {
				return moved, err
			}
		} else {
			if err := removeRemoteAny(c, dst, dstIsDir); err != nil {
				return moved, err
			}
			if err := c.Rename(src, dst); err != nil {
				return moved, err
			}
		}
		moved++
	}
	return moved, nil
}

// mergeRemoteDir 把 src 内条目逐个 rename 进 dst（文件覆盖、子目录递归合并），最后删空 src。
func mergeRemoteDir(c *pkgsftp.Client, src, dst string) error {
	entries, err := c.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		childSrc := joinRemote(src, e.Name())
		childDst := joinRemote(dst, e.Name())
		srcDir, err := remoteIsDir(c, childSrc)
		if err != nil {
			return err
		}
		if remoteExists(c, childDst) {
			dstDir, err := remoteIsDir(c, childDst)
			if err != nil {
				return err
			}
			if srcDir && dstDir {
				if err := mergeRemoteDir(c, childSrc, childDst); err != nil {
					return err
				}
				continue
			}
			// 用户已选择整体覆盖：类型不同（文件↔目录）先删目标
			if err := removeRemoteAny(c, childDst, dstDir); err != nil {
				return err
			}
		}
		if err := c.Rename(childSrc, childDst); err != nil {
			return err
		}
	}
	return c.RemoveDirectory(src)
}

// ChmodExec 批量添加执行权限（保留原有读写位，仅补 u+x/g+x/o+x），返回成功条目数。
func (s *Service) ChmodExec(sessionID string, paths []string) (int, error) {
	c, err := s.client(sessionID)
	if err != nil {
		return 0, err
	}
	done := 0
	for _, p := range paths {
		st, err := c.Lstat(p)
		if err != nil {
			return done, err
		}
		mode := st.Mode().Perm()
		if st.Mode()&os.ModeSetuid != 0 {
			mode |= 0o4000
		}
		if st.Mode()&os.ModeSetgid != 0 {
			mode |= 0o2000
		}
		if st.Mode()&os.ModeSticky != 0 {
			mode |= 0o1000
		}
		if err := c.Chmod(p, mode|0o111); err != nil {
			return done, err
		}
		done++
	}
	return done, nil
}

// Realpath 返回远程路径的绝对路径。
func (s *Service) Realpath(sessionID, p string) (string, error) {
	c, err := s.client(sessionID)
	if err != nil {
		return "", err
	}
	return c.RealPath(p)
}

// Home 返回远程用户主目录。
func (s *Service) Home(sessionID string) (string, error) {
	return s.Realpath(sessionID, ".")
}

// ReadFile 读取远程文本文件；过大或二进制时返回可读错误。
func (s *Service) ReadFile(sessionID, remotePath string) (string, error) {
	c, err := s.client(sessionID)
	if err != nil {
		return "", err
	}
	st, err := c.Stat(remotePath)
	if err != nil {
		return "", err
	}
	size := st.Size()
	maxBytes := s.editorMaxBytes()
	if size > maxBytes {
		return "", fmt.Errorf("文件过大（%.1f MB），超过编辑器上限 %d MB，请用其它方式编辑。",
			float64(size)/1024/1024, maxBytes/1024/1024)
	}
	f, err := c.Open(remotePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := readAllLimited(f, maxBytes+1)
	if err != nil {
		return "", err
	}
	if isBinaryBuf(data) {
		return "", errors.New("该文件为二进制文件，无法用文本编辑器打开。")
	}
	return string(data), nil
}

// WriteFile 写入文本到远程文件（覆盖）。
//
// previousContent 为保存前的内容（由编辑器提供），写入成功后留存为历史版本；
// 未提供时不记录历史（如 touch 新建/清空文件）。
func (s *Service) WriteFile(sessionID, remotePath, content, previousContent string) error {
	c, err := s.client(sessionID)
	if err != nil {
		return err
	}
	f, err := c.Create(remotePath)
	if err != nil {
		return err
	}
	if _, err := f.Write([]byte(content)); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if previousContent == "" || previousContent == content {
		return nil
	}
	info, err := s.sessions.Info(sessionID)
	if err != nil {
		return nil
	}
	// 历史记录失败不影响保存主流程
	_ = s.history.Record(info, remotePath, previousContent)
	return nil
}

// HistoryList 列出某远程文件的历史版本（新 → 旧）。
func (s *Service) HistoryList(sessionID, remotePath string) ([]model.EditHistoryEntry, error) {
	info, err := s.sessions.Info(sessionID)
	if err != nil {
		return nil, err
	}
	return s.history.List(info, remotePath), nil
}

// HistoryRead 读取指定历史版本的内容。
func (s *Service) HistoryRead(sessionID, remotePath, entryID string) (string, error) {
	info, err := s.sessions.Info(sessionID)
	if err != nil {
		return "", err
	}
	return s.history.Read(info, remotePath, entryID)
}

// HistoryClear 清空某远程文件的全部历史版本。
func (s *Service) HistoryClear(sessionID, remotePath string) error {
	info, err := s.sessions.Info(sessionID)
	if err != nil {
		return err
	}
	return s.history.Clear(info, remotePath)
}

// Touch 创建空远程文件（已存在则截断）。
func (s *Service) Touch(sessionID, remotePath string) error {
	return s.WriteFile(sessionID, remotePath, "", "")
}

// Extract 远程解压到文件所在目录，返回命令输出。
func (s *Service) Extract(sessionID, remotePath string) (string, error) {
	cmd, err := remoteExtractCmd(remotePath)
	if err != nil {
		return "", err
	}
	// 一次执行同时拿到退出码与输出，避免对 gunzip 等有副作用的命令重复执行
	res, err := s.sessions.Exec(sessionID, cmd)
	if err != nil {
		return "", err
	}
	if res.Code != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = strings.TrimSpace(res.Stdout)
		}
		if msg == "" {
			msg = fmt.Sprintf("解压失败（退出码 %d）", res.Code)
		}
		return "", errors.New(msg)
	}
	return res.Stdout, nil
}

// HasUnzip 检测远程是否已安装 unzip。
func (s *Service) HasUnzip(sessionID string) bool { return s.hasCommand(sessionID, "unzip") }

// HasTar 检测远程是否已安装 tar（打包传输依赖）。
func (s *Service) HasTar(sessionID string) bool { return s.hasCommand(sessionID, "tar") }

// InstallUnzipStream 流式安装 unzip，返回 streamId（输出经 ssh-stream-* 事件推送）。
func (s *Service) InstallUnzipStream(sessionID string) (string, error) {
	return s.sessions.ExecStream(sessionID, installPkgScript("unzip"))
}

// InstallTarStream 流式安装 tar，返回 streamId。
func (s *Service) InstallTarStream(sessionID string) (string, error) {
	return s.sessions.ExecStream(sessionID, installPkgScript("tar"))
}

// hasCommand 用 command -v 检测远程命令是否存在。
func (s *Service) hasCommand(sessionID, name string) bool {
	res, err := s.sessions.Exec(sessionID, "command -v "+name)
	if err != nil {
		return false
	}
	return res.Code == 0 && strings.TrimSpace(res.Stdout) != ""
}

// remoteExtractCmd 根据扩展名生成远程解压命令（解压到同目录）。
func remoteExtractCmd(filePath string) (string, error) {
	lower := strings.ToLower(filePath)
	dir := filePath
	if i := strings.LastIndex(filePath, "/"); i >= 0 && !strings.Contains(filePath[i+1:], "/") {
		dir = filePath[:i]
	}
	if dir == "" {
		dir = "."
	}
	q := sq(filePath)
	qd := sq(dir)
	switch {
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		return "tar -xzf " + q + " -C " + qd, nil
	case strings.HasSuffix(lower, ".tar.bz2") || strings.HasSuffix(lower, ".tbz2"):
		return "tar -xjf " + q + " -C " + qd, nil
	case strings.HasSuffix(lower, ".tar.xz") || strings.HasSuffix(lower, ".txz"):
		return "tar -xJf " + q + " -C " + qd, nil
	case strings.HasSuffix(lower, ".tar"):
		return "tar -xf " + q + " -C " + qd, nil
	case strings.HasSuffix(lower, ".zip"):
		return "unzip -o " + q + " -d " + qd, nil
	case strings.HasSuffix(lower, ".7z"):
		return "7z x " + q + " -o" + qd + " -y", nil
	case strings.HasSuffix(lower, ".gz"):
		return "gunzip -k -f " + q, nil
	case strings.HasSuffix(lower, ".bz2"):
		return "bunzip2 -k -f " + q, nil
	case strings.HasSuffix(lower, ".xz"):
		return "unxz -k -f " + q, nil
	}
	return "", fmt.Errorf("不支持的压缩格式：%s", filePath)
}

// installPkgScript 生成流式安装依赖包的 shell 脚本（自动检测包管理器 + root 检测）。
func installPkgScript(pkg string) string {
	return `set -e
PM=
for c in apt-get yum dnf apk pacman zypper; do
  if command -v "$c" >/dev/null 2>&1; then PM="$c"; break; fi
done
if [ -z "$PM" ]; then
  echo "未检测到可用的包管理器，请手动安装 ` + pkg + `" >&2
  exit 2
fi
echo "使用包管理器: $PM"
if [ "$(id -u)" != "0" ]; then
  SUDO="sudo -n"
  echo "非 root 用户，使用 sudo -n（要求已配置免密 sudo）"
else
  SUDO=""
fi
case "$PM" in
  apt-get) $SUDO apt-get install -y ` + pkg + ` ;;
  yum)     $SUDO yum install -y ` + pkg + ` ;;
  dnf)     $SUDO dnf install -y ` + pkg + ` ;;
  apk)     $SUDO apk add --no-cache ` + pkg + ` ;;
  pacman)  $SUDO pacman -S --noconfirm ` + pkg + ` ;;
  zypper)  $SUDO zypper install -y ` + pkg + ` ;;
  *)       echo "不支持的包管理器: $PM" >&2; exit 3 ;;
esac`
}

// ensureRemoteDir 递归创建远程目录。
func ensureRemoteDir(c *pkgsftp.Client, dir string) error {
	parts := make([]string, 0, 8)
	for _, p := range strings.Split(dir, "/") {
		if p != "" {
			parts = append(parts, p)
		}
	}
	cur := "."
	if strings.HasPrefix(dir, "/") {
		cur = ""
	}
	for _, part := range parts {
		switch cur {
		case "":
			cur = "/" + part
		case ".":
			cur = part
		default:
			cur = cur + "/" + part
		}
		if _, err := c.Lstat(cur); err == nil {
			continue
		}
		if err := c.Mkdir(cur); err != nil {
			return err
		}
	}
	return nil
}

// ensureRemoteDirCtx 是支持取消的递归建目录（传输引擎使用）。
func ensureRemoteDirCtx(ctx context.Context, c *pkgsftp.Client, dir string) error {
	if err := ctx.Err(); err != nil {
		return ctxErr(ctx)
	}
	return ensureRemoteDir(c, dir)
}

// remoteExists 判断远程条目是否存在。
func remoteExists(c *pkgsftp.Client, p string) bool {
	_, err := c.Stat(p)
	return err == nil
}

// remoteIsDir 判断远程条目是否为目录。
func remoteIsDir(c *pkgsftp.Client, p string) (bool, error) {
	st, err := c.Lstat(p)
	if err != nil {
		return false, err
	}
	return st.IsDir(), nil
}

// removeRemoteAny 按类型删除远程文件或目录。
func removeRemoteAny(c *pkgsftp.Client, p string, isDir bool) error {
	if !isDir {
		return c.Remove(p)
	}
	return rmRemoteDir(c, p)
}

// rmRemoteDir 递归删除远程目录。
func rmRemoteDir(c *pkgsftp.Client, dir string) error {
	entries, err := c.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		child := joinRemote(dir, e.Name())
		st, err := c.Lstat(child)
		if err != nil {
			return err
		}
		if st.IsDir() {
			if err := rmRemoteDir(c, child); err != nil {
				return err
			}
			continue
		}
		if err := c.Remove(child); err != nil {
			return err
		}
	}
	return c.RemoveDirectory(dir)
}

// uniqueRemoteName 生成远程不冲突的名称：name.ext → name (1).ext 递增。
func uniqueRemoteName(c *pkgsftp.Client, dir, name string) (string, error) {
	base, ext := splitName(name)
	for i := 1; i < 1000; i++ {
		candidate := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if !remoteExists(c, joinRemote(dir, candidate)) {
			return candidate, nil
		}
	}
	return fmt.Sprintf("%s (%d)%s", base, timeNowMillis(), ext), nil
}

// uniqueLocalName 生成本地不冲突的名称。
func uniqueLocalName(dir, name string) string {
	base, ext := splitName(name)
	for i := 1; i < 1000; i++ {
		candidate := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Stat(joinLocal(dir, candidate)); err != nil {
			return candidate
		}
	}
	return fmt.Sprintf("%s (%d)%s", base, timeNowMillis(), ext)
}

// splitName 拆分文件名的主干与扩展名。
func splitName(name string) (string, string) {
	dot := strings.LastIndex(name, ".")
	if dot > 0 {
		return name[:dot], name[dot:]
	}
	return name, ""
}

// readAllLimited 读取全部内容（最多 limit 字节）。
func readAllLimited(r io.Reader, limit int64) ([]byte, error) {
	return io.ReadAll(io.LimitReader(r, limit))
}

// isBinaryBuf 判断字节是否可能是二进制（前 8KB 含 NUL 字节）。
func isBinaryBuf(buf []byte) bool {
	length := len(buf)
	if length > 8192 {
		length = 8192
	}
	for i := 0; i < length; i++ {
		if buf[i] == 0 {
			return true
		}
	}
	return false
}

// Package localfs 提供本地文件系统操作（SFTP 本地面板）。
package localfs

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/egoist/mygo"

	"github.com/ly215684/mssh/internal/model"
)

// ListDir 列出本地目录内容（目录优先，名称不区分大小写）。
func ListDir(dir string) ([]model.FileInfo, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	infos := make([]model.FileInfo, 0, len(entries))
	for _, e := range entries {
		full := filepath.Join(dir, e.Name())
		info := model.FileInfo{Name: e.Name(), Path: full, IsDir: e.IsDir()}
		if st, serr := os.Stat(full); serr == nil {
			info.IsDir = st.IsDir()
			info.Size = st.Size()
			info.Mtime = st.ModTime().UnixMilli()
		}
		info.Symlink = e.Type()&os.ModeSymlink != 0
		infos = append(infos, info)
	}
	SortEntries(infos)
	return infos, nil
}

// SortEntries 按目录优先、名称次序排序。
func SortEntries(infos []model.FileInfo) {
	sort.SliceStable(infos, func(i, j int) bool {
		if infos[i].IsDir != infos[j].IsDir {
			return infos[i].IsDir
		}
		return strings.ToLower(infos[i].Name) < strings.ToLower(infos[j].Name)
	})
}

// HomeDir 返回用户主目录。
func HomeDir() (string, error) {
	return mygo.App.Path(mygo.PathHome)
}

// DesktopDir 返回桌面目录（由 MyGo 处理 OneDrive 重定向）。
func DesktopDir() (string, error) {
	if dir, err := mygo.App.Path(mygo.PathDesktop); err == nil && dir != "" {
		return dir, nil
	}
	home, err := HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Desktop"), nil
}

// Drives 返回 Windows 盘符列表（其他平台返回根目录）。
func Drives() []string {
	if runtime.GOOS != "windows" {
		return []string{"/"}
	}
	out := make([]string, 0, 8)
	for c := 'A'; c <= 'Z'; c++ {
		drive := string(c) + ":\\"
		if _, err := os.Stat(drive); err == nil {
			out = append(out, drive)
		}
	}
	return out
}

// Mkdir 递归创建目录。
func Mkdir(dir string) error {
	return os.MkdirAll(dir, 0o755)
}

// Remove 递归删除。
func Remove(target string) error {
	return os.RemoveAll(target)
}

// Rename 重命名/移动。
func Rename(from, to string) error {
	return os.Rename(from, to)
}

// Touch 创建空文件。
func Touch(p string) error {
	return os.WriteFile(p, nil, 0o644)
}

// Extract 按扩展名调用系统命令解压到同目录。
//
// 通过命令参数直接传递路径（不经过 shell 解释），避免文件名中的引号、
// $() 等特殊字符被当成命令执行。
func Extract(filePath string) error {
	lower := strings.ToLower(filePath)
	dir := filepath.Dir(filePath)
	isWin := runtime.GOOS == "windows"

	var name string
	var args []string
	switch {
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		name, args = "tar", []string{"-xzf", filePath, "-C", dir}
	case strings.HasSuffix(lower, ".tar.bz2") || strings.HasSuffix(lower, ".tbz2"):
		name, args = "tar", []string{"-xjf", filePath, "-C", dir}
	case strings.HasSuffix(lower, ".tar.xz") || strings.HasSuffix(lower, ".txz"):
		name, args = "tar", []string{"-xJf", filePath, "-C", dir}
	case strings.HasSuffix(lower, ".tar"):
		name, args = "tar", []string{"-xf", filePath, "-C", dir}
	case strings.HasSuffix(lower, ".zip"):
		if isWin {
			name = "powershell.exe"
			args = []string{
				"-NoProfile",
				"-Command",
				fmt.Sprintf("Expand-Archive -LiteralPath '%s' -DestinationPath '%s' -Force", psq(filePath), psq(dir)),
			}
		} else {
			name, args = "unzip", []string{"-o", filePath, "-d", dir}
		}
	case strings.HasSuffix(lower, ".7z"):
		name, args = "7z", []string{"x", filePath, "-o" + dir, "-y"}
	case strings.HasSuffix(lower, ".gz"):
		if isWin {
			name = "powershell.exe"
			args = []string{
				"-NoProfile",
				"-Command",
				fmt.Sprintf("$s=[IO.File]::OpenRead('%s');"+
					"$g=New-Object IO.Compression.GzipStream($s,[IO.Compression.CompressionMode]::Decompress);"+
					"$fs=[IO.File]::Create('%s');"+
					"$g.CopyTo($fs); $fs.Close(); $g.Close()", psq(filePath), psq(strings.TrimSuffix(filePath, filepath.Ext(filePath)))),
			}
		} else {
			name, args = "gunzip", []string{"-k", "-f", filePath}
		}
	default:
		return fmt.Errorf("不支持的压缩格式：%s", filePath)
	}

	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("%s", msg)
		}
		return err
	}
	return nil
}

// psq 转义 PowerShell 单引号字面量（” 转义 '）。
func psq(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

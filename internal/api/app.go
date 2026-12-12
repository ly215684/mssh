package api

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"github.com/ly215684/mssh/internal/model"
)

// maxPrivateKeySize 是私钥文件大小上限（防止误选大文件占用内存）。
const maxPrivateKeySize = 2 << 20

// AppService 提供平台、打开路径、私钥选择、剪贴板与版本信息。
type AppService struct{}

// Platform 返回运行平台（win32 / darwin / linux）。
func (s *AppService) Platform() string { return runtime.GOOS }

// Version 返回应用版本号。
func (s *AppService) Version() string { return mygo.App.Version() }

// OpenPath 用系统默认程序打开路径，失败返回 false 并带出原因。
func (s *AppService) OpenPath(p string) (bool, error) {
	if err := mygo.Shell.OpenPath(p); err != nil {
		return false, nil
	}
	return true, nil
}

// PickPrivateKey 弹出系统对话框选择私钥文件并读取内容。
func (s *AppService) PickPrivateKey(ctx context.Context) (*model.PickedPrivateKey, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: mygo.CallerWindow(ctx),
		Title:  "选择私钥文件",
		Filters: []mygo.FileFilter{
			{Name: "私钥文件", Extensions: []string{"pem", "key"}},
			{Name: "所有文件", Extensions: []string{"*"}},
		},
	})
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, nil
	}
	content, err := ReadPrivateKeyFile(paths[0])
	if err != nil {
		return nil, err
	}
	return &model.PickedPrivateKey{
		Path:    paths[0],
		Name:    filepath.Base(paths[0]),
		Content: content,
	}, nil
}

// ReadPrivateKeyFile 读取私钥文件内容（渲染进程按内容加密保存，不再依赖本机路径）。
func (s *AppService) ReadPrivateKeyFile(p string) (string, error) {
	return ReadPrivateKeyFile(p)
}

// ReadPrivateKeyFile 读取私钥文本，限制大小与文件类型。
func ReadPrivateKeyFile(p string) (string, error) {
	st, err := os.Stat(p)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("所选路径不是文件")
	}
	if st.Size() > maxPrivateKeySize {
		return "", errors.New("私钥文件过大（超过 2 MB）")
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// ClipboardReadText 读取系统剪贴板文本。
func (s *AppService) ClipboardReadText() (string, error) {
	data, err := mygo.Clipboard.Read(transfer.Text)
	if err != nil {
		return "", nil
	}
	raw, err := data.Read(transfer.Text)
	if err != nil {
		return "", nil
	}
	return string(raw), nil
}

// ClipboardWriteText 写入系统剪贴板文本。
func (s *AppService) ClipboardWriteText(text string) error {
	data := transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte(text))))
	return mygo.Clipboard.Write(data)
}

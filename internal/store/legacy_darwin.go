//go:build darwin

package store

import (
	"errors"
	"os/exec"
	"strings"
)

// platformLegacyDecrypt 从 macOS 钥匙串取出 safeStorage 主密码并按 Chromium 方案解密。
func platformLegacyDecrypt(raw []byte) (string, error) {
	// Electron 的 safeStorage 把随机密码存入名为 "<应用名> Safe Storage" 的条目
	for _, service := range []string{"mssh Safe Storage", "mssh"} {
		out, err := exec.Command("security", "find-generic-password", "-s", service, "-w").Output()
		if err != nil {
			continue
		}
		password := strings.TrimRight(string(out), "\r\n")
		if password == "" {
			continue
		}
		return cbcDecrypt(password, 1003, raw)
	}
	return "", errors.New("未找到钥匙串中的 safeStorage 主密码")
}

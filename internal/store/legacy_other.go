//go:build !windows && !darwin

package store

import (
	"os/exec"
	"strings"
)

// platformLegacyDecrypt 尝试从 Secret Service 取出 safeStorage 主密码并解密。
// 取不到时按 Chromium 在无钥匙环环境下的固定密码 "peanuts" 兜底尝试。
func platformLegacyDecrypt(raw []byte) (string, error) {
	out, err := exec.Command("secret-tool", "lookup", "application", "mssh").Output()
	if err == nil {
		if password := strings.TrimRight(string(out), "\r\n"); password != "" {
			if plain, derr := cbcDecrypt(password, 1, raw); derr == nil {
				return plain, nil
			}
		}
	}
	return cbcDecrypt("peanuts", 1, raw)
}

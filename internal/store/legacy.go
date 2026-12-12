package store

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
	"strings"

	"crypto/sha1" //nolint:gosec // Chromium 旧格式固定使用 PBKDF2-HMAC-SHA1
	"golang.org/x/crypto/pbkdf2"
)

// decryptLegacy 尽力解密旧版 Electron safeStorage 的凭据（enc: 之后的部分）。
// 解密失败只返回错误，由调用方留空并要求用户重新输入，不阻塞启动。
func decryptLegacy(b64 string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return "", err
	}
	return platformLegacyDecrypt(raw)
}

// legacySalt 是 Chromium 在 macOS/Linux 上派生密钥时使用的固定盐。
const legacySalt = "saltysalt"

// legacyIV 是 Chromium 在 macOS/Linux 上使用的固定 IV（16 个空格）。
var legacyIV = []byte("                ")

// cbcDecrypt 按 Chromium 的 macOS/Linux 方案解密：PBKDF2-HMAC-SHA1 派生 16 字节密钥，
// AES-128-CBC 解密，密文以 "v10" 开头且使用 PKCS#7 填充。
func cbcDecrypt(password string, iterations int, raw []byte) (string, error) {
	if len(raw) < 3+16 {
		return "", errors.New("旧版凭据格式无效")
	}
	prefix := string(raw[:3])
	if prefix != "v10" && prefix != "v11" {
		return "", errors.New("不支持的旧版凭据前缀")
	}
	body := raw[3:]
	if len(body)%aes.BlockSize != 0 {
		return "", errors.New("旧版凭据长度无效")
	}
	key := pbkdf2.Key([]byte(password), []byte(legacySalt), iterations, 16, sha1.New)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	out := make([]byte, len(body))
	cipher.NewCBCDecrypter(block, legacyIV).CryptBlocks(out, body)
	if n := int(out[len(out)-1]); n > 0 && n <= aes.BlockSize {
		out = out[:len(out)-n]
	}
	return strings.TrimRight(string(out), "\x00"), nil
}

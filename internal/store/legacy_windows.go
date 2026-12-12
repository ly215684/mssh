//go:build windows

package store

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// legacyKeyOnce 保证 Chromium 主密钥只读取一次。
var legacyKeyOnce sync.Once

// legacyKey 是 Chromium 在 Windows 上用于 safeStorage 的 AES-256 主密钥。
var legacyKey []byte

// legacyKeyErr 是读取主密钥时的错误。
var legacyKeyErr error

// platformLegacyDecrypt 用 Chromium v10 方案解密旧版凭据。
//
// safeStorage 使用 Chromium 的 os_crypt：明文用 AES-256-GCM 加密，密文以 "v10" 前缀，
// nonce 为 12 字节（"v10" + 9 个 0），末尾 16 字节为 GCM tag；主密钥由
// %APPDATA%\mssh\Local State 的 os_crypt.encrypted_key（DPAPI 保护）解出。
func platformLegacyDecrypt(raw []byte) (string, error) {
	if len(raw) < 3+12+16 {
		return "", errors.New("旧版凭据格式无效")
	}
	prefix := string(raw[:3])
	if prefix != "v10" && prefix != "v11" {
		return "", errors.New("不支持的旧版凭据前缀")
	}
	legacyKeyOnce.Do(func() { legacyKey, legacyKeyErr = loadChromiumKey() })
	if legacyKeyErr != nil {
		return "", legacyKeyErr
	}
	block, err := aes.NewCipher(legacyKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce, body := raw[3:15], raw[15:]
	plain, err := gcm.Open(nil, nonce, body, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// legacyState 是 Local State 中与本功能相关的字段。
type legacyState struct {
	OSCrypt struct {
		EncryptedKey string `json:"encrypted_key"`
	} `json:"os_crypt"`
}

// loadChromiumKey 从 Local State 读取并用 DPAPI 解出主密钥。
func loadChromiumKey() ([]byte, error) {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return nil, errors.New("APPDATA 不可用")
	}
	path := filepath.Join(appData, "mssh", "Local State")
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var state legacyState
	if err := json.Unmarshal(content, &state); err != nil {
		return nil, err
	}
	if state.OSCrypt.EncryptedKey == "" {
		return nil, errors.New("Local State 中没有加密主密钥")
	}
	blob, err := base64.StdEncoding.DecodeString(state.OSCrypt.EncryptedKey)
	if err != nil {
		return nil, err
	}
	// 前缀 "DPAPI" 表示密文由 DPAPI 保护，解密前去掉
	if len(blob) <= 5 || string(blob[:5]) != "DPAPI" {
		return nil, errors.New("主密钥格式无效")
	}
	return dpapiDecrypt(blob[5:])
}

// dpapiDecrypt 调用 Windows DPAPI 解密当前用户作用域的数据。
func dpapiDecrypt(data []byte) ([]byte, error) {
	var in, out windows.DataBlob
	if len(data) == 0 {
		return nil, errors.New("DPAPI 输入为空")
	}
	in.Size = uint32(len(data))
	in.Data = &data[0]
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, 0, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	result := make([]byte, out.Size)
	copy(result, unsafe.Slice(out.Data, out.Size))
	return result, nil
}

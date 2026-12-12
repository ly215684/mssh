package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
)

// secretKeyName 是主密钥在系统凭据库中的键名。
const secretKeyName = "master-key"

// keyFileName 是无系统凭据库时的降级主密钥文件名（位于数据目录内，权限 0600）。
const keyFileName = ".key"

// cipherBox 负责凭据的对称加解密。
//
// 新格式为 k1: + base64(nonce || ciphertext||tag)，AES-256-GCM；主密钥优先存入
// 系统凭据库（mygo.Secrets），不可用时降级为数据目录下的 .key 文件。
type cipherBox struct {
	key []byte
}

// newCipherBox 读取或创建主密钥。
func newCipherBox(dataDir string) *cipherBox {
	if key, err := mygo.Secrets.Get(secretKeyName); err == nil && len(key) == 32 {
		return &cipherBox{key: key}
	} else if err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
		log.Printf("凭据库不可用，主密钥降级为本地文件：%v", err)
	}
	// 首次运行或凭据库不可用：生成新密钥并尽力保存
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		log.Printf("生成主密钥失败：%v", err)
		return &cipherBox{}
	}
	if err := mygo.Secrets.Set(secretKeyName, key); err != nil {
		if werr := writeKeyFile(dataDir, key); werr != nil {
			log.Printf("保存主密钥失败：%v", werr)
		}
	}
	return &cipherBox{key: key}
}

// writeKeyFile 把主密钥写入数据目录（仅当前用户可读）。
func writeKeyFile(dataDir string, key []byte) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dataDir, keyFileName), key, 0o600)
}

// loadKeyFile 读取降级主密钥，不存在时返回 nil。
func loadKeyFile(dataDir string) []byte {
	key, err := os.ReadFile(filepath.Join(dataDir, keyFileName))
	if err != nil || len(key) != 32 {
		return nil
	}
	return key
}

// encrypt 加密明文；空串保持空串，便于识别"无凭据"。
func (c *cipherBox) encrypt(plain string) string {
	if plain == "" {
		return ""
	}
	out, err := c.seal(plain)
	if err != nil {
		log.Printf("凭据加密失败：%v", err)
		return ""
	}
	return out
}

// seal 用 AES-256-GCM 加密并编码。
func (c *cipherBox) seal(plain string) (string, error) {
	if len(c.key) != 32 {
		return "", errors.New("主密钥不可用")
	}
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return "k1:" + base64.StdEncoding.EncodeToString(sealed), nil
}

// decrypt 解密落盘值，兼容 k1: / b64: / 旧版 enc:，失败返回空串。
func (c *cipherBox) decrypt(stored string) string {
	if stored == "" {
		return ""
	}
	switch {
	case len(stored) > 3 && stored[:3] == "k1:":
		return c.open(stored[3:])
	case len(stored) > 4 && stored[:4] == "b64:":
		raw, err := base64.StdEncoding.DecodeString(stored[4:])
		if err != nil {
			return ""
		}
		return string(raw)
	case len(stored) > 4 && stored[:4] == "enc:":
		plain, err := decryptLegacy(stored[4:])
		if err != nil {
			return ""
		}
		return plain
	}
	// 旧版本未加密的明文
	return stored
}

// open 解密 k1: 载荷。
func (c *cipherBox) open(b64 string) string {
	if len(c.key) != 32 {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return ""
	}
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return ""
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(raw) < gcm.NonceSize() {
		return ""
	}
	nonce, body := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, body, nil)
	if err != nil {
		return ""
	}
	return string(plain)
}

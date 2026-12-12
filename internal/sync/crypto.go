// Package syncer 实现配置同步的加密信封与 WebDAV 传输（格式与旧版完全互通）。
package syncer

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"golang.org/x/crypto/pbkdf2"

	"github.com/ly215684/mssh/internal/model"
)

const (
	// iterations 是 PBKDF2-SHA256 迭代次数（与旧版一致）
	iterations = 100_000
	formatName = "mssh-sync"
)

// Encrypt 将同步载荷加密为信封结构。
func Encrypt(data model.SyncData, password string) (model.SyncEnvelope, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return model.SyncEnvelope{}, err
	}
	iv := make([]byte, 12)
	if _, err := rand.Read(iv); err != nil {
		return model.SyncEnvelope{}, err
	}
	plain, err := json.Marshal(data)
	if err != nil {
		return model.SyncEnvelope{}, err
	}

	gcm, err := newGCM(password, salt, iterations)
	if err != nil {
		return model.SyncEnvelope{}, err
	}
	// Go 的 Seal 输出密文 + 标签，这里拆开保存（与 Node 的 ciphertext / getAuthTag 一致）
	sealed := gcm.Seal(nil, iv, plain, nil)
	tag := sealed[len(sealed)-16:]
	ciphertext := sealed[:len(sealed)-16]

	return model.SyncEnvelope{
		Format:     formatName,
		Version:    1,
		Alg:        "aes-256-gcm",
		KDF:        "pbkdf2-sha256",
		Iterations: iterations,
		Salt:       base64.StdEncoding.EncodeToString(salt),
		IV:         base64.StdEncoding.EncodeToString(iv),
		Tag:        base64.StdEncoding.EncodeToString(tag),
		Data:       base64.StdEncoding.EncodeToString(ciphertext),
		CreatedAt:  time.Now().UnixMilli(),
	}, nil
}

// Decrypt 解密信封并校验同步载荷字段，同时返回明文 JSON（供按字段缺失语义合并）。
func Decrypt(raw, password string) (model.SyncData, []byte, error) {
	var envelope model.SyncEnvelope
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		return model.SyncData{}, nil, errors.New("文件格式不正确")
	}
	if envelope.Format != formatName || envelope.Version != 1 ||
		envelope.Salt == "" || envelope.IV == "" || envelope.Tag == "" || envelope.Data == "" {
		return model.SyncData{}, nil, errors.New("不是有效的 mssh 同步备份文件")
	}

	salt, err1 := base64.StdEncoding.DecodeString(envelope.Salt)
	iv, err2 := base64.StdEncoding.DecodeString(envelope.IV)
	tag, err3 := base64.StdEncoding.DecodeString(envelope.Tag)
	data, err4 := base64.StdEncoding.DecodeString(envelope.Data)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
		return model.SyncData{}, nil, errors.New("同步口令错误或文件已损坏")
	}

	iters := envelope.Iterations
	if iters <= 0 {
		iters = iterations
	}
	gcm, err := newGCM(password, salt, iters)
	if err != nil {
		return model.SyncData{}, nil, errors.New("同步口令错误或文件已损坏")
	}
	plain, err := gcm.Open(nil, iv, append(data, tag...), nil)
	if err != nil {
		return model.SyncData{}, nil, errors.New("同步口令错误或文件已损坏")
	}

	// 校验载荷字段（仅连接列表时不含设置）
	var check struct {
		Scope       string          `json:"scope"`
		Settings    json.RawMessage `json:"settings"`
		Connections json.RawMessage `json:"connections"`
		Groups      json.RawMessage `json:"groups"`
	}
	if err := json.Unmarshal(plain, &check); err != nil {
		return model.SyncData{}, nil, errors.New("同步口令错误或文件已损坏")
	}
	if !isJSONArray(check.Connections) || !isJSONArray(check.Groups) ||
		(check.Scope != "connections" && len(check.Settings) == 0) {
		return model.SyncData{}, nil, errors.New("备份内容不完整")
	}

	var payload model.SyncData
	if err := json.Unmarshal(plain, &payload); err != nil {
		return model.SyncData{}, nil, errors.New("备份内容不完整")
	}
	return payload, plain, nil
}

// newGCM 由口令与盐派生密钥并创建 AES-256-GCM。
func newGCM(password string, salt []byte, iters int) (cipher.AEAD, error) {
	key := pbkdf2.Key([]byte(password), salt, iters, 32, sha256.New)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// isJSONArray 判断原始 JSON 是否为数组（缺失或 null 视为不合法）。
func isJSONArray(raw json.RawMessage) bool {
	for _, b := range raw {
		switch b {
		case ' ', '\t', '\r', '\n':
			continue
		case '[':
			return true
		default:
			return false
		}
	}
	return false
}

package syncer

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ly215684/mssh/internal/model"
	"github.com/ly215684/mssh/internal/netproxy"
)

// requestTimeout 是单次 WebDAV 请求超时（与旧版一致）。
const requestTimeout = 30 * time.Second

// RequirePassword 校验同步口令非空。
func RequirePassword(password string) error {
	if strings.TrimSpace(password) == "" {
		return errors.New("请先设置同步口令")
	}
	return nil
}

// Validate 校验 WebDAV 配置。
func Validate(webdav model.WebDavSettings) error {
	if strings.TrimSpace(webdav.URL) == "" {
		return errors.New("请填写 WebDAV 服务器地址")
	}
	lower := strings.ToLower(strings.TrimSpace(webdav.URL))
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return errors.New("WebDAV 地址需以 http:// 或 https:// 开头")
	}
	if strings.TrimSpace(webdav.FileName) == "" {
		return errors.New("请填写备份文件名")
	}
	return nil
}

// safeURL 仅编码非 ASCII 与空格，保留已编码的 % 序列。
func safeURL(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if r >= 0x21 && r <= 0x7E {
			b.WriteRune(r)
			continue
		}
		b.WriteString(url.PathEscape(string(r)))
	}
	return b.String()
}

// stripSlashes 去掉首尾斜杠。
func stripSlashes(value string) string {
	return strings.Trim(strings.TrimSpace(value), "/")
}

// dirURL 返回备份目录地址。
func dirURL(webdav model.WebDavSettings) string {
	base := strings.TrimRight(strings.TrimSpace(webdav.URL), "/")
	dir := stripSlashes(webdav.RemoteDir)
	if dir != "" {
		return safeURL(base + "/" + dir)
	}
	return safeURL(base)
}

// scopedFileName 让仅连接列表的备份使用独立文件名，避免覆盖完整备份。
func scopedFileName(fileName, scope string) string {
	if scope != "connections" {
		return fileName
	}
	dot := strings.LastIndex(fileName, ".")
	if dot > 0 {
		return fileName[:dot] + "-conns" + fileName[dot:]
	}
	return fileName + "-conns"
}

// fileURL 返回备份文件地址。
func fileURL(webdav model.WebDavSettings, scope string) string {
	return safeURL(dirURL(webdav) + "/" + stripSlashes(scopedFileName(webdav.FileName, scope)))
}

// authHeaders 生成 Basic 认证头。
func authHeaders(webdav model.WebDavSettings) map[string]string {
	if webdav.Username == "" && webdav.Password == "" {
		return map[string]string{}
	}
	token := base64.StdEncoding.EncodeToString([]byte(webdav.Username + ":" + webdav.Password))
	return map[string]string{"Authorization": "Basic " + token}
}

// davRequest 发起 WebDAV 请求并返回状态码与响应文本。
func davRequest(method, target string, headers map[string]string, body []byte) (int, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return 0, "", fmt.Errorf("网络请求失败：%v", err)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	resp, err := netproxy.NewClient(0).Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return 0, "", errors.New("请求超时，请检查网络或 WebDAV 地址")
		}
		return 0, "", fmt.Errorf("网络请求失败：%v", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return 0, "", fmt.Errorf("读取响应失败：%v", err)
	}
	return resp.StatusCode, string(raw), nil
}

// ensureDir 创建远程目录；已存在时多数 WebDAV 返回 405。
func ensureDir(webdav model.WebDavSettings) error {
	status, _, err := davRequest("MKCOL", dirURL(webdav), authHeaders(webdav), nil)
	if err != nil {
		return err
	}
	switch {
	case status == 200 || status == 201 || status == 405:
		return nil
	case status == 401 || status == 403:
		return errors.New("认证失败，请检查用户名/密码")
	case status == 409:
		return errors.New("远程父目录不存在")
	default:
		return fmt.Errorf("创建远程目录失败：HTTP %d", status)
	}
}

// TestWebDav 测试 WebDAV 连通性（不抛出异常，失败归一为 ok=false）。
func TestWebDav(webdav model.WebDavSettings) model.WebDavTestResult {
	if err := Validate(webdav); err != nil {
		return model.WebDavTestResult{OK: false, Message: err.Error()}
	}
	body := []byte(`<?xml version="1.0" encoding="utf-8"?>` +
		`<propfind xmlns="DAV:"><prop><resourcetype/></prop></propfind>`)
	headers := authHeaders(webdav)
	headers["Depth"] = "0"
	headers["Content-Type"] = "application/xml"

	status, _, err := davRequest("PROPFIND", dirURL(webdav), headers, body)
	if err != nil {
		return model.WebDavTestResult{OK: false, Message: err.Error()}
	}
	switch {
	case status == 200 || status == 207:
		return model.WebDavTestResult{OK: true, Message: "连接成功", Status: status}
	case status == 404:
		return model.WebDavTestResult{OK: true, Message: "目录不存在，上传时将自动创建", Status: status}
	case status == 401 || status == 403:
		return model.WebDavTestResult{OK: false, Message: "认证失败，请检查用户名/密码", Status: status}
	default:
		return model.WebDavTestResult{OK: false, Message: fmt.Sprintf("服务器返回 HTTP %d", status), Status: status}
	}
}

// Upload 加密并上传配置到 WebDAV。
func Upload(password string, webdav model.WebDavSettings, scope string, data model.SyncData) (model.SyncUploadResult, error) {
	if err := RequirePassword(password); err != nil {
		return model.SyncUploadResult{}, err
	}
	if err := Validate(webdav); err != nil {
		return model.SyncUploadResult{}, err
	}

	envelope, err := Encrypt(data, password)
	if err != nil {
		return model.SyncUploadResult{}, err
	}
	raw, err := json.Marshal(envelope)
	if err != nil {
		return model.SyncUploadResult{}, err
	}
	if err := ensureDir(webdav); err != nil {
		return model.SyncUploadResult{}, err
	}

	headers := authHeaders(webdav)
	headers["Content-Type"] = "application/json"
	status, _, err := davRequest(http.MethodPut, fileURL(webdav, scope), headers, raw)
	if err != nil {
		return model.SyncUploadResult{}, err
	}
	switch {
	case status == 401 || status == 403:
		return model.SyncUploadResult{}, errors.New("认证失败，请检查用户名/密码")
	case status < 200 || status >= 300:
		return model.SyncUploadResult{}, fmt.Errorf("上传失败：HTTP %d", status)
	}

	return model.SyncUploadResult{
		Connections: len(data.Connections),
		Groups:      len(data.Groups),
		Bytes:       int64(len(raw)),
	}, nil
}

// Download 从 WebDAV 下载并解密配置，返回解密后的载荷与明文 JSON。
func Download(password string, webdav model.WebDavSettings, scope string) (model.SyncData, []byte, error) {
	if err := RequirePassword(password); err != nil {
		return model.SyncData{}, nil, err
	}
	if err := Validate(webdav); err != nil {
		return model.SyncData{}, nil, err
	}

	status, body, err := davRequest(http.MethodGet, fileURL(webdav, scope), authHeaders(webdav), nil)
	if err != nil {
		return model.SyncData{}, nil, err
	}
	switch {
	case status == 404:
		return model.SyncData{}, nil, errors.New("云端暂无备份文件，请先上传")
	case status == 401 || status == 403:
		return model.SyncData{}, nil, errors.New("认证失败，请检查用户名/密码")
	case status < 200 || status >= 300:
		return model.SyncData{}, nil, fmt.Errorf("下载失败：HTTP %d", status)
	}
	return Decrypt(body, password)
}

// Package netproxy 解析系统代理设置（环境变量 / Windows 注册表 / macOS scutil），
// 供主进程内的 HTTP 客户端使用（AI 对话与 WebDAV 同步），
// 与旧版使用 Chromium 网络栈（自动遵循系统代理）的行为对齐。
package netproxy

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// proxyConfig 是平台系统代理配置。
type proxyConfig struct {
	url    *url.URL
	bypass []string
}

var (
	proxyOnce sync.Once
	proxyCfg  *proxyConfig
)

// systemProxy 读取一次平台代理设置。
func systemProxy() *proxyConfig {
	proxyOnce.Do(func() { proxyCfg = loadSystemProxy() })
	return proxyCfg
}

// ProxyFor 返回请求应使用的代理：环境变量优先（含 NO_PROXY），其次平台系统代理。
func ProxyFor(req *http.Request) (*url.URL, error) {
	if u, err := http.ProxyFromEnvironment(req); err != nil || u != nil {
		return u, err
	}
	cfg := systemProxy()
	if cfg == nil || cfg.url == nil {
		return nil, nil
	}
	host := req.URL.Hostname()
	if bypassMatch(host, envBypassList()) || bypassMatch(host, cfg.bypass) {
		return nil, nil
	}
	return cfg.url, nil
}

// Transport 返回使用系统代理的传输层（连接超时与旧版一致）。
func Transport() *http.Transport {
	return &http.Transport{
		Proxy: ProxyFor,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 120 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   4,
	}
}

// NewClient 返回使用系统代理的客户端；timeout 为整体超时（0 表示不限制）。
func NewClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: Transport(), Timeout: timeout}
}

// envBypassList 返回 NO_PROXY 中的绕过列表。
func envBypassList() []string {
	for _, key := range []string{"NO_PROXY", "no_proxy"} {
		if v := os.Getenv(key); v != "" {
			return strings.Split(v, ",")
		}
	}
	return nil
}

// bypassMatch 判断主机是否命中绕过列表（支持 *、.domain、host:port 写法）。
func bypassMatch(host string, list []string) bool {
	host = strings.ToLower(host)
	for _, raw := range list {
		entry := strings.ToLower(strings.TrimSpace(raw))
		if entry == "" || entry == "<local>" {
			continue
		}
		if entry == "*" {
			return true
		}
		// 去掉端口（ProxyOverride 可能形如 host:port）
		if i := strings.LastIndex(entry, ":"); i > 0 && !strings.Contains(entry, "]") {
			if _, err := strconv.Atoi(entry[i+1:]); err == nil {
				entry = entry[:i]
			}
		}
		entry = strings.TrimPrefix(entry, ".")
		if host == entry || strings.HasSuffix(host, "."+entry) {
			return true
		}
	}
	return false
}

// parseProxyURL 把 "host:port" 或带协议的地址解析为 URL。
func parseProxyURL(address string) *url.URL {
	address = strings.TrimSpace(address)
	if address == "" {
		return nil
	}
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return nil
	}
	return u
}

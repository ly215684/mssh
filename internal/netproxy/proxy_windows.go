//go:build windows

package netproxy

import (
	"net/url"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// loadSystemProxy 读取 Windows「Internet 选项」中的代理设置。
func loadSystemProxy() *proxyConfig {
	key, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer key.Close()

	enabled, _, err := key.GetIntegerValue("ProxyEnable")
	if err != nil || enabled == 0 {
		return nil
	}
	server, _, err := key.GetStringValue("ProxyServer")
	if err != nil || strings.TrimSpace(server) == "" {
		return nil
	}

	cfg := &proxyConfig{url: parseProxyServer(server)}
	if bypass, _, err := key.GetStringValue("ProxyOverride"); err == nil {
		cfg.bypass = strings.Split(bypass, ";")
	}
	return cfg
}

// parseProxyServer 解析 ProxyServer：可能是 "host:port" 或 "http=host:port;https=host:port"。
func parseProxyServer(server string) *url.URL {
	server = strings.TrimSpace(server)
	chosen := server
	if strings.Contains(server, "=") {
		chosen = ""
		for _, part := range strings.Split(server, ";") {
			kv := strings.SplitN(part, "=", 2)
			if len(kv) != 2 {
				continue
			}
			proto := strings.ToLower(strings.TrimSpace(kv[0]))
			value := strings.TrimSpace(kv[1])
			if value == "" {
				continue
			}
			if proto == "https" {
				chosen = value
				break
			}
			if chosen == "" {
				chosen = value
			}
		}
	}
	return parseProxyURL(chosen)
}

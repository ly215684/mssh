//go:build !windows && !darwin

package netproxy

// loadSystemProxy 在 Linux 等平台只使用环境变量代理（由 http.ProxyFromEnvironment 处理）。
func loadSystemProxy() *proxyConfig {
	return nil
}

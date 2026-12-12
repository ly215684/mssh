//go:build darwin

package netproxy

import (
	"net"
	"os/exec"
	"strings"
)

// loadSystemProxy 读取 macOS 系统代理（scutil --proxy）。
func loadSystemProxy() *proxyConfig {
	out, err := exec.Command("scutil", "--proxy").Output()
	if err != nil {
		return nil
	}
	fields := make(map[string]string)
	for _, line := range strings.Split(string(out), "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		fields[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
	}

	pick := func(prefix string) string {
		if fields[prefix+"Enable"] != "1" {
			return ""
		}
		host := fields[prefix+"Proxy"]
		if host == "" {
			return ""
		}
		if port := fields[prefix+"Port"]; port != "" {
			return net.JoinHostPort(host, port)
		}
		return host
	}

	address := pick("HTTPS")
	if address == "" {
		address = pick("HTTP")
	}
	return &proxyConfig{url: parseProxyURL(address)}
}

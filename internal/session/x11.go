package session

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// x11Request 是 "x11-req" 通道请求的载荷（RFC 4254 §6.3.1）。
type x11Request struct {
	SingleConnection bool
	AuthProtocol     string
	AuthCookie       string
	ScreenNumber     uint32
}

// requestX11 请求服务器为该会话开启 X11 转发（single=false 允许同一会话多次转发）。
func requestX11(sess *ssh.Session) error {
	cookie := make([]byte, 16)
	if _, err := rand.Read(cookie); err != nil {
		return err
	}
	ok, err := sess.SendRequest("x11-req", true, ssh.Marshal(x11Request{
		SingleConnection: false,
		AuthProtocol:     "MIT-MAGIC-COOKIE-1",
		AuthCookie:       hex.EncodeToString(cookie),
		ScreenNumber:     0,
	}))
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("服务器拒绝了 X11 转发请求")
	}
	return nil
}

// x11Forwarder 把远端回连的 X 通道桥接到本地 X 服务器，并保证错误提示每会话只发一次。
type x11Forwarder struct {
	client  *ssh.Client
	display string
	onError func()
	once    sync.Once
}

// newX11Forwarder 创建转发器，onError 在本地 X 服务器不可达时调用（只调用一次）。
func newX11Forwarder(client *ssh.Client, display string, onError func()) *x11Forwarder {
	return &x11Forwarder{client: client, display: display, onError: onError}
}

// NotifyError 发出一次"本地 X 服务器不可达"提示。
func (f *x11Forwarder) NotifyError() {
	f.once.Do(f.onError)
}

// Probe 主动探测本地 X 服务器，尽早提示而不是等用户启动 GUI 程序才失败。
func (f *x11Forwarder) Probe() {
	go func() {
		network, addr := resolveX11Target(f.display)
		conn, err := net.DialTimeout(network, addr, 3*time.Second)
		if err != nil {
			f.NotifyError()
			return
		}
		conn.Close()
	}()
}

// Start 接受服务器发起的 x11 通道并逐条桥接到本地 X 服务器。
func (f *x11Forwarder) Start() {
	channels := f.client.HandleChannelOpen("x11")
	go func() {
		for newChannel := range channels {
			channel, requests, err := newChannel.Accept()
			if err != nil {
				continue
			}
			go ssh.DiscardRequests(requests)
			go f.bridge(channel)
		}
	}()
}

// bridge 在 SSH 通道与本地 X 服务器之间双向转发。
func (f *x11Forwarder) bridge(channel ssh.Channel) {
	network, addr := resolveX11Target(f.display)
	conn, err := net.DialTimeout(network, addr, 3*time.Second)
	if err != nil {
		channel.Close()
		f.NotifyError()
		return
	}
	go func() {
		_, _ = io.Copy(conn, channel)
		conn.Close()
	}()
	go func() {
		_, _ = io.Copy(channel, conn)
		channel.Close()
	}()
}

// resolveX11Target 解析 DISPLAY 形式的本地 X 服务器地址（[主机]:显示号[.屏幕]），
// 端口 = 6000 + 显示号。Windows 恒走 TCP（VcXsrv/Xming 监听 TCP 6000+）；
// POSIX 下本机地址（空 / localhost / unix）走 /tmp/.X11-unix/X<n> socket，其余走 TCP。
func resolveX11Target(display string) (network string, addr string) {
	raw := strings.TrimSpace(display)
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv("DISPLAY"))
	}
	if raw == "" {
		raw = ":0"
	}

	host := ""
	num := 0
	if idx := strings.Index(raw, ":"); idx >= 0 {
		host = raw[:idx]
		rest := raw[idx+1:]
		if dot := strings.Index(rest, "."); dot >= 0 {
			rest = rest[:dot]
		}
		num, _ = strconv.Atoi(rest)
	}

	if runtime.GOOS != "windows" && (host == "" || host == "localhost" || host == "unix") {
		return "unix", fmt.Sprintf("/tmp/.X11-unix/X%d", num)
	}
	if host == "" || host == "unix" {
		host = "127.0.0.1"
	}
	return "tcp", fmt.Sprintf("%s:%d", host, 6000+num)
}

// x11TargetLabel 返回供错误提示展示的 X 服务器地址文本。
func x11TargetLabel(display string) string {
	_, addr := resolveX11Target(display)
	return addr
}

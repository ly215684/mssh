// mssh 是基于 Go + MyGo 的 SSH / SFTP / Telnet / VNC 客户端。
package main

import (
	"log"
	"path/filepath"

	"github.com/egoist/mygo"

	"github.com/ly215684/mssh/internal/api"
	"github.com/ly215684/mssh/internal/store"
)

// dataDir 返回数据目录 ~/.ssh-hub（与旧版 Electron 版一致）。
func dataDir() string {
	home, err := mygo.App.Path(mygo.PathHome)
	if err != nil {
		log.Printf("读取主目录失败：%v", err)
		return ".ssh-hub"
	}
	return filepath.Join(home, ".ssh-hub")
}

func main() {
	app := api.New(store.New(dataDir()))

	mygo.BindAs("App", app.App)
	mygo.BindAs("Config", app.Config)
	mygo.BindAs("Local", app.Local)
	mygo.BindAs("Ssh", app.Ssh)
	mygo.BindAs("Sftp", app.Sftp)
	mygo.BindAs("Ai", app.Ai)
	mygo.BindAs("Sync", app.Sync)
	mygo.BindAs("Update", app.Update)

	// 退出前断开会话，让服务器端立即回收（含系统注销/关机场景，需同步完成）
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { app.Close() })

	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:           "mssh",
			URL:             "/",
			Width:           1280,
			Height:          800,
			MinWidth:        960,
			MinHeight:       600,
			Frameless:       true,
			BackgroundColor: "#0b0f0c",
			AutoHideMenuBar: true,
		})
		mygo.BindWindowControls()
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
	app.Close()
}

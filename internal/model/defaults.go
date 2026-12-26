package model

// DefaultToolbarItems 是终端工具栏的默认按钮（顺序即渲染顺序）。
var DefaultToolbarItems = []ToolbarItemState{
	{ID: "ai", Enabled: true},
	{ID: "docker", Enabled: true},
	{ID: "cron", Enabled: true},
	{ID: "monitor", Enabled: true},
	{ID: "firewall", Enabled: true},
	{ID: "system", Enabled: true},
	{ID: "sftp", Enabled: true},
}

// DefaultHighlightPalette 是终端关键词高亮的默认配色池（与前端保持一致）。
var DefaultHighlightPalette = []string{
	"#f87171", "#fbbf24", "#34d399", "#38bdf8",
	"#c084fc", "#f472b6", "#facc15", "#2dd4bf",
}

// NormalizeHighlight 归一化关键词高亮配置：配色池为空时回退默认，关键词确保为非 nil 切片。
func NormalizeHighlight(h TerminalHighlightSettings) TerminalHighlightSettings {
	if len(h.Palette) == 0 {
		h.Palette = append([]string{}, DefaultHighlightPalette...)
	}
	if h.Keywords == nil {
		h.Keywords = []string{}
	}
	return h
}

// DefaultSettings 返回一份全新的默认设置（嵌套对象均为独立副本）。
func DefaultSettings() AppSettings {
	return AppSettings{
		Language:       "zh-CN",
		Theme:          "dark",
		RestoreSession: false,
		AutoUpdate:     false,
		Terminal: TerminalSettings{
			FontFamily:      "'Cascadia Mono', Consolas, 'Courier New', monospace",
			FontSize:        14,
			CursorStyle:     "block",
			CursorBlink:     true,
			Scrollback:      5000,
			BellStyle:       "none",
			EditorMaxSizeMB: 2,
			Highlight: TerminalHighlightSettings{
				Enabled:  false,
				Palette:  append([]string{}, DefaultHighlightPalette...),
				Keywords: []string{},
			},
		},
		Toolbar: NormalizeToolbar(nil),
		SSH: SshSettings{
			KeepaliveInterval:      30,
			ConnectTimeout:         15,
			Compression:            false,
			AutoReconnect:          true,
			TransferConcurrency:    4,
			TransferSpeedLimitKBps: 0,
			X11Display:             "",
		},
		AI: AiSettings{
			Provider:     "deepseek",
			APIKey:       "",
			BaseURL:      "https://api.deepseek.com/v1",
			Model:        "deepseek-chat",
			Mode:         "chat",
			ApprovalMode: "manual",
			SystemPrompt: "你是一名经验丰富的 Linux 运维与开发专家，内置在 SSH 客户端 mssh 中。" +
				"请简洁、准确地回答问题；涉及命令时优先给出可直接复制执行的代码块，" +
				"并注明适用场景与风险。回答使用与用户提问相同的语言。",
		},
		Sync: SyncSettings{
			Password: "",
			WebDav: WebDavSettings{
				URL:       "",
				Username:  "",
				Password:  "",
				RemoteDir: "mssh-sync",
				FileName:  "mssh-sync.mssh",
			},
		},
	}
}

// NormalizeToolbar 归一化工具栏配置：过滤未知/重复 id，补齐缺失项（默认启用）。
func NormalizeToolbar(toolbar *ToolbarSettings) ToolbarSettings {
	known := make(map[string]bool, len(DefaultToolbarItems))
	for _, it := range DefaultToolbarItems {
		known[it.ID] = true
	}
	seen := make(map[string]bool, len(DefaultToolbarItems))
	items := make([]ToolbarItemState, 0, len(DefaultToolbarItems))
	if toolbar != nil {
		for _, it := range toolbar.Items {
			if !known[it.ID] || seen[it.ID] {
				continue
			}
			seen[it.ID] = true
			items = append(items, ToolbarItemState{ID: it.ID, Enabled: it.Enabled})
		}
	}
	for _, def := range DefaultToolbarItems {
		if !seen[def.ID] {
			items = append(items, def)
		}
	}
	return ToolbarSettings{Items: items}
}

package ai

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ly215684/mssh/internal/model"
	"github.com/ly215684/mssh/internal/session"
)

const (
	// maxOutput 是工具输出最大长度（字符），避免撑爆模型上下文
	maxOutput = 20_000
	// maxWrite 是 write_file 内容最大长度（字符）
	maxWrite = 1024 * 1024
	// maxEntries 是 list_directory 最多返回条目数
	maxEntries = 500
)

// mcpTool 是一个 MCP 工具定义（needsApproval 为本应用扩展）。
type mcpTool struct {
	Name          string
	Description   string
	InputSchema   map[string]any
	NeedsApproval bool
}

// mcpTools 是代理模式可用的 8 个工具（描述与 JSON Schema 与旧版一致）。
var mcpTools = []mcpTool{
	{
		Name: "run_command",
		Description: "在远程服务器上执行一条非交互式 shell 命令，返回退出码、stdout 和 stderr。" +
			"执行前会展示给用户确认。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command": map[string]any{"type": "string", "description": "要执行的 shell 命令"},
				"timeout": map[string]any{
					"type":        "number",
					"description": "超时时间（秒），默认 60，最大 300",
				},
			},
			"required":             []string{"command"},
			"additionalProperties": false,
		},
		NeedsApproval: true,
	},
	{
		Name:        "read_file",
		Description: "读取远程服务器上的文本文件内容（超大或二进制文件会失败）。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string", "description": "远程文件绝对路径或相对当前目录的路径"},
			},
			"required":             []string{"path"},
			"additionalProperties": false,
		},
	},
	{
		Name:        "list_directory",
		Description: "列出远程服务器上某个目录的文件与子目录。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string", "description": "目录路径，默认当前目录 \".\""},
			},
			"additionalProperties": false,
		},
	},
	{
		Name: "write_file",
		Description: "将文本内容写入远程服务器上的文件（覆盖已有内容，不存在则创建）。" +
			"执行前会展示给用户确认。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":    map[string]any{"type": "string", "description": "远程文件路径"},
				"content": map[string]any{"type": "string", "description": "要写入的完整文本内容"},
			},
			"required":             []string{"path", "content"},
			"additionalProperties": false,
		},
		NeedsApproval: true,
	},
	{
		Name: "start_interactive_session",
		Description: "在远程服务器上启动一条需要持续输入的命令（如 sudo 密码提示、apt 确认、read -p、mysql/redis REPL、top/vim 等全屏程序），" +
			"返回 sessionId 与初始输出。后续用 send_interactive_input 输入、read_interactive_output 读取，用完调用 close_interactive_session。" +
			"会话在本轮 AI 对话结束后自动关闭。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command": map[string]any{"type": "string", "description": "要执行的 shell 命令"},
				"term":    map[string]any{"type": "string", "description": "终端类型，默认 xterm-256color"},
				"cols":    map[string]any{"type": "number", "description": "终端列数（20-300），默认 120"},
				"rows":    map[string]any{"type": "number", "description": "终端行数（5-100），默认 40"},
				"waitMs": map[string]any{
					"type":        "number",
					"description": "启动后等待初始输出的最长时间（毫秒，0-15000），默认 800",
				},
			},
			"required":             []string{"command"},
			"additionalProperties": false,
		},
		NeedsApproval: true,
	},
	{
		Name: "send_interactive_input",
		Description: "向已启动的交互式会话写入文本或按键（如回车、Ctrl+C、方向键），返回自上次读取以来的新增输出。" +
			"每次输入都会单独展示给用户确认。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"sessionId": map[string]any{"type": "string", "description": "start_interactive_session 返回的会话 id"},
				"text":      map[string]any{"type": "string", "description": "按原样写入的文本（可为空）"},
				"keys": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string", "enum": session.InteractiveKeyNames()},
					"description": "要发送的按键（可多选），与 text 按顺序拼接后写入",
				},
				"waitMs": map[string]any{
					"type":        "number",
					"description": "写入后等待输出的最长时间（毫秒，0-10000），默认 800",
				},
			},
			"required":             []string{"sessionId"},
			"additionalProperties": false,
		},
		NeedsApproval: true,
	},
	{
		Name: "read_interactive_output",
		Description: "读取交互式会话的输出。mode=delta（默认）返回自上次读取以来的新增文本；" +
			"mode=screen 返回当前屏幕的纯文本快照，适合 top / vim 等全屏程序。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"sessionId": map[string]any{"type": "string", "description": "交互式会话 id"},
				"mode": map[string]any{
					"type":        "string",
					"enum":        []string{"delta", "screen"},
					"description": "delta=新增输出；screen=当前屏幕快照",
				},
				"waitMs": map[string]any{
					"type":        "number",
					"description": "读取前等待新输出的最长时间（毫秒，0-15000），默认 0",
				},
			},
			"required":             []string{"sessionId"},
			"additionalProperties": false,
		},
	},
	{
		Name:        "close_interactive_session",
		Description: "关闭交互式会话（先发送 Ctrl+C，再终止通道），返回关闭前的最终输出。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"sessionId": map[string]any{"type": "string", "description": "要关闭的交互式会话 id"},
			},
			"required":             []string{"sessionId"},
			"additionalProperties": false,
		},
		NeedsApproval: true,
	},
}

// toolNeedsApproval 按工具名查询是否需要用户确认（未知工具按需确认处理）。
func toolNeedsApproval(name string) bool {
	for _, t := range mcpTools {
		if t.Name == name {
			return t.NeedsApproval
		}
	}
	return true
}

// openAITools 把 MCP 工具定义转换为 OpenAI tools 声明。
func openAITools() []openAITool {
	tools := make([]openAITool, 0, len(mcpTools))
	for _, t := range mcpTools {
		tools = append(tools, openAITool{
			Type: "function",
			Function: openAIToolFunction{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  t.InputSchema,
			},
		})
	}
	return tools
}

// toolExecResult 是工具执行结果。
type toolExecResult struct {
	text      string
	isError   bool
	sessionID string
}

// truncate 截断过长输出并附加提示。
func truncate(text string) string {
	runes := []rune(text)
	if len(runes) <= maxOutput {
		return text
	}
	return fmt.Sprintf("%s\n…（输出过长，已截断，共 %d 字符）", string(runes[:maxOutput]), len(runes))
}

// strArg 读取必填字符串参数。
func strArg(args map[string]any, key string) (string, error) {
	v, ok := args[key].(string)
	if !ok || strings.TrimSpace(v) == "" {
		return "", fmt.Errorf("参数 %s 必须是非空字符串", key)
	}
	return v, nil
}

// numArg 读取数字参数（缺省返回 def）。
func numArg(args map[string]any, key string, def float64) float64 {
	switch v := args[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	}
	return def
}

// strArgOpt 读取可选字符串参数。
func strArgOpt(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return v
}

// interactiveStatus 返回交互式会话状态描述。
func interactiveStatus(r session.InteractiveResult) string {
	if r.Running {
		return "运行中"
	}
	if r.ExitCode == nil {
		return "已结束（退出码 未知）"
	}
	return fmt.Sprintf("已结束（退出码 %d）", *r.ExitCode)
}

// formatInteractiveOutput 生成交互式会话输出文本（delta / screen 通用）。
func formatInteractiveOutput(r session.InteractiveResult) string {
	if r.Mode == "screen" {
		out := strings.TrimSpace(r.Output)
		if out == "" {
			out = "（空屏幕）"
		}
		return fmt.Sprintf("会话 %s（%s）\n屏幕快照:\n%s", r.ID, interactiveStatus(r), out)
	}
	out := strings.TrimSpace(r.Output)
	if out == "" {
		out = "（无新增输出）"
	}
	parts := []string{
		fmt.Sprintf("会话 %s（%s）", r.ID, interactiveStatus(r)),
		"新增输出:\n" + out,
	}
	if r.Truncated {
		parts = append(parts, "（输出过长，仅保留最近部分）")
	}
	return strings.Join(parts, "\n")
}

// executeTool 执行工具，返回给模型的文本与是否为错误。
func (s *Service) executeTool(sessionID, name string, args map[string]any) (toolExecResult, error) {
	switch name {
	case "run_command":
		command, err := strArg(args, "command")
		if err != nil {
			return toolExecResult{}, err
		}
		command = strings.TrimSpace(command)
		seconds := int(numArg(args, "timeout", 60))
		if seconds < 1 {
			seconds = 1
		}
		if seconds > 300 {
			seconds = 300
		}
		res, err := s.execWithTimeout(sessionID, command, time.Duration(seconds)*time.Second)
		if err != nil {
			return toolExecResult{}, err
		}
		parts := []string{fmt.Sprintf("退出码: %d", res.Code)}
		if strings.TrimSpace(res.Stdout) != "" {
			parts = append(parts, "stdout:\n"+strings.TrimRight(res.Stdout, "\n"))
		}
		if strings.TrimSpace(res.Stderr) != "" {
			parts = append(parts, "stderr:\n"+strings.TrimRight(res.Stderr, "\n"))
		}
		if strings.TrimSpace(res.Stdout) == "" && strings.TrimSpace(res.Stderr) == "" {
			parts = append(parts, "（无输出）")
		}
		return toolExecResult{text: truncate(strings.Join(parts, "\n\n")), isError: res.Code != 0}, nil

	case "read_file":
		path, err := strArg(args, "path")
		if err != nil {
			return toolExecResult{}, err
		}
		content, err := s.sftp.ReadFile(sessionID, path)
		if err != nil {
			return toolExecResult{}, err
		}
		return toolExecResult{text: truncate(content)}, nil

	case "list_directory":
		path := strings.TrimSpace(strArgOpt(args, "path"))
		if path == "" {
			path = "."
		}
		entries, err := s.sftp.List(sessionID, path)
		if err != nil {
			return toolExecResult{}, err
		}
		shown := entries
		if len(shown) > maxEntries {
			shown = shown[:maxEntries]
		}
		lines := make([]string, 0, len(shown)+1)
		for _, e := range shown {
			kind := "-"
			if e.IsDir {
				kind = "d"
			} else if e.Symlink {
				kind = "l"
			}
			lines = append(lines, fmt.Sprintf("%s %10d  %s", kind, e.Size, e.Name))
		}
		if len(entries) > len(shown) {
			lines = append(lines, fmt.Sprintf("…（共 %d 项，仅显示前 %d 项）", len(entries), len(shown)))
		}
		return toolExecResult{
			text: truncate(fmt.Sprintf("目录 %s（%d 项）:\n%s", path, len(entries), strings.Join(lines, "\n"))),
		}, nil

	case "write_file":
		path, err := strArg(args, "path")
		if err != nil {
			return toolExecResult{}, err
		}
		content := strArgOpt(args, "content")
		if len([]rune(content)) > maxWrite {
			return toolExecResult{}, fmt.Errorf("写入内容过长（%d 字符），超过上限 %d 字符",
				len([]rune(content)), maxWrite)
		}
		if err := s.sftp.WriteFile(sessionID, path, content, ""); err != nil {
			return toolExecResult{}, err
		}
		return toolExecResult{
			text: fmt.Sprintf("已写入 %d 字节到 %s", len([]byte(content)), path),
		}, nil

	case "start_interactive_session":
		command, err := strArg(args, "command")
		if err != nil {
			return toolExecResult{}, err
		}
		command = strings.TrimSpace(command)
		opts := session.InteractiveStartOptions{
			Term:      strArgOpt(args, "term"),
			Cols:      int(numArg(args, "cols", 120)),
			Rows:      int(numArg(args, "rows", 40)),
			WaitMs:    int(numArg(args, "waitMs", 800)),
			WaitMsSet: true,
		}
		r, err := s.interactive.Start(sessionID, command, opts)
		if err != nil {
			return toolExecResult{}, err
		}
		initial := strings.TrimSpace(r.Output)
		if initial == "" {
			initial = "（暂无输出）"
		}
		parts := []string{
			"会话已启动",
			"sessionId: " + r.ID,
			"命令: " + command,
			"状态: " + interactiveStatus(r),
			"初始输出:\n" + initial,
		}
		if r.Truncated {
			parts = append(parts, "（输出过长，仅保留最近部分）")
		}
		return toolExecResult{text: truncate(strings.Join(parts, "\n")), sessionID: r.ID}, nil

	case "send_interactive_input":
		sessionID, err := strArg(args, "sessionId")
		if err != nil {
			return toolExecResult{}, err
		}
		text := strArgOpt(args, "text")
		keys := make([]string, 0, 4)
		if raw, ok := args["keys"].([]any); ok {
			for _, v := range raw {
				if k, ok := v.(string); ok {
					keys = append(keys, k)
				}
			}
		}
		if text == "" && len(keys) == 0 {
			return toolExecResult{}, errors.New("参数 text 与 keys 至少需要提供一个")
		}
		r, err := s.interactive.Send(sessionID, text, keys, int(numArg(args, "waitMs", 800)))
		if err != nil {
			return toolExecResult{}, err
		}
		return toolExecResult{text: truncate(formatInteractiveOutput(r))}, nil

	case "read_interactive_output":
		sessionID, err := strArg(args, "sessionId")
		if err != nil {
			return toolExecResult{}, err
		}
		mode := "delta"
		if strArgOpt(args, "mode") == "screen" {
			mode = "screen"
		}
		r, err := s.interactive.Read(sessionID, int(numArg(args, "waitMs", 0)), mode)
		if err != nil {
			return toolExecResult{}, err
		}
		return toolExecResult{text: truncate(formatInteractiveOutput(r))}, nil

	case "close_interactive_session":
		sessionID, err := strArg(args, "sessionId")
		if err != nil {
			return toolExecResult{}, err
		}
		r, err := s.interactive.Close(sessionID)
		if err != nil {
			return toolExecResult{}, err
		}
		exit := "未知"
		if r.ExitCode != nil {
			exit = fmt.Sprintf("%d", *r.ExitCode)
		}
		final := strings.TrimSpace(r.Output)
		if final == "" {
			final = "（无输出）"
		}
		parts := []string{
			fmt.Sprintf("会话 %s 已关闭", r.ID),
			"退出码: " + exit,
			"最终输出:\n" + final,
		}
		return toolExecResult{text: truncate(strings.Join(parts, "\n"))}, nil
	}

	return toolExecResult{}, fmt.Errorf("未知工具：%s", name)
}

// execWithTimeout 带超时执行命令（超时后底层命令仍会继续，但不再等待）。
func (s *Service) execWithTimeout(sessionID, command string, timeout time.Duration) (model.ExecResult, error) {
	type outcome struct {
		result model.ExecResult
		err    error
	}
	ch := make(chan outcome, 1)
	go func() {
		r, err := s.sessions.Exec(sessionID, command)
		ch <- outcome{result: r, err: err}
	}()
	select {
	case v := <-ch:
		return v.result, v.err
	case <-time.After(timeout):
		return model.ExecResult{}, fmt.Errorf("命令执行超时（%ds）", int(timeout/time.Second))
	}
}

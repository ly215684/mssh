// Package events 声明主进程推送给渲染进程的事件。
// 事件名与载荷字段与旧版 Electron IPC 保持一致，前端 apiBridge 负责过滤与分发。
package events

import (
	"github.com/egoist/mygo"

	"github.com/ly215684/mssh/internal/model"
)

// SshData 是终端输出增量（已做 UTF-8 边界对齐）。
type SshData struct {
	SessionID string `json:"sessionId"`
	Data      string `json:"data"`
}

// SshExit 是会话退出，reason 为可读的断开原因。
type SshExit struct {
	SessionID string `json:"sessionId"`
	Reason    string `json:"reason"`
}

// SshStreamData 是流式命令输出，kind 为 stdout / stderr。
type SshStreamData struct {
	StreamID string `json:"streamId"`
	Data     string `json:"data"`
	Kind     string `json:"kind"`
}

// SshStreamClose 是流式命令结束，code 为退出码。
type SshStreamClose struct {
	StreamID string `json:"streamId"`
	Code     int    `json:"code"`
}

// SshX11Error 是 X11 转发中本地 X 服务器不可达的通知。
type SshX11Error struct {
	SessionID string `json:"sessionId"`
	Target    string `json:"target"`
}

// AiDelta 是模型输出的增量文本。
type AiDelta struct {
	ReqID string `json:"reqId"`
	Delta string `json:"delta"`
}

// AiDone 是一次 AI 请求正常结束（含用户主动中止）。
type AiDone struct {
	ReqID string `json:"reqId"`
}

// AiError 是一次 AI 请求失败。
type AiError struct {
	ReqID   string `json:"reqId"`
	Message string `json:"message"`
}

// AiTool 是模型请求调用 MCP 工具（等待用户确认或已开始执行）。
type AiTool struct {
	ReqID string           `json:"reqId"`
	Call  model.AiToolCall `json:"call"`
}

// AiToolResult 是工具调用结果（按 toolCallId 更新卡片）。
type AiToolResult struct {
	ReqID      string `json:"reqId"`
	ToolCallID string `json:"toolCallId"`
	Status     string `json:"status"`
	Output     string `json:"output"`
}

var (
	// SshDataEvent 推送终端输出。
	SshDataEvent = mygo.NewEvent[SshData]("ssh-data")
	// SshExitEvent 推送会话退出。
	SshExitEvent = mygo.NewEvent[SshExit]("ssh-exit")
	// SshStreamDataEvent 推送流式命令输出。
	SshStreamDataEvent = mygo.NewEvent[SshStreamData]("ssh-stream-data")
	// SshStreamCloseEvent 推送流式命令结束。
	SshStreamCloseEvent = mygo.NewEvent[SshStreamClose]("ssh-stream-close")
	// SshX11ErrorEvent 推送 X11 转发失败提示。
	SshX11ErrorEvent = mygo.NewEvent[SshX11Error]("ssh-x11-error")
	// TransferProgressEvent 推送传输任务进度（载荷与 TransferItem 一致）。
	TransferProgressEvent = mygo.NewEvent[model.TransferItem]("transfer-progress")
	// SftpConflictRequestEvent 请求渲染进程弹出同名冲突询问。
	SftpConflictRequestEvent = mygo.NewEvent[model.ConflictRequest]("sftp-conflict-request")
	// AiDeltaEvent 推送模型输出增量。
	AiDeltaEvent = mygo.NewEvent[AiDelta]("ai-delta")
	// AiDoneEvent 推送请求结束。
	AiDoneEvent = mygo.NewEvent[AiDone]("ai-done")
	// AiErrorEvent 推送请求失败。
	AiErrorEvent = mygo.NewEvent[AiError]("ai-error")
	// AiToolEvent 推送工具调用（等待确认/开始执行）。
	AiToolEvent = mygo.NewEvent[AiTool]("ai-tool")
	// AiToolResultEvent 推送工具调用结果。
	AiToolResultEvent = mygo.NewEvent[AiToolResult]("ai-tool-result")
	// UpdateEventEvent 推送自动更新状态。
	UpdateEventEvent = mygo.NewEvent[model.UpdateEvent]("update-event")
)

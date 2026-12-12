package ai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/ly215684/mssh/internal/events"
	"github.com/ly215684/mssh/internal/model"
	"github.com/ly215684/mssh/internal/session"
	"github.com/ly215684/mssh/internal/sftp"
)

// noDataTimeout 是无任何增量的最长时间，超时中止本次请求。
const noDataTimeout = 120 * time.Second

// Service 实现 AI 对话与代理模式（流式 SSE + MCP 工具调用）。
type Service struct {
	sessions    *session.Manager
	sftp        *sftp.Service
	interactive *session.InteractiveManager
	settings    func() model.AppSettings

	mu        sync.Mutex
	requests  map[string]context.CancelFunc
	approvals map[string]chan bool
}

// New 创建 AI 服务。
func New(
	sessions *session.Manager,
	sftpSvc *sftp.Service,
	interactive *session.InteractiveManager,
	settings func() model.AppSettings,
) *Service {
	return &Service{
		sessions:    sessions,
		sftp:        sftpSvc,
		interactive: interactive,
		settings:    settings,
		requests:    make(map[string]context.CancelFunc),
		approvals:   make(map[string]chan bool),
	}
}

// Abort 中止一次对话；等待中的工具确认一律按拒绝处理，避免请求悬挂。
func (s *Service) Abort(reqID string) {
	s.mu.Lock()
	cancel := s.requests[reqID]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.rejectApprovals(reqID)
}

// ToolReply 处理用户对某个工具调用的允许/拒绝决定。
func (s *Service) ToolReply(reqID, toolCallID string, approved bool) {
	s.mu.Lock()
	ch := s.approvals[reqID+"\x00"+toolCallID]
	s.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- approved:
	default:
	}
}

// Test 做连通性测试（用设置页传入的配置）。
func Test(ai model.AiSettings) model.AiTestResult { return TestChat(ai) }

// Run 执行一次对话（阻塞到结束），结果经 ai-* 事件推送。
func (s *Service) Run(reqID string, payload model.AiStartPayload) {
	app := s.settings()

	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.requests[reqID] = cancel
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.requests, reqID)
		s.mu.Unlock()
		s.rejectApprovals(reqID)
	}()

	sp, err := normalize(app.AI)
	if err != nil {
		events.AiErrorEvent.Broadcast(events.AiError{ReqID: reqID, Message: err.Error()})
		return
	}

	rt := &chatRuntime{
		reqID:        reqID,
		spec:         sp,
		ctx:          ctx,
		cancel:       cancel,
		language:     app.Language,
		approvalMode: app.AI.ApprovalMode,
	}
	if rt.approvalMode == "" {
		rt.approvalMode = "manual"
	}

	if payload.Mode == "agent" {
		err = s.runAgent(rt, payload)
	} else {
		err = s.runChat(rt, payload)
	}
	rt.clearWatchdog()

	if err != nil {
		// 用户主动中止 / 看门狗超时中止：按正常结束处理（保留已生成内容）
		if ctx.Err() != nil {
			events.AiDoneEvent.Broadcast(events.AiDone{ReqID: reqID})
		} else {
			events.AiErrorEvent.Broadcast(events.AiError{ReqID: reqID, Message: err.Error()})
		}
		return
	}
	events.AiDoneEvent.Broadcast(events.AiDone{ReqID: reqID})
}

// chatRuntime 是一次对话的运行上下文。
type chatRuntime struct {
	reqID        string
	spec         spec
	ctx          context.Context
	cancel       context.CancelFunc
	language     string
	approvalMode string

	watchdogMu sync.Mutex
	watchdog   *time.Timer
}

func (rt *chatRuntime) sendDelta(text string) {
	events.AiDeltaEvent.Broadcast(events.AiDelta{ReqID: rt.reqID, Delta: text})
}

// armWatchdog 每收到数据就重置无数据看门狗。
func (rt *chatRuntime) armWatchdog() {
	rt.watchdogMu.Lock()
	defer rt.watchdogMu.Unlock()
	if rt.watchdog != nil {
		rt.watchdog.Stop()
	}
	rt.watchdog = time.AfterFunc(noDataTimeout, rt.cancel)
}

func (rt *chatRuntime) clearWatchdog() {
	rt.watchdogMu.Lock()
	defer rt.watchdogMu.Unlock()
	if rt.watchdog != nil {
		rt.watchdog.Stop()
		rt.watchdog = nil
	}
}

// runChat 是对话模式：单轮流式回答。
func (s *Service) runChat(rt *chatRuntime, payload model.AiStartPayload) error {
	_, err := streamRound(roundOptions{
		spec:       rt.spec,
		messages:   payload.Messages,
		ctx:        rt.ctx,
		onDelta:    rt.sendDelta,
		onActivity: rt.armWatchdog,
	})
	rt.clearWatchdog()
	return err
}

// runAgent 是代理模式：流式回答 + MCP 工具调用循环（写操作等待用户确认）。
func (s *Service) runAgent(rt *chatRuntime, payload model.AiStartPayload) error {
	agentCtx := payload.Context
	if agentCtx == nil || !s.hasSSHSession(agentCtx.SessionID) {
		return errors.New(noSessionMessage(rt.language))
	}
	sessionID := agentCtx.SessionID
	messages := buildAgentMessages(payload.Messages, *agentCtx, rt.language, rt.approvalMode)
	tools := openAITools()

	// 本轮对话结束（正常完成 / 中止 / 出错）时回收交互式命令会话
	interactiveIDs := make(map[string]bool)
	defer func() {
		for id := range interactiveIDs {
			_, _ = s.interactive.Close(id)
		}
	}()

	// 工具调用轮次不设上限：模型不再返回 tool_calls 或用户中止时结束
	for {
		if rt.ctx.Err() != nil {
			return nil
		}

		result, err := streamRound(roundOptions{
			spec:       rt.spec,
			messages:   messages,
			tools:      tools,
			ctx:        rt.ctx,
			onDelta:    rt.sendDelta,
			onActivity: rt.armWatchdog,
		})
		// 一轮结束即清理看门狗：等待用户确认期间不应触发无数据超时
		rt.clearWatchdog()
		if err != nil {
			return err
		}
		if rt.ctx.Err() != nil {
			return nil
		}
		if len(result.ToolCalls) == 0 {
			return nil
		}

		var content *string
		if result.Content != "" {
			text := result.Content
			content = &text
		}
		messages = append(messages, model.ChatMessage{
			Role:      "assistant",
			Content:   content,
			ToolCalls: result.ToolCalls,
		})

		for _, call := range result.ToolCalls {
			if rt.ctx.Err() != nil {
				return nil
			}

			name := call.Function.Name
			args, parseErr := parseToolArgs(call.Function.Arguments)
			needsApproval := toolNeedsApproval(name) && rt.approvalMode == "manual"
			status := "running"
			if needsApproval {
				status = "pending"
			}
			toolCall := model.AiToolCall{
				ID:            call.ID,
				Name:          name,
				Args:          args,
				NeedsApproval: needsApproval,
				Status:        status,
			}
			events.AiToolEvent.Broadcast(events.AiTool{ReqID: rt.reqID, Call: toolCall})

			if needsApproval {
				if !s.waitApproval(rt.ctx, rt.reqID, call.ID) {
					denied := "用户拒绝执行该操作。"
					if rt.language != "zh-CN" {
						denied = "The user denied this operation."
					}
					events.AiToolResultEvent.Broadcast(events.AiToolResult{
						ReqID:      rt.reqID,
						ToolCallID: call.ID,
						Status:     "denied",
						Output:     denied,
					})
					messages = append(messages, model.ChatMessage{
						Role:       "tool",
						Content:    stringPtr("The user denied this operation."),
						ToolCallID: call.ID,
					})
					continue
				}
				toolCall.Status = "running"
				events.AiToolEvent.Broadcast(events.AiTool{ReqID: rt.reqID, Call: toolCall})
			}

			if parseErr != "" {
				events.AiToolResultEvent.Broadcast(events.AiToolResult{
					ReqID:      rt.reqID,
					ToolCallID: call.ID,
					Status:     "error",
					Output:     parseErr,
				})
				messages = append(messages, model.ChatMessage{
					Role:       "tool",
					Content:    stringPtr(parseErr),
					ToolCallID: call.ID,
				})
				continue
			}

			execResult, execErr := s.executeTool(sessionID, name, args)
			if execErr != nil {
				events.AiToolResultEvent.Broadcast(events.AiToolResult{
					ReqID:      rt.reqID,
					ToolCallID: call.ID,
					Status:     "error",
					Output:     execErr.Error(),
				})
				messages = append(messages, model.ChatMessage{
					Role:       "tool",
					Content:    stringPtr(execErr.Error()),
					ToolCallID: call.ID,
				})
				continue
			}
			if execResult.sessionID != "" {
				interactiveIDs[execResult.sessionID] = true
			}
			status = "done"
			if execResult.isError {
				status = "error"
			}
			events.AiToolResultEvent.Broadcast(events.AiToolResult{
				ReqID:      rt.reqID,
				ToolCallID: call.ID,
				Status:     status,
				Output:     execResult.text,
			})
			messages = append(messages, model.ChatMessage{
				Role:       "tool",
				Content:    stringPtr(execResult.text),
				ToolCallID: call.ID,
			})

			if rt.ctx.Err() != nil {
				return nil
			}
		}
	}
}

// hasSSHSession 判断会话是否仍然存在。
func (s *Service) hasSSHSession(sessionID string) bool {
	_, err := s.sessions.Client(sessionID)
	return err == nil
}

// waitApproval 等待用户确认，上下文中止时按拒绝处理。
func (s *Service) waitApproval(ctx context.Context, reqID, toolCallID string) bool {
	if ctx.Err() != nil {
		return false
	}
	key := reqID + "\x00" + toolCallID
	ch := make(chan bool, 1)
	s.mu.Lock()
	s.approvals[key] = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.approvals, key)
		s.mu.Unlock()
	}()

	select {
	case v := <-ch:
		return v
	case <-ctx.Done():
		return false
	}
}

// rejectApprovals 把某次请求仍在等待的工具调用一律按拒绝处理。
func (s *Service) rejectApprovals(reqID string) {
	prefix := reqID + "\x00"
	s.mu.Lock()
	chans := make([]chan bool, 0, 2)
	for key, ch := range s.approvals {
		if strings.HasPrefix(key, prefix) {
			chans = append(chans, ch)
		}
	}
	s.mu.Unlock()
	for _, ch := range chans {
		select {
		case ch <- false:
		default:
		}
	}
}

// parseToolArgs 解析模型给出的工具参数 JSON。
func parseToolArgs(raw string) (map[string]any, string) {
	if strings.TrimSpace(raw) == "" {
		return map[string]any{}, ""
	}
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return map[string]any{}, "工具参数解析失败：" + err.Error()
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return map[string]any{}, "工具参数必须是 JSON 对象"
	}
	return obj, ""
}

func stringPtr(s string) *string { return &s }

// noSessionMessage 返回代理模式缺少会话时的提示。
func noSessionMessage(language string) string {
	if language == "zh-CN" {
		return "当前终端未连接到服务器，无法使用代理模式。请先建立 SSH 连接。"
	}
	return "No active SSH session. Connect to a server before using agent mode."
}

// agentInstructions 生成代理模式系统提示词（按界面语言与审批策略）。
func agentInstructions(ctx model.AiAgentContext, lang, approvalMode string) string {
	target := ctx.Username + "@" + ctx.Host
	if ctx.ConnectionName != "" {
		target += "（" + ctx.ConnectionName + "）"
	}
	auto := approvalMode == "auto"
	if lang == "en-US" {
		lines := []string{
			"You are in Agent Mode and can operate the server of the current SSH session directly.",
			"Current session: " + target + ".",
			"MCP tools: run_command, read_file, list_directory, write_file, start_interactive_session, send_interactive_input, read_interactive_output, close_interactive_session.",
			"Rules:",
			"1. Call tools when you need server information or need to perform a task; never fabricate results.",
			"2. run_command, write_file, start_interactive_session, send_interactive_input and close_interactive_session are executed automatically without waiting for user approval. Still follow rule 3 strictly. Call one tool at a time and wait for its result before deciding the next step.",
			"3. Prefer read-only commands. Do not run destructive commands (rm -rf /, mkfs, dd, shutdown, etc.) unless the user explicitly asks and you have explained the risk.",
			"4. Use run_command for one-shot non-interactive commands (add -y/--no-pager where needed). When a command needs a password prompt, y/n confirmation, a REPL, or a full-screen program (top/vim), use start_interactive_session instead.",
			"5. Interactive flow: start_interactive_session returns a sessionId. Use send_interactive_input with text and/or keys (enter, tab, esc, backspace, space, ctrl-c, ctrl-d, ctrl-z, ctrl-l, up, down, left, right) to answer prompts; inputs execute automatically. read_interactive_output returns new output (mode=delta, default) or the current screen snapshot (mode=screen, suitable for top/vim). Always call close_interactive_session when done; sessions also close automatically at the end of this turn.",
			"6. When finished, summarize concisely in the user language; do not paste large raw outputs.",
		}
		if !auto {
			lines[5] = "2. run_command, write_file, start_interactive_session, send_interactive_input and close_interactive_session require explicit user approval before execution. Call one tool at a time and wait for its result before deciding the next step."
			lines[8] = "5. Interactive flow: start_interactive_session returns a sessionId. Use send_interactive_input with text and/or keys (enter, tab, esc, backspace, space, ctrl-c, ctrl-d, ctrl-z, ctrl-l, up, down, left, right) to answer prompts; each input needs separate approval. read_interactive_output returns new output (mode=delta, default) or the current screen snapshot (mode=screen, suitable for top/vim). Always call close_interactive_session when done; sessions also close automatically at the end of this turn."
		}
		return strings.Join(lines, "\n")
	}

	lines := []string{
		"你现在处于代理模式，可以直接操作当前 SSH 会话所在的服务器。",
		"当前会话：" + target + "。",
		"可用 MCP 工具：run_command、read_file、list_directory、write_file、start_interactive_session、send_interactive_input、read_interactive_output、close_interactive_session。",
		"规则：",
		"1. 需要服务器信息或要执行任务时调用工具，不要臆造结果。",
		"2. run_command、write_file、start_interactive_session、send_interactive_input 与 close_interactive_session 会自动执行，无需等待用户确认；仍须严格遵守第 3 条。一次只调用一个工具，等待结果后再决定下一步。",
		"3. 优先使用只读命令；严禁执行 rm -rf /、mkfs、dd、shutdown 等破坏性操作，除非用户明确要求并已说明风险。",
		"4. 一次性非交互命令用 run_command（必要时加 -y/--no-pager）；遇到密码提示、y/n 确认、REPL 或全屏程序（top/vim）时改用 start_interactive_session。",
		"5. 交互流程：start_interactive_session 返回 sessionId；用 send_interactive_input 发送 text 和/或 keys（enter、tab、esc、backspace、space、ctrl-c、ctrl-d、ctrl-z、ctrl-l、up、down、left、right）应答提示，输入会自动执行；read_interactive_output 的 mode=delta（默认）读取新增输出，mode=screen 读取当前屏幕快照（适合 top/vim）。流程结束必须调用 close_interactive_session；会话也会在本轮对话结束时自动关闭。",
		"6. 完成后用与用户相同的语言简洁总结，不要整段粘贴原始输出。",
	}
	if !auto {
		lines[5] = "2. run_command、write_file、start_interactive_session、send_interactive_input 与 close_interactive_session 需要用户确认后才会真正执行；一次只调用一个工具，等待结果后再决定下一步。"
		lines[8] = "5. 交互流程：start_interactive_session 返回 sessionId；用 send_interactive_input 发送 text 和/或 keys（enter、tab、esc、backspace、space、ctrl-c、ctrl-d、ctrl-z、ctrl-l、up、down、left、right）应答提示，每次输入都需用户单独确认；read_interactive_output 的 mode=delta（默认）读取新增输出，mode=screen 读取当前屏幕快照（适合 top/vim）。流程结束必须调用 close_interactive_session；会话也会在本轮对话结束时自动关闭。"
	}
	return strings.Join(lines, "\n")
}

// buildAgentMessages 把代理模式指令并入系统提示词。
func buildAgentMessages(
	messages []model.ChatMessage,
	ctx model.AiAgentContext,
	lang, approvalMode string,
) []model.ChatMessage {
	instructions := agentInstructions(ctx, lang, approvalMode)
	copied := make([]model.ChatMessage, len(messages))
	copy(copied, messages)

	idx := -1
	for i, m := range copied {
		if m.Role == "system" {
			idx = i
			break
		}
	}
	if idx >= 0 {
		cur := ""
		if copied[idx].Content != nil {
			cur = *copied[idx].Content
		}
		content := instructions
		if cur != "" {
			content = cur + "\n\n" + instructions
		}
		copied[idx].Content = stringPtr(content)
		return copied
	}
	return append([]model.ChatMessage{{Role: "system", Content: stringPtr(instructions)}}, copied...)
}

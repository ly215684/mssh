package ai

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/ly215684/mssh/internal/model"
	"github.com/ly215684/mssh/internal/netproxy"
)

// AI 错误类别（与前端 AiErrorCode 一致）。
const (
	codeTimeout = "timeout"
	codeProxy   = "proxy"
	codeDNS     = "dns"
	codeNetwork = "network"
	codeHTTP    = "http"
	codeParse   = "parse"
)

// testTimeout 是连通性测试超时。
const testTimeout = 30 * time.Second

// spec 是规范化后的接口配置。
type spec struct {
	key   string
	base  string
	model string
}

// normalize 校验并规范化 AI 配置，缺字段直接报错。
func normalize(ai model.AiSettings) (spec, error) {
	s := spec{
		key:   strings.TrimSpace(ai.APIKey),
		base:  strings.TrimRight(strings.TrimSpace(ai.BaseURL), "/"),
		model: strings.TrimSpace(ai.Model),
	}
	if s.key == "" {
		return spec{}, errors.New("Missing API key")
	}
	if s.base == "" {
		return spec{}, errors.New("Missing API base URL")
	}
	if s.model == "" {
		return spec{}, errors.New("Missing model name")
	}
	return s, nil
}

// aiNetError 是带类别标签的网络错误。
type aiNetError struct {
	code string
	msg  string
}

func (e *aiNetError) Error() string { return e.msg }

// classifyNetError 归类网络错误；ctx 已结束时优先判为超时/中止。
func classifyNetError(err error, ctx context.Context) error {
	if ctx != nil && ctx.Err() != nil {
		return &aiNetError{code: codeTimeout, msg: "aborted by signal"}
	}
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "proxyconnect") || strings.Contains(lower, "proxy") {
		return &aiNetError{code: codeProxy, msg: msg}
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) || strings.Contains(lower, "no such host") ||
		strings.Contains(lower, "name resolution") {
		return &aiNetError{code: codeDNS, msg: msg}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &aiNetError{code: codeTimeout, msg: msg}
	}
	if strings.Contains(lower, "timeout") || strings.Contains(lower, "timed out") {
		return &aiNetError{code: codeTimeout, msg: msg}
	}
	return &aiNetError{code: codeNetwork, msg: msg}
}

// errorCode 返回错误的类别（非 aiNetError 归为 network）。
func errorCode(err error) string {
	var ne *aiNetError
	if errors.As(err, &ne) {
		return ne.code
	}
	return codeNetwork
}

// buildErrorDetail 从非 2xx 响应原文中提取可读错误信息。
func buildErrorDetail(status int, statusText string, text string) string {
	detail := strings.TrimSpace(fmt.Sprintf("HTTP %d %s", status, statusText))
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(text), &body); err == nil {
		if body.Error.Message != "" {
			detail = body.Error.Message
		}
		return detail
	}
	if text != "" {
		detail = detail + ": " + truncateRunes(text, 300)
	}
	return detail
}

// httpClient 返回使用系统代理的客户端（不设整体超时，流式请求由 ctx 控制）。
func httpClient() *http.Client {
	return &http.Client{Transport: netproxy.Transport()}
}

// openAITool 是 OpenAI 兼容的工具声明。
type openAITool struct {
	Type     string             `json:"type"`
	Function openAIToolFunction `json:"function"`
}

// openAIToolFunction 是工具声明的函数部分。
type openAIToolFunction struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Parameters  any    `json:"parameters"`
}

// roundResult 是一轮流式请求的结果。
type roundResult struct {
	// Content 是本轮助手文本
	Content string
	// ToolCalls 是本轮请求调用的工具
	ToolCalls []model.ChatToolCall
}

// roundOptions 是一轮流式请求的参数。
type roundOptions struct {
	spec     spec
	messages []model.ChatMessage
	tools    []openAITool
	ctx      context.Context
	onDelta  func(string)
	// onActivity 在收到数据时刷新无数据看门狗
	onActivity func()
}

// sseChoice 是 SSE 分片中的 choice。
type sseChoice struct {
	Delta struct {
		Content   string `json:"content"`
		ToolCalls []struct {
			Index    int    `json:"index"`
			ID       string `json:"id"`
			Function struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
	} `json:"delta"`
}

// streamRound 发起一轮流式请求，返回文本与工具调用（SSE 增量实时回调）。
func streamRound(opts roundOptions) (roundResult, error) {
	body := map[string]any{
		"model":       opts.spec.model,
		"messages":    opts.messages,
		"stream":      true,
		"temperature": 0.7,
	}
	if len(opts.tools) > 0 {
		body["tools"] = opts.tools
		body["tool_choice"] = "auto"
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return roundResult{}, err
	}

	req, err := http.NewRequestWithContext(opts.ctx, http.MethodPost,
		opts.spec.base+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return roundResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+opts.spec.key)
	req.Header.Set("Accept", "text/event-stream")

	resp, err := httpClient().Do(req)
	if err != nil {
		return roundResult{}, classifyNetError(err, opts.ctx)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		text, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return roundResult{}, errors.New(buildErrorDetail(resp.StatusCode, resp.Status, string(text)))
	}
	opts.onActivity()

	reader := bufio.NewReaderSize(resp.Body, 64<<10)
	var content strings.Builder
	type toolAcc struct{ id, name, args string }
	acc := make(map[int]*toolAcc)

	for {
		line, readErr := reader.ReadString('\n')
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			opts.onActivity()
			if strings.HasPrefix(trimmed, "data:") {
				data := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
				if data != "" && data != "[DONE]" {
					var chunk struct {
						Choices []sseChoice `json:"choices"`
					}
					// 忽略心跳 / 注释行 / 非 JSON 分片
					if json.Unmarshal([]byte(data), &chunk) == nil && len(chunk.Choices) > 0 {
						delta := chunk.Choices[0].Delta
						if delta.Content != "" {
							content.WriteString(delta.Content)
							opts.onDelta(delta.Content)
						}
						for _, tc := range delta.ToolCalls {
							cur := acc[tc.Index]
							if cur == nil {
								cur = &toolAcc{}
								acc[tc.Index] = cur
							}
							if tc.ID != "" {
								cur.id = tc.ID
							}
							cur.name += tc.Function.Name
							cur.args += tc.Function.Arguments
						}
					}
				}
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return roundResult{}, classifyNetError(readErr, opts.ctx)
		}
	}

	indexes := make([]int, 0, len(acc))
	for idx := range acc {
		indexes = append(indexes, idx)
	}
	sort.Ints(indexes)
	toolCalls := make([]model.ChatToolCall, 0, len(indexes))
	for _, idx := range indexes {
		c := acc[idx]
		if c.name == "" {
			continue
		}
		id := c.id
		if id == "" {
			id = "call_" + newID()
		}
		args := c.args
		if args == "" {
			args = "{}"
		}
		toolCalls = append(toolCalls, model.ChatToolCall{
			ID:   id,
			Type: "function",
			Function: model.ChatToolFunction{
				Name:      c.name,
				Arguments: args,
			},
		})
	}

	return roundResult{Content: content.String(), ToolCalls: toolCalls}, nil
}

// TestChat 做连通性测试：发一条非流式最小请求，验证 Key / BaseURL / 模型是否可用。
// 判定标准：HTTP 200 且响应包含 choices 即视为连通（content 可为空）。
// 任何异常都归一为 AiTestResult，不抛出。
func TestChat(ai model.AiSettings) model.AiTestResult {
	spec, err := normalize(ai)
	if err != nil {
		return model.AiTestResult{OK: false, Code: codeNetwork, Error: err.Error()}
	}

	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()

	body, err := json.Marshal(map[string]any{
		"model":      spec.model,
		"messages":   []map[string]string{{"role": "user", "content": "ping"}},
		"max_tokens": 64,
		"stream":     false,
	})
	if err != nil {
		return model.AiTestResult{OK: false, Code: codeNetwork, Error: err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		spec.base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return model.AiTestResult{OK: false, Code: codeNetwork, Error: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+spec.key)

	resp, err := httpClient().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return timeoutTestResult()
		}
		return model.AiTestResult{OK: false, Code: errorCode(err), Error: err.Error()}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		text, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return model.AiTestResult{
			OK:    false,
			Code:  codeHTTP,
			Error: buildErrorDetail(resp.StatusCode, resp.Status, string(text)),
		}
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		if ctx.Err() != nil {
			return timeoutTestResult()
		}
		return model.AiTestResult{OK: false, Code: errorCode(err), Error: err.Error()}
	}
	if ctx.Err() != nil {
		return timeoutTestResult()
	}

	var jsonResp struct {
		Choices []struct {
			Message struct {
				Content          *string `json:"content"`
				ReasoningContent *string `json:"reasoning_content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &jsonResp); err != nil {
		return model.AiTestResult{OK: false, Code: codeParse, Error: "Non-JSON response: " + truncateRunes(string(raw), 300)}
	}
	if len(jsonResp.Choices) == 0 {
		return model.AiTestResult{OK: false, Code: codeParse, Error: "No choices in response: " + truncateRunes(string(raw), 300)}
	}

	// 兼容推理模型：正文为空时回退取思考内容片段作为展示
	msg := jsonResp.Choices[0].Message
	reply := ""
	if msg.Content != nil {
		reply = strings.TrimSpace(*msg.Content)
	}
	if reply == "" && msg.ReasoningContent != nil {
		reply = strings.TrimSpace(*msg.ReasoningContent)
	}
	return model.AiTestResult{OK: true, Reply: truncateRunes(reply, 100)}
}

func timeoutTestResult() model.AiTestResult {
	return model.AiTestResult{
		OK:    false,
		Code:  codeTimeout,
		Error: fmt.Sprintf("Request timeout after %ds", int(testTimeout/time.Second)),
	}
}

// NewRequestID 生成一次对话的请求 id。
func NewRequestID() string { return newID() }

// newID 生成随机标识（16 字节随机数的十六进制）。
func newID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// truncateRunes 按字符截断文本，避免切断 UTF-8。
func truncateRunes(text string, max int) string {
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return string(runes[:max])
}

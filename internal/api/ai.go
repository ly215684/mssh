package api

import (
	"github.com/ly215684/mssh/internal/ai"
	"github.com/ly215684/mssh/internal/model"
)

// AiService 提供 AI 对话、代理模式工具确认与连通性测试。
type AiService struct {
	svc *ai.Service
}

// Start 发起流式对话，立即返回请求 id；增量经 ai-delta / ai-done / ai-error 事件推送。
func (s *AiService) Start(payload model.AiStartPayload) (string, error) {
	reqID := ai.NewRequestID()
	go s.svc.Run(reqID, payload)
	return reqID, nil
}

// Abort 中止进行中的对话。
func (s *AiService) Abort(reqID string) { s.svc.Abort(reqID) }

// ToolReply 代理模式：用户对某个工具调用的允许/拒绝决定。
func (s *AiService) ToolReply(reqID, toolCallID string, approved bool) {
	s.svc.ToolReply(reqID, toolCallID, approved)
}

// Test 用传入的配置做连通性测试（非流式最小请求）。
func (s *AiService) Test(settings model.AiSettings) model.AiTestResult {
	return ai.Test(settings)
}

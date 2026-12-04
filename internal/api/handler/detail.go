package handler

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/utils"

	"github.com/zfd81/groot/internal/api/errbody"
	"github.com/zfd81/groot/internal/api/types"
	"github.com/zfd81/groot/internal/memory"
)

// DetailHandler handles GET /chat/{sid}/{cid}
type DetailHandler struct {
	memory *memory.Manager
}

// NewDetailHandler creates a new detail handler
func NewDetailHandler(mem *memory.Manager) *DetailHandler {
	return &DetailHandler{
		memory: mem,
	}
}

// Serve handles the detail request (GET /chat/:sid/:cid)
func (h *DetailHandler) Serve(ctx context.Context, rc *app.RequestContext) {
	sessionID, record, ok := h.loadChatRecord(rc)
	if !ok {
		return
	}

	rc.JSON(200, utils.H{
		"status":     "success",
		"session_id": sessionID,
		"chat":       record,
	})
}

// loadChatRecord 按路径参数 sid、cid 取一条对话记录：参数校验、身份与会话归属检查、读取记录。
// 失败时已写出错误响应并返回 ok=false。
func (h *DetailHandler) loadChatRecord(rc *app.RequestContext) (sessionID string, record *memory.ChatRecord, ok bool) {
	sessionID = rc.Param("sid")
	chatID := rc.Param("cid")

	if sessionID == "" {
		writeMissingSessionID(rc)
		return "", nil, false
	}

	if chatID == "" {
		writeMissingChatID(rc)
		return "", nil, false
	}

	owner, ok := requireOwner(rc)
	if !ok {
		return "", nil, false
	}

	// 检查会话是否存在且归属于调用者（归属不符与不存在同样返回 404）
	if !ownsOrAdmin(h.memory, owner, sessionID) {
		writeSessionNotFound(rc)
		return "", nil, false
	}

	// 获取对话记录
	record, err := h.memory.GetChatRecord(sessionID, chatID)
	if err != nil {
		writeChatRecordNotFound(rc)
		return "", nil, false
	}
	return sessionID, record, true
}

// writeChatRecordNotFound 写出 404 对话记录不存在响应。
func writeChatRecordNotFound(rc *app.RequestContext) {
	errbody.Write(rc, 404, "对话记录不存在",
		errbody.TypeInvalidRequest, "", errbody.CodeTaskNotFound)
}

// Executions handles GET /chat/:sid/:cid/executions：返回 cid 所在顶层请求的整棵委派树
// 及其 token 合计。cid 必须是顶层记录的 chat_id，否则 404。
func (h *DetailHandler) Executions(ctx context.Context, rc *app.RequestContext) {
	sessionID, record, ok := h.loadChatRecord(rc)
	if !ok {
		return
	}
	if record.ParentChatID != "" {
		writeChatRecordNotFound(rc)
		return
	}

	records, sum, err := h.memory.ListExecutions(sessionID, record.ChatID)
	if err != nil {
		errbody.Write(rc, 500, "获取执行记录失败", errbody.TypeAPI, "", errbody.CodeInternalError)
		return
	}
	usage := types.ExecutionsUsage{
		PromptTokens:     sum.Prompt,
		CompletionTokens: sum.Completion,
		TotalTokens:      sum.Total,
	}
	if len(records) == 0 {
		// 既有记录没有 root_chat_id：这次请求只有它自己
		records = []*memory.ChatRecord{record}
		usage = types.ExecutionsUsage{
			PromptTokens:     record.PromptTokens,
			CompletionTokens: record.CompletionTokens,
			TotalTokens:      record.TotalTokens,
		}
	}

	executions := make([]memory.ChatRecord, len(records))
	for i, r := range records {
		executions[i] = *r
	}
	rc.JSON(200, types.ExecutionsResponse{
		Status:     "success",
		SessionID:  sessionID,
		Executions: executions,
		Usage:      usage,
	})
}

// GetLatest handles GET /chat/:sid - returns latest chat for session
func (h *DetailHandler) GetLatest(ctx context.Context, rc *app.RequestContext) {
	sessionID := rc.Param("sid")

	if sessionID == "" {
		writeMissingSessionID(rc)
		return
	}

	owner, ok := requireOwner(rc)
	if !ok {
		return
	}

	// 检查会话是否存在且归属于调用者（归属不符与不存在同样返回 404）
	if !ownsOrAdmin(h.memory, owner, sessionID) {
		writeSessionNotFound(rc)
		return
	}

	// 获取最近一次对话记录
	record, err := h.memory.GetLatestChatRecord(sessionID)
	if err != nil {
		errbody.Write(rc, 500, "获取对话记录失败", errbody.TypeAPI, "", errbody.CodeInternalError)
		return
	}

	if record == nil {
		rc.JSON(200, utils.H{
			"status":     "success",
			"session_id": sessionID,
			"chat":       nil,
		})
		return
	}

	rc.JSON(200, utils.H{
		"status":     "success",
		"session_id": sessionID,
		"chat":       record,
	})
}

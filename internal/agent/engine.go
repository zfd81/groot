package agent

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
	"go.uber.org/zap"

	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/mcp"
	"github.com/zfd81/groot/internal/memory"
	"github.com/zfd81/groot/internal/toolerr"
)

// ProgressCallback 是事件循环写出事件的回调集合。
// 各 Write* 函数（除 WriteUsage、WriteDone）的首参数标识事件来源，零值表示顶层执行者。
type ProgressCallback struct {
	WriteThinking   func(src EventSource, content string) error
	WriteMessage    func(src EventSource, content string) error
	WriteToolCalls  func(src EventSource, toolCalls []ToolCall) error
	WriteFinish     func(src EventSource, reason string) error
	WriteToolResult func(src EventSource, toolCallID, toolName, content string, isError bool) error
	WriteError      func(src EventSource, code, message string) error
	// WriteUsage 下发整棵执行树汇总的 token 用量。
	// 仅在合计 Total > 0 时调用一次，位于 WriteDone 之前；失败与取消的执行只要已消耗 token 同样调用。
	WriteUsage func(usage TokenUsage) error
	WriteDone  func() error
}

// newProgressCallback 把事件回调接到 events 上。ctx 取消后不再写出过程事件
// （思考、正文、工具调用与工具结果）；结束原因、错误、usage 与 [DONE] 照常写出。
func newProgressCallback(ctx context.Context, events EventWriter) *ProgressCallback {
	live := func(write func() error) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return write()
		}
	}
	return &ProgressCallback{
		WriteThinking: func(src EventSource, content string) error {
			return live(func() error { return events.WriteThinking(src, content) })
		},
		WriteMessage: func(src EventSource, content string) error {
			return live(func() error { return events.WriteMessage(src, content) })
		},
		WriteToolCalls: func(src EventSource, toolCalls []ToolCall) error {
			return live(func() error { return events.WriteToolCalls(src, toolCalls) })
		},
		WriteFinish: events.WriteFinish,
		WriteToolResult: func(src EventSource, toolCallID, toolName, content string, isError bool) error {
			return live(func() error { return events.WriteToolResult(src, toolCallID, toolName, content, isError) })
		},
		WriteError: events.WriteError,
		WriteUsage: events.WriteUsage,
		WriteDone:  events.WriteDone,
	}
}

// Engine 运行一个已装配的 Agent，把事件写给调用方，并把 token、步骤与正文
// 记到执行树上事件所属的节点。它不读取模型配置、Agent 定义或工具。
type Engine struct {
	log  *logger.Logger
	tree *ExecutionTree
}

// EngineConfig 是 NewEngine 的命名参数集合。
type EngineConfig struct {
	Log  *logger.Logger
	Tree *ExecutionTree
}

// NewEngine creates a new Agent Engine.
func NewEngine(cfg EngineConfig) *Engine {
	return &Engine{log: cfg.Log, tree: cfg.Tree}
}

// RunResult holds the result of agent run
type RunResult struct {
	Cancelled bool
}

// Run 以流式方式运行 ag 并处理它产生的全部事件。
// 事件带错误时本轮终止并返回 error，不下发 usage 与 [DONE]，由调用方写出流的结尾。
// 正常结束与取消都先下发整棵树的 token 合计（大于 0 时），再下发 [DONE]。
func (e *Engine) Run(ctx context.Context, ag adk.Agent, msgs []adk.Message, cb *ProgressCallback) (*RunResult, error) {
	runner := adk.NewRunner(ctx, adk.RunnerConfig{
		Agent:           ag,
		EnableStreaming: true,
	})
	iter := runner.Run(ctx, msgs)

	// 用独立 goroutine 读取事件，事件循环才能及时响应取消
	eventCh := make(chan *adk.AgentEvent, 100)
	go func() {
		defer close(eventCh)
		defer func() {
			if r := recover(); r != nil {
				e.log.Error(fmt.Sprintf("Agent event reader panic: %v", r))
			}
		}()
		for {
			select {
			case <-ctx.Done():
				return
			default:
				event, ok := iter.Next()
				if !ok {
					return
				}
				select {
				case eventCh <- event:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	cancelled := false
eventLoop:
	for {
		select {
		case <-ctx.Done():
			cancelled = true
			break eventLoop
		case event, ok := <-eventCh:
			if !ok {
				break eventLoop
			}
			if event.Err != nil {
				e.log.Error("Agent event error: " + event.Err.Error())
				// 请求已取消（断开、用户停止、上层超时）：错误是取消的结果，按取消结束，不写 error 事件。
				if ctx.Err() != nil {
					cancelled = true
					break eventLoop
				}
				// 工具按 error_policy=abort 终止：对应步骤不会收到结果事件，就地收尾。
				var abortErr *mcp.AbortError
				if errors.As(event.Err, &abortErr) {
					e.tree.FailOpenSteps(event.AgentName, abortErr.Code, abortErr.Message)
					agentName := ""
					if info, ok := e.tree.Info(event.AgentName); ok {
						agentName = info.AgentName
					}
					e.log.Error("工具以 abort 策略终止本轮",
						zap.String("code", abortErr.Code),
						zap.String("chat_id", event.AgentName),
						zap.String("agent_name", agentName),
						zap.String("tool_name", abortErr.ToolName))
				}
				runErr := classifyTermination(ctx, event.Err)
				if runErr == nil {
					// 错误链本身已是取消结果：与 ctx 取消同等处理。
					cancelled = true
					break eventLoop
				}
				return nil, runErr
			}
			if event.Output == nil || event.Output.MessageOutput == nil {
				continue
			}
			e.handleOutput(event.AgentName, event.Output.MessageOutput, cb)
		}
	}

	// 已消耗的 token 对调用方是真实开销，取消时同样下发；usage 必须在流终结之前
	if total := e.tree.TotalUsage(); total.Total > 0 && cb.WriteUsage != nil {
		cb.WriteUsage(total)
	}
	if cb.WriteDone != nil {
		cb.WriteDone()
	}
	return &RunResult{Cancelled: cancelled || ctx.Err() == context.Canceled}, nil
}

// handleOutput 处理一条消息事件。事件的 AgentName 是产生它的那次执行的 chat_id；
// 不对应执行树上任何节点的事件记一条 ERROR 日志后跳过。
func (e *Engine) handleOutput(chatID string, out *adk.MessageVariant, cb *ProgressCallback) {
	info, ok := e.tree.Info(chatID)
	if !ok {
		e.log.Error("事件来源不在执行树上，已跳过", zap.String("chat_id", chatID))
		if out.IsStreaming && out.MessageStream != nil {
			out.MessageStream.Close()
		}
		return
	}
	var src EventSource // 顶层执行者的事件来源为零值
	if chatID != e.tree.RootChatID() {
		src = EventSource{AgentName: info.AgentName, ChatID: info.ChatID, ParentChatID: info.ParentChatID, Model: info.Model}
	}

	switch out.Role {
	case schema.Tool:
		e.handleToolResult(chatID, src, out, cb)
	case schema.Assistant:
		if out.IsStreaming && out.MessageStream != nil {
			for {
				msg, err := out.MessageStream.Recv()
				if err != nil {
					break
				}
				if msg != nil {
					e.handleAssistantMessage(chatID, src, msg, cb)
				}
			}
			out.MessageStream.Close()
		} else if out.Message != nil {
			e.handleAssistantMessage(chatID, src, out.Message, cb)
		}
	}
}

// handleAssistantMessage 处理模型输出的一条消息（流式时为一个分片）。
func (e *Engine) handleAssistantMessage(chatID string, src EventSource, msg *schema.Message, cb *ProgressCallback) {
	// 先记 token 再写出：调用方看到某个事件时，它所在分片的用量已经入账
	if msg.ResponseMeta != nil && msg.ResponseMeta.Usage != nil {
		e.tree.AddUsage(chatID, msg.ResponseMeta.Usage.PromptTokens, msg.ResponseMeta.Usage.CompletionTokens)
	}

	if msg.ReasoningContent != "" && cb.WriteThinking != nil {
		cb.WriteThinking(src, msg.ReasoningContent)
	}
	if msg.Content != "" && msg.ReasoningContent == "" {
		if cb.WriteMessage != nil {
			cb.WriteMessage(src, msg.Content)
		}
		e.tree.AppendContent(chatID, msg.Content)
	}

	if len(msg.ToolCalls) > 0 {
		// 流式分片中名称、ID、参数全空的工具调用不写出
		if toolCalls := convertToolCalls(msg.ToolCalls); len(toolCalls) > 0 && cb.WriteToolCalls != nil {
			cb.WriteToolCalls(src, toolCalls)
		}
		for _, tc := range msg.ToolCalls {
			now := time.Now()
			e.tree.AppendStep(chatID, StepRecord{
				StepID:    tc.ID,
				Type:      "tool",
				Name:      tc.Function.Name,
				StartTime: &now,
				Status:    StatusRunning,
			})
		}
	}

	if msg.ResponseMeta != nil && msg.ResponseMeta.FinishReason != "" && cb.WriteFinish != nil {
		cb.WriteFinish(src, msg.ResponseMeta.FinishReason)
	}
}

// handleToolResult 处理工具结果事件：结束对应步骤并写出结果。
// 结果内容是错误信封时，先把信封的 code/message 登记为该步骤的失败；
// 步骤带有 call_agent 暂存的委派失败时，结果同样以 isError 写出。
func (e *Engine) handleToolResult(chatID string, src EventSource, out *adk.MessageVariant, cb *ProgressCallback) {
	var toolCallID, output string
	if out.Message != nil {
		toolCallID = out.Message.ToolCallID
		output = out.Message.Content
	}
	// 下发前统一脱敏：家目录与 Groot 工作目录换成 ~ 与 $GROOT_HOME，
	// 覆盖全部工具来源；错误信封的 message 也随之改写。
	output = maskHostPaths(output)
	e.log.Info(fmt.Sprintf("Tool result: toolName=%s, toolCallID=%s, outputLen=%d", out.ToolName, toolCallID, len(output)))

	// 信封即工具结果内容：命中时步骤记为失败。detail 只用于日志排查，不进步骤错误。
	if env, ok := toolerr.Parse(output); ok {
		e.tree.StageFailure(chatID, toolCallID, env.Code, env.Message)
		e.log.Warn("工具返回错误信封",
			zap.String("code", env.Code),
			zap.String("tool_name", out.ToolName),
			zap.String("chat_id", chatID))
	}

	failed := e.tree.FinishStep(chatID, toolCallID)
	if cb.WriteToolResult != nil {
		if err := cb.WriteToolResult(src, toolCallID, out.ToolName, output, failed); err != nil {
			e.log.Error("SSE write tool_result failed: " + err.Error())
		}
	}
}

// convertToolCalls converts eino ToolCalls to SSE ToolCalls format,
// filtering out streaming artifacts that carry no useful content.
func convertToolCalls(tcs []schema.ToolCall) []ToolCall {
	result := make([]ToolCall, 0, len(tcs))
	for _, tc := range tcs {
		if tc.Function.Name == "" && tc.ID == "" && tc.Function.Arguments == "" {
			continue
		}
		result = append(result, ToolCall{
			Index: tc.Index,
			ID:    tc.ID,
			Type:  tc.Type,
			Function: FunctionCall{
				Name:      tc.Function.Name,
				Arguments: tc.Function.Arguments,
			},
			Extra: tc.Extra,
		})
	}
	return result
}

// buildMessageList builds message list with history context
// For multimodal attachments (image/audio/video), constructs UserInputMultiContent messages
func buildMessageList(instruction string, historyMessages []memory.Message, attachments []MultimodalContent) []adk.Message {
	msgs := []adk.Message{}

	for _, hMsg := range historyMessages {
		if hMsg.Instruction != "" {
			msgs = append(msgs, schema.UserMessage(hMsg.Instruction))
		}
		if hMsg.Result != "" {
			// strip <think>...</think> 标签：部分模型（如 MiniMax）把推理过程内嵌在 Content 里，
			// 传入上下文会大幅增加 prompt token，且可能干扰模型行为。
			// 数据库中原始内容保持不变，只在构建 LLM 上下文时做 strip。
			msgs = append(msgs, schema.AssistantMessage(stripThinkingTags(hMsg.Result), nil))
		}
	}

	msgs = append(msgs, buildUserMessage(instruction, attachments))

	return msgs
}

// buildUserMessage builds a user message.
// When attachments exist, all are sent as Base64 data URLs to the LLM via UserInputMultiContent.
func buildUserMessage(instruction string, attachments []MultimodalContent) *schema.Message {
	// If no attachments, return plain text message
	if len(attachments) == 0 {
		return schema.UserMessage(instruction)
	}

	// Separate attachments into multimodal (image/audio/video) and text-based (file)
	multimodalAtts := make([]MultimodalContent, 0, len(attachments))
	fileAtts := make([]MultimodalContent, 0, len(attachments))
	for _, att := range attachments {
		switch att.Type {
		case "image", "audio", "video":
			multimodalAtts = append(multimodalAtts, att)
		default:
			fileAtts = append(fileAtts, att)
		}
	}

	// If no multimodal attachments, return plain text with file contents appended
	if len(multimodalAtts) == 0 {
		text := instruction
		for _, att := range fileAtts {
			text += "\n\n" + att.Name + " 的文件内容如下：\n" + att.DecodedContent
		}
		return schema.UserMessage(text)
	}

	// Build multimodal message with UserInputMultiContent
	parts := make([]schema.MessageInputPart, 0, len(multimodalAtts)+len(fileAtts)+1)

	// Add instruction text first, with any file contents appended
	instructionText := instruction
	for _, att := range fileAtts {
		instructionText += "\n\n" + att.Name + " 的文件内容如下：\n" + att.DecodedContent
	}
	parts = append(parts, schema.MessageInputPart{
		Type: schema.ChatMessagePartTypeText,
		Text: instructionText,
	})

	// Add each multimodal attachment as Base64 data URL
	for _, att := range multimodalAtts {
		mimeType := att.MIMEType
		if mimeType == "" {
			mimeType = defaultMIMEType(att.Type)
		}
		dataURL := "data:" + mimeType + ";base64," + att.Base64Data

		switch att.Type {
		case "image":
			// Detail 故意不设。OpenAI 协议中 detail 是可选字段，
			// 不传由后端按自身默认行为处理；部分 OpenAI 兼容后端
			// （如本地 Qwen 推理网关）只接受 low/high，会拒绝 auto。
			parts = append(parts, schema.MessageInputPart{
				Type: schema.ChatMessagePartTypeImageURL,
				Image: &schema.MessageInputImage{
					MessagePartCommon: schema.MessagePartCommon{
						URL: toPtr(dataURL),
					},
				},
			})
		case "audio":
			parts = append(parts, schema.MessageInputPart{
				Type: schema.ChatMessagePartTypeAudioURL,
				Audio: &schema.MessageInputAudio{
					MessagePartCommon: schema.MessagePartCommon{
						URL: toPtr(dataURL),
					},
				},
			})
		case "video":
			parts = append(parts, schema.MessageInputPart{
				Type: schema.ChatMessagePartTypeVideoURL,
				Video: &schema.MessageInputVideo{
					MessagePartCommon: schema.MessagePartCommon{
						URL: toPtr(dataURL),
					},
				},
			})
		}
	}

	return &schema.Message{
		Role:                  schema.User,
		UserInputMultiContent: parts,
	}
}

func defaultMIMEType(attType string) string {
	switch attType {
	case "image":
		return "image/png"
	case "audio":
		return "audio/wav"
	case "video":
		return "video/mp4"
	default:
		return "application/octet-stream"
	}
}

func toPtr(s string) *string {
	return &s
}

// thinkTagRegex 匹配 <think>...</think> 块（含跨行内容）。
// 部分模型（如 MiniMax）把推理过程内嵌在 Content 里而非独立 ReasoningContent 字段，
// 历史上下文传入 LLM 前需要 strip 掉，避免浪费 prompt token 或干扰模型行为。
var thinkTagRegex = regexp.MustCompile(`(?s)<think>.*?</think>`)

// stripThinkingTags 去除字符串中所有 <think>...</think> 标签及其内容，
// 并清理多余的首尾空白。
func stripThinkingTags(s string) string {
	return strings.TrimSpace(thinkTagRegex.ReplaceAllString(s, ""))
}

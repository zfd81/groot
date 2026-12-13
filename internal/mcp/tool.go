package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/mark3labs/mcp-go/mcp"
	"go.uber.org/zap"

	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/toolerr"
)

// toolCaller 是构造 MCP 工具所需的最小客户端接口，client.MCPClient 满足它。
type toolCaller interface {
	CallTool(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error)
}

// AbortError 表示在 error_policy=abort 的 MCP 上发生了工具级或传输级错误。
// 工具以返回 error 的方式终止本轮执行；Code 对应工具错误信封的错误码。
type AbortError struct {
	Code     string
	Message  string
	Detail   string
	ToolName string
}

// Error 返回面向用户的错误信息。
func (e *AbortError) Error() string { return e.Message }

// mcpTool 把一个 MCP 工具适配为 eino 的 tool.InvokableTool。
// 它取代 eino-ext 的现成适配，以便精确区分业务错误（IsError）、传输错误、
// 超时与取消，并施加单次调用超时与请求级熔断。
type mcpTool struct {
	mcpName   string
	cli       toolCaller
	timeout   time.Duration
	policy    string
	threshold int
	info      *schema.ToolInfo
	headers   http.Header
	available []string
	log       *logger.Logger
}

// newMCPTool 构造一个 MCP 工具适配器。name 为工具名，cfg 提供超时、错误策略
// 与熔断阈值，available 是该 MCP 当前可调用的工具名清单。
func newMCPTool(name string, cli toolCaller, cfg *MCPConfig, info *schema.ToolInfo, headers http.Header, available []string, log *logger.Logger) *mcpTool {
	if info == nil {
		info = &schema.ToolInfo{Name: name}
	}
	return &mcpTool{
		mcpName:   cfg.Name,
		cli:       cli,
		timeout:   cfg.CallTimeout(),
		policy:    cfg.Policy(),
		threshold: cfg.FailureThreshold(),
		info:      info,
		headers:   headers,
		available: available,
		log:       log,
	}
}

var _ tool.InvokableTool = (*mcpTool)(nil)

// Info 返回工具元信息。
func (t *mcpTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return t.info, nil
}

// InvokableRun 执行一次 MCP 工具调用。
//
// 错误处置严格按以下优先级进行：取消优先于熔断，熔断优先于实际调用；
// 工具不存在不计入熔断；超时与其他传输错误计入熔断；IsError 是业务错误，
// 作为工具结果回传但不计入熔断。
func (t *mcpTool) InvokableRun(ctx context.Context, argumentsInJSON string, _ ...tool.Option) (string, error) {
	start := time.Now()

	// 1. 取消优先于一切，交给引擎按取消处理。
	if err := ctx.Err(); err != nil {
		return "", err
	}

	// 2. 本次请求内该 MCP 已熔断：直接降级，不再访问 Server。
	state := RequestStateFrom(ctx)
	if state.IsOpen(t.mcpName) {
		msg := fmt.Sprintf("该 MCP 本次请求已不可用，不要再调用该工具（MCP：%s，工具：%s）", t.mcpName, t.info.Name)
		return t.fail(ctx, toolerr.CodeToolUnavailable, msg, "", levelError, start, nil)
	}

	args := strings.TrimSpace(argumentsInJSON)
	if args == "" {
		args = "{}"
	}

	// 3. 入参不是合法 JSON：模型可自行纠正，不访问 Server，也不计入熔断。
	if !json.Valid([]byte(args)) {
		msg := fmt.Sprintf("工具 %s 的入参不是合法 JSON，请修正参数格式后重试（MCP：%s）。", t.info.Name, t.mcpName)
		return t.fail(ctx, toolerr.CodeToolArgumentsInvalid, msg, args, levelWarn, start, nil)
	}

	// 4. 在单次调用超时内执行。
	callCtx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()

	result, err := t.cli.CallTool(callCtx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{
			Name:      t.info.Name,
			Arguments: json.RawMessage(args),
		},
		Header: t.headers,
	})
	if err != nil {
		// 5a. 请求上下文已结束：取消或上游超时，不产生信封。
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		// 5b. 协议错误表明工具不存在：附可用工具清单，不计入熔断。
		if isToolNotFound(err) {
			msg := fmt.Sprintf("工具 %s 不存在：MCP %s 未提供该工具，请从可用工具中选择。", t.info.Name, t.mcpName)
			if len(t.available) > 0 {
				msg += "可用工具：" + strings.Join(t.available, "、")
			} else {
				msg += "当前没有可用的工具。"
			}
			return t.fail(ctx, toolerr.CodeToolNotFound, msg, err.Error(), levelWarn, start, err)
		}
		// 5c. Server 以 INVALID_PARAMS 拒绝入参：是模型的参数错误，可纠正，不计入熔断。
		if errors.Is(err, mcp.ErrInvalidParams) {
			msg := fmt.Sprintf("工具 %s 的参数不合法：MCP %s 拒绝了本次入参，请调整参数后重试。", t.info.Name, t.mcpName)
			return t.fail(ctx, toolerr.CodeToolArgumentsInvalid, msg, err.Error(), levelWarn, start, err)
		}
		// 5d. 本次调用超时：计入熔断。
		state.MarkFailure(t.mcpName, t.threshold)
		if callCtx.Err() != nil {
			msg := fmt.Sprintf("调用工具 %s 超时（MCP %s 本次不可用），可稍后重试或改用其他工具。", t.info.Name, t.mcpName)
			return t.fail(ctx, toolerr.CodeToolTimeout, msg, err.Error(), levelError, start, err)
		}
		// 5e. 其他传输错误：计入熔断。
		msg := fmt.Sprintf("调用工具 %s 失败：MCP %s 本次不可用，请改用其他工具或稍后重试。", t.info.Name, t.mcpName)
		return t.fail(ctx, toolerr.CodeToolUnavailable, msg, err.Error(), levelError, start, err)
	}

	// 6. Server 正常响应：清零连续失败计数。
	state.MarkSuccess(t.mcpName)

	if result.IsError {
		detail, _ := json.Marshal(result)
		msg := textContent(result)
		if msg == "" {
			msg = fmt.Sprintf("工具 %s 执行失败", t.info.Name)
		}
		return t.fail(ctx, toolerr.CodeToolExecutionError, msg, string(detail), levelWarn, start, nil)
	}

	// 7. 成功：原样返回结果 JSON。
	data, err := json.Marshal(result)
	if err != nil {
		msg := fmt.Sprintf("工具 %s 的结果无法序列化：%v", t.info.Name, err)
		return t.fail(ctx, toolerr.CodeToolUnavailable, msg, err.Error(), levelError, start, err)
	}
	t.logCall(ctx, levelInfo, "", start, nil)
	return string(data), nil
}

// fail 记录日志并构造错误信封；abort 策略下改为返回 *AbortError。
func (t *mcpTool) fail(ctx context.Context, code, message, detail string, level logLevel, start time.Time, err error) (string, error) {
	env := toolerr.New(code, message, detail)
	t.logCall(ctx, level, code, start, err)
	if t.policy == ErrorPolicyAbort {
		return "", &AbortError{Code: env.Code, Message: env.Message, Detail: env.Detail, ToolName: t.info.Name}
	}
	return env.JSON(), nil
}

type logLevel int

const (
	levelInfo logLevel = iota
	levelWarn
	levelError
)

// logCall 输出结构化调用日志。使用执行器注入 ctx 的会话 logger（携带
// session_id），字段为 chat_id、mcp_name、tool_name、code、duration_ms。
// 适配层从 ctx 取不到对话 ID，chat_id 记为空串；不记录任何请求头，避免泄露认证信息。
func (t *mcpTool) logCall(ctx context.Context, level logLevel, code string, start time.Time, err error) {
	log := logger.FromContext(ctx)
	if log == nil {
		log = t.log
	}
	if log == nil {
		return
	}
	fields := []zap.Field{
		zap.String("chat_id", ""),
		zap.String("mcp_name", t.mcpName),
		zap.String("tool_name", t.info.Name),
		zap.String("code", code),
		zap.Int64("duration_ms", time.Since(start).Milliseconds()),
	}
	if err != nil {
		fields = append(fields, zap.Error(err))
	}
	switch level {
	case levelError:
		log.Error("MCP 工具调用失败", fields...)
	case levelWarn:
		log.Warn("MCP 工具调用失败", fields...)
	default:
		log.Info("MCP 工具调用成功", fields...)
	}
}

// textContent 提取结果中所有文本内容，以换行连接。
func textContent(result *mcp.CallToolResult) string {
	if result == nil {
		return ""
	}
	var texts []string
	for _, c := range result.Content {
		switch v := c.(type) {
		case mcp.TextContent:
			texts = append(texts, v.Text)
		case *mcp.TextContent:
			if v != nil {
				texts = append(texts, v.Text)
			}
		}
	}
	return strings.Join(texts, "\n")
}

// isToolNotFound 判断传输错误是否表明工具不存在。
func isToolNotFound(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, mcp.ErrMethodNotFound) {
		return true
	}
	if errors.Is(err, mcp.ErrInvalidParams) {
		msg := strings.ToLower(err.Error())
		return strings.Contains(msg, "not found") || strings.Contains(msg, "unknown tool")
	}
	return false
}

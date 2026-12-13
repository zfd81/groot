package agent

import (
	"context"
	"errors"
	"strings"

	"github.com/cloudwego/eino/adk"

	"github.com/zfd81/groot/internal/llm"
	"github.com/zfd81/groot/internal/mcp"
)

// RunError 是一次执行终止的判定结果。
// Code 是对外可枚举的错误码；Message 是面向用户的文案，不包含堆栈或原始内部错误；
// Cause 保留原始错误，供日志记录与 errors.Is/As 追溯。
type RunError struct {
	Code    string
	Message string
	Cause   error
}

// Error 返回面向用户的错误文案。
func (e *RunError) Error() string { return e.Message }

// Unwrap 返回原始错误，使 errors.Is/As 能沿 Cause 继续追溯。
func (e *RunError) Unwrap() error { return e.Cause }

// 终止判定的错误码。CodeExecutionError 已在 executor.go 中定义，此处直接复用。
const (
	// CodeLLMUnavailable 表示模型服务不可用：鉴权失败、限流、网络不通或响应超时。
	CodeLLMUnavailable = "llm_unavailable"
	// CodeContextLengthExceeded 表示上下文超出模型窗口。
	CodeContextLengthExceeded = "context_length_exceeded"
	// CodeMaxIterationsExceeded 表示触达最大执行步数。
	CodeMaxIterationsExceeded = "max_iterations_exceeded"
	// CodeAgentUnavailable 表示指定的 Agent 或模型不存在、不可用。
	CodeAgentUnavailable = "agent_unavailable"
)

// 面向用户的终止文案。统一通过常量维护，避免散落各处导致口径不一致。
const (
	msgLLMUnavailable   = "模型服务暂时不可用，请稍后重试"
	msgLLMTimeout       = "模型响应超时，请稍后重试"
	msgContextLength    = "上下文过长，建议新开会话或减少引用内容"
	msgMaxIterations    = "已达到最大执行步数，任务未完成；已产出的内容已保留，可继续追问或拆分任务"
	msgExecution        = "执行失败，请稍后重试或联系管理员"
	msgAgentUnavailable = "指定的 Agent 不存在或不可用"
)

// llmAvailabilityMarkers 是模型服务不可用的文本特征（全部小写比较）。
// 仅作为类型判定失败后的兜底，不依赖具体模型的错误文案。
var llmAvailabilityMarkers = []string{
	"401",
	"403",
	"429",
	"quota",
	"rate limit",
	"connection refused",
	"dial tcp",
	"no such host",
	"timeout",
	"unauthorized",
	"invalid api key",
}

// contextLengthMarkers 是上下文超限的文本特征（全部小写比较）。
var contextLengthMarkers = []string{
	"context length",
	"maximum context",
	"context_length_exceeded",
	"too many tokens",
	"prompt is too long",
}

// classifyTermination 把一次执行的终止错误归类为 RunError。
// ctx 已取消（请求断开、用户停止）或错误链中带 context.Canceled 时返回 nil，由调用方按取消处理；
// 其余情况始终返回非 nil，最差归为 execution_error。
// 判定顺序：取消 → 工具中止错误 → 单步 LLM 超时 → 最大步数 → Agent/模型不可用 → 上下文超限 → 其余。
func classifyTermination(ctx context.Context, err error) *RunError {
	if ctx != nil && ctx.Err() != nil {
		return nil
	}
	if err == nil {
		return nil
	}
	// 请求未取消但错误链里已是取消结果：同属取消，不写 error 事件。
	if errors.Is(err, context.Canceled) {
		return nil
	}

	// 工具按 error_policy=abort 中止：沿用工具错误的码与面向用户的信息。
	var abortErr *mcp.AbortError
	if errors.As(err, &abortErr) {
		return &RunError{Code: abortErr.Code, Message: abortErr.Message, Cause: err}
	}

	// 单步 LLM 调用超时：排在最大步数之前，超时不应被误判为触达步数上限。
	if errors.Is(err, context.DeadlineExceeded) {
		return &RunError{Code: CodeLLMUnavailable, Message: msgLLMTimeout, Cause: err}
	}

	if isMaxIterations(err) {
		return &RunError{Code: CodeMaxIterationsExceeded, Message: msgMaxIterations, Cause: err}
	}

	// Agent 或模型不可用：缺失、禁用、未配置默认模型。
	if errors.Is(err, llm.ErrModelNotFound) ||
		errors.Is(err, llm.ErrModelDisabled) ||
		errors.Is(err, llm.ErrNoDefaultModel) {
		return &RunError{Code: CodeAgentUnavailable, Message: msgAgentUnavailable, Cause: err}
	}

	lower := strings.ToLower(err.Error())
	if containsAny(lower, contextLengthMarkers) {
		return &RunError{Code: CodeContextLengthExceeded, Message: msgContextLength, Cause: err}
	}
	if containsAny(lower, llmAvailabilityMarkers) {
		return &RunError{Code: CodeLLMUnavailable, Message: msgLLMUnavailable, Cause: err}
	}
	// 文本兜底的最大步数判定：部分错误在包装层丢掉了左侧的哨兵错误。
	if errors.Is(err, adk.ErrExceedMaxIterations) || strings.Contains(lower, "exceeds max iterations") {
		return &RunError{Code: CodeMaxIterationsExceeded, Message: msgMaxIterations, Cause: err}
	}

	return &RunError{Code: CodeExecutionError, Message: msgExecution, Cause: err}
}

// isMaxIterations 报告 err 是否由最大执行步数触发，支持任意层级的错误包装。
func isMaxIterations(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, adk.ErrExceedMaxIterations) {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "exceeds max iterations")
}

// containsAny 报告 s 是否包含 markers 中的任一子串；s 与 markers 须已小写。
func containsAny(s string, markers []string) bool {
	for _, m := range markers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

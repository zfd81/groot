// Package toolerr 定义 MCP 工具返回的错误信封。
//
// 工具在出错时把 Envelope 序列化为 JSON 作为工具结果返回，Agent 引擎
// 解析该信封并据此把对应步骤标记为失败。
package toolerr

import (
	"encoding/json"
	"strconv"
)

const (
	// EnvelopeType 是错误信封的固定类型标识。
	EnvelopeType = "groot_tool_error"
	// MaxDetailRunes 是 Detail 字段允许的最大字符（rune）数。
	MaxDetailRunes = 4096

	// 错误码。
	CodeToolExecutionError   = "tool_execution_error"
	CodeToolTimeout          = "tool_timeout"
	CodeToolUnavailable      = "tool_unavailable"
	CodeToolNotFound         = "tool_not_found"
	CodeToolArgumentsInvalid = "tool_arguments_invalid"
)

// 截断标注，追加在被截断文本末尾。
const truncatedSuffix = "…（已截断）"

// maxMessageRunes 是 Message 字段允许的最大字符（rune）数。
const maxMessageRunes = 1024

// Envelope 是工具错误信封。
type Envelope struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Detail  string `json:"detail,omitempty"`
}

// New 构造错误信封。Message 与 Detail 均做 rune 截断，
// 被截断的文本末尾追加 "…（已截断）" 标注。
func New(code, message, detail string) Envelope {
	return Envelope{
		Type:    EnvelopeType,
		Code:    code,
		Message: truncateRunes(message, maxMessageRunes),
		Detail:  truncateRunes(detail, MaxDetailRunes),
	}
}

// JSON 返回信封的 JSON 字符串。序列化失败时返回手工拼接的最小对象。
func (e Envelope) JSON() string {
	b, err := json.Marshal(e)
	if err != nil {
		return `{"type":` + strconv.Quote(EnvelopeType) +
			`,"code":` + strconv.Quote(e.Code) +
			`,"message":` + strconv.Quote(e.Message) + `}`
	}
	return string(b)
}

// Parse 解析工具结果，若其为合法的错误信封则返回信封与 true。
func Parse(content string) (Envelope, bool) {
	var e Envelope
	if err := json.Unmarshal([]byte(content), &e); err != nil {
		return Envelope{}, false
	}
	if e.Type != EnvelopeType || e.Code == "" {
		return Envelope{}, false
	}
	return e, true
}

// truncateRunes 按 rune 截断字符串，保证结果不超过 max 个 rune；
// 截断时末尾追加 truncatedSuffix。
func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	suffix := []rune(truncatedSuffix)
	keep := max - len(suffix)
	if keep < 0 {
		keep = 0
	}
	return string(runes[:keep]) + truncatedSuffix
}

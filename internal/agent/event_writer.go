package agent

// EventSource 标识一个事件出自哪次执行。零值表示顶层执行者；
// 被委派执行带上 Agent 名、自己的 chat_id、发起方的 chat_id 与实际使用的模型。
type EventSource struct{ AgentName, ChatID, ParentChatID, Model string }

// EventWriter 是对话执行期间的事件写出接口，SSEWriter 与 Aggregator 都实现它。
// 执行器只依赖该接口，从而同一套对话流程既能以 SSE 流式输出，也能聚合为非流式结果。
type EventWriter interface {
	// SetModel 设置顶层执行者实际使用的模型名。
	SetModel(model string)
	WriteThinking(src EventSource, content string) error
	WriteMessage(src EventSource, content string) error
	WriteToolCalls(src EventSource, toolCalls []ToolCall) error
	WriteFinish(src EventSource, reason string) error
	WriteToolResult(src EventSource, toolCallID, toolName, content string, isError bool) error
	WriteError(src EventSource, code, message string) error
	WriteUsage(usage TokenUsage) error
	WriteDone() error
}

// 编译期确认 SSEWriter 实现了 EventWriter。
var _ EventWriter = (*SSEWriter)(nil)

// nopEventWriter 供不需要事件输出的执行路径（Web 静默调用）使用。
type nopEventWriter struct{}

// NopEventWriter 返回一个丢弃全部事件的 EventWriter。
func NopEventWriter() EventWriter { return nopEventWriter{} }

func (nopEventWriter) SetModel(string) {}

func (nopEventWriter) WriteThinking(EventSource, string) error { return nil }

func (nopEventWriter) WriteMessage(EventSource, string) error { return nil }

func (nopEventWriter) WriteToolCalls(EventSource, []ToolCall) error { return nil }

func (nopEventWriter) WriteFinish(EventSource, string) error { return nil }

func (nopEventWriter) WriteToolResult(EventSource, string, string, string, bool) error { return nil }

func (nopEventWriter) WriteError(EventSource, string, string) error { return nil }

func (nopEventWriter) WriteUsage(TokenUsage) error { return nil }

func (nopEventWriter) WriteDone() error { return nil }

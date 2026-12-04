package agent

import (
	"context"
	"sync"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// scriptedState 是 scriptedModel 及其 WithTools 派生实例共享的记录区。
type scriptedState struct {
	mu        sync.Mutex
	script    func(call int, input []*schema.Message) *schema.Message
	calls     int
	inputs    [][]*schema.Message
	toolInfos [][]*schema.ToolInfo
}

// scriptedModel 是按脚本应答的假模型，满足 model.BaseChatModel
// （llm.NewChatModel 的返回类型，也是 adk.ChatModelAgentConfig.Model 所需的
// model.BaseModel[*schema.Message]）以及 model.ToolCallingChatModel。并发安全。
//
// adk 通过 model.WithTools 调用选项下发工具定义；WithTools 方法绑定的工具
// 仅在调用选项未携带工具时作为记录的回退值。
type scriptedModel struct {
	state *scriptedState
	bound []*schema.ToolInfo
}

var (
	_ model.BaseChatModel        = (*scriptedModel)(nil)
	_ model.ToolCallingChatModel = (*scriptedModel)(nil)
)

// newScriptedModel 创建假模型。script 的 call 参数是该模型从 0 开始的调用序号，
// input 是本次调用收到的消息；返回值作为本次的 assistant 消息。
func newScriptedModel(script func(call int, input []*schema.Message) *schema.Message) *scriptedModel {
	return &scriptedModel{state: &scriptedState{script: script}}
}

func (m *scriptedModel) respond(input []*schema.Message, opts []model.Option) *schema.Message {
	tools := m.bound
	if o := model.GetCommonOptions(nil, opts...); o != nil && o.Tools != nil {
		tools = o.Tools
	}

	s := m.state
	s.mu.Lock()
	call := s.calls
	s.calls++
	s.inputs = append(s.inputs, append([]*schema.Message(nil), input...))
	s.toolInfos = append(s.toolInfos, append([]*schema.ToolInfo(nil), tools...))
	s.mu.Unlock()

	out := *s.script(call, input)
	out.ResponseMeta = &schema.ResponseMeta{
		Usage: &schema.TokenUsage{PromptTokens: 10, CompletionTokens: 5},
	}
	return &out
}

// Generate 返回脚本给出的 assistant 消息。
func (m *scriptedModel) Generate(_ context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	return m.respond(input, opts), nil
}

// Stream 返回只含脚本那一条消息的流。
func (m *scriptedModel) Stream(_ context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return schema.StreamReaderFromArray([]*schema.Message{m.respond(input, opts)}), nil
}

// WithTools 返回绑定了工具、与接收者共享脚本与记录的新实例，不修改接收者。
func (m *scriptedModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return &scriptedModel{state: m.state, bound: tools}, nil
}

// Inputs 返回每次调用收到的消息，按调用序号排列。
func (m *scriptedModel) Inputs() [][]*schema.Message {
	m.state.mu.Lock()
	defer m.state.mu.Unlock()
	return append([][]*schema.Message(nil), m.state.inputs...)
}

// ToolInfos 返回每次调用收到的工具定义，按调用序号排列。
func (m *scriptedModel) ToolInfos() [][]*schema.ToolInfo {
	m.state.mu.Lock()
	defer m.state.mu.Unlock()
	return append([][]*schema.ToolInfo(nil), m.state.toolInfos...)
}

// toolCallMsg 构造一条只含单个工具调用的 assistant 消息。
func toolCallMsg(id, name, argsJSON string) *schema.Message {
	return schema.AssistantMessage("", []schema.ToolCall{{
		ID:       id,
		Type:     "function",
		Function: schema.FunctionCall{Name: name, Arguments: argsJSON},
	}})
}

// textMsg 构造一条纯文本 assistant 消息。
func textMsg(s string) *schema.Message {
	return schema.AssistantMessage(s, nil)
}

// drainEvents 读完迭代器并按到达顺序返回事件。流式消息读到 EOF 并拼成完整
// 消息，写回 MessageOutput.Message（IsStreaming 置 false）；读流出错时记入
// 事件的 Err。
func drainEvents(iter *adk.AsyncIterator[*adk.AgentEvent]) []*adk.AgentEvent {
	var events []*adk.AgentEvent
	for {
		ev, ok := iter.Next()
		if !ok {
			return events
		}
		if ev.Output != nil && ev.Output.MessageOutput != nil && ev.Output.MessageOutput.IsStreaming {
			mv := ev.Output.MessageOutput
			msg, err := mv.GetMessage()
			if err != nil && ev.Err == nil {
				ev.Err = err
			}
			mv.Message = msg
			mv.MessageStream = nil
			mv.IsStreaming = false
		}
		events = append(events, ev)
	}
}

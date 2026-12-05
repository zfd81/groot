package agent

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

// 本文件验证统一 Agent 设计所依赖的三条 eino v0.9.23 行为前提。

// premisePassThroughTool 是测试内的直通工具：每次调用现场建一个被委派 Agent，
// 包成 adk.NewAgentTool 后把 args 与 opts 原样传下去。
type premisePassThroughTool struct {
	name  string
	build func(ctx context.Context) (adk.Agent, error)
}

func (p *premisePassThroughTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: p.name,
		Desc: "delegate the request to another agent",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"request": {Desc: "request to be processed", Required: true, Type: schema.String},
		}),
	}, nil
}

func (p *premisePassThroughTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	inner, err := p.build(ctx)
	if err != nil {
		return "", err
	}
	return adk.NewAgentTool(ctx, inner).(tool.InvokableTool).InvokableRun(ctx, args, opts...)
}

// premiseEchoTool 是不涉及 Agent 的普通工具。
type premiseEchoTool struct{}

func (premiseEchoTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "echo",
		Desc: "echo the text back",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"text": {Desc: "text to echo", Required: true, Type: schema.String},
		}),
	}, nil
}

func (premiseEchoTool) InvokableRun(_ context.Context, args string, _ ...tool.Option) (string, error) {
	return args, nil
}

// premiseAgent 用给定名字、模型与工具建 ChatModelAgent；有工具时打开
// EmitInternalEvents。
func premiseAgent(t *testing.T, ctx context.Context, name string, m *scriptedModel, tools ...tool.BaseTool) adk.Agent {
	t.Helper()
	a, err := newPremiseAgent(ctx, name, m, tools...)
	if err != nil {
		t.Fatalf("NewChatModelAgent(%s): %v", name, err)
	}
	return a
}

func newPremiseAgent(ctx context.Context, name string, m *scriptedModel, tools ...tool.BaseTool) (adk.Agent, error) {
	cfg := &adk.ChatModelAgentConfig{
		Name:        name,
		Description: "premise test agent",
		Instruction: "You are a test agent.",
		Model:       m,
	}
	if len(tools) > 0 {
		cfg.ToolsConfig = adk.ToolsConfig{
			ToolsNodeConfig:    compose.ToolsNodeConfig{Tools: tools},
			EmitInternalEvents: true,
		}
	}
	return adk.NewChatModelAgent(ctx, cfg)
}

// runPremise 以流式 Runner 运行 Agent 并收齐顶层事件；任何事件带 Err 即失败。
func runPremise(t *testing.T, ctx context.Context, a adk.Agent) []*adk.AgentEvent {
	t.Helper()
	runner := adk.NewRunner(ctx, adk.RunnerConfig{Agent: a, EnableStreaming: true})
	events := drainEvents(runner.Run(ctx, []adk.Message{schema.UserMessage("go")}))
	if len(events) == 0 {
		t.Fatal("no events received")
	}
	for i, ev := range events {
		if ev.Err != nil {
			t.Fatalf("event %d (agent %q) carries error: %v", i, ev.AgentName, ev.Err)
		}
	}
	return events
}

// assistantMsg 返回事件携带的 assistant 消息；不是 assistant 消息事件时返回 nil。
func assistantMsg(ev *adk.AgentEvent) *schema.Message {
	if ev.Output == nil || ev.Output.MessageOutput == nil {
		return nil
	}
	mv := ev.Output.MessageOutput
	if mv.Role != schema.Assistant || mv.Message == nil {
		return nil
	}
	return mv.Message
}

func TestEinoPremise_EventAgentNameIsConfiguredName(t *testing.T) {
	const id = "20261203120000000"
	ctx := context.Background()

	m := newScriptedModel(func(call int, _ []*schema.Message) *schema.Message {
		if call == 0 {
			return toolCallMsg("c1", "echo", `{"text":"hi"}`)
		}
		return textMsg("done")
	})
	events := runPremise(t, ctx, premiseAgent(t, ctx, id, m, premiseEchoTool{}))

	// 一条工具调用 assistant 消息、一条工具结果、一条最终 assistant 消息。
	if len(events) < 3 {
		t.Fatalf("got %d events, want at least 3", len(events))
	}
	for i, ev := range events {
		if ev.AgentName != id {
			t.Errorf("event %d AgentName = %q, want %q", i, ev.AgentName, id)
		}
	}

	inputs := m.Inputs()
	if len(inputs) != 2 {
		t.Fatalf("model called %d times, want 2", len(inputs))
	}
	for call, msgs := range inputs {
		if len(msgs) == 0 {
			t.Errorf("call %d received no messages", call)
		}
		for j, msg := range msgs {
			if strings.Contains(msg.Content, id) {
				t.Errorf("call %d message %d (%s) content leaks agent name: %q", call, j, msg.Role, msg.Content)
			}
		}
	}

	toolInfos := m.ToolInfos()
	if len(toolInfos) != 2 {
		t.Fatalf("recorded %d tool info sets, want 2", len(toolInfos))
	}
	for call, infos := range toolInfos {
		if len(infos) == 0 {
			t.Errorf("call %d received no tool infos", call)
		}
		for _, info := range infos {
			if strings.Contains(info.Name, id) || strings.Contains(info.Desc, id) {
				t.Errorf("call %d tool info leaks agent name: name=%q desc=%q", call, info.Name, info.Desc)
			}
		}
	}
}

func TestEinoPremise_TwoLevelNestingForwardsEvents(t *testing.T) {
	const (
		idR = "20261203120000001"
		idA = "20261203120000002"
		idB = "20261203120000003"
	)
	ctx := context.Background()

	modelB := newScriptedModel(func(int, []*schema.Message) *schema.Message {
		return textMsg("answer from B")
	})
	modelA := newScriptedModel(func(call int, _ []*schema.Message) *schema.Message {
		if call == 0 {
			return toolCallMsg("a1", "delegate_b", `{"request":"ask B"}`)
		}
		return textMsg("answer from A")
	})
	modelR := newScriptedModel(func(call int, _ []*schema.Message) *schema.Message {
		if call == 0 {
			return toolCallMsg("r1", "delegate_a", `{"request":"ask A"}`)
		}
		return textMsg("answer from R")
	})

	toB := &premisePassThroughTool{name: "delegate_b", build: func(ctx context.Context) (adk.Agent, error) {
		return newPremiseAgent(ctx, idB, modelB)
	}}
	toA := &premisePassThroughTool{name: "delegate_a", build: func(ctx context.Context) (adk.Agent, error) {
		return newPremiseAgent(ctx, idA, modelA, toB)
	}}
	events := runPremise(t, ctx, premiseAgent(t, ctx, idR, modelR, toA))

	names := map[string]int{}
	for _, ev := range events {
		names[ev.AgentName]++
	}
	if len(names) != 3 || names[idR] == 0 || names[idA] == 0 || names[idB] == 0 {
		t.Fatalf("event AgentName set = %v, want exactly {%s, %s, %s}", names, idR, idA, idB)
	}

	idxB, idxRFinal := -1, -1
	for i, ev := range events {
		msg := assistantMsg(ev)
		if msg == nil {
			continue
		}
		if ev.AgentName == idB && idxB < 0 {
			if msg.Content != "answer from B" {
				t.Errorf("B assistant content = %q, want %q", msg.Content, "answer from B")
			}
			idxB = i
		}
		if ev.AgentName == idR && len(msg.ToolCalls) == 0 {
			if msg.Content != "answer from R" {
				t.Errorf("R final assistant content = %q, want %q", msg.Content, "answer from R")
			}
			idxRFinal = i
		}
	}
	if idxB < 0 {
		t.Fatal("no assistant message event from B reached the top-level iterator")
	}
	if idxRFinal < 0 {
		t.Fatal("no final assistant message event from R")
	}
	if idxB >= idxRFinal {
		t.Errorf("B assistant event index %d is not before R final assistant event index %d", idxB, idxRFinal)
	}
}

func TestEinoPremise_ParallelSameConfigDistinctNames(t *testing.T) {
	const idR = "20261203120000010"
	childIDs := []string{"20261203120000011", "20261203120000012"}
	ctx := context.Background()

	// 两个被委派 Agent 共用同一份配置（含同一个模型），只有 Name 不同。
	childModel := newScriptedModel(func(int, []*schema.Message) *schema.Message {
		return textMsg("child answer")
	})
	modelR := newScriptedModel(func(call int, _ []*schema.Message) *schema.Message {
		if call == 0 {
			return schema.AssistantMessage("", []schema.ToolCall{
				{ID: "p1", Type: "function", Function: schema.FunctionCall{Name: "delegate", Arguments: `{"request":"one"}`}},
				{ID: "p2", Type: "function", Function: schema.FunctionCall{Name: "delegate", Arguments: `{"request":"two"}`}},
			})
		}
		return textMsg("answer from R")
	})

	var next atomic.Int32
	delegate := &premisePassThroughTool{name: "delegate", build: func(ctx context.Context) (adk.Agent, error) {
		return newPremiseAgent(ctx, childIDs[int(next.Add(1))-1], childModel)
	}}
	events := runPremise(t, ctx, premiseAgent(t, ctx, idR, modelR, delegate))

	if got := next.Load(); got != 2 {
		t.Fatalf("delegate tool ran %d times, want 2", got)
	}

	withUsage := map[string]int{}
	for _, ev := range events {
		msg := assistantMsg(ev)
		if msg == nil || msg.ResponseMeta == nil || msg.ResponseMeta.Usage == nil {
			continue
		}
		withUsage[ev.AgentName]++
	}
	for _, id := range childIDs {
		if withUsage[id] != 1 {
			t.Errorf("child %s: got %d assistant message events with Usage, want 1", id, withUsage[id])
		}
	}
}

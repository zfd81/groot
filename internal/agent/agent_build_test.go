package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/llm"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/memory"
	"github.com/zfd81/groot/internal/toolerr"
)

// fxRootID 是夹具中顶层执行的 chat_id。
const fxRootID = "20261203120000000"

// agentFixture 是装配与委派测试共用的夹具：t.TempDir() 下的真实 agents/ 目录、
// 注册表、执行树，以及按模型配置名分配假模型的解析函数。
//
// 约定：解析函数把配置名 name 解析为实际模型名 name+"-real"，未登记的配置名返回错误。
type agentFixture struct {
	dir   string
	reg   *AgentRegistry
	tree  *ExecutionTree
	scope *RunScope

	mu        sync.Mutex
	models    map[string]model.BaseChatModel
	requested []string
}

// agentMD 生成 agent.md。modelName、agentsLine 为空时省略对应字段。
func agentMD(description, modelName, agentsLine, body string) string {
	s := "---\n"
	if description != "" {
		s += "description: " + description + "\n"
	}
	if modelName != "" {
		s += "model: " + modelName + "\n"
	}
	if agentsLine != "" {
		s += agentsLine + "\n"
	}
	return s + "---\n" + body + "\n"
}

// simpleAgentMD 生成使用模型 m-<name>、agents 字段省略的 agent.md。
func simpleAgentMD(name string) string {
	return agentMD(name+" 的用途", "m-"+name, "", name+" 的提示词")
}

// newAgentFixture 按 defs（Agent 名 → agent.md 内容）建目录并构建注册表。
func newAgentFixture(t *testing.T, maxConc int, defs map[string]string) *agentFixture {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "agents")
	for name, content := range defs {
		writeAgentDef(t, dir, name, content)
	}
	reg := BuildAgentRegistry(context.Background(), dir, config.DelegationConfig{MaxConcurrency: maxConc}, nil, logger.NewNop())
	t.Cleanup(func() { reg.Close() })

	fx := &agentFixture{
		dir:    dir,
		reg:    reg,
		tree:   NewExecutionTree(fxRootID, MainAgentName, "go", time.Now()),
		models: make(map[string]model.BaseChatModel),
	}
	fx.scope = &RunScope{
		Registry:     reg,
		Tree:         fx.tree,
		SessionID:    "sess",
		MaxTaskLen:   1000,
		MaxResultLen: 1000,
		MaxDepth:     3,
		ExecTimeout:  30 * time.Second,
		Log:          logger.NewNop(),
	}
	reg.SetModelResolverForTest(func(_ context.Context, name string, _ time.Duration) (model.BaseChatModel, string, error) {
		fx.mu.Lock()
		defer fx.mu.Unlock()
		fx.requested = append(fx.requested, name)
		m, ok := fx.models[name]
		if !ok {
			return nil, "", fmt.Errorf("模型配置不可用: %w", missingModelError(name))
		}
		return m, name + "-real", nil
	})
	return fx
}

// missingModelError 是测试用的「模型不存在」错误：文案只带名称，
// 同时可被 errors.Is 识别为 llm.ErrModelNotFound，与生产解析错误一致。
type missingModelError string

func (e missingModelError) Error() string { return string(e) }

func (e missingModelError) Is(target error) bool { return target == llm.ErrModelNotFound }

// setModel 登记模型配置名对应的假模型。
func (fx *agentFixture) setModel(name string, m model.BaseChatModel) {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	fx.models[name] = m
}

// requestedModels 返回解析函数收到过的模型配置名，按到达顺序。
func (fx *agentFixture) requestedModels() []string {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	return append([]string(nil), fx.requested...)
}

// topRequest 返回以 groot 为执行者的顶层装配请求。
func (fx *agentFixture) topRequest() BuildRequest {
	return BuildRequest{
		ExecutionID: fxRootID,
		Chain:       []string{MainAgentName},
		Scope:       fx.scope,
	}
}

// buildTop 装配 groot 的顶层执行。
func (fx *agentFixture) buildTop(t *testing.T, req BuildRequest) adk.Agent {
	t.Helper()
	a, _, err := fx.reg.Main().Build(context.Background(), req)
	if err != nil {
		t.Fatalf("Build(groot): %v", err)
	}
	return a
}

// entry 返回已注册的 Agent 条目。
func (fx *agentFixture) entry(t *testing.T, name string) *AgentEntry {
	t.Helper()
	e, _, ok := fx.reg.Get(name)
	if !ok {
		t.Fatalf("agent %q not registered", name)
	}
	return e
}

// children 返回执行树中全部被委派执行的落库记录，按登记顺序。
func (fx *agentFixture) children() []*memory.ChatRecord {
	_, children := fx.tree.Records("sess", 1, "", "", time.Now())
	return children
}

// answerModel 返回总是回答 text 的假模型。
func answerModel(text string) *scriptedModel {
	return newScriptedModel(func(int, []*schema.Message) *schema.Message { return textMsg(text) })
}

// delegateCall 构造一条调用 call_agent 的 assistant 消息。
func delegateCall(id, agentName, task string) *schema.Message {
	args, _ := json.Marshal(map[string]string{"agent_name": agentName, "task": task})
	return toolCallMsg(id, "call_agent", string(args))
}

// delegateOnceModel 首次调用委派给 agentName，之后回答 final。
func delegateOnceModel(agentName, task, final string) *scriptedModel {
	return newScriptedModel(func(call int, _ []*schema.Message) *schema.Message {
		if call == 0 {
			return delegateCall("call-"+agentName, agentName, task)
		}
		return textMsg(final)
	})
}

func findTool(infos []*schema.ToolInfo, name string) *schema.ToolInfo {
	for _, info := range infos {
		if info.Name == name {
			return info
		}
	}
	return nil
}

// systemPrompt 返回一次模型输入中的 system 消息内容。
func systemPrompt(t *testing.T, msgs []*schema.Message) string {
	t.Helper()
	if len(msgs) == 0 || msgs[0].Role != schema.System {
		t.Fatalf("first model input message is not a system message: %+v", msgs)
	}
	return msgs[0].Content
}

// agentNameEnum 返回 call_agent 的 agent_name 参数枚举。
func agentNameEnum(t *testing.T, info *schema.ToolInfo) []string {
	t.Helper()
	js, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		t.Fatalf("ToJSONSchema: %v", err)
	}
	p, ok := js.Properties.Get("agent_name")
	if !ok {
		t.Fatal("call_agent has no agent_name parameter")
	}
	var names []string
	for _, v := range p.Enum {
		names = append(names, fmt.Sprint(v))
	}
	return names
}

const wantDelegationInstruction = `# Agent 委派

可以通过 call_agent 工具把独立任务委派给以下 Agent：

- a: a 的用途
- b: b 的用途

使用时机：任务与某个 Agent 的描述匹配，且可以独立完成。
不要使用：任务简单、只需直接回答，或没有合适的 Agent。
调用时 task 必须自带完成任务所需的完整上下文，被委派的 Agent 看不到当前对话历史。`

const wantDelegationToolDesc = `把任务委派给指定的 Agent 执行。可委派的 Agent：

- a: a 的用途
- b: b 的用途

参数:
  - agent_name: Agent 名称（必填）
  - task: 任务描述（必填）。被委派的 Agent 看不到当前对话历史，task 必须自带完成任务所需的完整上下文`

func TestModelName_Priority(t *testing.T) {
	top := []struct{ request, defined, want string }{
		{"req", "def", "req"},
		{"", "def", "def"},
		{"", "", ""},
	}
	for _, c := range top {
		if got := TopLevelModelName(c.request, c.defined); got != c.want {
			t.Errorf("TopLevelModelName(%q, %q) = %q, want %q", c.request, c.defined, got, c.want)
		}
	}
	delegated := []struct{ defined, caller, want string }{
		{"def", "caller", "def"},
		{"", "caller", "caller"},
	}
	for _, c := range delegated {
		if got := DelegatedModelName(c.defined, c.caller); got != c.want {
			t.Errorf("DelegatedModelName(%q, %q) = %q, want %q", c.defined, c.caller, got, c.want)
		}
	}
}

func TestBuild_TopLevelUsesRequestModelOverDefinition(t *testing.T) {
	cases := []struct {
		name, definedModel, requestModel, wantRequested string
	}{
		{"request wins", "m-def", "m-req", "m-req"},
		{"definition when request empty", "m-def", "", "m-def"},
		{"default when both empty", "", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fx := newAgentFixture(t, 0, map[string]string{
				MainAgentName: agentMD("", c.definedModel, "", "正文"),
			})
			fx.setModel(c.wantRequested, answerModel("ok"))

			req := fx.topRequest()
			req.RequestModel = c.requestModel
			req.CallerModel = "m-caller" // 顶层执行不看发起方模型
			_, resolved, err := fx.reg.Main().Build(context.Background(), req)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if got := fx.requestedModels(); !reflect.DeepEqual(got, []string{c.wantRequested}) {
				t.Errorf("resolver received %q, want [%q]", got, c.wantRequested)
			}
			want := c.wantRequested + "-real"
			if resolved != want {
				t.Errorf("resolved model = %q, want %q", resolved, want)
			}
			if info, _ := fx.tree.Info(fxRootID); info.Model != want {
				t.Errorf("tree model = %q, want %q", info.Model, want)
			}
		})
	}
}

func TestBuild_DelegatedUsesDefinitionOverCaller(t *testing.T) {
	cases := []struct {
		name, definedModel, wantRequested string
	}{
		{"definition wins", "m-a", "m-a"},
		{"caller when definition empty", "", "m-caller"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fx := newAgentFixture(t, 0, map[string]string{
				"a": agentMD("a 的用途", c.definedModel, "", "正文"),
			})
			fx.setModel(c.wantRequested, answerModel("ok"))
			const childID = fxRootID + "_child_a"
			fx.tree.AddChild(fxRootID, childID, "a", "task", time.Now())

			_, resolved, err := fx.entry(t, "a").Build(context.Background(), BuildRequest{
				ExecutionID:  childID,
				RequestModel: "m-req", // 被委派执行不看请求模型
				CallerModel:  "m-caller",
				Chain:        []string{MainAgentName, "a"},
				Scope:        fx.scope,
			})
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if got := fx.requestedModels(); !reflect.DeepEqual(got, []string{c.wantRequested}) {
				t.Errorf("resolver received %q, want [%q]", got, c.wantRequested)
			}
			want := c.wantRequested + "-real"
			if resolved != want {
				t.Errorf("resolved model = %q, want %q", resolved, want)
			}
			if info, _ := fx.tree.Info(childID); info.Model != want {
				t.Errorf("tree model = %q, want %q", info.Model, want)
			}
		})
	}
}

func TestBuild_SystemPromptOrder(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "", "正文段"),
		"a":           simpleAgentMD("a"),
		"b":           simpleAgentMD("b"),
	})
	m := answerModel("ok")
	fx.setModel("m-groot", m)

	req := fx.topRequest()
	req.ExtraPrompt = []string{"", "请求段一", "  \n", "请求段二"}
	runPremise(t, context.Background(), fx.buildTop(t, req))

	sys := systemPrompt(t, m.Inputs()[0])
	want := "正文段\n\n请求段一\n\n请求段二\n\n" + wantDelegationInstruction
	if !strings.HasPrefix(sys, want) {
		t.Errorf("system prompt does not start with the assembled instruction.\n got: %q\nwant prefix: %q", sys, want)
	}

	// 空正文：跳过该段，不留空段落。
	fx = newAgentFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", ""),
	})
	m2 := answerModel("ok")
	fx.setModel("m-groot", m2)
	req = fx.topRequest()
	req.ExtraPrompt = []string{"请求段"}
	runPremise(t, context.Background(), fx.buildTop(t, req))
	if sys := systemPrompt(t, m2.Inputs()[0]); !strings.HasPrefix(sys, "请求段") || strings.Contains(sys, "# Agent 委派") {
		t.Errorf("system prompt with empty body and no delegates = %q", sys)
	}
}

func TestBuild_DisableToolsMountsNothing(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "", "正文段"),
		"a":           simpleAgentMD("a"),
	})
	m := answerModel("ok")
	fx.setModel("m-groot", m)

	req := fx.topRequest()
	req.DisableTools = true
	runPremise(t, context.Background(), fx.buildTop(t, req))

	if infos := m.ToolInfos()[0]; len(infos) != 0 {
		t.Errorf("model received %d tools, want none", len(infos))
	}
	if sys := systemPrompt(t, m.Inputs()[0]); sys != "正文段" {
		t.Errorf("system prompt = %q, want %q", sys, "正文段")
	}
}

func TestBuild_NoCallAgentWithoutDelegates(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "正文段"),
		"a":           simpleAgentMD("a"),
	})
	m := answerModel("ok")
	fx.setModel("m-groot", m)

	runPremise(t, context.Background(), fx.buildTop(t, fx.topRequest()))

	if findTool(m.ToolInfos()[0], "call_agent") != nil {
		t.Error("call_agent mounted although agents is an empty list")
	}
	if sys := systemPrompt(t, m.Inputs()[0]); strings.Contains(sys, "# Agent 委派") {
		t.Errorf("system prompt contains the delegation section: %q", sys)
	}
}

func TestBuild_NoCallAgentAtMaxDepth(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{
		"a": simpleAgentMD("a"),
		"b": simpleAgentMD("b"),
	})
	fx.scope.MaxDepth = 1

	build := func(t *testing.T, name, id string, chain []string) *scriptedModel {
		t.Helper()
		m := answerModel("ok")
		fx.setModel("m-"+name, m)
		a, _, err := fx.entry(t, name).Build(context.Background(), BuildRequest{
			ExecutionID: id, Chain: chain, Scope: fx.scope,
		})
		if err != nil {
			t.Fatalf("Build(%s): %v", name, err)
		}
		runPremise(t, context.Background(), a)
		return m
	}

	// len(Chain) == MaxDepth+1：已达上限。
	atLimit := build(t, "a", fxRootID+"_a", []string{MainAgentName, "a"})
	if findTool(atLimit.ToolInfos()[0], "call_agent") != nil {
		t.Error("call_agent mounted at max depth")
	}
	if sys := systemPrompt(t, atLimit.Inputs()[0]); strings.Contains(sys, "# Agent 委派") {
		t.Errorf("system prompt contains the delegation section at max depth: %q", sys)
	}

	// len(Chain) == MaxDepth：仍可委派。
	below := build(t, "a", fxRootID, []string{"a"})
	if findTool(below.ToolInfos()[0], "call_agent") == nil {
		t.Error("call_agent not mounted below max depth")
	}
}

func TestBuild_CallAgentEnumIsDelegatesOnly(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{
		"a": simpleAgentMD("a"),
		"b": simpleAgentMD("b"),
		"c": simpleAgentMD("c"),
		"d": simpleAgentMD("d"),
	})
	m := answerModel("ok")
	fx.setModel("m-c", m)

	// c 的 agents 省略：全部其他 Agent，去掉自身、groot 与调用链上的 d。
	a, _, err := fx.entry(t, "c").Build(context.Background(), BuildRequest{
		ExecutionID: fxRootID, Chain: []string{MainAgentName, "d", "c"}, Scope: fx.scope,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	runPremise(t, context.Background(), a)

	info := findTool(m.ToolInfos()[0], "call_agent")
	if info == nil {
		t.Fatal("call_agent not mounted")
	}
	if got := agentNameEnum(t, info); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("agent_name enum = %q, want [a b]", got)
	}
	if info.Desc != wantDelegationToolDesc {
		t.Errorf("call_agent description:\n got: %q\nwant: %q", info.Desc, wantDelegationToolDesc)
	}
	js, _ := info.ParamsOneOf.ToJSONSchema()
	task, ok := js.Properties.Get("task")
	const wantTaskDesc = "任务描述。被委派的 Agent 看不到当前对话历史，task 必须自带完成任务所需的完整上下文"
	if !ok || task.Description != wantTaskDesc {
		t.Errorf("task parameter = %+v, want description %q", task, wantTaskDesc)
	}
	if !reflect.DeepEqual(js.Required, []string{"agent_name", "task"}) {
		t.Errorf("required = %q, want [agent_name task]", js.Required)
	}
	if sys := systemPrompt(t, m.Inputs()[0]); !strings.Contains(sys, wantDelegationInstruction) {
		t.Errorf("system prompt lacks the delegation section for [a b]: %q", sys)
	}
}

// 启动后删除 agent.md 或整个目录：装配仍按启动时加载的定义完成（提示词、模型、可委派对象）。
func TestBuild_UsesLoadedDefinitionAfterFilesRemoved(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{
		"a": agentMD("a 的用途", "m-a", "agents: [b]", "a 的提示词"),
		"b": simpleAgentMD("b"),
	})
	m := answerModel("ok")
	fx.setModel("m-a", m)
	entry := fx.entry(t, "a")
	if err := os.Remove(filepath.Join(fx.dir, "a", "agent.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(fx.dir, "b")); err != nil {
		t.Fatal(err)
	}

	a, resolved, err := entry.Build(context.Background(), BuildRequest{
		ExecutionID: fxRootID, Chain: []string{"a"}, Scope: fx.scope,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if resolved != "m-a-real" {
		t.Errorf("resolved model = %q, want m-a-real", resolved)
	}
	runPremise(t, context.Background(), a)

	if sys := systemPrompt(t, m.Inputs()[0]); !strings.HasPrefix(sys, "a 的提示词") || !strings.Contains(sys, "- b: b 的用途") {
		t.Errorf("system prompt = %q, want the loaded body and delegate b", sys)
	}
	info := findTool(m.ToolInfos()[0], "call_agent")
	if info == nil {
		t.Fatal("call_agent is not mounted")
	}
	if got := agentNameEnum(t, info); !reflect.DeepEqual(got, []string{"b"}) {
		t.Errorf("agent_name enum = %q, want [b]", got)
	}
}

func TestBuild_ModelResolveFailureReturnsError(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "missing", "", "正文"),
	})
	_, _, err := fx.reg.Main().Build(context.Background(), fx.topRequest())
	if err == nil || !strings.Contains(err.Error(), "模型配置不可用: missing") {
		t.Fatalf("Build error = %v, want the resolver error", err)
	}
	if info, _ := fx.tree.Info(fxRootID); info.Model != "" {
		t.Errorf("tree model = %q after a failed build, want empty", info.Model)
	}
}

func TestBuild_AgentNameIsExecutionID(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "", "正文段"),
	})
	fx.setModel("m-groot", answerModel("ok"))

	a := fx.buildTop(t, fx.topRequest())
	if got := a.Name(context.Background()); got != fxRootID {
		t.Errorf("agent Name = %q, want %q", got, fxRootID)
	}
	if got := a.Description(context.Background()); got != "Groot Agent" {
		t.Errorf("agent Description = %q, want %q", got, "Groot Agent")
	}
	for i, ev := range runPremise(t, context.Background(), a) {
		if ev.AgentName != fxRootID {
			t.Errorf("event %d AgentName = %q, want %q", i, ev.AgentName, fxRootID)
		}
	}
}

func TestDeriveReactRuntime(t *testing.T) {
	// 正常值
	r := deriveReactRuntime(config.ReactConfig{MaxIterations: 30, StepTimeout: 90, ErrorRetry: 3})
	if r.maxIterations != 30 {
		t.Errorf("maxIterations = %d, want 30", r.maxIterations)
	}
	if r.stepTimeout != 90*time.Second {
		t.Errorf("stepTimeout = %v, want 90s", r.stepTimeout)
	}
	if r.retryConfig == nil || r.retryConfig.MaxRetries != 3 {
		t.Errorf("retryConfig = %+v, want MaxRetries=3", r.retryConfig)
	}

	// 迭代零值回落默认，重试为 0 时不建 RetryConfig
	z := deriveReactRuntime(config.ReactConfig{})
	if z.maxIterations != 20 {
		t.Errorf("零值 maxIterations = %d, want 20", z.maxIterations)
	}
	if z.retryConfig != nil {
		t.Errorf("ErrorRetry=0 时 retryConfig 应为 nil，实际 %+v", z.retryConfig)
	}
	if z.stepTimeout != 0 {
		t.Errorf("零值 stepTimeout = %v, want 0", z.stepTimeout)
	}
}

// fakeTool 是只实现 Info 的假工具，用于工具名收集与未知工具纠正测试。
type fakeTool struct {
	name string
	err  error
}

func (f fakeTool) Info(context.Context) (*schema.ToolInfo, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &schema.ToolInfo{Name: f.name}, nil
}

func TestNewUnknownToolsHandler_ReturnsAvailableList(t *testing.T) {
	tools := []tool.BaseTool{fakeTool{name: "read_file"}, fakeTool{name: "search"}}
	handler := newUnknownToolsHandler(tools, nil)

	got, err := handler(context.Background(), "missing_tool", "{}")
	if err != nil {
		t.Fatalf("handler 返回 error: %v", err)
	}
	env, ok := toolerr.Parse(got)
	if !ok {
		t.Fatalf("返回串不是错误信封: %q", got)
	}
	if env.Code != toolerr.CodeToolNotFound {
		t.Errorf("code = %q, want %q", env.Code, toolerr.CodeToolNotFound)
	}
	for _, want := range []string{"missing_tool", "read_file", "search"} {
		if !strings.Contains(env.Message, want) {
			t.Errorf("信封 message 缺少 %q: %q", want, env.Message)
		}
	}
	if env.Detail != "missing_tool" {
		t.Errorf("detail = %q, want missing_tool", env.Detail)
	}
}

func TestNewUnknownToolsHandler_CanceledContextReturnsErr(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	handler := newUnknownToolsHandler([]tool.BaseTool{fakeTool{name: "read_file"}}, nil)
	if _, err := handler(ctx, "missing_tool", "{}"); !errors.Is(err, context.Canceled) {
		t.Fatalf("期望 context.Canceled，得到 %v", err)
	}
}

func TestToolNames_SkipsErroredInfo(t *testing.T) {
	tools := []tool.BaseTool{
		fakeTool{name: "read_file"},
		fakeTool{err: errors.New("info 失败")},
		fakeTool{name: ""},
		fakeTool{name: "read_file"},
	}

	got := toolNames(context.Background(), tools)
	want := []string{"read_file"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("toolNames = %v, want %v", got, want)
	}
}

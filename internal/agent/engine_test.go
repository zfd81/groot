package agent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"go.uber.org/zap/zapcore"

	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/mcp"
	"github.com/zfd81/groot/internal/memory"
	"github.com/zfd81/groot/internal/toolerr"
)

// recordedEvent 是 recordingWriter 记下的一次事件写出。
type recordedEvent struct {
	kind       string // thinking / message / tool_calls / finish / tool_result / error / usage / done
	src        EventSource
	content    string
	code       string
	toolCalls  []ToolCall
	toolCallID string
	toolName   string
	isError    bool
	usage      TokenUsage
}

// recordingWriter 是按到达顺序记录全部事件的 EventWriter。并发安全。
type recordingWriter struct {
	mu     sync.Mutex
	model  string
	events []recordedEvent
}

var _ EventWriter = (*recordingWriter)(nil)

func (w *recordingWriter) add(ev recordedEvent) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.events = append(w.events, ev)
	return nil
}

func (w *recordingWriter) SetModel(model string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.model = model
}

func (w *recordingWriter) WriteThinking(src EventSource, content string) error {
	return w.add(recordedEvent{kind: "thinking", src: src, content: content})
}

func (w *recordingWriter) WriteMessage(src EventSource, content string) error {
	return w.add(recordedEvent{kind: "message", src: src, content: content})
}

func (w *recordingWriter) WriteToolCalls(src EventSource, toolCalls []ToolCall) error {
	return w.add(recordedEvent{kind: "tool_calls", src: src, toolCalls: toolCalls})
}

func (w *recordingWriter) WriteFinish(src EventSource, reason string) error {
	return w.add(recordedEvent{kind: "finish", src: src, content: reason})
}

func (w *recordingWriter) WriteToolResult(src EventSource, toolCallID, toolName, content string, isError bool) error {
	return w.add(recordedEvent{kind: "tool_result", src: src, toolCallID: toolCallID, toolName: toolName, content: content, isError: isError})
}

func (w *recordingWriter) WriteError(src EventSource, code, message string) error {
	return w.add(recordedEvent{kind: "error", src: src, content: message, code: code})
}

func (w *recordingWriter) WriteUsage(usage TokenUsage) error {
	return w.add(recordedEvent{kind: "usage", usage: usage})
}

func (w *recordingWriter) WriteDone() error {
	return w.add(recordedEvent{kind: "done"})
}

// all 返回已记录事件的快照。
func (w *recordingWriter) all() []recordedEvent {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]recordedEvent(nil), w.events...)
}

// ofKind 返回指定种类的事件，按到达顺序。
func (w *recordingWriter) ofKind(kind string) []recordedEvent {
	var out []recordedEvent
	for _, ev := range w.all() {
		if ev.kind == kind {
			out = append(out, ev)
		}
	}
	return out
}

// kinds 返回事件种类序列。
func (w *recordingWriter) kinds() []string {
	var out []string
	for _, ev := range w.all() {
		out = append(out, ev.kind)
	}
	return out
}

// setModelName 返回最近一次 SetModel 的值。
func (w *recordingWriter) setModelName() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.model
}

// runEngine 用 Engine 跑完 Agent，事件写入 recordingWriter；10 秒内未结束即失败。
func runEngine(t *testing.T, tree *ExecutionTree, ag adk.Agent, log *logger.Logger) (*recordingWriter, *RunResult, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	w := &recordingWriter{}
	res, err := NewEngine(EngineConfig{Log: log, Tree: tree}).
		Run(ctx, ag, []adk.Message{schema.UserMessage("go")}, newProgressCallback(ctx, w))
	if ctx.Err() != nil {
		t.Fatalf("engine run did not finish within 10s (result %+v, err %v)", res, err)
	}
	return w, res, err
}

// recordsByAgent 按 Agent 名归组被委派执行的记录。
func recordsByAgent(children []*memory.ChatRecord) map[string][]*memory.ChatRecord {
	out := make(map[string][]*memory.ChatRecord)
	for _, rec := range children {
		out[rec.AgentName] = append(out[rec.AgentName], rec)
	}
	return out
}

// twoLevelFixture 建 groot → a → b 的委派链，三个模型各自回答 "answer <名字>"。
func twoLevelFixture(t *testing.T) *agentFixture {
	t.Helper()
	fx := newAgentFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a]", "groot 的提示词"),
		"a":           agentMD("a 的用途", "m-a", "agents: [b]", "a 的提示词"),
		"b":           agentMD("b 的用途", "m-b", "agents: []", "b 的提示词"),
	})
	fx.setModel("m-groot", delegateOnceModel("a", "task a", "answer groot"))
	fx.setModel("m-a", delegateOnceModel("b", "task b", "answer a"))
	fx.setModel("m-b", answerModel("answer b"))
	return fx
}

func assertUsage(t *testing.T, rec *memory.ChatRecord, modelCalls int) {
	t.Helper()
	if rec.PromptTokens != 10*modelCalls || rec.CompletionTokens != 5*modelCalls || rec.TotalTokens != 15*modelCalls {
		t.Errorf("%s (%s) tokens = %d/%d/%d, want %d model calls x 10/5/15",
			rec.ChatID, rec.AgentName, rec.PromptTokens, rec.CompletionTokens, rec.TotalTokens, modelCalls)
	}
}

func assertSteps(t *testing.T, rec *memory.ChatRecord, wantStepIDs ...string) {
	t.Helper()
	if len(rec.Steps) != len(wantStepIDs) {
		t.Fatalf("%s (%s) has %d steps %+v, want %q", rec.ChatID, rec.AgentName, len(rec.Steps), rec.Steps, wantStepIDs)
	}
	for i, want := range wantStepIDs {
		s := rec.Steps[i]
		if s.StepID != want || s.Name != "call_agent" || s.Type != "tool" || s.Status != "completed" {
			t.Errorf("%s (%s) step %d = %+v, want completed call_agent step %q", rec.ChatID, rec.AgentName, i, s, want)
		}
		if s.StartTime.IsZero() || s.EndTime.IsZero() {
			t.Errorf("%s (%s) step %q lacks start or end time: %+v", rec.ChatID, rec.AgentName, want, s)
		}
	}
}

func TestEngine_TwoLevelAttribution(t *testing.T) {
	fx := twoLevelFixture(t)

	w, res, err := runEngine(t, fx.tree, fx.buildTop(t, fx.topRequest()), logger.NewNop())
	if err != nil || res == nil || res.Cancelled {
		t.Fatalf("Run = %+v, %v, want a completed run", res, err)
	}

	root, children := fx.tree.Records("sess", 1, "", "", time.Now())
	if len(children) != 2 {
		t.Fatalf("%d delegated nodes, want 2 (a, b)", len(children))
	}
	a, b := children[0], children[1]
	if a.AgentName != "a" || b.AgentName != "b" || b.ParentChatID != a.ChatID {
		t.Fatalf("nodes = %+v / %+v, want a then b under a", a, b)
	}

	// 每个节点的 token 等于该 Agent 的模型调用次数乘以 15
	assertUsage(t, root, 2)
	assertUsage(t, a, 2)
	assertUsage(t, b, 1)

	// 步骤落在发起它的节点上
	assertSteps(t, root, "call-a")
	assertSteps(t, a, "call-b")
	assertSteps(t, b)

	// 写给调用方的事件：顶层为零值来源，被委派执行带自己的名字、执行 ID、父 ID 与模型
	wantSrc := map[string]EventSource{
		"answer groot": {},
		"answer a":     {AgentName: "a", ChatID: a.ChatID, ParentChatID: fxRootID, Model: "m-a-real"},
		"answer b":     {AgentName: "b", ChatID: b.ChatID, ParentChatID: a.ChatID, Model: "m-b-real"},
	}
	messages := w.ofKind("message")
	if len(messages) != len(wantSrc) {
		t.Fatalf("%d message events %+v, want %d", len(messages), messages, len(wantSrc))
	}
	for _, ev := range messages {
		if want, ok := wantSrc[ev.content]; !ok || ev.src != want {
			t.Errorf("message %q came from %+v, want %+v", ev.content, ev.src, wantSrc[ev.content])
		}
	}
	for _, ev := range w.ofKind("tool_result") {
		want := EventSource{}
		if ev.toolCallID == "call-b" {
			want = wantSrc["answer a"]
		}
		if ev.src != want || ev.isError || ev.toolName != "call_agent" {
			t.Errorf("tool result %+v, want source %+v, call_agent, no error", ev, want)
		}
	}
}

func TestEngine_ParallelSameAgentAttribution(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [b]", "groot"),
		"b":           agentMD("b 的用途", "m-b", "agents: [c]", "b"),
		"c":           agentMD("c 的用途", "m-c", "agents: []", "c"),
	})
	fx.setModel("m-groot", newScriptedModel(func(call int, _ []*schema.Message) *schema.Message {
		if call == 0 {
			return schema.AssistantMessage("", []schema.ToolCall{
				{ID: "p1", Type: "function", Function: schema.FunctionCall{Name: "call_agent", Arguments: delegationArgs("b", "one")}},
				{ID: "p2", Type: "function", Function: schema.FunctionCall{Name: "call_agent", Arguments: delegationArgs("b", "two")}},
			})
		}
		return textMsg("answer groot")
	}))
	// 两次 b 的执行共用一个假模型：按输入区分，各自委派一次 c，工具调用 ID 带上自己的 task
	fx.setModel("m-b", newScriptedModel(func(_ int, input []*schema.Message) *schema.Message {
		last := input[len(input)-1]
		if last.Role == schema.Tool {
			return textMsg("answer b")
		}
		return delegateCall("c-"+last.Content, "c", "sub "+last.Content)
	}))
	fx.setModel("m-c", answerModel("answer c"))

	_, res, err := runEngine(t, fx.tree, fx.buildTop(t, fx.topRequest()), logger.NewNop())
	if err != nil || res == nil || res.Cancelled {
		t.Fatalf("Run = %+v, %v, want a completed run", res, err)
	}

	root, children := fx.tree.Records("sess", 1, "", "", time.Now())
	assertUsage(t, root, 2)
	if len(root.Steps) != 2 {
		t.Fatalf("root has %d steps, want p1 and p2", len(root.Steps))
	}

	byAgent := recordsByAgent(children)
	bs, cs := byAgent["b"], byAgent["c"]
	if len(bs) != 2 || len(cs) != 2 {
		t.Fatalf("%d b nodes and %d c nodes, want 2 and 2", len(bs), len(cs))
	}
	if bs[0].ChatID == bs[1].ChatID {
		t.Fatalf("the two b executions share chat_id %q", bs[0].ChatID)
	}
	tasks := map[string]bool{}
	for _, b := range bs {
		tasks[b.Instruction] = true
		assertUsage(t, b, 2)
		assertSteps(t, b, "c-"+b.Instruction) // 只有自己发起的那一步
	}
	if !tasks["one"] || !tasks["two"] {
		t.Errorf("b instructions = %v, want one and two", tasks)
	}
	for _, c := range cs {
		assertUsage(t, c, 1)
		assertSteps(t, c)
	}
}

func TestEngine_RootContentExcludesDelegated(t *testing.T) {
	fx := twoLevelFixture(t)

	if _, _, err := runEngine(t, fx.tree, fx.buildTop(t, fx.topRequest()), logger.NewNop()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := fx.tree.Content(fxRootID); got != "answer groot" {
		t.Errorf("root content = %q, want %q", got, "answer groot")
	}
	for _, rec := range fx.children() {
		if got, want := fx.tree.Content(rec.ChatID), "answer "+rec.AgentName; got != want {
			t.Errorf("%s content = %q, want %q", rec.AgentName, got, want)
		}
	}
}

func TestEngine_StagedFailureMarksStepAndToolResult(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a]", "groot"),
		"a":           simpleAgentMD("a"),
		"b":           simpleAgentMD("b"),
	})
	// b 已注册但不在 groot 的可委派范围内
	fx.setModel("m-groot", newScriptedModel(func(call int, _ []*schema.Message) *schema.Message {
		if call == 0 {
			return delegateCall("call-1", "b", "task")
		}
		return textMsg("answer groot")
	}))

	w, res, err := runEngine(t, fx.tree, fx.buildTop(t, fx.topRequest()), logger.NewNop())
	if err != nil || res == nil || res.Cancelled {
		t.Fatalf("Run = %+v, %v, want a completed run", res, err)
	}

	root, children := fx.tree.Records("sess", 1, "", "", time.Now())
	if len(children) != 0 {
		t.Errorf("%d delegated nodes registered for a denied delegation, want 0", len(children))
	}
	if len(root.Steps) != 1 {
		t.Fatalf("root has %d steps, want 1", len(root.Steps))
	}
	step := root.Steps[0]
	if step.StepID != "call-1" || step.Name != "call_agent" || step.Status != "failed" {
		t.Errorf("step = %+v, want failed call_agent step call-1", step)
	}
	if step.Error == nil || step.Error.Code != "delegation_denied" {
		t.Errorf("step error = %+v, want delegation_denied", step.Error)
	}

	results := w.ofKind("tool_result")
	if len(results) != 1 {
		t.Fatalf("%d tool result events, want 1", len(results))
	}
	if r := results[0]; r.toolCallID != "call-1" || !r.isError || r.src != (EventSource{}) {
		t.Errorf("tool result = %+v, want call-1 from the top level with isError", r)
	}
	if !strings.Contains(results[0].content, "该 Agent 不在可委派范围内") {
		t.Errorf("tool result content = %q", results[0].content)
	}
}

func TestEngine_UsageChunkIsTreeTotal(t *testing.T) {
	fx := twoLevelFixture(t)

	w, _, err := runEngine(t, fx.tree, fx.buildTop(t, fx.topRequest()), logger.NewNop())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	// groot 2 次、a 2 次、b 1 次模型调用
	want := TokenUsage{Prompt: 50, Completion: 25, Total: 75}
	if got := fx.tree.TotalUsage(); got != want {
		t.Fatalf("tree total = %+v, want %+v", got, want)
	}
	usages := w.ofKind("usage")
	if len(usages) != 1 || usages[0].usage != want {
		t.Fatalf("usage events = %+v, want one carrying %+v", usages, want)
	}
	kinds := w.kinds()
	if n := len(kinds); n < 2 || kinds[n-2] != "usage" || kinds[n-1] != "done" {
		t.Errorf("event order ends with %q, want usage then done", kinds)
	}
}

func TestEngine_UnknownEventNameIsSkipped(t *testing.T) {
	// Agent 的名字不是树上任何节点的执行 ID
	ag, err := newPremiseAgent(context.Background(), "stranger", answerModel("hi"))
	if err != nil {
		t.Fatal(err)
	}
	tree := NewExecutionTree("root-x", MainAgentName, "go", time.Now())
	log, logs := logger.NewObserved()

	w, res, err := runEngine(t, tree, ag, log)
	if err != nil || res == nil || res.Cancelled {
		t.Fatalf("Run = %+v, %v, want a completed run", res, err)
	}

	if kinds := w.kinds(); len(kinds) != 1 || kinds[0] != "done" {
		t.Errorf("events = %q, want only done", kinds)
	}
	if got := tree.TotalUsage(); got != (TokenUsage{}) {
		t.Errorf("tree usage = %+v, want zero", got)
	}
	if got := tree.Content("root-x"); got != "" {
		t.Errorf("root content = %q, want empty", got)
	}
	found := false
	for _, entry := range errorLogs(logs).All() {
		if entry.ContextMap()["chat_id"] == "stranger" {
			found = true
		}
	}
	if !found {
		t.Errorf("no ERROR log names the unknown event source: %+v", errorLogs(logs).All())
	}
}

// 事件带错误时本轮终止：Run 返回 *RunError，不下发 usage 与 [DONE]，由 Executor 统一写出。
func TestEngine_NodeRunErrorAbortsRound(t *testing.T) {
	cases := []struct {
		name     string
		modelErr string
		wantCode string
	}{
		{"节点执行错误", "boom", CodeExecutionError},
		{"连接类错误", "dial tcp 10.0.0.1:443: connection refused", CodeLLMUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newAgentFixture(t, 0, map[string]string{
				MainAgentName: agentMD("", "m-groot", "agents: []", "groot"),
			})
			fx.setModel("m-groot", failingModel{err: errors.New(tc.modelErr)})

			w, res, err := runEngine(t, fx.tree, fx.buildTop(t, fx.topRequest()), logger.NewNop())
			if err == nil || res != nil {
				t.Fatalf("Run = %+v, %v, want an error and no result", res, err)
			}
			var re *RunError
			if !errors.As(err, &re) {
				t.Fatalf("error = %T %v, want *RunError", err, err)
			}
			if re.Code != tc.wantCode {
				t.Errorf("RunError.Code = %q, want %q", re.Code, tc.wantCode)
			}
			if kinds := w.kinds(); len(kinds) != 0 {
				t.Errorf("events = %q, want none", kinds)
			}
		})
	}
}

func TestStripThinkingTags(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "no tags",
			input: "plain answer",
			want:  "plain answer",
		},
		{
			name:  "single tag",
			input: "<think>reasoning</think>answer",
			want:  "answer",
		},
		{
			name:  "multiple tags interleaved",
			input: "<think>A</think>reply1<think>B</think>reply2",
			want:  "reply1reply2",
		},
		{
			name:  "multiline think block",
			input: "<think>\nline1\nline2\n</think>final answer",
			want:  "final answer",
		},
		{
			name:  "leading/trailing whitespace trimmed",
			input: "  <think>x</think>  answer  ",
			want:  "answer",
		},
		{
			name:  "empty string",
			input: "",
			want:  "",
		},
		{
			name:  "only think block no answer",
			input: "<think>only thinking</think>",
			want:  "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := stripThinkingTags(c.input)
			if got != c.want {
				t.Errorf("stripThinkingTags(%q) = %q, want %q", c.input, got, c.want)
			}
		})
	}
}

// engineTestTool 是引擎测试用的固定工具：返回预设结果或错误。
type engineTestTool struct {
	name   string
	output string
	err    error
}

func (t engineTestTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: t.name,
		Desc: "test tool",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"path": {Desc: "path", Type: schema.String},
		}),
	}, nil
}

func (t engineTestTool) InvokableRun(context.Context, string, ...tool.Option) (string, error) {
	return t.output, t.err
}

// runRootAgent 以 fxRootID 为执行名装配带工具的 Agent 并跑完一轮。
// 返回记录器、RunResult、Run 的错误与执行树记录。
func runRootAgent(t *testing.T, ag adk.Agent) (*recordingWriter, *RunResult, error, *memory.ChatRecord) {
	t.Helper()
	tree := NewExecutionTree(fxRootID, MainAgentName, "go", time.Now())
	w, res, err := runEngine(t, tree, ag, logger.NewNop())
	// 模拟 Executor 在 Engine 正常返回后写入节点终态
	if err == nil {
		tree.Finish(fxRootID, "", string(StatusCompleted), nil, time.Now())
	}
	root, _ := tree.Records("sess", 1, "", "", time.Now())
	return w, res, err, root
}

// 工具结果内容是合法错误信封时，该步骤记为 failed 并写入 error code，
// tool_result 以 isError 写出；整轮仍正常完成。
func TestEngine_MCPEnvelopeMarksStepFailed(t *testing.T) {
	m := newScriptedModel(func(call int, _ []*schema.Message) *schema.Message {
		if call == 0 {
			return toolCallMsg("call-read", "read_file", `{"path":"a.txt"}`)
		}
		return textMsg("answer")
	})
	toolOut := toolerr.New(toolerr.CodeToolExecutionError, "读取失败", "detail 不进步骤").JSON()
	ag, err := newPremiseAgent(context.Background(), fxRootID, m, engineTestTool{name: "read_file", output: toolOut})
	if err != nil {
		t.Fatal(err)
	}

	w, res, runErr, root := runRootAgent(t, ag)
	if runErr != nil || res == nil || res.Cancelled {
		t.Fatalf("Run = %+v, %v, want a completed run", res, runErr)
	}

	results := w.ofKind("tool_result")
	if len(results) != 1 || results[0].toolCallID != "call-read" || !results[0].isError {
		t.Fatalf("tool results = %+v, want one isError result for call-read", results)
	}

	if root.Status != string(StatusCompleted) {
		t.Errorf("round status = %q, want completed", root.Status)
	}
	if len(root.Steps) != 1 {
		t.Fatalf("%d steps, want 1: %+v", len(root.Steps), root.Steps)
	}
	s := root.Steps[0]
	if s.StepID != "call-read" || s.Status != string(StatusFailed) {
		t.Errorf("step = %+v, want failed call-read", s)
	}
	if s.Error == nil || s.Error.Code != toolerr.CodeToolExecutionError || s.Error.Message != "读取失败" {
		t.Errorf("step error = %+v, want tool_execution_error / 读取失败", s.Error)
	}
}

// 非信封 JSON 的工具结果只是普通内容，步骤保持 completed，tool_result 不带 isError。
func TestEngine_ForeignJSONToolResultIsNotFailed(t *testing.T) {
	m := newScriptedModel(func(call int, _ []*schema.Message) *schema.Message {
		if call == 0 {
			return toolCallMsg("call-read", "read_file", `{"path":"a.txt"}`)
		}
		return textMsg("answer")
	})
	ag, err := newPremiseAgent(context.Background(), fxRootID, m,
		engineTestTool{name: "read_file", output: `{"type":"other","code":"x"}`})
	if err != nil {
		t.Fatal(err)
	}

	w, res, runErr, root := runRootAgent(t, ag)
	if runErr != nil || res == nil || res.Cancelled {
		t.Fatalf("Run = %+v, %v, want a completed run", res, runErr)
	}

	for _, ev := range w.ofKind("tool_result") {
		if ev.isError {
			t.Errorf("tool result %+v carries isError, want false", ev)
		}
	}
	if len(root.Steps) != 1 || root.Steps[0].Status != string(StatusCompleted) || root.Steps[0].Error != nil {
		t.Errorf("steps = %+v, want one completed step without error", root.Steps)
	}
}

// 识别到错误信封时写 WARN 级别的结构化日志，携带 code 与 tool_name。
func TestEngine_EnvelopeLogCarriesCodeAndToolName(t *testing.T) {
	m := newScriptedModel(func(call int, _ []*schema.Message) *schema.Message {
		if call == 0 {
			return toolCallMsg("call-read", "read_file", `{"path":"a.txt"}`)
		}
		return textMsg("answer")
	})
	toolOut := toolerr.New(toolerr.CodeToolExecutionError, "读取失败", "").JSON()
	ag, err := newPremiseAgent(context.Background(), fxRootID, m, engineTestTool{name: "read_file", output: toolOut})
	if err != nil {
		t.Fatal(err)
	}
	tree := NewExecutionTree(fxRootID, MainAgentName, "go", time.Now())
	log, logs := logger.NewObserved()
	if _, _, runErr := runEngine(t, tree, ag, log); runErr != nil {
		t.Fatalf("Run error = %v, want nil", runErr)
	}

	entries := logs.FilterMessage("工具返回错误信封").All()
	if len(entries) != 1 {
		t.Fatalf("%d log entries, want 1", len(entries))
	}
	entry := entries[0]
	if entry.Level != zapcore.WarnLevel {
		t.Errorf("level = %v, want WARN", entry.Level)
	}
	fields := entry.ContextMap()
	if fields["code"] != toolerr.CodeToolExecutionError {
		t.Errorf("code = %v, want %q", fields["code"], toolerr.CodeToolExecutionError)
	}
	if fields["tool_name"] != "read_file" {
		t.Errorf("tool_name = %v, want read_file", fields["tool_name"])
	}
	if fields["chat_id"] != fxRootID {
		t.Errorf("chat_id = %v, want %q", fields["chat_id"], fxRootID)
	}
}

// 工具按 abort 策略返回 *mcp.AbortError 时，Run 返回携带该码与文案的 *RunError，
// 且未结束的步骤被置为 failed。
func TestEngine_AbortErrorTerminatesWithCode(t *testing.T) {
	m := newScriptedModel(func(call int, _ []*schema.Message) *schema.Message {
		return toolCallMsg("call-pay", "read_file", `{"path":"a.txt"}`)
	})
	abort := &mcp.AbortError{Code: toolerr.CodeToolExecutionError, Message: "扣款失败", ToolName: "read_file"}
	tree := NewExecutionTree(fxRootID, MainAgentName, "go", time.Now())
	ag, err := newPremiseAgent(context.Background(), fxRootID, m, engineTestTool{name: "read_file", err: abort})
	if err != nil {
		t.Fatal(err)
	}

	log, logs := logger.NewObserved()
	_, res, runErr := runEngine(t, tree, ag, log)
	if runErr == nil || res != nil {
		t.Fatalf("Run = %+v, %v, want an error and no result", res, runErr)
	}

	// abort 日志带完整定位字段：code、chat_id、agent_name、tool_name。
	entries := logs.FilterMessage("工具以 abort 策略终止本轮").All()
	if len(entries) != 1 {
		t.Fatalf("%d abort log entries, want 1", len(entries))
	}
	fields := entries[0].ContextMap()
	if fields["code"] != toolerr.CodeToolExecutionError {
		t.Errorf("code = %v, want %q", fields["code"], toolerr.CodeToolExecutionError)
	}
	if fields["chat_id"] != fxRootID {
		t.Errorf("chat_id = %v, want %q", fields["chat_id"], fxRootID)
	}
	if fields["agent_name"] != MainAgentName {
		t.Errorf("agent_name = %v, want %q", fields["agent_name"], MainAgentName)
	}
	if fields["tool_name"] != "read_file" {
		t.Errorf("tool_name = %v, want read_file", fields["tool_name"])
	}
	var re *RunError
	if !errors.As(runErr, &re) {
		t.Fatalf("error = %T %v, want *RunError", runErr, runErr)
	}
	if re.Code != toolerr.CodeToolExecutionError || re.Message != "扣款失败" {
		t.Errorf("RunError = %+v, want code tool_execution_error and message 扣款失败", re)
	}

	root, _ := tree.Records("sess", 1, "", "", time.Now())
	if len(root.Steps) != 1 {
		t.Fatalf("%d steps, want 1: %+v", len(root.Steps), root.Steps)
	}
	s := root.Steps[0]
	if s.StepID != "call-pay" || s.Status != string(StatusFailed) {
		t.Errorf("step = %+v, want failed call-pay", s)
	}
	if s.Error == nil || s.Error.Code != toolerr.CodeToolExecutionError || s.Error.Message != "扣款失败" {
		t.Errorf("step error = %+v, want tool_execution_error / 扣款失败", s.Error)
	}
	if s.EndTime.IsZero() {
		t.Error("step EndTime not set")
	}
}

// TestBuildMessageList_ServerThenCallerThenUser 验证服务端历史在前、调用方历史紧随其后、
// 最后一条 user 提问在末尾：user(旧问题) → assistant(旧回答) → user(调用方问题) →
// assistant(调用方回答) → user(最后提问)。
func TestBuildMessageList_ServerThenCallerThenUser(t *testing.T) {
	task := &Task{
		HistoryMessages: []memory.Message{{Instruction: "旧问题", Result: "<think>想</think>旧回答"}},
		CallerHistory:   []memory.Message{{Instruction: "调用方问题", Result: "调用方回答"}},
	}

	msgs := buildMessageList("最后提问", historyFor(task), nil)

	want := []struct {
		role    schema.RoleType
		content string
	}{
		{schema.User, "旧问题"},
		{schema.Assistant, "旧回答"},
		{schema.User, "调用方问题"},
		{schema.Assistant, "调用方回答"},
		{schema.User, "最后提问"},
	}
	if len(msgs) != len(want) {
		t.Fatalf("消息条数 = %d, want %d", len(msgs), len(want))
	}
	for i, w := range want {
		if msgs[i].Role != w.role || msgs[i].Content != w.content {
			t.Errorf("第 %d 条消息 = (%s, %q), want (%s, %q)",
				i, msgs[i].Role, msgs[i].Content, w.role, w.content)
		}
	}
}

// 工具结果写出前统一脱敏：家目录换成 ~，Groot 工作目录换成 $GROOT_HOME；
// 下发内容与步骤记录都不再包含宿主机绝对前缀。
func TestEngine_ToolResultMasksHostPaths(t *testing.T) {
	t.Setenv("HOME", "/Users/tester")
	t.Setenv("GROOT_HOME", "/opt/groot")
	m := newScriptedModel(func(call int, _ []*schema.Message) *schema.Message {
		if call == 0 {
			return toolCallMsg("call-read", "read_file", `{"path":"a.txt"}`)
		}
		return textMsg("answer")
	})
	ag, err := newPremiseAgent(context.Background(), fxRootID, m, engineTestTool{
		name:   "read_file",
		output: "read /Users/tester/secret.txt and /opt/groot/logs/app.log failed",
	})
	if err != nil {
		t.Fatal(err)
	}

	w, res, runErr, _ := runRootAgent(t, ag)
	if runErr != nil || res == nil || res.Cancelled {
		t.Fatalf("Run = %+v, %v, want a completed run", res, runErr)
	}

	results := w.ofKind("tool_result")
	if len(results) != 1 {
		t.Fatalf("%d tool results, want 1", len(results))
	}
	want := "read ~/secret.txt and $GROOT_HOME/logs/app.log failed"
	if results[0].content != want {
		t.Errorf("tool result = %q, want %q", results[0].content, want)
	}
	for _, leaked := range []string{"/Users/tester", "/opt/groot"} {
		if strings.Contains(results[0].content, leaked) {
			t.Errorf("tool result 泄露宿主机路径 %q: %q", leaked, results[0].content)
		}
	}
}

// 错误信封的 message 同样脱敏：步骤错误里不留宿主机路径。
func TestEngine_ErrorEnvelopeMasksHostPaths(t *testing.T) {
	t.Setenv("HOME", "/Users/tester")
	t.Setenv("GROOT_HOME", "")
	m := newScriptedModel(func(call int, _ []*schema.Message) *schema.Message {
		if call == 0 {
			return toolCallMsg("call-read", "read_file", `{"path":"a.txt"}`)
		}
		return textMsg("answer")
	})
	toolOut := toolerr.New(toolerr.CodeToolExecutionError, "读取 /Users/tester/secret.txt 失败", "").JSON()
	ag, err := newPremiseAgent(context.Background(), fxRootID, m, engineTestTool{name: "read_file", output: toolOut})
	if err != nil {
		t.Fatal(err)
	}

	w, res, runErr, root := runRootAgent(t, ag)
	if runErr != nil || res == nil || res.Cancelled {
		t.Fatalf("Run = %+v, %v, want a completed run", res, runErr)
	}

	results := w.ofKind("tool_result")
	if len(results) != 1 || !results[0].isError {
		t.Fatalf("tool results = %+v, want one isError result", results)
	}
	if strings.Contains(results[0].content, "/Users/tester") {
		t.Errorf("tool result 泄露宿主机路径: %q", results[0].content)
	}
	if len(root.Steps) != 1 || root.Steps[0].Error == nil {
		t.Fatalf("steps = %+v, want one failed step with error", root.Steps)
	}
	if got := root.Steps[0].Error.Message; got != "读取 ~/secret.txt 失败" {
		t.Errorf("step error message = %q, want %q", got, "读取 ~/secret.txt 失败")
	}
}

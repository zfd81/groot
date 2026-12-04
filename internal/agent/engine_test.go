package agent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"

	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/memory"
)

// recordedEvent 是 recordingWriter 记下的一次事件写出。
type recordedEvent struct {
	kind       string // thinking / message / tool_calls / finish / tool_result / error / usage / done
	src        EventSource
	content    string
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

func (w *recordingWriter) WriteError(src EventSource, message string) error {
	return w.add(recordedEvent{kind: "error", src: src, content: message})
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

// 事件带错误时本轮终止：Run 返回 error，不下发 usage 与 [DONE]，由 Executor 统一写出。
func TestEngine_NodeRunErrorAbortsRound(t *testing.T) {
	cases := []struct {
		name       string
		modelErr   string
		wantPrefix string
	}{
		{"节点执行错误", "boom", "Agent 执行失败"},
		{"连接类错误", "dial tcp 10.0.0.1:443: connection refused", "LLM 服务连接失败"},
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
			if !strings.HasPrefix(err.Error(), tc.wantPrefix) || !strings.Contains(err.Error(), tc.modelErr) {
				t.Errorf("error = %q, want prefix %q carrying %q", err, tc.wantPrefix, tc.modelErr)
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

// TestClassifyRunError 验证事件循环的错误分类纯函数，优先级与原 if-chain 顺序一致：
// mcp/command_not_allowed → 连接类 → NodeRunError → 其他。
func TestClassifyRunError(t *testing.T) {
	cases := []struct {
		in   string
		want runErrorKind
	}{
		{"mcp tool failed", runErrMCP},
		{"command_not_allowed: rm", runErrMCP},
		{"dial tcp 1.2.3.4: connection refused", runErrFatalConn},
		{"no such host", runErrFatalConn},
		{"request timeout", runErrFatalConn},
		{"NodeRunError: something broke", runErrAgentFailed},
		{"unknown garbage", runErrIgnored},
		{"", runErrIgnored},
		{"mcp NodeRunError", runErrMCP},                     // mcp 优先于 NodeRunError
		{"mcp dial tcp connection refused", runErrMCP},      // mcp 优先于连接类
		{"NodeRunError: dial tcp timeout", runErrFatalConn}, // 连接类优先于 NodeRunError
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			if got := classifyRunError(c.in); got != c.want {
				t.Errorf("classifyRunError(%q) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}

func TestActionForRunError(t *testing.T) {
	cases := []struct {
		kind runErrorKind
		want runErrorAction
	}{
		{runErrFatalConn, runErrorAbortLLMConn},
		{runErrMCP, runErrorAbortAgent},
		{runErrAgentFailed, runErrorAbortAgent},
		{runErrIgnored, runErrorAbortAgent},
	}
	for _, c := range cases {
		if got := actionForRunError(c.kind); got != c.want {
			t.Errorf("actionForRunError(%v) = %v, want %v", c.kind, got, c.want)
		}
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

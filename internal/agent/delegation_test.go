package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/toolerr"
)

// blockingModel 阻塞到 ctx 结束后返回 ctx 的错误；首次被调用时关闭 started。
type blockingModel struct {
	started chan struct{}
	once    sync.Once
}

func newBlockingModel() *blockingModel { return &blockingModel{started: make(chan struct{})} }

func (m *blockingModel) wait(ctx context.Context) error {
	m.once.Do(func() { close(m.started) })
	<-ctx.Done()
	return ctx.Err()
}

func (m *blockingModel) Generate(ctx context.Context, _ []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	return nil, m.wait(ctx)
}

func (m *blockingModel) Stream(ctx context.Context, _ []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, m.wait(ctx)
}

// failingModel 每次调用都返回 err。
type failingModel struct{ err error }

func (m failingModel) Generate(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
	return nil, m.err
}

func (m failingModel) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, m.err
}

// grootTool 返回 groot 的顶层执行持有的 call_agent。
func (fx *agentFixture) grootTool() *delegationTool {
	chain := []string{MainAgentName}
	return newDelegationTool(fx.scope, fxRootID, "m-groot-real", chain,
		fx.reg.Delegates(MainAgentName, chain), config.ReactConfig{})
}

// stagedFailure 返回暂存在 chatID 节点上、键为 toolCallID 的委派失败。
func (fx *agentFixture) stagedFailure(chatID, toolCallID string) (TaskError, bool) {
	fx.tree.mu.Lock()
	defer fx.tree.mu.Unlock()
	n, ok := fx.tree.nodes[chatID]
	if !ok {
		return TaskError{}, false
	}
	e, ok := n.staged[toolCallID]
	return e, ok
}

// availableSlots 数出此刻可取得的名额数，数完全部归还。
func availableSlots(t *testing.T, reg *AgentRegistry) int {
	t.Helper()
	var held []*Slot
	for len(held) <= reg.MaxConcurrency() {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		s, err := reg.Acquire(ctx)
		cancel()
		if err != nil {
			break
		}
		held = append(held, s)
	}
	for _, s := range held {
		s.Release()
	}
	return len(held)
}

func delegationArgs(agentName, task string) string {
	b, _ := json.Marshal(map[string]string{"agent_name": agentName, "task": task})
	return string(b)
}

// runWithin 在限定时间内以流式 Runner 跑完 Agent；超时即失败。
func runWithin(t *testing.T, d time.Duration, a adk.Agent) []*adk.AgentEvent {
	t.Helper()
	done := make(chan []*adk.AgentEvent, 1)
	go func() {
		runner := adk.NewRunner(context.Background(), adk.RunnerConfig{Agent: a, EnableStreaming: true})
		done <- drainEvents(runner.Run(context.Background(), []adk.Message{schema.UserMessage("go")}))
	}()
	select {
	case events := <-done:
		for i, ev := range events {
			if ev.Err != nil {
				t.Fatalf("event %d (agent %q) carries error: %v", i, ev.AgentName, ev.Err)
			}
		}
		return events
	case <-time.After(d):
		t.Fatalf("run did not finish within %v", d)
		return nil
	}
}

// assertStaged 断言暂存失败的错误码与文案（直接调用 InvokableRun 时工具调用 ID 为空）。
func assertStaged(t *testing.T, fx *agentFixture, wantCode, wantMessage string) {
	t.Helper()
	staged, ok := fx.stagedFailure(fxRootID, "")
	if !ok {
		t.Fatalf("no failure staged on the caller, want code %q", wantCode)
	}
	if staged.Code != wantCode {
		t.Errorf("staged code = %q, want %q", staged.Code, wantCode)
	}
	if staged.Message != wantMessage {
		t.Errorf("staged message = %q, want %q", staged.Message, wantMessage)
	}
}

func TestDelegation_ThreeLevels(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a]", "groot"),
		"a":           agentMD("a 的用途", "m-a", "agents: [b]", "a"),
		"b":           agentMD("b 的用途", "m-b", "agents: [c]", "b"),
		"c":           agentMD("c 的用途", "m-c", "", "c"),
		"d":           simpleAgentMD("d"),
	})
	fx.scope.MaxDepth = 3
	mb, mc := delegateOnceModel("c", "task c", "answer b"), answerModel("answer c")
	fx.setModel("m-groot", delegateOnceModel("a", "task a", "answer groot"))
	fx.setModel("m-a", delegateOnceModel("b", "task b", "answer a"))
	fx.setModel("m-b", mb)
	fx.setModel("m-c", mc)

	events := runWithin(t, 10*time.Second, fx.buildTop(t, fx.topRequest()))

	root, children := fx.tree.Records("sess", 1, "", "", time.Now())
	if len(children) != 3 {
		t.Fatalf("tree has %d delegated nodes, want 3", len(children))
	}
	parent := root.ChatID
	for i, name := range []string{"a", "b", "c"} {
		rec := children[i]
		if rec.AgentName != name {
			t.Errorf("node %d AgentName = %q, want %q", i, rec.AgentName, name)
		}
		if rec.ParentChatID != parent {
			t.Errorf("%s ParentChatID = %q, want %q", name, rec.ParentChatID, parent)
		}
		if rec.RootChatID != fxRootID {
			t.Errorf("%s RootChatID = %q, want %q", name, rec.RootChatID, fxRootID)
		}
		if rec.Status != "completed" || rec.Result != "answer "+name {
			t.Errorf("%s status/result = %q/%q, want completed/%q", name, rec.Status, rec.Result, "answer "+name)
		}
		if rec.Instruction != "task "+name {
			t.Errorf("%s Instruction = %q, want %q", name, rec.Instruction, "task "+name)
		}
		if rec.Model != "m-"+name+"-real" {
			t.Errorf("%s Model = %q, want %q", name, rec.Model, "m-"+name+"-real")
		}
		parent = rec.ChatID
	}

	if findTool(mb.ToolInfos()[0], "call_agent") == nil {
		t.Error("b (depth 2 of 3) does not hold call_agent")
	}
	if findTool(mc.ToolInfos()[0], "call_agent") != nil {
		t.Error("c (at max depth) holds call_agent")
	}

	cID, fromC := children[2].ChatID, false
	for _, ev := range events {
		if msg := assistantMsg(ev); msg != nil && ev.AgentName == cID && msg.Content == "answer c" {
			fromC = true
		}
	}
	if !fromC {
		t.Error("c's assistant event did not reach the top-level iterator")
	}
}

// 未注册的名字、空名与纯空白名都不是已注册的 Agent：一律 delegation_unknown_agent。
// 空名尤其不能落到注册表的"空名取 groot"上被判成 delegation_denied。
func TestDelegation_UnknownAgent(t *testing.T) {
	cases := []struct{ name, target string }{
		{"unregistered name", "nope"},
		{"empty name", ""},
		{"whitespace only", "  "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fx := newAgentFixture(t, 0, map[string]string{"a": simpleAgentMD("a"), "b": simpleAgentMD("b")})

			got, err := fx.grootTool().InvokableRun(context.Background(), delegationArgs(c.target, "task"))
			if err != nil {
				t.Fatalf("InvokableRun error = %v, want nil", err)
			}
			want := fmt.Sprintf(`无法委派给 Agent "%s"：该 Agent 不存在。当前可委派的 Agent：a、b。请从列表中选择；若都不合适，请直接完成任务，不要再次调用 call_agent。`, c.target)
			if got != want {
				t.Errorf("result:\n got: %s\nwant: %s", got, want)
			}
			assertStaged(t, fx, "delegation_unknown_agent", "该 Agent 不存在")
			if n := len(fx.children()); n != 0 {
				t.Errorf("%d child nodes registered for a rejected delegation, want 0", n)
			}
		})
	}
}

func TestDelegation_DeniedAgent(t *testing.T) {
	cases := []struct {
		name, target string
		chain        []string
	}{
		{"outside declared range", "c", []string{MainAgentName}},
		{"groot", MainAgentName, []string{MainAgentName}},
		{"on call chain", "b", []string{"b", MainAgentName}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fx := newAgentFixture(t, 0, map[string]string{
				MainAgentName: agentMD("", "m-groot", "agents: [a, b]", "groot"),
				"a":           simpleAgentMD("a"),
				"b":           simpleAgentMD("b"),
				"c":           simpleAgentMD("c"),
			})
			delegates := fx.reg.Delegates(MainAgentName, c.chain)
			tl := newDelegationTool(fx.scope, fxRootID, "m-groot-real", c.chain, delegates, config.ReactConfig{})

			got, err := tl.InvokableRun(context.Background(), delegationArgs(c.target, "task"))
			if err != nil {
				t.Fatalf("InvokableRun error = %v, want nil", err)
			}
			want := fmt.Sprintf(`无法委派给 Agent "%s"：该 Agent 不在可委派范围内。当前可委派的 Agent：%s。请从列表中选择；若都不合适，请直接完成任务，不要再次调用 call_agent。`,
				c.target, strings.Join(delegateNames(delegates), "、"))
			if got != want {
				t.Errorf("result:\n got: %s\nwant: %s", got, want)
			}
			assertStaged(t, fx, "delegation_denied", "该 Agent 不在可委派范围内")
			if n := len(fx.children()); n != 0 {
				t.Errorf("%d child nodes registered for a rejected delegation, want 0", n)
			}
			if got := fx.requestedModels(); len(got) != 0 {
				t.Errorf("a model was resolved for a rejected delegation: %q", got)
			}
		})
	}
}

func TestDelegation_TaskTooLong(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{"a": simpleAgentMD("a")})
	fx.scope.MaxTaskLen = 5
	fx.setModel("m-a", answerModel("answer a"))

	// 6 个字符、18 个字节：按字符计数超过上限。
	got, err := fx.grootTool().InvokableRun(context.Background(), delegationArgs("a", "一二三四五六"))
	if err != nil {
		t.Fatalf("InvokableRun error = %v, want nil", err)
	}
	const want = "task 长度超过 5 字符上限（实际 6 字符），请缩短后重试。"
	if got != want {
		t.Errorf("result:\n got: %s\nwant: %s", got, want)
	}
	assertStaged(t, fx, "delegation_task_too_long", want)
	if n := len(fx.children()); n != 0 {
		t.Errorf("%d child nodes registered for a rejected delegation, want 0", n)
	}

	// 5 个字符、15 个字节：按字节计数会被误拒。
	got, err = fx.grootTool().InvokableRun(context.Background(), delegationArgs("a", "一二三四五"))
	if err != nil || got != "answer a" {
		t.Errorf("task at the limit: result = %q, err = %v, want %q", got, err, "answer a")
	}
}

func TestDelegation_BuildFailure(t *testing.T) {
	fx := newAgentFixture(t, 2, map[string]string{"a": agentMD("a 的用途", "missing", "", "a")})

	got, err := fx.grootTool().InvokableRun(context.Background(), delegationArgs("a", "task"))
	if err != nil {
		t.Fatalf("InvokableRun error = %v, want nil", err)
	}
	const want = `Agent "a" 当前不可用：模型配置不可用: missing。请尝试其他 Agent，或直接完成任务。`
	if got != want {
		t.Errorf("result:\n got: %s\nwant: %s", got, want)
	}
	assertStaged(t, fx, "delegation_unavailable", msgAgentUnavailable)

	children := fx.children()
	if len(children) != 1 {
		t.Fatalf("%d child nodes, want 1", len(children))
	}
	rec := children[0]
	if rec.Status != "failed" || rec.Error == nil || rec.Error.Code != CodeAgentUnavailable || rec.Error.Message != msgAgentUnavailable {
		t.Errorf("child status = %q, error = %+v, want failed with %q", rec.Status, rec.Error, CodeAgentUnavailable)
	}
	if got := availableSlots(t, fx.reg); got != 2 {
		t.Errorf("available slots = %d, want 2", got)
	}
}

func TestDelegation_RunFailure(t *testing.T) {
	fx := newAgentFixture(t, 2, map[string]string{"a": simpleAgentMD("a")})
	fx.setModel("m-a", failingModel{err: errors.New("boom")})

	got, err := fx.grootTool().InvokableRun(context.Background(), delegationArgs("a", "task"))
	if err != nil {
		t.Fatalf("InvokableRun error = %v, want nil", err)
	}
	children := fx.children()
	if len(children) != 1 {
		t.Fatalf("%d child nodes, want 1", len(children))
	}
	rec := children[0]
	if rec.Status != "failed" || rec.Error == nil || rec.Error.Code != CodeExecutionError || rec.Error.Message != msgExecution {
		t.Fatalf("child status = %q, error = %+v, want failed with %q", rec.Status, rec.Error, CodeExecutionError)
	}
	if !strings.Contains(got, "boom") {
		t.Errorf("result %q does not carry the raw model error", got)
	}
	if !strings.HasPrefix(got, `Agent "a" 执行失败：`) || !strings.HasSuffix(got, `你可以简化 task 后重试、换用其他 Agent，或直接完成任务。`) {
		t.Errorf("result %q is not a delegation_failed result", got)
	}
	assertStaged(t, fx, "delegation_failed", msgExecution)
	if got := availableSlots(t, fx.reg); got != 2 {
		t.Errorf("available slots = %d, want 2", got)
	}
}

func TestDelegation_Timeout(t *testing.T) {
	fx := newAgentFixture(t, 2, map[string]string{"a": simpleAgentMD("a")})
	fx.scope.ExecTimeout = 100 * time.Millisecond
	fx.setModel("m-a", newBlockingModel())

	start := time.Now()
	got, err := fx.grootTool().InvokableRun(context.Background(), delegationArgs("a", "task"))
	if err != nil {
		t.Fatalf("InvokableRun error = %v, want nil", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("timed-out delegation took %v", elapsed)
	}
	children := fx.children()
	if len(children) != 1 {
		t.Fatalf("%d child nodes, want 1", len(children))
	}
	rec := children[0]
	if rec.Status != "failed" || rec.Error == nil || rec.Error.Code != CodeLLMUnavailable || rec.Error.Message != msgLLMTimeout {
		t.Fatalf("child status = %q, error = %+v, want failed with %q", rec.Status, rec.Error, CodeLLMUnavailable)
	}
	if !strings.HasPrefix(got, `Agent "a" 执行失败：`) || !strings.Contains(got, "deadline exceeded") {
		t.Errorf("result %q is not a delegation_failed result carrying the raw error", got)
	}
	assertStaged(t, fx, "delegation_failed", msgLLMTimeout)
	if got := availableSlots(t, fx.reg); got != 2 {
		t.Errorf("available slots = %d, want 2", got)
	}
}

// ExecTimeout 自取得名额后计时：排队等名额的时间不计入。
func TestDelegation_TimeoutStartsAfterSlotAcquired(t *testing.T) {
	fx := newAgentFixture(t, 1, map[string]string{"a": simpleAgentMD("a")})
	fx.scope.ExecTimeout = time.Second
	fx.setModel("m-a", answerModel("answer a"))

	holder := mustAcquire(t, fx.reg)
	const wait = 1200 * time.Millisecond // 长于 ExecTimeout
	go func() {
		time.Sleep(wait)
		holder.Release()
	}()

	start := time.Now()
	got, err := fx.grootTool().InvokableRun(context.Background(), delegationArgs("a", "task"))
	if err != nil || got != "answer a" {
		t.Fatalf("result = %q, err = %v, want %q", got, err, "answer a")
	}
	if elapsed := time.Since(start); elapsed < wait {
		t.Errorf("delegation returned after %v, before the slot was released", elapsed)
	}
}

// call_agent 入参不是合法 JSON：以 tool_arguments_invalid 信封作为工具结果返回，
// 发起方步骤登记为失败，模型拿到信封后可以修正重试。
func TestDelegation_InvalidJSONReturnsToolResult(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{"a": simpleAgentMD("a")})
	// 直接调用时工具调用 ID 为空串；先登记步骤，FinishStep 才会走到暂存失败。
	fx.tree.AppendStep(fxRootID, StepRecord{StepID: "", Type: "tool", Name: delegationToolName, Status: StatusRunning})

	got, err := fx.grootTool().InvokableRun(context.Background(), `{"agent_name": "a", `)
	if err != nil {
		t.Fatalf("InvokableRun error = %v, want nil", err)
	}
	env, ok := toolerr.Parse(got)
	if !ok {
		t.Fatalf("result %q is not a tool error envelope", got)
	}
	if env.Code != toolerr.CodeToolArgumentsInvalid {
		t.Errorf("envelope code = %q, want %q", env.Code, toolerr.CodeToolArgumentsInvalid)
	}
	if env.Message == "" || !strings.Contains(env.Message, "JSON") {
		t.Errorf("envelope message = %q, want a correction hint", env.Message)
	}
	if env.Detail == "" {
		t.Error("envelope detail is empty, want the JSON parse error")
	}
	assertStaged(t, fx, toolerr.CodeToolArgumentsInvalid, "call_agent 入参不是合法 JSON")
	if !fx.tree.FinishStep(fxRootID, "") {
		t.Error("FinishStep reported the call_agent step as not failed")
	}
	if n := len(fx.children()); n != 0 {
		t.Errorf("%d child nodes registered, want 0", n)
	}
}

// 子执行步数耗尽：工具结果带「未完成」标注，子节点以 max_iterations_exceeded
// 落库，父执行拿到普通工具结果继续。
func TestDelegation_ChildMaxIterationsReturnsPartial(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a]", "groot"),
		"a":           agentMD("a 的用途", "m-a", "agents: [b]", "a"),
		"b":           simpleAgentMD("b"),
	})
	// 每轮都调用一个不可委派的名字：工具结果可纠正，模型不肯收手，直到步数耗尽。
	fx.setModel("m-a", newScriptedModel(func(int, []*schema.Message) *schema.Message {
		return delegateCall("loop", "nope", "task")
	}))
	chain := []string{MainAgentName}
	tool := newDelegationTool(fx.scope, fxRootID, "m-groot-real", chain,
		fx.reg.Delegates(MainAgentName, chain), config.ReactConfig{MaxIterations: 1})

	got, err := tool.InvokableRun(context.Background(), delegationArgs("a", "task"))
	if err != nil {
		t.Fatalf("InvokableRun error = %v, want nil", err)
	}
	if !strings.Contains(got, "未完成") {
		t.Errorf("result %q does not carry the unfinished notice", got)
	}
	children := fx.children()
	if len(children) != 1 {
		t.Fatalf("%d child nodes, want 1", len(children))
	}
	rec := children[0]
	if rec.Status != "failed" || rec.Error == nil ||
		rec.Error.Code != CodeMaxIterationsExceeded || rec.Error.Message != msgMaxIterations {
		t.Fatalf("child status = %q, error = %+v, want failed with %q", rec.Status, rec.Error, CodeMaxIterationsExceeded)
	}
	assertStaged(t, fx, CodeMaxIterationsExceeded, msgMaxIterations)
}

// 子执行已产出正文时，步数耗尽的工具结果在「未完成」标注下附带该正文，
// 子记录的结果同样保留这部分正文。
func TestDelegation_ChildMaxIterationsKeepsPartialContent(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a]", "groot"),
		"a":           agentMD("a 的用途", "m-a", "agents: [b]", "a"),
		"b":           simpleAgentMD("b"),
	})
	fx.setModel("m-a", newScriptedModel(func(int, []*schema.Message) *schema.Message {
		return delegateCall("loop", "nope", "task")
	}))
	chain := []string{MainAgentName}
	tool := newDelegationTool(fx.scope, fxRootID, "m-groot-real", chain,
		fx.reg.Delegates(MainAgentName, chain), config.ReactConfig{MaxIterations: 1})

	const childID = "20261203120000001_abcd"
	fx.tree.AddChild(fxRootID, childID, "a", "task", time.Now())
	fx.tree.AppendContent(childID, "部分正文")

	got, err := tool.runChild(context.Background(), childID, delegationArgument{AgentName: "a", Task: "task"}, nil)
	if err != nil {
		t.Fatalf("runChild error = %v, want nil", err)
	}
	if !strings.Contains(got, "⚠️ 该次执行未完成，已产出但未完成的内容：\n部分正文") {
		t.Errorf("result %q does not append the partial content", got)
	}
	children := fx.children()
	if len(children) != 1 {
		t.Fatalf("%d child nodes, want 1", len(children))
	}
	if rec := children[0]; rec.Status != "failed" || rec.Result != "部分正文" {
		t.Errorf("child status/result = %q/%q, want failed/部分正文", rec.Status, rec.Result)
	}
}

// 子执行模型故障：父执行继续，工具结果为 delegation_failed 文案，
// 子节点以面向用户的 llm_unavailable 落库。
func TestDelegation_ChildLLMFailureReturnsDelegationFailed(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{"a": simpleAgentMD("a")})
	fx.setModel("m-a", failingModel{err: errors.New("connection refused")})

	got, err := fx.grootTool().InvokableRun(context.Background(), delegationArgs("a", "task"))
	if err != nil {
		t.Fatalf("InvokableRun error = %v, want nil", err)
	}
	if !strings.HasPrefix(got, `Agent "a" 执行失败：`) || !strings.Contains(got, "connection refused") {
		t.Errorf("result %q is not a delegation_failed result carrying the raw error", got)
	}
	children := fx.children()
	if len(children) != 1 {
		t.Fatalf("%d child nodes, want 1", len(children))
	}
	rec := children[0]
	if rec.Status != "failed" || rec.Error == nil ||
		rec.Error.Code != CodeLLMUnavailable || rec.Error.Message != msgLLMUnavailable {
		t.Fatalf("child status = %q, error = %+v, want failed with %q", rec.Status, rec.Error, CodeLLMUnavailable)
	}
	assertStaged(t, fx, "delegation_failed", msgLLMUnavailable)
}

func TestDelegation_CallerCancelledReleasesSlots(t *testing.T) {
	fx := newAgentFixture(t, 2, map[string]string{"a": simpleAgentMD("a")})
	blocking := newBlockingModel()
	fx.setModel("m-a", blocking)

	// 发起方自己是一次被委派执行，持有一个名额。
	callerSlot := mustAcquire(t, fx.reg)
	ctx, cancel := context.WithCancel(withSlot(context.Background(), callerSlot))
	defer cancel()
	go func() {
		<-blocking.started
		cancel()
	}()

	got, err := fx.grootTool().InvokableRun(ctx, delegationArgs("a", "task"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("result = %q, err = %v, want context.Canceled", got, err)
	}
	children := fx.children()
	if len(children) != 1 || children[0].Status != "cancelled" || children[0].Error != nil {
		t.Fatalf("children = %+v, want one cancelled node without error", children)
	}
	if _, ok := fx.stagedFailure(fxRootID, ""); ok {
		t.Error("a failure was staged for a cancelled caller")
	}

	callerSlot.Release() // 发起方的执行随后结束
	if got := availableSlots(t, fx.reg); got != 2 {
		t.Errorf("available slots = %d, want 2", got)
	}
}

func TestDelegation_CallerCancelledWhileWaitingForSlot(t *testing.T) {
	fx := newAgentFixture(t, 1, map[string]string{"a": simpleAgentMD("a")})
	fx.setModel("m-a", answerModel("answer a"))

	holder := mustAcquire(t, fx.reg) // 占住唯一的名额
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	got, err := fx.grootTool().InvokableRun(ctx, delegationArgs("a", "task"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("result = %q, err = %v, want context.Canceled", got, err)
	}
	children := fx.children()
	if len(children) != 1 || children[0].Status != "cancelled" {
		t.Fatalf("children = %+v, want one cancelled node", children)
	}
	if got := fx.requestedModels(); len(got) != 0 {
		t.Errorf("a model was resolved although no slot was acquired: %q", got)
	}

	holder.Release()
	if got := availableSlots(t, fx.reg); got != 1 {
		t.Errorf("available slots = %d, want 1", got)
	}
}

func TestDelegation_ResultTruncatedByRunes(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{"a": simpleAgentMD("a")})
	fx.scope.MaxResultLen = 4
	fx.setModel("m-a", answerModel("一二三四五六"))

	got, err := fx.grootTool().InvokableRun(context.Background(), delegationArgs("a", "task"))
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	const want = "⚠️ 结果已被截断（原始长度: 6 字符，仅显示前 4 字符）。如需完整数据，请缩小 task 范围或指定输出字段。\n──────────────────\n一二三四"
	if got != want {
		t.Errorf("result:\n got: %q\nwant: %q", got, want)
	}
	children := fx.children()
	if len(children) != 1 || children[0].Status != "completed" || children[0].Result != want {
		t.Errorf("children = %+v, want one completed node holding the truncated result", children)
	}

	// 4 个字符、12 个字节：未超过上限，原样返回。
	fx.setModel("m-a", answerModel("一二三四"))
	if got, err := fx.grootTool().InvokableRun(context.Background(), delegationArgs("a", "task")); err != nil || got != "一二三四" {
		t.Errorf("result at the limit = %q, err = %v, want %q", got, err, "一二三四")
	}
}

func TestDelegation_CalleeReceivesOnlyTask(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "", "groot 的提示词"),
		"a":           agentMD("a 的用途", "m-a", "agents: []", "a 的提示词"),
	})
	ma := answerModel("answer a")
	fx.setModel("m-groot", delegateOnceModel("a", "只给 a 的任务", "answer groot"))
	fx.setModel("m-a", ma)

	req := fx.topRequest()
	req.ExtraPrompt = []string{"请求 prompt"}
	runWithin(t, 10*time.Second, fx.buildTop(t, req))

	inputs := ma.Inputs()
	if len(inputs) != 1 {
		t.Fatalf("a's model called %d times, want 1", len(inputs))
	}
	msgs := inputs[0]
	if len(msgs) != 2 {
		t.Fatalf("a's model received %d messages, want 2: %+v", len(msgs), msgs)
	}
	sys := systemPrompt(t, msgs)
	if !strings.HasPrefix(sys, "a 的提示词") || strings.Contains(sys, "请求 prompt") || strings.Contains(sys, "groot 的提示词") {
		t.Errorf("a's system prompt = %q", sys)
	}
	if msgs[1].Role != schema.User || msgs[1].Content != "只给 a 的任务" {
		t.Errorf("a's second message = %s %q, want user %q", msgs[1].Role, msgs[1].Content, "只给 a 的任务")
	}
}

func TestDelegation_SlotYieldedWhileWaiting(t *testing.T) {
	fx := newAgentFixture(t, 1, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a]", "groot"),
		"a":           agentMD("a 的用途", "m-a", "agents: [b]", "a"),
		"b":           agentMD("b 的用途", "m-b", "agents: []", "b"),
	})
	fx.setModel("m-groot", delegateOnceModel("a", "task a", "answer groot"))
	fx.setModel("m-a", delegateOnceModel("b", "task b", "answer a"))
	fx.setModel("m-b", answerModel("answer b"))

	runWithin(t, 5*time.Second, fx.buildTop(t, fx.topRequest()))

	children := fx.children()
	if len(children) != 2 {
		t.Fatalf("%d child nodes, want 2", len(children))
	}
	for _, rec := range children {
		if rec.Status != "completed" || rec.Result != "answer "+rec.AgentName {
			t.Errorf("%s status/result = %q/%q, want completed/%q", rec.AgentName, rec.Status, rec.Result, "answer "+rec.AgentName)
		}
	}
	if got := availableSlots(t, fx.reg); got != 1 {
		t.Errorf("available slots = %d, want 1", got)
	}
}

func TestDelegation_ParallelSameAgent(t *testing.T) {
	fx := newAgentFixture(t, 1, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a]", "groot"),
		"a":           agentMD("a 的用途", "m-a", "agents: [b]", "a"),
		"b":           agentMD("b 的用途", "m-b", "agents: []", "b"),
	})
	fx.setModel("m-groot", delegateOnceModel("a", "task a", "answer groot"))
	fx.setModel("m-a", newScriptedModel(func(call int, _ []*schema.Message) *schema.Message {
		if call == 0 {
			return schema.AssistantMessage("", []schema.ToolCall{
				{ID: "p1", Type: "function", Function: schema.FunctionCall{Name: "call_agent", Arguments: delegationArgs("b", "one")}},
				{ID: "p2", Type: "function", Function: schema.FunctionCall{Name: "call_agent", Arguments: delegationArgs("b", "two")}},
			})
		}
		return textMsg("answer a")
	}))
	fx.setModel("m-b", answerModel("answer b"))
	fx.scope.RuntimeState = NewRuntimeState()
	if _, err := fx.scope.RuntimeState.Register(context.Background(), "sess", fxRootID); err != nil {
		t.Fatal(err)
	}

	events := runWithin(t, 5*time.Second, fx.buildTop(t, fx.topRequest()))

	children := fx.children()
	if len(children) != 3 {
		t.Fatalf("%d child nodes, want 3 (a, b, b)", len(children))
	}
	aID := children[0].ChatID
	ids, tasks := map[string]bool{}, map[string]bool{}
	for _, rec := range children[1:] {
		if rec.AgentName != "b" || rec.ParentChatID != aID || rec.Status != "completed" {
			t.Errorf("node = %+v, want a completed b under %s", rec, aID)
		}
		ids[rec.ChatID] = true
		tasks[rec.Instruction] = true
	}
	if len(ids) != 2 {
		t.Errorf("b chat_ids = %v, want two distinct IDs", ids)
	}
	chatIDPattern := regexp.MustCompile(`^\d{17}_[0-9a-z]{4}$`)
	for _, rec := range children {
		if !chatIDPattern.MatchString(rec.ChatID) {
			t.Errorf("delegated chat_id = %q, want %s", rec.ChatID, chatIDPattern)
		}
	}
	if !tasks["one"] || !tasks["two"] {
		t.Errorf("b instructions = %v, want one and two", tasks)
	}
	seen := map[string]bool{}
	for _, ev := range events {
		if ids[ev.AgentName] {
			seen[ev.AgentName] = true
		}
	}
	if len(seen) != 2 {
		t.Errorf("events arrived from %d of the 2 b executions", len(seen))
	}
	if got := availableSlots(t, fx.reg); got != 1 {
		t.Errorf("available slots = %d, want 1", got)
	}
	if snap := fx.scope.RuntimeState.SnapshotProgress("sess"); len(snap.DelegatedAgents) != 0 {
		t.Errorf("sub agents still marked running: %+v", snap.DelegatedAgents)
	}
}

// 经真实工具节点调用时，暂存失败以工具调用 ID 为键，模型拿到工具结果后继续。
func TestDelegation_StagedFailureKeyedByToolCallID(t *testing.T) {
	fx := newAgentFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "", "groot"),
		"a":           simpleAgentMD("a"),
	})
	mg := newScriptedModel(func(call int, _ []*schema.Message) *schema.Message {
		if call == 0 {
			return delegateCall("call-1", "nope", "task")
		}
		return textMsg("answer groot")
	})
	fx.setModel("m-groot", mg)

	runWithin(t, 10*time.Second, fx.buildTop(t, fx.topRequest()))

	staged, ok := fx.stagedFailure(fxRootID, "call-1")
	if !ok || staged.Code != "delegation_unknown_agent" {
		t.Fatalf("staged failure for call-1 = %+v (found %v), want delegation_unknown_agent", staged, ok)
	}
	inputs := mg.Inputs()
	if len(inputs) != 2 {
		t.Fatalf("groot's model called %d times, want 2", len(inputs))
	}
	last := inputs[1][len(inputs[1])-1]
	const want = `无法委派给 Agent "nope"：该 Agent 不存在。当前可委派的 Agent：a。请从列表中选择；若都不合适，请直接完成任务，不要再次调用 call_agent。`
	if last.Role != schema.Tool || last.Content != want {
		t.Errorf("model's follow-up input ends with %s %q, want the tool result %q", last.Role, last.Content, want)
	}
}

// Package agent CallAgentTool 单元测试。
package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/zfd81/groot/internal/db"
	"github.com/zfd81/groot/internal/llm"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/repo/modeldb"
)

// fakeAgentTool 用于测试的子 Agent tool 桩；实现 tool.InvokableTool 接口。
type fakeAgentTool struct {
	result string
	err    error
	sleep  time.Duration
}

func (f *fakeAgentTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "fake", Desc: "fake"}, nil
}
func (f *fakeAgentTool) InvokableRun(ctx context.Context, _ string, _ ...tool.Option) (string, error) {
	if f.sleep > 0 {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(f.sleep):
		}
	}
	return f.result, f.err
}

// newTestCallAgentTool 构造一个最小化的 CallAgentTool 实例，用于单元测试。
// memory / runtimeState 留 nil，测试只走简化路径。
func newTestCallAgentTool(reg *SubAgentRegistry, maxTask, maxResult int) *CallAgentTool {
	return &CallAgentTool{
		registry:          reg,
		parentChatID:      "chat_p",
		sessionID:         "sess_x",
		maxTaskLen:        maxTask,
		maxResultLen:      maxResult,
		execTimeout:       2 * time.Second,
		tokenAccumulators: NewTokenAccumulators(),
		log:               logger.NewNop(),
	}
}

// newFakeEntry 构造一个测试用 SubAgentEntry，注入预制 InvokableTool 跳过
// BuildAgentTool 的真实 LLM 构造。
func newFakeEntry(name string, tool *fakeAgentTool) *SubAgentEntry {
	e := &SubAgentEntry{Name: name}
	e.SetToolForTest(tool)
	return e
}

// TestCallAgentTool_InfoTaskDescMentionsNoHistory 验证 task 参数描述提醒主 Agent：
// 子 Agent 看不到主对话历史，task 必须自带完整上下文（该约束原先放在 GROOT.md 模板中）。
func TestCallAgentTool_InfoTaskDescMentionsNoHistory(t *testing.T) {
	reg := newEmptyRegistry(1)
	tl := newTestCallAgentTool(reg, 0, 0)
	info, err := tl.Info(context.Background())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	js, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		t.Fatalf("ToJSONSchema: %v", err)
	}
	taskParam, ok := js.Properties.Get("task")
	if !ok {
		t.Fatalf("missing task param in schema")
	}
	for _, want := range []string{"完整上下文", "对话历史"} {
		if !strings.Contains(taskParam.Description, want) {
			t.Errorf("task desc 缺少 %q，实际: %q", want, taskParam.Description)
		}
	}
}

// TestCallAgentTool_UnknownAgent 验证调用未注册子 Agent 时返回带名称与可用列表的工具结果，
// 而不是终止整轮图。
func TestCallAgentTool_UnknownAgent(t *testing.T) {
	reg := NewRegistryForTest(2)
	reg.entries["alpha"] = newFakeEntry("alpha", &fakeAgentTool{result: "ok"})
	reg.entries["beta"] = newFakeEntry("beta", &fakeAgentTool{result: "ok"})
	tl := newTestCallAgentTool(reg, 100, 100)
	out, err := tl.InvokableRun(context.Background(), `{"agent_name":"translator","task":"do it"}`)
	if err != nil {
		t.Fatalf("unknown agent must be a tool result, got error: %v", err)
	}
	for _, want := range []string{"translator", "alpha", "beta", "不要再次调用 call_agent"} {
		if !strings.Contains(out, want) {
			t.Errorf("result missing %q: %q", want, out)
		}
	}
}

// TestCallAgentTool_UnknownAgentNoEntries 验证注册表为空时的工具结果提示没有可用子 Agent。
func TestCallAgentTool_UnknownAgentNoEntries(t *testing.T) {
	tl := newTestCallAgentTool(NewRegistryForTest(1), 100, 100)
	out, err := tl.InvokableRun(context.Background(), `{"agent_name":"translator","task":"t"}`)
	if err != nil {
		t.Fatalf("must be a tool result, got error: %v", err)
	}
	if !strings.Contains(out, "没有可用的子 Agent") {
		t.Errorf("result should say no agents are available: %q", out)
	}
}

// TestCallAgentTool_TaskTooLong 验证 task 长度超限时返回可纠正的工具结果。
func TestCallAgentTool_TaskTooLong(t *testing.T) {
	reg := NewRegistryForTest(2)
	reg.entries["fake"] = newFakeEntry("fake", &fakeAgentTool{result: "ok"})
	tool := newTestCallAgentTool(reg, 5, 100)
	out, err := tool.InvokableRun(context.Background(), `{"agent_name":"fake","task":"too long task"}`)
	if err != nil {
		t.Fatalf("task too long must be a tool result, got error: %v", err)
	}
	for _, want := range []string{"上限", "5", "13", "缩短"} {
		if !strings.Contains(out, want) {
			t.Errorf("result missing %q: %q", want, out)
		}
	}
}

// TestCallAgentTool_TruncatesLongResult 验证结果超限时被截断且带有警告前缀和长度信息。
func TestCallAgentTool_TruncatesLongResult(t *testing.T) {
	reg := NewRegistryForTest(2)
	long := strings.Repeat("x", 1000)
	reg.entries["fake"] = newFakeEntry("fake", &fakeAgentTool{result: long})
	tool := newTestCallAgentTool(reg, 100, 50)
	out, err := tool.InvokableRun(context.Background(), `{"agent_name":"fake","task":"t"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "⚠️") {
		t.Errorf("truncation warning should lead: %q", out[:20])
	}
	if !strings.Contains(out, "1000") || !strings.Contains(out, "50") {
		t.Errorf("warning should mention sizes: %q", out)
	}
}

// TestCallAgentTool_ConcurrencyAcquireBlocks 验证容量为 1 时第二个调用在
// ctx 超时前因 Acquire 阻塞而失败，错误链应携带 context.DeadlineExceeded。
func TestCallAgentTool_ConcurrencyAcquireBlocks(t *testing.T) {
	reg := NewRegistryForTest(1)
	reg.entries["fake"] = newFakeEntry("fake", &fakeAgentTool{result: "ok", sleep: 100 * time.Millisecond})
	toolA := newTestCallAgentTool(reg, 100, 100)
	toolB := newTestCallAgentTool(reg, 100, 100)

	done := make(chan error, 1)
	go func() {
		_, err := toolA.InvokableRun(context.Background(), `{"agent_name":"fake","task":"t"}`)
		done <- err
	}()

	// B 在 A 释放前应被 ctx 取消
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := toolB.InvokableRun(ctx, `{"agent_name":"fake","task":"t"}`)
	if err == nil {
		t.Fatal("expected B to fail due to ctx timeout while A holds the semaphore")
	}
	// 必须携带 DeadlineExceeded（Acquire 失败链或子 Agent 内 ctx 超时均合规），
	// 排除「假阳性 nil-but-passing」或不相关错误的情况。
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded in error chain, got: %v", err)
	}
	<-done
}

// TestCallAgentTool_RunErrorBecomesToolResult 验证子 Agent 执行失败被回灌为工具结果。
func TestCallAgentTool_RunErrorBecomesToolResult(t *testing.T) {
	reg := NewRegistryForTest(2)
	reg.entries["fake"] = newFakeEntry("fake", &fakeAgentTool{err: errors.New("boom")})
	tool := newTestCallAgentTool(reg, 100, 100)
	out, err := tool.InvokableRun(context.Background(), `{"agent_name":"fake","task":"t"}`)
	if err != nil {
		t.Fatalf("subagent run failure must be a tool result, got error: %v", err)
	}
	for _, want := range []string{"fake", "执行失败", "boom"} {
		if !strings.Contains(out, want) {
			t.Errorf("result missing %q: %q", want, out)
		}
	}
}

// TestCallAgentTool_ParentCancelReturnsError 验证父上下文取消仍返回 error：
// 父调用方已结束，没有可供模型恢复的循环。
func TestCallAgentTool_ParentCancelReturnsError(t *testing.T) {
	reg := NewRegistryForTest(1)
	reg.entries["slow"] = newFakeEntry("slow", &fakeAgentTool{sleep: time.Second})
	tool := newTestCallAgentTool(reg, 100, 100)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	_, err := tool.InvokableRun(ctx, `{"agent_name":"slow","task":"t"}`)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("parent cancellation must stay an error, got: %v", err)
	}
}

// TestCallAgentTool_BuildErrorBecomesToolResult 验证子 Agent 现场构建失败
// （模型配置不可用）被回灌为工具结果。
func TestCallAgentTool_BuildErrorBecomesToolResult(t *testing.T) {
	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("db open: %v", err)
	}
	t.Cleanup(func() { sqlxDB.Close() })
	models := llm.NewModelService(modeldb.New(sqlxDB, dialect))

	reg := NewRegistryForTest(1)
	// 无 testTool，空模型库 → BuildAgentTool 在 GetByName 失败
	reg.SetEntryForTest("broken", &SubAgentEntry{Name: "broken", Models: models})

	tool := newTestCallAgentTool(reg, 100, 100)
	out, err := tool.InvokableRun(context.Background(), `{"agent_name":"broken","task":"t"}`)
	if err != nil {
		t.Fatalf("build failure must be a tool result, got error: %v", err)
	}
	for _, want := range []string{"broken", "不可用"} {
		if !strings.Contains(out, want) {
			t.Errorf("result missing %q: %q", want, out)
		}
	}
}

// TestCallAgentTool_InvalidJSON 验证非法 JSON 入参被 Unmarshal 守卫拦截。
func TestCallAgentTool_InvalidJSON(t *testing.T) {
	reg := NewRegistryForTest(2)
	tool := newTestCallAgentTool(reg, 100, 100)
	_, err := tool.InvokableRun(context.Background(), `not a json`)
	if err == nil || !strings.Contains(err.Error(), "unmarshal call_agent input") {
		t.Fatalf("expected unmarshal error, got: %v", err)
	}
}

// TestCallAgentTool_ExecTimeoutFires 验证 execTimeout 真的触发：
// 子 Agent 沉睡 200ms，工具的 execTimeout 设为 20ms，应在子 Agent 自然返回前被取消，
// 且超时以工具结果返回（父 ctx 未取消，模型仍可继续）。
func TestCallAgentTool_ExecTimeoutFires(t *testing.T) {
	reg := NewRegistryForTest(1)
	reg.entries["fake"] = newFakeEntry("fake", &fakeAgentTool{sleep: 200 * time.Millisecond})
	tool := newTestCallAgentTool(reg, 100, 100)
	tool.execTimeout = 20 * time.Millisecond
	start := time.Now()
	out, err := tool.InvokableRun(context.Background(), `{"agent_name":"fake","task":"t"}`)
	if err != nil {
		t.Fatalf("exec timeout must be a tool result, got error: %v", err)
	}
	if !strings.Contains(out, "执行失败") {
		t.Errorf("timeout result should report failure: %q", out)
	}
	elapsed := time.Since(start)
	// 给 50ms 余量；如果远超 200ms，说明 execTimeout 没生效
	if elapsed > 100*time.Millisecond {
		t.Errorf("expected execTimeout to fire within ~20ms+overhead, but took %v", elapsed)
	}
}

// sseProbeTool 测试桩：运行时向 SSEWriter 写一条子 Agent 消息，用于检查 model 登记。
type sseProbeTool struct {
	sse *SSEWriter
}

func (p *sseProbeTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "probe", Desc: "probe"}, nil
}
func (p *sseProbeTool) InvokableRun(_ context.Context, _ string, _ ...tool.Option) (string, error) {
	if err := p.sse.WriteMessage("coder", "hi"); err != nil {
		return "", err
	}
	return "done", nil
}

// TestCallAgentTool_RegistersResolvedModelOnSSE 子 Agent 运行期间其 SSE 事件 model 为解析出的
// 子模型；InvokableRun 返回后登记仍保留（SSEWriter 按请求生命周期存活），
// 保证引擎在另一 goroutine 上继续转发的子 Agent 尾部 chunk 不会回退到主模型名。
func TestCallAgentTool_RegistersResolvedModelOnSSE(t *testing.T) {
	buf := &bufFlusher{}
	sse := NewSSEWriter(buf, "sess_x", "chat_p", 1, "qwen-max", 0, false)

	reg := NewRegistryForTest(2)
	entry := &SubAgentEntry{Name: "coder", AgentMdModel: "deepseek-r1"}
	entry.SetToolForTest(&sseProbeTool{sse: sse})
	reg.SetEntryForTest("coder", entry)

	ct := NewCallAgentTool(CallAgentToolConfig{
		Registry:          reg,
		ParentChatID:      "chat_p",
		SessionID:         "sess_x",
		ExecTimeout:       2 * time.Second,
		TokenAccumulators: NewTokenAccumulators(),
		Log:               logger.NewNop(),
		SSE:               sse,
	})

	out, err := ct.InvokableRun(context.Background(), `{"agent_name":"coder","task":"t"}`)
	if err != nil {
		t.Fatal(err)
	}
	if out != "done" {
		t.Fatalf("unexpected result: %q", out)
	}
	if got := decodeChunk(t, buf.String())["model"]; got != "deepseek-r1" {
		t.Errorf("in-flight chunk model = %v, want deepseek-r1", got)
	}

	buf.Reset()
	if err := sse.WriteMessage("coder", "bye"); err != nil {
		t.Fatal(err)
	}
	if got := decodeChunk(t, buf.String())["model"]; got != "deepseek-r1" {
		t.Errorf("post-run chunk model = %v, want deepseek-r1 (mapping retained for request lifetime)", got)
	}
}

// TestCallAgentTool_NilSSEIsSafe cfg.SSE 为 nil 时 InvokableRun 正常返回。
func TestCallAgentTool_NilSSEIsSafe(t *testing.T) {
	reg := NewRegistryForTest(2)
	entry := &SubAgentEntry{Name: "coder", AgentMdModel: "deepseek-r1"}
	entry.SetToolForTest(&fakeAgentTool{result: "ok"})
	reg.SetEntryForTest("coder", entry)

	ct := NewCallAgentTool(CallAgentToolConfig{
		Registry:          reg,
		ParentChatID:      "chat_p",
		SessionID:         "sess_x",
		ExecTimeout:       2 * time.Second,
		TokenAccumulators: NewTokenAccumulators(),
		Log:               logger.NewNop(),
		SSE:               nil,
	})
	out, err := ct.InvokableRun(context.Background(), `{"agent_name":"coder","task":"t"}`)
	if err != nil {
		t.Fatal(err)
	}
	if out != "ok" {
		t.Fatalf("unexpected result: %q", out)
	}
}

// accProbeTool 在运行中往累加器写入 token，并把登记的 childChatID 暴露出来。
type accProbeTool struct {
	acc  *TokenAccumulators
	seen string
}

func (p *accProbeTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "p", Desc: "p"}, nil
}
func (p *accProbeTool) InvokableRun(_ context.Context, _ string, _ ...tool.Option) (string, error) {
	p.seen = p.acc.ChildFor("chat_p", "coder")
	if p.seen != "" {
		p.acc.Add(p.seen, 30, 12)
	}
	return "done", nil
}

func TestCallAgentTool_RegistersChildAndRetiresTokens(t *testing.T) {
	acc := NewTokenAccumulators()
	acc.OpenRound("chat_p")
	probe := &accProbeTool{acc: acc}
	reg := NewRegistryForTest(2)
	entry := &SubAgentEntry{Name: "coder"}
	entry.SetToolForTest(probe)
	reg.SetEntryForTest("coder", entry)
	ct := newTestCallAgentTool(reg, 0, 0)
	ct.tokenAccumulators = acc
	if _, err := ct.InvokableRun(context.Background(), `{"agent_name":"coder","task":"t"}`); err != nil {
		t.Fatal(err)
	}
	if probe.seen == "" {
		t.Fatal("child chatID must be registered before sub-agent runs")
	}
	// PopChild 保留登记：引擎迟到的 usage chunk 仍可按登记归属到子 chatID，由 PopRound 兜底汇总
	if got := acc.ChildFor("chat_p", "coder"); got != probe.seen {
		t.Fatalf("registration must survive PopChild: ChildFor = %q, want %q", got, probe.seen)
	}
	acc.Add(probe.seen, 1, 1) // 模拟 PopChild 之后迟到的最后一个 usage chunk
	_, round := acc.PopRound("chat_p")
	if round != (TokenUsage{31, 13, 44}) {
		t.Fatalf("round = %+v, child tokens (incl. late chunk) must be summed into round", round)
	}
}

func TestCallAgentTool_TaskLimitCountsCharacters(t *testing.T) {
	reg := NewRegistryForTest(1)
	reg.entries["fake"] = newFakeEntry("fake", &fakeAgentTool{result: "ok"})
	tool := newTestCallAgentTool(reg, 3, 100)

	// "你好世" = 3 个字符 / 9 字节：按字节会被误拒，按字符应通过。
	out, err := tool.InvokableRun(context.Background(), `{"agent_name":"fake","task":"你好世"}`)
	if err != nil || out != "ok" {
		t.Fatalf("3 个中文字符不应超限: out=%q err=%v", out, err)
	}

	// "你好世界" = 4 个字符 / 12 字节：超限，返回可纠正工具结果并给出字符数。
	out, err = tool.InvokableRun(context.Background(), `{"agent_name":"fake","task":"你好世界"}`)
	if err != nil {
		t.Fatalf("超限应是工具结果: %v", err)
	}
	for _, want := range []string{"4 字符", "3 字符", "上限"} {
		if !strings.Contains(out, want) {
			t.Errorf("result missing %q: %q", want, out)
		}
	}
}

func TestCallAgentTool_TruncatesByCharacters(t *testing.T) {
	reg := NewRegistryForTest(1)
	reg.entries["fake"] = newFakeEntry("fake", &fakeAgentTool{result: "你好世界"})
	tool := newTestCallAgentTool(reg, 100, 3)

	out, err := tool.InvokableRun(context.Background(), `{"agent_name":"fake","task":"t"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(out) {
		t.Fatalf("truncated output must be valid UTF-8: %q", out)
	}
	if !strings.Contains(out, "你好世") || strings.Contains(out, "你好世界") {
		t.Errorf("must keep exactly the first 3 characters: %q", out)
	}
	for _, want := range []string{"4 字符", "3 字符"} {
		if !strings.Contains(out, want) {
			t.Errorf("warning should count characters: %q", out)
		}
	}
}

// TestCallAgentTool_InfoEnumAgentNames 验证 agent_name 参数带注册名枚举，
// 引导模型只能从已注册名称中选择。
func TestCallAgentTool_InfoEnumAgentNames(t *testing.T) {
	reg := NewRegistryForTest(1)
	reg.SetEntryForTest("weather", &SubAgentEntry{Name: "weather"})
	tl := newTestCallAgentTool(reg, 100, 100)
	info, err := tl.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	js, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := js.Properties.Get("agent_name")
	if !ok || len(p.Enum) != 1 || p.Enum[0] != "weather" {
		t.Fatalf("agent_name enum = %+v, want [weather]", p)
	}
}

// TestCallAgentTool_UnknownAgentLogsNames 验证未注册名称会写排障日志：
// 记录请求名、可用名单与 call_agent 来源，便于定位模型编造名称的问题。
func TestCallAgentTool_UnknownAgentLogsNames(t *testing.T) {
	logDir := t.TempDir()
	log := newExecutorFileLogger(t, logDir)
	reg := NewRegistryForTest(1)
	reg.SetEntryForTest("weather", &SubAgentEntry{Name: "weather"})
	tl := newTestCallAgentTool(reg, 100, 100)
	tl.log = log
	if _, err := tl.InvokableRun(context.Background(), `{"agent_name":"translator","task":"t"}`); err != nil {
		t.Fatal(err)
	}
	lines := readExecutorLogLines(t, logDir)
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"translator", "weather", "call_agent", "chat_p", "sess_x"} {
		if !strings.Contains(joined, want) {
			t.Errorf("log missing %q: %s", want, joined)
		}
	}
}

// TestCallAgentTool_TruncationNoOpAtRuneBoundary 验证字节数超限但字符数未超限时不截断：
// "你好" 6 字节 > 3，但只有 2 个字符；截断按字符计量，应原样返回且不出现警告横幅。
func TestCallAgentTool_TruncationNoOpAtRuneBoundary(t *testing.T) {
	reg := NewRegistryForTest(1)
	reg.entries["fake"] = newFakeEntry("fake", &fakeAgentTool{result: "你好"})
	tool := newTestCallAgentTool(reg, 100, 3)

	out, err := tool.InvokableRun(context.Background(), `{"agent_name":"fake","task":"t"}`)
	if err != nil {
		t.Fatal(err)
	}
	if out != "你好" {
		t.Errorf("2 个字符未超 3 字符上限，应原样返回，实际: %q", out)
	}
	if strings.Contains(out, "⚠️") {
		t.Errorf("未发生截断时不应出现警告横幅: %q", out)
	}
}

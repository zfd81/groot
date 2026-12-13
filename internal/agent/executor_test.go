package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/db"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/memory"
	"github.com/zfd81/groot/internal/repo"
	"github.com/zfd81/groot/internal/repo/memorydb"
	"github.com/zfd81/groot/internal/repo/settingdb"
	"github.com/zfd81/groot/internal/setting"
)

// newExecutorFileLogger 创建写入 dir 的 JSON 文件 logger，
// 便于测试读回真实日志行断言字段。
func newExecutorFileLogger(t *testing.T, dir string) *logger.Logger {
	t.Helper()
	return logger.New(config.LoggingConfig{
		Level:  "info",
		Format: "json",
		Output: []string{"file"},
		File: config.LogFileConfig{
			Directory:       dir,
			FilenamePattern: "test-{date}.log",
		},
	})
}

// readExecutorLogLines 读取 dir 下唯一日志文件的非空行。
// 用 glob 匹配而非自行推算日期，避免跨午夜时文件名不一致。
func readExecutorLogLines(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "test-*.log"))
	if err != nil {
		t.Fatalf("查找日志文件失败: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("期望 1 个日志文件，实际 %d 个: %v", len(matches), matches)
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatalf("读取日志文件失败: %v", err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// newRealMemoryManager 基于 t.TempDir() 下的真实 sqlite 仓储构造 memory.Manager。
func newRealMemoryManager(t *testing.T) *memory.Manager {
	t.Helper()
	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { sqlxDB.Close() })
	return memory.NewManager(logger.NewNop(), memorydb.New(sqlxDB, dialect))
}

// execSessionID 是执行器测试使用的会话。
const execSessionID = "sess-exec"

// executorFixture 在 agentFixture 的注册表与假模型之上接一个真实的执行器与会话库。
type executorFixture struct {
	*agentFixture
	mem  *memory.Manager
	exec *Executor
}

// newExecutorFixture 建注册表、会话库与执行器，并创建会话 execSessionID。
// 运行时配置取代码默认值（委派深度 3、超时 5 分钟）。
func newExecutorFixture(t *testing.T, maxConc int, defs map[string]string) *executorFixture {
	t.Helper()
	fx := newAgentFixture(t, maxConc, defs)
	mem := newRealMemoryManager(t)
	if err := mem.CreateSession(execSessionID, "", "", ""); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	return &executorFixture{
		agentFixture: fx,
		mem:          mem,
		exec:         NewExecutor(mem, fx.reg, NewRuntimeState(), setting.New(config.Bootstrap{}, nil), logger.NewNop()),
	}
}

// newTask 返回一条最小任务。
func newTask(chatID, agentName string) *Task {
	return &Task{ID: chatID, Instruction: "问题 " + chatID, AgentName: agentName, StartTime: time.Now()}
}

// run 执行任务并返回记录到的事件；10 秒内未结束即失败。
func (fx *executorFixture) run(t *testing.T, task *Task) *recordingWriter {
	t.Helper()
	w := &recordingWriter{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fx.exec.Execute(context.Background(), execSessionID, task, w)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Execute did not return within 10s")
	}
	return w
}

// record 读回一条已落库的记录。
func (fx *executorFixture) record(t *testing.T, chatID string) *memory.ChatRecord {
	t.Helper()
	rec, err := fx.mem.GetChatRecord(execSessionID, chatID)
	if err != nil {
		t.Fatalf("GetChatRecord(%s): %v", chatID, err)
	}
	return rec
}

// executions 读回一次请求的整棵委派树。
func (fx *executorFixture) executions(t *testing.T, rootChatID string) []*memory.ChatRecord {
	t.Helper()
	recs, _, err := fx.mem.ListExecutions(execSessionID, rootChatID)
	if err != nil {
		t.Fatalf("ListExecutions(%s): %v", rootChatID, err)
	}
	return recs
}

// populatedFields 返回记录中取值非零的字段名。agent_name 是两类执行者唯一应有的差别；
// 耗时取决于实际执行时长，可能为 0，不参与比较。
func populatedFields(rec *memory.ChatRecord) map[string]bool {
	out := make(map[string]bool)
	v := reflect.ValueOf(*rec)
	for i := 0; i < v.NumField(); i++ {
		name := v.Type().Field(i).Name
		if name == "AgentName" || name == "Duration" || name == "DurationMs" {
			continue
		}
		if !v.Field(i).IsZero() {
			out[name] = true
		}
	}
	return out
}

func TestExecutor_GrootAndOtherAgentSamePath(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "groot 的提示词"),
		"a":           agentMD("a 的用途", "m-a", "agents: []", "a 的提示词"),
	})
	fx.setModel("m-groot", answerModel("回答"))
	fx.setModel("m-a", answerModel("回答"))

	grootTask, aTask := newTask("chat-groot", ""), newTask("chat-a", "a")
	grootEvents := fx.run(t, grootTask)
	aEvents := fx.run(t, aTask)

	grootRec, aRec := fx.record(t, "chat-groot"), fx.record(t, "chat-a")
	if grootRec.AgentName != "" || aRec.AgentName != "a" {
		t.Errorf("agent_name = %q / %q, want empty / a", grootRec.AgentName, aRec.AgentName)
	}
	if got, want := populatedFields(aRec), populatedFields(grootRec); !reflect.DeepEqual(got, want) {
		t.Errorf("populated fields differ:\n a:     %v\n groot: %v", got, want)
	}
	for _, rec := range []*memory.ChatRecord{grootRec, aRec} {
		if rec.Status != "completed" || rec.Result != "回答" || rec.Error != nil {
			t.Errorf("%s status/result/error = %q/%q/%+v, want completed/回答/nil", rec.ChatID, rec.Status, rec.Result, rec.Error)
		}
		if rec.RootChatID != rec.ChatID || rec.ParentChatID != "" {
			t.Errorf("%s root/parent = %q/%q, want own chat_id and empty", rec.ChatID, rec.RootChatID, rec.ParentChatID)
		}
		if rec.PromptTokens != 10 || rec.CompletionTokens != 5 || rec.TotalTokens != 15 {
			t.Errorf("%s tokens = %d/%d/%d, want 10/5/15", rec.ChatID, rec.PromptTokens, rec.CompletionTokens, rec.TotalTokens)
		}
	}
	if grootRec.Model != "m-groot-real" || aRec.Model != "m-a-real" {
		t.Errorf("model = %q / %q, want m-groot-real / m-a-real", grootRec.Model, aRec.Model)
	}
	if grootRec.Round != 1 || aRec.Round != 2 {
		t.Errorf("round = %d / %d, want 1 / 2", grootRec.Round, aRec.Round)
	}

	// 两者作为顶层执行者写出的事件形状相同：来源都是零值
	if got, want := aEvents.kinds(), grootEvents.kinds(); !reflect.DeepEqual(got, want) {
		t.Errorf("event kinds differ: a %q, groot %q", got, want)
	}
	for _, ev := range append(grootEvents.all(), aEvents.all()...) {
		if ev.src != (EventSource{}) {
			t.Errorf("top-level event %s carries source %+v, want zero", ev.kind, ev.src)
		}
	}
	for _, task := range []*Task{grootTask, aTask} {
		if task.Status != StatusCompleted || task.Result != "回答" || task.Error != nil {
			t.Errorf("task %s = %q/%q/%+v, want completed/回答/nil", task.ID, task.Status, task.Result, task.Error)
		}
	}
}

func TestExecutor_UnknownAgentPersistsAgentUnavailable(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{"a": simpleAgentMD("a")})

	const name = "nope"
	task := newTask("chat-"+name, name)
	w := fx.run(t, task)

	if got := w.kinds(); !reflect.DeepEqual(got, []string{"error", "done"}) {
		t.Errorf("events = %q, want error then done", got)
	}
	rec := fx.record(t, task.ID)
	if rec.Status != "failed" || rec.Error == nil || rec.Error.Code != "agent_unavailable" {
		t.Fatalf("record status/error = %q/%+v, want failed with agent_unavailable", rec.Status, rec.Error)
	}
	if rec.AgentName != name || rec.ParentChatID != "" || rec.RootChatID != task.ID || rec.Instruction != task.Instruction {
		t.Errorf("record = %+v, want a top-level record for %q", rec, name)
	}
	if task.Status != StatusFailed || task.Error == nil || task.Error.Code != "agent_unavailable" {
		t.Errorf("task status/error = %q/%+v, want failed with agent_unavailable", task.Status, task.Error)
	}
	if got := fx.requestedModels(); len(got) != 0 {
		t.Errorf("a model was resolved for an unavailable agent: %q", got)
	}
}

// 启动后改写 agent.md：顶层执行与被委派执行都仍按启动时加载的定义运行
// （提示词、模型、可委派名单与委派清单中的 description）。
func TestExecutor_DefinitionEditedAfterStartupIsNotPickedUp(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a]", "启动时的 groot 提示词"),
		"a":           agentMD("启动时的 a", "m-a", "agents: []", "启动时的 a 提示词"),
		"b":           agentMD("启动时的 b", "m-b", "agents: []", "启动时的 b 提示词"),
	})
	grootModel := delegateOnceModel("a", "task a", "answer groot")
	aModel := answerModel("answer a")
	fx.setModel("m-groot", grootModel)
	fx.setModel("m-a", aModel)
	fx.setModel("m-groot2", answerModel("改写后的模型不应被使用"))
	fx.setModel("m-a2", answerModel("改写后的模型不应被使用"))

	writeAgentDef(t, fx.dir, MainAgentName, agentMD("", "m-groot2", "agents: [b]", "改写后的 groot 提示词"))
	writeAgentDef(t, fx.dir, "a", agentMD("改写后的 a", "m-a2", "agents: [b]", "改写后的 a 提示词"))

	task := newTask("chat-1", "")
	fx.run(t, task)

	if task.Status != StatusCompleted || task.Result != "answer groot" || task.ResolvedModel != "m-groot-real" {
		t.Fatalf("task = %q/%q/%q (error %+v), want completed/answer groot/m-groot-real",
			task.Status, task.Result, task.ResolvedModel, task.Error)
	}
	if got := fx.requestedModels(); !reflect.DeepEqual(got, []string{"m-groot", "m-a"}) {
		t.Errorf("requested models = %q, want [m-groot m-a]", got)
	}
	sys := systemPrompt(t, grootModel.Inputs()[0])
	if !strings.HasPrefix(sys, "启动时的 groot 提示词") || !strings.Contains(sys, "- a: 启动时的 a") || strings.Contains(sys, "- b:") {
		t.Errorf("groot system prompt = %q, want the startup body with delegate a only", sys)
	}
	info := findTool(grootModel.ToolInfos()[0], "call_agent")
	if info == nil {
		t.Fatal("call_agent is not mounted for groot")
	}
	if got := agentNameEnum(t, info); !reflect.DeepEqual(got, []string{"a"}) {
		t.Errorf("agent_name enum = %q, want [a]", got)
	}
	if sys := systemPrompt(t, aModel.Inputs()[0]); !strings.HasPrefix(sys, "启动时的 a 提示词") || strings.Contains(sys, "# Agent 委派") {
		t.Errorf("a system prompt = %q, want the startup body without a delegation section", sys)
	}
	if findTool(aModel.ToolInfos()[0], "call_agent") != nil {
		t.Error("call_agent is mounted for a, whose startup definition has agents: []")
	}
}

// 启动后删除 agent.md 或整个 Agent 目录：该 Agent 仍可作为顶层执行者，也仍可被委派。
func TestExecutor_AgentRemovedAfterStartupStillExecutes(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a, b]", "groot 的提示词"),
		"a":           agentMD("a 的用途", "m-a", "agents: []", "a 的提示词"),
		"b":           agentMD("b 的用途", "m-b", "agents: []", "b 的提示词"),
	})
	aModel, bModel := answerModel("answer a"), answerModel("answer b")
	fx.setModel("m-a", aModel)
	fx.setModel("m-b", bModel)
	fx.setModel("m-groot", newScriptedModel(func(call int, _ []*schema.Message) *schema.Message {
		switch call {
		case 0:
			return delegateCall("call-a", "a", "task a")
		case 1:
			return delegateCall("call-b", "b", "task b")
		}
		return textMsg("answer groot")
	}))

	if err := os.Remove(filepath.Join(fx.dir, "a", "agent.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(fx.dir, "b")); err != nil {
		t.Fatal(err)
	}

	for chatID, name := range map[string]string{"chat-a": "a", "chat-b": "b"} {
		task := newTask(chatID, name)
		fx.run(t, task)
		rec := fx.record(t, chatID)
		if rec.Status != "completed" || rec.Result != "answer "+name || rec.Error != nil || rec.Model != "m-"+name+"-real" {
			t.Errorf("%s status/result/error/model = %q/%q/%+v/%q, want completed/answer %s/nil/m-%s-real",
				chatID, rec.Status, rec.Result, rec.Error, rec.Model, name, name)
		}
	}
	for name, m := range map[string]*scriptedModel{"a": aModel, "b": bModel} {
		if len(m.Inputs()) == 0 {
			t.Fatalf("model of %s was never called", name)
		}
		if sys := systemPrompt(t, m.Inputs()[0]); !strings.HasPrefix(sys, name+" 的提示词") {
			t.Errorf("%s system prompt = %q, want the loaded body", name, sys)
		}
	}

	task := newTask("chat-groot", "")
	fx.run(t, task)
	if task.Status != StatusCompleted || task.Result != "answer groot" {
		t.Fatalf("task = %q/%q (error %+v), want completed/answer groot", task.Status, task.Result, task.Error)
	}
	recs := fx.executions(t, "chat-groot")
	if len(recs) != 3 {
		t.Fatalf("%d records, want groot plus delegated a and b", len(recs))
	}
	for _, rec := range recs {
		if rec.Status != "completed" || rec.Error != nil {
			t.Errorf("%s (%q) status/error = %q/%+v, want completed/nil", rec.ChatID, rec.AgentName, rec.Status, rec.Error)
		}
	}
}

// 模型不存在等装配错误经终止判定归为 agent_unavailable，用户文案不暴露内部错误。
func TestExecutor_BuildFailurePersistsAgentUnavailable(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-missing", "agents: []", "groot"),
	})

	task := newTask("chat-1", "")
	w := fx.run(t, task)

	if got := w.kinds(); !reflect.DeepEqual(got, []string{"error", "done"}) {
		t.Errorf("events = %q, want error then done", got)
	}
	rec := fx.record(t, "chat-1")
	if rec.Status != "failed" || rec.Error == nil || rec.Error.Code != CodeAgentUnavailable {
		t.Fatalf("record status/error = %q/%+v, want failed with %q", rec.Status, rec.Error, CodeAgentUnavailable)
	}
	if rec.Error.Message != msgAgentUnavailable {
		t.Errorf("error message = %q, want %q", rec.Error.Message, msgAgentUnavailable)
	}
	if strings.Contains(rec.Error.Message, "m-missing") || strings.Contains(rec.Error.Message, "模型配置不可用") {
		t.Errorf("error message = %q, leaks internal details", rec.Error.Message)
	}
	if task.Status != StatusFailed || task.Error == nil || task.Error.Code != CodeAgentUnavailable {
		t.Errorf("task status/error = %q/%+v, want failed with %q", task.Status, task.Error, CodeAgentUnavailable)
	}
	if task.Error.Message != msgAgentUnavailable {
		t.Errorf("task error message = %q, want %q", task.Error.Message, msgAgentUnavailable)
	}
	if errs := w.ofKind("error"); len(errs) != 1 || errs[0].code != CodeAgentUnavailable || errs[0].content != msgAgentUnavailable {
		t.Errorf("error events = %+v, want exactly one with code %q and message %q", errs, CodeAgentUnavailable, msgAgentUnavailable)
	}
}

// 运行中出错：error 事件与 [DONE] 各写一次，记录为 failed。
func TestExecutor_RunFailurePersistsExecutionError(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "groot"),
	})
	fx.setModel("m-groot", failingModel{err: errors.New("boom")})

	task := newTask("chat-1", "")
	w := fx.run(t, task)

	if got := w.kinds(); !reflect.DeepEqual(got, []string{"error", "done"}) {
		t.Errorf("events = %q, want error then done", got)
	}
	if msg := w.ofKind("error")[0].content; msg != msgExecution {
		t.Errorf("error event = %q, want %q", msg, msgExecution)
	}
	rec := fx.record(t, "chat-1")
	if rec.Status != "failed" || rec.Error == nil || rec.Error.Code != "execution_error" || rec.Result != "" {
		t.Errorf("record status/error/result = %q/%+v/%q, want failed with execution_error and no result", rec.Status, rec.Error, rec.Result)
	}
	if rec.Model != "m-groot-real" {
		t.Errorf("record model = %q, want m-groot-real", rec.Model)
	}
	if task.Status != StatusFailed || task.Result != "" {
		t.Errorf("task status/result = %q/%q, want failed and empty", task.Status, task.Result)
	}
}

func TestExecutor_PersistsTreeWithRootChatID(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a]", "groot"),
		"a":           agentMD("a 的用途", "m-a", "agents: [b]", "a"),
		"b":           agentMD("b 的用途", "m-b", "agents: []", "b"),
	})
	fx.setModel("m-groot", newScriptedModel(func(_ int, input []*schema.Message) *schema.Message {
		if input[len(input)-1].Role == schema.Tool {
			return textMsg("answer groot")
		}
		return delegateCall("call-a", "a", "task a")
	}))
	fx.setModel("m-a", newScriptedModel(func(_ int, input []*schema.Message) *schema.Message {
		if input[len(input)-1].Role == schema.Tool {
			return textMsg("answer a")
		}
		return delegateCall("call-b", "b", "task b")
	}))
	fx.setModel("m-b", answerModel("answer b"))

	for round, chatID := range []string{"chat-1", "chat-2"} {
		task := newTask(chatID, "")
		task.Caller = "tester"
		fx.run(t, task)

		recs := fx.executions(t, chatID)
		if len(recs) != 3 {
			t.Fatalf("%s: %d records, want 3", chatID, len(recs))
		}
		byName := map[string]*memory.ChatRecord{}
		for _, rec := range recs {
			byName[rec.AgentName] = rec
			if rec.RootChatID != chatID {
				t.Errorf("%s: %s root_chat_id = %q, want %q", chatID, rec.ChatID, rec.RootChatID, chatID)
			}
			if rec.Round != round+1 {
				t.Errorf("%s: %s round = %d, want %d", chatID, rec.ChatID, rec.Round, round+1)
			}
			if rec.Status != "completed" {
				t.Errorf("%s: %s status = %q, want completed", chatID, rec.ChatID, rec.Status)
			}
		}
		root, a, b := byName[""], byName["a"], byName["b"]
		if root == nil || a == nil || b == nil {
			t.Fatalf("%s: records = %+v, want groot (empty agent_name), a and b", chatID, recs)
		}
		if root.ChatID != chatID || root.ParentChatID != "" || a.ParentChatID != chatID || b.ParentChatID != a.ChatID {
			t.Errorf("%s: parent links root=%q a=%q b=%q", chatID, root.ParentChatID, a.ParentChatID, b.ParentChatID)
		}
		if root.Result != "answer groot" || a.Result != "answer a" || b.Result != "answer b" {
			t.Errorf("%s: results = %q / %q / %q", chatID, root.Result, a.Result, b.Result)
		}
		if a.Instruction != "task a" || b.Instruction != "task b" {
			t.Errorf("%s: instructions = %q / %q", chatID, a.Instruction, b.Instruction)
		}
		if root.Caller != "tester" || a.Caller != "" || b.Caller != "" {
			t.Errorf("%s: caller root=%q a=%q b=%q, want only the root to carry it", chatID, root.Caller, a.Caller, b.Caller)
		}
		if len(root.Steps) != 1 || root.Steps[0].StepID != "call-a" || len(a.Steps) != 1 || a.Steps[0].StepID != "call-b" || len(b.Steps) != 0 {
			t.Errorf("%s: steps root=%+v a=%+v b=%+v", chatID, root.Steps, a.Steps, b.Steps)
		}
		if got := fx.mem.GetRoundCount(execSessionID); got != round+1 {
			t.Errorf("%s: session round = %d, want %d", chatID, got, round+1)
		}
	}
}

func TestExecutor_HistoryContainsOnlyTopLevel(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a]", "groot"),
		"a":           agentMD("a 的用途", "m-a", "agents: [b]", "a"),
		"b":           agentMD("b 的用途", "m-b", "agents: []", "b"),
	})
	fx.setModel("m-groot", delegateOnceModel("a", "task a", "顶层回答"))
	fx.setModel("m-a", delegateOnceModel("b", "task b", "a 的输出"))
	fx.setModel("m-b", answerModel("b 的输出"))

	task := newTask("chat-1", "")
	w := fx.run(t, task)

	msgs, err := fx.mem.GetContextMessagesWithTokenLimit(execSessionID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatalf("%d context messages, want 1: %+v", len(msgs), msgs)
	}
	if msgs[0].ChatID != "chat-1" || msgs[0].Instruction != task.Instruction || msgs[0].Result != "顶层回答" {
		t.Errorf("context message = %+v, want the top-level question and answer", msgs[0])
	}
	if task.Result != "顶层回答" {
		t.Errorf("task.Result = %q, want %q", task.Result, "顶层回答")
	}

	// 被委派执行的正文只出现在带来源的事件里
	for _, ev := range w.ofKind("message") {
		if top := ev.src == (EventSource{}); top != (ev.content == "顶层回答") {
			t.Errorf("message %q came from %+v", ev.content, ev.src)
		}
	}
}

func TestExecutor_TopLevelModelPriority(t *testing.T) {
	cases := []struct {
		name         string
		agentModel   string // agent.md 的 model
		requestModel string
		want         string
	}{
		{"请求模型优先", "m-def", "m-req", "m-req"},
		{"定义模型其次", "m-def", "", "m-def"},
		{"都没有取默认", "", "", "default-chat"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newExecutorFixture(t, 0, map[string]string{
				MainAgentName: agentMD("", tc.agentModel, "agents: []", "groot"),
			})
			fx.reg.SetModelResolverForTest(func(_ context.Context, name string, _ time.Duration) (model.BaseChatModel, string, error) {
				if name == "" {
					name = "default-chat"
				}
				return answerModel("ok"), name, nil
			})

			task := newTask("chat-1", "")
			task.ModelName = tc.requestModel
			w := fx.run(t, task)

			if task.ResolvedModel != tc.want {
				t.Errorf("task.ResolvedModel = %q, want %q", task.ResolvedModel, tc.want)
			}
			if task.ModelName != tc.requestModel {
				t.Errorf("task.ModelName = %q, want it left as requested (%q)", task.ModelName, tc.requestModel)
			}
			if got := w.setModelName(); got != tc.want {
				t.Errorf("events.SetModel got %q, want %q", got, tc.want)
			}
			if got := fx.record(t, "chat-1").Model; got != tc.want {
				t.Errorf("record model = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExecutor_CancelMidDelegationPersistsCancelledNodes(t *testing.T) {
	const capacity = 2
	fx := newExecutorFixture(t, capacity, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a]", "groot"),
		"a":           agentMD("a 的用途", "m-a", "agents: [b]", "a"),
		"b":           agentMD("b 的用途", "m-b", "agents: []", "b"),
	})
	blocking := newBlockingModel()
	fx.setModel("m-groot", delegateOnceModel("a", "task a", "answer groot"))
	fx.setModel("m-a", delegateOnceModel("b", "task b", "answer a"))
	fx.setModel("m-b", blocking)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	task := newTask("chat-1", "")
	w := &recordingWriter{}
	go func() {
		<-blocking.started
		// 等事件循环处理完 a 发起委派的那条消息再取消：此时 groot 与 a 的用量都已入账
		for {
			for _, ev := range w.ofKind("tool_calls") {
				if ev.src.AgentName == "a" {
					cancel()
					return
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fx.exec.Execute(ctx, execSessionID, task, w)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Execute did not return within 10s after cancellation")
	}

	if task.Status != StatusCancelled || task.Error != nil {
		t.Errorf("task status/error = %q/%+v, want cancelled/nil", task.Status, task.Error)
	}
	recs := fx.executions(t, "chat-1")
	if len(recs) != 3 {
		t.Fatalf("%d records, want 3 (groot, a, b)", len(recs))
	}
	for _, rec := range recs {
		if rec.Status != "cancelled" || rec.Error != nil {
			t.Errorf("%s (%q) status/error = %q/%+v, want cancelled/nil", rec.ChatID, rec.AgentName, rec.Status, rec.Error)
		}
	}

	// 已消耗的 token 照常下发：groot 与 a 各完成一次模型调用
	usages := w.ofKind("usage")
	if len(usages) != 1 || usages[0].usage != (TokenUsage{Prompt: 20, Completion: 10, Total: 30}) {
		t.Errorf("usage events = %+v, want one carrying 20/10/30", usages)
	}
	kinds := w.kinds()
	if n := len(kinds); n < 2 || kinds[n-2] != "usage" || kinds[n-1] != "done" {
		t.Errorf("event order ends with %q, want usage then done", kinds)
	}
	if got := len(w.ofKind("error")); got != 0 {
		t.Errorf("%d error events for a cancelled request, want 0", got)
	}
	if got := len(w.ofKind("done")); got != 1 {
		t.Errorf("%d done events, want exactly 1", got)
	}

	// 被委派执行在请求返回后各自收尾，名额随之全部归还
	deadline := time.Now().Add(5 * time.Second)
	for availableSlots(t, fx.reg) != capacity {
		if time.Now().After(deadline) {
			t.Fatalf("available slots = %d, want %d", availableSlots(t, fx.reg), capacity)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestExecutor_DisableToolsMountsNothing(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a]", "groot 的提示词"),
		"a":           simpleAgentMD("a"),
	})
	m := answerModel("ok")
	fx.setModel("m-groot", m)

	task := newTask("chat-1", "")
	task.DisableTools = true
	fx.run(t, task)

	infos := m.ToolInfos()
	if len(infos) != 1 {
		t.Fatalf("model called %d times, want 1", len(infos))
	}
	if len(infos[0]) != 0 {
		t.Errorf("model received %d tools with tools disabled: %+v", len(infos[0]), infos[0])
	}
	if sys := systemPrompt(t, m.Inputs()[0]); sys != "groot 的提示词" {
		t.Errorf("system prompt = %q, want only the definition body", sys)
	}

	// 对照：未禁用时同一 Agent 持有 call_agent
	fx.run(t, newTask("chat-2", ""))
	if findTool(m.ToolInfos()[1], "call_agent") == nil {
		t.Error("call_agent not mounted with tools enabled")
	}
}

func TestExecutor_EmptyRootContentFallback(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "groot"),
	})
	fx.setModel("m-groot", answerModel(""))

	task := newTask("chat-1", "")
	w := fx.run(t, task)

	const want = "任务执行完成，但未获得明确结果"
	if rec := fx.record(t, "chat-1"); rec.Status != "completed" || rec.Result != want {
		t.Errorf("record status/result = %q/%q, want completed/%q", rec.Status, rec.Result, want)
	}
	if task.Status != StatusCompleted || task.Result != want {
		t.Errorf("task status/result = %q/%q, want completed/%q", task.Status, task.Result, want)
	}
	if got := len(w.ofKind("message")); got != 0 {
		t.Errorf("%d message events for an empty answer, want 0", got)
	}
}

// 请求 prompt 追加在定义正文之后，并写入顶层记录。
func TestExecutor_RequestPromptAppendedToSystemPrompt(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "groot 的提示词"),
	})
	m := answerModel("ok")
	fx.setModel("m-groot", m)

	task := newTask("chat-1", "")
	task.Prompt = "请求 prompt"
	fx.run(t, task)

	// 只断言开头：启用工具时其后可能还有装配追加的内容
	if sys := systemPrompt(t, m.Inputs()[0]); !strings.HasPrefix(sys, "groot 的提示词\n\n请求 prompt") {
		t.Errorf("system prompt = %q, want the definition body followed by the request prompt", sys)
	}
	if got := fx.record(t, "chat-1").Prompt; got != "请求 prompt" {
		t.Errorf("record prompt = %q, want the request prompt", got)
	}
}

// 模型收到的消息：服务端历史、调用方历史、本次提问，依次排列。
func TestExecutor_HistoryReachesModelInOrder(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "groot"),
	})
	m := answerModel("ok")
	fx.setModel("m-groot", m)

	task := newTask("chat-1", "")
	task.Instruction = "最后提问"
	task.HistoryMessages = []memory.Message{{Instruction: "旧问题", Result: "旧回答"}}
	task.CallerHistory = []memory.Message{{Instruction: "调用方问题", Result: "调用方回答"}}
	fx.run(t, task)

	var got []string
	for _, msg := range m.Inputs()[0][1:] { // 首条是系统提示词
		got = append(got, string(msg.Role)+":"+msg.Content)
	}
	want := []string{"user:旧问题", "assistant:旧回答", "user:调用方问题", "assistant:调用方回答", "user:最后提问"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("model input = %q, want %q", got, want)
	}
}

// 默认深度 3：groot → a → b → c 合法，c 不再持有 call_agent。
func TestExecutor_DelegationDepthFromRuntimeConfig(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a]", "groot"),
		"a":           agentMD("a 的用途", "m-a", "agents: [b]", "a"),
		"b":           agentMD("b 的用途", "m-b", "agents: [c]", "b"),
		"c":           agentMD("c 的用途", "m-c", "agents: [d]", "c"),
		"d":           simpleAgentMD("d"),
	})
	mc := answerModel("answer c")
	fx.setModel("m-groot", delegateOnceModel("a", "task a", "answer groot"))
	fx.setModel("m-a", delegateOnceModel("b", "task b", "answer a"))
	fx.setModel("m-b", delegateOnceModel("c", "task c", "answer b"))
	fx.setModel("m-c", mc)

	fx.run(t, newTask("chat-1", ""))

	if got := len(fx.executions(t, "chat-1")); got != 4 {
		t.Fatalf("%d records, want 4 (groot, a, b, c)", got)
	}
	if findTool(mc.ToolInfos()[0], "call_agent") != nil {
		t.Error("c (at the default max depth 3) holds call_agent")
	}
}

func TestDelegationLimits(t *testing.T) {
	cases := []struct {
		name        string
		cfg         config.DelegationConfig
		wantDepth   int
		wantTimeout time.Duration
	}{
		{"配置值原样使用", config.DelegationConfig{MaxDepth: 7, ExecTimeout: "90s"}, 7, 90 * time.Second},
		{"零值取默认", config.DelegationConfig{}, 3, 5 * time.Minute},
		{"负的深度与超时取默认", config.DelegationConfig{MaxDepth: -1, ExecTimeout: "-5s"}, 3, 5 * time.Minute},
		{"超时无法解析取默认", config.DelegationConfig{MaxDepth: 1, ExecTimeout: "abc"}, 1, 5 * time.Minute},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			depth, timeout := delegationLimits(tc.cfg)
			if depth != tc.wantDepth || timeout != tc.wantTimeout {
				t.Errorf("delegationLimits(%+v) = %d, %v, want %d, %v", tc.cfg, depth, timeout, tc.wantDepth, tc.wantTimeout)
			}
		})
	}
}

// Execute 的事件参数传 nil 时按 NopEventWriter 处理，任务状态照常回写。
func TestExecutor_NilEventWriterDoesNotPanic(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "groot"),
	})
	fx.setModel("m-groot", answerModel("ok"))

	task := newTask("chat-1", "")
	fx.exec.Execute(context.Background(), execSessionID, task, nil)

	if task.Status != StatusCompleted || task.Result != "ok" {
		t.Errorf("task status/result = %q/%q, want completed/ok", task.Status, task.Result)
	}
}

// Execute 产出的日志都携带 session_id。会话不存在使落库失败，天然触发错误日志。
func TestExecutor_ExecuteLogsCarrySessionID(t *testing.T) {
	logDir := t.TempDir()
	const sessionID = "sess_exec_001"

	fx := newAgentFixture(t, 0, nil)
	e := NewExecutor(newRealMemoryManager(t), fx.reg, nil, setting.New(config.Bootstrap{}, nil), newExecutorFileLogger(t, logDir))

	task := newTask("chat_exec_001", "not-exist-agent")
	e.Execute(context.Background(), sessionID, task, NopEventWriter())

	if task.Status != StatusFailed || task.Error == nil || task.Error.Code != "agent_unavailable" {
		t.Errorf("task status/error = %q/%+v, want failed with agent_unavailable", task.Status, task.Error)
	}

	lines := readExecutorLogLines(t, logDir)
	if len(lines) == 0 || lines[0] == "" {
		t.Fatal("Execute 未产出任何日志，无法验证 session_id 注入")
	}
	want := `"session_id":"` + sessionID + `"`
	for i, line := range lines {
		if !strings.Contains(line, want) {
			t.Errorf("第 %d 行日志缺少 %s: %s", i+1, want, line)
		}
	}
	if joined := strings.Join(lines, "\n"); !strings.Contains(joined, "保存对话记录失败") {
		t.Errorf("期望捕获到「保存对话记录失败」日志，实际: %s", joined)
	}
}

// ctxAwareResolver 让模型解析在 ctx 已结束时返回 ctx 的错误，与真实的模型服务一致。
func ctxAwareResolver(m model.BaseChatModel) ModelResolver {
	return func(ctx context.Context, name string, _ time.Duration) (model.BaseChatModel, string, error) {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		return m, name + "-real", nil
	}
}

// assertCancelledOnce 断言一次被取消的请求：记录为 cancelled，事件流只有一个 done，没有 error。
func assertCancelledOnce(t *testing.T, fx *executorFixture, task *Task, w *recordingWriter) {
	t.Helper()
	if task.Status != StatusCancelled || task.Error != nil {
		t.Errorf("task status/error = %q/%+v, want cancelled/nil", task.Status, task.Error)
	}
	if rec := fx.record(t, task.ID); rec.Status != "cancelled" || rec.Error != nil {
		t.Errorf("record status/error = %q/%+v, want cancelled/nil", rec.Status, rec.Error)
	}
	if got := len(w.ofKind("done")); got != 1 {
		t.Errorf("%d done events (%q), want exactly 1", got, w.kinds())
	}
	if got := len(w.ofKind("error")); got != 0 {
		t.Errorf("%d error events for a cancelled request, want 0", got)
	}
}

// 请求在执行开始前已被取消：装配即失败，事件流仍以唯一的 [DONE] 结束。
func TestExecutor_CancelledBeforeExecuteWritesDoneOnce(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "groot"),
	})
	fx.reg.SetModelResolverForTest(ctxAwareResolver(answerModel("ok")))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	task := newTask("chat-1", "")
	w := &recordingWriter{}
	fx.exec.Execute(ctx, execSessionID, task, w)

	assertCancelledOnce(t, fx, task, w)
	if got := w.kinds(); !reflect.DeepEqual(got, []string{"done"}) {
		t.Errorf("events = %q, want only done", got)
	}
}

// cancelErrorModel 在首次调用时返回 context.Canceled，但请求 ctx 仍然存活：
// 模拟链内出现取消（例如子步骤超时），引擎据此报告 Cancelled。
type cancelErrorModel struct{}

func (m *cancelErrorModel) Generate(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
	return nil, context.Canceled
}

func (m *cancelErrorModel) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, context.Canceled
}

func (m *cancelErrorModel) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

// 引擎报告 Cancelled 而请求 ctx 仍存活：按取消收尾，不落 completed 空结果、不写 error 事件。
// 关闭模型重试让链内的 context.Canceled 原样到达引擎（adk 的重试包装只保留字符串，会丢失错误链）。
func TestExecutor_EngineCancelledPersistsCancelled(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "groot"),
	})
	fx.setModel("m-groot", &cancelErrorModel{})

	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { sqlxDB.Close() })
	settings := setting.New(config.Bootstrap{}, settingdb.New(sqlxDB, dialect))
	rt, err := settings.Runtime(context.Background())
	if err != nil {
		t.Fatalf("读取运行时配置失败: %v", err)
	}
	rt.React.ErrorRetry = 0
	if err := settings.SetRuntime(context.Background(), rt); err != nil {
		t.Fatalf("保存运行时配置失败: %v", err)
	}
	fx.exec = NewExecutor(fx.mem, fx.reg, NewRuntimeState(), settings, logger.NewNop())

	task := newTask("chat-1", "")
	w := fx.run(t, task)

	assertCancelledOnce(t, fx, task, w)
}

// 上层超时与取消同样记为 cancelled。
func TestExecutor_DeadlineExceededIsCancelled(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "groot"),
	})
	fx.reg.SetModelResolverForTest(ctxAwareResolver(answerModel("ok")))

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	task := newTask("chat-1", "")
	w := &recordingWriter{}
	fx.exec.Execute(ctx, execSessionID, task, w)

	assertCancelledOnce(t, fx, task, w)
}

// 执行者不存在且请求已取消：仍以唯一的 [DONE] 结束。
func TestExecutor_UnknownAgentCancelledWritesDoneOnce(t *testing.T) {
	fx := newExecutorFixture(t, 0, nil)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	task := newTask("chat-1", "nope")
	w := &recordingWriter{}
	fx.exec.Execute(ctx, execSessionID, task, w)

	assertCancelledOnce(t, fx, task, w)
}

// cancellingModel 第一次调用发起一次不在可委派范围内的委派（消耗一次 token），
// 第二次调用取消请求并立即返回取消错误：错误事件与 ctx 结束同时就绪。
type cancellingModel struct {
	*scriptedModel
	cancel context.CancelFunc
}

func newCancellingModel(cancel context.CancelFunc) *cancellingModel {
	return &cancellingModel{
		scriptedModel: newScriptedModel(func(int, []*schema.Message) *schema.Message {
			return delegateCall("call-1", "nope", "task")
		}),
		cancel: cancel,
	}
}

func (m *cancellingModel) second(input []*schema.Message) bool {
	return input[len(input)-1].Role == schema.Tool
}

func (m *cancellingModel) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	if m.second(input) {
		go m.cancel()
		return nil, context.Canceled
	}
	return m.scriptedModel.Generate(ctx, input, opts...)
}

func (m *cancellingModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	if m.second(input) {
		go m.cancel()
		return nil, context.Canceled
	}
	return m.scriptedModel.Stream(ctx, input, opts...)
}

func (m *cancellingModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	bound, err := m.scriptedModel.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return &cancellingModel{scriptedModel: bound.(*scriptedModel), cancel: m.cancel}, nil
}

// 取消与模型返回的取消错误几乎同时发生，事件循环先看到哪个取决于调度。
// 不论哪种次序，事件流都以唯一的 [DONE] 结束，已入账的 token 在它之前下发一次。
func TestExecutor_CancelRacingRunErrorWritesUsageAndDoneOnce(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a]", "groot"),
		"a":           agentMD("a 的用途", "m-a", "agents: []", "a"),
	})
	withUsage := 0
	defer func() {
		if withUsage == 0 {
			t.Error("no round recorded any usage: the usage-on-cancel path was not exercised")
		}
	}()
	for i := 0; i < 40; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		fx.setModel("m-groot", newCancellingModel(cancel))

		task := newTask(fmt.Sprintf("chat-%d", i), "")
		w := &recordingWriter{}
		done := make(chan struct{})
		go func() {
			defer close(done)
			fx.exec.Execute(ctx, execSessionID, task, w)
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("round %d: Execute did not return within 10s", i)
		}
		cancel()

		assertCancelledOnce(t, fx, task, w)
		kinds := w.kinds()
		if kinds[len(kinds)-1] != "done" {
			t.Fatalf("round %d: events = %q, want done last", i, kinds)
		}
		// 取消时尚未被事件循环处理的事件不计入用量；已入账的用量必须恰好下发一次，紧挨在 [DONE] 之前
		usages := w.ofKind("usage")
		if total := fx.record(t, task.ID).TotalTokens; total == 0 {
			if len(usages) != 0 {
				t.Fatalf("round %d: usage events = %+v with no tokens recorded", i, usages)
			}
		} else {
			withUsage++
			if len(usages) != 1 || usages[0].usage.Total != total || kinds[len(kinds)-2] != "usage" {
				t.Fatalf("round %d: events = %q, usage = %+v, want one usage of %d right before done", i, kinds, usages, total)
			}
		}
	}
}

// 运行中出错且已消耗 token：error 之后先下发整棵树的用量，再以唯一的 [DONE] 结束。
func TestExecutor_RunFailureAfterUsageWritesUsageBeforeDone(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a]", "groot"),
		"a":           simpleAgentMD("a"),
	})
	// 第一次调用消耗 token 并发起一次被拒绝的委派，第二次调用出错
	fx.setModel("m-groot", &failAfterFirstModel{
		scriptedModel: newScriptedModel(func(int, []*schema.Message) *schema.Message {
			return delegateCall("call-1", "nope", "task")
		}),
		err: errors.New("boom"),
	})

	task := newTask("chat-1", "")
	w := fx.run(t, task)

	if task.Status != StatusFailed || task.Error == nil || task.Error.Code != "execution_error" {
		t.Errorf("task status/error = %q/%+v, want failed with execution_error", task.Status, task.Error)
	}
	kinds := w.kinds()
	n := len(kinds)
	if n < 3 || kinds[n-3] != "error" || kinds[n-2] != "usage" || kinds[n-1] != "done" {
		t.Fatalf("event order ends with %q, want error, usage, done", kinds)
	}
	if got := w.ofKind("usage"); len(got) != 1 || got[0].usage != (TokenUsage{Prompt: 10, Completion: 5, Total: 15}) {
		t.Errorf("usage events = %+v, want one carrying 10/5/15", got)
	}
	if got := len(w.ofKind("done")); got != 1 {
		t.Errorf("%d done events, want exactly 1", got)
	}
	if rec := fx.record(t, "chat-1"); rec.TotalTokens != 15 {
		t.Errorf("record total tokens = %d, want 15", rec.TotalTokens)
	}
}

// failAfterFirstModel 第一次调用按脚本回答，收到工具结果后的调用返回 err。
type failAfterFirstModel struct {
	*scriptedModel
	err error
}

func (m *failAfterFirstModel) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	if input[len(input)-1].Role == schema.Tool {
		return nil, m.err
	}
	return m.scriptedModel.Generate(ctx, input, opts...)
}

func (m *failAfterFirstModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	if input[len(input)-1].Role == schema.Tool {
		return nil, m.err
	}
	return m.scriptedModel.Stream(ctx, input, opts...)
}

func (m *failAfterFirstModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	bound, err := m.scriptedModel.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return &failAfterFirstModel{scriptedModel: bound.(*scriptedModel), err: m.err}, nil
}

// TestExecutor_MissingSkillsDirStillExecutes 验证 Agent 的 skills/ 目录在注册表构建之后
// 被移除时，该 Agent 的执行照常完成，skill 列表为空：目录不存在即没有 skill。
func TestExecutor_MissingSkillsDirStillExecutes(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "groot 的提示词"),
		"a":           agentMD("a 的用途", "m-a", "agents: []", "a 的提示词"),
	})
	fx.setModel("m-groot", answerModel("回答"))
	fx.setModel("m-a", answerModel("回答"))

	for _, name := range []string{MainAgentName, "a"} {
		if err := os.Remove(filepath.Join(fx.dir, name, "skills")); err != nil {
			t.Fatalf("remove %s/skills: %v", name, err)
		}
		matters, err := fx.entry(t, name).SkillBK.List(context.Background())
		if err != nil {
			t.Errorf("%s: SkillBK.List with skills/ absent: error = %v, want nil", name, err)
		}
		if len(matters) != 0 {
			t.Errorf("%s: SkillBK.List returned %d skills, want 0", name, len(matters))
		}
	}

	for chatID, agentName := range map[string]string{"chat-groot": "", "chat-a": "a"} {
		task := newTask(chatID, agentName)
		fx.run(t, task)
		rec := fx.record(t, chatID)
		if rec.Status != "completed" || rec.Result != "回答" || rec.Error != nil {
			t.Errorf("%s status/result/error = %q/%q/%+v, want completed/回答/nil", chatID, rec.Status, rec.Result, rec.Error)
		}
	}
}

// TestExecutor_ZeroStartTimeUsesExecutionStart 任务未设置开始时间时，
// 落库的 started_at 是执行开始的时刻，耗时不失真。
func TestExecutor_ZeroStartTimeUsesExecutionStart(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "groot 的提示词"),
	})
	fx.setModel("m-groot", answerModel("回答"))

	before := time.Now().Truncate(time.Millisecond)
	fx.run(t, &Task{ID: "chat-zero-start", Instruction: "问题"})
	after := time.Now()

	rec := fx.record(t, "chat-zero-start")
	if rec.StartedAt.Before(before) || rec.StartedAt.After(after) {
		t.Errorf("started_at = %v, want between %v and %v", rec.StartedAt, before, after)
	}
	if rec.DurationMs < 0 || rec.DurationMs > 10_000 {
		t.Errorf("duration_ms = %d, want a real duration under 10s", rec.DurationMs)
	}
}

// TestExecutor_ExecuteMarksEveryTerminalStatusExactlyOnce 验证顶层 Execute 的统一退出路径
// 每次调用恰好把已结束计数 +1：正常完成、执行失败、取消与执行者不存在的路径都计入；
// 落库失败不影响计数（已结束表示执行已结束，不要求记录保存成功）。
func TestExecutor_ExecuteMarksEveryTerminalStatusExactlyOnce(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "groot"),
		"bad":         agentMD("bad 的用途", "m-bad", "agents: []", "bad 的提示词"),
	})
	fx.setModel("m-groot", answerModel("ok"))
	fx.setModel("m-bad", failingModel{err: errors.New("boom")})

	rt := fx.exec.runtimeState

	run := func(name string, task *Task, ctx context.Context) {
		t.Helper()
		before := rt.CompletedChatCount()
		w := &recordingWriter{}
		fx.exec.Execute(ctx, execSessionID, task, w)
		if got := rt.CompletedChatCount(); got != before+1 {
			t.Errorf("%s: CompletedChatCount = %d, want %d (exactly one mark per Execute)", name, got, before+1)
		}
	}

	// 正常完成
	run("completed", newTask("chat-completed", ""), context.Background())
	// 执行失败
	run("failed", newTask("chat-failed", "bad"), context.Background())
	// 执行者不存在
	run("unknown-agent", newTask("chat-unknown", "nope"), context.Background())
	// 请求已取消
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	run("cancelled", newTask("chat-cancelled", ""), cancelledCtx)

	// 已知 Agent 执行成功后，记录因会话不存在而保存失败，也恰好计一次。
	// 使用已知 Agent 确保测试到达持久化边界，而不是在 Agent 查找时提前失败。
	fx2 := newAgentFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "groot"),
	})
	fx2.models["m-groot"] = answerModel("ok")
	e2 := NewExecutor(newRealMemoryManager(t), fx2.reg, rt, setting.New(config.Bootstrap{}, nil), logger.NewNop())
	before := rt.CompletedChatCount()
	e2.Execute(context.Background(), "sess_not_exists", newTask("chat-save-fail", ""), NopEventWriter())
	if got := rt.CompletedChatCount(); got != before+1 {
		t.Errorf("save failure: CompletedChatCount = %d, want %d", got, before+1)
	}

	// NewExecutor 传 nil runtime 时也能执行且不 panic
	e3 := NewExecutor(newRealMemoryManager(t), fx2.reg, nil, setting.New(config.Bootstrap{}, nil), logger.NewNop())
	e3.Execute(context.Background(), execSessionID, newTask("chat-nil-rt", "nope"), NopEventWriter())
	if got := rt.CompletedChatCount(); got != before+1 {
		t.Errorf("nil-runtime executor must not touch the shared runtime counter: got %d, want %d", got, before+1)
	}
}

// staticSettingRepo 是只返回给定全局配置项的 SettingRepo，
// 用于在测试中压低运行时参数（例如最大执行步数）。
type staticSettingRepo map[string]string

func (r staticSettingRepo) Get(_ context.Context, scope repo.Scope, scopeID, name string) (*repo.Setting, error) {
	if v, ok := r[name]; ok {
		return &repo.Setting{Scope: scope, ScopeID: scopeID, Name: name, Value: v}, nil
	}
	return nil, repo.ErrNotFound
}

func (r staticSettingRepo) ListByScope(_ context.Context, scope repo.Scope, _ string) ([]*repo.Setting, error) {
	if scope != repo.ScopeGlobal {
		return nil, nil
	}
	names := make([]string, 0, len(r))
	for name := range r {
		names = append(names, name)
	}
	sort.Strings(names)
	items := make([]*repo.Setting, 0, len(names))
	for _, name := range names {
		items = append(items, &repo.Setting{Scope: scope, Name: name, Value: r[name]})
	}
	return items, nil
}

func (r staticSettingRepo) Upsert(context.Context, ...*repo.Setting) error { return nil }

func (r staticSettingRepo) Delete(context.Context, repo.Scope, string, string) error { return nil }

// newExecutorFixtureWithSettings 与 newExecutorFixture 相同，
// 但执行器的运行时配置从给定的静态配置项读取。
func newExecutorFixtureWithSettings(t *testing.T, defs map[string]string, vals map[string]string) *executorFixture {
	t.Helper()
	fx := newAgentFixture(t, 0, defs)
	mem := newRealMemoryManager(t)
	if err := mem.CreateSession(execSessionID, "", "", ""); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	return &executorFixture{
		agentFixture: fx,
		mem:          mem,
		exec: NewExecutor(mem, fx.reg, NewRuntimeState(),
			setting.New(config.Bootstrap{}, staticSettingRepo(vals)), logger.NewNop()),
	}
}

// 最大步数耗尽：失败轮次保留该轮已产出的正文，错误码为 max_iterations_exceeded。
func TestExecutor_MaxIterationsKeepsPartialContent(t *testing.T) {
	fx := newExecutorFixtureWithSettings(t, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: [a]", "groot"),
		"a":           agentMD("a 的用途", "m-a", "agents: []", "a"),
	}, map[string]string{setting.KeyReactMaxIterations: "1"})
	fx.setModel("m-groot", newScriptedModel(func(int, []*schema.Message) *schema.Message {
		msg := toolCallMsg("tc_1", delegationToolName, `{"agent_name":"a","task":"子任务"}`)
		msg.Content = "部分正文"
		return msg
	}))
	fx.setModel("m-a", answerModel("子回答"))

	task := newTask("chat-max-iter", "")
	w := fx.run(t, task)

	if task.Status != StatusFailed || task.Error == nil || task.Error.Code != CodeMaxIterationsExceeded {
		t.Fatalf("task status/error = %q/%+v, want failed with %q", task.Status, task.Error, CodeMaxIterationsExceeded)
	}
	if !strings.Contains(task.Result, "部分正文") {
		t.Errorf("task result = %q, want it to contain the partial content", task.Result)
	}
	rec := fx.record(t, task.ID)
	if rec.Status != "failed" || rec.Error == nil || rec.Error.Code != CodeMaxIterationsExceeded {
		t.Errorf("record status/error = %q/%+v, want failed with %q", rec.Status, rec.Error, CodeMaxIterationsExceeded)
	}
	if !strings.Contains(rec.Result, "部分正文") {
		t.Errorf("record result = %q, want it to contain the partial content", rec.Result)
	}
	errs := w.ofKind("error")
	if len(errs) != 1 || errs[0].code != CodeMaxIterationsExceeded {
		t.Errorf("error events = %+v, want exactly one with code %q", errs, CodeMaxIterationsExceeded)
	}
}

// 模型服务不可用：错误码为 llm_unavailable，失败轮次不写 result。
func TestExecutor_LLMUnavailableLeavesResultEmpty(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "groot"),
	})
	fx.setModel("m-groot", failingModel{err: errors.New("connection refused")})

	task := newTask("chat-llm-down", "")
	w := fx.run(t, task)

	if task.Status != StatusFailed || task.Error == nil || task.Error.Code != CodeLLMUnavailable {
		t.Fatalf("task status/error = %q/%+v, want failed with %q", task.Status, task.Error, CodeLLMUnavailable)
	}
	if task.Result != "" {
		t.Errorf("task result = %q, want empty", task.Result)
	}
	rec := fx.record(t, task.ID)
	if rec.Status != "failed" || rec.Error == nil || rec.Error.Code != CodeLLMUnavailable {
		t.Errorf("record status/error = %q/%+v, want failed with %q", rec.Status, rec.Error, CodeLLMUnavailable)
	}
	if rec.Result != "" {
		t.Errorf("record result = %q, want empty", rec.Result)
	}
	errs := w.ofKind("error")
	if len(errs) != 1 || errs[0].code != CodeLLMUnavailable || errs[0].content != msgLLMUnavailable {
		t.Errorf("error events = %+v, want exactly one with code %q and message %q", errs, CodeLLMUnavailable, msgLLMUnavailable)
	}
}

// error 事件携带的错误码与 task.Error.Code 一致。
func TestExecutor_ErrorEventCarriesCode(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "groot"),
	})
	fx.setModel("m-groot", failingModel{err: errors.New("boom")})

	task := newTask("chat-err-event", "")
	w := fx.run(t, task)

	if task.Error == nil {
		t.Fatal("task error is nil, want a failed task")
	}
	errs := w.ofKind("error")
	if len(errs) != 1 {
		t.Fatalf("%d error events, want 1", len(errs))
	}
	if errs[0].code != task.Error.Code {
		t.Errorf("error event code = %q, task error code = %q, want them equal", errs[0].code, task.Error.Code)
	}
	if errs[0].content != task.Error.Message {
		t.Errorf("error event message = %q, task error message = %q, want them equal", errs[0].content, task.Error.Message)
	}
}

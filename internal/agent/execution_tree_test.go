package agent

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/zfd81/groot/internal/memory"
)

var treeT0 = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

// treeRecordByID 在 root 与 children 中按 chat_id 找记录。
func treeRecordByID(t *testing.T, root *memory.ChatRecord, children []*memory.ChatRecord, chatID string) *memory.ChatRecord {
	t.Helper()
	if root != nil && root.ChatID == chatID {
		return root
	}
	for _, c := range children {
		if c.ChatID == chatID {
			return c
		}
	}
	t.Fatalf("没有 chat_id=%q 的记录", chatID)
	return nil
}

func TestExecutionTree_RecordsParentAndRootLinks(t *testing.T) {
	tree := NewExecutionTree("root", "groot", "顶层指令", treeT0)
	tree.AddChild("root", "root-a", "a", "任务 a", treeT0.Add(1*time.Second))
	tree.AddChild("root-a", "root-a-b", "b", "任务 b", treeT0.Add(2*time.Second))
	tree.SetModel("root-a", "model-a")
	tree.Finish("root-a-b", "b 的结果", "completed", nil, treeT0.Add(3*time.Second))
	tree.Finish("root-a", "a 的结果", "completed", nil, treeT0.Add(4*time.Second))
	tree.Finish("root", "顶层结果", "completed", nil, treeT0.Add(5500*time.Millisecond))

	if got := tree.RootChatID(); got != "root" {
		t.Fatalf("RootChatID() = %q, want %q", got, "root")
	}

	root, children := tree.Records("sess-1", 7, "api", "系统提示词", treeT0.Add(time.Hour))

	if root == nil {
		t.Fatal("root 记录为 nil")
	}
	if len(children) != 2 {
		t.Fatalf("children 数量 = %d, want 2", len(children))
	}
	// children 按登记顺序返回
	if children[0].ChatID != "root-a" || children[1].ChatID != "root-a-b" {
		t.Fatalf("children 顺序 = [%s %s], want [root-a root-a-b]", children[0].ChatID, children[1].ChatID)
	}

	want := []struct {
		chatID, parent, agentName, instruction, result string
	}{
		{"root", "", "", "顶层指令", "顶层结果"},
		{"root-a", "root", "a", "任务 a", "a 的结果"},
		{"root-a-b", "root-a", "b", "任务 b", "b 的结果"},
	}
	for _, w := range want {
		rec := treeRecordByID(t, root, children, w.chatID)
		if rec.ParentChatID != w.parent {
			t.Errorf("%s: ParentChatID = %q, want %q", w.chatID, rec.ParentChatID, w.parent)
		}
		if rec.RootChatID != "root" {
			t.Errorf("%s: RootChatID = %q, want %q", w.chatID, rec.RootChatID, "root")
		}
		if rec.Round != 7 {
			t.Errorf("%s: Round = %d, want 7", w.chatID, rec.Round)
		}
		if rec.SessionID != "sess-1" {
			t.Errorf("%s: SessionID = %q, want %q", w.chatID, rec.SessionID, "sess-1")
		}
		if rec.AgentName != w.agentName {
			t.Errorf("%s: AgentName = %q, want %q", w.chatID, rec.AgentName, w.agentName)
		}
		if rec.Instruction != w.instruction {
			t.Errorf("%s: Instruction = %q, want %q", w.chatID, rec.Instruction, w.instruction)
		}
		if rec.Result != w.result {
			t.Errorf("%s: Result = %q, want %q", w.chatID, rec.Result, w.result)
		}
		if rec.Status != "completed" {
			t.Errorf("%s: Status = %q, want completed", w.chatID, rec.Status)
		}
		if rec.Error != nil {
			t.Errorf("%s: Error = %+v, want nil", w.chatID, rec.Error)
		}
	}

	// Caller、Prompt 只写在根记录上
	if root.Caller != "api" || root.Prompt != "系统提示词" {
		t.Errorf("root Caller/Prompt = %q/%q, want api/系统提示词", root.Caller, root.Prompt)
	}
	for _, c := range children {
		if c.Caller != "" || c.Prompt != "" {
			t.Errorf("%s: Caller/Prompt = %q/%q, want 空", c.ChatID, c.Caller, c.Prompt)
		}
	}

	// 起止时间与耗时
	if !root.StartedAt.Equal(treeT0) {
		t.Errorf("root StartedAt = %v, want %v", root.StartedAt, treeT0)
	}
	wantEnd := treeT0.Add(5500 * time.Millisecond)
	if !root.EndedAt.Equal(wantEnd) || !root.Timestamp.Equal(wantEnd) {
		t.Errorf("root EndedAt/Timestamp = %v/%v, want %v", root.EndedAt, root.Timestamp, wantEnd)
	}
	if root.DurationMs != 5500 || root.Duration != 5 {
		t.Errorf("root DurationMs/Duration = %d/%d, want 5500/5", root.DurationMs, root.Duration)
	}
	a := children[0]
	if !a.StartedAt.Equal(treeT0.Add(1*time.Second)) || a.DurationMs != 3000 || a.Duration != 3 {
		t.Errorf("root-a StartedAt/DurationMs/Duration = %v/%d/%d, want +1s/3000/3", a.StartedAt, a.DurationMs, a.Duration)
	}
	if a.Model != "model-a" {
		t.Errorf("root-a Model = %q, want model-a", a.Model)
	}
}

func TestExecutionTree_RootAgentNameEmptyForGroot(t *testing.T) {
	tree := NewExecutionTree("root", MainAgentName, "hi", treeT0)
	tree.Finish("root", "ok", "completed", nil, treeT0.Add(time.Second))

	root, _ := tree.Records("s", 1, "", "", treeT0.Add(time.Minute))
	if root.AgentName != "" {
		t.Errorf("AgentName = %q, want 空字符串", root.AgentName)
	}
	// Info 返回执行者的真实名字
	info, ok := tree.Info("root")
	if !ok || info.AgentName != "groot" {
		t.Errorf("Info(root) = %+v, %v, want AgentName=groot", info, ok)
	}
}

func TestExecutionTree_RootAgentNameKeptForOtherAgent(t *testing.T) {
	tree := NewExecutionTree("root", "coder", "hi", treeT0)
	tree.Finish("root", "ok", "completed", nil, treeT0.Add(time.Second))

	root, _ := tree.Records("s", 1, "", "", treeT0.Add(time.Minute))
	if root.AgentName != "coder" {
		t.Errorf("AgentName = %q, want coder", root.AgentName)
	}
}

func TestExecutionTree_UnfinishedNodesBecomeCancelled(t *testing.T) {
	tree := NewExecutionTree("root", "groot", "hi", treeT0)
	tree.AddChild("root", "root-a", "a", "任务 a", treeT0.Add(time.Second))
	tree.Finish("root", "", "failed", &TaskError{Code: "execution_error", Message: "boom"}, treeT0.Add(2*time.Second))

	now := treeT0.Add(10 * time.Second)
	root, children := tree.Records("s", 1, "", "", now)

	if root.Status != "failed" {
		t.Errorf("root Status = %q, want failed", root.Status)
	}
	if len(children) != 1 {
		t.Fatalf("children 数量 = %d, want 1", len(children))
	}
	c := children[0]
	if c.Status != "cancelled" {
		t.Errorf("Status = %q, want cancelled", c.Status)
	}
	if c.Error != nil {
		t.Errorf("Error = %+v, want nil", c.Error)
	}
	if !c.EndedAt.Equal(now) || !c.Timestamp.Equal(now) {
		t.Errorf("EndedAt/Timestamp = %v/%v, want %v", c.EndedAt, c.Timestamp, now)
	}
	if c.DurationMs != 9000 || c.Duration != 9 {
		t.Errorf("DurationMs/Duration = %d/%d, want 9000/9", c.DurationMs, c.Duration)
	}
}

func TestExecutionTree_FailedDefaultsToExecutionError(t *testing.T) {
	tree := NewExecutionTree("root", "groot", "hi", treeT0)
	tree.AddChild("root", "c-nil", "a", "t", treeT0)
	tree.AddChild("root", "c-empty", "a", "t", treeT0)
	tree.AddChild("root", "c-coded", "a", "t", treeT0)
	end := treeT0.Add(time.Second)
	tree.Finish("c-nil", "", "failed", nil, end)
	tree.Finish("c-empty", "", "failed", &TaskError{Message: "模型不可用"}, end)
	tree.Finish("c-coded", "", "failed", &TaskError{Code: "agent_unavailable", Message: "没有这个 Agent"}, end)
	tree.Finish("root", "ok", "completed", nil, end)

	root, children := tree.Records("s", 1, "", "", end)

	want := map[string]memory.Error{
		"c-nil":   {Code: "execution_error", Message: ""},
		"c-empty": {Code: "execution_error", Message: "模型不可用"},
		"c-coded": {Code: "agent_unavailable", Message: "没有这个 Agent"},
	}
	for chatID, w := range want {
		rec := treeRecordByID(t, root, children, chatID)
		if rec.Status != "failed" {
			t.Errorf("%s: Status = %q, want failed", chatID, rec.Status)
		}
		if rec.Error == nil {
			t.Errorf("%s: Error = nil, want %+v", chatID, w)
			continue
		}
		if *rec.Error != w {
			t.Errorf("%s: Error = %+v, want %+v", chatID, *rec.Error, w)
		}
	}
}

func TestExecutionTree_UsagePerNodeAndTotal(t *testing.T) {
	tree := NewExecutionTree("root", "groot", "hi", treeT0)
	tree.AddChild("root", "a-1", "a", "t1", treeT0)
	tree.AddChild("root", "a-2", "a", "t2", treeT0)

	tree.AddUsage("root", 100, 10)
	tree.AddUsage("a-1", 20, 2)
	tree.AddUsage("a-1", 30, 3)
	tree.AddUsage("a-2", 7, 1)

	end := treeT0.Add(time.Second)
	tree.Finish("a-1", "", "completed", nil, end)
	tree.Finish("a-2", "", "completed", nil, end)
	tree.Finish("root", "", "completed", nil, end)
	// Finish 之后到达的用量仍然计入
	tree.AddUsage("a-2", 1, 1)

	if got, want := tree.TotalUsage(), (TokenUsage{Prompt: 158, Completion: 17, Total: 175}); got != want {
		t.Errorf("TotalUsage() = %+v, want %+v", got, want)
	}

	root, children := tree.Records("s", 1, "", "", end)
	want := map[string][3]int{
		"root": {100, 10, 110},
		"a-1":  {50, 5, 55},
		"a-2":  {8, 2, 10},
	}
	for chatID, w := range want {
		rec := treeRecordByID(t, root, children, chatID)
		got := [3]int{rec.PromptTokens, rec.CompletionTokens, rec.TotalTokens}
		if got != w {
			t.Errorf("%s: tokens = %v, want %v", chatID, got, w)
		}
	}
}

func TestExecutionTree_FailOpenSteps(t *testing.T) {
	tree := NewExecutionTree("root", "groot", "hi", treeT0)
	start := treeT0.Add(time.Second)
	end := treeT0.Add(2 * time.Second)
	tree.AppendStep("root", StepRecord{StepID: "s1", Type: "tool", Name: "read_file", StartTime: &start, Status: StatusRunning})
	tree.AppendStep("root", StepRecord{StepID: "s2", Type: "tool", Name: "write_file", StartTime: &start, Status: StatusRunning})
	tree.AppendStep("root", StepRecord{StepID: "s3", Type: "tool", Name: "done_tool", StartTime: &start, EndTime: &end, Status: StatusCompleted})

	tree.FailOpenSteps("root", "tool_timeout", "工具超时")

	root, _ := tree.Records("s", 1, "", "", treeT0.Add(time.Minute))
	if len(root.Steps) != 3 {
		t.Fatalf("steps = %d, want 3", len(root.Steps))
	}
	for _, s := range root.Steps[:2] {
		if s.Status != string(StatusFailed) {
			t.Errorf("%s: status = %q, want failed", s.StepID, s.Status)
		}
		if s.Error == nil || s.Error.Code != "tool_timeout" || s.Error.Message != "工具超时" {
			t.Errorf("%s: error = %+v, want tool_timeout / 工具超时", s.StepID, s.Error)
		}
		if s.EndTime.IsZero() {
			t.Errorf("%s: EndTime not set", s.StepID)
		}
	}
	done := root.Steps[2]
	if done.Status != string(StatusCompleted) || done.Error != nil || !done.EndTime.Equal(end) {
		t.Errorf("completed step changed: %+v", done)
	}

	// 未知节点是空操作
	tree.FailOpenSteps("ghost", "x", "y")
}

func TestExecutionTree_StagedFailureMarksStepFailed(t *testing.T) {
	start := treeT0.Add(time.Second)
	cases := []struct {
		name  string
		write func(tree *ExecutionTree)
	}{
		{"暂存先于步骤", func(tree *ExecutionTree) {
			tree.StageFailure("root", "call-1", "delegation_denied", "该 Agent 不在可委派范围内")
			tree.AppendStep("root", StepRecord{StepID: "call-1", Type: "tool", Name: "call_agent", StartTime: &start, Status: StatusRunning})
		}},
		{"暂存后于步骤", func(tree *ExecutionTree) {
			tree.AppendStep("root", StepRecord{StepID: "call-1", Type: "tool", Name: "call_agent", StartTime: &start, Status: StatusRunning})
			tree.StageFailure("root", "call-1", "delegation_denied", "该 Agent 不在可委派范围内")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tree := NewExecutionTree("root", "groot", "hi", treeT0)
			// 另一个没有暂存失败的步骤，不应被波及
			tree.AppendStep("root", StepRecord{StepID: "call-0", Type: "tool", Name: "read_file", StartTime: &start, Status: StatusRunning})
			tc.write(tree)

			if failed := tree.FinishStep("root", "call-0"); failed {
				t.Error("FinishStep(call-0) = true, want false")
			}
			if failed := tree.FinishStep("root", "call-1"); !failed {
				t.Error("FinishStep(call-1) = false, want true")
			}
			tree.Finish("root", "", "completed", nil, treeT0.Add(time.Minute))

			root, _ := tree.Records("s", 1, "", "", treeT0.Add(time.Minute))
			if len(root.Steps) != 2 {
				t.Fatalf("步骤数 = %d, want 2", len(root.Steps))
			}
			if root.Steps[0].Status != "completed" || root.Steps[0].Error != nil {
				t.Errorf("call-0: Status/Error = %q/%+v, want completed/nil", root.Steps[0].Status, root.Steps[0].Error)
			}
			s := root.Steps[1]
			if s.StepID != "call-1" || s.Status != string(StatusFailed) {
				t.Errorf("call-1: StepID/Status = %q/%q, want call-1/failed", s.StepID, s.Status)
			}
			if s.Error == nil || s.Error.Code != "delegation_denied" || s.Error.Message != "该 Agent 不在可委派范围内" {
				t.Errorf("call-1: Error = %+v, want delegation_denied", s.Error)
			}
			if s.EndTime.IsZero() {
				t.Error("call-1: EndTime 未设置")
			}
		})
	}
}

func TestExecutionTree_FinishStepWithoutFailureCompletes(t *testing.T) {
	tree := NewExecutionTree("root", "groot", "hi", treeT0)
	start := treeT0.Add(time.Second)
	end := treeT0.Add(2 * time.Second)
	tree.AppendStep("root", StepRecord{StepID: "s-open", Type: "tool", Name: "read_file", StartTime: &start, Status: StatusRunning, NestingLevel: 1})
	tree.AppendStep("root", StepRecord{StepID: "s-ended", Type: "tool", Name: "write_file", StartTime: &start, EndTime: &end, Status: StatusRunning})

	if failed := tree.FinishStep("root", "s-open"); failed {
		t.Error("FinishStep(s-open) = true, want false")
	}
	if failed := tree.FinishStep("root", "s-ended"); failed {
		t.Error("FinishStep(s-ended) = true, want false")
	}
	// 不匹配任何步骤：空操作，返回 false
	if failed := tree.FinishStep("root", "no-such-step"); failed {
		t.Error("FinishStep(no-such-step) = true, want false")
	}
	tree.Finish("root", "", "completed", nil, treeT0.Add(time.Minute))

	root, _ := tree.Records("s", 1, "", "", treeT0.Add(time.Minute))
	if len(root.Steps) != 2 {
		t.Fatalf("步骤数 = %d, want 2", len(root.Steps))
	}
	open := root.Steps[0]
	if open.Status != "completed" || open.Error != nil {
		t.Errorf("s-open: Status/Error = %q/%+v, want completed/nil", open.Status, open.Error)
	}
	if open.Type != "tool" || open.Name != "read_file" || open.NestingLevel != 1 || !open.StartTime.Equal(start) {
		t.Errorf("s-open: 字段丢失: %+v", open)
	}
	if open.EndTime.IsZero() {
		t.Error("s-open: EndTime 未设置")
	}
	ended := root.Steps[1]
	if ended.Status != "completed" {
		t.Errorf("s-ended: Status = %q, want completed", ended.Status)
	}
	// 已有 EndTime 的步骤保持原值
	if !ended.EndTime.Equal(end) {
		t.Errorf("s-ended: EndTime = %v, want %v", ended.EndTime, end)
	}
}

func TestExecutionTree_ContentPerNode(t *testing.T) {
	tree := NewExecutionTree("root", "groot", "hi", treeT0)
	tree.AddChild("root", "a-1", "a", "t1", treeT0)
	tree.AddChild("root", "a-2", "a", "t2", treeT0)

	tree.AppendContent("root", "你")
	tree.AppendContent("a-1", "子一")
	tree.AppendContent("root", "好")
	tree.AppendContent("a-2", "子二")
	tree.AppendContent("a-1", "完")

	want := map[string]string{"root": "你好", "a-1": "子一完", "a-2": "子二"}
	for chatID, w := range want {
		if got := tree.Content(chatID); got != w {
			t.Errorf("Content(%s) = %q, want %q", chatID, got, w)
		}
	}
}

func TestExecutionTree_UnknownChatIDIsNoop(t *testing.T) {
	tree := NewExecutionTree("root", "groot", "hi", treeT0)
	now := treeT0.Add(time.Second)

	tree.AddChild("ghost", "ghost-a", "a", "t", now)
	tree.SetModel("ghost", "m")
	tree.AddUsage("ghost", 5, 5)
	tree.AppendStep("ghost", StepRecord{StepID: "s1"})
	tree.StageFailure("ghost", "s1", "delegation_failed", "x")
	if failed := tree.FinishStep("ghost", "s1"); failed {
		t.Error("FinishStep(未知节点) = true, want false")
	}
	tree.AppendContent("ghost", "x")
	tree.Finish("ghost", "r", "completed", nil, now)

	if got := tree.Content("ghost"); got != "" {
		t.Errorf("Content(ghost) = %q, want 空", got)
	}
	if _, ok := tree.Info("ghost"); ok {
		t.Error("Info(ghost) ok = true, want false")
	}
	if _, ok := tree.Info("ghost-a"); ok {
		t.Error("父节点不存在的子节点不应被登记")
	}
	if got := tree.TotalUsage(); got != (TokenUsage{}) {
		t.Errorf("TotalUsage() = %+v, want 零值", got)
	}
	root, children := tree.Records("s", 1, "", "", now)
	if root == nil || root.ChatID != "root" {
		t.Fatalf("root = %+v, want chat_id=root", root)
	}
	if len(children) != 0 {
		t.Errorf("children 数量 = %d, want 0", len(children))
	}
}

func TestExecutionTree_ConcurrentWrites(t *testing.T) {
	tree := NewExecutionTree("root", "groot", "hi", treeT0)
	const workers = 16
	const perWorker = 50

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			chatID := fmt.Sprintf("child-%d", i)
			tree.AddChild("root", chatID, "a", "t", treeT0)
			tree.SetModel(chatID, "m")
			for j := 0; j < perWorker; j++ {
				stepID := fmt.Sprintf("s-%d", j)
				tree.AddUsage(chatID, 2, 1)
				tree.AddUsage("root", 1, 0)
				tree.AppendStep(chatID, StepRecord{StepID: stepID, Type: "tool"})
				if j%2 == 0 {
					tree.StageFailure(chatID, stepID, "delegation_failed", "x")
				}
				tree.FinishStep(chatID, stepID)
				tree.AppendContent(chatID, "x")
				tree.AppendContent("root", "y")
				_ = tree.Content("root")
				_, _ = tree.Info(chatID)
				_ = tree.TotalUsage()
				_, _ = tree.Records("s", 1, "", "", treeT0)
			}
			tree.Finish(chatID, "done", "completed", nil, treeT0.Add(time.Second))
		}(i)
	}
	wg.Wait()

	wantTotal := TokenUsage{
		Prompt:     workers*perWorker*2 + workers*perWorker,
		Completion: workers * perWorker,
		Total:      workers * perWorker * 4,
	}
	if got := tree.TotalUsage(); got != wantTotal {
		t.Errorf("TotalUsage() = %+v, want %+v", got, wantTotal)
	}
	if got := len(tree.Content("root")); got != workers*perWorker {
		t.Errorf("根正文长度 = %d, want %d", got, workers*perWorker)
	}
	_, children := tree.Records("s", 1, "", "", treeT0.Add(time.Minute))
	if len(children) != workers {
		t.Fatalf("children 数量 = %d, want %d", len(children), workers)
	}
	for _, c := range children {
		if len(c.Steps) != perWorker {
			t.Errorf("%s: 步骤数 = %d, want %d", c.ChatID, len(c.Steps), perWorker)
		}
		failed := 0
		for _, s := range c.Steps {
			if s.Status == string(StatusFailed) {
				failed++
			}
		}
		if failed != perWorker/2 {
			t.Errorf("%s: 失败步骤数 = %d, want %d", c.ChatID, failed, perWorker/2)
		}
		if c.Status != "completed" || c.TotalTokens != perWorker*3 {
			t.Errorf("%s: Status/TotalTokens = %q/%d, want completed/%d", c.ChatID, c.Status, c.TotalTokens, perWorker*3)
		}
	}
}

// 同一工具调用的结果事件重复到达时，已记为 failed 的步骤不被改写为 completed。
func TestExecutionTree_FinishStepKeepsFailedStep(t *testing.T) {
	tree := NewExecutionTree("root", "groot", "hi", treeT0)
	start := treeT0.Add(time.Second)
	tree.AppendStep("root", StepRecord{StepID: "call-1", Type: "tool", Name: "call_agent", StartTime: &start, Status: StatusRunning})
	tree.StageFailure("root", "call-1", "delegation_denied", "该 Agent 不在可委派范围内")

	if failed := tree.FinishStep("root", "call-1"); !failed {
		t.Fatal("first FinishStep(call-1) = false, want true")
	}
	if failed := tree.FinishStep("root", "call-1"); !failed {
		t.Error("second FinishStep(call-1) = false, want true for an already failed step")
	}

	root, _ := tree.Records("s", 1, "", "", treeT0.Add(time.Minute))
	s := root.Steps[0]
	if s.Status != string(StatusFailed) {
		t.Errorf("step status = %q, want failed", s.Status)
	}
	if s.Error == nil || s.Error.Code != "delegation_denied" {
		t.Errorf("step error = %+v, want delegation_denied", s.Error)
	}
}

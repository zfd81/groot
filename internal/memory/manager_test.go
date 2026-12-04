package memory

import (
	"testing"
	"time"
)

func TestManager_TopLevelHistoryAndContext(t *testing.T) {
	mgr := newTestManager(t)
	sid := "top-level-history"
	base := time.UnixMilli(1700000000000)
	if err := mgr.CreateSession(sid, "", "", ""); err != nil {
		t.Fatal(err)
	}
	// 每条顶层记录连同它的委派记录作为一棵树保存
	child := &ChatRecord{ChatID: "parent_154701123_abcd_weather", SessionID: sid, ParentChatID: "parent", AgentName: "weather", Instruction: "internal q", Result: "internal a", Status: "completed", StartedAt: base.Add(3 * time.Second)}
	failedChild := &ChatRecord{ChatID: "failed_154701123_abcd_weather", SessionID: sid, ParentChatID: "failed", AgentName: "weather", Instruction: "failed internal q", Result: "failed internal a", Status: "completed", StartedAt: base.Add(4 * time.Second)}
	for _, tree := range []struct {
		root     *ChatRecord
		children []*ChatRecord
	}{
		{&ChatRecord{ChatID: "parent", SessionID: sid, Instruction: "main q", Result: "main a", Status: "completed", StartedAt: base}, []*ChatRecord{child}},
		{&ChatRecord{ChatID: "solo", SessionID: sid, AgentName: "weather", Instruction: "solo q", Result: "solo a", Status: "completed", StartedAt: base.Add(time.Second)}, nil},
		{&ChatRecord{ChatID: "failed", SessionID: sid, Instruction: "failed q", Result: "bad", Status: "failed", StartedAt: base.Add(2 * time.Second)}, []*ChatRecord{failedChild}},
	} {
		if err := mgr.SaveChatTree(sid, tree.root, tree.children); err != nil {
			t.Fatal(err)
		}
	}
	history, err := mgr.GetHistory(sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(history.Messages) != 2 || history.Messages[0].ChatID != "parent" || history.Messages[1].ChatID != "solo" || history.Messages[1].AgentName != "weather" {
		t.Fatalf("history = %+v, want main and direct Solo in order", history.Messages)
	}
	messages, err := mgr.GetContextMessages(sid, -1)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 || messages[0].Instruction != "main q" || messages[1].Instruction != "solo q" {
		t.Fatalf("context = %+v, want both top-level answers and no internal or failed records", messages)
	}
	latest, err := mgr.GetLatestChatRecord(sid)
	if err != nil || latest == nil || latest.ChatID != "solo" {
		t.Fatalf("latest = %+v, err=%v; want direct Solo, not internal", latest, err)
	}
	got, err := mgr.GetChatRecord(sid, child.ChatID)
	if err != nil || got.ParentChatID != "parent" {
		t.Fatalf("explicit internal detail must remain available: %+v, err=%v", got, err)
	}
}

func saveTestTree(t *testing.T, mgr *Manager, sid string) {
	t.Helper()
	base := time.UnixMilli(1700000000000)
	if err := mgr.CreateSession(sid, "", "", ""); err != nil {
		t.Fatal(err)
	}
	// SessionID 留空：由 Manager 填入。
	root := &ChatRecord{ChatID: sid + "-root", Instruction: "q", Status: "completed", StartedAt: base, PromptTokens: 10, CompletionTokens: 1, TotalTokens: 11}
	children := []*ChatRecord{
		{ChatID: sid + "-child", ParentChatID: sid + "-root", AgentName: "weather", Status: "completed", StartedAt: base.Add(time.Second), PromptTokens: 20, CompletionTokens: 2, TotalTokens: 22},
	}
	if err := mgr.SaveChatTree(sid, root, children); err != nil {
		t.Fatalf("SaveChatTree: %v", err)
	}
}

func TestManager_SaveChatTreeAndListExecutions(t *testing.T) {
	mgr := newTestManager(t)
	saveTestTree(t, mgr, "tree-session")

	recs, sum, err := mgr.ListExecutions("tree-session", "tree-session-root")
	if err != nil {
		t.Fatalf("ListExecutions: %v", err)
	}
	if len(recs) != 2 || recs[0].ChatID != "tree-session-root" || recs[1].ChatID != "tree-session-child" {
		t.Fatalf("executions = %+v, want root then child", recs)
	}
	for _, rec := range recs {
		if rec.SessionID != "tree-session" {
			t.Errorf("%s session_id = %q, want tree-session", rec.ChatID, rec.SessionID)
		}
	}
	if sum.Prompt != 30 || sum.Completion != 3 || sum.Total != 33 {
		t.Errorf("sum = %+v, want 30/3/33", sum)
	}
	if got := mgr.GetRoundCount("tree-session"); got != 1 {
		t.Errorf("round count = %d, want 1", got)
	}
}

func TestManager_ListExecutionsWrongSession(t *testing.T) {
	mgr := newTestManager(t)
	saveTestTree(t, mgr, "owner-session")
	if err := mgr.CreateSession("other-session", "", "", ""); err != nil {
		t.Fatal(err)
	}

	for _, rootChatID := range []string{"owner-session-root", "no-such-root", ""} {
		recs, sum, err := mgr.ListExecutions("other-session", rootChatID)
		if err != nil {
			t.Fatalf("ListExecutions(%q): %v", rootChatID, err)
		}
		if recs == nil || len(recs) != 0 {
			t.Errorf("ListExecutions(%q) = %+v, want empty non-nil slice", rootChatID, recs)
		}
		if sum.Prompt != 0 || sum.Completion != 0 || sum.Total != 0 {
			t.Errorf("ListExecutions(%q) sum = %+v, want zero", rootChatID, sum)
		}
	}
}

func TestManager_SameChatIDInTwoSessions(t *testing.T) {
	mgr := newTestManager(t)
	base := time.UnixMilli(1700000000000)
	for _, s := range []struct {
		sid   string
		total int
	}{{"m-a", 11}, {"m-b", 500}} {
		if err := mgr.CreateSession(s.sid, "", "", ""); err != nil {
			t.Fatal(err)
		}
		root := &ChatRecord{ChatID: "root", Instruction: "q " + s.sid, Status: "completed", StartedAt: base, TotalTokens: s.total}
		children := []*ChatRecord{{ChatID: "child", ParentChatID: "root", AgentName: "weather", Status: "completed", StartedAt: base.Add(time.Second), TotalTokens: 1}}
		if err := mgr.SaveChatTree(s.sid, root, children); err != nil {
			t.Fatalf("SaveChatTree(%s): %v", s.sid, err)
		}
	}
	if err := mgr.CreateSession("m-empty", "", "", ""); err != nil {
		t.Fatal(err)
	}

	for sid, wantTotal := range map[string]int{"m-a": 12, "m-b": 501} {
		rec, err := mgr.GetChatRecord(sid, "root")
		if err != nil || rec.Instruction != "q "+sid {
			t.Errorf("GetChatRecord(%s, root) = %+v, %v", sid, rec, err)
		}
		recs, sum, err := mgr.ListExecutions(sid, "root")
		if err != nil || len(recs) != 2 || sum.Total != wantTotal {
			t.Errorf("ListExecutions(%s, root) = %d records, total %d, %v; want 2 records, total %d", sid, len(recs), sum.Total, err, wantTotal)
		}
	}
	if _, err := mgr.GetChatRecord("m-empty", "root"); err == nil {
		t.Error("GetChatRecord(m-empty, root) should fail: the record belongs to other sessions")
	}
	recs, sum, err := mgr.ListExecutions("m-empty", "root")
	if err != nil || recs == nil || len(recs) != 0 || sum.Total != 0 {
		t.Errorf("ListExecutions(m-empty, root) = %+v, %+v, %v; want empty non-nil slice and zero sum", recs, sum, err)
	}
}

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
	for _, rec := range []*ChatRecord{
		{ChatID: "parent", SessionID: sid, Round: 1, Instruction: "main q", Result: "main a", Status: "completed", StartedAt: base},
		{ChatID: "solo", SessionID: sid, AgentName: "weather", Instruction: "solo q", Result: "solo a", Status: "completed", StartedAt: base.Add(time.Second)},
		{ChatID: "failed", SessionID: sid, Instruction: "failed q", Result: "bad", Status: "failed", StartedAt: base.Add(2 * time.Second)},
	} {
		if err := mgr.SaveChatRecord(sid, rec); err != nil {
			t.Fatal(err)
		}
	}
	child := &ChatRecord{ChatID: "parent_154701123_abcd_weather", SessionID: sid, ParentChatID: "parent", AgentName: "weather", Round: 1, Instruction: "internal q", Result: "internal a", Status: "completed", StartedAt: base.Add(3 * time.Second)}
	if err := mgr.SaveChildChatRecord(sid, child); err != nil {
		t.Fatal(err)
	}
	failedChild := &ChatRecord{ChatID: "failed_154701123_abcd_weather", SessionID: sid, ParentChatID: "failed", AgentName: "weather", Round: 2, Instruction: "failed internal q", Result: "failed internal a", Status: "completed", StartedAt: base.Add(4 * time.Second)}
	if err := mgr.SaveChildChatRecord(sid, failedChild); err != nil {
		t.Fatal(err)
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

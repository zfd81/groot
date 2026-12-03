package memorydb

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zfd81/groot/internal/repo"
)

func parentChatFixture(t *testing.T, r repo.MemoryRepo, sid, id, agent, parent, status string, startedAt time.Time, internal bool) error {
	t.Helper()
	rec := &repo.ChatRecord{
		ChatID: id, SessionID: sid, Round: 1, AgentName: agent, ParentChatID: parent,
		Instruction: "needle " + id, Result: "reply " + id, Status: status, StartedAt: startedAt,
	}
	if internal {
		return r.SaveChildChatRecord(context.Background(), rec)
	}
	return r.SaveChat(context.Background(), rec)
}

func TestSaveChat_ExplicitTopLevelAndChildRecords(t *testing.T) {
	r := newMemRepo(t)
	ctx := context.Background()
	if err := r.CreateSession(ctx, &repo.Session{SessionID: "explicit", CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := r.SaveChildChatRecord(ctx, &repo.ChatRecord{
		ChatID: "parent_123456789_vga5_weather", SessionID: "explicit", Round: 1,
		AgentName: "weather", ParentChatID: "parent", Status: "completed", StartedAt: now,
	}); err != nil {
		t.Fatalf("child before parent: %v", err)
	}
	for _, rec := range []*repo.ChatRecord{
		{ChatID: "parent", SessionID: "explicit", AgentName: "weather", ParentChatID: "must-be-discarded", Round: 50, Status: "completed", StartedAt: now},
		{ChatID: "next-top", SessionID: "explicit", AgentName: "db", Status: "completed", StartedAt: now.Add(time.Second)},
	} {
		if err := r.SaveChat(ctx, rec); err != nil {
			t.Fatalf("SaveChat(%s): %v", rec.ChatID, err)
		}
	}
	child, err := r.GetChat(ctx, "parent_123456789_vga5_weather")
	if err != nil || child.ParentChatID != "parent" || child.Round != 1 || child.SessionID != "explicit" {
		t.Errorf("child = %#v, err=%v; original parent and round must be preserved", child, err)
	}
	for i, id := range []string{"parent", "next-top"} {
		got, err := r.GetChat(ctx, id)
		if err != nil || got.ParentChatID != "" || got.Round != i+1 {
			t.Errorf("top %s = %#v, err=%v; want parent empty and round %d", id, got, err, i+1)
		}
	}
	s, err := r.GetSession(ctx, "explicit")
	if err != nil || s.Round != 2 {
		t.Errorf("session round = %#v, err=%v; only top-level records advance round", s, err)
	}
}

func TestSaveChildChatRecord_ValidatesParentAndSession(t *testing.T) {
	r := newMemRepo(t)
	ctx := context.Background()
	if err := r.CreateSession(ctx, &repo.Session{SessionID: "explicit", CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	child := &repo.ChatRecord{ChatID: "orphan-child", SessionID: "explicit", Round: 8, AgentName: "weather", Status: "completed", StartedAt: time.Now()}
	if err := r.SaveChildChatRecord(ctx, child); err == nil || !strings.Contains(err.Error(), "parent_chat_id") {
		t.Errorf("empty ParentChatID error = %v, want clear field validation", err)
	}
	child.ParentChatID = "eventual-parent"
	if _, err := r.GetChat(ctx, "orphan-child"); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("empty-parent child must not be inserted, error=%v", err)
	}
	child.SessionID = "missing"
	if err := r.SaveChildChatRecord(ctx, child); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("nonexistent session error = %v, want ErrNotFound", err)
	}
	s, err := r.GetSession(ctx, "explicit")
	if err != nil || s.Round != 0 {
		t.Errorf("invalid saves changed session: %#v, %v", s, err)
	}
}

func TestLoadHistory_TopLevelOnly(t *testing.T) {
	r := newMemRepo(t)
	ctx := context.Background()
	base := time.UnixMilli(1700000000000)
	if err := r.CreateSession(ctx, &repo.Session{SessionID: "history", CreatedAt: base, UpdatedAt: base}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct {
		id, parent, status string
		internal           bool
		offset             time.Duration
	}{
		{"direct-solo", "", "completed", false, time.Hour},
		{"parent", "", "completed", false, time.Minute},
		{"failed", "", "failed", false, time.Minute},
		{"cancelled", "", "cancelled", false, time.Minute},
		{"parent_020000_aaaa_weather", "parent", "completed", true, 4 * time.Hour},
		{"child-of-failed", "failed", "completed", true, 5 * time.Hour},
		{"same-time-b", "", "completed", false, 3 * time.Hour},
		{"same-time-a", "", "completed", false, 3 * time.Hour},
	} {
		agent := ""
		if f.id == "direct-solo" || f.internal {
			agent = "weather"
		}
		if err := parentChatFixture(t, r, "history", f.id, agent, f.parent, f.status, base.Add(f.offset), f.internal); err != nil {
			t.Fatalf("save %s: %v", f.id, err)
		}
	}
	got, err := r.LoadHistory(ctx, "history")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range got {
		ids = append(ids, c.ChatID)
	}
	want := []string{"parent", "direct-solo", "same-time-a", "same-time-b"}
	if fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Errorf("LoadHistory IDs = %v, want chronological/top-level %v", ids, want)
	}
	if got[2].ParentChatID != "" || got[1].AgentName != "weather" {
		t.Errorf("top-level agent and parent must be retained: %#v", got)
	}
}

func TestGetLatestChat_SQLLimitOneAndSkipsInternal(t *testing.T) {
	r := newMemRepo(t)
	ctx := context.Background()
	base := time.UnixMilli(1700000000000)
	if err := r.CreateSession(ctx, &repo.Session{SessionID: "latest", CreatedAt: base, UpdatedAt: base}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct {
		id, parent, status string
		internal           bool
		offset             time.Duration
	}{
		{"older", "", "completed", false, 0},
		{"solo", "", "completed", false, time.Hour},
		{"solo_020000_aaaa_weather", "solo", "completed", true, 3 * time.Hour},
		{"newest-failed", "", "failed", false, 4 * time.Hour},
	} {
		agent := ""
		if f.internal || f.id == "solo" {
			agent = "weather"
		}
		if err := parentChatFixture(t, r, "latest", f.id, agent, f.parent, f.status, base.Add(f.offset), f.internal); err != nil {
			t.Fatal(err)
		}
	}
	got, err := r.GetLatestChat(ctx, "latest")
	if err != nil || got.ChatID != "solo" {
		t.Errorf("latest = %#v, err=%v; want direct Solo, not newer delegation or failed", got, err)
	}
	if !strings.Contains(strings.ToUpper(getLatestChatQuery("", "")), "LIMIT 1") {
		t.Error("latest query must use SQL LIMIT 1")
	}
	if _, err := r.GetLatestChat(ctx, "no-such-session"); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("empty latest error = %v, want ErrNotFound", err)
	}
}

func TestSaveChat_TopLevelWithAgentAdvancesRound(t *testing.T) {
	r := newMemRepo(t)
	_ = r.CreateSession(context.Background(), &repo.Session{SessionID: "solo", CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err := r.SaveChat(context.Background(), &repo.ChatRecord{ChatID: "solo-1", SessionID: "solo", AgentName: "weather", Round: 50, Status: "completed", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	s, _ := r.GetSession(context.Background(), "solo")
	if s.Round != 1 {
		t.Errorf("direct Solo round = %d, want 1", s.Round)
	}
}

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

// parentChatFixture 保存一条顶层记录；childID 非空时连同一条挂在它下面的委派记录
// （开始时间为 childStartedAt）作为一棵树保存。
func parentChatFixture(t *testing.T, r repo.MemoryRepo, sid, id, agent, status string, startedAt time.Time, childID string, childStartedAt time.Time) error {
	t.Helper()
	root := &repo.ChatRecord{
		ChatID: id, SessionID: sid, AgentName: agent,
		Instruction: "needle " + id, Result: "reply " + id, Status: status, StartedAt: startedAt,
	}
	var children []*repo.ChatRecord
	if childID != "" {
		children = append(children, &repo.ChatRecord{
			ChatID: childID, SessionID: sid, AgentName: "weather", ParentChatID: id,
			Instruction: "needle " + childID, Result: "reply " + childID, Status: "completed", StartedAt: childStartedAt,
		})
	}
	return r.SaveChatTree(context.Background(), root, children)
}

func TestSaveChat_ExplicitTopLevelAndChildRecords(t *testing.T) {
	r := newMemRepo(t)
	ctx := context.Background()
	if err := r.CreateSession(ctx, &repo.Session{SessionID: "explicit", CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	// 顶层记录忽略调用方带来的父 ID 与轮次；委派记录保留父 ID，沿用根记录的轮次
	parent := &repo.ChatRecord{ChatID: "parent", SessionID: "explicit", AgentName: "weather", ParentChatID: "must-be-discarded", Round: 50, Status: "completed", StartedAt: now}
	child := &repo.ChatRecord{
		ChatID: "parent_123456789_vga5_weather", SessionID: "explicit", Round: 50,
		AgentName: "weather", ParentChatID: "parent", Status: "completed", StartedAt: now,
	}
	if err := r.SaveChatTree(ctx, parent, []*repo.ChatRecord{child}); err != nil {
		t.Fatalf("SaveChatTree(parent): %v", err)
	}
	if err := r.SaveChat(ctx, &repo.ChatRecord{ChatID: "next-top", SessionID: "explicit", AgentName: "db", Status: "completed", StartedAt: now.Add(time.Second)}); err != nil {
		t.Fatalf("SaveChat(next-top): %v", err)
	}
	got, err := r.GetChat(ctx, "explicit", "parent_123456789_vga5_weather")
	if err != nil || got.ParentChatID != "parent" || got.Round != 1 || got.SessionID != "explicit" {
		t.Errorf("child = %#v, err=%v; parent must be preserved and round taken from the root", got, err)
	}
	for i, id := range []string{"parent", "next-top"} {
		got, err := r.GetChat(ctx, "explicit", id)
		if err != nil || got.ParentChatID != "" || got.Round != i+1 {
			t.Errorf("top %s = %#v, err=%v; want parent empty and round %d", id, got, err, i+1)
		}
	}
	s, err := r.GetSession(ctx, "explicit")
	if err != nil || s.Round != 2 {
		t.Errorf("session round = %#v, err=%v; only top-level records advance round", s, err)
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
		id, status  string
		offset      time.Duration
		childID     string
		childOffset time.Duration
	}{
		{"direct-solo", "completed", time.Hour, "", 0},
		{"parent", "completed", time.Minute, "parent_020000_aaaa_weather", 4 * time.Hour},
		{"failed", "failed", time.Minute, "child-of-failed", 5 * time.Hour},
		{"cancelled", "cancelled", time.Minute, "", 0},
		{"same-time-b", "completed", 3 * time.Hour, "", 0},
		{"same-time-a", "completed", 3 * time.Hour, "", 0},
	} {
		agent := ""
		if f.id == "direct-solo" {
			agent = "weather"
		}
		if err := parentChatFixture(t, r, "history", f.id, agent, f.status, base.Add(f.offset), f.childID, base.Add(f.childOffset)); err != nil {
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
		id, status  string
		offset      time.Duration
		childID     string
		childOffset time.Duration
	}{
		{"older", "completed", 0, "", 0},
		{"solo", "completed", time.Hour, "solo_020000_aaaa_weather", 3 * time.Hour},
		{"newest-failed", "failed", 4 * time.Hour, "", 0},
	} {
		agent := ""
		if f.id == "solo" {
			agent = "weather"
		}
		if err := parentChatFixture(t, r, "latest", f.id, agent, f.status, base.Add(f.offset), f.childID, base.Add(f.childOffset)); err != nil {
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

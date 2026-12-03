package handler

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/zfd81/groot/internal/memory"
)

func seedSoloHistory(t *testing.T, mem *memory.Manager, sid string) {
	t.Helper()
	base := time.UnixMilli(1700000000000)
	if err := mem.CreateSession(sid, "crm", "u1", "weather history"); err != nil {
		t.Fatal(err)
	}
	if err := mem.SaveChatRecord(sid, &memory.ChatRecord{ChatID: "direct-solo", AgentName: "weather", Instruction: "Will it rain?", Result: "yes", Status: "completed", StartedAt: base}); err != nil {
		t.Fatal(err)
	}
	if err := mem.SaveChildChatRecord(sid, &memory.ChatRecord{ChatID: "direct-solo_154701123_abcd_weather", ParentChatID: "direct-solo", AgentName: "weather", Round: 1, Instruction: "private forecast", Result: "internal", Status: "completed", StartedAt: base.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
}

func TestGetSession_ReturnsDirectSoloButNotDelegatedChat(t *testing.T) {
	h, mem, _ := newSearchTestHandler(t)
	seedSoloHistory(t, mem, "solo-session")
	rc := newSidContext("solo-session")
	setIdentity(rc, "svc", "crm", "u1")
	h.GetSession(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("status = %d, body = %s", rc.Response.StatusCode(), rc.Response.Body())
	}
	var body struct {
		History memory.History `json:"history"`
	}
	if err := json.Unmarshal(rc.Response.Body(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.History.Messages) != 1 {
		t.Fatalf("history = %+v", body.History)
	}
	got := body.History.Messages[0]
	if got.ChatID != "direct-solo" || got.AgentName != "weather" || got.ParentChatID != "" || got.Result != "yes" {
		t.Fatalf("direct solo message = %+v", got)
	}
}

func TestDetail_GetLatestReturnsDirectSolo(t *testing.T) {
	_, mem, _ := newSearchTestHandler(t)
	seedSoloHistory(t, mem, "solo-session")
	h := NewDetailHandler(mem)
	rc := newDetailContext("solo-session", "")
	setIdentity(rc, "svc", "crm", "u1")
	h.GetLatest(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("status=%d, body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	var body struct {
		Chat memory.ChatRecord `json:"chat"`
	}
	if err := json.Unmarshal(rc.Response.Body(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Chat.ChatID != "direct-solo" || body.Chat.AgentName != "weather" || body.Chat.ParentChatID != "" {
		t.Fatalf("latest chat = %+v", body.Chat)
	}
}

func TestSearchSessions_FindsDirectSolo(t *testing.T) {
	h, mem, _ := newSearchTestHandler(t)
	seedSoloHistory(t, mem, "solo-session")
	rc := newSearchTestContext("q=rain")
	setIdentity(rc, "svc", "crm", "u1")
	h.SearchSessions(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("status=%d, body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	var body struct {
		Results []memory.SearchResult `json:"results"`
	}
	if err := json.Unmarshal(rc.Response.Body(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Results) != 1 || body.Results[0].ChatID != "direct-solo" {
		t.Fatalf("search results = %+v", body.Results)
	}
}

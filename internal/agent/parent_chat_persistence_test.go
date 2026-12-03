package agent

import (
	"strings"
	"testing"
	"time"

	"github.com/zfd81/groot/internal/db"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/memory"
	"github.com/zfd81/groot/internal/repo/memorydb"
)

func TestCallAgentTool_PersistsOriginalParentChatID(t *testing.T) {
	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer sqlxDB.Close()
	repo := memorydb.New(sqlxDB, dialect)
	mgr := memory.NewManager(logger.NewNop(), repo)
	sid := "parent-persist"
	if err := mgr.CreateSession(sid, "", "", ""); err != nil {
		t.Fatal(err)
	}
	originalParent := "schedule-" + strings.Repeat("long", 10)
	ct := NewCallAgentTool(CallAgentToolConfig{
		Registry: NewRegistryForTest(1), SessionID: sid, ParentChatID: originalParent,
		ParentRound: 3, ExecTimeout: time.Second, Memory: mgr, TokenAccumulators: NewTokenAccumulators(), Log: logger.NewNop(),
	})
	childID := memory.GenerateChildChatID(originalParent, "weather")
	ct.saveChildChatRecord(childID, CallAgentArgument{AgentName: "weather", Task: "forecast"}, "rain", nil, time.Now(), time.Now(), ChatAggregate{})
	record, err := mgr.GetChatRecord(sid, childID)
	if err != nil {
		t.Fatal(err)
	}
	if record.ParentChatID != originalParent || record.Round != 3 || record.AgentName != "weather" {
		t.Fatalf("saved child = %+v; must keep original long parent and inherited round", record)
	}
	if round := mgr.GetRoundCount(sid); round != 0 {
		t.Fatalf("internal child must not advance session round; got %d", round)
	}
}

package db

import (
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"
)

// Opt-in live PostgreSQL proof; PGURL must point to a disposable test database.
func TestMigratePostgresParentChatIDIntegration(t *testing.T) {
	dsn := os.Getenv("PGURL")
	if dsn == "" {
		t.Skip("set PGURL to a disposable PostgreSQL database")
	}
	database, err := sqlx.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := Migrate(database, DialectPostgres); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`TRUNCATE memory_chats, memory_sessions; ALTER TABLE memory_chats DROP COLUMN parent_chat_id`); err != nil {
		t.Fatal(err)
	}
	longParent := "schedule_" + strings.Repeat("p", 25)
	sum := sha256.Sum256([]byte(longParent))
	rows := []struct{ id, sid, parent string }{
		{"parent-a", "session-a", ""},
		{"parent-a_154701123_abcd_weather", "session-a", "parent-a"},
		{longParent, "session-b", ""},
		{fmt.Sprintf("p%x_154701123_abcd_weather", sum[:8]), "session-b", longParent},
		{"direct-solo-not-child", "session-b", ""},
	}
	for _, row := range rows {
		if _, err := database.Exec(`INSERT INTO memory_chats(chat_id,session_id,round,agent_name,instruction,status,started_at) VALUES($1,$2,1,$3,'','completed',0)`, row.id, row.sid, map[bool]string{true: "weather", false: ""}[row.parent != "" || row.id == "direct-solo-not-child"]); err != nil {
			t.Fatal(err)
		}
	}
	if err := MigrateParentChatID(database, DialectPostgres); err != nil {
		t.Fatalf("real PostgreSQL legacy migration: %v", err)
	}
	for wantParent, ids := range map[string][]string{
		"parent-a": {"parent-a_154701123_abcd_weather"},
		longParent: {fmt.Sprintf("p%x_154701123_abcd_weather", sum[:8])},
		"":         {"direct-solo-not-child"},
	} {
		for _, id := range ids {
			var got string
			if err := database.Get(&got, `SELECT parent_chat_id FROM memory_chats WHERE chat_id=$1`, id); err != nil {
				t.Fatal(err)
			}
			if got != wantParent {
				t.Fatalf("child %s: got parent %q, want %q", id, got, wantParent)
			}
		}
	}
}

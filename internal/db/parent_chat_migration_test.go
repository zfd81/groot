package db

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
)

const legacyMemoryChatsDDL = `CREATE TABLE memory_chats (
	chat_id           TEXT NOT NULL PRIMARY KEY,
	session_id        TEXT NOT NULL,
	round             INTEGER NOT NULL,
	agent_name        TEXT NOT NULL DEFAULT '',
	caller            TEXT NOT NULL DEFAULT '',
	prompt            TEXT NOT NULL DEFAULT '',
	instruction       TEXT NOT NULL,
	result            TEXT NOT NULL DEFAULT '',
	steps             TEXT NOT NULL DEFAULT '',
	status            TEXT NOT NULL,
	error             TEXT NOT NULL DEFAULT '',
	model             TEXT NOT NULL DEFAULT '',
	prompt_tokens     INTEGER NOT NULL DEFAULT 0,
	completion_tokens INTEGER NOT NULL DEFAULT 0,
	total_tokens      INTEGER NOT NULL DEFAULT 0,
	duration_ms       INTEGER NOT NULL DEFAULT 0,
	started_at        INTEGER NOT NULL,
	finished_at       INTEGER
)`

func legacyChat(t *testing.T, db *sqlx.DB, chatID, sessionID string, round int, agentName string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO memory_chats (chat_id, session_id, round, agent_name, instruction, status, started_at)
		VALUES (?, ?, ?, ?, '', 'completed', ?)`, chatID, sessionID, round, agentName, time.Now().UnixMilli()); err != nil {
		t.Fatalf("insert legacy chat %s: %v", chatID, err)
	}
}

func TestMigrate_ParentChatIDColumnEveryDialect(t *testing.T) {
	columnPattern := regexp.MustCompile(`(?m)^\s*parent_chat_id\s+VARCHAR\(128\)\s+NOT NULL DEFAULT ''`)
	for _, d := range []Dialect{DialectSQLite, DialectMySQL, DialectPostgres} {
		var createStmt string
		for _, stmt := range ddlStatements(d) {
			if strings.Contains(stmt, "CREATE TABLE IF NOT EXISTS memory_chats") {
				createStmt = stmt
				break
			}
		}
		if !columnPattern.MatchString(createStmt) {
			t.Errorf("dialect %v: memory_chats must declare parent_chat_id VARCHAR(128) NOT NULL DEFAULT '':\n%s", d, createStmt)
		}
	}

	db := openEmptyDB(t)
	if err := Migrate(db, DialectSQLite); err != nil {
		t.Fatalf("fresh Migrate: %v", err)
	}
	ok, err := columnExists(db, "memory_chats", "parent_chat_id")
	if err != nil || !ok {
		t.Fatalf("fresh schema parent_chat_id: exists=%v err=%v", ok, err)
	}

	if _, err := db.Exec(`ALTER TABLE memory_chats DROP COLUMN parent_chat_id`); err != nil {
		t.Fatalf("create legacy table by dropping column: %v", err)
	}
	if err := Migrate(db, DialectSQLite); err != nil {
		t.Fatalf("upgrade Migrate: %v", err)
	}
	if err := Migrate(db, DialectSQLite); err != nil {
		t.Fatalf("second upgrade Migrate: %v", err)
	}
	var count int
	if err := db.Get(&count, `SELECT COUNT(*) FROM pragma_table_info('memory_chats') WHERE name='parent_chat_id'`); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("parent_chat_id occurrences = %d, want exactly one", count)
	}
}

func TestMigrate_ParentChatIDBackfillShortAndCompactParent(t *testing.T) {
	db := openEmptyDB(t)
	if _, err := db.Exec(legacyMemoryChatsDDL); err != nil {
		t.Fatal(err)
	}
	shortParent := "20261026155247807"
	shortChild := "20261026155247807_155249755_vga5_weather"
	longParent := "scheduled-task_" + strings.Repeat("x", 70)
	sum := sha256.Sum256([]byte(longParent))
	compactChild := fmt.Sprintf("p%x_155249755_vga5_weather", sum[:8])
	legacyChat(t, db, shortParent, "short-session", 1, "")
	legacyChat(t, db, shortChild, "short-session", 1, "weather")
	legacyChat(t, db, longParent, "compact-session", 2, "")
	legacyChat(t, db, compactChild, "compact-session", 2, "weather")

	for i := 0; i < 2; i++ {
		if err := Migrate(db, DialectSQLite); err != nil {
			t.Fatalf("Migrate %d: %v", i+1, err)
		}
		for _, test := range []struct{ childID, parentID string }{{shortChild, shortParent}, {compactChild, longParent}} {
			var got string
			if err := db.Get(&got, `SELECT parent_chat_id FROM memory_chats WHERE chat_id=?`, test.childID); err != nil {
				t.Fatal(err)
			}
			if got != test.parentID {
				t.Errorf("child %s parent_chat_id = %q, want original %q", test.childID, got, test.parentID)
			}
		}
	}
}

func TestMigrate_ParentChatIDBackfillRequiresParent(t *testing.T) {
	db := openEmptyDB(t)
	if _, err := db.Exec(legacyMemoryChatsDDL); err != nil {
		t.Fatal(err)
	}
	legacyChat(t, db, "real-parent", "s", 4, "")
	legacyChat(t, db, "real-parent_155249755_vga5_weather", "s", 4, "weather")
	legacyChat(t, db, "real-parent_155249755_vga5_weather_other", "s", 5, "weather")
	legacyChat(t, db, "real-parent_155249755_vga5_weather_wrong", "other", 4, "weather")
	legacyChat(t, db, "orphan", "s", 4, "weather")
	legacyChat(t, db, "solo-with-underscore_155249755_vga5_weather", "s", 4, "weather")

	if err := Migrate(db, DialectSQLite); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.Get(&got, `SELECT parent_chat_id FROM memory_chats WHERE chat_id='real-parent_155249755_vga5_weather'`); err != nil {
		t.Fatal(err)
	}
	if got != "real-parent" {
		t.Errorf("real delegation parent = %q", got)
	}
	for _, id := range []string{
		"real-parent_155249755_vga5_weather_other",
		"real-parent_155249755_vga5_weather_wrong",
		"orphan",
		"solo-with-underscore_155249755_vga5_weather",
	} {
		if err := db.Get(&got, `SELECT parent_chat_id FROM memory_chats WHERE chat_id=?`, id); err != nil {
			t.Fatal(err)
		}
		if got != "" {
			t.Errorf("%s has no real same-session/round parent; got %q", id, got)
		}
	}
	if err := db.Get(&got, `SELECT parent_chat_id FROM memory_chats WHERE chat_id='real-parent'`); err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Errorf("top-level parent changed to %q", got)
	}
}

func TestMigrate_ParentChatIDBackfillsWhenColumnAlreadyExists(t *testing.T) {
	db := openEmptyDB(t)
	if _, err := db.Exec(legacyMemoryChatsDDL); err != nil {
		t.Fatal(err)
	}
	if err := MigrateParentChatID(db, DialectSQLite); err != nil {
		t.Fatal(err)
	}
	legacyChat(t, db, "late-parent", "late-session", 1, "")
	legacyChat(t, db, "late-parent_120000000_abcd_weather", "late-session", 1, "weather")
	if err := MigrateParentChatID(db, DialectSQLite); err != nil {
		t.Fatal(err)
	}
	var parent string
	if err := db.Get(&parent, `SELECT parent_chat_id FROM memory_chats WHERE chat_id='late-parent_120000000_abcd_weather'`); err != nil {
		t.Fatal(err)
	}
	if parent != "late-parent" {
		t.Errorf("existing column skipped incomplete backfill: parent=%q", parent)
	}
}

func TestMigrate_ParentChatIDBackfillsSoloDelegationParent(t *testing.T) {
	db := openEmptyDB(t)
	if _, err := db.Exec(legacyMemoryChatsDDL); err != nil {
		t.Fatal(err)
	}
	legacyChat(t, db, "event-parent", "s", 1, "schedule")
	legacyChat(t, db, "event-parent_120000000_abcd_weather", "s", 1, "weather")
	legacyChat(t, db, "event-parent_120000000_bcde_weather", "other", 1, "weather")
	if err := MigrateParentChatID(db, DialectSQLite); err != nil {
		t.Fatal(err)
	}
	var parent string
	if err := db.Get(&parent, `SELECT parent_chat_id FROM memory_chats WHERE session_id='s' AND agent_name='weather'`); err != nil {
		t.Fatal(err)
	}
	if parent != "event-parent" {
		t.Fatalf("delegation from top-level Solo parent = %q", parent)
	}
}

func TestMigrate_ParentChatIDEarlyExitSkipsTopLevelSolo(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "solo.sqlite")
	fresh, err := sqlx.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Exec(legacyMemoryChatsDDL); err != nil {
		t.Fatal(err)
	}
	legacyChat(t, fresh, "solo-with-agent", "s", 1, "weather")
	if err := MigrateParentChatID(fresh, DialectSQLite); err != nil {
		t.Fatal(err)
	}
	if err := fresh.Close(); err != nil {
		t.Fatal(err)
	}
	readOnly, err := sqlx.Open("sqlite", "file:"+databasePath+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer readOnly.Close()
	if err := backfillParentChatIDs(readOnly, DialectSQLite); err != nil {
		t.Fatalf("top-level Solo requires no parent join/update: %v", err)
	}
}

func TestMigrate_ParentChatIDEarlyExitAllowsReadOnlyChats(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "fresh.sqlite")
	fresh, err := sqlx.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := Migrate(fresh, DialectSQLite); err != nil {
		t.Fatal(err)
	}
	if err := fresh.Close(); err != nil {
		t.Fatal(err)
	}
	readOnly, err := sqlx.Open("sqlite", "file:"+databasePath+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer readOnly.Close()
	if err := backfillParentChatIDs(readOnly, DialectSQLite); err != nil {
		t.Fatalf("fresh backfill should not attempt a write: %v", err)
	}
}

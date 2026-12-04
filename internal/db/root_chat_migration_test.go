package db

import (
	"regexp"
	"strings"
	"testing"
)

func TestMigrate_RootChatIDColumnAndIndex(t *testing.T) {
	db := openEmptyDB(t)
	if _, err := db.Exec(legacyMemoryChatsDDL); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db, DialectSQLite); err != nil {
		t.Fatalf("Migrate legacy table: %v", err)
	}
	ok, err := columnExists(db, "memory_chats", "root_chat_id")
	if err != nil || !ok {
		t.Fatalf("root_chat_id column: exists=%v err=%v", ok, err)
	}
	ok, err = indexExists(db, "memory_chats", "idx_mc_root")
	if err != nil || !ok {
		t.Fatalf("idx_mc_root index: exists=%v err=%v", ok, err)
	}
	var indexed string
	if err := db.Get(&indexed, `SELECT name FROM pragma_index_info('idx_mc_root')`); err != nil {
		t.Fatalf("idx_mc_root columns: %v", err)
	}
	if indexed != "root_chat_id" {
		t.Errorf("idx_mc_root is on %q, want root_chat_id", indexed)
	}
	if err := Migrate(db, DialectSQLite); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	var count int
	if err := db.Get(&count, `SELECT COUNT(*) FROM pragma_table_info('memory_chats') WHERE name='root_chat_id'`); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("root_chat_id occurrences = %d, want exactly one", count)
	}
}

func TestMigrate_RootChatIDNotBackfilled(t *testing.T) {
	db := openEmptyDB(t)
	if _, err := db.Exec(legacyMemoryChatsDDL); err != nil {
		t.Fatal(err)
	}
	legacyChat(t, db, "old-parent", "s", 1, "")
	legacyChat(t, db, "old-parent_120000000_abcd_weather", "s", 1, "weather")
	if err := Migrate(db, DialectSQLite); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"old-parent", "old-parent_120000000_abcd_weather"} {
		got := "unset"
		if err := db.Get(&got, `SELECT root_chat_id FROM memory_chats WHERE chat_id=?`, id); err != nil {
			t.Fatal(err)
		}
		if got != "" {
			t.Errorf("%s root_chat_id = %q, want empty (no backfill)", id, got)
		}
	}
}

func TestRootChatMigration_SQLPerDialect(t *testing.T) {
	columnPattern := regexp.MustCompile(`(?m)^\s*root_chat_id\s+VARCHAR\(128\)\s+NOT NULL DEFAULT ''`)
	for _, d := range []Dialect{DialectSQLite, DialectMySQL, DialectPostgres} {
		var createStmt string
		for _, stmt := range ddlStatements(d) {
			if strings.Contains(stmt, "CREATE TABLE IF NOT EXISTS memory_chats") {
				createStmt = stmt
			}
			// 建表语句先于补列执行：索引写进列表会让既有库因列不存在而失败。
			if strings.Contains(stmt, "idx_mc_root") {
				t.Errorf("dialect %v: idx_mc_root must not be in the DDL list:\n%s", d, stmt)
			}
		}
		if !columnPattern.MatchString(createStmt) {
			t.Errorf("dialect %v: memory_chats must declare root_chat_id VARCHAR(128) NOT NULL DEFAULT '':\n%s", d, createStmt)
		}
	}

	for _, test := range []struct {
		dialect Dialect
		want    []string
	}{
		{DialectSQLite, []string{"pragma_table_info('memory_chats')", "name='root_chat_id'"}},
		{DialectMySQL, []string{"information_schema.columns", "table_schema=DATABASE()", "table_name='memory_chats'", "column_name='root_chat_id'"}},
		{DialectPostgres, []string{"information_schema.columns", "table_schema=current_schema()", "table_name='memory_chats'", "column_name='root_chat_id'"}},
	} {
		got := rootChatColumnQuery(test.dialect)
		for _, want := range test.want {
			if !strings.Contains(got, want) {
				t.Errorf("dialect %v column probe lacks %q:\n%s", test.dialect, want, got)
			}
		}
	}

	for _, want := range []string{"information_schema.statistics", "table_schema=DATABASE()", "table_name='memory_chats'", "index_name='idx_mc_root'"} {
		if !strings.Contains(rootChatIndexQueryMySQL, want) {
			t.Errorf("MySQL index probe lacks %q:\n%s", want, rootChatIndexQueryMySQL)
		}
	}
}

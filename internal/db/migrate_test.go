package db

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"
)

// openEmptyDB 直接用 sqlx.Open 建一个空库，不走同包其它测试用的
// Open(nil, t.TempDir())。原因：Open 内部会先跑一遍 Migrate，表就已经建好了；
// 需要从裸库开始观察 Migrate 建表结果的测试，必须自己拿到空库。
func openEmptyDB(t *testing.T) *sqlx.DB {
	t.Helper()
	sqlxDB, err := sqlx.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { sqlxDB.Close() })
	return sqlxDB
}

// columnExists 查询 SQLite 目录判断某表是否有某列。建表策略改为"只新建"后，
// 生产代码不再需要列存在性探测；这里以测试辅助函数的形式保留，用于断言
// Migrate 建出的结构。
func columnExists(sqlxDB *sqlx.DB, table, column string) (bool, error) {
	var n int
	err := sqlxDB.Get(&n, `SELECT COUNT(*) FROM pragma_table_info(?) WHERE name=?`, table, column)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// indexExists 查询 SQLite 目录判断某表上是否有某索引，用途同 columnExists。
func indexExists(sqlxDB *sqlx.DB, table, indexName string) (bool, error) {
	var n int
	err := sqlxDB.Get(&n,
		`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND tbl_name=? AND name=?`,
		table, indexName)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// TestMigrate_FreshDBHasStatusColumnWithActiveDefault 新库走建表 DDL 路径，
// 断言建出来就带 status 列，且不指定该列插入时默认为 active。
func TestMigrate_FreshDBHasStatusColumnWithActiveDefault(t *testing.T) {
	sqlxDB, dialect, err := Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer sqlxDB.Close()

	if dialect != DialectSQLite {
		t.Fatalf("dialect = %v, want DialectSQLite", dialect)
	}
	exists, err := columnExists(sqlxDB, "shared_resources", "status")
	if err != nil {
		t.Fatalf("columnExists: %v", err)
	}
	if !exists {
		t.Fatal("全新库的 shared_resources 应当带 status 列")
	}

	_, err = sqlxDB.Exec(`INSERT INTO shared_resources (path, content, size, updated_at)
		VALUES ('fresh.yaml', x'6162', 2, 1757734800000)`)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	var status string
	if err := sqlxDB.Get(&status, `SELECT status FROM shared_resources WHERE path='fresh.yaml'`); err != nil {
		t.Fatalf("select status: %v", err)
	}
	if status != "active" {
		t.Errorf("默认值 = %q, want \"active\"", status)
	}
}

// TestDDLStatements_SharedResourcesHasStatus 防 DDL 漂移：status 的定义散落在三处
// 建表语句里，改一处漏一处不会被别的测试发现。这里对三个方言的建表语句做纯字符
// 串检查，顺带兜住本地跑不到的 MySQL/PG 路径。
func TestDDLStatements_SharedResourcesHasStatus(t *testing.T) {
	for _, d := range []Dialect{DialectSQLite, DialectMySQL, DialectPostgres} {
		var createStmt string
		for _, stmt := range ddlStatements(d) {
			if strings.Contains(stmt, "CREATE TABLE IF NOT EXISTS shared_resources") {
				createStmt = stmt
				break
			}
		}
		if createStmt == "" {
			t.Errorf("dialect %v: 找不到 shared_resources 建表语句", d)
			continue
		}
		if !strings.Contains(createStmt, "status") {
			t.Errorf("dialect %v: 建表语句缺少 status 列:\n%s", d, createStmt)
		}
		if !strings.Contains(createStmt, "DEFAULT 'active'") {
			t.Errorf("dialect %v: status 列缺少 DEFAULT 'active':\n%s", d, createStmt)
		}
	}
}

// TestMigrate_CreatesClusterMessageTables 新库执行 Migrate 后应存在集群消息两张表
// 及其关键列；重复执行不报错（幂等）。
func TestMigrate_CreatesClusterMessageTables(t *testing.T) {
	sqlxDB := openEmptyDB(t)

	if err := Migrate(sqlxDB, DialectSQLite); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if err := Migrate(sqlxDB, DialectSQLite); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}

	checks := []struct{ table, column string }{
		{"cluster_messages", "id"},
		{"cluster_messages", "message_type"},
		{"cluster_messages", "payload"},
		{"cluster_messages", "target_instance"},
		{"cluster_messages", "target_module"},
		{"cluster_messages", "priority"},
		{"cluster_messages", "created_at"},
		{"cluster_messages", "expires_at"},
		{"cluster_messages", "source_instance"},
		{"cluster_message_consumers", "message_id"},
		{"cluster_message_consumers", "instance_id"},
		{"cluster_message_consumers", "consumed_at"},
		{"cluster_message_consumers", "status"},
		{"cluster_message_consumers", "error_message"},
	}
	for _, c := range checks {
		exists, err := columnExists(sqlxDB, c.table, c.column)
		if err != nil {
			t.Fatalf("columnExists(%s.%s): %v", c.table, c.column, err)
		}
		if !exists {
			t.Errorf("column %s.%s missing after Migrate", c.table, c.column)
		}
	}

	for _, idx := range []struct{ table, name string }{
		{"cluster_messages", "idx_cm_target_expires"},
		{"cluster_messages", "idx_cm_priority_created"},
		{"cluster_message_consumers", "idx_cmc_instance_consumed"},
	} {
		exists, err := indexExists(sqlxDB, idx.table, idx.name)
		if err != nil {
			t.Fatalf("indexExists(%s): %v", idx.name, err)
		}
		if !exists {
			t.Errorf("index %s missing after Migrate", idx.name)
		}
	}
}

// TestMigrate_SettingsTable 新库执行 Migrate 后 settings 表应可读写，且复合主键生效
func TestMigrate_SettingsTable(t *testing.T) {
	sqlxDB, dialect, err := Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer sqlxDB.Close()
	if err := Migrate(sqlxDB, dialect); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	ins := fmt.Sprintf(
		"INSERT INTO settings (scope, scope_id, name, value, updated_at) VALUES (%s)",
		dialect.Placeholders(5))
	if _, err := sqlxDB.Exec(ins, "global", "", "voice.model", "whisper-1", int64(1)); err != nil {
		t.Fatalf("insert: %v", err)
	}

	var got string
	q := fmt.Sprintf(
		"SELECT value FROM settings WHERE scope=%s AND scope_id=%s AND name=%s",
		dialect.Placeholder(1), dialect.Placeholder(2), dialect.Placeholder(3))
	if err := sqlxDB.Get(&got, q, "global", "", "voice.model"); err != nil {
		t.Fatalf("select: %v", err)
	}
	if got != "whisper-1" {
		t.Errorf("value = %q, want %q", got, "whisper-1")
	}

	// 复合主键必须生效：同键二次插入应触发冲突，上层 Upsert 依赖此行为做覆盖写
	if _, err := sqlxDB.Exec(ins, "global", "", "voice.model", "other", int64(2)); err == nil {
		t.Fatal("同一 (scope, scope_id, name) 重复插入应违反主键约束")
	}
}

// TestDDLStatements_SettingsTable 对三个方言的 settings 建表语句做纯字符串检查，
// 兜住本地跑不到的 MySQL/PG 路径。
func TestDDLStatements_SettingsTable(t *testing.T) {
	for _, d := range []Dialect{DialectSQLite, DialectMySQL, DialectPostgres} {
		var createStmt string
		for _, stmt := range ddlStatements(d) {
			if strings.Contains(stmt, "CREATE TABLE IF NOT EXISTS settings") {
				createStmt = stmt
				break
			}
		}
		if createStmt == "" {
			t.Errorf("dialect %v: 找不到 settings 建表语句", d)
			continue
		}
		if !strings.Contains(createStmt, "PRIMARY KEY (scope, scope_id, name)") {
			t.Errorf("dialect %v: 建表语句缺少复合主键 (scope, scope_id, name):\n%s", d, createStmt)
		}
	}
}

// TestDDLStatements_ModelsHasDefaultFlags 三方言 models 建表语句统一使用整数位掩码列
// default_flags，且不再包含 is_default。
func TestDDLStatements_ModelsHasDefaultFlags(t *testing.T) {
	for _, d := range []Dialect{DialectSQLite, DialectMySQL, DialectPostgres} {
		var createStmt string
		for _, stmt := range ddlStatements(d) {
			if strings.Contains(stmt, "CREATE TABLE IF NOT EXISTS models") {
				createStmt = stmt
				break
			}
		}
		if createStmt == "" {
			t.Errorf("dialect %v: 找不到 models 建表语句", d)
			continue
		}
		if !strings.Contains(createStmt, "default_flags         INTEGER NOT NULL DEFAULT 0") {
			t.Errorf("dialect %v: models 应含 default_flags INTEGER 列:\n%s", d, createStmt)
		}
		if strings.Contains(createStmt, "is_default") {
			t.Errorf("dialect %v: models 不应再含 is_default 列:\n%s", d, createStmt)
		}
	}
}

// TestDDLStatements_MemoryChatsRelationColumnsAndIndex 三方言的建表语句列表应自带
// memory_chats 的 parent_chat_id、root_chat_id 两列、联合主键 (session_id, chat_id)，
// 以及 (session_id, root_chat_id) 上的索引 idx_mc_root。纯字符串检查，兜住本地跑不到的
// MySQL/PG 路径。
func TestDDLStatements_MemoryChatsRelationColumnsAndIndex(t *testing.T) {
	for _, test := range []struct {
		dialect Dialect
		index   string
	}{
		{DialectSQLite, "CREATE INDEX IF NOT EXISTS idx_mc_root ON memory_chats(session_id, root_chat_id)"},
		{DialectMySQL, "KEY idx_mc_root (session_id, root_chat_id)"},
		{DialectPostgres, "CREATE INDEX IF NOT EXISTS idx_mc_root ON memory_chats(session_id, root_chat_id)"},
	} {
		ddl := strings.Join(ddlStatements(test.dialect), "\n")
		createStmt := extractCreateTable(ddl, "memory_chats")
		if createStmt == "" {
			t.Errorf("dialect %v: 找不到 memory_chats 建表语句", test.dialect)
			continue
		}
		for _, column := range []string{"parent_chat_id", "root_chat_id"} {
			want := column + strings.Repeat(" ", 18-len(column)) + "VARCHAR(128) NOT NULL DEFAULT ''"
			if !strings.Contains(createStmt, want) {
				t.Errorf("dialect %v: memory_chats 建表语句缺少 %q:\n%s", test.dialect, want, createStmt)
			}
		}
		if !strings.Contains(ddl, test.index) {
			t.Errorf("dialect %v: 建表语句列表缺少索引 %q", test.dialect, test.index)
		}
		if !strings.Contains(createStmt, "PRIMARY KEY (session_id, chat_id)") || strings.Count(createStmt, "PRIMARY KEY") != 1 {
			t.Errorf("dialect %v: memory_chats 的主键应只有 PRIMARY KEY (session_id, chat_id):\n%s", test.dialect, createStmt)
		}
	}
}

// TestMigrate_FreshDBHasMemoryChatsRelationColumnsAndIndex 空库执行 Migrate 后，
// memory_chats 带 parent_chat_id、root_chat_id 两列，且 idx_mc_root 建在
// (session_id, root_chat_id) 上。
func TestMigrate_FreshDBHasMemoryChatsRelationColumnsAndIndex(t *testing.T) {
	sqlxDB := openEmptyDB(t)
	if err := Migrate(sqlxDB, DialectSQLite); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	for _, column := range []string{"parent_chat_id", "root_chat_id"} {
		ok, err := columnExists(sqlxDB, "memory_chats", column)
		if err != nil {
			t.Fatalf("columnExists(memory_chats.%s): %v", column, err)
		}
		if !ok {
			t.Errorf("memory_chats.%s missing on fresh DB", column)
		}
	}

	var indexed []string
	if err := sqlxDB.Select(&indexed, `SELECT name FROM pragma_index_info('idx_mc_root')`); err != nil {
		t.Fatalf("idx_mc_root columns: %v", err)
	}
	if len(indexed) != 2 || indexed[0] != "session_id" || indexed[1] != "root_chat_id" {
		t.Errorf("idx_mc_root columns = %v, want [session_id root_chat_id]", indexed)
	}
}

// TestMigrate_MemoryChatsPrimaryKeyIsSessionAndChat chat_id 的唯一范围是所属会话：
// 不同会话可以有相同的 chat_id，同一会话内重复被拒绝。
func TestMigrate_MemoryChatsPrimaryKeyIsSessionAndChat(t *testing.T) {
	sqlxDB := openEmptyDB(t)
	if err := Migrate(sqlxDB, DialectSQLite); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	insert := `INSERT INTO memory_chats (chat_id, session_id, round, instruction, status, started_at)
		VALUES (?, ?, 1, '', 'completed', 1757734800000)`
	for _, sid := range []string{"s1", "s2"} {
		if _, err := sqlxDB.Exec(insert, "20261204103000523_k3f9", sid); err != nil {
			t.Fatalf("insert into %s: %v", sid, err)
		}
	}
	if _, err := sqlxDB.Exec(insert, "20261204103000523_k3f9", "s1"); err == nil {
		t.Fatal("同一会话内重复的 chat_id 应违反主键约束")
	}
}

// TestMigrate_LeavesExistingTableStructureUntouched 库中已存在的表保持原样：
// 缺列的 memory_chats 再次执行 Migrate 后仍然缺列，Migrate 不补列。
func TestMigrate_LeavesExistingTableStructureUntouched(t *testing.T) {
	sqlxDB := openEmptyDB(t)
	if err := Migrate(sqlxDB, DialectSQLite); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if _, err := sqlxDB.Exec(`ALTER TABLE memory_chats DROP COLUMN parent_chat_id`); err != nil {
		t.Fatalf("drop column: %v", err)
	}

	if err := Migrate(sqlxDB, DialectSQLite); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}

	ok, err := columnExists(sqlxDB, "memory_chats", "parent_chat_id")
	if err != nil {
		t.Fatalf("columnExists: %v", err)
	}
	if ok {
		t.Error("Migrate 不应为已存在的 memory_chats 补 parent_chat_id 列")
	}
}

// TestMigrate_LeavesExistingRowsUntouched 库中已有的记录保持原样：
// parent_chat_id 为空的委派记录再次执行 Migrate 后仍为空，Migrate 不改数据。
func TestMigrate_LeavesExistingRowsUntouched(t *testing.T) {
	sqlxDB := openEmptyDB(t)
	if err := Migrate(sqlxDB, DialectSQLite); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	for _, row := range []struct{ chatID, agentName string }{
		{"20261026155247807", ""},
		{"20261026155247807_155249755_vga5_weather", "weather"},
	} {
		if _, err := sqlxDB.Exec(`INSERT INTO memory_chats (chat_id, session_id, round, agent_name, instruction, status, started_at)
			VALUES (?, 's', 1, ?, '', 'completed', 1757734800000)`, row.chatID, row.agentName); err != nil {
			t.Fatalf("insert %s: %v", row.chatID, err)
		}
	}

	if err := Migrate(sqlxDB, DialectSQLite); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}

	got := "unset"
	if err := sqlxDB.Get(&got, `SELECT parent_chat_id FROM memory_chats WHERE chat_id='20261026155247807_155249755_vga5_weather'`); err != nil {
		t.Fatalf("select: %v", err)
	}
	if got != "" {
		t.Errorf("parent_chat_id = %q, want 空串（Migrate 不应改动已有记录）", got)
	}
}

func TestMigrate_FreshDBHasNoScheduleTables(t *testing.T) {
	sqlxDB := openEmptyDB(t)
	if err := Migrate(sqlxDB, DialectSQLite); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	for _, tbl := range []string{"schedule_tasks", "schedule_executions"} {
		var n int
		if err := sqlxDB.Get(&n, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, tbl); err != nil {
			t.Fatalf("query sqlite_master: %v", err)
		}
		if n != 0 {
			t.Errorf("新库不应创建表 %s", tbl)
		}
	}
}

func TestMigrate_PreservesExistingScheduleTables(t *testing.T) {
	for _, test := range []struct {
		table      string
		createStmt string
		insertStmt string
		query      string
		want       string
	}{
		{
			table:      "schedule_tasks",
			createStmt: `CREATE TABLE schedule_tasks (task_id TEXT PRIMARY KEY, name TEXT NOT NULL)`,
			insertStmt: `INSERT INTO schedule_tasks (task_id, name) VALUES ('old', 'kept')`,
			query:      `SELECT name FROM schedule_tasks WHERE task_id='old'`,
			want:       "kept",
		},
		{
			table:      "schedule_executions",
			createStmt: `CREATE TABLE schedule_executions (execution_id TEXT PRIMARY KEY, detail TEXT NOT NULL)`,
			insertStmt: `INSERT INTO schedule_executions (execution_id, detail) VALUES ('exec-old', 'history-kept')`,
			query:      `SELECT detail FROM schedule_executions WHERE execution_id='exec-old'`,
			want:       "history-kept",
		},
	} {
		t.Run(test.table, func(t *testing.T) {
			sqlxDB := openEmptyDB(t)
			if _, err := sqlxDB.Exec(test.createStmt); err != nil {
				t.Fatalf("create %s: %v", test.table, err)
			}
			if _, err := sqlxDB.Exec(test.insertStmt); err != nil {
				t.Fatalf("insert %s: %v", test.table, err)
			}
			if err := Migrate(sqlxDB, DialectSQLite); err != nil {
				t.Fatalf("Migrate: %v", err)
			}
			var got string
			if err := sqlxDB.Get(&got, test.query); err != nil {
				t.Fatalf("旧表 %s 的数据不应被删除或改写: %v", test.table, err)
			}
			if got != test.want {
				t.Fatalf("got = %q, want %q", got, test.want)
			}
		})
	}
}

// TestDDLStatements_NoScheduleTables 防 DDL 漂移：三种方言都不再新建
// schedule_tasks / schedule_executions，建表语句整体也不应出现这两个表名；
// 同时断言每种方言的 CREATE TABLE 数量，兜住本地跑不到的 MySQL/PG 路径。
func TestDDLStatements_NoScheduleTables(t *testing.T) {
	for _, d := range []Dialect{DialectSQLite, DialectMySQL, DialectPostgres} {
		ddl := strings.Join(ddlStatements(d), "\n")
		for _, table := range []string{"schedule_tasks", "schedule_executions"} {
			if strings.Contains(ddl, table) {
				t.Errorf("dialect %v: 建表语句不应包含 %s", d, table)
			}
		}
		if got := strings.Count(ddl, "CREATE TABLE"); got != 11 {
			t.Errorf("dialect %v: CREATE TABLE 数量 = %d, want 11", d, got)
		}
	}
}

// extractCreateTable 返回 ddl 中建 table 表的那条 CREATE TABLE 语句；找不到返回空串。
func extractCreateTable(ddl, table string) string {
	marker := "CREATE TABLE IF NOT EXISTS " + table + " ("
	start := strings.Index(ddl, marker)
	if start < 0 {
		return ""
	}
	rest := ddl[start:]
	// 建表语句以独占一行的 ")" 结束（缩进两个 tab）
	if end := strings.Index(rest, "\n\t\t)"); end >= 0 {
		return rest[:end+4]
	}
	return rest
}

// assertColumnOrder 断言 stmt 中 a、b、c 三个列名都出现，且按 a < b < c 的位置顺序排列。
func assertColumnOrder(t *testing.T, d Dialect, stmt, a, b, c string) {
	t.Helper()
	ia, ib, ic := strings.Index(stmt, a), strings.Index(stmt, b), strings.Index(stmt, c)
	if ia < 0 || ib < 0 || ic < 0 {
		t.Errorf("dialect %v: 建表语句缺少列 (%s=%d, %s=%d, %s=%d):\n%s", d, a, ia, b, ib, c, ic, stmt)
		return
	}
	if !(ia < ib && ib < ic) {
		t.Errorf("dialect %v: 列顺序应为 %s < %s < %s，实际位置 %d, %d, %d:\n%s", d, a, b, c, ia, ib, ic, stmt)
	}
}

// TestDDLStatements_TenantColumnsOrder 三方言的 memory_sessions 应含 tenant_id 列
// （位于 session_id 与 user_id 之间），api_keys 应含 tenant 列（位于 name 与 permissions
// 之间），且存在 tenant/user 复合索引。纯字符串检查，兜住本地跑不到的 MySQL/PG 路径。
func TestDDLStatements_TenantColumnsOrder(t *testing.T) {
	for _, d := range []Dialect{DialectSQLite, DialectMySQL, DialectPostgres} {
		ddl := strings.Join(ddlStatements(d), "\n")
		ms := extractCreateTable(ddl, "memory_sessions")
		if ms == "" {
			t.Errorf("dialect %v: 找不到 memory_sessions 建表语句", d)
		} else {
			assertColumnOrder(t, d, ms, "session_id", "tenant_id", "user_id")
		}
		ak := extractCreateTable(ddl, "api_keys")
		if ak == "" {
			t.Errorf("dialect %v: 找不到 api_keys 建表语句", d)
		} else {
			assertColumnOrder(t, d, ak, "name", "tenant_id", "permissions")
		}
		if !strings.Contains(ddl, "idx_ms_tenant_user") && !strings.Contains(ddl, "idx_tenant_user") {
			t.Errorf("dialect %v: missing tenant/user composite index", d)
		}
	}
}

// TestDDLStatements_TitleColumnOrder 三方言的 memory_sessions 应含 title 列，
// 且位于 user_id 与 prompt 之间。纯字符串检查，兜住本地跑不到的 MySQL/PG 路径。
func TestDDLStatements_TitleColumnOrder(t *testing.T) {
	for _, d := range []Dialect{DialectSQLite, DialectMySQL, DialectPostgres} {
		ddl := strings.Join(ddlStatements(d), "\n")
		ms := extractCreateTable(ddl, "memory_sessions")
		if ms == "" {
			t.Errorf("dialect %v: 找不到 memory_sessions 建表语句", d)
			continue
		}
		assertColumnOrder(t, d, ms, "user_id", "title", "prompt")
	}
}

// TestMigrate_FreshDBHasTenantColumns 新库走建表 DDL 路径，断言建出来就带租户列。
func TestMigrate_FreshDBHasTenantColumns(t *testing.T) {
	sqlxDB, dialect, err := Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer sqlxDB.Close()
	if dialect != DialectSQLite {
		t.Fatalf("dialect = %v, want DialectSQLite", dialect)
	}

	for _, c := range []struct{ table, col string }{
		{"memory_sessions", "tenant_id"},
		{"memory_sessions", "title"},
		{"api_keys", "tenant_id"},
	} {
		ok, err := columnExists(sqlxDB, c.table, c.col)
		if err != nil {
			t.Fatalf("columnExists(%s.%s): %v", c.table, c.col, err)
		}
		if !ok {
			t.Errorf("%s.%s missing on fresh DB", c.table, c.col)
		}
	}

	exists, err := indexExists(sqlxDB, "memory_sessions", "idx_ms_tenant_user")
	if err != nil {
		t.Fatalf("indexExists: %v", err)
	}
	if !exists {
		t.Error("index idx_ms_tenant_user missing on fresh DB")
	}
}

// TestDDLStatements_InstanceMetricsSingleTable 锁定 instance_metrics 三方言建表
// 语句的字段集合（reg_id/host_id/hostname + 实例与主机指标 + sampled_at），并
// 明确不允许出现 host_metrics 或往 cluster_members 里加监控列 —— 这两个方向都
// 与设计文档 1.4.2 的「单表最新指标快照」相反。
func TestDDLStatements_InstanceMetricsSingleTable(t *testing.T) {
	requiredCols := []string{
		"reg_id", "host_id", "hostname",
		"process_rss_bytes",
		"cpu_usage_percent", "cpu_cores",
		"memory_total_bytes", "memory_used_bytes", "memory_usage_percent",
		"sampled_at",
	}
	for _, d := range []Dialect{DialectSQLite, DialectMySQL, DialectPostgres} {
		var createStmt string
		var membersStmt string
		for _, stmt := range ddlStatements(d) {
			if strings.Contains(stmt, "CREATE TABLE IF NOT EXISTS instance_metrics") {
				createStmt = stmt
			}
			if strings.Contains(stmt, "CREATE TABLE IF NOT EXISTS cluster_members") {
				membersStmt = stmt
			}
			if strings.Contains(stmt, "host_metrics") {
				t.Errorf("dialect %v: 不应再出现 host_metrics:\n%s", d, stmt)
			}
		}
		if createStmt == "" {
			t.Errorf("dialect %v: 找不到 instance_metrics 建表语句", d)
			continue
		}
		for _, col := range requiredCols {
			if !strings.Contains(createStmt, col) {
				t.Errorf("dialect %v: instance_metrics 缺少列 %q:\n%s", d, col, createStmt)
			}
		}
		// 主键必须是 reg_id（PostgreSQL/SQLite/MySQL 三种写法都含 "PRIMARY KEY"
		// 且与 reg_id 同一行）。
		if !strings.Contains(createStmt, "PRIMARY KEY") {
			t.Errorf("dialect %v: instance_metrics 缺少 PRIMARY KEY:\n%s", d, createStmt)
		}
		// cluster_members 不得新增任何监控字段。
		for _, col := range []string{"process_rss_bytes", "cpu_usage_percent", "memory_total_bytes", "host_id"} {
			if membersStmt != "" && strings.Contains(membersStmt, col) {
				t.Errorf("dialect %v: cluster_members 不应包含监控列 %q:\n%s", d, col, membersStmt)
			}
		}
	}
}

// TestMigrate_FreshDBHasInstanceMetricsTable 走完真实 Migrate 流程后，空库里
// 应当存在 instance_metrics 表且身份列与采样时间列都是 NOT NULL。
func TestMigrate_FreshDBHasInstanceMetricsTable(t *testing.T) {
	sqlxDB, dialect, err := Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer sqlxDB.Close()
	if dialect != DialectSQLite {
		t.Fatalf("dialect = %v, want DialectSQLite", dialect)
	}

	for _, col := range []string{"reg_id", "host_id", "hostname", "sampled_at",
		"process_rss_bytes", "cpu_usage_percent", "cpu_cores",
		"memory_total_bytes", "memory_used_bytes", "memory_usage_percent"} {
		ok, err := columnExists(sqlxDB, "instance_metrics", col)
		if err != nil {
			t.Fatalf("columnExists(%s): %v", col, err)
		}
		if !ok {
			t.Errorf("instance_metrics 缺少列 %q", col)
		}
	}
	// 不应创建 host_metrics。
	ok, err := columnExists(sqlxDB, "host_metrics", "reg_id")
	if err == nil && ok {
		t.Error("不应存在 host_metrics 表")
	}
}

// TestMigrate_InstanceMetricsPrimaryKeyAndNullability 用 SQLite PRAGMA 直接验证：
//   - reg_id 是主键
//   - reg_id / host_id / hostname / sampled_at 是 NOT NULL
//   - 六个指标列（process_rss_bytes / cpu_usage_percent / cpu_cores /
//     memory_total_bytes / memory_used_bytes / memory_usage_percent）允许 NULL
//
// 这是 SQLite 真实建表后的运行时验证，兜住 SQL 字符串检查覆盖不到的列级
// NOT NULL 约束漂移。
func TestMigrate_InstanceMetricsPrimaryKeyAndNullability(t *testing.T) {
	sqlxDB, dialect, err := Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer sqlxDB.Close()
	if dialect != DialectSQLite {
		t.Fatalf("dialect = %v", dialect)
	}

	type colInfo struct {
		CID     int            `db:"cid"`
		Name    string         `db:"name"`
		Type    string         `db:"type"`
		NotNull int            `db:"notnull"`
		Dflt    sql.NullString `db:"dflt_value"`
		PK      int            `db:"pk"`
	}
	var cols []colInfo
	if err := sqlxDB.Select(&cols, `PRAGMA table_info(instance_metrics)`); err != nil {
		t.Fatalf("pragma: %v", err)
	}
	byName := map[string]colInfo{}
	for _, c := range cols {
		byName[c.Name] = c
	}

	// reg_id 主键。
	if byName["reg_id"].PK == 0 {
		t.Errorf("reg_id 应为 PRIMARY KEY，实际 pk=%d", byName["reg_id"].PK)
	}

	// 身份列与 sampled_at NOT NULL。
	for _, name := range []string{"reg_id", "host_id", "hostname", "sampled_at"} {
		c, ok := byName[name]
		if !ok {
			t.Errorf("缺少列 %s", name)
			continue
		}
		if c.NotNull == 0 {
			t.Errorf("%s 应为 NOT NULL，实际 nullable", name)
		}
	}

	// 六个指标列允许 NULL。
	for _, name := range []string{"process_rss_bytes", "cpu_usage_percent", "cpu_cores",
		"memory_total_bytes", "memory_used_bytes", "memory_usage_percent"} {
		c, ok := byName[name]
		if !ok {
			t.Errorf("缺少列 %s", name)
			continue
		}
		if c.NotNull != 0 {
			t.Errorf("%s 应允许 NULL，实际 NOT NULL", name)
		}
	}
}

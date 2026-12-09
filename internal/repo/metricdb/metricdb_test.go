package metricdb

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/zfd81/groot/internal/db"
	"github.com/zfd81/groot/internal/repo"
)

// newSQLiteRepo opens a fresh SQLite DB with the schema migrated and returns an
// InstanceMetricRepo backed by it. Tests live in the metricdb package itself so
// they exercise the real constructor and helpers, not test doubles.
func newSQLiteRepo(t *testing.T) repo.InstanceMetricRepo {
	t.Helper()
	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { sqlxDB.Close() })
	return NewInstance(sqlxDB, dialect)
}

// sample returns a fully-populated InstanceMetrics with all metric columns set
// to non-null values, anchored at a fixed sampled_at so tests can detect any
// field that was not actually overwritten.
func sample(regID string) *repo.InstanceMetrics {
	return &repo.InstanceMetrics{
		RegID:              regID,
		HostID:             "server-a",
		Hostname:           "Server-A",
		ProcessRSSBytes:    sql.NullInt64{Int64: 1 << 30, Valid: true},
		CPUUsagePercent:    sql.NullFloat64{Float64: 42.5, Valid: true},
		CPUCores:           sql.NullInt64{Int64: 8, Valid: true},
		MemoryTotalBytes:   sql.NullInt64{Int64: 32 << 30, Valid: true},
		MemoryUsedBytes:    sql.NullInt64{Int64: 20 << 30, Valid: true},
		MemoryUsagePercent: sql.NullFloat64{Float64: 62.5, Valid: true},
		SampledAt:          time.UnixMilli(1799999999000),
	}
}

// TestUpsert_InsertsThenOverwritesEveryField 验证 UPSERT 用同一 reg_id 覆盖
// 整行 —— 包括身份列、所有指标列和 sampled_at。如果某一列没有被覆盖，这里
// 的逐字段断言会失败。
func TestUpsert_InsertsThenOverwritesEveryField(t *testing.T) {
	r := newSQLiteRepo(t)
	ctx := context.Background()

	if err := r.Upsert(ctx, sample("r1")); err != nil {
		t.Fatalf("first upsert: %v", err)
	}

	// 修改除 reg_id 外的每一个字段，确保覆盖完整。
	m2 := &repo.InstanceMetrics{
		RegID:              "r1",
		HostID:             "server-b",
		Hostname:           "Server-B-Renamed",
		ProcessRSSBytes:    sql.NullInt64{Int64: 7 << 30, Valid: true},
		CPUUsagePercent:    sql.NullFloat64{Float64: 99.9, Valid: true},
		CPUCores:           sql.NullInt64{Int64: 64, Valid: true},
		MemoryTotalBytes:   sql.NullInt64{Int64: 128 << 30, Valid: true},
		MemoryUsedBytes:    sql.NullInt64{Int64: 100 << 30, Valid: true},
		MemoryUsagePercent: sql.NullFloat64{Float64: 78.125, Valid: true},
		SampledAt:          time.UnixMilli(1799999999999),
	}
	if err := r.Upsert(ctx, m2); err != nil {
		t.Fatalf("second upsert: %v", err)
	}

	all, err := r.ListAll(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) != 1 {
		t.Fatalf("rows = %d, want 1 (UPSERT 不累积历史)", len(all))
	}
	got := all[0]
	if got.RegID != "r1" {
		t.Errorf("RegID = %q", got.RegID)
	}
	if got.HostID != "server-b" {
		t.Errorf("HostID = %q, want server-b", got.HostID)
	}
	if got.Hostname != "Server-B-Renamed" {
		t.Errorf("Hostname = %q", got.Hostname)
	}
	if !got.ProcessRSSBytes.Valid || got.ProcessRSSBytes.Int64 != 7<<30 {
		t.Errorf("ProcessRSSBytes = %+v", got.ProcessRSSBytes)
	}
	if !got.CPUUsagePercent.Valid || got.CPUUsagePercent.Float64 != 99.9 {
		t.Errorf("CPUUsagePercent = %+v", got.CPUUsagePercent)
	}
	if !got.CPUCores.Valid || got.CPUCores.Int64 != 64 {
		t.Errorf("CPUCores = %+v", got.CPUCores)
	}
	if !got.MemoryTotalBytes.Valid || got.MemoryTotalBytes.Int64 != 128<<30 {
		t.Errorf("MemoryTotalBytes = %+v", got.MemoryTotalBytes)
	}
	if !got.MemoryUsedBytes.Valid || got.MemoryUsedBytes.Int64 != 100<<30 {
		t.Errorf("MemoryUsedBytes = %+v", got.MemoryUsedBytes)
	}
	if !got.MemoryUsagePercent.Valid || got.MemoryUsagePercent.Float64 != 78.125 {
		t.Errorf("MemoryUsagePercent = %+v", got.MemoryUsagePercent)
	}
	if got.SampledAt.UnixMilli() != 1799999999999 {
		t.Errorf("SampledAt = %d", got.SampledAt.UnixMilli())
	}
}

// TestUpsert_NullableTransitionsBothDirections 覆盖 NULL↔非 NULL 双向：
//   - 第一次写入：所有指标列有值
//   - 第二次写入：所有指标列变 NULL（部分采集失败场景）
//   - 第三次写入：所有指标列恢复有值
//
// 每一步都必须真的覆盖前一步，不能被旧值污染。
func TestUpsert_NullableTransitionsBothDirections(t *testing.T) {
	r := newSQLiteRepo(t)
	ctx := context.Background()

	// 第一次：全字段非 NULL。
	if err := r.Upsert(ctx, sample("r1")); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// 第二次：所有指标列变 NULL（sampled_at 递增）。
	m2 := &repo.InstanceMetrics{
		RegID:     "r1",
		HostID:    "server-a",
		Hostname:  "Server-A",
		SampledAt: time.UnixMilli(1799999999500),
	}
	if err := r.Upsert(ctx, m2); err != nil {
		t.Fatalf("null upsert: %v", err)
	}
	got := mustListOne(t, r, ctx)
	if got.ProcessRSSBytes.Valid || got.CPUUsagePercent.Valid || got.CPUCores.Valid ||
		got.MemoryTotalBytes.Valid || got.MemoryUsedBytes.Valid || got.MemoryUsagePercent.Valid {
		t.Errorf("NULL 写入未生效: %+v", got)
	}

	// 第三次：恢复所有非 NULL 值。
	m3 := sample("r1")
	m3.ProcessRSSBytes = sql.NullInt64{Int64: 11, Valid: true}
	m3.CPUUsagePercent = sql.NullFloat64{Float64: 11.1, Valid: true}
	m3.CPUCores = sql.NullInt64{Int64: 11, Valid: true}
	m3.MemoryTotalBytes = sql.NullInt64{Int64: 111, Valid: true}
	m3.MemoryUsedBytes = sql.NullInt64{Int64: 111, Valid: true}
	m3.MemoryUsagePercent = sql.NullFloat64{Float64: 11.11, Valid: true}
	m3.SampledAt = time.UnixMilli(1799999999900)
	if err := r.Upsert(ctx, m3); err != nil {
		t.Fatalf("restore upsert: %v", err)
	}
	got = mustListOne(t, r, ctx)
	if !got.ProcessRSSBytes.Valid || got.ProcessRSSBytes.Int64 != 11 {
		t.Errorf("ProcessRSSBytes = %+v", got.ProcessRSSBytes)
	}
	if !got.CPUUsagePercent.Valid || got.CPUUsagePercent.Float64 != 11.1 {
		t.Errorf("CPUUsagePercent = %+v", got.CPUUsagePercent)
	}
	if !got.CPUCores.Valid || got.CPUCores.Int64 != 11 {
		t.Errorf("CPUCores = %+v", got.CPUCores)
	}
	if !got.MemoryTotalBytes.Valid || got.MemoryTotalBytes.Int64 != 111 {
		t.Errorf("MemoryTotalBytes = %+v", got.MemoryTotalBytes)
	}
	if !got.MemoryUsedBytes.Valid || got.MemoryUsedBytes.Int64 != 111 {
		t.Errorf("MemoryUsedBytes = %+v", got.MemoryUsedBytes)
	}
	if !got.MemoryUsagePercent.Valid || got.MemoryUsagePercent.Float64 != 11.11 {
		t.Errorf("MemoryUsagePercent = %+v", got.MemoryUsagePercent)
	}
}

// TestUpsert_EqualSampledAtOverwrites sampled_at 相等时也允许覆盖（last-writer-wins）。
// 保护条件是「非递减」而非「严格递增」，相等时不应被静默丢弃。
func TestUpsert_EqualSampledAtOverwrites(t *testing.T) {
	r := newSQLiteRepo(t)
	ctx := context.Background()

	if err := r.Upsert(ctx, sample("r1")); err != nil {
		t.Fatalf("seed: %v", err)
	}

	m2 := sample("r1")
	m2.HostID = "server-b"
	m2.ProcessRSSBytes = sql.NullInt64{Int64: 555, Valid: true}
	// sampled_at 与 seed 相同（1799999999000）。
	if err := r.Upsert(ctx, m2); err != nil {
		t.Fatalf("equal-time upsert: %v", err)
	}

	got := mustListOne(t, r, ctx)
	if got.HostID != "server-b" {
		t.Errorf("HostID = %q, want server-b（相等 sampled_at 应允许覆盖）", got.HostID)
	}
	if got.ProcessRSSBytes.Int64 != 555 {
		t.Errorf("RSS = %d, want 555", got.ProcessRSSBytes.Int64)
	}
}

// TestUpsert_OlderSampleDoesNotOverwrite 旧 sampled_at 的样本不应覆盖已写入的
// 新样本（防重试或时钟回退）。所有字段都必须保留新样本的值。
func TestUpsert_OlderSampleDoesNotOverwrite(t *testing.T) {
	r := newSQLiteRepo(t)
	ctx := context.Background()

	newer := sample("r1")
	newer.SampledAt = time.UnixMilli(1799999999999)
	if err := r.Upsert(ctx, newer); err != nil {
		t.Fatalf("newer upsert: %v", err)
	}

	older := sample("r1")
	older.SampledAt = time.UnixMilli(1799999999000)
	older.HostID = "wrong-host"
	older.Hostname = "Wrong"
	older.ProcessRSSBytes = sql.NullInt64{Int64: 999, Valid: true}
	older.CPUUsagePercent = sql.NullFloat64{Float64: 99.99, Valid: true}
	older.CPUCores = sql.NullInt64{Int64: 99, Valid: true}
	older.MemoryTotalBytes = sql.NullInt64{Int64: 999 << 30, Valid: true}
	older.MemoryUsedBytes = sql.NullInt64{Int64: 999 << 30, Valid: true}
	older.MemoryUsagePercent = sql.NullFloat64{Float64: 99.99, Valid: true}
	if err := r.Upsert(ctx, older); err != nil {
		t.Fatalf("older upsert: %v", err)
	}

	got := mustListOne(t, r, ctx)
	if got.SampledAt.UnixMilli() != 1799999999999 {
		t.Errorf("SampledAt = %d, want newer 1799999999999", got.SampledAt.UnixMilli())
	}
	if got.HostID != "server-a" {
		t.Errorf("HostID = %q, want server-a", got.HostID)
	}
	if got.Hostname != "Server-A" {
		t.Errorf("Hostname = %q", got.Hostname)
	}
	if got.ProcessRSSBytes.Int64 != 1<<30 {
		t.Errorf("RSS = %d, want 1<<30", got.ProcessRSSBytes.Int64)
	}
	if got.CPUUsagePercent.Float64 != 42.5 {
		t.Errorf("CPU = %v", got.CPUUsagePercent.Float64)
	}
	if got.CPUCores.Int64 != 8 {
		t.Errorf("Cores = %d", got.CPUCores.Int64)
	}
	if got.MemoryTotalBytes.Int64 != 32<<30 {
		t.Errorf("MemTotal = %d", got.MemoryTotalBytes.Int64)
	}
	if got.MemoryUsedBytes.Int64 != 20<<30 {
		t.Errorf("MemUsed = %d", got.MemoryUsedBytes.Int64)
	}
	if got.MemoryUsagePercent.Float64 != 62.5 {
		t.Errorf("MemPct = %v", got.MemoryUsagePercent.Float64)
	}
}

// TestUpsert_NullRoundTrip 全 NULL 写入后读回仍为 NULL，不能变成 0。
func TestUpsert_NullRoundTrip(t *testing.T) {
	r := newSQLiteRepo(t)
	ctx := context.Background()

	m := &repo.InstanceMetrics{
		RegID:     "r-null",
		HostID:    "server-a",
		Hostname:  "Server-A",
		SampledAt: time.UnixMilli(1799999999000),
	}
	if err := r.Upsert(ctx, m); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	got := mustListOne(t, r, ctx)
	if got.ProcessRSSBytes.Valid {
		t.Errorf("ProcessRSSBytes.Valid = true, want false")
	}
	if got.CPUUsagePercent.Valid {
		t.Errorf("CPUUsagePercent.Valid = true, want false")
	}
	if got.CPUCores.Valid {
		t.Errorf("CPUCores.Valid = true, want false")
	}
	if got.MemoryTotalBytes.Valid {
		t.Errorf("MemoryTotalBytes.Valid = true, want false")
	}
	if got.MemoryUsedBytes.Valid {
		t.Errorf("MemoryUsedBytes.Valid = true, want false")
	}
	if got.MemoryUsagePercent.Valid {
		t.Errorf("MemoryUsagePercent.Valid = true, want false")
	}
}

// TestListAll_MultipleRows ListAll 能读回多个实例行，各实例行互不污染。
func TestListAll_MultipleRows(t *testing.T) {
	r := newSQLiteRepo(t)
	ctx := context.Background()

	for _, id := range []string{"r1", "r2", "r3"} {
		if err := r.Upsert(ctx, sample(id)); err != nil {
			t.Fatalf("upsert %s: %v", id, err)
		}
	}
	all, err := r.ListAll(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("rows = %d, want 3", len(all))
	}
	seen := map[string]bool{}
	for _, m := range all {
		seen[m.RegID] = true
		if m.HostID != "server-a" {
			t.Errorf("row %s HostID = %q, want server-a", m.RegID, m.HostID)
		}
	}
	for _, id := range []string{"r1", "r2", "r3"} {
		if !seen[id] {
			t.Errorf("missing %s", id)
		}
	}
}

// TestDeleteOrphans_RemovesOnlyOrphans 删除 cluster_members 中已不存在的指标行，
// 保留仍有成员的指标行。返回删除行数。
func TestDeleteOrphans_RemovesOnlyOrphans(t *testing.T) {
	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { sqlxDB.Close() })
	r := NewInstance(sqlxDB, dialect)
	ctx := context.Background()

	now := time.Now()
	for _, id := range []string{"m-keep", "m-gone"} {
		if _, err := sqlxDB.ExecContext(ctx,
			`INSERT INTO cluster_members (reg_id, role, host, port, pid, heartbeat_at, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, "follower", "127.0.0.1", 8080, 1234, now.UnixMilli(), now.UnixMilli()); err != nil {
			t.Fatalf("seed member %s: %v", id, err)
		}
		if err := r.Upsert(ctx, sample(id)); err != nil {
			t.Fatalf("seed metric %s: %v", id, err)
		}
	}
	if err := r.Upsert(ctx, sample("orphan")); err != nil {
		t.Fatalf("seed orphan: %v", err)
	}

	if _, err := sqlxDB.ExecContext(ctx, `DELETE FROM cluster_members WHERE reg_id = ?`, "m-gone"); err != nil {
		t.Fatalf("delete member: %v", err)
	}

	n, err := r.DeleteOrphans(ctx)
	if err != nil {
		t.Fatalf("DeleteOrphans: %v", err)
	}
	if n != 2 {
		t.Errorf("deleted = %d, want 2 (orphan + m-gone)", n)
	}

	all, err := r.ListAll(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) != 1 || all[0].RegID != "m-keep" {
		t.Errorf("remaining = %+v, want only m-keep", all)
	}
}

// TestDeleteOrphans_EmptyMembers 当 cluster_members 为空时，所有指标行都是孤立行。
func TestDeleteOrphans_EmptyMembers(t *testing.T) {
	r := newSQLiteRepo(t)
	ctx := context.Background()
	for _, id := range []string{"x1", "x2"} {
		if err := r.Upsert(ctx, sample(id)); err != nil {
			t.Fatalf("upsert: %v", err)
		}
	}
	n, err := r.DeleteOrphans(ctx)
	if err != nil {
		t.Fatalf("DeleteOrphans: %v", err)
	}
	if n != 2 {
		t.Errorf("deleted = %d, want 2", n)
	}
}

// ---------- SQL capture helpers (no real DB required) ----------
//
// 下列测试通过 buildUpsertQuery / deleteOrphansQuery 直接断言生成的 SQL 文本，
// 用来兜住本地跑不到的 MySQL / PostgreSQL 路径（live MySQL/PG remains unexecuted）。

// TestBuildUpsertQuery_SQLiteAndPostgresTimestampGuard 锁定 SQLite/PG 路径：
//   - 使用 ON CONFLICT(reg_id) DO UPDATE
//   - 用 WHERE excluded.sampled_at >= instance_metrics.sampled_at 实现非递减保护
//   - 涵盖所有 9 个更新列
func TestBuildUpsertQuery_SQLiteAndPostgresTimestampGuard(t *testing.T) {
	for _, d := range []db.Dialect{db.DialectSQLite, db.DialectPostgres} {
		q := buildUpsertQuery(d)
		if !strings.Contains(q, "ON CONFLICT(reg_id) DO UPDATE") {
			t.Errorf("dialect %v: missing ON CONFLICT(reg_id) DO UPDATE:\n%s", d, q)
		}
		if !strings.Contains(q, "WHERE excluded.sampled_at >= instance_metrics.sampled_at") {
			t.Errorf("dialect %v: missing sampled_at guard WHERE:\n%s", d, q)
		}
		// 9 个更新列都要出现。
		for _, col := range upsertUpdateCols {
			if !strings.Contains(q, col+"=excluded."+col) {
				t.Errorf("dialect %v: missing update for %q:\n%s", d, col, q)
			}
		}
	}
}

// TestBuildUpsertQuery_MySQLTimestampGuard 锁定 MySQL 路径：
//   - 使用 ON DUPLICATE KEY UPDATE
//   - 每个更新列都用 IF(VALUES(sampled_at) >= sampled_at, VALUES(c), c) 包装
func TestBuildUpsertQuery_MySQLTimestampGuard(t *testing.T) {
	q := buildUpsertQuery(db.DialectMySQL)
	if !strings.Contains(q, "ON DUPLICATE KEY UPDATE") {
		t.Errorf("missing ON DUPLICATE KEY UPDATE:\n%s", q)
	}
	guard := "IF(VALUES(sampled_at) >= sampled_at"
	if !strings.Contains(q, guard) {
		t.Errorf("missing sampled_at IF guard:\n%s", q)
	}
	for _, col := range upsertUpdateCols {
		want := col + "=IF(VALUES(sampled_at) >= sampled_at, VALUES(" + col + "), " + col + ")"
		if !strings.Contains(q, want) {
			t.Errorf("missing IF-guarded update for %q:\nwant substring: %s\ngot: %s", col, want, q)
		}
	}
}

// TestBuildUpsertQuery_ColumnListMatchesArgs 字段清单与 InsertValues 占位对齐：
// 10 个字段、10 个占位符。
func TestBuildUpsertQuery_ColumnListMatchesArgs(t *testing.T) {
	for _, d := range []db.Dialect{db.DialectSQLite, db.DialectMySQL, db.DialectPostgres} {
		q := buildUpsertQuery(d)
		if !strings.Contains(q, "INSERT INTO instance_metrics") {
			t.Errorf("dialect %v: not INSERT INTO instance_metrics", d)
		}
		// 数 ?, SQLite/MySQL 各 10 个；PG Rebind 前也是 ?。
		if got := strings.Count(q, "?"); got != 10 {
			t.Errorf("dialect %v: placeholder count = %d, want 10\n%s", d, got, q)
		}
	}
}

// TestDeleteOrphansQuery_MembershipSet 锁定孤立清理使用「NOT IN (SELECT reg_id
// FROM cluster_members)」的查询形状 —— 如果错误改成 NOT EXISTS 或用错误来源表，
// 这里会失败。
func TestDeleteOrphansQuery_MembershipSet(t *testing.T) {
	q := deleteOrphansQuery()
	if !strings.Contains(q, "DELETE FROM instance_metrics") {
		t.Errorf("missing DELETE FROM instance_metrics:\n%s", q)
	}
	if !strings.Contains(q, "NOT IN (SELECT reg_id FROM cluster_members)") {
		t.Errorf("missing NOT IN (SELECT reg_id FROM cluster_members):\n%s", q)
	}
}

// TestUpsert_NullMetricArgsArePassedAsNull 验证当 metric 字段为 NULL 时，UPSERT
// 实际把 SQL NULL 写入（而不是 0）。SQLite 真实库往返。
func TestUpsert_NullMetricArgsArePassedAsNull(t *testing.T) {
	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { sqlxDB.Close() })
	r := NewInstance(sqlxDB, dialect)
	ctx := context.Background()

	m := &repo.InstanceMetrics{
		RegID:     "r1",
		HostID:    "h",
		Hostname:  "H",
		SampledAt: time.UnixMilli(1),
	}
	if err := r.Upsert(ctx, m); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	// 用原生 SQL 直接读，确认驱动确实写入了 NULL。
	var rss sql.NullInt64
	var cpu sql.NullFloat64
	var cores sql.NullInt64
	var memT, memU sql.NullInt64
	var memP sql.NullFloat64
	row := sqlxDB.QueryRowContext(ctx,
		`SELECT process_rss_bytes, cpu_usage_percent, cpu_cores,
		        memory_total_bytes, memory_used_bytes, memory_usage_percent
		 FROM instance_metrics WHERE reg_id = ?`, "r1")
	if err := row.Scan(&rss, &cpu, &cores, &memT, &memU, &memP); err != nil {
		t.Fatalf("scan: %v", err)
	}
	if rss.Valid || cpu.Valid || cores.Valid || memT.Valid || memU.Valid || memP.Valid {
		t.Errorf("期待全 NULL, 实际 %+v %v %v %v %v %v", rss, cpu, cores, memT, memU, memP)
	}
}

// ---------- test utilities ----------

func mustListOne(t *testing.T, r repo.InstanceMetricRepo, ctx context.Context) *repo.InstanceMetrics {
	t.Helper()
	all, err := r.ListAll(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) != 1 {
		t.Fatalf("rows = %d, want 1", len(all))
	}
	return all[0]
}

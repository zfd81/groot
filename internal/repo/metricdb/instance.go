// Package metricdb 提供 instance_metrics 表的仓储实现。
//
// 每次 UPSERT 都是一行完整快照：reg_id 是冲突键，覆盖其它所有列；并附
// sampled_at 非递减保护，避免旧样本（重试或时钟回退）覆盖新样本。
//
// SQL 文本构造（buildUpsertQuery / deleteOrphansQuery）从运行时 Exec 中拆出，
// 让单元测试可以在不连真实 MySQL/PostgreSQL 的前提下，断言三方言生成的 SQL
// 形状（含 sampled_at 时间戳守卫与完整列清单）。
package metricdb

import (
	"context"
	"database/sql"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/zfd81/groot/internal/db"
	"github.com/zfd81/groot/internal/repo"
)

type instanceMetricRepo struct {
	db      *sqlx.DB
	dialect db.Dialect
}

// NewInstance 构造 InstanceMetricRepo。三方言共用同一实现，UPSERT 后缀由
// db.Dialect 提供：SQLite/PostgreSQL 使用 ON CONFLICT(reg_id) DO UPDATE，
// MySQL 使用 ON DUPLICATE KEY UPDATE。
func NewInstance(sqlxDB *sqlx.DB, dialect db.Dialect) repo.InstanceMetricRepo {
	return &instanceMetricRepo{db: sqlxDB, dialect: dialect}
}

// upsertUpdateCols 是 UPSERT 时被覆盖的所有列（不含 reg_id，它是冲突键）。
// 顺序与 INSERT 列清单保持一致，便于审阅 SQL。
var upsertUpdateCols = []string{
	"host_id", "hostname",
	"process_rss_bytes",
	"cpu_usage_percent", "cpu_cores",
	"memory_total_bytes", "memory_used_bytes", "memory_usage_percent",
	"sampled_at",
}

// insertColumnList 是 INSERT 语句的列清单；占位符数量必须与之相等。
const insertColumnList = `reg_id, host_id, hostname,
			process_rss_bytes,
			cpu_usage_percent, cpu_cores,
			memory_total_bytes, memory_used_bytes, memory_usage_percent,
			sampled_at`

// insertPlaceholders 与 insertColumnList 一一对应（10 列）。
const insertPlaceholders = `?, ?, ?, ?, ?, ?, ?, ?, ?, ?`

// buildUpsertQuery 返回方言特定的 UPSERT SQL 文本（带 ? 占位，调用方负责
// Rebind）。
//
// sampled_at 非递减保护：
//   - SQLite/PostgreSQL：ON CONFLICT DO UPDATE ... WHERE excluded.sampled_at >= instance_metrics.sampled_at
//   - MySQL：每个更新列都用 IF(VALUES(sampled_at) >= sampled_at, VALUES(c), c) 包装
//
// 两条路径在 sampled_at 相等时都允许覆盖（last-writer-wins）。
func buildUpsertQuery(d db.Dialect) string {
	if d == db.DialectMySQL {
		sets := ""
		for i, c := range upsertUpdateCols {
			if i > 0 {
				sets += ", "
			}
			sets += c + "=IF(VALUES(sampled_at) >= sampled_at, VALUES(" + c + "), " + c + ")"
		}
		return `INSERT INTO instance_metrics (` + insertColumnList + `)
			VALUES (` + insertPlaceholders + `)
			ON DUPLICATE KEY UPDATE ` + sets
	}
	suffix := d.UpsertSuffix("reg_id", upsertUpdateCols...)
	return `INSERT INTO instance_metrics (` + insertColumnList + `)
			VALUES (` + insertPlaceholders + `) ` + suffix +
		` WHERE excluded.sampled_at >= instance_metrics.sampled_at`
}

// deleteOrphansQuery 返回孤立指标清理 SQL。形状必须是：
//
//	DELETE FROM instance_metrics
//	 WHERE reg_id NOT IN (SELECT reg_id FROM cluster_members)
//
// 当 cluster_members 为空时，NOT IN 空集对所有非 NULL reg_id 都成立，因此
// 所有指标行都会被清掉。
func deleteOrphansQuery() string {
	return `DELETE FROM instance_metrics
		 WHERE reg_id NOT IN (SELECT reg_id FROM cluster_members)`
}

func (r *instanceMetricRepo) Upsert(ctx context.Context, m *repo.InstanceMetrics) error {
	args := []interface{}{
		m.RegID, m.HostID, m.Hostname,
		m.ProcessRSSBytes,
		m.CPUUsagePercent, m.CPUCores,
		m.MemoryTotalBytes, m.MemoryUsedBytes, m.MemoryUsagePercent,
		m.SampledAt.UnixMilli(),
	}
	q := r.db.Rebind(buildUpsertQuery(r.dialect))
	_, err := r.db.ExecContext(ctx, q, args...)
	return err
}

type instanceMetricRow struct {
	RegID    string `db:"reg_id"`
	HostID   string `db:"host_id"`
	Hostname string `db:"hostname"`

	ProcessRSSBytes    sql.NullInt64   `db:"process_rss_bytes"`
	CPUUsagePercent    sql.NullFloat64 `db:"cpu_usage_percent"`
	CPUCores           sql.NullInt64   `db:"cpu_cores"`
	MemoryTotalBytes   sql.NullInt64   `db:"memory_total_bytes"`
	MemoryUsedBytes    sql.NullInt64   `db:"memory_used_bytes"`
	MemoryUsagePercent sql.NullFloat64 `db:"memory_usage_percent"`

	SampledAtMs int64 `db:"sampled_at"`
}

func rowToInstanceMetrics(row instanceMetricRow) *repo.InstanceMetrics {
	return &repo.InstanceMetrics{
		RegID:              row.RegID,
		HostID:             row.HostID,
		Hostname:           row.Hostname,
		ProcessRSSBytes:    row.ProcessRSSBytes,
		CPUUsagePercent:    row.CPUUsagePercent,
		CPUCores:           row.CPUCores,
		MemoryTotalBytes:   row.MemoryTotalBytes,
		MemoryUsedBytes:    row.MemoryUsedBytes,
		MemoryUsagePercent: row.MemoryUsagePercent,
		SampledAt:          time.UnixMilli(row.SampledAtMs),
	}
}

func (r *instanceMetricRepo) ListAll(ctx context.Context) ([]*repo.InstanceMetrics, error) {
	var rows []instanceMetricRow
	if err := r.db.SelectContext(ctx, &rows,
		`SELECT reg_id, host_id, hostname,
				process_rss_bytes,
				cpu_usage_percent, cpu_cores,
				memory_total_bytes, memory_used_bytes, memory_usage_percent,
				sampled_at
		 FROM instance_metrics`); err != nil {
		return nil, err
	}
	out := make([]*repo.InstanceMetrics, len(rows))
	for i, row := range rows {
		out[i] = rowToInstanceMetrics(row)
	}
	return out, nil
}

func (r *instanceMetricRepo) DeleteOrphans(ctx context.Context) (int, error) {
	q := r.db.Rebind(deleteOrphansQuery())
	res, err := r.db.ExecContext(ctx, q)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

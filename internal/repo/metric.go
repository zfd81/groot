// internal/repo/metric.go
package repo

import (
	"context"
	"database/sql"
	"time"
)

// InstanceMetrics 是 instance_metrics 表的一行：实例身份 + 本实例的进程 RSS +
// 实例所观察到的所在主机的指标 + 采样时间。所有指标列都可空（采集失败时写
// NULL，不伪造 0），身份列不可空。
//
// 主机身份以原始字符串形式（HostID/Hostname）保存在这里，避免引入对
// internal/monitoring 包的依赖（repo 不应反向依赖使用它的 monitoring 包）。
type InstanceMetrics struct {
	RegID    string
	HostID   string
	Hostname string

	// 实例自身进程 RSS，单位字节。
	ProcessRSSBytes sql.NullInt64

	// 主机指标。
	CPUUsagePercent    sql.NullFloat64
	CPUCores           sql.NullInt64
	MemoryTotalBytes   sql.NullInt64
	MemoryUsedBytes    sql.NullInt64
	MemoryUsagePercent sql.NullFloat64

	SampledAt time.Time
}

// InstanceMetricRepo 管理 instance_metrics 单表：每次 Upsert 都是一行完整
// 快照覆盖写入（不存在历史），ListAll 用于聚合查询，DeleteOrphans 清理已不在
// cluster_members 中的孤立指标行。
type InstanceMetricRepo interface {
	Upsert(ctx context.Context, m *InstanceMetrics) error
	ListAll(ctx context.Context) ([]*InstanceMetrics, error)
	DeleteOrphans(ctx context.Context) (int, error)
}

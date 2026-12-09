package monitoring

import (
	"context"
	"database/sql"
	"math"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/repo"
)

const (
	collectorInterval  = 3 * time.Second
	memberAliveWindow  = 7 * time.Second
	collectorTimeout   = 5 * time.Second
	collectorStopGrace = 250 * time.Millisecond
	orphanInterval     = time.Minute
	failureLogWindow   = time.Minute
)

// Collector owns one independent monitoring loop. It has only a read-only
// member view and the single instance_metrics repository; it cannot mutate
// cluster membership, roles, heartbeats, or messages.
type Collector struct {
	members  MemberLister
	metrics  repo.InstanceMetricRepo
	sampler  Sampler
	selfID   func() string
	identity HostIdentity
	log      *logger.Logger

	mu          sync.Mutex
	cancel      context.CancelFunc
	done        chan struct{}
	stopTimeout time.Duration

	lastOrphanCleanup time.Time
	lastFailureLog    map[string]time.Time
}

func NewCollector(members MemberLister, metrics repo.InstanceMetricRepo, sampler Sampler,
	selfID func() string, identity HostIdentity, log *logger.Logger) *Collector {
	return &Collector{members: members, metrics: metrics, sampler: sampler, selfID: selfID,
		identity: identity, log: log, stopTimeout: collectorTimeout + collectorStopGrace,
		lastFailureLog: make(map[string]time.Time)}
}

// Start launches exactly one sequential loop: an immediate round followed by a
// three-second ticker. A slow round delays the next tick instead of overlapping.
func (c *Collector) Start(parent context.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	c.cancel = cancel
	c.done = make(chan struct{})
	done := c.done
	go func() {
		defer close(done)
		c.collectOnce(ctx, time.Now())
		ticker := time.NewTicker(collectorInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				c.collectOnce(ctx, now)
			}
		}
	}()
}

// Stop cancels the loop and waits for a cooperative in-flight round. An
// uncooperative system or repository call is abandoned at the shutdown bound.
func (c *Collector) Stop() {
	c.mu.Lock()
	cancel, done, timeout := c.cancel, c.done, c.stopTimeout
	c.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		c.log.Error("监控采集停止超时",
			zap.String("host_id", c.identity.HostID), zap.String("reg_id", c.selfID()),
			zap.Duration("timeout", timeout))
	}
}

func (c *Collector) collectOnce(parent context.Context, now time.Time) {
	ctx, cancel := context.WithTimeout(parent, collectorTimeout)
	defer cancel()
	defer func() {
		if recovered := recover(); recovered != nil {
			c.logFailure(now, "panic", "监控采集轮次异常", zap.Any("panic", recovered))
		}
	}()

	regID := c.selfID()
	if regID == "" {
		return
	}
	members, err := c.members.ListAll(ctx)
	if err != nil {
		c.logFailure(now, "members", "读取监控成员清单失败", zap.Error(err))
		return
	}
	self := findLiveSelf(members, regID, now)
	if self == nil || self.Pid <= 0 || int64(self.Pid) > math.MaxInt32 {
		return
	}

	// A failed host read is a full-round failure: no sampled_at refresh and no
	// UPSERT. Individual failed fields may remain nil within a partial sample.
	host, hostErr := c.sampler.SampleHost(ctx)
	if hostErr != nil && emptyHostSample(host) {
		c.logFailure(now, "host", "主机指标采集失败，本轮不上报", zap.Error(hostErr))
		return
	}
	process, processErr := c.sampler.SampleProcess(ctx, self.Pid)
	if hostErr != nil {
		c.logFailure(now, "host-partial", "部分主机指标采集失败", zap.Error(hostErr))
	}
	if processErr != nil {
		if process.RSSBytes == nil {
			c.logFailure(now, "process-full", "实例 RSS 采集失败，本轮不上报", zap.Error(processErr))
			return
		}
		c.logFailure(now, "process", "实例 RSS 采集部分失败", zap.Error(processErr))
	}

	metrics := &repo.InstanceMetrics{
		RegID: regID, HostID: c.identity.HostID, Hostname: c.identity.Hostname,
		ProcessRSSBytes: nullUint64(process.RSSBytes),
		CPUUsagePercent: nullFloat64(host.CPUUsagePercent), CPUCores: nullInt(host.CPUCores),
		MemoryTotalBytes: nullUint64(host.MemoryTotalBytes), MemoryUsedBytes: nullUint64(host.MemoryUsedBytes),
		MemoryUsagePercent: nullFloat64(host.MemoryUsagePercent), SampledAt: time.Now(),
	}
	if parent.Err() != nil {
		return
	}
	if err := c.metrics.Upsert(ctx, metrics); err != nil {
		c.logFailure(now, "upsert", "写入实例指标失败", zap.Error(err))
	}

	if c.lastOrphanCleanup.IsZero() || !now.Before(c.lastOrphanCleanup.Add(orphanInterval)) {
		if _, err := c.metrics.DeleteOrphans(ctx); err != nil {
			c.logFailure(now, "orphans", "清理孤立实例指标失败", zap.Error(err))
		}
		// Advance even on failure: a broken cleanup is retried at the low
		// cleanup cadence, not on every three-second sampling round.
		c.lastOrphanCleanup = now
	}
}

func findLiveSelf(members []*Member, regID string, now time.Time) *Member {
	for _, member := range members {
		if member != nil && member.RegID == regID &&
			now.Sub(member.HeartbeatAt) >= 0 && now.Sub(member.HeartbeatAt) < memberAliveWindow {
			return member
		}
	}
	return nil
}

func emptyHostSample(s HostSample) bool {
	return s.CPUUsagePercent == nil && s.CPUCores == nil && s.MemoryTotalBytes == nil &&
		s.MemoryUsedBytes == nil && s.MemoryUsagePercent == nil
}

func nullUint64(v *uint64) sql.NullInt64 {
	if v == nil || *v > math.MaxInt64 {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*v), Valid: true}
}

func nullInt(v *int) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*v), Valid: true}
}

func nullFloat64(v *float64) sql.NullFloat64 {
	if v == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: *v, Valid: true}
}

func (c *Collector) logFailure(now time.Time, key, message string, fields ...zap.Field) {
	if last, ok := c.lastFailureLog[key]; ok && now.Sub(last) >= 0 && now.Sub(last) < failureLogWindow {
		return
	}
	c.lastFailureLog[key] = now
	fields = append(fields, zap.String("host_id", c.identity.HostID), zap.String("reg_id", c.selfID()))
	c.log.Error(message, fields...)
}

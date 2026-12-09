package monitoring

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/zfd81/groot/internal/repo"
)

// --- fakes ---

type fakeMemberLister struct {
	members []*Member
	err     error
	calls   int
}

func (f *fakeMemberLister) ListAll(ctx context.Context) ([]*Member, error) {
	f.calls++
	return f.members, f.err
}

type fakeMetricRepo struct {
	metrics []*repo.InstanceMetrics
	err     error
	calls   int
}

func (f *fakeMetricRepo) ListAll(ctx context.Context) ([]*repo.InstanceMetrics, error) {
	f.calls++
	return f.metrics, f.err
}
func (f *fakeMetricRepo) Upsert(ctx context.Context, m *repo.InstanceMetrics) error {
	return errors.New("not implemented")
}
func (f *fakeMetricRepo) DeleteOrphans(ctx context.Context) (int, error) {
	return 0, errors.New("not implemented")
}

// --- helpers ---

func ni64(v int64) sql.NullInt64     { return sql.NullInt64{Int64: v, Valid: true} }
func nf64(v float64) sql.NullFloat64 { return sql.NullFloat64{Float64: v, Valid: true} }
func nullI64() sql.NullInt64         { return sql.NullInt64{} }
func nullF64() sql.NullFloat64       { return sql.NullFloat64{} }

var baseTime = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

func metricAt(regID, hostID, hostname string, rss int64, sampledAt time.Time) *repo.InstanceMetrics {
	return &repo.InstanceMetrics{
		RegID: regID, HostID: hostID, Hostname: hostname,
		ProcessRSSBytes:    ni64(rss),
		CPUUsagePercent:    nf64(42.5),
		CPUCores:           ni64(8),
		MemoryTotalBytes:   ni64(32_000_000_000),
		MemoryUsedBytes:    ni64(16_000_000_000),
		MemoryUsagePercent: nf64(50.0),
		SampledAt:          sampledAt,
	}
}

func member(regID, role, host string, port, pid int) *Member {
	return &Member{RegID: regID, Role: role, Host: host, Port: port, Pid: pid}
}

// --- tests ---

// TestOverview_BasicShape 验证响应结构：self、server_time、hosts 数组非 null。
func TestOverview_BasicShape(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "leader", "10.0.0.1", 8080, 100),
	}}
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "host-a", "host-a", 1000, now.Add(-time.Second)),
	}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "r1")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if ov.Self != "r1" {
		t.Errorf("Self = %q, want r1", ov.Self)
	}
	if ov.ServerTime != now.UnixMilli() {
		t.Errorf("ServerTime = %d, want %d", ov.ServerTime, now.UnixMilli())
	}
	if ov.Hosts == nil {
		t.Fatal("Hosts must not be nil")
	}
	if len(ov.Hosts) != 1 {
		t.Fatalf("len(Hosts) = %d, want 1", len(ov.Hosts))
	}
}

// TestOverview_CurrentHostFirst 当前主机置顶，其余按 hostname/host_id 升序。
func TestOverview_CurrentHostFirst(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "leader", "10.0.0.1", 8080, 100),
		member("r2", "follower", "10.0.0.2", 8080, 200),
		member("r3", "follower", "10.0.0.3", 8080, 300),
	}}
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "host-b", "host-b", 1000, now.Add(-time.Second)),
		metricAt("r2", "host-a", "host-a", 2000, now.Add(-time.Second)),
		metricAt("r3", "host-c", "host-c", 3000, now.Add(-time.Second)),
	}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "r1") // r1 is on host-b
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(ov.Hosts) != 3 {
		t.Fatalf("len(Hosts) = %d, want 3", len(ov.Hosts))
	}
	// Current host (host-b) first, then alphabetical: host-a, host-c
	wantOrder := []string{"host-b", "host-a", "host-c"}
	for i, want := range wantOrder {
		if ov.Hosts[i].HostID != want {
			t.Errorf("Hosts[%d].HostID = %q, want %q", i, ov.Hosts[i].HostID, want)
		}
	}
	if !ov.Hosts[0].Current {
		t.Error("first host should be current")
	}
	if ov.Hosts[1].Current || ov.Hosts[2].Current {
		t.Error("non-first hosts should not be current")
	}
}

// TestOverview_SortByHostnameThenHostID 非当前主机按 hostname 升序，hostname 相同则 host_id。
func TestOverview_SortByHostnameThenHostID(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "leader", "10.0.0.1", 8080, 100),
		member("r2", "follower", "10.0.0.2", 8080, 200),
		member("r3", "follower", "10.0.0.3", 8080, 300),
	}}
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "id-z", "alpha", 1000, now.Add(-time.Second)),
		metricAt("r2", "id-a", "alpha", 2000, now.Add(-time.Second)),
		metricAt("r3", "id-b", "beta", 3000, now.Add(-time.Second)),
	}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	wantOrder := []string{"id-a", "id-z", "beta"}
	_ = wantOrder
	// No current host (self=""), sort: hostname alpha first (id-a < id-z), then beta
	if ov.Hosts[0].HostID != "id-a" {
		t.Errorf("Hosts[0].HostID = %q, want id-a", ov.Hosts[0].HostID)
	}
	if ov.Hosts[1].HostID != "id-z" {
		t.Errorf("Hosts[1].HostID = %q, want id-z", ov.Hosts[1].HostID)
	}
	if ov.Hosts[2].Hostname != "beta" {
		t.Errorf("Hosts[2].Hostname = %q, want beta", ov.Hosts[2].Hostname)
	}
}

// TestOverview_InstanceRSSDescending 实例按 RSS 降序，未知 RSS 排最后。
func TestOverview_InstanceRSSDescending(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "leader", "10.0.0.1", 8080, 100),
		member("r2", "follower", "10.0.0.1", 8081, 200),
		member("r3", "follower", "10.0.0.1", 8082, 300),
	}}
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "host-a", "host-a", 1000, now.Add(-time.Second)),
		metricAt("r2", "host-a", "host-a", 3000, now.Add(-time.Second)),
		{RegID: "r3", HostID: "host-a", Hostname: "host-a", SampledAt: now.Add(-time.Second)},
	}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(ov.Hosts) != 1 {
		t.Fatalf("len(Hosts) = %d, want 1", len(ov.Hosts))
	}
	insts := ov.Hosts[0].Instances
	if len(insts) != 3 {
		t.Fatalf("len(Instances) = %d, want 3", len(insts))
	}
	// r2 (3000) > r1 (1000) > r3 (unknown)
	if insts[0].RegID != "r2" {
		t.Errorf("Instances[0].RegID = %q, want r2", insts[0].RegID)
	}
	if insts[1].RegID != "r1" {
		t.Errorf("Instances[1].RegID = %q, want r1", insts[1].RegID)
	}
	if insts[2].RegID != "r3" {
		t.Errorf("Instances[2].RegID = %q, want r3 (unknown last)", insts[2].RegID)
	}
}

// TestOverview_UnreportedMembersInUnknownGroup 未上报实例归入"主机归属待确认"。
func TestOverview_UnreportedMembersInUnknownGroup(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "leader", "10.0.0.1", 8080, 100),
		member("r2", "follower", "10.0.0.2", 8080, 200), // no metric
	}}
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "host-a", "host-a", 1000, now.Add(-time.Second)),
	}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(ov.Hosts) != 2 {
		t.Fatalf("len(Hosts) = %d, want 2", len(ov.Hosts))
	}
	// host-a sorts before 主机归属待确认
	if ov.Hosts[1].HostID != PendingHostID {
		t.Errorf("Hosts[1].HostID = %q, want %q", ov.Hosts[1].HostID, PendingHostID)
	}
	if len(ov.Hosts[1].Instances) != 1 || ov.Hosts[1].Instances[0].RegID != "r2" {
		t.Errorf("pending group should contain r2")
	}
	if ov.Hosts[1].Instances[0].Metrics.Status != StatusUnavailable {
		t.Errorf("unreported instance status = %q, want unavailable", ov.Hosts[1].Instances[0].Metrics.Status)
	}
}

// TestOverview_OrphanMetricsIgnored 孤立指标不生成主机或实例。
func TestOverview_OrphanMetricsIgnored(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "leader", "10.0.0.1", 8080, 100),
	}}
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "host-a", "host-a", 1000, now.Add(-time.Second)),
		metricAt("orphan", "host-orphan", "host-orphan", 9999, now.Add(-time.Second)),
	}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(ov.Hosts) != 1 {
		t.Fatalf("len(Hosts) = %d, want 1 (orphan ignored)", len(ov.Hosts))
	}
	if ov.Hosts[0].HostID != "host-a" {
		t.Errorf("Hosts[0].HostID = %q, want host-a", ov.Hosts[0].HostID)
	}
}

// TestOverview_HostMetricLatestSampledAt 同主机取 sampled_at 最新行。
func TestOverview_HostMetricLatestSampledAt(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "leader", "10.0.0.1", 8080, 100),
		member("r2", "follower", "10.0.0.1", 8081, 200),
	}}
	m1 := metricAt("r1", "host-a", "host-a", 1000, now.Add(-5*time.Second))
	m1.CPUUsagePercent = nf64(10.0)
	m2 := metricAt("r2", "host-a", "host-a", 2000, now.Add(-1*time.Second))
	m2.CPUUsagePercent = nf64(90.0)
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{m1, m2}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	host := ov.Hosts[0]
	if host.Metrics.ReporterRegID != "r2" {
		t.Errorf("ReporterRegID = %q, want r2 (latest)", host.Metrics.ReporterRegID)
	}
	if host.Metrics.CPUUsagePercent == nil || *host.Metrics.CPUUsagePercent != 90.0 {
		t.Errorf("CPUUsagePercent should be 90.0 from r2")
	}
}

// TestOverview_HostMetricTieBreakByRegID sampled_at 相同时取 reg_id 小者。
func TestOverview_HostMetricTieBreakByRegID(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{
		member("r2", "leader", "10.0.0.1", 8080, 100),
		member("r1", "follower", "10.0.0.1", 8081, 200),
	}}
	ts := now.Add(-time.Second)
	m2 := metricAt("r2", "host-a", "host-a", 2000, ts)
	m2.CPUUsagePercent = nf64(20.0)
	m1 := metricAt("r1", "host-a", "host-a", 1000, ts)
	m1.CPUUsagePercent = nf64(10.0)
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{m2, m1}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if ov.Hosts[0].Metrics.ReporterRegID != "r1" {
		t.Errorf("ReporterRegID = %q, want r1 (smaller reg_id on tie)", ov.Hosts[0].Metrics.ReporterRegID)
	}
}

// TestOverview_FreshBoundary 10 秒边界为 fresh。
func TestOverview_FreshBoundary(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{member("r1", "leader", "10.0.0.1", 8080, 100)}}
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "host-a", "host-a", 1000, now.Add(-10*time.Second)),
	}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if ov.Hosts[0].Metrics.Status != StatusFresh {
		t.Errorf("status at exactly 10s = %q, want fresh", ov.Hosts[0].Metrics.Status)
	}
}

// TestOverview_StaleBeyond10s 超过 10 秒为 stale。
func TestOverview_StaleBeyond10s(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{member("r1", "leader", "10.0.0.1", 8080, 100)}}
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "host-a", "host-a", 1000, now.Add(-11*time.Second)),
	}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	h := ov.Hosts[0]
	if h.Metrics.Status != StatusStale {
		t.Errorf("status at 11s = %q, want stale", h.Metrics.Status)
	}
	// stale preserves values
	if h.Metrics.CPUUsagePercent == nil {
		t.Error("stale should preserve CPU value")
	}
	if h.Instances[0].Metrics.Status != StatusStale {
		t.Errorf("instance status at 11s = %q, want stale", h.Instances[0].Metrics.Status)
	}
	if h.Instances[0].Metrics.ProcessRSSBytes == nil {
		t.Error("stale instance should preserve RSS value")
	}
}

// TestOverview_FutureBeyond10s 未来超过 10 秒为 unavailable。
func TestOverview_FutureBeyond10s(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{member("r1", "leader", "10.0.0.1", 8080, 100)}}
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "host-a", "host-a", 1000, now.Add(11*time.Second)),
	}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	h := ov.Hosts[0]
	if h.Metrics.Status != StatusUnavailable {
		t.Errorf("status for future+11s = %q, want unavailable", h.Metrics.Status)
	}
	if h.Metrics.CPUUsagePercent != nil {
		t.Error("unavailable host CPU should be null")
	}
	if h.Instances[0].Metrics.Status != StatusUnavailable {
		t.Errorf("instance status for future+11s = %q, want unavailable", h.Instances[0].Metrics.Status)
	}
	if h.Instances[0].Metrics.ProcessRSSBytes != nil {
		t.Error("unavailable instance RSS should be null")
	}
}

// TestOverview_StaleHostWithFreshInstancesOnAnotherHost 通过完整聚合验证主机与实例
// 分别按自身 sampled_at 判定状态；它捕获把主机状态传播到同组实例的实现错误。
func TestOverview_StaleHostWithFreshInstancesOnAnotherHost(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "leader", "10.0.0.1", 8080, 100),
		member("r2", "follower", "10.0.0.2", 8080, 200),
		member("r3", "follower", "10.0.0.2", 8081, 300),
	}}
	svc := NewOverviewService(ml, &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "host-a", "host-a", 1000, now.Add(-15*time.Second)),
		metricAt("r2", "host-b", "host-b", 2000, now),
		metricAt("r3", "host-b", "host-b", 3000, now.Add(-time.Second)),
	}})
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(ov.Hosts) != 2 {
		t.Fatalf("len(Hosts) = %d, want 2", len(ov.Hosts))
	}
	stale, fresh := ov.Hosts[0], ov.Hosts[1]
	if stale.HostID != "host-a" || stale.Metrics.Status != StatusStale {
		t.Errorf("host-a status = %q, want stale", stale.Metrics.Status)
	}
	if stale.Instances[0].Metrics.Status != StatusStale {
		t.Errorf("stale host's instance status = %q, want stale", stale.Instances[0].Metrics.Status)
	}
	if fresh.HostID != "host-b" || fresh.Metrics.Status != StatusFresh {
		t.Errorf("host-b status = %q, want fresh", fresh.Metrics.Status)
	}
	for _, inst := range fresh.Instances {
		if inst.Metrics.Status != StatusFresh {
			t.Errorf("fresh host's instance %s status = %q, want fresh", inst.RegID, inst.Metrics.Status)
		}
	}
}

// TestOverview_FreshestSameHostInstanceDeterminesHostStatus 验证同一主机过期行与
// fresh 行并存时 fresh 行成为主机行；因此该主机为 fresh，过期实例仍独立为 stale。
func TestOverview_FreshestSameHostInstanceDeterminesHostStatus(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "leader", "10.0.0.1", 8080, 100),
		member("r2", "follower", "10.0.0.1", 8081, 200),
	}}
	svc := NewOverviewService(ml, &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "host-a", "stale-reporter", 1000, now.Add(-15*time.Second)),
		metricAt("r2", "host-a", "fresh-reporter", 2000, now),
	}})
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	h := ov.Hosts[0]
	if h.Metrics.Status != StatusFresh || h.Metrics.ReporterRegID != "r2" {
		t.Errorf("host status = %q reporter = %q, want fresh from r2", h.Metrics.Status, h.Metrics.ReporterRegID)
	}
	if h.Hostname != "fresh-reporter" {
		t.Errorf("hostname = %q, want fresh-reporter", h.Hostname)
	}
	for _, inst := range h.Instances {
		want := StatusStale
		if inst.RegID == "r2" {
			want = StatusFresh
		}
		if inst.Metrics.Status != want {
			t.Errorf("instance %s status = %q, want %q", inst.RegID, inst.Metrics.Status, want)
		}
	}
}

func TestOverview_UnavailableSelectedHostPreservesRawTotalForInstances(t *testing.T) {
	now := baseTime
	selected := metricAt("r1", "host-a", "selected-host", 1000, now.Add(11*time.Second))
	selected.MemoryTotalBytes = ni64(32_000)
	fresh := metricAt("r2", "host-a", "other-host", 2000, now)
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "leader", "10.0.0.1", 8080, 100),
		member("r2", "follower", "10.0.0.1", 8081, 200),
	}}
	svc := NewOverviewService(ml, &fakeMetricRepo{metrics: []*repo.InstanceMetrics{selected, fresh}})
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	h := ov.Hosts[0]
	if h.Metrics.Status != StatusUnavailable || h.Metrics.MemoryTotalBytes != nil {
		t.Fatalf("host metrics = %+v, want unavailable with null total", h.Metrics)
	}
	if h.Hostname != "selected-host" {
		t.Errorf("hostname = %q, want selected reporter hostname", h.Hostname)
	}
	for _, inst := range h.Instances {
		if inst.RegID != "r2" {
			continue
		}
		if inst.Metrics.Status != StatusFresh {
			t.Errorf("fresh instance status = %q, want fresh", inst.Metrics.Status)
		}
		if inst.Metrics.MemoryPercent == nil || math.Abs(*inst.Metrics.MemoryPercent-6.25) > 1e-12 {
			t.Errorf("fresh instance memory_percent = %v, want 6.25", inst.Metrics.MemoryPercent)
		}
	}
}

func TestOverview_InvalidSelectedHostPreservesRawTotalForInstances(t *testing.T) {
	now := baseTime
	selected := metricAt("r1", "host-a", "host-a", 1000, now)
	selected.CPUUsagePercent = nf64(-1)
	selected.MemoryTotalBytes = ni64(32_000)
	fresh := metricAt("r2", "host-a", "host-a", 2000, now)
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "leader", "10.0.0.1", 8080, 100),
		member("r2", "follower", "10.0.0.1", 8081, 200),
	}}
	svc := NewOverviewService(ml, &fakeMetricRepo{metrics: []*repo.InstanceMetrics{selected, fresh}})
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if ov.Hosts[0].Metrics.Status != StatusUnavailable {
		t.Errorf("host status = %q, want unavailable", ov.Hosts[0].Metrics.Status)
	}
	for _, inst := range ov.Hosts[0].Instances {
		if inst.RegID == "r2" && (inst.Metrics.MemoryPercent == nil || math.Abs(*inst.Metrics.MemoryPercent-6.25) > 1e-12) {
			t.Errorf("fresh instance memory_percent = %v, want 6.25", inst.Metrics.MemoryPercent)
		}
	}
}

func TestOverview_CurrentPendingHostIsFirst(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "leader", "10.0.0.1", 8080, 100),
		member("r2", "follower", "10.0.0.2", 8080, 200),
	}}
	svc := NewOverviewService(ml, &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "host-a", "host-a", 1000, now),
	}})
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "r2")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(ov.Hosts) != 2 {
		t.Fatalf("len(hosts) = %d, want 2", len(ov.Hosts))
	}
	if ov.Hosts[0].HostID != PendingHostID || !ov.Hosts[0].Current {
		t.Fatalf("first host = %q current=%v, want current pending host", ov.Hosts[0].HostID, ov.Hosts[0].Current)
	}
	if ov.Hosts[1].Current {
		t.Error("reported host must not be current")
	}
}

func TestOverview_CurrentHostNormalSelfPendingOther(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "leader", "10.0.0.1", 8080, 100),
		member("r2", "follower", "10.0.0.2", 8080, 200),
	}}
	svc := NewOverviewService(ml, &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "host-a", "host-a", 1000, now),
	}})
	svc.now = func() time.Time { return now }

	// self is r1 (normal host), r2 is pending — normal host must be current, pending must not.
	ov, err := svc.Snapshot(context.Background(), "r1")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(ov.Hosts) != 2 {
		t.Fatalf("len(hosts) = %d, want 2", len(ov.Hosts))
	}
	// Exactly one current host.
	currentCount := 0
	for _, h := range ov.Hosts {
		if h.Current {
			currentCount++
		}
	}
	if currentCount != 1 {
		t.Fatalf("current host count = %d, want 1", currentCount)
	}
	// Normal current host must be first.
	if !ov.Hosts[0].Current || ov.Hosts[0].HostID != "host-a" {
		t.Fatalf("first host = %q current=%v, want current host-a", ov.Hosts[0].HostID, ov.Hosts[0].Current)
	}
	if ov.Hosts[1].Current {
		t.Error("pending host must not be current when self is on a normal host")
	}
}

func TestOverview_SelfNonMemberPendingRowsNotCurrent(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "leader", "10.0.0.1", 8080, 100),
		member("r2", "follower", "10.0.0.2", 8080, 200),
	}}
	svc := NewOverviewService(ml, &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "host-a", "host-a", 1000, now),
	}})
	svc.now = func() time.Time { return now }

	// self "unknown" is not any member — no host should be current.
	ov, err := svc.Snapshot(context.Background(), "unknown")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for _, h := range ov.Hosts {
		if h.Current {
			t.Errorf("host %q must not be current for non-member self", h.HostID)
		}
	}
}

func TestOverview_HostMetricValidation(t *testing.T) {
	invalidRows := map[string]func(*repo.InstanceMetrics){
		"all host fields null": func(m *repo.InstanceMetrics) {
			m.CPUUsagePercent = nullF64()
			m.CPUCores = nullI64()
			m.MemoryTotalBytes = nullI64()
			m.MemoryUsedBytes = nullI64()
			m.MemoryUsagePercent = nullF64()
		},
		"negative cpu cores":      func(m *repo.InstanceMetrics) { m.CPUCores = ni64(-1) },
		"negative memory total":   func(m *repo.InstanceMetrics) { m.MemoryTotalBytes = ni64(-1) },
		"negative memory used":    func(m *repo.InstanceMetrics) { m.MemoryUsedBytes = ni64(-1) },
		"negative cpu percent":    func(m *repo.InstanceMetrics) { m.CPUUsagePercent = nf64(-0.1) },
		"cpu percent above 100":   func(m *repo.InstanceMetrics) { m.CPUUsagePercent = nf64(100.1) },
		"cpu percent NaN":         func(m *repo.InstanceMetrics) { m.CPUUsagePercent = nf64(math.NaN()) },
		"cpu percent infinity":    func(m *repo.InstanceMetrics) { m.CPUUsagePercent = nf64(math.Inf(1)) },
		"negative memory percent": func(m *repo.InstanceMetrics) { m.MemoryUsagePercent = nf64(-0.1) },
		"memory percent above 100": func(m *repo.InstanceMetrics) {
			m.MemoryUsagePercent = nf64(100.1)
		},
		"memory percent NaN":      func(m *repo.InstanceMetrics) { m.MemoryUsagePercent = nf64(math.NaN()) },
		"memory percent infinity": func(m *repo.InstanceMetrics) { m.MemoryUsagePercent = nf64(math.Inf(-1)) },
	}
	for name, invalidate := range invalidRows {
		t.Run(name, func(t *testing.T) {
			now := baseTime
			m := metricAt("r1", "host-a", "host-a", 1000, now)
			invalidate(m)
			svc := NewOverviewService(
				&fakeMemberLister{members: []*Member{member("r1", "leader", "10.0.0.1", 8080, 100)}},
				&fakeMetricRepo{metrics: []*repo.InstanceMetrics{m}},
			)
			svc.now = func() time.Time { return now }

			ov, err := svc.Snapshot(context.Background(), "")
			if err != nil {
				t.Fatalf("Snapshot: %v", err)
			}
			h := ov.Hosts[0]
			if h.Metrics.Status != StatusUnavailable {
				t.Errorf("host status = %q, want unavailable", h.Metrics.Status)
			}
			if h.Metrics.ReporterRegID != "r1" || h.Metrics.SampledAt != now.UnixMilli() {
				t.Errorf("reporter = %q sampled_at = %d, want selected row metadata", h.Metrics.ReporterRegID, h.Metrics.SampledAt)
			}
			if h.Metrics.CPUUsagePercent != nil || h.Metrics.CPUCores != nil ||
				h.Metrics.MemoryTotalBytes != nil || h.Metrics.MemoryUsedBytes != nil ||
				h.Metrics.MemoryUsagePercent != nil {
				t.Errorf("unavailable host must null every metric: %+v", h.Metrics)
			}
			if h.Instances[0].Metrics.ProcessRSSBytes == nil || *h.Instances[0].Metrics.ProcessRSSBytes != 1000 {
				t.Errorf("instance RSS = %v, want 1000", h.Instances[0].Metrics.ProcessRSSBytes)
			}
		})
	}
}

// TestOverview_NullMemoryPercentWhenTotalNull 所选主机行 total 为 null 时比例为 null。
func TestOverview_NullMemoryPercentWhenTotalNull(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{member("r1", "leader", "10.0.0.1", 8080, 100)}}
	m := metricAt("r1", "host-a", "host-a", 1000, now.Add(-time.Second))
	m.MemoryTotalBytes = nullI64()
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{m}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if ov.Hosts[0].Instances[0].Metrics.MemoryPercent != nil {
		t.Error("MemoryPercent should be null when host total is null")
	}
}

// TestOverview_NullMemoryPercentWhenTotalZero 所选主机行 total 为 0 时比例为 null。
func TestOverview_NullMemoryPercentWhenTotalZero(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{member("r1", "leader", "10.0.0.1", 8080, 100)}}
	m := metricAt("r1", "host-a", "host-a", 1000, now.Add(-time.Second))
	m.MemoryTotalBytes = ni64(0)
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{m}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if ov.Hosts[0].Instances[0].Metrics.MemoryPercent != nil {
		t.Error("MemoryPercent should be null when host total is zero")
	}
}

// TestOverview_SelfEmptyAllCurrentFalse self 为空时所有 current 为 false。
func TestOverview_SelfEmptyAllCurrentFalse(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "leader", "10.0.0.1", 8080, 100),
		member("r2", "follower", "10.0.0.1", 8081, 200),
	}}
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "host-a", "host-a", 1000, now.Add(-time.Second)),
		metricAt("r2", "host-a", "host-a", 2000, now.Add(-time.Second)),
	}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for _, h := range ov.Hosts {
		if h.Current {
			t.Errorf("host %s should not be current when self is empty", h.HostID)
		}
		for _, inst := range h.Instances {
			if inst.Current {
				t.Errorf("instance %s should not be current when self is empty", inst.RegID)
			}
		}
	}
}

// TestOverview_EmptyMembersNonNilHosts 空成员列表时 hosts 为 [] 而非 null。
func TestOverview_EmptyMembersNonNilHosts(t *testing.T) {
	ml := &fakeMemberLister{members: []*Member{}}
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return baseTime }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	data, err := json.Marshal(ov)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var raw map[string]json.RawMessage
	json.Unmarshal(data, &raw)
	if string(raw["hosts"]) == "null" {
		t.Error("hosts must be [] not null")
	}
}

// TestOverview_EmptyInstancesNonNil Host.Instances 初始化为空时 JSON 序列化为 [] 而非 null。
func TestOverview_EmptyInstancesNonNil(t *testing.T) {
	h := Host{
		HostID:    "host-a",
		Hostname:  "host-a",
		Instances: []Instance{},
	}
	data, err := json.Marshal(h)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if string(raw["instances"]) != "[]" {
		t.Errorf("instances = %s, want []", string(raw["instances"]))
	}
}

// TestOverview_MemberListError 成员读取失败返回错误。
func TestOverview_MemberListError(t *testing.T) {
	ml := &fakeMemberLister{err: errors.New("db error")}
	mr := &fakeMetricRepo{}
	svc := NewOverviewService(ml, mr)

	_, err := svc.Snapshot(context.Background(), "")
	if err == nil {
		t.Fatal("expected error when member list fails")
	}
}

// TestOverview_MetricListError 指标读取失败返回错误。
func TestOverview_MetricListError(t *testing.T) {
	ml := &fakeMemberLister{members: []*Member{member("r1", "leader", "10.0.0.1", 8080, 100)}}
	mr := &fakeMetricRepo{err: errors.New("db error")}
	svc := NewOverviewService(ml, mr)

	_, err := svc.Snapshot(context.Background(), "")
	if err == nil {
		t.Fatal("expected error when metric list fails")
	}
}

// TestOverview_ReadsExactlyOnce 每次 Snapshot 各读取一次。
func TestOverview_ReadsExactlyOnce(t *testing.T) {
	ml := &fakeMemberLister{members: []*Member{member("r1", "leader", "10.0.0.1", 8080, 100)}}
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "host-a", "host-a", 1000, baseTime),
	}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return baseTime }

	_, _ = svc.Snapshot(context.Background(), "r1")
	if ml.calls != 1 {
		t.Errorf("MemberLister.ListAll called %d times, want 1", ml.calls)
	}
	if mr.calls != 1 {
		t.Errorf("InstanceMetricRepo.ListAll called %d times, want 1", mr.calls)
	}
}

// TestOverview_CurrentInstanceFlag 当前实例标记正确。
func TestOverview_CurrentInstanceFlag(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "leader", "10.0.0.1", 8080, 100),
		member("r2", "follower", "10.0.0.1", 8081, 200),
	}}
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{
		metricAt("r1", "host-a", "host-a", 1000, now.Add(-time.Second)),
		metricAt("r2", "host-a", "host-a", 2000, now.Add(-time.Second)),
	}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "r2")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	h := ov.Hosts[0]
	if !h.Current {
		t.Error("host should be current")
	}
	for _, inst := range h.Instances {
		if inst.RegID == "r2" && !inst.Current {
			t.Error("r2 should be current instance")
		}
		if inst.RegID == "r1" && inst.Current {
			t.Error("r1 should not be current instance")
		}
	}
}

// TestOverview_EmptyHostsAreJSONEmptyArray 空快照中的 hosts 必须是实际空数组。
func TestOverview_EmptyHostsAreJSONEmptyArray(t *testing.T) {
	ml := &fakeMemberLister{members: []*Member{}}
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return baseTime }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	data, err := json.Marshal(ov)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var raw struct {
		Hosts json.RawMessage `json:"hosts"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := string(raw.Hosts); got != "[]" {
		t.Errorf("hosts = %s, want []", got)
	}
}

func TestOverview_PartialHostMetricsPreserveNullFields(t *testing.T) {
	now := baseTime
	m := metricAt("r1", "host-a", "host-a", 1000, now)
	m.CPUUsagePercent = nullF64()
	m.CPUCores = nullI64()
	m.MemoryUsedBytes = nullI64()
	m.MemoryUsagePercent = nullF64()
	svc := NewOverviewService(
		&fakeMemberLister{members: []*Member{member("r1", "leader", "10.0.0.1", 8080, 100)}},
		&fakeMetricRepo{metrics: []*repo.InstanceMetrics{m}},
	)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	h := ov.Hosts[0]
	if h.Metrics.Status != StatusFresh {
		t.Errorf("status = %q, want fresh", h.Metrics.Status)
	}
	if h.Metrics.MemoryTotalBytes == nil || *h.Metrics.MemoryTotalBytes != 32_000_000_000 {
		t.Errorf("memory total = %v, want 32000000000", h.Metrics.MemoryTotalBytes)
	}
	if h.Metrics.CPUUsagePercent != nil || h.Metrics.CPUCores != nil ||
		h.Metrics.MemoryUsedBytes != nil || h.Metrics.MemoryUsagePercent != nil {
		t.Errorf("unknown host metrics must remain null: %+v", h.Metrics)
	}
}

func TestOverview_MemoryPercentRejectsInvalidTotals(t *testing.T) {
	for _, total := range []int64{-1, 0} {
		if got := memoryPercent(ni64(1000), &total); got != nil {
			t.Errorf("total %d produced memory_percent %v, want nil", total, *got)
		}
	}
}

func TestOverview_NullRSSRetainsFreshAndStaleInstanceSamples(t *testing.T) {
	now := baseTime
	for _, tt := range []struct {
		name      string
		sampledAt time.Time
		status    string
	}{
		{name: "fresh", sampledAt: now.Add(-time.Second), status: StatusFresh},
		{name: "stale", sampledAt: now.Add(-time.Minute), status: StatusStale},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := metricAt("r1", "host-a", "host-a", 0, tt.sampledAt)
			m.ProcessRSSBytes = nullI64()
			svc := NewOverviewService(
				&fakeMemberLister{members: []*Member{member("r1", "leader", "10.0.0.1", 8080, 100)}},
				&fakeMetricRepo{metrics: []*repo.InstanceMetrics{m}},
			)
			svc.now = func() time.Time { return now }

			ov, err := svc.Snapshot(context.Background(), "")
			if err != nil {
				t.Fatalf("Snapshot: %v", err)
			}
			got := ov.Hosts[0].Instances[0].Metrics
			if got.Status != tt.status || got.SampledAt != tt.sampledAt.UnixMilli() {
				t.Errorf("status/sampled_at = %q/%d, want %q/%d", got.Status, got.SampledAt, tt.status, tt.sampledAt.UnixMilli())
			}
			if got.ProcessRSSBytes != nil || got.MemoryPercent != nil {
				t.Errorf("NULL RSS and derived percentage must remain null: %+v", got)
			}
		})
	}
}

func TestOverview_InvalidMetricValuesUnavailable(t *testing.T) {
	now := baseTime
	ml := &fakeMemberLister{members: []*Member{member("r1", "leader", "10.0.0.1", 8080, 100)}}
	m := metricAt("r1", "host-a", "host-a", 1000, now.Add(-time.Second))
	m.ProcessRSSBytes = ni64(-1) // invalid negative RSS
	mr := &fakeMetricRepo{metrics: []*repo.InstanceMetrics{m}}
	svc := NewOverviewService(ml, mr)
	svc.now = func() time.Time { return now }

	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	inst := ov.Hosts[0].Instances[0]
	if inst.Metrics.Status != StatusUnavailable {
		t.Errorf("instance with negative RSS status = %q, want unavailable", inst.Metrics.Status)
	}
	if inst.Metrics.ProcessRSSBytes != nil {
		t.Error("negative RSS should be null")
	}
}

//go:build darwin

package monitoring_test

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zfd81/groot/internal/db"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/monitoring"
	"github.com/zfd81/groot/internal/repo"
	"github.com/zfd81/groot/internal/repo/metricdb"
	"github.com/zfd81/groot/internal/repo/monitoringmemberdb"
)

func TestRealCollectorSQLiteOverviewPipeline(t *testing.T) {
	if testing.Short() {
		t.Skip("real collector pipeline validation")
	}
	ctx := context.Background()
	helper := exec.Command("sleep", "30")
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = helper.Process.Kill(); _, _ = helper.Process.Wait() }()
	time.Sleep(50 * time.Millisecond)

	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer sqlxDB.Close()
	now := time.Now()
	_, err = sqlxDB.ExecContext(ctx, `INSERT INTO cluster_members
		(reg_id, role, host, port, pid, heartbeat_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"real-worker", "leader", "127.0.0.1", 8080, helper.Process.Pid, now.UnixMilli(), now.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	members := monitoringmemberdb.New(sqlxDB, dialect)
	metrics := metricdb.NewInstance(sqlxDB, dialect)
	identity := monitoring.ResolveHostIdentity("127.0.0.1", os.Hostname)
	observedLog, logEntries := logger.NewObserved()
	collector := monitoring.NewCollector(members, metrics, monitoring.NewGopsutilSampler(), func() string { return "real-worker" }, identity, observedLog)
	collectorCtx, stopCollector := context.WithCancel(ctx)
	collector.Start(collectorCtx)
	defer func() { stopCollector(); collector.Stop() }()
	waitForMetricRows(t, metrics, 1)

	rows, err := metrics.ListAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("first round metric rows = %d, want 1", len(rows))
	}
	first := rows[0]
	if first.CPUUsagePercent.Valid {
		t.Fatalf("first CPU was persisted as %v, want SQL NULL", first.CPUUsagePercent.Float64)
	}
	if !first.ProcessRSSBytes.Valid || first.ProcessRSSBytes.Int64 <= 0 {
		t.Fatalf("first RSS = %+v", first.ProcessRSSBytes)
	}
	if !first.MemoryTotalBytes.Valid || !first.MemoryUsedBytes.Valid || !first.MemoryUsagePercent.Valid || !first.CPUCores.Valid {
		t.Fatalf("known host fields were lost: %+v", first)
	}

	// Keep membership alive without involving or rewriting the original heartbeat code.
	time.Sleep(3200 * time.Millisecond)
	secondNow := time.Now()
	if _, err := sqlxDB.ExecContext(ctx, `UPDATE cluster_members SET heartbeat_at=? WHERE reg_id='real-worker'`, secondNow.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	waitForMetricCPU(t, metrics, secondNow)
	stopCollector()
	collector.Stop()
	if entries := logEntries.All(); len(entries) != 0 {
		t.Fatalf("real collector logged sampling/write errors: %+v", entries)
	}
	rows, err = metrics.ListAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("second round accumulated %d rows, want one UPSERT row", len(rows))
	}
	second := rows[0]
	if !second.CPUUsagePercent.Valid || second.CPUUsagePercent.Float64 < 0 || second.CPUUsagePercent.Float64 > 100 {
		t.Fatalf("second CPU = %+v, want measured value", second.CPUUsagePercent)
	}
	if !second.SampledAt.After(first.SampledAt) {
		t.Fatalf("sample time did not advance: %s -> %s", first.SampledAt, second.SampledAt)
	}
	if second.SampledAt.Before(secondNow) {
		t.Fatalf("sample time %s predates sampling round %s", second.SampledAt, secondNow)
	}
	psAfter := commandRSS(t, strconv.Itoa(helper.Process.Pid))
	if !second.ProcessRSSBytes.Valid || second.ProcessRSSBytes.Int64 != int64(psAfter) {
		t.Fatalf("persisted RSS=%d, independent ps=%d (first round=%d)", second.ProcessRSSBytes.Int64, psAfter, first.ProcessRSSBytes.Int64)
	}

	overviewService := monitoring.NewOverviewService(members, metrics)
	overview, err := overviewService.Snapshot(ctx, "real-worker")
	if err != nil {
		t.Fatal(err)
	}
	if len(overview.Hosts) != 1 || overview.Hosts[0].InstanceCount != 1 || len(overview.Hosts[0].Instances) != 1 {
		t.Fatalf("unexpected overview: %+v", overview)
	}
	host := overview.Hosts[0]
	instance := host.Instances[0]
	if overview.Self != "real-worker" || overview.ServerTime <= 0 || host.HostID != identity.HostID || host.Hostname != identity.Hostname ||
		instance.RegID != "real-worker" || instance.HostID != identity.HostID || instance.Address != "127.0.0.1:8080" || instance.Role != "leader" {
		t.Fatalf("overview identity fields differ: overview=%+v host=%+v instance=%+v", overview, host, instance)
	}
	if !host.Current || !instance.Current || host.Metrics.Status != monitoring.StatusFresh || instance.Metrics.Status != monitoring.StatusFresh {
		t.Fatalf("current/fresh flags wrong: %+v", host)
	}
	if instance.Pid != helper.Process.Pid || instance.Metrics.ProcessRSSBytes == nil || *instance.Metrics.ProcessRSSBytes != second.ProcessRSSBytes.Int64 {
		t.Fatalf("overview RSS/PID differs from persisted sample: %+v", instance)
	}
	if host.Metrics.CPUUsagePercent == nil || *host.Metrics.CPUUsagePercent != second.CPUUsagePercent.Float64 {
		t.Fatalf("overview CPU differs from persisted sample: %+v", host.Metrics)
	}
	if host.Metrics.CPUCores == nil || *host.Metrics.CPUCores != second.CPUCores.Int64 ||
		host.Metrics.MemoryTotalBytes == nil || *host.Metrics.MemoryTotalBytes != second.MemoryTotalBytes.Int64 ||
		host.Metrics.MemoryUsedBytes == nil || *host.Metrics.MemoryUsedBytes != second.MemoryUsedBytes.Int64 ||
		host.Metrics.MemoryUsagePercent == nil || *host.Metrics.MemoryUsagePercent != second.MemoryUsagePercent.Float64 {
		t.Fatalf("overview host metrics differ from persisted sample: %+v vs %+v", host.Metrics, second)
	}
	if host.Metrics.SampledAt != second.SampledAt.UnixMilli() || instance.Metrics.SampledAt != second.SampledAt.UnixMilli() || host.Metrics.ReporterRegID != "real-worker" {
		t.Fatalf("overview timestamps/reporter differ: host=%+v instance=%+v", host.Metrics, instance.Metrics)
	}
	wantPercent := float64(second.ProcessRSSBytes.Int64) / float64(second.MemoryTotalBytes.Int64) * 100
	if instance.Metrics.MemoryPercent == nil || math.Abs(*instance.Metrics.MemoryPercent-wantPercent) > 1e-12 {
		t.Fatalf("memory percent = %v, want %.12f", instance.Metrics.MemoryPercent, wantPercent)
	}
	encoded, err := json.Marshal(overview)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("pipeline: rows=1 cpu=%.2f%% rss=%d total=%d used=%d rss-percent=%.8f%% sampled-at=%s", second.CPUUsagePercent.Float64, second.ProcessRSSBytes.Int64, second.MemoryTotalBytes.Int64, second.MemoryUsedBytes.Int64, *instance.Metrics.MemoryPercent, second.SampledAt.Format(time.RFC3339Nano))
	t.Logf("overview-json=%s", encoded)

	var count int
	if err := sqlxDB.Get(&count, `SELECT COUNT(*) FROM instance_metrics WHERE reg_id='real-worker'`); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("raw SQL count = %d, want 1", count)
	}
}

func TestStableProcessRSSMatchesPS(t *testing.T) {
	if testing.Short() {
		t.Skip("real process RSS validation")
	}
	helper := exec.Command("sleep", "30")
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = helper.Process.Kill(); _, _ = helper.Process.Wait() }()
	time.Sleep(50 * time.Millisecond)
	pid := strconv.Itoa(helper.Process.Pid)
	before := commandRSS(t, pid)
	sample, err := monitoring.NewGopsutilSampler().SampleProcess(context.Background(), helper.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	after := commandRSS(t, pid)
	if before != after || sample.RSSBytes == nil || *sample.RSSBytes != before {
		t.Fatalf("RSS sample=%v ps-before=%d ps-after=%d", sample.RSSBytes, before, after)
	}
	t.Logf("PID %s: sampler=%d ps=%d bytes", pid, *sample.RSSBytes, before)
}

func commandRSS(t *testing.T, pid string) uint64 {
	t.Helper()
	output, err := exec.Command("ps", "-p", pid, "-o", "rss=").Output()
	if err != nil {
		t.Fatal(err)
	}
	pages, err := strconv.ParseUint(strings.TrimSpace(string(output)), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return pages * 1024
}

func waitForMetricRows(t *testing.T, metrics interface {
	ListAll(context.Context) ([]*repo.InstanceMetrics, error)
}, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rows, err := metrics.ListAll(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) >= want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("metric rows did not reach %d", want)
}

func waitForMetricCPU(t *testing.T, metrics interface {
	ListAll(context.Context) ([]*repo.InstanceMetrics, error)
}, after time.Time) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rows, err := metrics.ListAll(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 1 && rows[0].CPUUsagePercent.Valid && rows[0].SampledAt.After(after) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("second real collector round did not persist a measured CPU sample")
}

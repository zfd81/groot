package monitoring

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap/zapcore"

	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/repo"
)

type collectorMemberLister struct {
	members []*Member
	err     error
	calls   int
}

func (l *collectorMemberLister) ListAll(context.Context) ([]*Member, error) {
	l.calls++
	return l.members, l.err
}

type collectorSampler struct {
	host         HostSample
	hostErr      error
	process      ProcessSample
	processErr   error
	hostCalls    atomic.Int32
	processCalls atomic.Int32
	pids         []int
	panics       atomic.Bool
}

func (s *collectorSampler) SampleHost(context.Context) (HostSample, error) {
	s.hostCalls.Add(1)
	if s.panics.Load() {
		panic("host sampler panic")
	}
	return s.host, s.hostErr
}

func (s *collectorSampler) SampleProcess(_ context.Context, pid int) (ProcessSample, error) {
	s.processCalls.Add(1)
	s.pids = append(s.pids, pid)
	return s.process, s.processErr
}

type collectorMetricRepo struct {
	upserts      []*repo.InstanceMetrics
	upsertErr    error
	orphanCalls  int
	orphanErr    error
	upsertCalled chan struct{}
	mu           sync.Mutex
}

func newCollectorMetricRepo() *collectorMetricRepo {
	return &collectorMetricRepo{upsertCalled: make(chan struct{}, 20)}
}

func (r *collectorMetricRepo) Upsert(_ context.Context, m *repo.InstanceMetrics) error {
	r.mu.Lock()
	r.upserts = append(r.upserts, m)
	r.mu.Unlock()
	select {
	case r.upsertCalled <- struct{}{}:
	default:
	}
	return r.upsertErr
}

func (r *collectorMetricRepo) ListAll(context.Context) ([]*repo.InstanceMetrics, error) {
	return nil, nil
}

func (r *collectorMetricRepo) DeleteOrphans(context.Context) (int, error) {
	r.orphanCalls++
	return 0, r.orphanErr
}

func testHostSample() HostSample {
	cpu, cores, total, used, percent := 42.5, 8, uint64(16000), uint64(8000), 50.0
	return HostSample{CPUUsagePercent: &cpu, CPUCores: &cores, MemoryTotalBytes: &total,
		MemoryUsedBytes: &used, MemoryUsagePercent: &percent}
}

func testCollector(members MemberLister, metrics repo.InstanceMetricRepo, sampler Sampler, selfID func() string) *Collector {
	return NewCollector(members, metrics, sampler, selfID,
		HostIdentity{HostID: "server-a", Hostname: "Server-A"}, logger.NewNop())
}

func liveSelf(now time.Time) *Member {
	return &Member{RegID: "self", Role: "leader", Pid: 1234, HeartbeatAt: now.Add(-time.Second)}
}

func TestCollectorCollectsCompleteSnapshotWithOneUpsert(t *testing.T) {
	now := time.UnixMilli(10000)
	members := &collectorMemberLister{members: []*Member{liveSelf(now),
		{RegID: "peer", Pid: 9999, HeartbeatAt: now}}}
	sampler := &collectorSampler{host: testHostSample(), process: ProcessSample{RSSBytes: ptrUint64(4096)}}
	metrics := newCollectorMetricRepo()
	c := testCollector(members, metrics, sampler, func() string { return "self" })

	c.collectOnce(context.Background(), now)

	if sampler.hostCalls.Load() != 1 || sampler.processCalls.Load() != 1 {
		t.Fatalf("host/process calls = %d/%d, want 1/1", sampler.hostCalls.Load(), sampler.processCalls.Load())
	}
	if len(sampler.pids) != 1 || sampler.pids[0] != 1234 {
		t.Errorf("sampled PIDs = %v, want only self PID 1234", sampler.pids)
	}
	if len(metrics.upserts) != 1 {
		t.Fatalf("upserts = %d, want exactly one despite two live members", len(metrics.upserts))
	}
	got := metrics.upserts[0]
	if got.RegID != "self" || got.HostID != "server-a" || got.Hostname != "Server-A" {
		t.Errorf("identity = %#v", got)
	}
	if !got.ProcessRSSBytes.Valid || got.ProcessRSSBytes.Int64 != 4096 ||
		!got.CPUUsagePercent.Valid || got.CPUUsagePercent.Float64 != 42.5 ||
		!got.CPUCores.Valid || got.CPUCores.Int64 != 8 ||
		!got.MemoryTotalBytes.Valid || got.MemoryTotalBytes.Int64 != 16000 ||
		!got.MemoryUsedBytes.Valid || got.MemoryUsedBytes.Int64 != 8000 ||
		!got.MemoryUsagePercent.Valid || got.MemoryUsagePercent.Float64 != 50 ||
		got.SampledAt.Before(time.Now().Add(-time.Second)) || got.SampledAt.After(time.Now()) {
		t.Errorf("incomplete snapshot = %#v", got)
	}
	if metrics.orphanCalls != 1 {
		t.Errorf("initial orphan cleanup calls = %d, want 1", metrics.orphanCalls)
	}
}

func TestCollectorSkipsMissingExpiredOrEmptySelf(t *testing.T) {
	now := time.UnixMilli(10000)
	tests := []struct {
		name    string
		selfID  string
		members []*Member
	}{
		{name: "empty self ID", selfID: "", members: []*Member{liveSelf(now)}},
		{name: "missing self", selfID: "self", members: []*Member{{RegID: "other", Pid: 1, HeartbeatAt: now}}},
		{name: "expired self", selfID: "self", members: []*Member{{RegID: "self", Pid: 1, HeartbeatAt: now.Add(-7 * time.Second)}}},
		{name: "invalid self PID", selfID: "self", members: []*Member{{RegID: "self", Pid: 0, HeartbeatAt: now}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sampler := &collectorSampler{host: testHostSample()}
			metrics := newCollectorMetricRepo()
			c := testCollector(&collectorMemberLister{members: tt.members}, metrics, sampler,
				func() string { return tt.selfID })
			c.collectOnce(context.Background(), now)
			if len(metrics.upserts) != 0 || sampler.hostCalls.Load() != 0 || sampler.processCalls.Load() != 0 {
				t.Errorf("unexpected sampling or write: upserts=%d host=%d process=%d",
					len(metrics.upserts), sampler.hostCalls.Load(), sampler.processCalls.Load())
			}
		})
	}
}

func TestCollectorListFailureSkipsRound(t *testing.T) {
	sampler := &collectorSampler{host: testHostSample()}
	metrics := newCollectorMetricRepo()
	c := testCollector(&collectorMemberLister{err: errors.New("list unavailable")}, metrics, sampler,
		func() string { return "self" })
	c.collectOnce(context.Background(), time.UnixMilli(10000))
	if len(metrics.upserts) != 0 || sampler.hostCalls.Load() != 0 {
		t.Error("member list failure must skip the complete round")
	}
}

func TestCollectorPartialHostFailurePreservesSuccessfulFields(t *testing.T) {
	now := time.UnixMilli(10000)
	host := testHostSample()
	host.CPUUsagePercent = nil
	host.MemoryUsedBytes = nil
	sampler := &collectorSampler{host: host, hostErr: errors.New("two host reads failed"),
		process: ProcessSample{RSSBytes: ptrUint64(123)}}
	metrics := newCollectorMetricRepo()
	c := testCollector(&collectorMemberLister{members: []*Member{liveSelf(now)}}, metrics, sampler,
		func() string { return "self" })
	c.collectOnce(context.Background(), now)
	if len(metrics.upserts) != 1 {
		t.Fatalf("upserts = %d, want partial sample written once", len(metrics.upserts))
	}
	got := metrics.upserts[0]
	if got.CPUUsagePercent.Valid || got.MemoryUsedBytes.Valid {
		t.Errorf("failed host fields became non-NULL: %#v", got)
	}
	if !got.CPUCores.Valid || !got.MemoryTotalBytes.Valid || !got.MemoryUsagePercent.Valid ||
		!got.ProcessRSSBytes.Valid || got.SampledAt.Before(time.Now().Add(-time.Second)) ||
		got.SampledAt.After(time.Now()) {
		t.Errorf("successful partial fields were discarded: %#v", got)
	}
}

func TestCollectorProcessFailureSkipsWriteWithoutOverwritingHost(t *testing.T) {
	now := time.UnixMilli(10000)
	sampler := &collectorSampler{host: testHostSample(), processErr: errors.New("one process field failed")}
	metrics := newCollectorMetricRepo()
	c := testCollector(&collectorMemberLister{members: []*Member{liveSelf(now)}}, metrics, sampler,
		func() string { return "self" })
	c.collectOnce(context.Background(), now)
	if len(metrics.upserts) != 0 {
		t.Fatalf("full process read failure must not UPSERT host-only data; upserts=%d", len(metrics.upserts))
	}
}

func TestCollectorFullReadFailureSkipsWriteAndDoesNotRefreshSampledAt(t *testing.T) {
	now := time.UnixMilli(10000)
	metrics := newCollectorMetricRepo()
	initial := &repo.InstanceMetrics{RegID: "self", SampledAt: now.Add(-time.Hour),
		ProcessRSSBytes: sql.NullInt64{Int64: 77, Valid: true}}
	metrics.upserts = []*repo.InstanceMetrics{initial}
	c := testCollector(&collectorMemberLister{members: []*Member{liveSelf(now)}}, metrics,
		&collectorSampler{hostErr: errors.New("all host reads failed")}, func() string { return "self" })
	c.collectOnce(context.Background(), now)
	if len(metrics.upserts) != 1 {
		t.Fatalf("full host read failure must not UPSERT; upserts=%d", len(metrics.upserts))
	}
	if !metrics.upserts[0].SampledAt.Equal(initial.SampledAt) || metrics.upserts[0].ProcessRSSBytes.Int64 != 77 {
		t.Error("old sample changed on full read failure")
	}
}

func TestCollectorUpsertFailureDoesNotRetryInSameRound(t *testing.T) {
	now := time.UnixMilli(10000)
	metrics := newCollectorMetricRepo()
	metrics.upsertErr = errors.New("write unavailable")
	c := testCollector(&collectorMemberLister{members: []*Member{liveSelf(now)}}, metrics,
		&collectorSampler{host: testHostSample()}, func() string { return "self" })
	c.collectOnce(context.Background(), now)
	if len(metrics.upserts) != 1 {
		t.Errorf("upserts = %d, want one attempted write and no hidden retry", len(metrics.upserts))
	}
}

func TestCollectorCleansOrphansOncePerMinute(t *testing.T) {
	now := time.UnixMilli(10000)
	metrics := newCollectorMetricRepo()
	members := &collectorMemberLister{members: []*Member{liveSelf(now)}}
	c := testCollector(members, metrics,
		&collectorSampler{host: testHostSample()}, func() string { return "self" })
	c.collectOnce(context.Background(), now)
	if metrics.orphanCalls != 1 {
		t.Fatalf("first round cleanup calls = %d, want 1", metrics.orphanCalls)
	}
	members.members[0].HeartbeatAt = now.Add(59*time.Second - time.Second)
	c.collectOnce(context.Background(), now.Add(59*time.Second))
	if metrics.orphanCalls != 1 {
		t.Errorf("cleanup within minute = %d, want 1", metrics.orphanCalls)
	}
	members.members[0].HeartbeatAt = now.Add(time.Minute - time.Second)
	c.collectOnce(context.Background(), now.Add(time.Minute))
	if metrics.orphanCalls != 2 {
		t.Errorf("cleanup at one minute = %d, want 2", metrics.orphanCalls)
	}
}

func TestCollectorRecoversRoundPanicAndContinues(t *testing.T) {
	now := time.UnixMilli(10000)
	sampler := &collectorSampler{host: testHostSample()}
	sampler.panics.Store(true)
	metrics := newCollectorMetricRepo()
	c := testCollector(&collectorMemberLister{members: []*Member{liveSelf(now)}}, metrics, sampler,
		func() string { return "self" })
	c.collectOnce(context.Background(), now)
	if len(metrics.upserts) != 0 {
		t.Fatal("panicking round unexpectedly wrote")
	}
	sampler.panics.Store(false)
	c.collectOnce(context.Background(), now.Add(time.Second))
	if len(metrics.upserts) != 1 {
		t.Fatal("collector did not continue after recovered panic")
	}
}

func TestCollectorStartRunsImmediatelyAndStopIsIdempotent(t *testing.T) {
	now := time.Now()
	metrics := newCollectorMetricRepo()
	c := testCollector(&collectorMemberLister{members: []*Member{liveSelf(now)}}, metrics,
		&collectorSampler{host: testHostSample()}, func() string { return "self" })
	ctx, cancel := context.WithCancel(context.Background())
	c.Start(ctx)
	c.Start(ctx) // Start is deliberately idempotent; it must not create another loop.
	select {
	case <-metrics.upsertCalled:
	case <-time.After(2 * time.Second):
		t.Fatal("Start did not run an immediate collection round")
	}
	c.Stop()
	c.Stop()
	cancel()
	before := len(metrics.upserts)
	time.Sleep(30 * time.Millisecond)
	if len(metrics.upserts) != before {
		t.Error("collection continued after Stop returned")
	}
}

func TestCollectorStopCancelsBlockedRoundBeforeReturning(t *testing.T) {
	started := make(chan struct{})
	sampler := &blockingSampler{started: started}
	c := testCollector(&collectorMemberLister{members: []*Member{liveSelf(time.Now())}}, newCollectorMetricRepo(), sampler,
		func() string { return "self" })
	c.Start(context.Background())
	<-started
	done := make(chan struct{})
	go func() { c.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not cancel and wait for the blocked round")
	}
}

func TestCollectorStopReturnsAtBoundForUncooperativeRound(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	exited := make(chan struct{})
	sampler := &uncooperativeSampler{started: started, release: release, exited: exited}
	metrics := newCollectorMetricRepo()
	log, logs := logger.NewObserved()
	c := NewCollector(&collectorMemberLister{members: []*Member{liveSelf(time.Now())}}, metrics, sampler,
		func() string { return "self" }, HostIdentity{HostID: "server-a", Hostname: "Server-A"}, log)
	c.stopTimeout = 30 * time.Millisecond
	c.Start(context.Background())
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("sampling round did not start")
	}

	stopReturned := make(chan struct{})
	go func() {
		c.Stop()
		close(stopReturned)
	}()
	select {
	case <-stopReturned:
	case <-time.After(time.Second):
		t.Fatal("Stop remained blocked on a sampler that ignored cancellation")
	}
	select {
	case <-exited:
		t.Fatal("sampler exited before the test released it")
	default:
	}
	if logs.FilterMessage("监控采集停止超时").Len() != 1 {
		t.Error("bounded Stop must log the abandoned in-flight round")
	}

	c.Start(context.Background())
	c.Stop()
	if got := sampler.hostCalls.Load(); got != 1 {
		t.Fatalf("host sampling calls = %d, want no second loop after Stop", got)
	}
	close(release)
	select {
	case <-c.done:
	case <-time.After(time.Second):
		t.Fatal("collector loop did not exit after sampler release")
	}
	metrics.mu.Lock()
	writes := len(metrics.upserts)
	metrics.mu.Unlock()
	if writes != 0 {
		t.Errorf("abandoned round wrote %d samples after Stop", writes)
	}
}

type uncooperativeSampler struct {
	started   chan struct{}
	release   chan struct{}
	exited    chan struct{}
	hostCalls atomic.Int32
}

func (s *uncooperativeSampler) SampleHost(context.Context) (HostSample, error) {
	defer close(s.exited)
	s.hostCalls.Add(1)
	close(s.started)
	<-s.release
	return testHostSample(), nil
}

func (s *uncooperativeSampler) SampleProcess(context.Context, int) (ProcessSample, error) {
	return ProcessSample{RSSBytes: ptrUint64(4096)}, nil
}

func TestCollectorStopWaitsForCooperativeRound(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	exited := make(chan struct{})
	sampler := &uncooperativeSampler{started: started, release: release, exited: exited}
	metrics := newCollectorMetricRepo()
	c := testCollector(&collectorMemberLister{members: []*Member{liveSelf(time.Now())}}, metrics, sampler,
		func() string { return "self" })
	c.stopTimeout = time.Second
	c.Start(context.Background())
	<-started
	stopReturned := make(chan struct{})
	go func() {
		c.Stop()
		close(stopReturned)
	}()
	select {
	case <-stopReturned:
		t.Fatal("Stop returned before the cooperative round completed")
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	select {
	case <-stopReturned:
	case <-time.After(time.Second):
		t.Fatal("Stop did not return after the round completed")
	}
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("collector goroutine did not exit")
	}
	metrics.mu.Lock()
	writes := len(metrics.upserts)
	metrics.mu.Unlock()
	if writes != 0 {
		t.Errorf("canceled round wrote %d samples", writes)
	}
}

func TestCollectorSampledAtUsesCompletionTime(t *testing.T) {
	scheduledAt := time.Now().Add(-time.Hour)
	metrics := newCollectorMetricRepo()
	c := testCollector(
		&collectorMemberLister{members: []*Member{{RegID: "self", Pid: 1234, HeartbeatAt: scheduledAt.Add(-time.Second)}}},
		metrics,
		&collectorSampler{host: testHostSample(), process: ProcessSample{RSSBytes: ptrUint64(4096)}},
		func() string { return "self" },
	)
	before := time.Now()
	c.collectOnce(context.Background(), scheduledAt)
	after := time.Now()
	if len(metrics.upserts) != 1 {
		t.Fatalf("upserts = %d, want 1", len(metrics.upserts))
	}
	got := metrics.upserts[0].SampledAt
	if got.Before(before) || got.After(after) {
		t.Errorf("SampledAt = %v, want completion time in [%v, %v], not scheduled tick %v", got, before, after, scheduledAt)
	}
}

type blockingSampler struct {
	started chan struct{}
	release chan struct{}
}

func (s *blockingSampler) SampleHost(ctx context.Context) (HostSample, error) {
	close(s.started)
	select {
	case <-ctx.Done():
		return HostSample{}, ctx.Err()
	case <-s.release:
		return testHostSample(), nil
	}
}

func (s *blockingSampler) SampleProcess(context.Context, int) (ProcessSample, error) {
	return ProcessSample{RSSBytes: ptrUint64(4096)}, nil
}

func TestCollectorRoundsDoNotOverlap(t *testing.T) {
	sampler := &overlapSampler{entered: make(chan struct{}, 2), release: make(chan struct{})}
	metrics := newCollectorMetricRepo()
	c := testCollector(&collectorMemberLister{members: []*Member{liveSelf(time.Now())}}, metrics, sampler,
		func() string { return "self" })
	c.Start(context.Background())
	defer c.Stop()
	select {
	case <-sampler.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first round did not start")
	}
	if got := len(sampler.entered); got != 0 {
		t.Fatalf("sampling calls already concurrent: %d extra call(s)", got)
	}
	close(sampler.release)
}

type overlapSampler struct {
	entered chan struct{}
	release chan struct{}
}

func (s *overlapSampler) SampleHost(context.Context) (HostSample, error) {
	s.entered <- struct{}{}
	<-s.release
	return testHostSample(), nil
}

func (s *overlapSampler) SampleProcess(context.Context, int) (ProcessSample, error) {
	return ProcessSample{RSSBytes: ptrUint64(4096)}, nil
}

func TestResolveHostIdentityWhitespaceOnlyUsesFallback(t *testing.T) {
	got := ResolveHostIdentity("192.0.2.10", func() (string, error) { return " \t\n ", nil })
	want := HostIdentity{HostID: "unknown-192.0.2.10", Hostname: "未知主机"}
	if got != want {
		t.Fatalf("ResolveHostIdentity() = %#v, want %#v", got, want)
	}
}

func TestCollectorProcessReadFailureSkipsWrite(t *testing.T) {
	now := time.UnixMilli(10000)
	metrics := newCollectorMetricRepo()
	c := testCollector(&collectorMemberLister{members: []*Member{liveSelf(now)}}, metrics,
		&collectorSampler{host: testHostSample(), processErr: errors.New("all process reads failed")},
		func() string { return "self" })
	c.collectOnce(context.Background(), now)
	if len(metrics.upserts) != 0 {
		t.Errorf("full process read failure must skip UPSERT, got %d", len(metrics.upserts))
	}
}

func TestCollectorFailureLogsAreRateLimitedPerCategory(t *testing.T) {
	now := time.UnixMilli(10000)
	metrics := newCollectorMetricRepo()
	metrics.upsertErr = errors.New("write unavailable")
	log, logs := logger.NewObserved()
	members := &collectorMemberLister{members: []*Member{liveSelf(now)}}
	c := NewCollector(members, metrics,
		&collectorSampler{host: testHostSample()}, func() string { return "self" },
		HostIdentity{HostID: "server-a", Hostname: "Server-A"}, log)
	for i := 0; i < 3; i++ {
		members.members[0].HeartbeatAt = now.Add(time.Duration(i)*time.Second - time.Second)
		c.collectOnce(context.Background(), now.Add(time.Duration(i)*time.Second))
	}
	if got := logs.FilterMessage("写入实例指标失败").Len(); got != 1 {
		t.Errorf("failure log count within one minute = %d, want 1", got)
	}
	members.members[0].HeartbeatAt = now.Add(time.Minute - time.Second)
	c.collectOnce(context.Background(), now.Add(time.Minute))
	if got := logs.FilterMessage("写入实例指标失败").Len(); got != 2 {
		t.Errorf("failure log count after one minute = %d, want 2", got)
	}
	for _, entry := range logs.FilterMessage("写入实例指标失败").All() {
		var hostID, regID bool
		for _, field := range entry.Context {
			if field.Key == "host_id" && field.String == "server-a" {
				hostID = true
			}
			if field.Key == "reg_id" && field.String == "self" {
				regID = true
			}
		}
		if !hostID || !regID {
			t.Errorf("failure log missing identity: %#v", entry.Context)
		}
	}
}

func TestResolveHostIdentityStartupLogsHostnameFailure(t *testing.T) {
	log, logs := logger.NewObserved()
	identity := ResolveHostIdentityForStartup("192.0.2.10", func() (string, error) {
		return "", errors.New("hostname syscall failed")
	}, log)
	if identity.HostID != "unknown-192.0.2.10" || identity.Hostname != "未知主机" {
		t.Errorf("fallback identity = %#v", identity)
	}
	entries := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	if len(entries) != 1 {
		t.Fatalf("startup hostname error log count = %d, want 1", len(entries))
	}
}

func ptrUint64(v uint64) *uint64 { return &v }

var _ = os.Getpid

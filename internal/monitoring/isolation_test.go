package monitoring

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/zfd81/groot/internal/db"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/repo"
	"github.com/zfd81/groot/internal/repo/memberdb"
)

type failingIsolationMembers struct {
	member *Member
	err    error
}

func (m failingIsolationMembers) ListAll(context.Context) ([]*Member, error) {
	if m.err != nil {
		return nil, m.err
	}
	return []*Member{m.member}, nil
}

type failingIsolationSampler struct {
	host       HostSample
	process    ProcessSample
	hostErr    error
	processErr error
	calls      int
}

func (s *failingIsolationSampler) SampleHost(context.Context) (HostSample, error) {
	s.calls++
	return s.host, s.hostErr
}
func (s *failingIsolationSampler) SampleProcess(context.Context, int) (ProcessSample, error) {
	s.calls++
	return s.process, s.processErr
}

type failingIsolationMetrics struct {
	upsertCalls  int
	cleanupCalls int
}

func (m *failingIsolationMetrics) Upsert(context.Context, *repo.InstanceMetrics) error {
	m.upsertCalls++
	return errors.New("metric writes unavailable")
}
func (m *failingIsolationMetrics) ListAll(context.Context) ([]*repo.InstanceMetrics, error) {
	return nil, errors.New("metric reads unavailable")
}
func (m *failingIsolationMetrics) DeleteOrphans(context.Context) (int, error) {
	m.cleanupCalls++
	return 0, errors.New("orphan cleanup unavailable")
}

type forbiddenMemberRepo struct {
	calls int
}

func (r *forbiddenMemberRepo) ListAll(context.Context) ([]*Member, error) { return nil, nil }
func (r *forbiddenMemberRepo) Register(context.Context, *repo.Member) error {
	r.calls++
	return errors.New("monitoring attempted forbidden Register")
}
func (r *forbiddenMemberRepo) Heartbeat(context.Context, string) error {
	r.calls++
	return errors.New("monitoring attempted forbidden Heartbeat")
}
func (r *forbiddenMemberRepo) UpdateRole(context.Context, string, string) error {
	r.calls++
	return errors.New("monitoring attempted forbidden UpdateRole")
}
func (r *forbiddenMemberRepo) Remove(context.Context, string) error {
	r.calls++
	return errors.New("monitoring attempted forbidden Remove")
}
func (r *forbiddenMemberRepo) RemoveExpired(context.Context, time.Time) (int, error) {
	r.calls++
	return 0, errors.New("monitoring attempted forbidden RemoveExpired")
}

func TestIsolationAllMonitoringFailuresDoNotAffectOriginalHeartbeatOrRole(t *testing.T) {
	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("open original member database: %v", err)
	}
	t.Cleanup(func() { sqlxDB.Close() })
	original := memberdb.New(sqlxDB, dialect)
	ctx := context.Background()
	regID := "isolation-member"
	now := time.Now().Add(-time.Second).Truncate(time.Millisecond)
	if err := original.Register(ctx, &repo.Member{RegID: regID, Role: "follower", Host: "127.0.0.1", Port: 8080,
		Pid: 123, HeartbeatAt: now, CreatedAt: now}); err != nil {
		t.Fatalf("register original member: %v", err)
	}

	// Each round reaches both sampling failures, the failed UPSERT and failed
	// cleanup. Partial HostSample is retained despite its error.
	host := testHostSample()
	host.CPUUsagePercent = nil
	for i := 0; i < 4; i++ {
		at := now.Add(time.Duration(i) * time.Second)
		members := failingIsolationMembers{member: &Member{RegID: regID, Pid: 123, HeartbeatAt: at}}
		sampler := &failingIsolationSampler{host: host, process: ProcessSample{RSSBytes: ptrUint64(2048)}, hostErr: errors.New("host sampling unavailable"), processErr: errors.New("process sampling unavailable")}
		metrics := &failingIsolationMetrics{}
		collector := NewCollector(members, metrics, sampler, func() string { return regID },
			HostIdentity{HostID: "host", Hostname: "host"}, logger.NewNop())
		collector.collectOnce(ctx, at)
		if sampler.calls != 2 || metrics.upsertCalls != 1 || metrics.cleanupCalls != 1 {
			t.Fatalf("round %d did not reach all failures: sampler=%d upsert=%d cleanup=%d", i, sampler.calls, metrics.upsertCalls, metrics.cleanupCalls)
		}
	}

	if err := original.Heartbeat(ctx, regID); err != nil {
		t.Fatalf("original Heartbeat failed after all monitoring dependencies failed: %v", err)
	}
	got, err := original.Get(ctx, regID)
	if err != nil {
		t.Fatalf("get original member: %v", err)
	}
	if !got.HeartbeatAt.After(now) {
		t.Errorf("heartbeat did not advance: before=%v after=%v", now, got.HeartbeatAt)
	}
	if got.Role != "follower" {
		t.Errorf("role changed: got %q, want follower", got.Role)
	}
}

func TestIsolationMemberReadFailureDoesNotAffectOriginalHeartbeat(t *testing.T) {
	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer sqlxDB.Close()
	original := memberdb.New(sqlxDB, dialect)
	now := time.Now().Add(-time.Second)
	if err := original.Register(context.Background(), &repo.Member{RegID: "r", Role: "leader", Pid: 123,
		HeartbeatAt: now, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	collector := NewCollector(failingIsolationMembers{err: errors.New("member list unavailable")}, &failingIsolationMetrics{},
		&failingIsolationSampler{}, func() string { return "r" }, HostIdentity{}, logger.NewNop())
	for i := 0; i < 4; i++ {
		collector.collectOnce(context.Background(), now)
	}
	if err := original.Heartbeat(context.Background(), "r"); err != nil {
		t.Fatal(err)
	}
	got, err := original.Get(context.Background(), "r")
	if err != nil || got.Role != "leader" || !got.HeartbeatAt.After(now) {
		t.Errorf("original heartbeat affected: %#v, %v", got, err)
	}
}

func TestIsolationForbiddenOriginalWritesAreDetectedBehaviorally(t *testing.T) {
	forbidden := &forbiddenMemberRepo{}
	var _ MemberLister = forbidden
	// If a future implementation widens a dependency or bypasses the narrow
	// constructor and invokes an original member write, this observable sentinel
	// detects it. Current narrow interfaces expose only ListAll to the Collector.
	collector := NewCollector(forbidden, &failingIsolationMetrics{}, &failingIsolationSampler{},
		func() string { return "self" }, HostIdentity{}, logger.NewNop())
	collector.collectOnce(context.Background(), time.Now())
	if forbidden.calls != 0 {
		t.Fatalf("monitoring invoked %d forbidden original member writes", forbidden.calls)
	}
}

type monitoringMemberListerForTest struct{}

func (monitoringMemberListerForTest) ListAll(context.Context) ([]*Member, error) { return nil, nil }

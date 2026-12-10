package monitoring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zfd81/groot/internal/logger"
)

// --- fakes ---

type fakeMemberLister struct {
	members []*Member
	err     error
	calls   int32
}

func (f *fakeMemberLister) ListAll(ctx context.Context) ([]*Member, error) {
	atomic.AddInt32(&f.calls, 1)
	return f.members, f.err
}

type fakeLocalSnapshotter struct {
	snapshot LocalSnapshot
	err      error
	calls    int32
	block    <-chan struct{} // optional: wait until ctx done
}

func (f *fakeLocalSnapshotter) Snapshot(ctx context.Context) (LocalSnapshot, error) {
	atomic.AddInt32(&f.calls, 1)
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return LocalSnapshot{}, ctx.Err()
		}
	}
	return f.snapshot, f.err
}

type blockingOverviewRemote struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
	calls   int32
}

func (r *blockingOverviewRemote) Snapshot(ctx context.Context, m Member) (LocalSnapshot, error) {
	atomic.AddInt32(&r.calls, 1)
	r.once.Do(func() { close(r.entered) })
	<-r.release
	return snapFor(m.RegID, "host-"+m.RegID, "h-"+m.RegID, 1000, 100), nil
}

type fakeRemoteClient struct {
	mu        sync.Mutex
	responses map[string]LocalSnapshot
	errs      map[string]error
	calls     []string

	// concurrency tracking
	inflight int32
	maxSeen  int32
	delay    time.Duration
	// delayByRegID applies per-member delays, overriding delay when set.
	delayByRegID map[string]time.Duration
}

func (f *fakeRemoteClient) Snapshot(ctx context.Context, m Member) (LocalSnapshot, error) {
	f.mu.Lock()
	f.calls = append(f.calls, m.RegID)
	f.mu.Unlock()

	cur := atomic.AddInt32(&f.inflight, 1)
	for {
		old := atomic.LoadInt32(&f.maxSeen)
		if cur <= old || atomic.CompareAndSwapInt32(&f.maxSeen, old, cur) {
			break
		}
	}
	defer atomic.AddInt32(&f.inflight, -1)

	delay := f.delay
	if d, ok := f.delayByRegID[m.RegID]; ok {
		delay = d
	}
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return LocalSnapshot{}, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err, ok := f.errs[m.RegID]; ok {
		return LocalSnapshot{}, err
	}
	snap, ok := f.responses[m.RegID]
	if !ok {
		return LocalSnapshot{}, fmt.Errorf("no fake response for %s", m.RegID)
	}
	return snap, nil
}

// --- helpers ---

func member(regID, role, host string, port, pid int) *Member {
	return &Member{RegID: regID, Role: role, Host: host, Port: port, Pid: pid}
}

func snapFor(regID, hostID, hostname string, sampledAt int64, rss uint64) LocalSnapshot {
	cpu := 25.0
	cores := 8
	total := uint64(32_000)
	used := uint64(16_000)
	memPct := 50.0
	return LocalSnapshot{
		RegID: regID, HostID: hostID, Hostname: hostname, SampledAt: sampledAt,
		CPUUsagePercent: &cpu, CPUCores: &cores,
		MemoryTotalBytes: &total, MemoryUsedBytes: &used, MemoryUsagePercent: &memPct,
		ProcessRSSBytes: &rss, ActiveChats: 1, CompletedChats: 10,
	}
}

// --- tests ---

func TestOverview_CurrentLocalNeverUsesHTTPAndMembersReadOnce(t *testing.T) {
	ml := &fakeMemberLister{members: []*Member{
		member("self", "leader", "10.0.0.1", 8080, 100),
		member("other", "follower", "10.0.0.2", 8080, 200),
	}}
	local := &fakeLocalSnapshotter{snapshot: snapFor("self", "host-a", "alpha", 1000, 500)}
	remote := &fakeRemoteClient{responses: map[string]LocalSnapshot{
		"other": snapFor("other", "host-b", "beta", 1000, 600),
	}}
	svc := NewOverviewService(ml, local, remote, logger.NewNop())
	ov, err := svc.Snapshot(context.Background(), "self")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if atomic.LoadInt32(&ml.calls) != 1 {
		t.Errorf("ListAll calls = %d, want 1", ml.calls)
	}
	if atomic.LoadInt32(&local.calls) != 1 {
		t.Errorf("local calls = %d, want 1", local.calls)
	}
	if len(remote.calls) != 1 || remote.calls[0] != "other" {
		t.Errorf("remote calls = %v, want only [other]", remote.calls)
	}
	if len(ov.Hosts) != 2 {
		t.Fatalf("hosts = %d, want 2", len(ov.Hosts))
	}
	if !ov.Hosts[0].Current || ov.Hosts[0].HostID != "host-a" {
		t.Errorf("current host first = %+v", ov.Hosts[0])
	}
}

// A healthy self must not be starved behind remote members: before the fix,
// self was queued after two blocked peers and never sampled. The single worker
// is held by a blocked peer while the producer observes cancellation, so the
// result is deterministic rather than dependent on Go's select choice.
func TestOverview_SelfSamplePrioritizedBeforeBlockedRemotes(t *testing.T) {
	remote := &blockingOverviewRemote{entered: make(chan struct{}), release: make(chan struct{})}
	members := []*Member{
		member("peer-1", "follower", "10.0.0.2", 8080, 200),
		member("peer-2", "follower", "10.0.0.3", 8080, 300),
		member("self", "leader", "10.0.0.1", 8080, 100),
	}
	local := &fakeLocalSnapshotter{snapshot: snapFor("self", "host-self", "self", 1000, 100)}
	svc := NewOverviewService(&fakeMemberLister{members: members}, local, remote, logger.NewNop())
	svc.maxWorkers = 1
	svc.totalTimeout = time.Minute

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan Overview, 1)
	errCh := make(chan error, 1)
	go func() {
		ov, err := svc.Snapshot(ctx, "self")
		if err != nil {
			errCh <- err
			return
		}
		done <- ov
	}()

	select {
	case <-remote.entered:
	case err := <-errCh:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("remote worker did not start")
	}
	cancel()
	// Let the producer observe cancellation while its only worker is blocked.
	time.Sleep(20 * time.Millisecond)
	close(remote.release)

	var ov Overview
	select {
	case ov = <-done:
	case err := <-errCh:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("overview did not return")
	}
	if got := atomic.LoadInt32(&local.calls); got != 1 {
		t.Fatalf("local samples = %d, want 1 even when remote workers are blocked", got)
	}
	var self *Instance
	for i := range ov.Hosts {
		for j := range ov.Hosts[i].Instances {
			if ov.Hosts[i].Instances[j].RegID == "self" {
				self = &ov.Hosts[i].Instances[j]
			}
		}
	}
	if self == nil || self.Metrics.Status != StatusFresh {
		t.Fatalf("self = %+v, want fresh local sample", self)
	}
}

func TestOverview_MemberListErrorIsGlobal(t *testing.T) {
	ml := &fakeMemberLister{err: errors.New("db gone")}
	svc := NewOverviewService(ml, &fakeLocalSnapshotter{}, &fakeRemoteClient{}, logger.NewNop())
	if _, err := svc.Snapshot(context.Background(), "self"); err == nil {
		t.Fatal("expected global error")
	}
}

func TestOverview_LocalFailureOnlySelfUnavailable(t *testing.T) {
	ml := &fakeMemberLister{members: []*Member{
		member("self", "leader", "10.0.0.1", 8080, 100),
		member("other", "follower", "10.0.0.2", 8080, 200),
	}}
	local := &fakeLocalSnapshotter{err: errors.New("sampler failed")}
	remote := &fakeRemoteClient{responses: map[string]LocalSnapshot{
		"other": snapFor("other", "host-b", "beta", 1000, 600),
	}}
	svc := NewOverviewService(ml, local, remote, logger.NewNop())
	ov, err := svc.Snapshot(context.Background(), "self")
	if err != nil {
		t.Fatalf("local failure must not be global: %v", err)
	}
	// self goes to pending, marked current
	var pending *Host
	var otherHost *Host
	for i := range ov.Hosts {
		if ov.Hosts[i].HostID == PendingHostID {
			pending = &ov.Hosts[i]
		} else {
			otherHost = &ov.Hosts[i]
		}
	}
	if pending == nil || !pending.Current {
		t.Fatalf("pending current group missing: %+v", ov.Hosts)
	}
	if pending.Instances[0].RegID != "self" || pending.Instances[0].Metrics.Status != StatusUnavailable {
		t.Errorf("pending self = %+v", pending.Instances[0])
	}
	if otherHost == nil || otherHost.Metrics.Status != StatusFresh {
		t.Errorf("other host = %+v, want fresh", otherHost)
	}
}

func TestOverview_ParallelQueriesBoundedAt8(t *testing.T) {
	const n = 12
	var members []*Member
	responses := make(map[string]LocalSnapshot, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("r%02d", i)
		members = append(members, member(id, "follower", fmt.Sprintf("10.0.0.%d", i+1), 8080, 100+i))
		responses[id] = snapFor(id, "host-"+id, "h"+id, 1000, 100)
	}
	ml := &fakeMemberLister{members: members}
	remote := &fakeRemoteClient{responses: responses, delay: 40 * time.Millisecond}
	svc := NewOverviewService(ml, &fakeLocalSnapshotter{}, remote, logger.NewNop())
	start := time.Now()
	ov, err := svc.Snapshot(context.Background(), "none")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if got := atomic.LoadInt32(&remote.maxSeen); got > 8 {
		t.Errorf("max concurrent remote = %d, want <= 8", got)
	}
	// 12 members / 8 workers * 40ms = ~80ms; serial would be >= 480ms.
	if elapsed > 300*time.Millisecond {
		t.Errorf("elapsed = %v, suggests serial execution", elapsed)
	}
	if len(remote.calls) != n {
		t.Errorf("remote calls = %d, want %d", len(remote.calls), n)
	}
	total := 0
	for _, h := range ov.Hosts {
		total += len(h.Instances)
	}
	if total != n {
		t.Errorf("instances = %d, want %d", total, n)
	}
}

func TestOverview_RemoteTimeoutIsolatedAndTotalBound(t *testing.T) {
	ml := &fakeMemberLister{members: []*Member{
		member("slow", "follower", "10.0.0.1", 8080, 100),
		member("fast", "follower", "10.0.0.2", 8080, 200),
	}}
	remote := &fakeRemoteClient{
		responses:    map[string]LocalSnapshot{"fast": snapFor("fast", "host-b", "beta", 1000, 600)},
		delayByRegID: map[string]time.Duration{"slow": 5 * time.Second}, // cut by per-remote timeout
	}
	svc := NewOverviewService(ml, &fakeLocalSnapshotter{}, remote, logger.NewNop())
	svc.remoteTimeout = 30 * time.Millisecond
	start := time.Now()
	ov, err := svc.Snapshot(context.Background(), "none")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if elapsed > time.Second {
		t.Fatalf("total elapsed = %v, want bounded", elapsed)
	}
	var pendingCount int
	for _, h := range ov.Hosts {
		if h.HostID == PendingHostID {
			pendingCount = len(h.Instances)
		}
	}
	if pendingCount != 1 {
		t.Errorf("pending = %d, want 1 (slow member)", pendingCount)
	}
}

func TestOverview_RemoteFailuresDoNotCancelOthers(t *testing.T) {
	ml := &fakeMemberLister{members: []*Member{
		member("bad", "follower", "10.0.0.1", 8080, 100),
		member("good", "follower", "10.0.0.2", 8080, 200),
	}}
	remote := &fakeRemoteClient{
		responses: map[string]LocalSnapshot{"good": snapFor("good", "host-b", "beta", 1000, 600)},
		errs:      map[string]error{"bad": errors.New("401 unauthorized")},
	}
	svc := NewOverviewService(ml, &fakeLocalSnapshotter{}, remote, logger.NewNop())
	ov, err := svc.Snapshot(context.Background(), "none")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	foundGood := false
	for _, h := range ov.Hosts {
		if h.HostID == "host-b" && h.Metrics.Status == StatusFresh {
			foundGood = true
		}
	}
	if !foundGood {
		t.Error("good member must remain fresh despite sibling failure")
	}
}

func TestOverview_HostGroupingLatestSampleAndTieBreak(t *testing.T) {
	ml := &fakeMemberLister{members: []*Member{
		member("r1", "follower", "10.0.0.1", 8080, 100),
		member("r2", "follower", "10.0.0.1", 8081, 200),
		member("r3", "follower", "10.0.0.2", 8080, 300),
	}}
	older := snapFor("r1", "host-a", "alpha-old", 1000, 100)
	newer := snapFor("r2", "host-a", "alpha-new", 2000, 200)
	remote := &fakeRemoteClient{responses: map[string]LocalSnapshot{
		"r1": older, "r2": newer,
		"r3": snapFor("r3", "host-b", "beta", 1000, 300),
	}}
	svc := NewOverviewService(ml, &fakeLocalSnapshotter{}, remote, logger.NewNop())
	ov, err := svc.Snapshot(context.Background(), "none")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	var hostA *Host
	for i := range ov.Hosts {
		if ov.Hosts[i].HostID == "host-a" {
			hostA = &ov.Hosts[i]
		}
	}
	if hostA == nil {
		t.Fatal("host-a missing")
	}
	if hostA.Metrics.ReporterRegID != "r2" || hostA.Hostname != "alpha-new" {
		t.Errorf("selected reporter = %q hostname = %q, want r2/alpha-new",
			hostA.Metrics.ReporterRegID, hostA.Hostname)
	}
	if hostA.Metrics.SampledAt != 2000 {
		t.Errorf("sampled_at = %d, want 2000", hostA.Metrics.SampledAt)
	}

	// tie: same sampled_at, smaller regID wins
	tie1 := snapFor("r1", "host-a", "alpha-r1", 5000, 100)
	tie2 := snapFor("r2", "host-a", "alpha-r2", 5000, 200)
	remote2 := &fakeRemoteClient{responses: map[string]LocalSnapshot{
		"r1": tie1, "r2": tie2,
		"r3": snapFor("r3", "host-b", "beta", 1000, 300),
	}}
	svc2 := NewOverviewService(ml, &fakeLocalSnapshotter{}, remote2, logger.NewNop())
	ov2, err := svc2.Snapshot(context.Background(), "none")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for _, h := range ov2.Hosts {
		if h.HostID == "host-a" {
			if h.Metrics.ReporterRegID != "r1" {
				t.Errorf("tie reporter = %q, want r1", h.Metrics.ReporterRegID)
			}
		}
	}
}

func TestOverview_FailedMembersUsePendingAndDoNotInheritHostTotal(t *testing.T) {
	// two members at the SAME address/port; one succeeds, one fails.
	// failed member must NOT be grouped into the successful host.
	ml := &fakeMemberLister{members: []*Member{
		member("ok", "leader", "10.0.0.1", 8080, 100),
		member("bad", "follower", "10.0.0.1", 8080, 200),
	}}
	remote := &fakeRemoteClient{
		responses: map[string]LocalSnapshot{"ok": snapFor("ok", "host-a", "alpha", 1000, 100)},
		errs:      map[string]error{"bad": errors.New("timeout")},
	}
	svc := NewOverviewService(ml, &fakeLocalSnapshotter{}, remote, logger.NewNop())
	ov, err := svc.Snapshot(context.Background(), "none")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	var pending *Host
	for i := range ov.Hosts {
		if ov.Hosts[i].HostID == PendingHostID {
			pending = &ov.Hosts[i]
		}
		if ov.Hosts[i].HostID == "host-a" && len(ov.Hosts[i].Instances) != 1 {
			t.Errorf("host-a instances = %d, want 1 (failed member must not join)", len(ov.Hosts[i].Instances))
		}
	}
	if pending == nil {
		t.Fatal("pending group missing")
	}
	if pending.Current {
		t.Error("pending must not be current when self not in it")
	}
	inst := pending.Instances[0]
	if inst.RegID != "bad" || inst.Role != "follower" || inst.Pid != 200 || inst.Address != "10.0.0.1:8080" {
		t.Errorf("pending instance = %+v", inst)
	}
	m := inst.Metrics
	if m.Status != StatusUnavailable || m.ProcessRSSBytes != nil || m.MemoryPercent != nil ||
		m.ActiveChats != nil || m.CompletedChats != nil {
		t.Errorf("pending metrics = %+v, want all null/unavailable", m)
	}
	if pending.Metrics.Status != StatusUnavailable {
		t.Errorf("pending host metrics = %+v", pending.Metrics)
	}
}

func TestOverview_InstanceCountsAndMemoryPercent(t *testing.T) {
	zeroRSS := uint64(0)
	big := snapFor("big", "host-a", "alpha", 1000, 16000)
	big.ActiveChats = 5
	big.CompletedChats = 99
	small := snapFor("small", "host-a", "alpha", 1000, 8000)
	small.ActiveChats = 0
	small.CompletedChats = 0
	noRSS := snapFor("norss", "host-a", "alpha", 1000, 0)
	noRSS.ProcessRSSBytes = nil
	zeroTotal := snapFor("zero", "host-b", "beta", 1000, 100)
	zeroTotal.MemoryTotalBytes = &zeroRSS // zero total => null percent
	nullTotal := snapFor("null", "host-c", "gamma", 1000, 100)
	nullTotal.MemoryTotalBytes = nil

	ml := &fakeMemberLister{members: []*Member{
		member("big", "leader", "10.0.0.1", 8080, 100),
		member("small", "follower", "10.0.0.1", 8081, 200),
		member("norss", "follower", "10.0.0.1", 8082, 300),
		member("zero", "follower", "10.0.0.2", 8080, 400),
		member("null", "follower", "10.0.0.3", 8080, 500),
	}}
	remote := &fakeRemoteClient{responses: map[string]LocalSnapshot{
		"big": big, "small": small, "norss": noRSS, "zero": zeroTotal, "null": nullTotal,
	}}
	svc := NewOverviewService(ml, &fakeLocalSnapshotter{}, remote, logger.NewNop())
	ov, err := svc.Snapshot(context.Background(), "none")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	byReg := map[string]Instance{}
	for _, h := range ov.Hosts {
		for _, inst := range h.Instances {
			byReg[inst.RegID] = inst
		}
	}
	b := byReg["big"].Metrics
	if b.ActiveChats == nil || *b.ActiveChats != 5 || b.CompletedChats == nil || *b.CompletedChats != 99 {
		t.Errorf("big counts = %+v", b)
	}
	if b.MemoryPercent == nil || *b.MemoryPercent != 50.0 {
		t.Errorf("big memory_percent = %v, want 50", b.MemoryPercent)
	}
	s := byReg["small"].Metrics
	if s.ActiveChats == nil || *s.ActiveChats != 0 || s.CompletedChats == nil || *s.CompletedChats != 0 {
		t.Errorf("small zero counts must be non-nil 0: %+v", s)
	}
	if s.MemoryPercent == nil || *s.MemoryPercent != 25.0 {
		t.Errorf("small memory_percent = %v, want 25", s.MemoryPercent)
	}
	if byReg["norss"].Metrics.ProcessRSSBytes != nil || byReg["norss"].Metrics.MemoryPercent != nil {
		t.Errorf("norss = %+v, want null RSS and percent", byReg["norss"].Metrics)
	}
	if byReg["zero"].Metrics.MemoryPercent != nil {
		t.Errorf("zero total => null percent, got %v", *byReg["zero"].Metrics.MemoryPercent)
	}
	if byReg["null"].Metrics.MemoryPercent != nil {
		t.Error("null total => null percent")
	}

	// RSS descending, unknown last within host-a
	var hostA *Host
	for i := range ov.Hosts {
		if ov.Hosts[i].HostID == "host-a" {
			hostA = &ov.Hosts[i]
		}
	}
	want := []string{"big", "small", "norss"}
	for i, w := range want {
		if hostA.Instances[i].RegID != w {
			t.Errorf("host-a instance[%d] = %q, want %q", i, hostA.Instances[i].RegID, w)
		}
	}
}

func TestOverview_HostSortCurrentFirstThenHostname(t *testing.T) {
	ml := &fakeMemberLister{members: []*Member{
		member("self", "leader", "10.0.0.1", 8080, 100),
		member("z", "follower", "10.0.0.2", 8080, 200),
		member("a", "follower", "10.0.0.3", 8080, 300),
	}}
	local := &fakeLocalSnapshotter{snapshot: snapFor("self", "host-z", "zeta", 1000, 100)}
	remote := &fakeRemoteClient{responses: map[string]LocalSnapshot{
		"z": snapFor("z", "host-b", "beta", 1000, 200),
		"a": snapFor("a", "host-a", "alpha", 1000, 300),
	}}
	svc := NewOverviewService(ml, local, remote, logger.NewNop())
	ov, err := svc.Snapshot(context.Background(), "self")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	wantOrder := []string{"host-z", "host-a", "host-b"}
	for i, w := range wantOrder {
		if ov.Hosts[i].HostID != w {
			t.Errorf("hosts[%d] = %q, want %q", i, ov.Hosts[i].HostID, w)
		}
	}
}

func TestOverview_EmptyMembersNonNilHosts(t *testing.T) {
	svc := NewOverviewService(&fakeMemberLister{}, &fakeLocalSnapshotter{}, &fakeRemoteClient{}, logger.NewNop())
	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if ov.Hosts == nil || len(ov.Hosts) != 0 {
		t.Errorf("hosts = %+v, want empty non-nil", ov.Hosts)
	}
}

func TestOverview_ParentCancelReturnsPartial(t *testing.T) {
	ml := &fakeMemberLister{members: []*Member{
		member("r", "follower", "10.0.0.1", 8080, 100),
	}}
	remote := &fakeRemoteClient{
		responses: map[string]LocalSnapshot{"r": snapFor("r", "host-a", "alpha", 1000, 100)},
		delay:     time.Second,
	}
	svc := NewOverviewService(ml, &fakeLocalSnapshotter{}, remote, logger.NewNop())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	ov, err := svc.Snapshot(ctx, "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("parent cancellation not propagated")
	}
	if ov.Hosts[0].HostID != PendingHostID {
		t.Errorf("canceled remote should be pending, got %+v", ov.Hosts[0])
	}
}

func TestOverview_NoStaleStatusRemains(t *testing.T) {
	// Marshal an instance with zero-value status to confirm only fresh/unavailable are produced.
	ml := &fakeMemberLister{members: []*Member{
		member("r", "follower", "10.0.0.1", 8080, 100),
	}}
	remote := &fakeRemoteClient{responses: map[string]LocalSnapshot{
		"r": snapFor("r", "host-a", "alpha", 1, 100), // ancient timestamp still fresh (real-time query)
	}}
	svc := NewOverviewService(ml, &fakeLocalSnapshotter{}, remote, logger.NewNop())
	ov, err := svc.Snapshot(context.Background(), "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if ov.Hosts[0].Metrics.Status != StatusFresh || ov.Hosts[0].Instances[0].Metrics.Status != StatusFresh {
		t.Errorf("statuses = %q/%q, want fresh/fresh regardless of age",
			ov.Hosts[0].Metrics.Status, ov.Hosts[0].Instances[0].Metrics.Status)
	}
	raw, _ := json.Marshal(ov)
	if string(raw) == "" {
		t.Fatal("marshal failed")
	}
}

// blockingMemberLister honors its context like the real database lister.
type blockingMemberLister struct {
	started chan struct{}
}

func (l *blockingMemberLister) ListAll(ctx context.Context) ([]*Member, error) {
	close(l.started)
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestOverview_TotalTimeoutCoversMemberList(t *testing.T) {
	lister := &blockingMemberLister{started: make(chan struct{})}
	svc := NewOverviewService(lister, &fakeLocalSnapshotter{}, &fakeRemoteClient{}, logger.NewNop())
	svc.totalTimeout = 30 * time.Millisecond
	start := time.Now()
	_, err := svc.Snapshot(context.Background(), "self")
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Snapshot error = %v, want deadline exceeded", err)
	}
	if elapsed > 250*time.Millisecond {
		t.Fatalf("Snapshot took %v; member list escaped total deadline", elapsed)
	}
	select {
	case <-lister.started:
	default:
		t.Fatal("member lister was not called")
	}
}

// hangingRemoteClient waits for cancellation and exposes when every started
// query has actually returned. It proves queued cancellation cannot abandon
// workers or silently drop queued members.
type hangingRemoteClient struct {
	started chan string
	exited  chan string
}

func (r *hangingRemoteClient) Snapshot(ctx context.Context, m Member) (LocalSnapshot, error) {
	r.started <- m.RegID
	defer func() { r.exited <- m.RegID }()
	<-ctx.Done()
	return LocalSnapshot{}, ctx.Err()
}

func TestOverview_QueuedCancellationPreservesMembersAndWaitsForWorkers(t *testing.T) {
	const count = 20
	members := make([]*Member, 0, count)
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("r%02d", i)
		members = append(members, member(id, "follower", "10.0.0.1", 8080+i, 100+i))
	}
	remote := &hangingRemoteClient{started: make(chan string, count), exited: make(chan string, count)}
	svc := NewOverviewService(&fakeMemberLister{members: members}, &fakeLocalSnapshotter{}, remote, logger.NewNop())
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan Overview, 1)
	errResult := make(chan error, 1)
	go func() {
		ov, err := svc.Snapshot(ctx, "")
		result <- ov
		errResult <- err
	}()
	for i := 0; i < overviewMaxWorkers; i++ {
		select {
		case <-remote.started:
		case <-time.After(time.Second):
			t.Fatalf("only %d workers started", i)
		}
	}
	cancel()
	var ov Overview
	select {
	case ov = <-result:
	case <-time.After(time.Second):
		t.Fatal("Snapshot did not return after parent cancellation")
	}
	if err := <-errResult; err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	startedCount := 0
	for done := false; !done; {
		select {
		case <-remote.started:
			startedCount++
		default:
			done = true
		}
	}
	for i := 0; i < startedCount; i++ {
		select {
		case <-remote.exited:
		default:
			t.Fatal("Snapshot returned before every started remote call exited")
		}
	}
	if len(ov.Hosts) != 1 || ov.Hosts[0].HostID != PendingHostID || len(ov.Hosts[0].Instances) != count {
		t.Fatalf("overview = %+v, want one pending group with all %d members", ov.Hosts, count)
	}
	seen := make(map[string]bool, count)
	for _, inst := range ov.Hosts[0].Instances {
		seen[inst.RegID] = true
		if inst.Metrics.Status != StatusUnavailable {
			t.Errorf("member %s status = %q", inst.RegID, inst.Metrics.Status)
		}
	}
	for i := 0; i < count; i++ {
		if !seen[fmt.Sprintf("r%02d", i)] {
			t.Errorf("member r%02d missing", i)
		}
	}
}

func TestOverview_FailureLogsAreRateLimitedAndSanitized(t *testing.T) {
	log, observed := logger.NewObserved()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	svc := NewOverviewService(&fakeMemberLister{}, &fakeLocalSnapshotter{}, &fakeRemoteClient{}, log)
	svc.now = func() time.Time { return now }
	const secret = "top-secret-monitoring-key"
	results := []memberResult{
		{member: member("r1", "follower", "10.0.0.1", 8080, 1), err: errors.New("monitoring response status 401")},
		{member: member("r2", "follower", "10.0.0.2", 8080, 2), err: errors.New("monitoring response status 401")},
		{member: member("r3", "follower", "10.0.0.3", 8080, 3), err: context.DeadlineExceeded},
		{member: member("r4", "follower", "10.0.0.4", 8080, 4), err: errors.New(secret)},
	}
	svc.logFailureSummary(results)
	svc.logFailureSummary(results)
	if got := observed.Len(); got != 1 {
		t.Fatalf("two batches inside one rate-limit window produced %d logs, want 1", got)
	}
	entry := observed.All()[0]
	if entry.Message != "部分实例监控查询失败" {
		t.Errorf("log message = %q", entry.Message)
	}
	contextMap := entry.ContextMap()
	if contextMap["failed_count"] != int64(4) || contextMap["auth_errors"] != int64(2) ||
		contextMap["deadline_errors"] != int64(1) || contextMap["other_errors"] != int64(1) {
		t.Errorf("log fields = %+v", contextMap)
	}
	serialized := fmt.Sprintf("%+v", entry)
	if strings.Contains(serialized, secret) || strings.Contains(serialized, "10.0.0.") {
		t.Fatalf("log leaked secret or member data: %s", serialized)
	}
	svc.now = func() time.Time { return now.Add(10 * time.Second) }
	svc.logFailureSummary(results)
	if got := observed.Len(); got != 2 {
		t.Fatalf("batch at the 10s boundary produced %d total logs, want 2", got)
	}
}

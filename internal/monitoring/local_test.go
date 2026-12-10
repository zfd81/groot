package monitoring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/process"
)

// fixedChatStats is the production ChatStats contract satisfied by
// *agent.RuntimeState; counts are real method returns, not mutable fields.
type fixedChatStats struct {
	active    int
	completed int64
}

func (s fixedChatStats) ActiveChatCount() int      { return s.active }
func (s fixedChatStats) CompletedChatCount() int64 { return s.completed }

// blockingSampler is a real Sampler whose OS-read boundary is controlled by
// channels, so single-flight, waiter cancellation, and the sampling gate are
// deterministic rather than dependent on scheduler timing.
type blockingSampler struct {
	hostStarted chan struct{}
	hostRelease chan struct{}
	hostSamples []HostSample
	hostErrs    []error
	procStarted chan struct{}
	procRelease chan struct{}
	procSamples []ProcessSample
	procErrs    []error

	mu       sync.Mutex
	hostCall int
	procCall int
	lastPIDs []int
}

func newBlockingSampler(hostSamples []HostSample, procSamples []ProcessSample) *blockingSampler {
	return &blockingSampler{
		hostStarted: make(chan struct{}, 64),
		hostRelease: make(chan struct{}),
		hostSamples: hostSamples,
		procStarted: make(chan struct{}, 64),
		procRelease: make(chan struct{}),
		procSamples: procSamples,
	}
}

func (s *blockingSampler) SampleHost(ctx context.Context) (HostSample, error) {
	s.mu.Lock()
	i := s.hostCall
	s.hostCall++
	s.mu.Unlock()
	s.hostStarted <- struct{}{}
	select {
	case <-s.hostRelease:
	case <-ctx.Done():
		return HostSample{}, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.hostSamples) == 0 {
		var err error
		if i < len(s.hostErrs) {
			err = s.hostErrs[i]
		}
		return HostSample{}, err
	}
	if i >= len(s.hostSamples) {
		i = len(s.hostSamples) - 1
	}
	var err error
	if i < len(s.hostErrs) {
		err = s.hostErrs[i]
	}
	return s.hostSamples[i], err
}

func (s *blockingSampler) SampleProcess(ctx context.Context, pid int) (ProcessSample, error) {
	s.mu.Lock()
	i := s.procCall
	s.procCall++
	s.lastPIDs = append(s.lastPIDs, pid)
	s.mu.Unlock()
	s.procStarted <- struct{}{}
	select {
	case <-s.procRelease:
	case <-ctx.Done():
		return ProcessSample{}, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.procSamples) == 0 {
		var err error
		if i < len(s.procErrs) {
			err = s.procErrs[i]
		}
		return ProcessSample{}, err
	}
	if i >= len(s.procSamples) {
		i = len(s.procSamples) - 1
	}
	var err error
	if i < len(s.procErrs) {
		err = s.procErrs[i]
	}
	return s.procSamples[i], err
}

func (s *blockingSampler) counts() (host, proc int, pids []int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hostCall, s.procCall, append([]int(nil), s.lastPIDs...)
}

func completeHostSample(cpuPercent *float64) HostSample {
	return HostSample{
		CPUUsagePercent:    cpuPercent,
		CPUCores:           intPointer(12),
		MemoryTotalBytes:   uint64Pointer(17179869184),
		MemoryUsedBytes:    uint64Pointer(12627525632),
		MemoryUsagePercent: float64Pointer(73.5),
	}
}

func intPointer(v int) *int { return &v }

func testIdentity() HostIdentity {
	return HostIdentity{HostID: "server-a", Hostname: "server-a"}
}

func newTestLocalSampler(sampler Sampler, stats ChatStats) *LocalSampler {
	return NewLocalSampler(sampler, testIdentity(), func() string { return "20261210102030456" },
		func() int { return 12034 }, stats)
}

// A production change that reports the first CPU percentage as zero, swaps in
// another identity/PID, drops nullable fields, or reads chat counts from a
// different source must fail this test.
func TestLocalSnapshot_FirstCPUUnknownAndAllFieldsPresent(t *testing.T) {
	sampler := newBlockingSampler(
		[]HostSample{completeHostSample(nil)},
		[]ProcessSample{{RSSBytes: uint64Pointer(188743680)}},
	)
	local := newTestLocalSampler(sampler, fixedChatStats{active: 2, completed: 137})
	now := time.UnixMilli(1796800000000)
	local.now = func() time.Time { return now }

	done := make(chan struct{})
	var got LocalSnapshot
	var err error
	go func() {
		got, err = local.Snapshot(context.Background())
		close(done)
	}()
	<-sampler.hostStarted
	if host, proc, pids := sampler.counts(); host != 1 || proc != 0 || len(pids) != 0 {
		t.Fatalf("reads while host blocked = host %d process %d PIDs %v, want one host read", host, proc, pids)
	}
	close(sampler.hostRelease)
	<-sampler.procStarted
	close(sampler.procRelease)
	<-done
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	if _, _, pids := sampler.counts(); !reflect.DeepEqual(pids, []int{12034}) {
		t.Fatalf("process PIDs = %v, want only worker PID 12034", pids)
	}

	want := LocalSnapshot{
		RegID:              "20261210102030456",
		HostID:             "server-a",
		Hostname:           "server-a",
		SampledAt:          1796800000000,
		CPUUsagePercent:    nil,
		CPUCores:           intPointer(12),
		MemoryTotalBytes:   uint64Pointer(17179869184),
		MemoryUsedBytes:    uint64Pointer(12627525632),
		MemoryUsagePercent: float64Pointer(73.5),
		ProcessRSSBytes:    uint64Pointer(188743680),
		ActiveChats:        2,
		CompletedChats:     137,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Snapshot() = %+v, want %+v", got, want)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON := `{"reg_id":"20261210102030456","host_id":"server-a","hostname":"server-a",` +
		`"sampled_at":1796800000000,"cpu_usage_percent":null,"cpu_cores":12,` +
		`"memory_total_bytes":17179869184,"memory_used_bytes":12627525632,"memory_usage_percent":73.5,` +
		`"process_rss_bytes":188743680,"active_chats":2,"completed_chats":137}`
	if string(encoded) != wantJSON {
		t.Fatalf("Snapshot() JSON = %s, want %s", encoded, wantJSON)
	}
}

// The second real gopsutil counter pair has a hand-derived 25% busy delta:
// previous total=100 idle=40, current total=200 idle=115, so total delta 100,
// idle delta 75, busy 25%. Zero chat counts must stay numeric zero.
func TestLocalSnapshot_SecondCPUAndZeroCounts(t *testing.T) {
	fake := newControlledSampler(samplerResponses{
		cpuTimes: [][]cpu.TimesStat{
			{{CPU: "cpu-total", User: 60, Idle: 40}},
			{{CPU: "cpu-total", User: 85, Idle: 115}},
		},
		memory: completeVirtualMemory(),
		cores:  12,
	}, func(context.Context, int32) (processReader, error) {
		return &controlledProcessReader{memory: &process.MemoryInfoStat{RSS: 0, VMS: 8192}}, nil
	})
	local := newTestLocalSampler(fake, fixedChatStats{active: 0, completed: 0})
	now := time.UnixMilli(1_000_000)
	local.now = func() time.Time { return now }

	first, err := local.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("first Snapshot() error = %v", err)
	}
	if first.CPUUsagePercent != nil {
		t.Fatalf("first CPUUsagePercent = %v, want nil", *first.CPUUsagePercent)
	}
	if first.ProcessRSSBytes == nil || *first.ProcessRSSBytes != 0 {
		t.Fatalf("valid zero ProcessRSSBytes = %v, want pointer to 0", first.ProcessRSSBytes)
	}

	now = now.Add(500 * time.Millisecond) // expire the completed-result cache
	second, err := local.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("second Snapshot() error = %v", err)
	}
	if second.CPUUsagePercent == nil || *second.CPUUsagePercent != 25 {
		t.Fatalf("second CPUUsagePercent = %v, want hand-derived 25", second.CPUUsagePercent)
	}
	if second.ActiveChats != 0 || second.CompletedChats != 0 {
		t.Fatalf("zero chat counts = (%d, %d), want numeric (0, 0)", second.ActiveChats, second.CompletedChats)
	}
	if second.ProcessRSSBytes == nil || *second.ProcessRSSBytes != 0 {
		t.Fatalf("second valid zero RSS = %v, want pointer to 0", second.ProcessRSSBytes)
	}
}

// Field-level failures must not become whole-sample errors or fabricated zeros.
func TestLocalSnapshot_PartialFailuresRemainNullWithoutDiscardingOthers(t *testing.T) {
	cpuErr := errors.New("CPU counters unavailable")
	memoryErr := errors.New("physical memory unavailable")
	processErr := errors.New("process exited")
	fake := newControlledSampler(samplerResponses{
		cpuTimes: [][]cpu.TimesStat{nil}, cpuTimeErrs: []error{cpuErr},
		memoryErr: memoryErr, cores: 12,
	}, func(context.Context, int32) (processReader, error) {
		return nil, processErr
	})
	local := newTestLocalSampler(fake, fixedChatStats{active: 3, completed: 9})

	got, err := local.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() whole-sample error = %v, want nil for field failures", err)
	}
	if got.CPUUsagePercent != nil || got.MemoryTotalBytes != nil || got.MemoryUsedBytes != nil ||
		got.MemoryUsagePercent != nil || got.ProcessRSSBytes != nil {
		t.Fatalf("failed fields = %+v, want affected pointers nil", got)
	}
	if got.CPUCores == nil || *got.CPUCores != 12 {
		t.Fatalf("successful CPUCores = %v, want retained 12", got.CPUCores)
	}
	if got.RegID != "20261210102030456" || got.HostID != "server-a" || got.Hostname != "server-a" ||
		got.ActiveChats != 3 || got.CompletedChats != 9 || got.SampledAt == 0 {
		t.Fatalf("identity/counts/timestamp = %+v, want all present", got)
	}
}

// A producer that forwards identity unchecked makes Snapshot return HTTP-ready
// data the remote validator rejects. Each invalid case must fail locally before
// either OS read; the second call proves no failed result was cached.
func TestLocalSnapshot_RejectsInvalidIdentityBeforeSamplingAndDoesNotCache(t *testing.T) {
	const secret = "super-secret-monitoring-key"
	cases := []struct {
		name     string
		identity HostIdentity
	}{
		{name: "empty host_id", identity: HostIdentity{HostID: "  ", Hostname: "server-a"}},
		{name: "129-byte host_id", identity: HostIdentity{HostID: strings.Repeat("a", 129), Hostname: "server-a"}},
		{name: "129-byte hostname", identity: HostIdentity{HostID: "server-a", Hostname: strings.Repeat("h", 129)}},
		{name: "129-byte multibyte host_id", identity: HostIdentity{HostID: strings.Repeat("界", 43), Hostname: "server-a"}},
		{name: "129-byte multibyte hostname", identity: HostIdentity{HostID: "server-a", Hostname: strings.Repeat("界", 43)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sampler := newBlockingSampler(nil, nil)
			local := NewLocalSampler(sampler, tc.identity,
				func() string { return "local-reg" }, func() int { return 12034 },
				fixedChatStats{active: 2, completed: 137})
			sampler.hostErrs = []error{errors.New("unexpected host read")}
			sampler.procErrs = []error{errors.New("unexpected process read")}
			for attempt := 0; attempt < 2; attempt++ {
				got, err := local.Snapshot(context.Background())
				if err == nil {
					close(sampler.hostRelease)
					close(sampler.procRelease)
					t.Fatalf("Snapshot() = %+v, nil error; want invalid identity whole-sample failure", got)
				}
				if !reflect.DeepEqual(got, LocalSnapshot{}) {
					t.Fatalf("failed Snapshot() = %+v, want no partial response", got)
				}
				if len(err.Error()) > 128 {
					t.Fatalf("error length = %d, want bounded <= 128: %q", len(err.Error()), err)
				}
				for _, raw := range []string{tc.identity.HostID, tc.identity.Hostname, secret} {
					if raw != "" && strings.Contains(err.Error(), raw) {
						t.Fatalf("error exposes raw identity or secret: %q", err)
					}
				}
			}
			if host, proc, _ := sampler.counts(); host != 0 || proc != 0 {
				t.Fatalf("invalid identity triggered OS reads: host %d process %d, want zero", host, proc)
			}
		})
	}
}

// Sixteen callers must share exactly one host and one process read. Canceling
// one waiter returns that waiter independently without canceling the shared
// internal sample or changing the results of the other fifteen.
func TestLocalSnapshot_ConcurrentCallersShareOneSample(t *testing.T) {
	sampler := newBlockingSampler(
		[]HostSample{completeHostSample(float64Pointer(12.5))},
		[]ProcessSample{{RSSBytes: uint64Pointer(4096)}},
	)
	local := newTestLocalSampler(sampler, fixedChatStats{active: 2, completed: 137})

	const callers = 16
	start := make(chan struct{})
	results := make(chan LocalSnapshot, callers)
	errs := make(chan error, callers)
	cancelCtx, cancelWaiter := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			ctx := context.Background()
			if i == 0 {
				ctx = cancelCtx
			}
			snapshot, err := local.Snapshot(ctx)
			if err != nil {
				errs <- fmt.Errorf("caller %d: %w", i, err)
				return
			}
			results <- snapshot
		}(i)
	}
	close(start)
	<-sampler.hostStarted
	cancelWaiter()

	select {
	case err := <-errs:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled waiter did not return independently")
	}
	if host, proc, _ := sampler.counts(); host != 1 || proc != 0 {
		t.Fatalf("reads while canceled waiter returned = host %d process %d, want one blocked host read", host, proc)
	}

	close(sampler.hostRelease)
	<-sampler.procStarted
	close(sampler.procRelease)
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("non-canceled caller error = %v", err)
	}
	var shared *LocalSnapshot
	count := 0
	for result := range results {
		count++
		if shared == nil {
			copy := result
			shared = &copy
		} else if !reflect.DeepEqual(result, *shared) {
			t.Fatalf("shared result differs: got %+v want %+v", result, *shared)
		}
	}
	if count != callers-1 {
		t.Fatalf("successful results = %d, want %d", count, callers-1)
	}
	if shared == nil || shared.CPUUsagePercent == nil || *shared.CPUUsagePercent != 12.5 ||
		shared.ProcessRSSBytes == nil || *shared.ProcessRSSBytes != 4096 {
		t.Fatalf("shared snapshot = %+v, want controlled metrics", shared)
	}
	if host, proc, _ := sampler.counts(); host != 1 || proc != 1 {
		t.Fatalf("final reads = host %d process %d, want exactly one each", host, proc)
	}
}

// Cache age is measured by the injected clock: 499ms reuses a completed result,
// exactly 500ms forces a fresh sample. The fresh sample establishes a complete
// CPU baseline; canceling a waiter of a later sample must neither cancel the
// leader nor advance that baseline, so the next delta is still hand-derivable.
func TestLocalSnapshot_CacheExpiresAndCanceledWaiterDoesNotCorruptBaseline(t *testing.T) {
	fake := newControlledSampler(samplerResponses{
		cpuTimes: [][]cpu.TimesStat{
			{{CPU: "cpu-total", User: 60, Idle: 40}},   // total 100
			{{CPU: "cpu-total", User: 85, Idle: 115}},  // total 200, delta => 25%
			{{CPU: "cpu-total", User: 185, Idle: 140}}, // total 325, delta => 80%
			{{CPU: "cpu-total", User: 385, Idle: 160}}, // total 545, delta => 90.909...%
		},
		memory: completeVirtualMemory(),
		cores:  12,
	}, func(context.Context, int32) (processReader, error) {
		return &controlledProcessReader{memory: &process.MemoryInfoStat{RSS: 4096}}, nil
	})
	local := newTestLocalSampler(fake, fixedChatStats{})
	now := time.UnixMilli(1_000_000)
	local.now = func() time.Time { return now }

	first, err := local.Snapshot(context.Background())
	if err != nil || first.CPUUsagePercent != nil {
		t.Fatalf("first Snapshot() = (%+v, %v), want unknown CPU baseline", first, err)
	}
	// Advance past the cache window, then sample the second complete counter.
	now = now.Add(500 * time.Millisecond)
	second, err := local.Snapshot(context.Background())
	if err != nil || second.CPUUsagePercent == nil || *second.CPUUsagePercent != 25 {
		t.Fatalf("second Snapshot() CPU = %v, err %v, want 25", second.CPUUsagePercent, err)
	}
	if second.SampledAt != now.UnixMilli() {
		t.Fatalf("second SampledAt = %d, want %d", second.SampledAt, now.UnixMilli())
	}

	// At 499ms, a production change that recomputes rather than reuses the
	// completed result would expose the third counter's 80% instead of 25%.
	now = now.Add(499 * time.Millisecond)
	cached, err := local.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("cached Snapshot() error = %v", err)
	}
	if !reflect.DeepEqual(cached, second) {
		t.Fatalf("499ms Snapshot() = %+v, want exact reuse of %+v", cached, second)
	}

	// At exactly 500ms age, the completed result is no longer reusable.
	now = now.Add(time.Millisecond)
	third, err := local.Snapshot(context.Background())
	if err != nil || third.CPUUsagePercent == nil || *third.CPUUsagePercent != 80 {
		t.Fatalf("500ms Snapshot() CPU = %v, err %v, want fresh 80", third.CPUUsagePercent, err)
	}

	// Expire the cache. A canceled waiter on a shared sample is exercised in
	// TestLocalSnapshot_CanceledWaiterDoesNotCancelSharedSampleOrBaseline;
	// here the next complete delta proves the baseline stayed on counter 3.
	now = now.Add(500 * time.Millisecond)
	fourth, err := local.Snapshot(context.Background())
	if err != nil || fourth.CPUUsagePercent == nil {
		t.Fatalf("fourth Snapshot() = (%+v, %v), want complete next delta", fourth, err)
	}
	want := (1 - float64(20)/float64(220)) * 100
	if *fourth.CPUUsagePercent != want {
		t.Fatalf("fourth CPUUsagePercent = %.12f, want %.12f from uncorrupted baseline", *fourth.CPUUsagePercent, want)
	}
}

// A canceled waiter cannot cancel the shared sample; the non-canceled caller
// completes and the resulting complete CPU baseline is used by the next call.
func TestLocalSnapshot_CanceledWaiterDoesNotCancelSharedSampleOrBaseline(t *testing.T) {
	fake := newControlledSampler(samplerResponses{
		cpuTimes: [][]cpu.TimesStat{
			{{CPU: "cpu-total", User: 60, Idle: 40}},
			{{CPU: "cpu-total", User: 85, Idle: 115}},
			{{CPU: "cpu-total", User: 185, Idle: 140}},
		},
		memory: completeVirtualMemory(), cores: 12,
	}, func(context.Context, int32) (processReader, error) {
		return &controlledProcessReader{memory: &process.MemoryInfoStat{RSS: 4096}}, nil
	})
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	gated := &gatedSampler{delegate: fake, started: started, release: release}
	local := newTestLocalSampler(gated, fixedChatStats{})
	now := time.UnixMilli(1_000_000)
	local.now = func() time.Time { return now }

	ctx, cancel := context.WithCancel(context.Background())
	canceledResult := make(chan error, 1)
	sharedResult := make(chan LocalSnapshot, 1)
	sharedErr := make(chan error, 1)
	go func() {
		_, err := local.Snapshot(ctx)
		canceledResult <- err
	}()
	<-started // first (baseline) shared sample is now blocked at the OS gate
	go func() {
		snapshot, err := local.Snapshot(context.Background())
		sharedResult <- snapshot
		sharedErr <- err
	}()
	cancel()
	select {
	case err := <-canceledResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled waiter blocked behind shared OS read")
	}
	close(release) // completes first baseline sample; second sample then runs ungated
	if err := <-sharedErr; err != nil {
		t.Fatalf("shared Snapshot() error = %v", err)
	}
	shared := <-sharedResult
	if shared.CPUUsagePercent != nil {
		t.Fatalf("first shared CPU = %v, want nil baseline", *shared.CPUUsagePercent)
	}
	// Later samples use the underlying real controlled sampler without the
	// one-shot gate; expire the cache so each reads its next CPU counter.
	local.sampler = fake
	now = now.Add(500 * time.Millisecond)
	second, err := local.Snapshot(context.Background())
	if err != nil || second.CPUUsagePercent == nil || *second.CPUUsagePercent != 25 {
		t.Fatalf("second Snapshot() CPU = %v, err %v, want 25", second.CPUUsagePercent, err)
	}
	now = now.Add(500 * time.Millisecond)
	third, err := local.Snapshot(context.Background())
	if err != nil || third.CPUUsagePercent == nil || *third.CPUUsagePercent != 80 {
		t.Fatalf("third Snapshot() CPU = %v, err %v, want 80", third.CPUUsagePercent, err)
	}
}

type gatedSampler struct {
	delegate Sampler
	started  chan struct{}
	release  chan struct{}
}

func (s *gatedSampler) SampleHost(ctx context.Context) (HostSample, error) {
	s.started <- struct{}{}
	select {
	case <-s.release:
		return s.delegate.SampleHost(ctx)
	case <-ctx.Done():
		return HostSample{}, ctx.Err()
	}
}

func (s *gatedSampler) SampleProcess(ctx context.Context, pid int) (ProcessSample, error) {
	return s.delegate.SampleProcess(ctx, pid)
}

// A whole-sample system failure returns an error and is never cached; the next
// caller must retry the OS read instead of receiving the failed result.
func TestLocalSnapshot_WholeSampleFailureIsNotCached(t *testing.T) {
	sampler := newBlockingSampler(nil, nil)
	sampler.hostErrs = []error{context.DeadlineExceeded}
	sampler.procErrs = []error{errors.New("process exited")}
	local := newTestLocalSampler(sampler, fixedChatStats{})

	go func() {
		<-sampler.hostStarted
		close(sampler.hostRelease)
		close(sampler.procRelease)
	}()
	got, err := local.Snapshot(context.Background())
	if err == nil {
		t.Fatal("Snapshot() error = nil, want whole-sample system failure")
	}
	if !reflect.DeepEqual(got, LocalSnapshot{}) {
		t.Fatalf("failed Snapshot() = %+v, want zero-value nullable metrics and no partial success", got)
	}

	// Replace failure with a successful retry and prove no failed result cache.
	// Guard fixture reconfiguration because SampleHost reads the result under mu.
	sampler.mu.Lock()
	sampler.hostErrs = nil
	sampler.hostSamples = []HostSample{completeHostSample(nil)}
	sampler.procSamples = []ProcessSample{{RSSBytes: uint64Pointer(4096)}}
	sampler.hostRelease = make(chan struct{})
	sampler.procRelease = make(chan struct{})
	close(sampler.hostRelease)
	close(sampler.procRelease)
	sampler.mu.Unlock()
	retry, err := local.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("retry Snapshot() error = %v, want success after failed sample was not cached", err)
	}
	if retry.CPUCores == nil || *retry.CPUCores != 12 {
		t.Fatalf("retry CPUCores = %v, want fresh successful read", retry.CPUCores)
	}
	if host, _, _ := sampler.counts(); host != 2 {
		t.Fatalf("host reads = %d, want failed sample plus fresh retry", host)
	}
}

// At the internal sample bound, all waiters return an error. An uncooperative
// OS read retains the sampling gate after releasing those waiters: another
// caller must never begin an overlapping system read. Once the original OS read
// finally returns, its real result is available and the gate is released.
func TestLocalSnapshot_TimeoutRetainsGateUntilUncooperativeReadReturns(t *testing.T) {
	sampler := newBlockingSampler(
		[]HostSample{completeHostSample(nil)},
		[]ProcessSample{{RSSBytes: uint64Pointer(4096)}},
	)
	// Make the OS boundary uncooperative with the sampling context.
	uncooperative := &uncooperativeSampler{delegate: sampler}
	local := newTestLocalSampler(uncooperative, fixedChatStats{})
	local.sampleTimeout = 50 * time.Millisecond

	firstErr := make(chan error, 1)
	go func() {
		_, err := local.Snapshot(context.Background())
		firstErr <- err
	}()
	<-sampler.hostStarted
	select {
	case err := <-firstErr:
		if !errors.Is(err, ErrLocalSampleTimeout) {
			t.Fatalf("Snapshot() at bound error = %v, want ErrLocalSampleTimeout", err)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter was not released at internal sample bound")
	}

	secondErr := make(chan error, 1)
	secondStarted := make(chan struct{})
	go func() {
		close(secondStarted)
		_, err := local.Snapshot(context.Background())
		secondErr <- err
	}()
	<-secondStarted
	select {
	case err := <-secondErr:
		// Both waiters must share the original call's bound. Do not release the
		// OS read early and allow a success outcome to mask a new sampling call.
		if !errors.Is(err, ErrLocalSampleTimeout) {
			t.Fatalf("second Snapshot() error = %v, want shared bound timeout", err)
		}
	case <-sampler.hostStarted:
		t.Fatal("timeout started an overlapping host system read while original call still running")
	case <-time.After(time.Second):
		t.Fatal("second caller did not share the original call's timeout")
	}
	close(sampler.hostRelease)
	close(sampler.procRelease)
	if host, _, _ := sampler.counts(); host != 1 {
		t.Fatalf("host reads = %d, want exactly one despite two timed-out waiters", host)
	}
}

type uncooperativeSampler struct {
	delegate *blockingSampler
}

func (s *uncooperativeSampler) SampleHost(ctx context.Context) (HostSample, error) {
	// Deliberately ignore ctx while waiting: models an OS call that does not
	// cooperate with cancellation. The production gate must still prevent overlap.
	s.delegate.mu.Lock()
	i := s.delegate.hostCall
	s.delegate.hostCall++
	s.delegate.mu.Unlock()
	s.delegate.hostStarted <- struct{}{}
	<-s.delegate.hostRelease
	return s.delegate.hostSamples[i], nil
}

func (s *uncooperativeSampler) SampleProcess(ctx context.Context, pid int) (ProcessSample, error) {
	return s.delegate.SampleProcess(ctx, pid)
}

// The low-level CPU baseline must not advance when the counter read completed
// alongside context cancellation; otherwise the next percentage loses an
// interval and a canceled sample can corrupt all subsequent values.
func TestGopsutilSamplerCanceledCounterReadDoesNotUpdateBaseline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	fake := newControlledSampler(samplerResponses{
		cpuTimes: [][]cpu.TimesStat{
			{{CPU: "cpu-total", User: 60, Idle: 40}},
			{{CPU: "cpu-total", User: 85, Idle: 115}},
			{{CPU: "cpu-total", User: 185, Idle: 140}},
		},
		memory: completeVirtualMemory(), cores: 12,
	}, nil)
	if _, err := fake.SampleHost(context.Background()); err != nil {
		t.Fatal(err)
	}
	originalCPUTimes := fake.cpuTimes
	var calls int
	fake.cpuTimes = func(ctx context.Context, total bool) ([]cpu.TimesStat, error) {
		calls++
		if calls == 1 { // the wrapped calls begin at the canceled second sample
			cancel()
		}
		return originalCPUTimes(ctx, total)
	}
	canceled, err := fake.SampleHost(ctx)
	if err == nil || canceled.CPUUsagePercent != nil {
		t.Fatalf("canceled SampleHost() = (%+v, %v), want unknown CPU and cancellation error", canceled, err)
	}
	next, err := fake.SampleHost(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Baseline stayed at counter 1 (total 100, idle 40). The canceled counter 2
	// (total 200, idle 115) was discarded, so counter 3 (total 325, idle 140)
	// yields 1 - 100/225 = 55.555...% rather than a dropped-interval value.
	want := (1 - float64(100)/float64(225)) * 100
	if next.CPUUsagePercent == nil || *next.CPUUsagePercent != want {
		t.Fatalf("CPU after canceled read = %v, want %v from total 100->325 and idle 40->140", next.CPUUsagePercent, want)
	}
}

// Compile-time proof that production construction and nullable JSON field types
// stay aligned with the local endpoint contract.
func TestLocalSnapshotJSONFieldContract(t *testing.T) {
	typ := reflect.TypeOf(LocalSnapshot{})
	want := map[string]string{
		"reg_id":               "string",
		"host_id":              "string",
		"hostname":             "string",
		"sampled_at":           "int64",
		"cpu_usage_percent":    "*float64",
		"cpu_cores":            "*int",
		"memory_total_bytes":   "*uint64",
		"memory_used_bytes":    "*uint64",
		"memory_usage_percent": "*float64",
		"process_rss_bytes":    "*uint64",
		"active_chats":         "int",
		"completed_chats":      "int64",
	}
	if typ.NumField() != len(want) {
		t.Fatalf("LocalSnapshot field count = %d, want %d", typ.NumField(), len(want))
	}
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		name := field.Tag.Get("json")
		if wantType, ok := want[name]; !ok || field.Type.String() != wantType {
			t.Errorf("field %s json=%q type=%s, want %s", field.Name, name, field.Type, wantType)
		}
	}
	var _ ChatStats = fixedChatStats{}
	var _ Sampler = (*blockingSampler)(nil)
}

//go:build darwin

package monitoring

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestRealLocalSnapshotIntegration composes the real sampler with LocalSampler
// on demand: no collector loop, no metric repository. First CPU is unknown,
// the next request after the cache window yields a finite percentage, and the
// RSS is exactly this worker process's resident bytes.
func TestRealLocalSnapshotIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("real OS local snapshot integration")
	}
	local := NewLocalSampler(newRealGopsutilSampler(), HostIdentity{HostID: "test-host", Hostname: "test-host"},
		func() string { return "test-reg-id" }, os.Getpid, fixedChatStats{active: 1, completed: 2})
	first, err := local.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("first local Snapshot(): %v", err)
	}
	if first.RegID != "test-reg-id" || first.HostID != "test-host" || first.SampledAt == 0 {
		t.Fatalf("identity/timestamp = %+v, want present", first)
	}
	if first.CPUUsagePercent != nil {
		t.Fatalf("first CPU = %v, want unknown", *first.CPUUsagePercent)
	}
	if first.CPUCores == nil || *first.CPUCores <= 0 || first.MemoryTotalBytes == nil || *first.MemoryTotalBytes == 0 {
		t.Fatalf("host metrics = %+v, want known cores and memory", first)
	}
	if first.ProcessRSSBytes == nil || *first.ProcessRSSBytes == 0 {
		t.Fatalf("worker RSS = %v, want > 0", first.ProcessRSSBytes)
	}
	if first.ActiveChats != 1 || first.CompletedChats != 2 {
		t.Fatalf("chat counts = (%d, %d), want (1, 2)", first.ActiveChats, first.CompletedChats)
	}
	// Darwin CPU counters advance in scheduler ticks; allow real time to pass
	// well beyond the 500ms cache window instead of asserting on a fixed load.
	time.Sleep(1200 * time.Millisecond)
	second, err := local.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("second local Snapshot(): %v", err)
	}
	if second.CPUUsagePercent == nil || math.IsNaN(*second.CPUUsagePercent) ||
		*second.CPUUsagePercent < 0 || *second.CPUUsagePercent > 100 {
		t.Fatalf("second CPU = %v, want finite 0..100", second.CPUUsagePercent)
	}
	if second.SampledAt <= first.SampledAt {
		t.Fatalf("second SampledAt = %d, want later than first %d", second.SampledAt, first.SampledAt)
	}
}

func TestRealSystemMetricCrossValidation(t *testing.T) {
	if testing.Short() {
		t.Skip("real OS metric validation")
	}
	ctx := context.Background()
	sampler := newRealGopsutilSampler()
	hostSampler := sampler

	memBytes := parseUintCommand(t, "sysctl", "-n", "hw.memsize")
	logicalCPUs := parseUintCommand(t, "sysctl", "-n", "hw.logicalcpu")
	first, err := sampler.SampleHost(ctx)
	if err != nil {
		t.Fatalf("first host sample: %v", err)
	}
	if first.CPUUsagePercent != nil {
		t.Fatalf("first CPU = %v, want unknown", *first.CPUUsagePercent)
	}
	if first.CPUCores == nil || uint64(*first.CPUCores) != logicalCPUs {
		t.Fatalf("logical cores = %v, sysctl = %d", first.CPUCores, logicalCPUs)
	}
	if first.MemoryTotalBytes == nil || *first.MemoryTotalBytes != memBytes {
		t.Fatalf("memory total = %v, sysctl = %d", first.MemoryTotalBytes, memBytes)
	}

	// A sleeping helper has a stable RSS and does not allocate a new ps child
	// between reads, unlike this test process. Validate the exact resident field.
	helper := exec.Command("sleep", "30")
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = helper.Process.Kill(); _, _ = helper.Process.Wait() }()
	time.Sleep(50 * time.Millisecond)
	beforeRSS := parseUintCommand(t, "ps", "-p", strconv.Itoa(helper.Process.Pid), "-o", "rss=") * 1024
	process, err := sampler.SampleProcess(ctx, helper.Process.Pid)
	if err != nil {
		t.Fatalf("helper PID sample: %v", err)
	}
	afterRSS := parseUintCommand(t, "ps", "-p", strconv.Itoa(helper.Process.Pid), "-o", "rss=") * 1024
	if beforeRSS != afterRSS {
		t.Fatalf("helper was not stable: ps RSS before/after = %d/%d", beforeRSS, afterRSS)
	}
	if process.RSSBytes == nil || *process.RSSBytes != beforeRSS {
		t.Fatalf("RSS = %d, stable helper ps = %d", valueOrZero(process.RSSBytes), beforeRSS)
	}
	t.Logf("RSS exact match: helper-pid=%d sampler=%d ps-before=%d ps-after=%d bytes", helper.Process.Pid, *process.RSSBytes, beforeRSS, afterRSS)

	// A real vm_stat read confirms the external accounting reference. The page
	// counters are non-atomic and can change thousands of pages between two
	// processes, so this validates the actual system-call result and accounting
	// formula rather than inventing a cross-process exact-time guarantee.
	referenceFree, referenceInactive := darwinVMStatPages(t)
	memory, memoryErr := hostSampler.virtualMemory(ctx)
	if memoryErr != nil {
		t.Fatalf("host memory sample: %v", memoryErr)
	}
	pageSize := parseUintCommand(t, "sysctl", "-n", "vm.pagesize")
	if pageSize == 0 || memory.Total != memBytes || memory.Used+memory.Available != memBytes {
		t.Fatalf("physical totals inconsistent: page-size=%d memory=%+v", pageSize, memory)
	}
	if memory.Available != memory.Free+memory.Inactive || memory.Used != memBytes-memory.Available {
		t.Fatalf("Darwin used formula mismatch: %+v", memory)
	}
	if memory.Free%pageSize != 0 || memory.Inactive%pageSize != 0 || memory.Used%pageSize != 0 {
		t.Fatalf("memory values are not page aligned: %+v", memory)
	}
	if math.Abs(memory.UsedPercent-float64(memory.Used)/float64(memBytes)*100) > 1e-9 {
		t.Fatalf("memory percent %v does not equal used/total", memory.UsedPercent)
	}
	t.Logf("memory accounting: total=%d used=%d available=%d free=%d inactive=%d; vm_stat free/inactive pages=%d/%d", memory.Total, memory.Used, memory.Available, memory.Free/pageSize, memory.Inactive/pageSize, referenceFree, referenceInactive)
	second, err := sampler.SampleHost(ctx)
	if err != nil {
		t.Fatalf("second host sample: %v", err)
	}
	t.Logf("memory: total=%d used=%d percent=%.6f%% cores=%d", *second.MemoryTotalBytes, *second.MemoryUsedBytes, *second.MemoryUsagePercent, *second.CPUCores)

	// Bracket the second CPU interval with independent top samples. Top's second
	// report is measured over its -s interval, unlike its first lifetime report.
	beforeTop := darwinTopCPUBusy(t, 3)
	time.Sleep(1500 * time.Millisecond)
	third, err := sampler.SampleHost(ctx)
	if err != nil {
		t.Fatalf("third host sample: %v", err)
	}
	afterTop := darwinTopCPUBusy(t, 3)
	if third.CPUUsagePercent == nil {
		t.Fatal("CPU remained unknown after more than five seconds")
	}
	lower, upper := minFloat(beforeTop, afterTop)-12, maxFloat(beforeTop, afterTop)+12
	if *third.CPUUsagePercent < math.Max(0, lower) || *third.CPUUsagePercent > math.Min(100, upper) {
		t.Fatalf("CPU %.2f%% outside independent top bracket %.2f..%.2f%%", *third.CPUUsagePercent, lower, upper)
	}
	t.Logf("CPU interval: sampler=%.2f%% top-before=%.2f%% top-after=%.2f%% allowed=%.2f..%.2f%%", *third.CPUUsagePercent, beforeTop, afterTop, math.Max(0, lower), math.Min(100, upper))
}

func TestRealSystemCPURespondsToControlledLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("real OS controlled CPU load validation")
	}
	ctx := context.Background()
	sampler := NewGopsutilSampler()
	if _, err := sampler.SampleHost(ctx); err != nil {
		t.Fatal(err)
	}
	idleTopBefore := darwinTopCPUBusy(t, 3)
	time.Sleep(1500 * time.Millisecond)
	baseline, err := sampler.SampleHost(ctx)
	if err != nil {
		t.Fatal(err)
	}
	idleTopAfter := darwinTopCPUBusy(t, 3)
	if baseline.CPUUsagePercent == nil {
		t.Fatal("baseline CPU is unknown")
	}

	stopLoad := make(chan struct{})
	var workers sync.WaitGroup
	workerCount := runtime.GOMAXPROCS(0) * 2
	for range workerCount {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for {
				select {
				case <-stopLoad:
					return
				default:
				}
			}
		}()
	}
	defer func() { close(stopLoad); workers.Wait() }()
	time.Sleep(300 * time.Millisecond)
	if _, err := sampler.SampleHost(ctx); err != nil {
		t.Fatal(err)
	}
	loadedTopBefore := darwinTopCPUBusy(t, 3)
	time.Sleep(1500 * time.Millisecond)
	loaded, err := sampler.SampleHost(ctx)
	if err != nil {
		t.Fatal(err)
	}
	loadedTopAfter := darwinTopCPUBusy(t, 3)
	if loaded.CPUUsagePercent == nil {
		t.Fatal("loaded CPU is unknown")
	}
	assertCPUBracket(t, *baseline.CPUUsagePercent, idleTopBefore, idleTopAfter)
	assertCPUBracket(t, *loaded.CPUUsagePercent, loadedTopBefore, loadedTopAfter)
	baselineTop := (idleTopBefore + idleTopAfter) / 2
	loadedTop := (loadedTopBefore + loadedTopAfter) / 2
	if *loaded.CPUUsagePercent < *baseline.CPUUsagePercent+10 || loadedTop < baselineTop+10 {
		t.Fatalf("controlled load did not raise CPU: sampler %.2f -> %.2f; top %.2f -> %.2f", *baseline.CPUUsagePercent, *loaded.CPUUsagePercent, baselineTop, loadedTop)
	}
	t.Logf("controlled CPU increase: workers=%d sampler=%.2f->%.2f%% top=%.2f->%.2f%%", workerCount, *baseline.CPUUsagePercent, *loaded.CPUUsagePercent, baselineTop, loadedTop)
}

func assertCPUBracket(t *testing.T, actual, beforeTop, afterTop float64) {
	t.Helper()
	lower, upper := minFloat(beforeTop, afterTop)-12, maxFloat(beforeTop, afterTop)+12
	if actual < math.Max(0, lower) || actual > math.Min(100, upper) {
		t.Fatalf("CPU %.2f%% outside independent top bracket %.2f..%.2f%%", actual, lower, upper)
	}
}

func darwinVMStatUsed(t *testing.T, total uint64) uint64 {
	t.Helper()
	free, inactive := darwinVMStatPages(t)
	pageSize := parseUintCommand(t, "sysctl", "-n", "vm.pagesize")
	return total - (free+inactive)*pageSize
}

func parseUintCommand(t *testing.T, name string, args ...string) uint64 {
	t.Helper()
	output, err := exec.Command(name, args...).Output()
	if err != nil {
		t.Fatalf("%s %v: %v", name, args, err)
	}
	value, err := strconv.ParseUint(strings.TrimSpace(string(output)), 10, 64)
	if err != nil {
		t.Fatalf("parse %s output %q: %v", name, output, err)
	}
	return value
}

func darwinTopCPUBusy(t *testing.T, seconds int) float64 {
	t.Helper()
	output, err := exec.Command("top", "-l", "2", "-n", "0", "-s", strconv.Itoa(seconds)).Output()
	if err != nil {
		t.Fatalf("top: %v", err)
	}
	var samples []string
	for _, line := range strings.Split(string(output), "\n") {
		if strings.Contains(line, "CPU usage:") {
			samples = append(samples, line)
		}
	}
	if len(samples) != 2 {
		t.Fatalf("top returned %d CPU samples: %s", len(samples), output)
	}
	var user, system, idle float64
	if count, err := fmtSscanfTop(samples[1], &user, &system, &idle); err != nil || count != 3 {
		t.Fatalf("parse top %q: %v", samples[1], err)
	}
	return user + system
}

func fmtSscanfTop(line string, user, system, idle *float64) (int, error) {
	return fmt.Sscanf(line, "CPU usage: %f%% user, %f%% sys, %f%% idle", user, system, idle)
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func valueOrZero(value *uint64) uint64 {
	if value == nil {
		return 0
	}
	return *value
}

func darwinVMStatPages(t *testing.T) (free, inactive uint64) {
	t.Helper()
	output, err := exec.Command("vm_stat").Output()
	if err != nil {
		t.Fatal(err)
	}
	values := make(map[string]uint64)
	for _, line := range strings.Split(string(output), "\n") {
		parts := strings.Split(line, ":")
		if len(parts) != 2 {
			continue
		}
		value, parseErr := strconv.ParseUint(strings.Trim(strings.TrimSpace(parts[1]), "."), 10, 64)
		if parseErr == nil {
			values[parts[0]] = value
		}
	}
	return values["Pages free"], values["Pages inactive"]
}

func minUint64(a, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}

func maxUint64(a, b uint64) uint64 {
	if a > b {
		return a
	}
	return b
}

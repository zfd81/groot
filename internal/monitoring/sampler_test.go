package monitoring

import (
	"context"
	"errors"
	"math"
	"os"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/process"
)

// A production bug that invents zero on the first sample or for invalid deltas,
// clamps invalid results, or divides without checking the counters must fail these.
func TestCPUPercentBetween(t *testing.T) {
	validPrevious := cpu.TimesStat{User: 60, Idle: 40}
	validCurrent := cpu.TimesStat{User: 140, Idle: 60}
	tests := []struct {
		name     string
		previous *cpu.TimesStat
		current  cpu.TimesStat
		want     *float64
	}{
		{name: "first sample has no baseline", current: validCurrent},
		{name: "total and idle deltas give busy percent", previous: &validPrevious, current: validCurrent, want: float64Pointer(80)},
		{name: "all additional total counters are included", previous: &cpu.TimesStat{Idle: 40, Iowait: 20}, current: cpu.TimesStat{Idle: 60, Iowait: 20, Irq: 30, Softirq: 40, Steal: 10, Guest: 5, GuestNice: 5, Nice: 20, System: 30, User: 0}, want: float64Pointer(87.5)},
		{name: "total counter reset", previous: &validCurrent, current: validPrevious},
		{name: "zero total delta", previous: &validPrevious, current: validPrevious},
		{name: "idle counter reset", previous: &validPrevious, current: cpu.TimesStat{User: 140, Idle: 30}},
		{name: "negative total", previous: &validPrevious, current: cpu.TimesStat{User: -200, Idle: 60}},
		{name: "negative idle", previous: &validPrevious, current: cpu.TimesStat{User: 140, Idle: -60}},
		{name: "nan total", previous: &validPrevious, current: cpu.TimesStat{User: math.NaN(), Idle: 60}},
		{name: "positive infinite total", previous: &validPrevious, current: cpu.TimesStat{User: math.Inf(1), Idle: 60}},
		{name: "negative infinite total", previous: &validPrevious, current: cpu.TimesStat{User: math.Inf(-1), Idle: 60}},
		{name: "nan idle", previous: &validPrevious, current: cpu.TimesStat{User: 140, Idle: math.NaN()}},
		{name: "infinite idle", previous: &validPrevious, current: cpu.TimesStat{User: 140, Idle: math.Inf(1)}},
		{name: "result above one hundred", previous: &validPrevious, current: cpu.TimesStat{User: 140, Idle: 20}},
		{name: "result below zero", previous: &validPrevious, current: cpu.TimesStat{Idle: 120}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cpuPercentBetween(tt.previous, tt.current)
			if tt.want == nil {
				if got != nil {
					t.Fatalf("cpuPercentBetween() = %v, want nil (not a fabricated zero)", *got)
				}
				return
			}
			if got == nil || *got != *tt.want {
				if got == nil {
					t.Fatalf("cpuPercentBetween() = nil, want %v", *tt.want)
				}
				t.Fatalf("cpuPercentBetween() = %v, want %v", *got, *tt.want)
			}
		})
	}
}

func float64Pointer(v float64) *float64 { return &v }
func uint64Pointer(v uint64) *uint64    { return &v }

// newRealGopsutilSampler gives real-system tests the concrete sampler type so
// they can inspect its injected OS boundaries without a production type
// assertion on the Sampler interface.
func newRealGopsutilSampler() *gopsutilSampler {
	return &gopsutilSampler{
		cpuTimes:      cpu.TimesWithContext,
		virtualMemory: mem.VirtualMemoryWithContext,
		cpuCounts:     cpu.CountsWithContext,
		newProcess:    newProcessReader,
	}
}

type samplerResponses struct {
	cpuTimes    [][]cpu.TimesStat
	cpuTimeErrs []error
	memory      *mem.VirtualMemoryStat
	memoryErr   error
	cores       int
	coresErr    error
}

func newControlledSampler(responses samplerResponses, newProcess func(context.Context, int32) (processReader, error)) *gopsutilSampler {
	var cpuCall int
	return &gopsutilSampler{
		cpuTimes: func(context.Context, bool) ([]cpu.TimesStat, error) {
			i := cpuCall
			cpuCall++
			if i >= len(responses.cpuTimes) {
				i = len(responses.cpuTimes) - 1
			}
			var err error
			if i < len(responses.cpuTimeErrs) {
				err = responses.cpuTimeErrs[i]
			}
			return responses.cpuTimes[i], err
		},
		virtualMemory: func(context.Context) (*mem.VirtualMemoryStat, error) {
			return responses.memory, responses.memoryErr
		},
		cpuCounts: func(context.Context, bool) (int, error) {
			return responses.cores, responses.coresErr
		},
		newProcess: newProcess,
	}
}

func completeVirtualMemory() *mem.VirtualMemoryStat {
	return &mem.VirtualMemoryStat{
		Total: 1000, Used: 600, UsedPercent: 60, Available: 400, Free: 100,
		Active: 200, Inactive: 300, Wired: 100, Buffers: 10, Cached: 20,
	}
}

func validCPUTimes() []cpu.TimesStat {
	return []cpu.TimesStat{{CPU: "cpu-total", User: 60, Idle: 40}}
}

// Each fake process returns complete memory data. A sampler that reads a parent,
// a child, the wrong RSS field, or converts a missing read to zero must fail.
func TestGopsutilSamplerSampleProcessReadsOnlySpecifiedPID(t *testing.T) {
	var requestedPIDs []int32
	fake := newControlledSampler(samplerResponses{}, func(_ context.Context, pid int32) (processReader, error) {
		requestedPIDs = append(requestedPIDs, pid)
		return &controlledProcessReader{
			memory: &process.MemoryInfoStat{RSS: 4096, VMS: 8192, HWM: 5000, Data: 100, Stack: 50, Locked: 20, Swap: 10},
		}, nil
	})

	got, err := fake.SampleProcess(context.Background(), 12034)
	if err != nil {
		t.Fatalf("SampleProcess() error = %v", err)
	}
	if len(requestedPIDs) != 1 || requestedPIDs[0] != 12034 {
		t.Fatalf("new process PIDs = %v, want only [12034]", requestedPIDs)
	}
	if got.RSSBytes == nil || *got.RSSBytes != 4096 {
		t.Fatalf("RSSBytes = %v, want exactly specified PID RSS 4096", got.RSSBytes)
	}
}

// If the OS read fails, the sampler must not expose its zeroed output as RSS.
func TestGopsutilSamplerSampleProcessReadFailureReturnsNilRSSAndError(t *testing.T) {
	readErr := errors.New("proc_pidinfo failed")
	fake := newControlledSampler(samplerResponses{}, func(_ context.Context, pid int32) (processReader, error) {
		return &controlledProcessReader{memory: &process.MemoryInfoStat{RSS: 0}, err: readErr}, nil
	})
	got, err := fake.SampleProcess(context.Background(), 12034)
	if !errors.Is(err, readErr) {
		t.Fatalf("SampleProcess() error = %v, want proc_pidinfo failure", err)
	}
	if got.RSSBytes != nil {
		t.Fatalf("RSSBytes = %d, want nil after failed OS read", *got.RSSBytes)
	}
}

func TestGopsutilSamplerSampleProcessErrorsRemainUnknown(t *testing.T) {
	readErr := errors.New("process exited")
	fake := newControlledSampler(samplerResponses{}, func(_ context.Context, pid int32) (processReader, error) {
		return &controlledProcessReader{err: readErr}, nil
	})
	got, err := fake.SampleProcess(context.Background(), 7)
	if !errors.Is(err, readErr) {
		t.Fatalf("SampleProcess() error = %v, want read error", err)
	}
	if got.RSSBytes != nil {
		t.Fatalf("RSSBytes = %v, want nil on read failure", *got.RSSBytes)
	}

	newErr := errors.New("process does not exist")
	fake = newControlledSampler(samplerResponses{}, func(_ context.Context, pid int32) (processReader, error) {
		return nil, newErr
	})
	got, err = fake.SampleProcess(context.Background(), 7)
	if !errors.Is(err, newErr) || got.RSSBytes != nil {
		t.Fatalf("SampleProcess() = (%+v, %v), want nil RSS and constructor error", got, err)
	}
}

type controlledProcessReader struct {
	memory *process.MemoryInfoStat
	err    error
}

func (r *controlledProcessReader) MemoryInfoWithContext(context.Context) (*process.MemoryInfoStat, error) {
	return r.memory, r.err
}

// A host reader failure must not zero its field or discard successful fields.
func TestGopsutilSamplerSampleHostPreservesIndependentFields(t *testing.T) {
	responses := samplerResponses{
		cpuTimes: [][]cpu.TimesStat{validCPUTimes(), {{CPU: "cpu-total", User: 140, Idle: 60}}},
		memory:   completeVirtualMemory(),
		cores:    8,
	}
	fake := newControlledSampler(responses, nil)
	first, err := fake.SampleHost(context.Background())
	if err != nil {
		t.Fatalf("first SampleHost() error = %v", err)
	}
	if first.CPUUsagePercent != nil {
		t.Fatalf("first CPUUsagePercent = %v, want nil", *first.CPUUsagePercent)
	}
	if first.CPUCores == nil || *first.CPUCores != 8 {
		t.Fatalf("CPUCores = %v, want 8", first.CPUCores)
	}
	assertHostMemory(t, first, 1000, 600, 60)

	second, err := fake.SampleHost(context.Background())
	if err != nil {
		t.Fatalf("second SampleHost() error = %v", err)
	}
	if second.CPUUsagePercent == nil || *second.CPUUsagePercent != 80 {
		t.Fatalf("second CPUUsagePercent = %v, want 80", second.CPUUsagePercent)
	}

	cpuErr := errors.New("cpu counters unavailable")
	responses = samplerResponses{
		cpuTimes: [][]cpu.TimesStat{validCPUTimes(), nil}, cpuTimeErrs: []error{nil, cpuErr},
		memory: completeVirtualMemory(), cores: 8,
	}
	fake = newControlledSampler(responses, nil)
	if _, err = fake.SampleHost(context.Background()); err != nil {
		t.Fatalf("baseline SampleHost() error = %v", err)
	}
	got, err := fake.SampleHost(context.Background())
	if !errors.Is(err, cpuErr) {
		t.Fatalf("SampleHost() error = %v, want CPU error", err)
	}
	if got.CPUUsagePercent != nil {
		t.Fatalf("CPUUsagePercent after error = %v, want nil", *got.CPUUsagePercent)
	}
	if got.CPUCores == nil || *got.CPUCores != 8 {
		t.Fatalf("CPUCores after CPU times error = %v, want 8", got.CPUCores)
	}
	assertHostMemory(t, got, 1000, 600, 60)
}

func TestGopsutilSamplerSampleHostMemoryErrorDoesNotFakeZero(t *testing.T) {
	memoryErr := errors.New("physical memory unavailable")
	fake := newControlledSampler(samplerResponses{
		cpuTimes:  [][]cpu.TimesStat{validCPUTimes(), {{CPU: "cpu-total", User: 140, Idle: 60}}},
		memoryErr: memoryErr, cores: 8,
	}, nil)
	if _, err := fake.SampleHost(context.Background()); !errors.Is(err, memoryErr) {
		t.Fatalf("baseline SampleHost() error = %v, want only expected memory error", err)
	}
	got, err := fake.SampleHost(context.Background())
	if !errors.Is(err, memoryErr) {
		t.Fatalf("SampleHost() error = %v, want memory error", err)
	}
	if got.MemoryTotalBytes != nil || got.MemoryUsedBytes != nil || got.MemoryUsagePercent != nil {
		t.Fatalf("memory sample after error = %+v, want all memory fields nil", got)
	}
	if got.CPUUsagePercent == nil || *got.CPUUsagePercent != 80 || got.CPUCores == nil || *got.CPUCores != 8 {
		t.Fatalf("independent CPU sample = %+v, want 80%% and 8 cores", got)
	}
}

func TestGopsutilSamplerSampleHostCoreErrorDoesNotDiscardOtherMetrics(t *testing.T) {
	coresErr := errors.New("core count unavailable")
	fake := newControlledSampler(samplerResponses{
		cpuTimes: [][]cpu.TimesStat{validCPUTimes()}, memory: completeVirtualMemory(), coresErr: coresErr,
	}, nil)
	got, err := fake.SampleHost(context.Background())
	if !errors.Is(err, coresErr) {
		t.Fatalf("SampleHost() error = %v, want core error", err)
	}
	if got.CPUCores != nil {
		t.Fatalf("CPUCores = %v, want nil", *got.CPUCores)
	}
	assertHostMemory(t, got, 1000, 600, 60)
}

func TestGopsutilSamplerSampleHostRejectsInvalidPhysicalMemory(t *testing.T) {
	fake := newControlledSampler(samplerResponses{
		cpuTimes: [][]cpu.TimesStat{validCPUTimes()}, cores: 8,
		memory: &mem.VirtualMemoryStat{Total: 1000, Used: 600, UsedPercent: math.NaN()},
	}, nil)
	got, err := fake.SampleHost(context.Background())
	if err == nil {
		t.Fatal("SampleHost() error = nil, want invalid memory percentage error")
	}
	if got.MemoryTotalBytes == nil || *got.MemoryTotalBytes != 1000 || got.MemoryUsedBytes == nil || *got.MemoryUsedBytes != 600 {
		t.Fatalf("valid byte fields = %+v, want total 1000 and used 600", got)
	}
	if got.MemoryUsagePercent != nil {
		t.Fatalf("MemoryUsagePercent = %v, want nil for NaN", *got.MemoryUsagePercent)
	}
}

func TestGopsutilSamplerSampleHostRejectsEmptyAndMultipleCPUCounters(t *testing.T) {
	for name, times := range map[string][]cpu.TimesStat{
		"empty":                         {},
		"per CPU rather than aggregate": {{User: 1, Idle: 1}, {User: 2, Idle: 2}},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newControlledSampler(samplerResponses{
				cpuTimes: [][]cpu.TimesStat{times}, memory: completeVirtualMemory(), cores: 8,
			}, nil)
			got, err := fake.SampleHost(context.Background())
			if err == nil {
				t.Fatal("SampleHost() error = nil, want aggregate CPU shape error")
			}
			if got.CPUUsagePercent != nil {
				t.Fatalf("CPUUsagePercent = %v, want nil", *got.CPUUsagePercent)
			}
			assertHostMemory(t, got, 1000, 600, 60)
		})
	}
}

func assertHostMemory(t *testing.T, got HostSample, total, used uint64, percent float64) {
	t.Helper()
	if got.MemoryTotalBytes == nil || *got.MemoryTotalBytes != total ||
		got.MemoryUsedBytes == nil || *got.MemoryUsedBytes != used ||
		got.MemoryUsagePercent == nil || *got.MemoryUsagePercent != percent {
		t.Fatalf("memory = (total %v, used %v, percent %v), want (%d, %d, %g)",
			got.MemoryTotalBytes, got.MemoryUsedBytes, got.MemoryUsagePercent, total, used, percent)
	}
}

// These are non-exact smoke checks: no real machine load value is assumed.
func TestGopsutilSamplerRealSmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real OS smoke test in short mode")
	}
	sampler := NewGopsutilSampler()
	first, err := sampler.SampleHost(context.Background())
	if err != nil {
		t.Fatalf("first real SampleHost() error = %v", err)
	}
	if first.CPUUsagePercent != nil {
		t.Fatalf("first real CPUUsagePercent = %v, want nil", *first.CPUUsagePercent)
	}
	if first.CPUCores == nil || *first.CPUCores <= 0 {
		t.Fatalf("real logical CPUCores = %v, want > 0", first.CPUCores)
	}
	if first.MemoryTotalBytes == nil || *first.MemoryTotalBytes == 0 || first.MemoryUsedBytes == nil {
		t.Fatalf("real physical memory = %+v, want positive total and known used bytes", first)
	}
	if first.MemoryUsagePercent == nil || *first.MemoryUsagePercent < 0 || *first.MemoryUsagePercent > 100 {
		t.Fatalf("real MemoryUsagePercent = %v, want 0..100", first.MemoryUsagePercent)
	}

	// Darwin's HOST_CPU_LOAD_INFO advances in scheduler ticks (typically 10 ms).
	// Immediate calls therefore legitimately produce a zero total delta. Poll
	// only for an advancing counter; never require a particular real load value.
	deadline := time.Now().Add(3 * time.Second)
	var second HostSample
	for {
		second, err = sampler.SampleHost(context.Background())
		if err != nil {
			t.Fatalf("second real SampleHost() error = %v", err)
		}
		if second.CPUUsagePercent != nil || !time.Now().Before(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if second.CPUUsagePercent == nil || math.IsNaN(*second.CPUUsagePercent) || math.IsInf(*second.CPUUsagePercent, 0) ||
		*second.CPUUsagePercent < 0 || *second.CPUUsagePercent > 100 {
		t.Fatalf("second real CPUUsagePercent = %v, want finite 0..100", second.CPUUsagePercent)
	}

	processSample, err := sampler.SampleProcess(context.Background(), os.Getpid())
	if err != nil {
		t.Fatalf("real SampleProcess() error = %v", err)
	}
	if processSample.RSSBytes == nil || *processSample.RSSBytes == 0 {
		t.Fatalf("real current process RSS = %v, want > 0", processSample.RSSBytes)
	}
}

func TestGopsutilSamplerRealUnknownProcess(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real OS smoke test in short mode")
	}
	got, err := NewGopsutilSampler().SampleProcess(context.Background(), -1)
	if err == nil {
		t.Fatal("SampleProcess(-1) error = nil, want OS error")
	}
	if got.RSSBytes != nil {
		t.Fatalf("SampleProcess(-1) RSS = %v, want nil", *got.RSSBytes)
	}
}

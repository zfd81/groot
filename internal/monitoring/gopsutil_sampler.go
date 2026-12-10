package monitoring

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/process"
)

// processReader is the one gopsutil process operation needed by the sampler.
// Keeping this narrow lets tests provide memory for one exact PID without
// reading the real process table or traversing children.
type processReader interface {
	MemoryInfoWithContext(ctx context.Context) (*process.MemoryInfoStat, error)
}

// gopsutilSampler retains the previous aggregate CPU counters. Its intended
// owner is a LocalSampler, whose single-flight sampling gate serializes access;
// it has no shared global baseline and never sleeps to obtain a percentage.
type gopsutilSampler struct {
	previousCPUTimes *cpu.TimesStat
	cpuTimes         func(context.Context, bool) ([]cpu.TimesStat, error)
	virtualMemory    func(context.Context) (*mem.VirtualMemoryStat, error)
	cpuCounts        func(context.Context, bool) (int, error)
	newProcess       func(context.Context, int32) (processReader, error)
}

// NewGopsutilSampler constructs a sampler backed by gopsutil, with the checked
// Darwin process read needed to avoid gopsutil's ignored proc_pidinfo result.
func NewGopsutilSampler() Sampler {
	return &gopsutilSampler{
		cpuTimes:      cpu.TimesWithContext,
		virtualMemory: mem.VirtualMemoryWithContext,
		cpuCounts:     cpu.CountsWithContext,
		newProcess:    newProcessReader,
	}
}

// SampleHost samples all available fields even when another field fails. The
// returned error joins field-level errors, while successful fields remain set.
func (s *gopsutilSampler) SampleHost(ctx context.Context) (HostSample, error) {
	var sample HostSample
	var errs []error

	times, err := s.cpuTimes(ctx, false)
	if err != nil {
		errs = append(errs, fmt.Errorf("sample CPU times: %w", err))
	} else if len(times) != 1 {
		errs = append(errs, fmt.Errorf("sample CPU times: expected one aggregate counter, got %d", len(times)))
	} else if ctxErr := ctx.Err(); ctxErr != nil {
		// A counter read that completes alongside cancellation is not a complete
		// sample: advancing the baseline here would silently drop an interval
		// from the next percentage. Keep the previous baseline untouched.
		errs = append(errs, fmt.Errorf("sample CPU times: %w", ctxErr))
	} else {
		current := times[0]
		sample.CPUUsagePercent = cpuPercentBetween(s.previousCPUTimes, current)
		previous := current
		s.previousCPUTimes = &previous
	}

	cores, err := s.cpuCounts(ctx, true)
	if err != nil {
		errs = append(errs, fmt.Errorf("sample logical CPU cores: %w", err))
	} else if cores <= 0 {
		errs = append(errs, fmt.Errorf("sample logical CPU cores: invalid count %d", cores))
	} else {
		sample.CPUCores = &cores
	}

	memory, err := s.virtualMemory(ctx)
	if err != nil {
		errs = append(errs, fmt.Errorf("sample physical memory: %w", err))
	} else if memory == nil {
		errs = append(errs, errors.New("sample physical memory: nil result"))
	} else {
		total, used := memory.Total, memory.Used
		sample.MemoryTotalBytes = &total
		sample.MemoryUsedBytes = &used
		if validPercentage(memory.UsedPercent) {
			percent := memory.UsedPercent
			sample.MemoryUsagePercent = &percent
		} else {
			errs = append(errs, fmt.Errorf("sample physical memory: invalid used percentage %v", memory.UsedPercent))
		}
	}

	return sample, errors.Join(errs...)
}

// SampleProcess reads only the supplied PID's memory information. It does not
// inspect the supervisor or enumerate and aggregate descendant processes.
func (s *gopsutilSampler) SampleProcess(ctx context.Context, pid int) (ProcessSample, error) {
	if pid <= 0 || int64(pid) > math.MaxInt32 {
		return ProcessSample{}, fmt.Errorf("sample process RSS: invalid PID %d", pid)
	}
	worker, err := s.newProcess(ctx, int32(pid))
	if err != nil {
		return ProcessSample{}, fmt.Errorf("open worker PID %d: %w", pid, err)
	}
	memory, err := worker.MemoryInfoWithContext(ctx)
	if err != nil {
		return ProcessSample{}, fmt.Errorf("sample worker PID %d RSS: %w", pid, err)
	}
	if memory == nil {
		return ProcessSample{}, fmt.Errorf("sample worker PID %d RSS: nil result", pid)
	}
	rss := memory.RSS
	return ProcessSample{RSSBytes: &rss}, nil
}

// cpuPercentBetween computes busy time between two cumulative snapshots.
// Invalid, non-finite, reset, zero-denominator, and out-of-range data is
// unknown rather than a fabricated zero or a clamped percentage.
func cpuPercentBetween(previous *cpu.TimesStat, current cpu.TimesStat) *float64 {
	if previous == nil {
		return nil
	}
	previousTotal, currentTotal := previous.Total(), current.Total()
	previousIdle, currentIdle := previous.Idle+previous.Iowait, current.Idle+current.Iowait
	if !finiteNonNegative(previousTotal) || !finiteNonNegative(currentTotal) ||
		!finiteNonNegative(previousIdle) || !finiteNonNegative(currentIdle) {
		return nil
	}
	totalDelta, idleDelta := currentTotal-previousTotal, currentIdle-previousIdle
	if !finiteNonNegative(totalDelta) || !finiteNonNegative(idleDelta) || totalDelta <= 0 {
		return nil
	}
	percent := (1 - idleDelta/totalDelta) * 100
	if !validPercentage(percent) {
		return nil
	}
	return &percent
}

func finiteNonNegative(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0
}

func validPercentage(value float64) bool {
	return finiteNonNegative(value) && value <= 100
}

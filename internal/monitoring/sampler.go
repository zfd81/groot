package monitoring

import "context"

// HostSample contains independently nullable host metrics. Nil means the
// corresponding metric could not be sampled; it is never a substitute zero.
type HostSample struct {
	CPUUsagePercent    *float64
	CPUCores           *int
	MemoryTotalBytes   *uint64
	MemoryUsedBytes    *uint64
	MemoryUsagePercent *float64
}

// ProcessSample is the resident memory of exactly one worker process.
type ProcessSample struct {
	RSSBytes *uint64
}

// Sampler isolates operating-system reads from the monitoring collector.
type Sampler interface {
	SampleHost(ctx context.Context) (HostSample, error)
	SampleProcess(ctx context.Context, pid int) (ProcessSample, error)
}

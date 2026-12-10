package monitoring

import (
	"context"
	"errors"
	"sync"
	"time"
)

const (
	// localCacheTTL bounds reuse of one completed sample. It is deliberately
	// short: concurrent browser/manual refreshes share a system read, but the
	// snapshot never becomes a long-lived metric cache.
	localCacheTTL = 500 * time.Millisecond
	// localSampleTimeout is the shared in-flight sample's internal bound. It is
	// independent of any individual waiter's request context.
	localSampleTimeout = 5 * time.Second
)

// ErrLocalSampleTimeout reports that the shared system sample exceeded its
// internal bound. The operating-system read is not claimed to be force-killed:
// an uncooperative call keeps the sampling gate until it actually returns, so
// a timeout can never start an overlapping read.
var ErrLocalSampleTimeout = errors.New("local monitoring sample exceeded internal bound")

// validateLocalHostIdentity applies the same identity contract as the remote
// decoder. Its public error deliberately contains neither raw identity values
// nor any secret, unlike the remote decoder's bounded-length diagnostic.
func validateLocalHostIdentity(identity HostIdentity) error {
	if validHostIdentity(identity.HostID) != nil || validHostIdentity(identity.Hostname) != nil {
		return errors.New("local monitoring host identity is empty or exceeds 128 bytes")
	}
	return nil
}

// LocalSnapshot is the response payload of GET /web/monitoring/local. Nullable
// metric pointers encode JSON null; chat counts and sampled_at are always
// numeric, including when their value is zero.
type LocalSnapshot struct {
	RegID              string   `json:"reg_id"`
	HostID             string   `json:"host_id"`
	Hostname           string   `json:"hostname"`
	SampledAt          int64    `json:"sampled_at"`
	CPUUsagePercent    *float64 `json:"cpu_usage_percent"`
	CPUCores           *int     `json:"cpu_cores"`
	MemoryTotalBytes   *uint64  `json:"memory_total_bytes"`
	MemoryUsedBytes    *uint64  `json:"memory_used_bytes"`
	MemoryUsagePercent *float64 `json:"memory_usage_percent"`
	ProcessRSSBytes    *uint64  `json:"process_rss_bytes"`
	ActiveChats        int      `json:"active_chats"`
	CompletedChats     int64    `json:"completed_chats"`
}

// ChatStats is the monitoring-facing view of the agent runtime's top-level
// chat request counters. *agent.RuntimeState satisfies it without this package
// importing the agent package.
type ChatStats interface {
	ActiveChatCount() int
	CompletedChatCount() int64
}

// cachedLocalSnapshot is one successfully completed shared sample. Failed or
// canceled samples are never stored here.
type cachedLocalSnapshot struct {
	snapshot LocalSnapshot
	// completedAt is taken from LocalSampler.now at sample completion, the same
	// instant represented by snapshot.SampledAt.
	completedAt time.Time
}

// localCall is a single in-flight system sample. settled closes only after the
// sampler calls have actually returned, not merely when a waiter stops waiting.
// deadline is shared by every waiter of this call.
type localCall struct {
	settled  chan struct{}
	deadline time.Time
	snapshot LocalSnapshot
	err      error
}

// LocalSampler performs on-demand host and worker-process reads. There is no
// background goroutine or ticker: a goroutine exists only while a caller has
// requested a sample, and at most one system sample is in flight at a time.
type LocalSampler struct {
	sampler  Sampler
	identity HostIdentity
	selfID   func() string
	pid      func() int
	stats    ChatStats

	now           func() time.Time
	cacheTTL      time.Duration
	sampleTimeout time.Duration

	mu       sync.Mutex
	cache    cachedLocalSnapshot
	inflight *localCall
}

// NewLocalSampler constructs the on-demand local snapshot component. selfID and
// pid are evaluated per sample so a restarted worker never reports stale
// process identity; stats reads the current in-process chat counters.
func NewLocalSampler(sampler Sampler, identity HostIdentity, selfID func() string,
	pid func() int, stats ChatStats) *LocalSampler {
	return &LocalSampler{
		sampler:       sampler,
		identity:      identity,
		selfID:        selfID,
		pid:           pid,
		stats:         stats,
		now:           time.Now,
		cacheTTL:      localCacheTTL,
		sampleTimeout: localSampleTimeout,
	}
}

// Snapshot returns this instance's own metrics. A completed result is shared
// with concurrent callers and reused only while younger than 500ms. Field-level
// failures leave nil pointers and a nil error; an invalid host identity,
// cancellation of the whole shared sample, its internal timeout, or a total
// system failure returns an error and is never cached. A waiter's own context
// cancellation affects only that waiter.
func (s *LocalSampler) Snapshot(ctx context.Context) (LocalSnapshot, error) {
	if err := validateLocalHostIdentity(s.identity); err != nil {
		return LocalSnapshot{}, err
	}
	s.mu.Lock()
	if s.inflight == nil && !s.cache.completedAt.IsZero() &&
		s.now().Sub(s.cache.completedAt) < s.cacheTTL {
		snapshot := s.cache.snapshot
		s.mu.Unlock()
		return snapshot, nil
	}
	call := s.inflight
	if call == nil {
		call = &localCall{
			settled:  make(chan struct{}),
			deadline: s.now().Add(s.sampleTimeout),
		}
		s.inflight = call
		go s.runSample(call)
	}
	s.mu.Unlock()

	// The timeout timer belongs to this waiter, but its deadline belongs to the
	// shared call: all waiters are released at the same internal bound, while a
	// late caller gets only the remaining time rather than a fresh full timeout.
	timer := time.NewTimer(call.deadline.Sub(s.now()))
	defer timer.Stop()
	select {
	case <-call.settled:
		return call.snapshot, call.err
	case <-timer.C:
		return LocalSnapshot{}, ErrLocalSampleTimeout
	case <-ctx.Done():
		return LocalSnapshot{}, ctx.Err()
	}
}

// runSample owns the sampling gate from call creation until both system reads
// return. Its context has the internal five-second bound and is not a child of
// any request context, so one waiter's cancellation cannot corrupt the shared
// CPU baseline. If the OS ignores cancellation, this goroutine stays blocked
// and inflight stays set, preventing any overlapping system read.
func (s *LocalSampler) runSample(call *localCall) {
	ctx, cancel := context.WithTimeout(context.Background(), s.sampleTimeout)
	defer cancel()

	host, hostErr := s.sampler.SampleHost(ctx)
	process, processErr := s.sampler.SampleProcess(ctx, s.pid())

	snapshot := LocalSnapshot{
		RegID:              s.selfID(),
		HostID:             s.identity.HostID,
		Hostname:           s.identity.Hostname,
		CPUUsagePercent:    host.CPUUsagePercent,
		CPUCores:           host.CPUCores,
		MemoryTotalBytes:   host.MemoryTotalBytes,
		MemoryUsedBytes:    host.MemoryUsedBytes,
		MemoryUsagePercent: host.MemoryUsagePercent,
		ProcessRSSBytes:    process.RSSBytes,
	}
	// Chat counters are process-local known values and remain present even when
	// an OS metric read fails.
	snapshot.ActiveChats = s.stats.ActiveChatCount()
	snapshot.CompletedChats = s.stats.CompletedChatCount()

	// Field-level sampler errors are represented by nil fields. A canceled or
	// wholly empty sample is a whole-sample failure and must not be shared or
	// cached as if it were a successful partial sample.
	var err error
	if ctxErr := ctx.Err(); ctxErr != nil {
		err = ctxErr
		snapshot = LocalSnapshot{}
	} else if emptyHostSample(host) && hostErr != nil && process.RSSBytes == nil && processErr != nil {
		err = errors.Join(hostErr, processErr)
		snapshot = LocalSnapshot{}
	} else {
		snapshot.SampledAt = s.now().UnixMilli()
	}

	s.mu.Lock()
	if err == nil {
		s.cache = cachedLocalSnapshot{snapshot: snapshot, completedAt: s.now()}
	}
	call.snapshot = snapshot
	call.err = err
	s.inflight = nil
	close(call.settled)
	s.mu.Unlock()
}

// emptyHostSample reports whether every host metric is unknown.
func emptyHostSample(s HostSample) bool {
	return s.CPUUsagePercent == nil && s.CPUCores == nil && s.MemoryTotalBytes == nil &&
		s.MemoryUsedBytes == nil && s.MemoryUsagePercent == nil
}

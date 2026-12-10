package monitoring

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/zfd81/groot/internal/logger"
)

const (
	StatusFresh       = "fresh"
	StatusUnavailable = "unavailable"

	PendingHostID   = "__pending__"
	PendingHostname = "主机归属待确认"

	overviewTotalTimeout   = 2 * time.Second
	overviewRemoteTimeout  = 1500 * time.Millisecond
	overviewMaxWorkers     = 8
	overviewFailureLogRate = 10 * time.Second
)

// LocalSnapshotter is the local-only sampling operation. It never reads the
// cluster member registry or makes a remote request. *LocalSampler satisfies it.
type LocalSnapshotter interface {
	Snapshot(context.Context) (LocalSnapshot, error)
}

// Overview is the top-level snapshot returned by GET /web/monitoring/overview.
type Overview struct {
	Self       string `json:"self"`
	ServerTime int64  `json:"server_time"`
	Hosts      []Host `json:"hosts"`
}

// Host represents one machine (or the pending group).
type Host struct {
	HostID        string      `json:"host_id"`
	Hostname      string      `json:"hostname"`
	Current       bool        `json:"current"`
	InstanceCount int         `json:"instance_count"`
	Metrics       HostMetrics `json:"metrics"`
	Instances     []Instance  `json:"instances"`
}

// HostMetrics holds the selected host-level sample.
type HostMetrics struct {
	Status             string   `json:"status"`
	SampledAt          int64    `json:"sampled_at"`
	CPUUsagePercent    *float64 `json:"cpu_usage_percent"`
	CPUCores           *int64   `json:"cpu_cores"`
	MemoryTotalBytes   *int64   `json:"memory_total_bytes"`
	MemoryUsedBytes    *int64   `json:"memory_used_bytes"`
	MemoryUsagePercent *float64 `json:"memory_usage_percent"`
	ReporterRegID      string   `json:"reporter_reg_id"`
}

// Instance represents one Groot worker process.
type Instance struct {
	RegID   string          `json:"reg_id"`
	HostID  string          `json:"host_id"`
	Address string          `json:"address"`
	Role    string          `json:"role"`
	Pid     int             `json:"pid"`
	Current bool            `json:"current"`
	Metrics InstanceMetrics `json:"metrics"`
}

// InstanceMetrics holds the per-instance sample.
type InstanceMetrics struct {
	Status          string   `json:"status"`
	SampledAt       int64    `json:"sampled_at"`
	ProcessRSSBytes *int64   `json:"process_rss_bytes"`
	MemoryPercent   *float64 `json:"memory_percent"`
	ActiveChats     *int64   `json:"active_chats"`
	CompletedChats  *int64   `json:"completed_chats"`
}

// OverviewService aggregates member local/remote snapshots into one view.
type OverviewService struct {
	members MemberLister
	local   LocalSnapshotter
	remote  RemoteClient
	log     *logger.Logger
	now     func() time.Time

	totalTimeout  time.Duration
	remoteTimeout time.Duration
	maxWorkers    int

	logMu              sync.Mutex
	lastFailureSummary time.Time
}

// NewOverviewService creates the aggregation service. local samples the current
// instance directly; remote queries other members over signed HTTP. log records
// rate-limited, sanitized summaries of member failures.
func NewOverviewService(members MemberLister, local LocalSnapshotter, remote RemoteClient, log *logger.Logger) *OverviewService {
	if log == nil {
		log = logger.NewNop()
	}
	return &OverviewService{
		members:       members,
		local:         local,
		remote:        remote,
		log:           log,
		now:           time.Now,
		totalTimeout:  overviewTotalTimeout,
		remoteTimeout: overviewRemoteTimeout,
		maxWorkers:    overviewMaxWorkers,
	}
}

type memberResult struct {
	member *Member
	snap   LocalSnapshot
	err    error
}

// Snapshot reads members once, queries each (local direct, others remote),
// and aggregates after collection. Partial failures never fail the whole call;
// only a member-list error is global.
func (s *OverviewService) Snapshot(ctx context.Context, selfID string) (Overview, error) {
	now := s.now()
	totalCtx, cancel := context.WithTimeout(ctx, s.totalTimeout)
	defer cancel()

	members, err := s.members.ListAll(totalCtx)
	if err != nil {
		return Overview{}, fmt.Errorf("list members: %w", err)
	}

	results := s.collect(totalCtx, members, selfID)
	s.logFailureSummary(results)

	hosts := s.aggregate(results, selfID)
	if hosts == nil {
		hosts = []Host{}
	}
	return Overview{
		Self:       selfID,
		ServerTime: now.UnixMilli(),
		Hosts:      hosts,
	}, nil
}

// collect schedules all members through a bounded worker pool. Local sampling
// for selfID is part of the same scheduling; it never uses HTTP.
func (s *OverviewService) collect(ctx context.Context, members []*Member, selfID string) []memberResult {
	workers := s.maxWorkers
	if workers <= 0 {
		workers = overviewMaxWorkers
	}
	if len(members) < workers {
		workers = len(members)
	}
	results := make([]memberResult, len(members))
	if workers == 0 {
		return results
	}

	// Schedule the current instance first. Local sampling is the only source
	// that cannot fail for network reasons; it must not be starved behind a
	// full worker pool of unreachable peers.
	order := make([]int, 0, len(members))
	selfIndex := -1
	if selfID != "" {
		for i, m := range members {
			if m.RegID == selfID {
				selfIndex = i
				break
			}
		}
	}
	if selfIndex >= 0 {
		order = append(order, selfIndex)
	}
	for i := range members {
		if i != selfIndex {
			order = append(order, i)
		}
	}

	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				m := members[i]
				r := memberResult{member: m}
				if selfID != "" && m.RegID == selfID {
					if s.local == nil {
						r.err = fmt.Errorf("no local sampler")
					} else {
						r.snap, r.err = s.local.Snapshot(ctx)
					}
				} else {
					remoteCtx, cancel := context.WithTimeout(ctx, s.remoteTimeout)
					if s.remote == nil {
						r.err = fmt.Errorf("no remote client")
					} else {
						r.snap, r.err = s.remote.Snapshot(remoteCtx, *m)
					}
					cancel()
				}
				results[i] = r
			}
		}()
	}
	for pos, i := range order {
		select {
		case jobs <- i:
		case <-ctx.Done():
			// Fill remaining as failed without scheduling further work.
			for j := pos; j < len(order); j++ {
				idx := order[j]
				results[idx] = memberResult{member: members[idx], err: ctx.Err()}
			}
			close(jobs)
			wg.Wait()
			return results
		}
	}
	close(jobs)
	wg.Wait()
	return results
}

// logFailureSummary emits at most one summary per ten seconds across all
// member failures. Only bounded counts and error categories are logged: raw
// errors can contain URLs, addresses, or other sensitive remote data.
func (s *OverviewService) logFailureSummary(results []memberResult) {
	failed, authErrors, deadlineErrors, canceledErrors, networkErrors, otherErrors := 0, 0, 0, 0, 0, 0
	for _, result := range results {
		if result.err == nil {
			continue
		}
		failed++
		switch {
		case isAuthFailure(result.err):
			authErrors++
		case errors.Is(result.err, context.DeadlineExceeded):
			deadlineErrors++
		case errors.Is(result.err, context.Canceled):
			canceledErrors++
		case isNetworkFailure(result.err):
			networkErrors++
		default:
			otherErrors++
		}
	}
	if failed == 0 {
		return
	}
	now := s.now()
	s.logMu.Lock()
	if !s.lastFailureSummary.IsZero() && now.Sub(s.lastFailureSummary) < overviewFailureLogRate {
		s.logMu.Unlock()
		return
	}
	s.lastFailureSummary = now
	s.logMu.Unlock()

	s.log.Warn("部分实例监控查询失败",
		zap.Int("failed_count", failed),
		zap.Int("auth_errors", authErrors),
		zap.Int("deadline_errors", deadlineErrors),
		zap.Int("canceled_errors", canceledErrors),
		zap.Int("network_errors", networkErrors),
		zap.Int("other_errors", otherErrors),
	)
}

func isAuthFailure(err error) bool {
	var httpErr interface{ HTTPStatus() int }
	if errors.As(err, &httpErr) {
		return httpErr.HTTPStatus() == http.StatusUnauthorized
	}
	return strings.Contains(err.Error(), "monitoring response status 401")
}

func isNetworkFailure(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	// url.Error is commonly the outer error when a request is canceled. Do not
	// classify those as network failures when cancellation is already explicit.
	return !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) &&
		strings.HasPrefix(err.Error(), "monitoring request:")
}

// aggregate groups successful results by host_id and failed into pending.
func (s *OverviewService) aggregate(results []memberResult, selfID string) []Host {
	groups := map[string][]memberResult{}
	var pending []memberResult
	for _, r := range results {
		if r.err != nil {
			pending = append(pending, r)
			continue
		}
		groups[r.snap.HostID] = append(groups[r.snap.HostID], r)
	}

	var hosts []Host
	for hostID, group := range groups {
		hosts = append(hosts, buildHostFromSnapshots(hostID, group, selfID))
	}
	if len(pending) > 0 {
		hosts = append(hosts, buildPendingHostFromResults(pending, selfID))
	}

	sort.SliceStable(hosts, func(i, j int) bool {
		if hosts[i].Current != hosts[j].Current {
			return hosts[i].Current
		}
		if hosts[i].Hostname != hosts[j].Hostname {
			return hosts[i].Hostname < hosts[j].Hostname
		}
		return hosts[i].HostID < hosts[j].HostID
	})
	return hosts
}

func buildHostFromSnapshots(hostID string, group []memberResult, selfID string) Host {
	// Select the host snapshot: latest sampled_at, tie -> smaller reg_id.
	selected := 0
	for i := 1; i < len(group); i++ {
		if group[i].snap.SampledAt > group[selected].snap.SampledAt ||
			(group[i].snap.SampledAt == group[selected].snap.SampledAt &&
				group[i].snap.RegID < group[selected].snap.RegID) {
			selected = i
		}
	}
	sel := group[selected].snap
	current := false
	hostTotal := i64PtrFromU64(sel.MemoryTotalBytes)

	instances := make([]Instance, 0, len(group))
	for _, r := range group {
		if selfID != "" && r.member.RegID == selfID {
			current = true
		}
		instances = append(instances, Instance{
			RegID:   r.member.RegID,
			HostID:  hostID,
			Address: fmt.Sprintf("%s:%d", r.member.Host, r.member.Port),
			Role:    r.member.Role,
			Pid:     r.member.Pid,
			Current: selfID != "" && r.member.RegID == selfID,
			Metrics: buildInstanceMetricsFromSnapshot(r.snap, hostTotal),
		})
	}
	sortInstances(instances)

	return Host{
		HostID:        hostID,
		Hostname:      sel.Hostname,
		Current:       current,
		InstanceCount: len(group),
		Metrics: HostMetrics{
			Status:             StatusFresh,
			SampledAt:          sel.SampledAt,
			CPUUsagePercent:    sel.CPUUsagePercent,
			CPUCores:           i64PtrFromInt(sel.CPUCores),
			MemoryTotalBytes:   hostTotal,
			MemoryUsedBytes:    i64PtrFromU64(sel.MemoryUsedBytes),
			MemoryUsagePercent: sel.MemoryUsagePercent,
			ReporterRegID:      sel.RegID,
		},
		Instances: instances,
	}
}

func buildPendingHostFromResults(pending []memberResult, selfID string) Host {
	instances := make([]Instance, 0, len(pending))
	selfInGroup := false
	for _, r := range pending {
		isSelf := selfID != "" && r.member.RegID == selfID
		if isSelf {
			selfInGroup = true
		}
		instances = append(instances, Instance{
			RegID:   r.member.RegID,
			HostID:  PendingHostID,
			Address: fmt.Sprintf("%s:%d", r.member.Host, r.member.Port),
			Role:    r.member.Role,
			Pid:     r.member.Pid,
			Current: isSelf,
			Metrics: InstanceMetrics{Status: StatusUnavailable},
		})
	}
	sortInstances(instances)
	return Host{
		HostID:        PendingHostID,
		Hostname:      PendingHostname,
		Current:       selfInGroup,
		InstanceCount: len(pending),
		Metrics:       HostMetrics{Status: StatusUnavailable},
		Instances:     instances,
	}
}

func buildInstanceMetricsFromSnapshot(snap LocalSnapshot, hostTotal *int64) InstanceMetrics {
	active := int64(snap.ActiveChats)
	completed := snap.CompletedChats
	im := InstanceMetrics{
		Status:          StatusFresh,
		SampledAt:       snap.SampledAt,
		ProcessRSSBytes: i64PtrFromU64(snap.ProcessRSSBytes),
		ActiveChats:     &active,
		CompletedChats:  &completed,
	}
	im.MemoryPercent = memoryPercentFromSnapshot(snap.ProcessRSSBytes, hostTotal)
	return im
}

func memoryPercentFromSnapshot(rss *uint64, hostTotal *int64) *float64 {
	if rss == nil || hostTotal == nil || *hostTotal <= 0 {
		return nil
	}
	pct := float64(*rss) / float64(*hostTotal) * 100
	if math.IsNaN(pct) || math.IsInf(pct, 0) {
		return nil
	}
	return &pct
}

func sortInstances(instances []Instance) {
	sort.SliceStable(instances, func(i, j int) bool {
		ri, rj := instances[i].Metrics.ProcessRSSBytes, instances[j].Metrics.ProcessRSSBytes
		if (ri == nil) != (rj == nil) {
			return rj == nil
		}
		if ri != nil && rj != nil && *ri != *rj {
			return *ri > *rj
		}
		return instances[i].RegID < instances[j].RegID
	})
}

func i64PtrFromU64(v *uint64) *int64 {
	if v == nil {
		return nil
	}
	iv := int64(*v)
	return &iv
}

func i64PtrFromInt(v *int) *int64 {
	if v == nil {
		return nil
	}
	iv := int64(*v)
	return &iv
}

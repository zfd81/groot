package monitoring

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/zfd81/groot/internal/repo"
)

const (
	StatusFresh       = "fresh"
	StatusStale       = "stale"
	StatusUnavailable = "unavailable"

	PendingHostID   = "__pending__"
	PendingHostname = "主机归属待确认"

	freshnessWindow = 10 * time.Second
)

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
}

// OverviewService aggregates member and metric data into a single snapshot.
type OverviewService struct {
	members MemberLister
	metrics repo.InstanceMetricRepo
	now     func() time.Time
}

// NewOverviewService creates the aggregation service.
func NewOverviewService(members MemberLister, metrics repo.InstanceMetricRepo) *OverviewService {
	return &OverviewService{members: members, metrics: metrics, now: time.Now}
}

// Snapshot reads members and metrics exactly once each and returns the aggregated view.
func (s *OverviewService) Snapshot(ctx context.Context, selfID string) (Overview, error) {
	now := s.now()

	members, err := s.members.ListAll(ctx)
	if err != nil {
		return Overview{}, fmt.Errorf("list members: %w", err)
	}
	metricRows, err := s.metrics.ListAll(ctx)
	if err != nil {
		return Overview{}, fmt.Errorf("list metrics: %w", err)
	}

	// Build reg_id → metric row map.
	metricByRegID := make(map[string]*repo.InstanceMetrics, len(metricRows))
	for _, m := range metricRows {
		metricByRegID[m.RegID] = m
	}

	// Build reg_id → host_id map from metric rows.
	hostIDByRegID := make(map[string]string, len(metricRows))
	for _, m := range metricRows {
		hostIDByRegID[m.RegID] = m.HostID
	}

	// Group members by host_id.
	type hostGroup struct {
		hostID  string
		members []*Member
	}
	groups := make(map[string]*hostGroup)
	var pendingMembers []*Member

	for _, m := range members {
		hostID, hasMetric := hostIDByRegID[m.RegID]
		if !hasMetric {
			pendingMembers = append(pendingMembers, m)
			continue
		}
		g, ok := groups[hostID]
		if !ok {
			g = &hostGroup{hostID: hostID}
			groups[hostID] = g
		}
		g.members = append(g.members, m)
	}

	// Determine which host is "current" (contains selfID).
	currentHostID := ""
	if selfID != "" {
		if hid, ok := hostIDByRegID[selfID]; ok {
			currentHostID = hid
		}
	}

	// Build host list.
	var hosts []Host

	for _, g := range groups {
		h := buildHost(g.hostID, g.members, metricByRegID, selfID, currentHostID, now)
		hosts = append(hosts, h)
	}

	// Add pending group if there are unreported members.
	if len(pendingMembers) > 0 {
		h := buildPendingHost(pendingMembers, selfID)
		hosts = append(hosts, h)
	}

	// Sort: current host first, then by hostname, then host_id.
	sort.SliceStable(hosts, func(i, j int) bool {
		if hosts[i].Current != hosts[j].Current {
			return hosts[i].Current
		}
		if hosts[i].Hostname != hosts[j].Hostname {
			return hosts[i].Hostname < hosts[j].Hostname
		}
		return hosts[i].HostID < hosts[j].HostID
	})

	if hosts == nil {
		hosts = []Host{}
	}

	return Overview{
		Self:       selfID,
		ServerTime: now.UnixMilli(),
		Hosts:      hosts,
	}, nil
}

func buildHost(hostID string, members []*Member, metricByRegID map[string]*repo.InstanceMetrics, selfID, currentHostID string, now time.Time) Host {
	isCurrent := hostID == currentHostID && currentHostID != ""

	// Select the host metric row: latest sampled_at, ties → smaller reg_id.
	var selected *repo.InstanceMetrics
	for _, m := range members {
		mr := metricByRegID[m.RegID]
		if mr == nil || mr.SampledAt.IsZero() {
			continue
		}
		if selected == nil {
			selected = mr
			continue
		}
		if mr.SampledAt.After(selected.SampledAt) {
			selected = mr
		} else if mr.SampledAt.Equal(selected.SampledAt) && mr.RegID < selected.RegID {
			selected = mr
		}
	}

	hostMetrics := buildHostMetrics(selected, now)
	hostname := ""
	var hostTotalBytes *int64
	if selected != nil {
		hostname = selected.Hostname
		hostTotalBytes = nullI64Ptr(selected.MemoryTotalBytes)
	}

	// Build instances sorted by RSS descending, unknown last, ties by reg_id.
	instances := make([]Instance, 0, len(members))
	for _, m := range members {
		mr := metricByRegID[m.RegID]
		inst := Instance{
			RegID:   m.RegID,
			HostID:  hostID,
			Address: fmt.Sprintf("%s:%d", m.Host, m.Port),
			Role:    m.Role,
			Pid:     m.Pid,
			Current: m.RegID == selfID && selfID != "",
			Metrics: buildInstanceMetrics(mr, hostTotalBytes, now),
		}
		instances = append(instances, inst)
	}
	sortInstances(instances)

	return Host{
		HostID:        hostID,
		Hostname:      hostname,
		Current:       isCurrent,
		InstanceCount: len(members),
		Metrics:       hostMetrics,
		Instances:     instances,
	}
}

func buildPendingHost(members []*Member, selfID string) Host {
	instances := make([]Instance, 0, len(members))
	selfInGroup := false
	for _, m := range members {
		if m.RegID == selfID && selfID != "" {
			selfInGroup = true
		}
		inst := Instance{
			RegID:   m.RegID,
			HostID:  PendingHostID,
			Address: fmt.Sprintf("%s:%d", m.Host, m.Port),
			Role:    m.Role,
			Pid:     m.Pid,
			Current: m.RegID == selfID && selfID != "",
			Metrics: InstanceMetrics{Status: StatusUnavailable},
		}
		instances = append(instances, inst)
	}
	sortInstances(instances)

	return Host{
		HostID:        PendingHostID,
		Hostname:      PendingHostname,
		Current:       selfInGroup,
		InstanceCount: len(members),
		Metrics:       HostMetrics{Status: StatusUnavailable},
		Instances:     instances,
	}
}

func buildHostMetrics(selected *repo.InstanceMetrics, now time.Time) HostMetrics {
	if selected == nil {
		return HostMetrics{Status: StatusUnavailable}
	}
	status := sampleStatus(selected.SampledAt, now)
	if !hostMetricsValid(selected) {
		status = StatusUnavailable
	}
	hm := HostMetrics{
		Status:        status,
		SampledAt:     selected.SampledAt.UnixMilli(),
		ReporterRegID: selected.RegID,
	}
	if status == StatusUnavailable {
		return hm
	}
	hm.CPUUsagePercent = nullF64Ptr(selected.CPUUsagePercent)
	hm.CPUCores = nullI64Ptr(selected.CPUCores)
	hm.MemoryTotalBytes = nullI64Ptr(selected.MemoryTotalBytes)
	hm.MemoryUsedBytes = nullI64Ptr(selected.MemoryUsedBytes)
	hm.MemoryUsagePercent = nullF64Ptr(selected.MemoryUsagePercent)
	return hm
}

func hostMetricsValid(m *repo.InstanceMetrics) bool {
	if !m.CPUUsagePercent.Valid && !m.CPUCores.Valid && !m.MemoryTotalBytes.Valid &&
		!m.MemoryUsedBytes.Valid && !m.MemoryUsagePercent.Valid {
		return false
	}
	return validPercent(m.CPUUsagePercent) && validPercent(m.MemoryUsagePercent) &&
		validNonNegative(m.CPUCores) && validNonNegative(m.MemoryTotalBytes) &&
		validNonNegative(m.MemoryUsedBytes)
}

func validPercent(v sql.NullFloat64) bool {
	return !v.Valid || (v.Float64 >= 0 && v.Float64 <= 100 && !math.IsNaN(v.Float64))
}

func validNonNegative(v sql.NullInt64) bool {
	return !v.Valid || v.Int64 >= 0
}

func buildInstanceMetrics(mr *repo.InstanceMetrics, hostTotalBytes *int64, now time.Time) InstanceMetrics {
	if mr == nil {
		return InstanceMetrics{Status: StatusUnavailable}
	}
	// Negative RSS is invalid.
	if mr.ProcessRSSBytes.Valid && mr.ProcessRSSBytes.Int64 < 0 {
		return InstanceMetrics{Status: StatusUnavailable}
	}
	status := sampleStatus(mr.SampledAt, now)
	im := InstanceMetrics{
		Status:    status,
		SampledAt: mr.SampledAt.UnixMilli(),
	}
	if status == StatusUnavailable {
		return im
	}
	im.ProcessRSSBytes = nullI64Ptr(mr.ProcessRSSBytes)
	im.MemoryPercent = memoryPercent(mr.ProcessRSSBytes, hostTotalBytes)
	return im
}

func memoryPercent(rss sql.NullInt64, hostTotal *int64) *float64 {
	if !rss.Valid || hostTotal == nil || *hostTotal <= 0 {
		return nil
	}
	pct := float64(rss.Int64) / float64(*hostTotal) * 100
	if math.IsNaN(pct) || math.IsInf(pct, 0) {
		return nil
	}
	return &pct
}

// sampleStatus determines fresh/stale/unavailable based on sampled_at vs now.
func sampleStatus(sampledAt time.Time, now time.Time) string {
	if sampledAt.IsZero() {
		return StatusUnavailable
	}
	age := now.Sub(sampledAt)
	if age < -freshnessWindow {
		return StatusUnavailable
	}
	if age > freshnessWindow {
		return StatusStale
	}
	return StatusFresh
}

func sortInstances(instances []Instance) {
	sort.SliceStable(instances, func(i, j int) bool {
		ri, rj := instances[i].Metrics.ProcessRSSBytes, instances[j].Metrics.ProcessRSSBytes
		// Unknown (nil) RSS goes last.
		if (ri == nil) != (rj == nil) {
			return rj == nil
		}
		if ri != nil && rj != nil && *ri != *rj {
			return *ri > *rj
		}
		return instances[i].RegID < instances[j].RegID
	})
}

func nullI64Ptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	val := v.Int64
	return &val
}

func nullF64Ptr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	val := v.Float64
	return &val
}

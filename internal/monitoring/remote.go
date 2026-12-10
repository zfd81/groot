package monitoring

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	localMonitoringPath  = "/web/monitoring/local"
	maxLocalBodyBytes    = 64 * 1024
	maxHostIdentityLen   = 128
	defaultRemoteTimeout = 1500 * time.Millisecond
)

// RemoteClient fetches a local monitoring snapshot from a registered member.
type RemoteClient interface {
	Snapshot(ctx context.Context, member Member) (LocalSnapshot, error)
}

// HTTPRemoteClient implements RemoteClient over signed HTTP requests.
type HTTPRemoteClient struct {
	secret SecretProvider
	selfID func() string

	httpClient     *http.Client
	requestTimeout time.Duration
	now            func() time.Time
}

// NewHTTPRemoteClient builds a client that signs each request with the current
// shared secret. selfID is the outgoing requester's reg_id, not the target.
func NewHTTPRemoteClient(secret SecretProvider, selfID func() string) *HTTPRemoteClient {
	if selfID == nil {
		selfID = func() string { return "" }
	}
	// Internal monitoring traffic goes directly to registered members. Do not
	// inherit http.DefaultTransport's environment proxy: HTTP_PROXY would send
	// cluster-private peer addresses to a corporate/CI proxy and make every
	// remote instance appear unavailable.
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: defaultRemoteTimeout, KeepAlive: 30 * time.Second}).DialContext,
		ResponseHeaderTimeout: defaultRemoteTimeout,
		IdleConnTimeout:       30 * time.Second,
	}
	hc := &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &HTTPRemoteClient{
		secret:         secret,
		selfID:         selfID,
		httpClient:     hc,
		requestTimeout: defaultRemoteTimeout,
		now:            time.Now,
	}
}

// Snapshot queries the target member's /web/monitoring/local endpoint.
func (c *HTTPRemoteClient) Snapshot(ctx context.Context, member Member) (LocalSnapshot, error) {
	if c.secret == nil {
		return LocalSnapshot{}, errors.New("monitoring remote client: no secret provider")
	}
	addr, err := memberHTTPAddress(member)
	if err != nil {
		return LocalSnapshot{}, err
	}
	current, _, err := c.secret.MonitoringSecrets(ctx)
	if err != nil {
		return LocalSnapshot{}, fmt.Errorf("monitoring secret: %w", err)
	}
	if current == "" {
		return LocalSnapshot{}, errors.New("monitoring secret is empty")
	}
	regID := c.selfID()
	if regID == "" {
		return LocalSnapshot{}, errors.New("monitoring requester reg_id is empty")
	}
	timestamp := c.now()
	reqCtx, cancel := context.WithTimeout(ctx, c.requestTimeout)
	defer cancel()
	url := "http://" + addr + localMonitoringPath
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return LocalSnapshot{}, fmt.Errorf("build monitoring request: %w", err)
	}
	ts := strconv.FormatInt(timestamp.Unix(), 10)
	req.Header.Set("X-Groot-Reg-ID", regID)
	req.Header.Set("X-Groot-Timestamp", ts)
	req.Header.Set("X-Groot-Signature", SignLocalRequest(regID, timestamp, current))
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return LocalSnapshot{}, fmt.Errorf("monitoring request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return LocalSnapshot{}, fmt.Errorf("monitoring response status %d", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil || mediaType != "application/json" {
		return LocalSnapshot{}, fmt.Errorf("monitoring response content type %q", ct)
	}
	limited := io.LimitReader(resp.Body, maxLocalBodyBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return LocalSnapshot{}, fmt.Errorf("read monitoring response: %w", err)
	}
	if len(body) > maxLocalBodyBytes {
		return LocalSnapshot{}, errors.New("monitoring response exceeds 64 KiB")
	}
	snap, err := decodeLocalSnapshot(body)
	if err != nil {
		return LocalSnapshot{}, err
	}
	if snap.RegID != member.RegID {
		return LocalSnapshot{}, fmt.Errorf("monitoring identity mismatch: got %q, want %q", snap.RegID, member.RegID)
	}
	return snap, nil
}

// memberHTTPAddress validates member registration and returns host:port.
// Only bare IPv4, IPv6 (no brackets), or DNS hostnames are accepted; schemes,
// paths, queries, userinfo, and custom ports are rejected.
func memberHTTPAddress(m Member) (string, error) {
	host := m.Host
	if host == "" {
		return "", errors.New("member address: empty host")
	}
	if m.Port < 1 || m.Port > 65535 {
		return "", fmt.Errorf("member address: port %d out of range", m.Port)
	}
	if strings.ContainsAny(host, "/?#@[]") {
		return "", fmt.Errorf("member address: host %q contains forbidden characters", host)
	}
	// A colon is allowed only as part of a bare IPv6 literal (more than one).
	if strings.Count(host, ":") == 1 {
		return "", fmt.Errorf("member address: host %q must not include a custom port", host)
	}
	if strings.Contains(host, ":") {
		if net.ParseIP(host) == nil {
			return "", fmt.Errorf("member address: invalid IPv6 literal %q", host)
		}
		return net.JoinHostPort(host, strconv.Itoa(m.Port)), nil
	}
	if ip := net.ParseIP(host); ip != nil {
		return net.JoinHostPort(host, strconv.Itoa(m.Port)), nil
	}
	if !validDNSHostname(host) {
		return "", fmt.Errorf("member address: invalid hostname %q", host)
	}
	return net.JoinHostPort(host, strconv.Itoa(m.Port)), nil
}

func validDNSHostname(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	trimmed := strings.TrimSuffix(host, ".")
	for _, label := range strings.Split(trimmed, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
				return false
			}
		}
	}
	return true
}

// decodeLocalSnapshot strictly parses one JSON object and validates fields.
func decodeLocalSnapshot(body []byte) (LocalSnapshot, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var wire localSnapshotWire
	if err := dec.Decode(&wire); err != nil {
		return LocalSnapshot{}, fmt.Errorf("decode monitoring response: %w", err)
	}
	// No trailing data of any kind (second value, garbage).
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return LocalSnapshot{}, errors.New("monitoring response has trailing data")
	}
	return wire.toSnapshot()
}

// localSnapshotWire uses json.Number for all numeric fields so ranges can be
// validated before conversion. Null pointers preserve unknown metrics.
type localSnapshotWire struct {
	RegID              string       `json:"reg_id"`
	HostID             string       `json:"host_id"`
	Hostname           string       `json:"hostname"`
	SampledAt          int64        `json:"sampled_at"`
	CPUUsagePercent    *json.Number `json:"cpu_usage_percent"`
	CPUCores           *json.Number `json:"cpu_cores"`
	MemoryTotalBytes   *json.Number `json:"memory_total_bytes"`
	MemoryUsedBytes    *json.Number `json:"memory_used_bytes"`
	MemoryUsagePercent *json.Number `json:"memory_usage_percent"`
	ProcessRSSBytes    *json.Number `json:"process_rss_bytes"`
	ActiveChats        json.Number  `json:"active_chats"`
	CompletedChats     json.Number  `json:"completed_chats"`
}

func (w localSnapshotWire) toSnapshot() (LocalSnapshot, error) {
	if w.RegID == "" {
		return LocalSnapshot{}, errors.New("monitoring response: empty reg_id")
	}
	if err := validHostIdentity(w.HostID); err != nil {
		return LocalSnapshot{}, err
	}
	if err := validHostIdentity(w.Hostname); err != nil {
		return LocalSnapshot{}, err
	}
	cpu, err := percentField(w.CPUUsagePercent)
	if err != nil {
		return LocalSnapshot{}, fmt.Errorf("cpu_usage_percent: %w", err)
	}
	cores, err := intField(w.CPUCores, true)
	if err != nil {
		return LocalSnapshot{}, fmt.Errorf("cpu_cores: %w", err)
	}
	total, err := uint64Field(w.MemoryTotalBytes)
	if err != nil {
		return LocalSnapshot{}, fmt.Errorf("memory_total_bytes: %w", err)
	}
	used, err := uint64Field(w.MemoryUsedBytes)
	if err != nil {
		return LocalSnapshot{}, fmt.Errorf("memory_used_bytes: %w", err)
	}
	memPct, err := percentField(w.MemoryUsagePercent)
	if err != nil {
		return LocalSnapshot{}, fmt.Errorf("memory_usage_percent: %w", err)
	}
	rss, err := uint64Field(w.ProcessRSSBytes)
	if err != nil {
		return LocalSnapshot{}, fmt.Errorf("process_rss_bytes: %w", err)
	}
	active, err := requiredIntField(w.ActiveChats)
	if err != nil {
		return LocalSnapshot{}, fmt.Errorf("active_chats: %w", err)
	}
	completed, err := requiredInt64Field(w.CompletedChats)
	if err != nil {
		return LocalSnapshot{}, fmt.Errorf("completed_chats: %w", err)
	}
	return LocalSnapshot{
		RegID:              w.RegID,
		HostID:             w.HostID,
		Hostname:           w.Hostname,
		SampledAt:          w.SampledAt,
		CPUUsagePercent:    cpu,
		CPUCores:           cores,
		MemoryTotalBytes:   total,
		MemoryUsedBytes:    used,
		MemoryUsagePercent: memPct,
		ProcessRSSBytes:    rss,
		ActiveChats:        active,
		CompletedChats:     completed,
	}, nil
}

func validHostIdentity(s string) error {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) == 0 || len(trimmed) > maxHostIdentityLen {
		return fmt.Errorf("monitoring response: host identity length %d out of range", len(trimmed))
	}
	return nil
}

func percentField(n *json.Number) (*float64, error) {
	if n == nil {
		return nil, nil
	}
	f, err := n.Float64()
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > 100 {
		return nil, fmt.Errorf("percent %q out of range or not finite", n.String())
	}
	return &f, nil
}

func intField(n *json.Number, positive bool) (*int, error) {
	if n == nil {
		return nil, nil
	}
	v, err := strconv.ParseInt(n.String(), 10, 64)
	if err != nil {
		return nil, fmt.Errorf("integer %q: %w", n.String(), err)
	}
	if positive && v <= 0 {
		return nil, fmt.Errorf("value %d must be positive", v)
	}
	if !positive && v < 0 {
		return nil, fmt.Errorf("value %d must be nonnegative", v)
	}
	iv := int(v)
	return &iv, nil
}

// uint64Field validates a nullable nonnegative integer within int64 range for
// downstream JSON/aggregation safety.
func uint64Field(n *json.Number) (*uint64, error) {
	if n == nil {
		return nil, nil
	}
	s := n.String()
	if strings.HasPrefix(s, "-") {
		return nil, fmt.Errorf("bytes %q must be nonnegative", s)
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("bytes %q: %w", s, err)
	}
	if v > math.MaxInt64 {
		return nil, fmt.Errorf("bytes %d exceed int64", v)
	}
	return &v, nil
}

func requiredIntField(n json.Number) (int, error) {
	if n == "" {
		return 0, errors.New("missing")
	}
	v, err := strconv.ParseInt(n.String(), 10, 64)
	if err != nil {
		return 0, err
	}
	if v < 0 {
		return 0, errors.New("must be nonnegative")
	}
	return int(v), nil
}

func requiredInt64Field(n json.Number) (int64, error) {
	if n == "" {
		return 0, errors.New("missing")
	}
	v, err := strconv.ParseInt(n.String(), 10, 64)
	if err != nil {
		return 0, err
	}
	if v < 0 {
		return 0, errors.New("must be nonnegative")
	}
	return v, nil
}

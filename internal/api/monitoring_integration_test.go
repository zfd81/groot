package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app/server"

	"github.com/zfd81/groot/internal/api/handler"
	"github.com/zfd81/groot/internal/api/middleware"
	"github.com/zfd81/groot/internal/api/websession"
	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/monitoring"
	"github.com/zfd81/groot/internal/ratelimit"
)

const integrationMonitoringSecret = "integration-shared-secret"

type integrationSecrets string

func (s integrationSecrets) MonitoringSecrets(context.Context) (string, string, error) {
	return string(s), "", nil
}

type integrationLocalSnapshotter struct {
	snapshot     monitoring.LocalSnapshot
	calls        atomic.Int64
	blockForHMAC bool
	blockRelease <-chan struct{}
}

func (s *integrationLocalSnapshotter) Snapshot(ctx context.Context) (monitoring.LocalSnapshot, error) {
	s.calls.Add(1)
	if s.blockForHMAC {
		if s.blockRelease != nil {
			select {
			case <-ctx.Done():
				return monitoring.LocalSnapshot{}, ctx.Err()
			case <-s.blockRelease:
			}
		} else {
			select {
			case <-ctx.Done():
				return monitoring.LocalSnapshot{}, ctx.Err()
			case <-time.After(5 * time.Second):
			}
		}
	}
	return s.snapshot, nil
}

type integrationMembers struct{ members []*monitoring.Member }

func (m integrationMembers) ListAll(context.Context) ([]*monitoring.Member, error) {
	return m.members, nil
}

func integrationSnapshot(regID, hostID, hostname string, rss uint64) monitoring.LocalSnapshot {
	cpu := 12.5
	cores := 8
	total := uint64(64000)
	used := uint64(32000)
	pct := 50.0
	return monitoring.LocalSnapshot{
		RegID: regID, HostID: hostID, Hostname: hostname, SampledAt: 1796800000000,
		CPUUsagePercent: &cpu, CPUCores: &cores, MemoryTotalBytes: &total,
		MemoryUsedBytes: &used, MemoryUsagePercent: &pct, ProcessRSSBytes: &rss,
		ActiveChats: 3, CompletedChats: 137,
	}
}

type integrationHTTPServer struct {
	hertz     *server.Hertz
	address   string
	store     *websession.Store
	stopSpin  chan struct{}
	spinErr   chan error
	closeOnce sync.Once
}

func (s *integrationHTTPServer) Close(t *testing.T) {
	t.Helper()
	s.closeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.hertz.Shutdown(ctx); err != nil {
			t.Errorf("shutdown Hertz: %v", err)
		}
		// The supported custom waiter observes Run errors and releases Spin after
		// the asserted shutdown. Spin itself intentionally has no return value.
		close(s.stopSpin)
		select {
		case err := <-s.spinErr:
			if err != nil {
				t.Errorf("Hertz server returned unexpected error: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("Hertz Spin did not stop after shutdown")
		}
	})
}

// startIntegrationMonitoringServer runs actual Hertz routing and authentication
// on an operating-system TCP listener, not its in-process request utility.
func startIntegrationMonitoringServer(t *testing.T, local *handler.MonitoringLocalHandler, overview *handler.MonitoringHandler) *integrationHTTPServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	h := server.New(server.WithListener(listener), server.WithExitWaitTime(250*time.Millisecond))
	store := websession.NewStore(time.Hour)
	limiter, err := ratelimit.New(config.RateLimitConfig{})
	if err != nil {
		listener.Close()
		t.Fatalf("rate limiter: %v", err)
	}
	RegisterRoutes(h,
		middleware.NewAuthMiddleware(config.SecurityConfig{}, store, nil, logger.NewNop()),
		middleware.NewRateLimitMiddleware(limiter), store,
		&handler.ChatHandler{}, &handler.StatusHandler{}, &handler.DetailHandler{},
		&handler.StopHandler{}, &handler.SessionHandler{}, &handler.HealthHandler{},
		&handler.SkillsHandler{}, &handler.AgentsHandler{}, &handler.ToolsHandler{},
		&handler.ModelsHandler{}, &handler.ModelsPublicHandler{}, &handler.WebAuthHandler{},
		&handler.APIKeysHandler{}, &handler.ClusterHandler{}, &handler.LogsHandler{}, nil,
		&handler.SyncHandler{}, &handler.TranscriptionHandler{}, &handler.SpeechHandler{},
		&handler.ImageHandler{}, &handler.SettingHandler{}, overview, local, nil,
	)
	running := &integrationHTTPServer{
		hertz: h, address: listener.Addr().String(), store: store,
		stopSpin: make(chan struct{}), spinErr: make(chan error, 1),
	}
	t.Cleanup(func() { limiter.Stop(); running.Close(t) })
	h.SetCustomSignalWaiter(func(runErr chan error) error {
		var err error
		select {
		case err = <-runErr:
		case <-running.stopSpin:
		}
		running.spinErr <- err
		return err
	})
	go h.Spin()
	client := &http.Client{Timeout: 100 * time.Millisecond}
	readyURL := "http://" + listener.Addr().String() + "/web/monitoring/local"
	deadline := time.Now().Add(2 * time.Second)
	for {
		req, reqErr := http.NewRequest(http.MethodGet, readyURL, nil)
		if reqErr != nil {
			t.Fatalf("build readiness request: %v", reqErr)
		}
		resp, requestErr := client.Do(req)
		if requestErr == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			// Unsigned local monitoring is rejected before sampling. Unlike the
			// zero-value health fixture, 401 proves this real server is ready.
			if resp.StatusCode == http.StatusUnauthorized {
				break
			}
			requestErr = fmt.Errorf("readiness status = %d", resp.StatusCode)
		}
		select {
		case err := <-running.spinErr:
			t.Fatalf("test Hertz server exited before readiness: %v (last HTTP error: %v)", err, requestErr)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("test Hertz server did not become HTTP-ready: %v", requestErr)
		}
		time.Sleep(time.Millisecond)
	}
	return running
}

var integrationHTTPClient = &http.Client{Timeout: 5 * time.Second}

func integrationRequest(t *testing.T, method, url, cookie string, signAs string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: websession.CookieName, Value: cookie})
	}
	if signAs != "" {
		now := time.Now()
		req.Header.Set("X-Groot-Reg-ID", signAs)
		req.Header.Set("X-Groot-Timestamp", strconv.FormatInt(now.Unix(), 10))
		req.Header.Set("X-Groot-Signature", monitoring.SignLocalRequest(signAs, now, integrationMonitoringSecret))
	}
	resp, err := integrationHTTPClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	t.Cleanup(func() { io.Copy(io.Discard, resp.Body); resp.Body.Close() })
	return resp
}

// A wrong auth boundary or missing local handler makes this test fail.
func TestMonitoringRoutes_LocalAndOverviewEndToEnd(t *testing.T) {
	local := &integrationLocalSnapshotter{snapshot: integrationSnapshot("local-reg", "host-a", "alpha", 1000)}
	srv := startIntegrationMonitoringServer(t,
		handler.NewMonitoringLocalHandler(local, integrationSecrets(integrationMonitoringSecret), func() string { return "local-reg" }, logger.NewNop()),
		handler.NewMonitoringHandler(nil, func() string { return "local-reg" }, logger.NewNop()))
	localURL := "http://" + srv.address + "/web/monitoring/local"
	if resp := integrationRequest(t, http.MethodGet, localURL, "", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("unauthenticated local = %d, want 401", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, localURL, nil)
	req.Header.Set("X-Groot-Reg-ID", "peer-reg")
	req.Header.Set("X-Groot-Timestamp", strconv.FormatInt(time.Now().Unix(), 10))
	req.Header.Set("X-Groot-Signature", strings.Repeat("0", 64))
	resp, err := integrationHTTPClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("invalid HMAC = %d, want 401", resp.StatusCode)
	}
	resp = integrationRequest(t, http.MethodGet, localURL, "", "peer-reg")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid HMAC = %d, want 200", resp.StatusCode)
	}
	var snapshot monitoring.LocalSnapshot
	if err := json.NewDecoder(resp.Body).Decode(&snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.RegID != "local-reg" || snapshot.CompletedChats != 137 || local.calls.Load() != 1 {
		t.Errorf("local result = %+v, calls=%d", snapshot, local.calls.Load())
	}
	overviewURL := "http://" + srv.address + "/web/monitoring/overview"
	resp = integrationRequest(t, http.MethodGet, overviewURL, "", "peer-reg")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("HMAC-only overview = %d, want 401", resp.StatusCode)
	}
	resp = integrationRequest(t, http.MethodGet, overviewURL, srv.store.Create("web-user"), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("session overview = %d, want 200", resp.StatusCode)
	}
	var ov monitoring.Overview
	if err := json.NewDecoder(resp.Body).Decode(&ov); err != nil {
		t.Fatal(err)
	}
	if ov.Self != "local-reg" {
		t.Errorf("overview self = %q", ov.Self)
	}
}

func integrationMember(t *testing.T, srv *integrationHTTPServer, regID, role string, pid int) *monitoring.Member {
	t.Helper()
	host, portString, err := net.SplitHostPort(srv.address)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portString)
	if err != nil {
		t.Fatal(err)
	}
	return &monitoring.Member{RegID: regID, Role: role, Host: host, Port: port, Pid: pid}
}

func overviewInstance(t *testing.T, ov monitoring.Overview, regID string) monitoring.Instance {
	t.Helper()
	for _, host := range ov.Hosts {
		for _, instance := range host.Instances {
			if instance.RegID == regID {
				return instance
			}
		}
	}
	t.Fatalf("member %s missing from overview: %+v", regID, ov)
	return monitoring.Instance{}
}

// Reverting to repository metrics, not signing the remote request, or failing
// to group the exact peer identity breaks this real transport assertion.
func TestMonitoringOverview_QueriesRemoteInstanceOverHTTP(t *testing.T) {
	peer := startIntegrationMonitoringServer(t,
		handler.NewMonitoringLocalHandler(&integrationLocalSnapshotter{snapshot: integrationSnapshot("peer-reg", "host-b", "beta", 2048)}, integrationSecrets(integrationMonitoringSecret), func() string { return "peer-reg" }, logger.NewNop()),
		handler.NewMonitoringHandler(nil, func() string { return "peer-reg" }, logger.NewNop()))
	members := integrationMembers{members: []*monitoring.Member{
		{RegID: "self-reg", Role: "leader", Host: "127.0.0.1", Port: 9001, Pid: 101},
		integrationMember(t, peer, "peer-reg", "follower", 202),
	}}
	local := &integrationLocalSnapshotter{snapshot: integrationSnapshot("self-reg", "host-a", "alpha", 1024)}
	remote := monitoring.NewHTTPRemoteClient(integrationSecrets(integrationMonitoringSecret), func() string { return "self-reg" })
	svc := monitoring.NewOverviewService(members, local, remote, logger.NewNop())
	ov, err := svc.Snapshot(context.Background(), "self-reg")
	if err != nil {
		t.Fatal(err)
	}
	if !ov.Hosts[0].Current || ov.Hosts[0].HostID != "host-a" {
		t.Errorf("current host = %+v", ov.Hosts[0])
	}
	if got := overviewInstance(t, ov, "self-reg"); !got.Current {
		t.Error("local instance not marked current")
	}
	got := overviewInstance(t, ov, "peer-reg")
	if got.Role != "follower" || got.Pid != 202 || got.Current {
		t.Errorf("peer identity = %+v", got)
	}
	if got.Metrics.Status != monitoring.StatusFresh || got.Metrics.ProcessRSSBytes == nil || *got.Metrics.ProcessRSSBytes != 2048 || got.Metrics.ActiveChats == nil || *got.Metrics.ActiveChats != 3 || got.Metrics.CompletedChats == nil || *got.Metrics.CompletedChats != 137 {
		t.Errorf("peer transport metrics = %+v", got.Metrics)
	}
	if local.calls.Load() != 1 {
		t.Errorf("local samples = %d, want 1", local.calls.Load())
	}
}

// Removing the per-peer context timeout or cancelling healthy peer work with
// the hanging request breaks this test.
func TestMonitoringOverview_HangingPeerUnavailableWithinTwoSeconds(t *testing.T) {
	releaseHung := make(chan struct{})
	hung := startIntegrationMonitoringServer(t,
		handler.NewMonitoringLocalHandler(&integrationLocalSnapshotter{blockForHMAC: true, blockRelease: releaseHung}, integrationSecrets(integrationMonitoringSecret), func() string { return "hung-reg" }, logger.NewNop()),
		handler.NewMonitoringHandler(nil, func() string { return "hung-reg" }, logger.NewNop()))
	// Registered after startIntegrationMonitoringServer so LIFO cleanup releases
	// the handler before Hertz shutdown waits for in-flight requests.
	t.Cleanup(func() { close(releaseHung) })
	peer := startIntegrationMonitoringServer(t,
		handler.NewMonitoringLocalHandler(&integrationLocalSnapshotter{snapshot: integrationSnapshot("peer-reg", "host-b", "beta", 2048)}, integrationSecrets(integrationMonitoringSecret), func() string { return "peer-reg" }, logger.NewNop()),
		handler.NewMonitoringHandler(nil, func() string { return "peer-reg" }, logger.NewNop()))
	members := integrationMembers{members: []*monitoring.Member{
		{RegID: "self-reg", Role: "leader", Host: "127.0.0.1", Port: 9001, Pid: 101},
		integrationMember(t, peer, "peer-reg", "follower", 202),
		integrationMember(t, hung, "hung-reg", "follower", 303),
	}}
	svc := monitoring.NewOverviewService(members,
		&integrationLocalSnapshotter{snapshot: integrationSnapshot("self-reg", "host-a", "alpha", 1024)},
		monitoring.NewHTTPRemoteClient(integrationSecrets(integrationMonitoringSecret), func() string { return "self-reg" }), logger.NewNop())
	start := time.Now()
	ov, err := svc.Snapshot(context.Background(), "self-reg")
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Errorf("overview elapsed = %v, want under 2s", elapsed)
	}
	if got := overviewInstance(t, ov, "hung-reg"); got.Metrics.Status != monitoring.StatusUnavailable {
		t.Errorf("hung peer = %+v", got.Metrics)
	}
	if got := overviewInstance(t, ov, "peer-reg"); got.Metrics.Status != monitoring.StatusFresh {
		t.Errorf("healthy peer = %+v", got.Metrics)
	}
	if got := overviewInstance(t, ov, "self-reg"); !got.Current || got.Metrics.Status != monitoring.StatusFresh {
		t.Errorf("local = %+v", got)
	}
}

var _ monitoring.LocalSnapshotter = (*integrationLocalSnapshotter)(nil)
var _ monitoring.MemberLister = integrationMembers{}

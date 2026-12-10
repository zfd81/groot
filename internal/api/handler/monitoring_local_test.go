package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"github.com/zfd81/groot/internal/api/errbody"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/monitoring"
)

type fixedSecretProvider struct {
	current  string
	previous string
	err      error
	calls    int
}

func (p *fixedSecretProvider) MonitoringSecrets(context.Context) (string, string, error) {
	p.calls++
	return p.current, p.previous, p.err
}

type localSnapshotterStub struct {
	snapshot monitoring.LocalSnapshot
	err      error
	calls    int
}

func (s *localSnapshotterStub) Snapshot(context.Context) (monitoring.LocalSnapshot, error) {
	s.calls++
	return s.snapshot, s.err
}

func monitoringLocalRequest(t *testing.T, local LocalSnapshotter, secrets SecretProvider, mutate func(*http.Request)) *ut.ResponseRecorder {
	t.Helper()
	h := server.New()
	h.GET("/web/monitoring/local", NewMonitoringLocalHandler(local, secrets,
		func() string { return "local-instance" }, logger.NewNop()).Serve)
	req, err := http.NewRequest(http.MethodGet, "http://example.invalid/web/monitoring/local", nil)
	if err != nil {
		t.Fatal(err)
	}
	if mutate != nil {
		mutate(req)
	}
	var headers []ut.Header
	for key, values := range req.Header {
		for _, value := range values {
			headers = append(headers, ut.Header{Key: key, Value: value})
		}
	}
	return ut.PerformRequest(h.Engine, consts.MethodGet, "/web/monitoring/local", nil, headers...)
}

func setMonitoringHMAC(req *http.Request, regID string, now time.Time, secret string) {
	req.Header.Set("X-Groot-Reg-ID", regID)
	req.Header.Set("X-Groot-Timestamp", strconv.FormatInt(now.Unix(), 10))
	req.Header.Set("X-Groot-Signature", monitoring.SignLocalRequest(regID, now, secret))
}

func monitoringTestSnapshot() monitoring.LocalSnapshot {
	cpu, memoryPercent := 12.4, 73.5
	cores := 12
	total, used, rss := uint64(17179869184), uint64(12627525632), uint64(188743680)
	return monitoring.LocalSnapshot{
		RegID: "local-instance", HostID: "server-a", Hostname: "server-a",
		SampledAt: 1796800000000, CPUUsagePercent: &cpu, CPUCores: &cores,
		MemoryTotalBytes: &total, MemoryUsedBytes: &used, MemoryUsagePercent: &memoryPercent,
		ProcessRSSBytes: &rss, ActiveChats: 2, CompletedChats: 137,
	}
}

func TestMonitoringLocalHandler_RejectsCookieAPIKeyAndAcceptsHMAC(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name   string
		mutate func(*http.Request)
	}{
		{name: "no credentials"},
		{name: "cookie only", mutate: func(r *http.Request) { r.Header.Set("Cookie", "groot_web_session=valid-looking-cookie") }},
		{name: "api key only", mutate: func(r *http.Request) { r.Header.Set("Authorization", "Bearer business-api-key") }},
		{name: "cookie and api key", mutate: func(r *http.Request) {
			r.Header.Set("Cookie", "groot_web_session=valid-looking-cookie")
			r.Header.Set("Authorization", "Bearer business-api-key")
		}},
		{name: "missing signature", mutate: func(r *http.Request) {
			r.Header.Set("X-Groot-Reg-ID", "peer-instance")
			r.Header.Set("X-Groot-Timestamp", strconv.FormatInt(now.Unix(), 10))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := &localSnapshotterStub{snapshot: monitoringTestSnapshot()}
			secrets := &fixedSecretProvider{current: "shared"}
			w := monitoringLocalRequest(t, local, secrets, tc.mutate)
			assertLocalErrorEnvelope(t, w, consts.StatusUnauthorized, errbody.TypeAuthentication, errbody.CodeInvalidAPIKey)
			if local.calls != 0 {
				t.Fatalf("unauthenticated request sampled %d times, want 0", local.calls)
			}
		})
	}

	t.Run("previous secret and foreign requester accepted", func(t *testing.T) {
		local := &localSnapshotterStub{snapshot: monitoringTestSnapshot()}
		secrets := &fixedSecretProvider{current: "replacement", previous: "shared"}
		w := monitoringLocalRequest(t, local, secrets, func(r *http.Request) {
			setMonitoringHMAC(r, "peer-instance", now, "shared")
		})
		if w.Result().StatusCode() != consts.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", w.Result().StatusCode(), w.Result().Body())
		}
		const want = `{"reg_id":"local-instance","host_id":"server-a","hostname":"server-a","sampled_at":1796800000000,"cpu_usage_percent":12.4,"cpu_cores":12,"memory_total_bytes":17179869184,"memory_used_bytes":12627525632,"memory_usage_percent":73.5,"process_rss_bytes":188743680,"active_chats":2,"completed_chats":137}`
		if got := string(w.Result().Body()); got != want {
			t.Fatalf("snapshot JSON = %s, want %s", got, want)
		}
		if local.calls != 1 {
			t.Fatalf("Snapshot() calls = %d, want 1", local.calls)
		}
	})

	for _, tc := range []struct {
		name    string
		secrets *fixedSecretProvider
	}{
		{name: "secret read failure", secrets: &fixedSecretProvider{err: errors.New("database unavailable")}},
		{name: "empty secret", secrets: &fixedSecretProvider{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := &localSnapshotterStub{snapshot: monitoringTestSnapshot()}
			w := monitoringLocalRequest(t, local, tc.secrets, func(r *http.Request) {
				setMonitoringHMAC(r, "peer-instance", now, "shared")
			})
			assertLocalErrorEnvelope(t, w, consts.StatusUnauthorized, errbody.TypeAuthentication, errbody.CodeInvalidAPIKey)
			if local.calls != 0 {
				t.Fatalf("failed authentication sampled %d times, want 0", local.calls)
			}
		})
	}

	t.Run("sampling failure has unified envelope and no snapshot", func(t *testing.T) {
		local := &localSnapshotterStub{snapshot: monitoringTestSnapshot(), err: errors.New("system sample failed with sensitive details")}
		w := monitoringLocalRequest(t, local, &fixedSecretProvider{current: "shared"}, func(r *http.Request) {
			setMonitoringHMAC(r, "peer-instance", now, "shared")
		})
		assertLocalErrorEnvelope(t, w, consts.StatusInternalServerError, errbody.TypeAPI, errbody.CodeInternalError)
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(w.Result().Body(), &raw); err != nil {
			t.Fatal(err)
		}
		if _, exists := raw["reg_id"]; exists {
			t.Fatalf("sampling error exposed a snapshot: %s", w.Result().Body())
		}
	})
}

func assertLocalErrorEnvelope(t *testing.T, w *ut.ResponseRecorder, status int, typ, code string) {
	t.Helper()
	if w.Result().StatusCode() != status {
		t.Fatalf("status = %d, want %d; body=%s", w.Result().StatusCode(), status, w.Result().Body())
	}
	var env errbody.Envelope
	if err := json.Unmarshal(w.Result().Body(), &env); err != nil {
		t.Fatalf("invalid error JSON: %v; body=%s", err, w.Result().Body())
	}
	if env.Error.Type != typ || env.Error.Code == nil || *env.Error.Code != code {
		t.Fatalf("error envelope = %+v, want type %q code %q", env.Error, typ, code)
	}
	if env.Error.Message == "" {
		t.Fatal("error envelope has no message")
	}
}

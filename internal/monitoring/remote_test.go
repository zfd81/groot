package monitoring

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

type fixedSecretProvider struct {
	current  string
	previous string
	err      error
	calls    int32
}

func (p *fixedSecretProvider) MonitoringSecrets(context.Context) (string, string, error) {
	return p.current, p.previous, p.err
}

// remoteHost takes host and port out of an httptest.Server URL.
func remoteHost(t *testing.T, ts *httptest.Server) (string, int) {
	t.Helper()
	hostport := strings.TrimPrefix(ts.URL, "http://")
	idx := strings.LastIndex(hostport, ":")
	if idx < 0 {
		t.Fatalf("no port in test server address %q", hostport)
	}
	host, portStr := hostport[:idx], hostport[idx+1:]
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("test server port: %v", err)
	}
	return host, port
}

func validRemoteJSON(regID string) string {
	return `{"reg_id":"` + regID + `","host_id":"host-a","hostname":"alpha",` +
		`"sampled_at":1700000000000,"cpu_usage_percent":10.5,"cpu_cores":8,` +
		`"memory_total_bytes":32000,"memory_used_bytes":16000,"memory_usage_percent":50,` +
		`"process_rss_bytes":1000,"active_chats":2,"completed_chats":137}`
}

func TestHTTPRemoteClient_ValidResponseSignedAndNoCookies(t *testing.T) {
	const target = "target-reg"
	var gotAuth bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/web/monitoring/local" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if len(r.Cookies()) != 0 {
			t.Errorf("request carried cookies")
		}
		if got := r.Header.Get("X-Groot-Reg-ID"); got != "self-reg" {
			t.Errorf("X-Groot-Reg-ID = %q, want self-reg", got)
		}
		ts, err := strconv.ParseInt(r.Header.Get("X-Groot-Timestamp"), 10, 64)
		if err != nil {
			t.Errorf("timestamp header: %v", err)
		}
		gotAuth = VerifyLocalRequest(r.Header.Get("X-Groot-Reg-ID"),
			r.Header.Get("X-Groot-Timestamp"), r.Header.Get("X-Groot-Signature"),
			time.Unix(ts, 0), "shared")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		fmt.Fprint(w, validRemoteJSON(target))
	}))
	defer ts.Close()
	host, port := remoteHost(t, ts)
	client := NewHTTPRemoteClient(&fixedSecretProvider{current: "shared"}, func() string { return "self-reg" })
	snap, err := client.Snapshot(context.Background(), Member{RegID: target, Host: host, Port: port})
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if !gotAuth {
		t.Fatal("server did not receive a valid HMAC for the requester regID")
	}
	if snap.RegID != target || snap.HostID != "host-a" || snap.ActiveChats != 2 || snap.CompletedChats != 137 {
		t.Errorf("snapshot identity/counts = %+v", snap)
	}
	if snap.CPUCores == nil || *snap.CPUCores != 8 {
		t.Errorf("cpu cores = %v, want 8", snap.CPUCores)
	}
}

// This uses a real LocalSampler and HTTPRemoteClient over an actual HTTP
// endpoint. A producer that skips identity validation lets 129-byte data reach
// the remote decoder, where it is rejected instead of being a local sample error.
func TestLocalProducerToHTTPRemoteClient_HostIdentityByteBoundaries(t *testing.T) {
	cases := []struct {
		name     string
		hostID   string
		hostname string
		valid    bool
	}{
		{name: "128-byte host_id", hostID: strings.Repeat("a", 128), hostname: "server-a", valid: true},
		{name: "128-byte hostname", hostID: "server-a", hostname: strings.Repeat("h", 128), valid: true},
		{name: "128-byte multibyte host_id", hostID: strings.Repeat("界", 42) + "ab", hostname: "server-a", valid: true},
		{name: "128-byte multibyte hostname", hostID: "server-a", hostname: strings.Repeat("界", 42) + "ab", valid: true},
		{name: "129-byte host_id", hostID: strings.Repeat("a", 129), hostname: "server-a", valid: false},
		{name: "129-byte hostname", hostID: "server-a", hostname: strings.Repeat("h", 129), valid: false},
		{name: "129-byte multibyte host_id", hostID: strings.Repeat("界", 43), hostname: "server-a", valid: false},
		{name: "129-byte multibyte hostname", hostID: "server-a", hostname: strings.Repeat("界", 43), valid: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sampler := newBlockingSampler(
				[]HostSample{completeHostSample(nil)},
				[]ProcessSample{{RSSBytes: uint64Pointer(4096)}},
			)
			close(sampler.hostRelease)
			close(sampler.procRelease)
			local := NewLocalSampler(sampler, HostIdentity{HostID: tc.hostID, Hostname: tc.hostname},
				func() string { return "target" }, func() int { return 12034 }, fixedChatStats{})
			var requests int
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				snapshot, err := local.Snapshot(r.Context())
				if err != nil {
					if len(err.Error()) > 128 || strings.Contains(err.Error(), tc.hostID) ||
						strings.Contains(err.Error(), tc.hostname) || strings.Contains(err.Error(), "shared") {
						t.Errorf("local identity error is not bounded and non-secret: %q", err)
					}
					http.Error(w, "local snapshot unavailable", http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if err := json.NewEncoder(w).Encode(snapshot); err != nil {
					t.Errorf("encode local snapshot: %v", err)
				}
			}))
			defer ts.Close()
			host, port := remoteHost(t, ts)
			client := NewHTTPRemoteClient(&fixedSecretProvider{current: "shared"}, func() string { return "self" })
			got, err := client.Snapshot(context.Background(), Member{RegID: "target", Host: host, Port: port})
			if !tc.valid {
				if err == nil {
					t.Fatalf("remote Snapshot() = %+v, nil error; want local invalid identity failure", got)
				}
				if hostReads, procReads, _ := sampler.counts(); hostReads != 0 || procReads != 0 {
					t.Fatalf("invalid identity OS reads = host %d process %d, want zero", hostReads, procReads)
				}
				return
			}
			if err != nil {
				t.Fatalf("remote Snapshot() error = %v, want valid 128-byte identity accepted", err)
			}
			if got.HostID != tc.hostID || got.Hostname != tc.hostname {
				t.Fatalf("remote identity = (%q, %q), want exact producer identity", got.HostID, got.Hostname)
			}
			if requests != 1 {
				t.Fatalf("local endpoint requests = %d, want 1", requests)
			}
		})
	}
}

// Internal cluster traffic must bypass HTTP_PROXY; the default transport would
// send peer requests to an environment-configured corporate/CI proxy.
func TestHTTPRemoteClient_UsesDirectNoProxyTransport(t *testing.T) {
	client := NewHTTPRemoteClient(&fixedSecretProvider{current: "shared"}, func() string { return "self" })
	transport, ok := client.httpClient.Transport.(*http.Transport)
	if !ok || transport == nil {
		t.Fatalf("transport = %T, want explicit *http.Transport", client.httpClient.Transport)
	}
	if transport.Proxy != nil {
		t.Fatalf("monitoring transport must not consult environment proxy settings")
	}
	if transport.DialContext == nil || transport.ResponseHeaderTimeout != defaultRemoteTimeout {
		t.Fatalf("transport is not bounded: dial=%v header=%v", transport.DialContext != nil, transport.ResponseHeaderTimeout)
	}
}

func TestHTTPRemoteClient_RejectsInvalidResponses(t *testing.T) {
	withTrailing := validRemoteJSON("target") + " {}"
	oversized := `{"pad":"` + strings.Repeat("x", 64*1024) + `",` + validRemoteJSON("target")[1:]
	cases := []struct {
		name   string
		status int
		ctype  string
		body   string
	}{
		{"wrong reg_id", 200, "application/json", validRemoteJSON("other")},
		{"blank host identity", 200, "application/json", strings.Replace(validRemoteJSON("target"), `"host_id":"host-a"`, `"host_id":"  "`, 1)},
		{"oversized host_id", 200, "application/json", strings.Replace(validRemoteJSON("target"), `"host_id":"host-a"`, `"host_id":"`+strings.Repeat("a", 129)+`"`, 1)},
		{"oversized hostname", 200, "application/json", strings.Replace(validRemoteJSON("target"), `"hostname":"alpha"`, `"hostname":"`+strings.Repeat("h", 129)+`"`, 1)},
		{"negative active count", 200, "application/json", strings.Replace(validRemoteJSON("target"), `"active_chats":2`, `"active_chats":-1`, 1)},
		{"negative completed count", 200, "application/json", strings.Replace(validRemoteJSON("target"), `"completed_chats":137`, `"completed_chats":-1`, 1)},
		{"negative bytes", 200, "application/json", strings.Replace(validRemoteJSON("target"), `"memory_total_bytes":32000`, `"memory_total_bytes":-1`, 1)},
		{"bytes beyond int64", 200, "application/json", strings.Replace(validRemoteJSON("target"), `"memory_total_bytes":32000`, `"memory_total_bytes":9223372036854775808`, 1)},
		{"NaN percent", 200, "application/json", strings.Replace(validRemoteJSON("target"), `"memory_usage_percent":50`, `"memory_usage_percent":NaN`, 1)},
		{"out-of-range percent", 200, "application/json", strings.Replace(validRemoteJSON("target"), `"memory_usage_percent":50`, `"memory_usage_percent":100.5`, 1)},
		{"non-200", 401, "application/json", validRemoteJSON("target")},
		{"non-JSON content type", 200, "text/plain", validRemoteJSON("target")},
		{"malformed JSON", 200, "application/json", `{"reg_id":`},
		{"trailing JSON value", 200, "application/json", withTrailing},
		{"trailing non-space garbage", 200, "application/json", validRemoteJSON("target") + " trailing"},
		{"oversized body", 200, "application/json", oversized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.ctype)
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer ts.Close()
			host, port := remoteHost(t, ts)
			client := NewHTTPRemoteClient(&fixedSecretProvider{current: "shared"}, func() string { return "self" })
			if _, err := client.Snapshot(context.Background(), Member{RegID: "target", Host: host, Port: port}); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
}

func TestHTTPRemoteClient_RejectsNullableAndLargeNumericFieldsSafely(t *testing.T) {
	// Valid: null metrics pass; zero counts are preserved.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"reg_id":"target","host_id":"host-a","hostname":"alpha",`+
			`"sampled_at":1700000000000,"cpu_usage_percent":null,"cpu_cores":null,`+
			`"memory_total_bytes":null,"memory_used_bytes":null,"memory_usage_percent":null,`+
			`"process_rss_bytes":null,"active_chats":0,"completed_chats":0}`)
	}))
	defer ts.Close()
	host, port := remoteHost(t, ts)
	client := NewHTTPRemoteClient(&fixedSecretProvider{current: "shared"}, func() string { return "self" })
	snap, err := client.Snapshot(context.Background(), Member{RegID: "target", Host: host, Port: port})
	if err != nil {
		t.Fatalf("nullable metrics must be accepted: %v", err)
	}
	if snap.CPUUsagePercent != nil || snap.ActiveChats != 0 || snap.CompletedChats != 0 {
		t.Errorf("snapshot = %+v", snap)
	}
}

func TestHTTPRemoteClient_NoRedirectFollowing(t *testing.T) {
	var redirectedHit bool
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectedHit = true
	}))
	defer dst.Close()
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dst.URL, http.StatusFound)
	}))
	defer src.Close()
	host, port := remoteHost(t, src)
	client := NewHTTPRemoteClient(&fixedSecretProvider{current: "shared"}, func() string { return "self" })
	if _, err := client.Snapshot(context.Background(), Member{RegID: "target", Host: host, Port: port}); err == nil {
		t.Fatal("redirect must be rejected")
	}
	if redirectedHit {
		t.Fatal("client followed redirect")
	}
}

func TestHTTPRemoteClient_RejectsMalformedMemberAddress(t *testing.T) {
	client := NewHTTPRemoteClient(&fixedSecretProvider{current: "shared"}, func() string { return "self" })
	cases := []Member{
		{RegID: "r", Host: "", Port: 8080},
		{RegID: "r", Host: "http://10.0.0.1", Port: 8080},
		{RegID: "r", Host: "10.0.0.1", Port: 0},
		{RegID: "r", Host: "10.0.0.1", Port: -1},
		{RegID: "r", Host: "10.0.0.1", Port: 65536},
		{RegID: "r", Host: "10.0.0.1/path", Port: 8080},
		{RegID: "r", Host: "10.0.0.1:9090", Port: 8080},
		{RegID: "r", Host: "user@10.0.0.1", Port: 8080},
		{RegID: "r", Host: "10.0.0.1?q=1", Port: 8080},
		{RegID: "r", Host: "[::1]", Port: 8080},
	}
	for _, m := range cases {
		_, err := client.Snapshot(context.Background(), m)
		if err == nil || !strings.Contains(err.Error(), "member address") {
			t.Errorf("member host %q port %d: err = %v, want address validation rejection", m.Host, m.Port, err)
		}
	}
}

func TestHTTPRemoteClient_AcceptsIPv6AndDNSHosts(t *testing.T) {
	// IPv6 literal (no brackets in member host) and DNS name pass validation.
	// No server: validation errors would differ from dial errors.
	client := NewHTTPRemoteClient(&fixedSecretProvider{current: "shared"}, func() string { return "self" })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, host := range []string{"::1", "localhost"} {
		m := Member{RegID: "r", Host: host, Port: 1}
		if _, err := client.Snapshot(ctx, m); err == nil {
			t.Errorf("host %q: expected dial/cancel error, got nil", host)
		} else if strings.Contains(err.Error(), "address") {
			t.Errorf("host %q wrongly rejected as malformed: %v", host, err)
		}
	}
}

func TestHTTPRemoteClient_RequestTimeout(t *testing.T) {
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer ts.Close()
	defer close(release)
	host, port := remoteHost(t, ts)
	client := NewHTTPRemoteClient(&fixedSecretProvider{current: "shared"}, func() string { return "self" })
	client.requestTimeout = 30 * time.Millisecond
	start := time.Now()
	if _, err := client.Snapshot(context.Background(), Member{RegID: "target", Host: host, Port: port}); err == nil {
		t.Fatal("expected timeout error")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("timeout took %v", elapsed)
	}
}

func TestHTTPRemoteClient_SecretErrorsPropagate(t *testing.T) {
	client := NewHTTPRemoteClient(&fixedSecretProvider{err: fmt.Errorf("secret read failed")}, func() string { return "self" })
	if _, err := client.Snapshot(context.Background(), Member{RegID: "r", Host: "127.0.0.1", Port: 1}); err == nil {
		t.Fatal("expected secret error")
	}
	client = NewHTTPRemoteClient(&fixedSecretProvider{current: ""}, func() string { return "self" })
	if _, err := client.Snapshot(context.Background(), Member{RegID: "r", Host: "127.0.0.1", Port: 1}); err == nil {
		t.Fatal("expected empty secret rejection")
	}
}

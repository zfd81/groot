package monitoring

import (
	"strings"
	"testing"
	"time"
)

// TestSignAndVerifyLocalRequest covers the externally fixed wire format and
// every branch that must reject an internal request. The expected signature
// was independently derived from RFC 2104 HMAC-SHA256 for this exact payload:
// peer-instance-17\n1796800000\nGET\n/web/monitoring/local.
func TestSignAndVerifyLocalRequest(t *testing.T) {
	const (
		secret    = "monitoring-shared-test-secret"
		regID     = "peer-instance-17"
		timestamp = "1796800000"
		want      = "0f42c2471d02a9665d789d8b893ca90d3d25a642395b517495eb34df96ce1625"
	)
	when := time.Unix(1796800000, 987654321)

	if got := SignLocalRequest(regID, when, secret); got != want {
		t.Fatalf("SignLocalRequest() = %q, want independently derived %q", got, want)
	}
	if got := SignLocalRequest(regID, when, ""); got != "" {
		t.Fatalf("empty secret produced signature %q; signing must fail closed", got)
	}

	for _, tc := range []struct {
		name      string
		regID     string
		timestamp string
		signature string
		now       time.Time
		secrets   []string
	}{
		{name: "current", regID: regID, timestamp: timestamp, signature: want, now: when, secrets: []string{secret}},
		{name: "previous", regID: regID, timestamp: timestamp, signature: want, now: when, secrets: []string{"replacement", secret}},
		{name: "uppercase hex", regID: regID, timestamp: timestamp, signature: strings.ToUpper(want), now: when, secrets: []string{secret}},
		{name: "exactly thirty seconds before", regID: regID, timestamp: timestamp, signature: want, now: when.Add(-30 * time.Second), secrets: []string{secret}},
		{name: "exactly thirty seconds after", regID: regID, timestamp: timestamp, signature: want, now: when.Add(30 * time.Second), secrets: []string{secret}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !VerifyLocalRequest(tc.regID, tc.timestamp, tc.signature, tc.now, tc.secrets...) {
				t.Fatal("VerifyLocalRequest() = false, want true")
			}
		})
	}

	// Independently derived with the same inputs except the canonical path is
	// /web/monitoring/overview. An implementation signing the wrong fixed path
	// accepts this signature and fails this test.
	wrongPathSignature := "3b5d5d54ca68adf64ba05b3a6cdbfb028afd79a1dd223c8c74452b6ff0cc71c8"
	for _, tc := range []struct {
		name      string
		regID     string
		timestamp string
		signature string
		now       time.Time
		secrets   []string
	}{
		{name: "wrong requester", regID: "another-peer", timestamp: timestamp, signature: want, now: when, secrets: []string{secret}},
		{name: "wrong path canonicalization", regID: regID, timestamp: timestamp, signature: wrongPathSignature, now: when, secrets: []string{secret}},
		{name: "empty requester", regID: "", timestamp: timestamp, signature: want, now: when, secrets: []string{secret}},
		{name: "empty timestamp", regID: regID, timestamp: "", signature: want, now: when, secrets: []string{secret}},
		{name: "fractional timestamp", regID: regID, timestamp: timestamp + ".1", signature: want, now: when, secrets: []string{secret}},
		{name: "non numeric timestamp", regID: regID, timestamp: "not-a-time", signature: want, now: when, secrets: []string{secret}},
		{name: "empty signature", regID: regID, timestamp: timestamp, signature: "", now: when, secrets: []string{secret}},
		{name: "malformed hex", regID: regID, timestamp: timestamp, signature: "zz", now: when, secrets: []string{secret}},
		{name: "odd length hex", regID: regID, timestamp: timestamp, signature: want[:63], now: when, secrets: []string{secret}},
		{name: "wrong signature", regID: regID, timestamp: timestamp, signature: strings.Repeat("0", 64), now: when, secrets: []string{secret}},
		{name: "too old", regID: regID, timestamp: timestamp, signature: want, now: when.Add(-31 * time.Second), secrets: []string{secret}},
		{name: "too new", regID: regID, timestamp: timestamp, signature: want, now: when.Add(31 * time.Second), secrets: []string{secret}},
		{name: "no secrets", regID: regID, timestamp: timestamp, signature: want, now: when},
		{name: "empty secrets", regID: regID, timestamp: timestamp, signature: want, now: when, secrets: []string{"", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if VerifyLocalRequest(tc.regID, tc.timestamp, tc.signature, tc.now, tc.secrets...) {
				t.Fatal("VerifyLocalRequest() = true, want false")
			}
		})
	}
}

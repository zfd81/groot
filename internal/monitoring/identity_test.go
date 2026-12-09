package monitoring

import (
	"errors"
	"testing"
)

func TestHostIdentityNormalizesHostname(t *testing.T) {
	got := ResolveHostIdentity("192.0.2.10", func() (string, error) {
		return "  Server-A.Example.COM  ", nil
	})
	want := HostIdentity{HostID: "server-a.example.com", Hostname: "  Server-A.Example.COM  "}
	if got != want {
		t.Errorf("ResolveHostIdentity() = %#v, want %#v", got, want)
	}
}

func TestHostIdentityFallsBackOnHostnameError(t *testing.T) {
	got := ResolveHostIdentity("192.0.2.10", func() (string, error) {
		return "ignored", errors.New("hostname unavailable")
	})
	want := HostIdentity{HostID: "unknown-192.0.2.10", Hostname: "未知主机"}
	if got != want {
		t.Errorf("ResolveHostIdentity() = %#v, want %#v", got, want)
	}
}

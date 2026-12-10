package monitoring

import (
	"errors"
	"testing"

	"github.com/zfd81/groot/internal/logger"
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

func TestHostIdentityDoesNotFabricateIdentity(t *testing.T) {
	tests := []struct {
		name     string
		hostname func() (string, error)
	}{
		{name: "hostname error", hostname: func() (string, error) {
			return "ignored", errors.New("hostname unavailable")
		}},
		{name: "blank hostname", hostname: func() (string, error) {
			return "   ", nil
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveHostIdentity("192.0.2.10", tc.hostname)
			if got != (HostIdentity{}) {
				t.Fatalf("ResolveHostIdentity() = %#v, want empty identity", got)
			}
			got = ResolveHostIdentityForStartup("192.0.2.10", tc.hostname, logger.NewNop())
			if got != (HostIdentity{}) {
				t.Fatalf("ResolveHostIdentityForStartup() = %#v, want empty identity", got)
			}
		})
	}
}

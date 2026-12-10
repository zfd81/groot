package monitoring

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/zfd81/groot/internal/config"
)

type rotatingAuthReader struct {
	mu     sync.Mutex
	secret string
	err    error
}

func (r *rotatingAuthReader) Auth(context.Context) (config.AuthConfig, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return config.AuthConfig{Secret: r.secret}, r.err
}

func (r *rotatingAuthReader) update(secret string, err error) {
	r.mu.Lock()
	r.secret = secret
	r.err = err
	r.mu.Unlock()
}

func TestRotatingSecretProvider_PreviousExpiresAfter60Seconds(t *testing.T) {
	reader := &rotatingAuthReader{secret: "alpha"}
	now := time.Unix(1796800000, 0)
	provider := NewRotatingSecretProvider(reader)
	provider.now = func() time.Time { return now }
	ctx := context.Background()

	assertSecrets := func(wantCurrent, wantPrevious string) {
		t.Helper()
		current, previous, err := provider.MonitoringSecrets(ctx)
		if err != nil {
			t.Fatalf("MonitoringSecrets() error = %v", err)
		}
		if current != wantCurrent || previous != wantPrevious {
			t.Fatalf("MonitoringSecrets() = (%q, %q), want (%q, %q)", current, previous, wantCurrent, wantPrevious)
		}
	}
	assertSecrets("alpha", "")

	reader.update("beta", nil)
	now = now.Add(time.Second)
	assertSecrets("beta", "alpha")
	reader.update("gamma", nil)
	now = now.Add(time.Second)
	assertSecrets("gamma", "beta")
	// A stable read does not move the change time and reset the grace window.
	now = now.Add(30 * time.Second)
	assertSecrets("gamma", "beta")
	now = time.Unix(1796800000, 0).Add(61*time.Second + 999*time.Millisecond)
	assertSecrets("gamma", "beta")

	// Exactly 60s after the most recent observed change, the former current is
	// no longer accepted. The older alpha is never retained as a chain.
	now = time.Unix(1796800000, 0).Add(62 * time.Second)
	assertSecrets("gamma", "")
	if VerifyLocalRequest("peer", "1796800062", SignLocalRequest("peer", now, "beta"), now, "gamma", "") {
		t.Fatal("expired previous secret still verifies")
	}

	readErr := errors.New("settings read unavailable")
	reader.update("ignored-on-error", readErr)
	assertSecrets("gamma", "")
	cachedCurrent, cachedPrevious, cachedErr := provider.MonitoringSecrets(ctx)
	if cachedErr != nil || cachedCurrent != "gamma" || cachedPrevious != "" {
		t.Fatalf("cached read failure = (%q, %q, %v), want valid cached gamma and nil error", cachedCurrent, cachedPrevious, cachedErr)
	}

	// Empty reads fail closed too; they cannot erase a usable cached key or
	// manufacture a signed request.
	reader.update("", nil)
	assertSecrets("gamma", "")
	if got := SignLocalRequest("peer", now, ""); got != "" {
		t.Fatalf("empty current secret signed %q", got)
	}

	uncachedReader := &rotatingAuthReader{secret: "never-cached", err: readErr}
	uncached := NewRotatingSecretProvider(uncachedReader)
	current, previous, err := uncached.MonitoringSecrets(ctx)
	if !errors.Is(err, readErr) {
		t.Fatalf("uncached MonitoringSecrets() error = %v, want %v", err, readErr)
	}
	if current != "" || previous != "" {
		t.Fatalf("uncached read returned keys (%q, %q), want empty", current, previous)
	}
	uncachedReader.update("", nil)
	current, previous, err = uncached.MonitoringSecrets(ctx)
	if err == nil || current != "" || previous != "" {
		t.Fatalf("empty initial read = (%q, %q, %v), want fail closed", current, previous, err)
	}
}

func TestRotatingSecretProvider_ConcurrentRotation(t *testing.T) {
	reader := &rotatingAuthReader{secret: "initial"}
	provider := NewRotatingSecretProvider(reader)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				current, _, err := provider.MonitoringSecrets(ctx)
				if err == nil && current == "" {
					t.Error("successful read returned an empty current key")
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			reader.update("rotated", nil)
			reader.update("initial", nil)
		}
	}()
	wg.Wait()
}

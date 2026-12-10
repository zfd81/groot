package monitoring

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/zfd81/groot/internal/config"
)

const previousSecretLifetime = 60 * time.Second

// SecretProvider returns the only two keys eligible for monitoring use. Callers
// sign with current and verify with both nonempty values; previous is retained
// only for the short rotation grace period.
type SecretProvider interface {
	MonitoringSecrets(ctx context.Context) (current string, previous string, err error)
}

// AuthSecretReader is the read-only subset of setting.Settings used by the
// rotating provider. *setting.Settings satisfies it directly.
type AuthSecretReader interface {
	Auth(ctx context.Context) (config.AuthConfig, error)
}

// RotatingSecretProvider reads the shared authentication secret on every call
// and retains one immediately previous value for less than 60 seconds after an
// observed change. All cached key state is protected by mu.
type RotatingSecretProvider struct {
	reader AuthSecretReader
	now    func() time.Time

	mu            sync.Mutex
	current       string
	previous      string
	previousSince time.Time
}

func NewRotatingSecretProvider(reader AuthSecretReader) *RotatingSecretProvider {
	return &RotatingSecretProvider{reader: reader, now: time.Now}
}

func (p *RotatingSecretProvider) MonitoringSecrets(ctx context.Context) (string, string, error) {
	auth, err := p.reader.Auth(ctx)

	p.mu.Lock()
	defer p.mu.Unlock()
	if err != nil || auth.Secret == "" {
		if p.current == "" {
			if err != nil {
				return "", "", err
			}
			return "", "", errors.New("monitoring authentication secret is empty")
		}
		// A transient read failure or empty configuration cannot erase the last
		// known usable keys. No error text includes key material.
		return p.current, p.validPreviousLocked(p.now()), nil
	}

	now := p.now()
	if p.current == "" {
		p.current = auth.Secret
		p.previous = ""
		p.previousSince = time.Time{}
	} else if auth.Secret != p.current {
		p.previous = p.current
		p.current = auth.Secret
		p.previousSince = now
	}
	return p.current, p.validPreviousLocked(now), nil
}

func (p *RotatingSecretProvider) validPreviousLocked(now time.Time) string {
	if p.previous == "" || p.previousSince.IsZero() {
		return ""
	}
	if now.Sub(p.previousSince) >= previousSecretLifetime {
		p.previous = ""
		p.previousSince = time.Time{}
		return ""
	}
	return p.previous
}

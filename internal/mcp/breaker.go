package mcp

import (
	"context"
	"sync"
)

// requestStateKey is the private context key for the per-request breaker state.
type requestStateKey struct{}

// RequestState tracks circuit-breaker state for MCP tool calls within a single
// request. Each MCP has its own breaker; state never outlives the request and
// is never persisted. The zero value is ready to use.
type RequestState struct {
	mu       sync.Mutex
	failures map[string]int  // consecutive failures per MCP name
	open     map[string]bool // breaker open per MCP name
}

// WithRequestState returns a copy of ctx carrying a fresh RequestState.
func WithRequestState(ctx context.Context) context.Context {
	return context.WithValue(ctx, requestStateKey{}, &RequestState{})
}

// RequestStateFrom returns the RequestState stored in ctx, or nil if none.
func RequestStateFrom(ctx context.Context) *RequestState {
	if ctx == nil {
		return nil
	}
	s, _ := ctx.Value(requestStateKey{}).(*RequestState)
	return s
}

// IsOpen reports whether the breaker for mcpName is open. A nil state reports
// closed.
func (s *RequestState) IsOpen(mcpName string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open[mcpName]
}

// MarkFailure records a failed call for mcpName. When the consecutive failure
// count reaches threshold, the breaker opens. A threshold <= 0 disables the
// breaker. A nil state is a no-op.
func (s *RequestState) MarkFailure(mcpName string, threshold int) {
	if s == nil || threshold <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failures == nil {
		s.failures = make(map[string]int)
	}
	if s.open == nil {
		s.open = make(map[string]bool)
	}
	s.failures[mcpName]++
	if s.failures[mcpName] >= threshold {
		s.open[mcpName] = true
	}
}

// MarkSuccess records a successful call for mcpName and resets its consecutive
// failure count. It does not close an already-open breaker within a request.
// A nil state is a no-op.
func (s *RequestState) MarkSuccess(mcpName string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.failures, mcpName)
}

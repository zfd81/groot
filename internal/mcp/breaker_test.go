package mcp

import (
	"context"
	"testing"
)

func TestRequestState_BreakerLifecycle(t *testing.T) {
	s := &RequestState{}
	if s.IsOpen("m") {
		t.Fatal("new state should be closed")
	}
	s.MarkFailure("m", 2)
	if s.IsOpen("m") {
		t.Fatal("opened after 1 failure, want 2")
	}
	s.MarkFailure("m", 2)
	if !s.IsOpen("m") {
		t.Fatal("not opened after 2 failures")
	}
	s.MarkSuccess("m")
	if !s.IsOpen("m") {
		t.Fatal("success must not close an opened breaker within a request")
	}
}

func TestRequestState_SuccessResetsConsecutive(t *testing.T) {
	s := &RequestState{}
	s.MarkFailure("m", 2)
	s.MarkSuccess("m")
	s.MarkFailure("m", 2)
	if s.IsOpen("m") {
		t.Fatal("consecutive count not reset by success")
	}
}

func TestRequestState_ZeroThresholdNeverOpens(t *testing.T) {
	s := &RequestState{}
	for i := 0; i < 10; i++ {
		s.MarkFailure("m", 0)
	}
	if s.IsOpen("m") {
		t.Fatal("threshold 0 must disable breaker")
	}
}

func TestRequestState_ScopedByContextAndMCP(t *testing.T) {
	ctx := WithRequestState(context.Background())
	s := RequestStateFrom(ctx)
	if s == nil {
		t.Fatal("state missing from ctx")
	}
	if RequestStateFrom(context.Background()) != nil {
		t.Fatal("state leaked outside ctx")
	}
	s.MarkFailure("m", 1)
	if !s.IsOpen("m") || s.IsOpen("other") {
		t.Fatal("breaker must be per MCP name")
	}
}

func TestRequestState_NilSafe(t *testing.T) {
	var s *RequestState
	if s.IsOpen("m") {
		t.Fatal("nil state should report closed")
	}
	s.MarkFailure("m", 1)
	s.MarkSuccess("m")
}

package mcp

import (
	"strings"
	"testing"
	"time"
)

func intPtr(i int) *int { return &i }

func TestMCPConfig_Defaults(t *testing.T) {
	c := &MCPConfig{Name: "x"}
	if c.CallTimeout() != 60*time.Second || c.Policy() != ErrorPolicyReport || c.FailureThreshold() != 2 {
		t.Fatalf("defaults = %v/%q/%d", c.CallTimeout(), c.Policy(), c.FailureThreshold())
	}
}

func TestMCPConfig_ExplicitZeroDisablesBreaker(t *testing.T) {
	c := &MCPConfig{Name: "x", MaxConsecutiveFailures: intPtr(0)}
	if c.FailureThreshold() != 0 {
		t.Fatalf("threshold = %d, want 0", c.FailureThreshold())
	}
}

func TestMCPConfig_Validate(t *testing.T) {
	if err := (&MCPConfig{Name: "x", ErrorPolicy: "ignore"}).Validate(); err == nil || !strings.Contains(err.Error(), "error_policy") {
		t.Fatalf("err = %v", err)
	}
	if err := (&MCPConfig{Name: "x", TimeoutSeconds: -1}).Validate(); err == nil {
		t.Fatal("negative timeout should fail")
	}
	if err := (&MCPConfig{Name: "x", MaxConsecutiveFailures: intPtr(-1)}).Validate(); err == nil {
		t.Fatal("negative threshold should fail")
	}
	if err := (&MCPConfig{Name: "x", ErrorPolicy: ErrorPolicyAbort, TimeoutSeconds: 5, MaxConsecutiveFailures: intPtr(3)}).Validate(); err != nil {
		t.Fatal(err)
	}
}

package mcp

import (
	"fmt"
	"time"
)

// MCPType represents MCP connection type
type MCPType string

const (
	MCPTypeStdio          MCPType = "stdio"
	MCPTypeSSE            MCPType = "sse"
	MCPTypeStreamableHTTP MCPType = "streamable_http"
)

// Error policies for MCP tool calls.
const (
	ErrorPolicyReport = "report"
	ErrorPolicyAbort  = "abort"
)

// Defaults for MCP config fields left unset.
const (
	DefaultTimeoutSeconds         = 60
	DefaultMaxConsecutiveFailures = 2
)

// MCPConfig represents a single MCP configuration
type MCPConfig struct {
	Name                   string            `json:"name"`
	Type                   MCPType           `json:"type"`
	Description            string            `json:"description"`
	IsActive               bool              `json:"isActive"`
	Command                string            `json:"command,omitempty"`
	Args                   []string          `json:"args,omitempty"`
	Env                    map[string]string `json:"env,omitempty"`
	BaseURL                string            `json:"baseUrl,omitempty"`
	Headers                map[string]string `json:"headers,omitempty"`
	Tools                  []ToolDefinition  `json:"tools,omitempty"`
	TimeoutSeconds         int               `json:"timeout_seconds,omitempty"`
	ErrorPolicy            string            `json:"error_policy,omitempty"`
	MaxConsecutiveFailures *int              `json:"max_consecutive_failures,omitempty"`
}

// CallTimeout returns the per-call timeout, defaulting to DefaultTimeoutSeconds.
func (c *MCPConfig) CallTimeout() time.Duration {
	seconds := c.TimeoutSeconds
	if seconds <= 0 {
		seconds = DefaultTimeoutSeconds
	}
	return time.Duration(seconds) * time.Second
}

// Policy returns the error policy, defaulting to ErrorPolicyReport.
func (c *MCPConfig) Policy() string {
	if c.ErrorPolicy == "" {
		return ErrorPolicyReport
	}
	return c.ErrorPolicy
}

// FailureThreshold returns the circuit-breaker threshold. A nil pointer means
// DefaultMaxConsecutiveFailures; an explicit 0 disables the breaker.
func (c *MCPConfig) FailureThreshold() int {
	if c.MaxConsecutiveFailures == nil {
		return DefaultMaxConsecutiveFailures
	}
	return *c.MaxConsecutiveFailures
}

// Validate checks the error-handling fields of the config.
func (c *MCPConfig) Validate() error {
	switch c.ErrorPolicy {
	case "", ErrorPolicyReport, ErrorPolicyAbort:
	default:
		return fmt.Errorf("error_policy: invalid value %q (must be %q or %q)", c.ErrorPolicy, ErrorPolicyReport, ErrorPolicyAbort)
	}
	if c.TimeoutSeconds < 0 {
		return fmt.Errorf("timeout_seconds: must not be negative, got %d", c.TimeoutSeconds)
	}
	if c.MaxConsecutiveFailures != nil && *c.MaxConsecutiveFailures < 0 {
		return fmt.Errorf("max_consecutive_failures: must not be negative, got %d", *c.MaxConsecutiveFailures)
	}
	return nil
}

// ToolDefinition represents a tool's definition in MCP config
type ToolDefinition struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	InputSchema map[string]interface{} `json:"inputSchema,omitempty"`
}

// ToolInfo represents a tool's metadata for registry
type ToolInfo struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	InputSchema map[string]interface{} `json:"inputSchema,omitempty"`
	MCP         string                 `json:"mcp"`
}

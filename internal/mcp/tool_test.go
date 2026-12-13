package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/mark3labs/mcp-go/mcp"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/toolerr"
)

// fakeCaller 是测试用的工具调用客户端，记录调用次数并委托给 fn。
type fakeCaller struct {
	calls int
	fn    func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error)
}

func (f *fakeCaller) CallTool(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	f.calls++
	return f.fn(ctx, req)
}

func testConfig(timeoutSeconds int, policy string, failures *int) *MCPConfig {
	return &MCPConfig{Name: "fake", TimeoutSeconds: timeoutSeconds, ErrorPolicy: policy, MaxConsecutiveFailures: failures}
}

func invoke(t *testing.T, cli toolCaller, cfg *MCPConfig, available []string) (string, error) {
	t.Helper()
	return invokeContext(t, context.Background(), cli, cfg, available)
}

func invokeContext(t *testing.T, ctx context.Context, cli toolCaller, cfg *MCPConfig, available []string) (string, error) {
	t.Helper()
	return invokeArgs(t, ctx, cli, cfg, available, `{}`)
}

func invokeArgs(t *testing.T, ctx context.Context, cli toolCaller, cfg *MCPConfig, available []string, args string) (string, error) {
	t.Helper()
	info := &schema.ToolInfo{Name: "t", Desc: "test tool"}
	mt := newMCPTool("t", cli, cfg, info, nil, available, logger.NewNop())
	return mt.InvokableRun(ctx, args)
}

func TestMCPTool_Success(t *testing.T) {
	fake := &fakeCaller{fn: func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if req.Params.Name != "t" {
			t.Fatalf("Params.Name = %q, want t", req.Params.Name)
		}
		return mcp.NewToolResultText("ok"), nil
	}}
	out, err := invoke(t, fake, testConfig(60, "", nil), nil)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	var result struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("result is not JSON: %v (%q)", err, out)
	}
	if len(result.Content) != 1 || result.Content[0].Text != "ok" {
		t.Fatalf("content = %+v, want text ok", result.Content)
	}
}

func TestMCPTool_IsErrorEnvelope(t *testing.T) {
	fake := &fakeCaller{fn: func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultError("permission denied"), nil
	}}
	ctx := WithRequestState(context.Background())
	out, err := invokeContext(t, ctx, fake, testConfig(60, "", nil), nil)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	env, ok := toolerr.Parse(out)
	if !ok {
		t.Fatalf("not an envelope: %q", out)
	}
	if env.Code != toolerr.CodeToolExecutionError {
		t.Fatalf("code = %q", env.Code)
	}
	if !strings.Contains(env.Message, "permission denied") {
		t.Fatalf("message = %q, want permission denied", env.Message)
	}
	if RequestStateFrom(ctx).IsOpen("fake") {
		t.Fatal("isError must not trip the breaker")
	}
}

func TestMCPTool_TransportError(t *testing.T) {
	fake := &fakeCaller{fn: func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return nil, errors.New("connection refused")
	}}
	out, err := invoke(t, fake, testConfig(60, "", nil), nil)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	env, ok := toolerr.Parse(out)
	if !ok {
		t.Fatalf("not an envelope: %q", out)
	}
	if env.Code != toolerr.CodeToolUnavailable {
		t.Fatalf("code = %q, want %q", env.Code, toolerr.CodeToolUnavailable)
	}
}

func TestMCPTool_Timeout(t *testing.T) {
	fake := &fakeCaller{fn: func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	cfg := testConfig(1, "", nil)
	start := time.Now()
	out, err := invoke(t, fake, cfg, nil)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	env, ok := toolerr.Parse(out)
	if !ok {
		t.Fatalf("not an envelope: %q", out)
	}
	if env.Code != toolerr.CodeToolTimeout {
		t.Fatalf("code = %q, want %q", env.Code, toolerr.CodeToolTimeout)
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("elapsed = %s, want < 2s", elapsed)
	}
}

func TestMCPTool_RequestCanceled(t *testing.T) {
	fake := &fakeCaller{fn: func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err := invokeContext(t, ctx, fake, testConfig(60, "", nil), nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if out != "" {
		t.Fatalf("out = %q, want empty", out)
	}
	if _, ok := toolerr.Parse(out); ok {
		t.Fatal("cancel must not produce an envelope")
	}
}

func TestMCPTool_ToolNotFound(t *testing.T) {
	fake := &fakeCaller{fn: func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return nil, fmt.Errorf("tool t not found: %w", mcp.ErrInvalidParams)
	}}
	ctx := WithRequestState(context.Background())
	out, err := invokeContext(t, ctx, fake, testConfig(60, "", intPtr(1)), []string{"other"})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	env, ok := toolerr.Parse(out)
	if !ok {
		t.Fatalf("not an envelope: %q", out)
	}
	if env.Code != toolerr.CodeToolNotFound {
		t.Fatalf("code = %q, want %q", env.Code, toolerr.CodeToolNotFound)
	}
	if !strings.Contains(env.Message, "other") {
		t.Fatalf("message = %q, want available tools", env.Message)
	}
	if RequestStateFrom(ctx).IsOpen("fake") {
		t.Fatal("tool_not_found must not trip the breaker")
	}
}

// 模型给出非法 JSON 入参：返回可纠正的 tool_arguments_invalid 信封，不访问 Server，也不计入熔断。
func TestMCPTool_MalformedArguments(t *testing.T) {
	fake := &fakeCaller{fn: func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		t.Fatal("malformed arguments must not reach CallTool")
		return nil, nil
	}}
	ctx := WithRequestState(context.Background())
	raw := `{"path":`
	out, err := invokeArgs(t, ctx, fake, testConfig(60, "", intPtr(1)), nil, raw)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	env, ok := toolerr.Parse(out)
	if !ok {
		t.Fatalf("not an envelope: %q", out)
	}
	if env.Code != toolerr.CodeToolArgumentsInvalid {
		t.Fatalf("code = %q, want %q", env.Code, toolerr.CodeToolArgumentsInvalid)
	}
	if env.Detail != raw {
		t.Fatalf("detail = %q, want raw args %q", env.Detail, raw)
	}
	if fake.calls != 0 {
		t.Fatalf("calls = %d, want 0", fake.calls)
	}
	if RequestStateFrom(ctx).IsOpen("fake") {
		t.Fatal("invalid arguments must not trip the breaker")
	}
}

// Server 以 JSON-RPC INVALID_PARAMS 拒绝参数（非工具不存在）：同样返回可纠正信封，不计入熔断。
func TestMCPTool_InvalidParamsArguments(t *testing.T) {
	fake := &fakeCaller{fn: func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return nil, mcp.ErrInvalidParams
	}}
	ctx := WithRequestState(context.Background())
	out, err := invokeContext(t, ctx, fake, testConfig(60, "", intPtr(1)), nil)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	env, ok := toolerr.Parse(out)
	if !ok {
		t.Fatalf("not an envelope: %q", out)
	}
	if env.Code != toolerr.CodeToolArgumentsInvalid {
		t.Fatalf("code = %q, want %q", env.Code, toolerr.CodeToolArgumentsInvalid)
	}
	if RequestStateFrom(ctx).IsOpen("fake") {
		t.Fatal("invalid params must not trip the breaker")
	}
}

func TestMCPTool_BreakerOpensAndShortCircuits(t *testing.T) {
	fake := &fakeCaller{fn: func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return nil, errors.New("connection refused")
	}}
	cfg := testConfig(60, "", intPtr(1))
	ctx := WithRequestState(context.Background())

	first, err := invokeContext(t, ctx, fake, cfg, nil)
	if err != nil {
		t.Fatalf("first err = %v", err)
	}
	if env, ok := toolerr.Parse(first); !ok || env.Code != toolerr.CodeToolUnavailable {
		t.Fatalf("first = %q, want tool_unavailable envelope", first)
	}
	if fake.calls != 1 {
		t.Fatalf("calls = %d, want 1", fake.calls)
	}

	second, err := invokeContext(t, ctx, fake, cfg, nil)
	if err != nil {
		t.Fatalf("second err = %v", err)
	}
	env, ok := toolerr.Parse(second)
	if !ok {
		t.Fatalf("second not an envelope: %q", second)
	}
	if env.Code != toolerr.CodeToolUnavailable {
		t.Fatalf("second code = %q, want %q", env.Code, toolerr.CodeToolUnavailable)
	}
	if !strings.Contains(env.Message, "不要再调用") {
		t.Fatalf("second message = %q, want 不要再调用", env.Message)
	}
	if fake.calls != 1 {
		t.Fatalf("calls = %d after short circuit, want 1", fake.calls)
	}
}

func TestMCPTool_AbortPolicy(t *testing.T) {
	fake := &fakeCaller{fn: func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultError("boom"), nil
	}}
	out, err := invoke(t, fake, testConfig(60, ErrorPolicyAbort, nil), nil)
	if err == nil {
		t.Fatalf("err = nil, want AbortError (out = %q)", out)
	}
	var abort *AbortError
	if !errors.As(err, &abort) {
		t.Fatalf("err = %T, want *AbortError", err)
	}
	if abort.Code != toolerr.CodeToolExecutionError {
		t.Fatalf("code = %q, want %q", abort.Code, toolerr.CodeToolExecutionError)
	}
	if out != "" {
		t.Fatalf("out = %q, want empty", out)
	}
}

// 失败调用写入结构化日志：session_id、chat_id、mcp_name、tool_name、code、duration_ms，级别为 ERROR。
// 会话 logger 由执行器注入 ctx，适配层从 ctx 取用。
func TestMCPTool_LogsStructuredFields(t *testing.T) {
	fake := &fakeCaller{fn: func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return nil, errors.New("connection refused")
	}}
	log, logs := logger.NewObserved()
	info := &schema.ToolInfo{Name: "t", Desc: "test tool"}
	mt := newMCPTool("t", fake, testConfig(60, "", nil), info, nil, nil, log)
	ctx := logger.NewContext(context.Background(), log.With(zap.String("session_id", "sess_test")))
	if _, err := mt.InvokableRun(ctx, `{}`); err != nil {
		t.Fatalf("err = %v", err)
	}

	entries := logs.FilterMessage("MCP 工具调用失败").All()
	if len(entries) != 1 {
		t.Fatalf("%d log entries, want 1", len(entries))
	}
	entry := entries[0]
	if entry.Level != zapcore.ErrorLevel {
		t.Errorf("level = %v, want ERROR", entry.Level)
	}
	fields := entry.ContextMap()
	if fields["session_id"] != "sess_test" {
		t.Errorf("session_id = %v, want sess_test", fields["session_id"])
	}
	if got, ok := fields["chat_id"]; !ok || got != "" {
		t.Errorf("chat_id = %v (present=%v), want empty string", got, ok)
	}
	if fields["mcp_name"] != "fake" {
		t.Errorf("mcp_name = %v, want fake", fields["mcp_name"])
	}
	if fields["tool_name"] != "t" {
		t.Errorf("tool_name = %v, want t", fields["tool_name"])
	}
	if fields["code"] != toolerr.CodeToolUnavailable {
		t.Errorf("code = %v, want %q", fields["code"], toolerr.CodeToolUnavailable)
	}
	if _, ok := fields["duration_ms"]; !ok {
		t.Error("duration_ms missing")
	}
}

func TestIsToolNotFound(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"invalid params with not found", fmt.Errorf("tool x not found: %w", mcp.ErrInvalidParams), true},
		{"invalid params with unknown tool", fmt.Errorf("unknown tool x: %w", mcp.ErrInvalidParams), true},
		{"method not found", mcp.ErrMethodNotFound, true},
		{"plain error", errors.New("connection refused"), false},
		{"invalid params only", mcp.ErrInvalidParams, false},
		{"nil", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := isToolNotFound(c.err); got != c.want {
				t.Fatalf("isToolNotFound(%v) = %v, want %v", c.err, got, c.want)
			}
		})
	}
}

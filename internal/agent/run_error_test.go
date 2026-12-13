package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"

	"github.com/zfd81/groot/internal/llm"
	"github.com/zfd81/groot/internal/mcp"
	"github.com/zfd81/groot/internal/toolerr"
)

func TestClassifyTermination(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode string
		wantMsg  string
	}{
		{
			name:     "typed max iterations",
			err:      fmt.Errorf("run react: %w", adk.ErrExceedMaxIterations),
			wantCode: CodeMaxIterationsExceeded,
			wantMsg:  "最大执行步数",
		},
		{
			name:     "typed no default model",
			err:      fmt.Errorf("build agent: %w", llm.ErrNoDefaultModel),
			wantCode: CodeAgentUnavailable,
			wantMsg:  "Agent",
		},
		{
			name:     "deadline exceeded",
			err:      context.DeadlineExceeded,
			wantCode: CodeLLMUnavailable,
			wantMsg:  "超时",
		},
		{
			name:     "unauthorized 401",
			err:      errors.New("401 Unauthorized"),
			wantCode: CodeLLMUnavailable,
			wantMsg:  "模型服务",
		},
		{
			name:     "rate limit 429",
			err:      errors.New("rate limit exceeded (429)"),
			wantCode: CodeLLMUnavailable,
			wantMsg:  "模型服务",
		},
		{
			name:     "context length text",
			err:      errors.New("maximum context length is 128000 tokens"),
			wantCode: CodeContextLengthExceeded,
			wantMsg:  "上下文",
		},
		{
			name:     "mcp abort error",
			err:      &mcp.AbortError{Code: toolerr.CodeToolExecutionError, Message: "扣款失败"},
			wantCode: toolerr.CodeToolExecutionError,
			wantMsg:  "扣款失败",
		},
		{
			name:     "wrapped mcp abort error",
			err:      fmt.Errorf("tool call: %w", &mcp.AbortError{Code: toolerr.CodeToolExecutionError, Message: "退款失败"}),
			wantCode: toolerr.CodeToolExecutionError,
			wantMsg:  "退款失败",
		},
		{
			name:     "typed model not found",
			err:      fmt.Errorf("build agent: %w", llm.ErrModelNotFound),
			wantCode: CodeAgentUnavailable,
			wantMsg:  "Agent",
		},
		{
			name:     "typed model disabled",
			err:      fmt.Errorf("build agent: %w", llm.ErrModelDisabled),
			wantCode: CodeAgentUnavailable,
			wantMsg:  "Agent",
		},
		{
			name:     "unknown error",
			err:      errors.New("boom"),
			wantCode: CodeExecutionError,
			wantMsg:  "执行失败",
		},
		{
			name:     "wrapped max iterations by text",
			err:      fmt.Errorf("outer: %w", errors.New("exceeds max iterations")),
			wantCode: CodeMaxIterationsExceeded,
			wantMsg:  "最大执行步数",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyTermination(context.Background(), tc.err)
			if got == nil {
				t.Fatalf("classifyTermination(%v) = nil, want non-nil", tc.err)
			}
			if got.Code != tc.wantCode {
				t.Errorf("Code = %q, want %q", got.Code, tc.wantCode)
			}
			if !strings.Contains(got.Message, tc.wantMsg) {
				t.Errorf("Message = %q, want contains %q", got.Message, tc.wantMsg)
			}
			if got.Cause != tc.err {
				t.Errorf("Cause = %v, want original error %v", got.Cause, tc.err)
			}
			if got.Error() != got.Message {
				t.Errorf("Error() = %q, want Message %q", got.Error(), got.Message)
			}
			if !errors.Is(got, tc.err) {
				t.Errorf("errors.Is(RunError, %v) = false, want true via Unwrap", tc.err)
			}
		})
	}
}

func TestClassifyTermination_Cancelled(t *testing.T) {
	t.Run("cancelled ctx", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if got := classifyTermination(ctx, errors.New("boom")); got != nil {
			t.Fatalf("classifyTermination with cancelled ctx = %+v, want nil", got)
		}
	})

	t.Run("context.Canceled in error chain", func(t *testing.T) {
		if got := classifyTermination(context.Background(), fmt.Errorf("step: %w", context.Canceled)); got != nil {
			t.Fatalf("classifyTermination with wrapped context.Canceled = %+v, want nil", got)
		}
	})

	t.Run("request ctx deadline exceeded", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		if ctx.Err() != context.DeadlineExceeded {
			t.Fatalf("ctx.Err() = %v, want DeadlineExceeded", ctx.Err())
		}

		if got := classifyTermination(ctx, errors.New("boom")); got != nil {
			t.Fatalf("classifyTermination with deadline-exceeded ctx = %+v, want nil", got)
		}
	})
}

func TestIsMaxIterations(t *testing.T) {
	if !isMaxIterations(fmt.Errorf("run react: %w", adk.ErrExceedMaxIterations)) {
		t.Error("isMaxIterations(wrapped ErrExceedMaxIterations) = false, want true")
	}
	if !isMaxIterations(errors.New("exceeds max iterations")) {
		t.Error("isMaxIterations(text) = false, want true")
	}
	if isMaxIterations(errors.New("boom")) {
		t.Error("isMaxIterations(boom) = true, want false")
	}
	if isMaxIterations(nil) {
		t.Error("isMaxIterations(nil) = true, want false")
	}
}

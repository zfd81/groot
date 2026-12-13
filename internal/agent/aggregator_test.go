package agent

import (
	"sync"
	"testing"
)

// subSrc 是一次被委派执行的事件来源。
var subSrc = EventSource{AgentName: "sub", ChatID: "chat_1_aaaa_sub", ParentChatID: "chat"}

// 顶层与被委派的正文、思考交错写入时，聚合结果只含顶层部分。
func TestAggregator_IgnoresDelegatedContent(t *testing.T) {
	a := NewAggregator()
	for _, ev := range []struct {
		src     EventSource
		content string
	}{
		{EventSource{}, "a"},
		{subSrc, "sub"},
		{EventSource{}, "b"},
	} {
		if err := a.WriteMessage(ev.src, ev.content); err != nil {
			t.Fatalf("WriteMessage(%+v, %q) error = %v", ev.src, ev.content, err)
		}
		if err := a.WriteThinking(ev.src, "think-"+ev.content); err != nil {
			t.Fatalf("WriteThinking(%+v) error = %v", ev.src, err)
		}
	}
	res := a.Result()
	if res.Content != "ab" {
		t.Errorf("Result().Content = %q, want %q", res.Content, "ab")
	}
	if res.ReasoningContent != "think-athink-b" {
		t.Errorf("Result().ReasoningContent = %q, want %q", res.ReasoningContent, "think-athink-b")
	}
}

// 无 thinking 事件时 ReasoningContent 为空；finish 只被顶层的非空 reason 覆盖，最后一个非空值生效。
func TestAggregator_ReasoningAndFinish(t *testing.T) {
	a := NewAggregator()
	if got := a.Result().ReasoningContent; got != "" {
		t.Fatalf("ReasoningContent = %q, want empty", got)
	}

	if err := a.WriteFinish(EventSource{}, "length"); err != nil {
		t.Fatalf("WriteFinish error = %v", err)
	}
	if err := a.WriteFinish(EventSource{}, ""); err != nil {
		t.Fatalf("WriteFinish error = %v", err)
	}
	if got := a.Result().FinishReason; got != "length" {
		t.Fatalf("FinishReason after empty reason = %q, want %q", got, "length")
	}
	if err := a.WriteFinish(subSrc, "tool_calls"); err != nil {
		t.Fatalf("WriteFinish error = %v", err)
	}
	if got := a.Result().FinishReason; got != "length" {
		t.Fatalf("FinishReason after a delegated finish = %q, want %q", got, "length")
	}
	if err := a.WriteFinish(EventSource{}, "stop"); err != nil {
		t.Fatalf("WriteFinish error = %v", err)
	}
	if got := a.Result().FinishReason; got != "stop" {
		t.Fatalf("FinishReason = %q, want %q", got, "stop")
	}
}

// WriteError 记录错误信息与错误码。
func TestAggregator_Error(t *testing.T) {
	a := NewAggregator()
	if err := a.WriteError(EventSource{}, "max_iterations_exceeded", "步数耗尽"); err != nil {
		t.Fatalf("WriteError error = %v", err)
	}
	res := a.Result()
	if res.Error != "步数耗尽" {
		t.Fatalf("Result().Error = %q, want 步数耗尽", res.Error)
	}
	if res.ErrorCode != "max_iterations_exceeded" {
		t.Fatalf("Result().ErrorCode = %q, want max_iterations_exceeded", res.ErrorCode)
	}
	// 错误与用量不区分来源
	if err := a.WriteError(subSrc, "llm_unavailable", "sub boom"); err != nil {
		t.Fatalf("WriteError error = %v", err)
	}
	res = a.Result()
	if res.Error != "sub boom" {
		t.Fatalf("Result().Error = %q, want the delegated error", res.Error)
	}
	if res.ErrorCode != "llm_unavailable" {
		t.Fatalf("Result().ErrorCode = %q, want llm_unavailable", res.ErrorCode)
	}
}

// NopEventWriter 的每个方法都返回 nil，不 panic。
func TestNopEventWriter_NoPanic(t *testing.T) {
	w := NopEventWriter()
	checks := []error{
		w.WriteThinking(EventSource{}, "x"),
		w.WriteMessage(EventSource{}, "x"),
		w.WriteToolCalls(EventSource{}, nil),
		w.WriteFinish(EventSource{}, "stop"),
		w.WriteToolResult(EventSource{}, "id", "name", "content", false),
		w.WriteError(EventSource{}, "", "x"),
		w.WriteUsage(TokenUsage{}),
		w.WriteDone(),
	}
	for i, err := range checks {
		if err != nil {
			t.Fatalf("NopEventWriter method #%d returned %v, want nil", i, err)
		}
	}
}

// 执行器可能在 goroutine 里回调事件方法，Aggregator 必须并发安全（配合 -race）。
func TestAggregator_ConcurrentWrites(t *testing.T) {
	a := NewAggregator()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				if err := a.WriteMessage(EventSource{}, "m"); err != nil {
					t.Errorf("WriteMessage error = %v", err)
					return
				}
				if err := a.WriteThinking(subSrc, "t"); err != nil {
					t.Errorf("WriteThinking error = %v", err)
					return
				}
				if err := a.WriteFinish(EventSource{}, "stop"); err != nil {
					t.Errorf("WriteFinish error = %v", err)
					return
				}
				if err := a.WriteUsage(TokenUsage{Prompt: 1}); err != nil {
					t.Errorf("WriteUsage error = %v", err)
					return
				}
				_ = a.Result()
			}
		}()
	}
	wg.Wait()
	if got := len(a.Result().Content); got != 800 {
		t.Fatalf("Content length = %d, want 800", got)
	}
}

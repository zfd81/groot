package agent

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

// bufFlusher 是测试用的 flushWriter：把 SSE 字节流缓冲到内存。
// 注意 Flush 用指针接收器，避免与 *bytes.Buffer 的 Write（指针接收器）混搭引发误用。
type bufFlusher struct{ bytes.Buffer }

func (b *bufFlusher) Flush() error { return nil }

// delegatedSrc 是一次被委派执行的事件来源（Model 留空，沿用顶层模型）。
var delegatedSrc = EventSource{AgentName: "db-agent", ChatID: "chat_154701123_abcd_db-agent", ParentChatID: "chat"}

func TestSSEWriter_WriteThinkingWithAgentName(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
	if err := w.WriteThinking(delegatedSrc, "thinking..."); err != nil {
		t.Fatal(err)
	}
	s := buf.String()
	if !strings.Contains(s, `"agent_name":"db-agent"`) {
		t.Errorf("missing agent_name: %s", s)
	}
	if !strings.Contains(s, `"reasoning_content":"thinking..."`) {
		t.Errorf("missing reasoning: %s", s)
	}
}

func TestSSEWriter_WriteThinkingWithoutAgentName(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
	if err := w.WriteThinking(EventSource{}, "x"); err != nil {
		t.Fatal(err)
	}
	s := buf.String()
	if strings.Contains(s, "agent_name") {
		t.Errorf("agent_name should be omitted: %s", s)
	}
}

// decodeChunk 把 buf 中最后一条 "data: {...}" 解成 map，供断言用
func decodeChunk(t *testing.T, s string) map[string]any {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(s), "\n")
	last := lines[len(lines)-1]
	if !strings.HasPrefix(last, "data: ") {
		t.Fatalf("last line is not a data line: %q", last)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(strings.TrimPrefix(last, "data: ")), &m); err != nil {
		t.Fatalf("decode chunk: %v (%s)", err, last)
	}
	return m
}

// firstChoice 返回 choices[0]，并校验 choices 长度恰为 1
func firstChoice(t *testing.T, chunk map[string]any) map[string]any {
	t.Helper()
	choices, ok := chunk["choices"].([]any)
	if !ok || len(choices) != 1 {
		t.Fatalf("choices should have exactly 1 element: %v", chunk["choices"])
	}
	return choices[0].(map[string]any)
}

// chunkDelta 返回 choices[0].delta
func chunkDelta(t *testing.T, chunk map[string]any) map[string]any {
	t.Helper()
	delta, ok := firstChoice(t, chunk)["delta"].(map[string]any)
	if !ok {
		t.Fatalf("delta should be an object: %v", chunk)
	}
	return delta
}

func TestSSEWriter_ChunkEnvelope(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
	if err := w.WriteMessage(EventSource{}, "hi"); err != nil {
		t.Fatal(err)
	}
	chunk := decodeChunk(t, buf.String())
	if chunk["id"] != "chat" {
		t.Errorf("id = %v, want chat", chunk["id"])
	}
	if chunk["object"] != "chat.completion.chunk" {
		t.Errorf("object = %v", chunk["object"])
	}
	if chunk["created"] != float64(1760947200) {
		t.Errorf("created = %v", chunk["created"])
	}
	if chunk["model"] != "qwen-max" {
		t.Errorf("model = %v", chunk["model"])
	}
	choice := firstChoice(t, chunk)
	if choice["index"] != float64(0) {
		t.Errorf("index = %v", choice["index"])
	}
	if fr, ok := choice["finish_reason"]; !ok || fr != nil {
		t.Errorf("finish_reason should be present and null: %v (present=%v)", fr, ok)
	}
	delta := chunkDelta(t, chunk)
	if delta["role"] != "assistant" || delta["content"] != "hi" {
		t.Errorf("delta = %v", delta)
	}
	if _, ok := delta["agent_name"]; ok {
		t.Errorf("agent_name should be omitted: %v", delta)
	}
}

func TestSSEWriter_FinishMovesToChoice(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
	if err := w.WriteFinish(EventSource{}, "stop"); err != nil {
		t.Fatal(err)
	}
	s := buf.String()
	if !strings.Contains(s, `"delta":{}`) {
		t.Errorf("delta should serialize as empty object: %s", s)
	}
	chunk := decodeChunk(t, s)
	if firstChoice(t, chunk)["finish_reason"] != "stop" {
		t.Errorf("finish_reason = %v", firstChoice(t, chunk)["finish_reason"])
	}
	delta := chunkDelta(t, chunk)
	if _, ok := delta["finish_reason"]; ok {
		t.Errorf("finish_reason must not be in delta: %v", delta)
	}
	if len(delta) != 0 {
		t.Errorf("delta should be empty: %v", delta)
	}
}

func TestSSEWriter_FinishWithAgentName(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
	if err := w.WriteFinish(delegatedSrc, "tool_calls"); err != nil {
		t.Fatal(err)
	}
	chunk := decodeChunk(t, buf.String())
	if firstChoice(t, chunk)["finish_reason"] != "tool_calls" {
		t.Errorf("finish_reason = %v", firstChoice(t, chunk)["finish_reason"])
	}
	delta := chunkDelta(t, chunk)
	if len(delta) != 3 || delta["agent_name"] != "db-agent" || delta["chat_id"] != delegatedSrc.ChatID || delta["parent_chat_id"] != "chat" {
		t.Errorf("delta = %v, want only agent_name, chat_id and parent_chat_id", delta)
	}
}

func TestSSEWriter_ToolResultInDelta(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
	if err := w.WriteToolResult(EventSource{}, "tc_1", "fs.read", "ok", true); err != nil {
		t.Fatal(err)
	}
	delta := chunkDelta(t, decodeChunk(t, buf.String()))
	want := map[string]any{
		"role": "tool", "tool_call_id": "tc_1", "tool_name": "fs.read", "content": "ok", "error": true,
	}
	for k, v := range want {
		if delta[k] != v {
			t.Errorf("delta[%s] = %v, want %v", k, delta[k], v)
		}
	}
}

func TestSSEWriter_ErrorEnvelope(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
	if err := w.WriteError(EventSource{}, "", "boom"); err != nil {
		t.Fatal(err)
	}
	chunk := decodeChunk(t, buf.String())
	if _, ok := chunk["choices"]; ok {
		t.Errorf("error event must not have choices: %v", chunk)
	}
	e, ok := chunk["error"].(map[string]any)
	if !ok {
		t.Fatalf("error should be an object: %v", chunk)
	}
	if e["message"] != "boom" || e["type"] != "api_error" {
		t.Errorf("error = %v", e)
	}
	if code, ok := e["code"]; !ok || code != nil {
		t.Errorf("code should be null: %v", e)
	}
	if param, ok := e["param"]; !ok || param != nil {
		t.Errorf("param should be null: %v", e)
	}

	// 来源参数保留形状，但信封内不携带 agent_name
	buf.Reset()
	if err := w.WriteError(delegatedSrc, "", "boom"); err != nil {
		t.Fatal(err)
	}
	raw := buf.String()
	if strings.Contains(raw, "agent_name") {
		t.Errorf("agent_name should be omitted from error envelope: %s", raw)
	}
	if !strings.Contains(raw, `"error":{"message":"boom","type":"api_error","param":null,"code":null}`) {
		t.Errorf("unexpected error envelope: %s", raw)
	}
}

func TestSSEWriter_DoneUnchanged(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
	if err := w.WriteDone(); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != "data: [DONE]\n\n" {
		t.Errorf("WriteDone output = %q", got)
	}
}

// TestSSEWriter_AgentNameInjection 表驱动覆盖各 Write* 方法的 agent_name 注入逻辑：
//   - 来源带 ChatID（被委派执行）时 JSON 必含 "agent_name":"..."
//   - 来源为零值（顶层执行者）时 JSON 必无 agent_name 键
//   - 同时验证各方法特有的 payload 关键字段（避免笔误漏测）
//
// WriteError 不在表内：其 data 负载是 errbody 错误信封，不再携带 agent_name。
func TestSSEWriter_AgentNameInjection(t *testing.T) {
	cases := []struct {
		name     string
		write    func(w *SSEWriter, src EventSource) error
		mustHave string // 该方法 payload 必含的关键字段（非 agent_name）
	}{
		{
			name:     "thinking",
			write:    func(w *SSEWriter, a EventSource) error { return w.WriteThinking(a, "x") },
			mustHave: `"reasoning_content":"x"`,
		},
		{
			name:     "message",
			write:    func(w *SSEWriter, a EventSource) error { return w.WriteMessage(a, "hi") },
			mustHave: `"content":"hi"`,
		},
		{
			name: "tool_calls",
			write: func(w *SSEWriter, a EventSource) error {
				return w.WriteToolCalls(a, []ToolCall{{ID: "tc_1", Type: "function"}})
			},
			mustHave: `"tool_calls"`,
		},
		{
			name:     "finish",
			write:    func(w *SSEWriter, a EventSource) error { return w.WriteFinish(a, "stop") },
			mustHave: `"finish_reason":"stop"`,
		},
		{
			name: "tool_result",
			write: func(w *SSEWriter, a EventSource) error {
				return w.WriteToolResult(a, "tc_1", "fs.read", "ok", false)
			},
			mustHave: `"tool_call_id":"tc_1"`,
		},
	}

	for _, c := range cases {
		t.Run(c.name+"/with_agent", func(t *testing.T) {
			buf := &bufFlusher{}
			w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
			if err := c.write(w, delegatedSrc); err != nil {
				t.Fatal(err)
			}
			s := buf.String()
			if !strings.Contains(s, `"agent_name":"db-agent"`) {
				t.Errorf("missing agent_name: %s", s)
			}
			if !strings.Contains(s, c.mustHave) {
				t.Errorf("missing %s: %s", c.mustHave, s)
			}
			// agent_name 必须位于 delta 内
			if got := chunkDelta(t, decodeChunk(t, s))["agent_name"]; got != "db-agent" {
				t.Errorf("delta.agent_name = %v, want db-agent", got)
			}
		})

		t.Run(c.name+"/without_agent", func(t *testing.T) {
			buf := &bufFlusher{}
			w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
			if err := c.write(w, EventSource{}); err != nil {
				t.Fatal(err)
			}
			s := buf.String()
			if strings.Contains(s, "agent_name") {
				t.Errorf("agent_name should be omitted: %s", s)
			}
			if !strings.Contains(s, c.mustHave) {
				t.Errorf("missing %s: %s", c.mustHave, s)
			}
		})
	}
}

// TestSSEWriter_SetModel SetModel 设定顶层执行实际使用的模型，
// 之后顶层事件的 model 反映新值；空串为 no-op。
func TestSSEWriter_SetModel(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)

	w.SetModel("deepseek-r1")
	if err := w.WriteMessage(EventSource{}, "x"); err != nil {
		t.Fatal(err)
	}
	if got := decodeChunk(t, buf.String())["model"]; got != "deepseek-r1" {
		t.Errorf("after SetModel chunk model = %v, want deepseek-r1", got)
	}

	// 空串为 no-op，保持上一次设置
	buf.Reset()
	w.SetModel("")
	if err := w.WriteMessage(EventSource{}, "x"); err != nil {
		t.Fatal(err)
	}
	if got := decodeChunk(t, buf.String())["model"]; got != "deepseek-r1" {
		t.Errorf("after SetModel(\"\") chunk model = %v, want deepseek-r1 (no-op)", got)
	}
}

func TestSSEWriter_OrdinaryChunkHasNullUsage(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
	if err := w.WriteMessage(EventSource{}, "hi"); err != nil {
		t.Fatal(err)
	}
	chunk := decodeChunk(t, buf.String())
	u, ok := chunk["usage"]
	if !ok || u != nil {
		t.Fatalf("usage should be present and null, got %v (present=%v)", u, ok)
	}
}

func TestSSEWriter_WriteUsage(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, true)
	if err := w.WriteUsage(TokenUsage{Prompt: 120, Completion: 45, Total: 165}); err != nil {
		t.Fatal(err)
	}
	raw := buf.String()
	if !strings.Contains(raw, `"choices":[]`) {
		t.Fatalf("choices must serialize as []: %s", raw)
	}
	chunk := decodeChunk(t, raw)
	if chunk["id"] != "chat" || chunk["object"] != "chat.completion.chunk" || chunk["created"] != float64(1760947200) || chunk["model"] != "qwen-max" {
		t.Errorf("envelope = %v", chunk)
	}
	u := chunk["usage"].(map[string]any)
	if u["prompt_tokens"] != float64(120) || u["completion_tokens"] != float64(45) || u["total_tokens"] != float64(165) {
		t.Errorf("usage = %v", u)
	}
	if len(u) != 3 {
		t.Errorf("usage must have exactly 3 keys: %v", u)
	}
}

func TestSSEWriter_WriteUsageModelFollowsSetModel(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 0, true)
	w.SetModel("solo-model")
	if err := w.WriteUsage(TokenUsage{1, 1, 2}); err != nil {
		t.Fatal(err)
	}
	if got := decodeChunk(t, buf.String())["model"]; got != "solo-model" {
		t.Errorf("model = %v, want solo-model", got)
	}
}

func TestSSEWriter_ErrorHasNoUsage(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "m", 0, false)
	if err := w.WriteError(EventSource{}, "", "boom"); err != nil {
		t.Fatal(err)
	}
	chunk := decodeChunk(t, buf.String())
	if _, ok := chunk["usage"]; ok {
		t.Errorf("error event must not carry usage: %v", chunk)
	}
}

// TestSSEWriter_ChunkHasTopLevelSessionID 任何普通 chunk 顶层都带 session_id（项目扩展字段）。
func TestSSEWriter_ChunkHasTopLevelSessionID(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "s1", "chat", 1, "qwen-max", 1760947200, false)
	if err := w.WriteMessage(EventSource{}, "hi"); err != nil {
		t.Fatal(err)
	}
	chunk := decodeChunk(t, buf.String())
	if got := chunk["session_id"]; got != "s1" {
		t.Errorf("session_id = %v, want s1", got)
	}
	if !strings.Contains(buf.String(), `"session_id":"s1"`) {
		t.Errorf("raw output missing session_id: %s", buf.String())
	}
}

// TestSSEWriter_UsageOnlyWhenIncludeUsage 仅当 includeUsage 为 true 时下发 usage chunk。
func TestSSEWriter_UsageOnlyWhenIncludeUsage(t *testing.T) {
	t.Run("disabled", func(t *testing.T) {
		buf := &bufFlusher{}
		w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
		if err := w.WriteUsage(TokenUsage{Prompt: 1, Completion: 2, Total: 3}); err != nil {
			t.Fatal(err)
		}
		if got := buf.String(); got != "" {
			t.Errorf("WriteUsage should write nothing when includeUsage=false, got %q", got)
		}
	})

	t.Run("enabled", func(t *testing.T) {
		buf := &bufFlusher{}
		w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, true)
		if err := w.WriteUsage(TokenUsage{Prompt: 1, Completion: 2, Total: 3}); err != nil {
			t.Fatal(err)
		}
		raw := buf.String()
		if n := strings.Count(raw, `"usage":{`); n != 1 {
			t.Fatalf("usage chunk count = %d, want 1: %s", n, raw)
		}
		if !strings.Contains(raw, `"choices":[]`) {
			t.Errorf("usage chunk choices must be []: %s", raw)
		}
	})
}

// TestSSEWriter_ErrorUsesAPIErrorAndEnvelope WriteError 的 data 行为 OpenAI 错误信封，
// type 为 api_error，param/code 为 null。
func TestSSEWriter_ErrorUsesAPIErrorAndEnvelope(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
	if err := w.WriteError(EventSource{}, "", "boom"); err != nil {
		t.Fatal(err)
	}
	raw := buf.String()
	want := `data: {"error":{"message":"boom","type":"api_error","param":null,"code":null}}` + "\n\n"
	if raw != want {
		t.Errorf("WriteError output = %q, want %q", raw, want)
	}
}

// TestSSEWriter_WriteErrorCode 错误码写入信封：非空 code 原样序列化，空 code 保持 null。
func TestSSEWriter_WriteErrorCode(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
	if err := w.WriteError(EventSource{}, "llm_unavailable", "模型服务暂时不可用"); err != nil {
		t.Fatal(err)
	}
	raw := buf.String()
	for _, want := range []string{
		`"code":"llm_unavailable"`,
		`"type":"api_error"`,
		`"message":"模型服务暂时不可用"`,
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("error envelope missing %s: %s", want, raw)
		}
	}

	buf.Reset()
	if err := w.WriteError(EventSource{}, "", "boom"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"code":null`) {
		t.Errorf("empty code should serialize to null: %s", buf.String())
	}
}

// 来源带 ChatID 时 delta 携带执行者与两级执行 ID，chunk.model 取来源的模型。
func TestSSEWriter_DelegatedChunkCarriesIDs(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
	src := EventSource{AgentName: "coder", ChatID: "chat_1_aaaa_coder", ParentChatID: "chat", Model: "deepseek-r1"}
	if err := w.WriteMessage(src, "x"); err != nil {
		t.Fatal(err)
	}
	chunk := decodeChunk(t, buf.String())
	if chunk["model"] != "deepseek-r1" {
		t.Errorf("chunk.model = %v, want deepseek-r1", chunk["model"])
	}
	if chunk["id"] != "chat" {
		t.Errorf("chunk.id = %v, want the top-level chat", chunk["id"])
	}
	delta := chunkDelta(t, chunk)
	for k, want := range map[string]any{"agent_name": "coder", "chat_id": "chat_1_aaaa_coder", "parent_chat_id": "chat", "content": "x"} {
		if delta[k] != want {
			t.Errorf("delta[%s] = %v, want %v", k, delta[k], want)
		}
	}
}

// 顶层执行者的事件不带 agent_name、chat_id、parent_chat_id，即使来源写了 AgentName。
func TestSSEWriter_TopLevelChunkHasNoIDs(t *testing.T) {
	for _, src := range []EventSource{{}, {AgentName: "coder", Model: "other"}} {
		buf := &bufFlusher{}
		w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
		if err := w.WriteMessage(src, "x"); err != nil {
			t.Fatal(err)
		}
		delta := chunkDelta(t, decodeChunk(t, buf.String()))
		for _, k := range []string{"agent_name", "chat_id", "parent_chat_id"} {
			if _, ok := delta[k]; ok {
				t.Errorf("src %+v: delta carries %s: %v", src, k, delta)
			}
		}
	}
}

// 被委派来源未带模型时回落到 SetModel 设定的顶层模型。
func TestSSEWriter_DelegatedChunkModelFallsBackToTopLevel(t *testing.T) {
	buf := &bufFlusher{}
	w := NewSSEWriter(buf, "sess", "chat", 1, "qwen-max", 1760947200, false)
	w.SetModel("top-model")
	if err := w.WriteMessage(delegatedSrc, "x"); err != nil {
		t.Fatal(err)
	}
	if got := decodeChunk(t, buf.String())["model"]; got != "top-model" {
		t.Errorf("chunk.model = %v, want top-model", got)
	}
}

// SetModel 与写出并发进行时无数据竞争（需 -race）。
func TestSSEWriter_SetModelConcurrent(t *testing.T) {
	w := NewSSEWriter(&bufFlusher{}, "sess", "chat", 1, "qwen-max", 1760947200, true)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				w.SetModel("m")
				_ = w.topLevelModel()
			}
		}()
	}
	wg.Wait()
	if got := w.topLevelModel(); got != "m" {
		t.Errorf("top-level model = %q, want m", got)
	}
}

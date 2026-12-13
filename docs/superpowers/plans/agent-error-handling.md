# Agent 运行时错误处理实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 MCP 工具错误、未知工具、非法参数从"终止整轮"改为"以工具结果回传模型并按 MCP 熔断"，同时让终止类错误带错误码明确终止，实现设计文档《Agent 运行时错误处理设计文档》的全部处置规则。

**Architecture:** 新增 `internal/toolerr` 承载 `groot_tool_error` 信封；`internal/mcp` 用 mcp-go 客户端自建 `InvokableTool`，区分 `IsError`、传输错误、超时与工具不存在，并实现请求级熔断；`internal/agent` 增加终止判定类型 `RunError`（类型优先、文本兜底），引擎识别信封并登记步骤失败，执行器把错误码写进终止事件与会话记录。

**Tech Stack:** Go、CloudWeGo eino v0.9.23（adk/compose/tool）、mcp-go v1.6.0、eino-contrib/jsonschema v1.0.3、zap、Hertz。

**Spec:** `docs/superpowers/specs/agent-error-handling-design.md`

## Global Constraints

- 所有开发直接在 `master` 工作区进行，禁止创建分支或 worktree。
- 禁止自动 `git commit`。每个任务结束时用悬空快照记录工作区状态：`git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "task N: <名称>"`（不移动 HEAD、不改分支；要求的输出是快照 commit id）。
- 单元测试与源码同目录（`internal/<pkg>/*_test.go`），运行 `go test ./internal/<pkg>/... -v`；不新增测试目录或测试框架。
- 工具错误信封固定 `type = "groot_tool_error"`，`detail` 上限 4096 个字符，超出截断并标注。
- MCP 配置新增字段的 JSON 名固定为 `timeout_seconds`、`error_policy`、`max_consecutive_failures`；缺省值分别为 60、`report`、2。
- 面向用户的终止文案不暴露堆栈或原始内部错误。
- 新增/修改标识符沿用既有命名：`tenant_id`/`TenantID`/`tenant_id` 风格保持一致；本功能沿用 `mcp_name`、`tool_name`、`code`、`duration_ms` 日志字段。
- 每次新增/修改 `internal/` 包代码都必须有配套 Go 单元测试，测试通过后才记录快照。

## Review Focus

1. 请求上下文仍存活、仅单次调用超时：必须产出 `tool_timeout`，不能被当成取消（Task 4）。
2. 工具结果文本恰好是含 `type`/`code` 的 JSON 但不是本设计信封：不得被标记为失败步骤（Task 8）。
3. 熔断状态不得跨请求泄漏：请求 A 打开的熔断在请求 B 中必须复位（Task 3、Task 5）。
4. `error_policy: abort` 下错误必须作为终止事件带 code 到达客户端，不得被当成普通工具结果吞掉（Task 8）。
5. 被委派执行步数耗尽：必须返回带"未完成"标注的 `delegation_*` 工具结果，且子执行记录为 failed，不得记为成功（Task 11）。

---

### Task 1: 工具错误信封包

**Files:**
- Create: `internal/toolerr/toolerr.go`
- Test: `internal/toolerr/toolerr_test.go`

**Interfaces:**
- Consumes: 无。
- Produces:
  - `const EnvelopeType = "groot_tool_error"`、`const MaxDetailRunes = 4096`
  - 错误码：`CodeToolExecutionError = "tool_execution_error"`、`CodeToolTimeout = "tool_timeout"`、`CodeToolUnavailable = "tool_unavailable"`、`CodeToolNotFound = "tool_not_found"`、`CodeToolArgumentsInvalid = "tool_arguments_invalid"`
  - `type Envelope struct { Type, Code, Message, Detail string }`（JSON 标签 `type`、`code`、`message`、`detail,omitempty`）
  - `func New(code, message, detail string) Envelope`
  - `func (e Envelope) JSON() string`
  - `func Parse(content string) (Envelope, bool)`

- [ ] **Step 1: 写失败测试**

```go
package toolerr

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNew_JSONRoundTrip(t *testing.T) {
	e := New(CodeToolExecutionError, "读取失败", "permission denied")
	var got map[string]string
	if err := json.Unmarshal([]byte(e.JSON()), &got); err != nil {
		t.Fatalf("JSON 不是合法对象: %v", err)
	}
	if got["type"] != EnvelopeType || got["code"] != CodeToolExecutionError ||
		got["message"] != "读取失败" || got["detail"] != "permission denied" {
		t.Fatalf("got %+v", got)
	}
	if parsed, ok := Parse(e.JSON()); !ok || parsed.Code != CodeToolExecutionError || parsed.Message != "读取失败" {
		t.Fatalf("Parse round trip failed: %+v ok=%v", parsed, ok)
	}
}

func TestNew_TruncatesDetail(t *testing.T) {
	detail := strings.Repeat("错", MaxDetailRunes+100)
	e := New(CodeToolUnavailable, "不可用", detail)
	if n := len([]rune(e.Detail)); n > MaxDetailRunes {
		t.Fatalf("detail runes = %d, want <= %d", n, MaxDetailRunes)
	}
	if !strings.Contains(e.Detail, "已截断") {
		t.Fatalf("detail 缺少截断标注: %q", e.Detail)
	}
}

func TestParse_RejectsForeignJSON(t *testing.T) {
	for _, s := range []string{`{"type":"other","code":"x"}`, `{"code":"tool_timeout"}`, `not json`, `""`} {
		if _, ok := Parse(s); ok {
			t.Errorf("Parse(%q) = ok, want false", s)
		}
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/toolerr/... -v`
Expected: 编译失败，`undefined: New` 等。

- [ ] **Step 3: 实现 `internal/toolerr/toolerr.go`**

`New` 对 `Message`、`Detail` 均做 rune 截断（`Detail` 用 `MaxDetailRunes`，截断后追加 `…（已截断）`）；`JSON` 用 `encoding/json` 序列化，失败时返回手工拼接的最小对象；`Parse` 先 `json.Unmarshal`，要求 `Type == EnvelopeType` 且 `Code != ""`，否则 `false`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/toolerr/... -v`
Expected: PASS（3 个测试）。

- [ ] **Step 5: 记录悬空快照**

```bash
git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "task 1: tool error envelope"
```

---

### Task 2: MCP 配置错误处理字段

**Files:**
- Modify: `internal/mcp/config.go`
- Test: `internal/mcp/config_test.go`（新建）

**Interfaces:**
- Consumes: 无。
- Produces:
  - `MCPConfig` 新增字段：`TimeoutSeconds int `json:"timeout_seconds,omitempty"``、`ErrorPolicy string `json:"error_policy,omitempty"``、`MaxConsecutiveFailures *int `json:"max_consecutive_failures,omitempty"``
  - 常量：`ErrorPolicyReport = "report"`、`ErrorPolicyAbort = "abort"`、`DefaultTimeoutSeconds = 60`、`DefaultMaxConsecutiveFailures = 2`
  - 方法：`func (c *MCPConfig) CallTimeout() time.Duration`、`func (c *MCPConfig) Policy() string`、`func (c *MCPConfig) FailureThreshold() int`、`func (c *MCPConfig) Validate() error`

- [ ] **Step 1: 写失败测试**

```go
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
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/mcp/... -run TestMCPConfig -v`
Expected: 编译失败或断言失败（字段不存在）。

- [ ] **Step 3: 实现字段与方法**

`FailureThreshold`：指针为 nil 返回 2，非 nil 返回其值（0 合法，表示不熔断）。`Policy`：空串返回 `report`，其余原样返回。`CallTimeout`：`<=0` 返回 60s。`Validate`：`error_policy` 只接受空串/`report`/`abort`；`timeout_seconds < 0`、`max_consecutive_failures != nil && *ptr < 0` 报错；错误信息包含字段名。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/mcp/... -run TestMCPConfig -v`
Expected: PASS。

- [ ] **Step 5: 记录悬空快照**

```bash
git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "task 2: mcp error policy config"
```

---

### Task 3: 请求级熔断状态

**Files:**
- Create: `internal/mcp/breaker.go`
- Test: `internal/mcp/breaker_test.go`

**Interfaces:**
- Consumes: 无。
- Produces:
  - `type RequestState struct`（内部 `mu sync.Mutex`、`failures map[string]int`、`open map[string]bool`）
  - `func WithRequestState(ctx context.Context) context.Context`
  - `func RequestStateFrom(ctx context.Context) *RequestState`（不存在返回 nil）
  - `func (s *RequestState) IsOpen(mcpName string) bool`
  - `func (s *RequestState) MarkFailure(mcpName string, threshold int)`
  - `func (s *RequestState) MarkSuccess(mcpName string)`

- [ ] **Step 1: 写失败测试**

```go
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
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/mcp/... -run TestRequestState -v`
Expected: 编译失败，`undefined: RequestState`。

- [ ] **Step 3: 实现 `breaker.go`**

`MarkFailure`：`threshold <= 0` 或 `s == nil` 直接返回；`failures`/`open` 两个 map 在使用时惰性初始化（零值 `RequestState{}` 可直接用）；`failures[name]++`；`>= threshold` 时 `open[name] = true`。`MarkSuccess`：删除连续计数，不改 `open`。`WithRequestState` 用私有 key 存入新实例。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/mcp/... -run TestRequestState -v`
Expected: PASS。

- [ ] **Step 5: 记录悬空快照**

```bash
git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "task 3: request scoped mcp breaker"
```

---

### Task 4: MCP 自有工具适配器

**Files:**
- Create: `internal/mcp/tool.go`
- Test: `internal/mcp/tool_test.go`

**Interfaces:**
- Consumes: Task 1 的 `toolerr`、Task 2 的配置方法、Task 3 的 `RequestStateFrom`。
- Produces:
  - `type toolCaller interface { CallTool(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) }`（`client.MCPClient` 满足）
  - `type AbortError struct { Code, Message, Detail string }`，`func (e *AbortError) Error() string` 返回 `Message`
  - `func newMCPTool(name string, cli toolCaller, cfg *MCPConfig, info *schema.ToolInfo, headers http.Header, available []string, log *logger.Logger) *mcpTool`
  - `type mcpTool struct` 实现 `tool.InvokableTool`（`Info`/`InvokableRun`）
  - `func isToolNotFound(err error) bool`

- [ ] **Step 1: 写失败测试**

测试用假客户端：

```go
type fakeCaller struct {
	calls int
	fn    func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error)
}

func (f *fakeCaller) CallTool(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	f.calls++
	return f.fn(ctx, req)
}
```

用例（`invoke` 辅助函数：构造 `MCPConfig`、`schema.ToolInfo{Name:"t"}`，调 `InvokableRun(context.Background(), `{}`)`）：

| 测试 | 假客户端行为 | 断言 |
|------|--------------|------|
| `TestMCPTool_Success` | 返回 `mcp.NewToolResultText("ok")` | 返回文本 JSON 可被 json.Unmarshal，`error == nil` |
| `TestMCPTool_IsErrorEnvelope` | 返回 `mcp.NewToolResultError("permission denied")` | 返回串 `toolerr.Parse` 成功，code=`tool_execution_error`，message 含 `permission denied`，`error == nil`；`RequestState.IsOpen` 为 false |
| `TestMCPTool_TransportError` | 返回 `errors.New("connection refused")` | 信封 code=`tool_unavailable`，`error == nil` |
| `TestMCPTool_Timeout` | 阻塞到 `ctx.Done()` 后返回 `ctx.Err()` | 信封 code=`tool_timeout`，耗时 < 2s |
| `TestMCPTool_RequestCanceled` | 同阻塞；调用前先 `cancel()` | 返回 `context.Canceled` 错误、空结果，不产生信封 |
| `TestMCPTool_ToolNotFound` | 返回 `fmt.Errorf("tool t: %w", mcp.ErrInvalidParams)`（消息含 `not found`） | 信封 code=`tool_not_found`，message 含可用工具名 `other` |
| `TestMCPTool_BreakerOpensAndShortCircuits` | 前两次 transport error，第三次应不调用 | `MaxConsecutiveFailures: intPtr(1)` 时第二次返回 `tool_unavailable` 且 `fake.calls == 1`；message 含 `不要再调用` |
| `TestMCPTool_AbortPolicy` | 返回 `mcp.NewToolResultError("boom")` | `InvokableRun` 返回 error；`errors.As` 得到 `*AbortError` 且 `Code == tool_execution_error` |
| `TestIsToolNotFound` | 表驱动：`ErrInvalidParams`+`not found`、`ErrMethodNotFound`、普通错误 | 前两者 true，普通 false |

超时测试把 `cfg.TimeoutSeconds` 设为 1；其他用例设 60。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/mcp/... -run 'TestMCPTool|TestIsToolNotFound' -v`
Expected: 编译失败，`undefined: newMCPTool`。

- [ ] **Step 3: 实现 `tool.go`**

`InvokableRun` 顺序（严格按此顺序，保证取消优先于一切）：

1. `ctx.Err() != nil` → `return "", ctx.Err()`。
2. `state := RequestStateFrom(ctx)`；`state.IsOpen(t.mcpName)` → 返回 `tool_unavailable` 信封，message 含"该 MCP 本次请求已不可用，不要再调用该工具"。
3. `callCtx, cancel := context.WithTimeout(ctx, t.timeout)`；`cli.CallTool(callCtx, mcp.CallToolRequest{Params: mcp.CallToolParams{Name: t.info.Name, Arguments: json.RawMessage(args)}})`；`args` 为空时用 `{}`。
4. `err != nil`：
   - `ctx.Err() != nil` → `return "", ctx.Err()`；
   - `isToolNotFound(err)` → `tool_not_found` 信封（message 附 `available` 列表），不计熔断；
   - `callCtx.Err() != nil` → `state.MarkFailure`；`tool_timeout` 信封；
   - 其他 → `state.MarkFailure`；`tool_unavailable` 信封（message 含 "本次不可用"）。
   - 以上信封在 `t.policy == ErrorPolicyAbort` 时改为 `return "", &AbortError{...}`。
5. 成功：`state.MarkSuccess`；`result.IsError` → 提取所有 `mcp.TextContent.Text` 以换行连接作为 message（为空时用 `工具 <name> 执行失败`），detail 为 `json.Marshal(result)`；返回 `toolerr.New(CodeToolExecutionError, message, detail).JSON()`（abort 策略返回 `*AbortError`）。
6. 成功且非 isError：`json.Marshal(result)` 作为工具结果返回；序列化失败返回 `tool_unavailable` 信封。

日志：传输失败与熔断打开用 `Error`，业务 `isError` 用 `Warn`，字段 `mcp_name`、`tool_name`、`code`、`duration_ms`（用 `time.Since`）。

`isToolNotFound`：`errors.Is(err, mcp.ErrMethodNotFound)` 为 true；或 `errors.Is(err, mcp.ErrInvalidParams)` 且小写消息含 `not found` 或 `unknown tool`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/mcp/... -run 'TestMCPTool|TestIsToolNotFound' -v`
Expected: PASS（9 个测试）。

- [ ] **Step 5: 记录悬空快照**

```bash
git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "task 4: own mcp invokable tool adapter"
```

---

### Task 5: Manager 集成自有适配器与请求状态注入

**Files:**
- Modify: `internal/mcp/manager.go`（`Load`、删除 `mcpp` 依赖）
- Modify: `internal/agent/executor.go`（`Execute` 中注入请求状态）
- Test: `internal/mcp/manager_e2e_test.go`（复用现有 e2e）、`internal/mcp/manager_test.go`

**Interfaces:**
- Consumes: Task 2 配置、Task 3 `WithRequestState`、Task 4 `newMCPTool`/`AbortError`。
- Produces:
  - `func (m *Manager) listTools(ctx context.Context, cli client.MCPClient, cfg *MCPConfig, headers http.Header) ([]tool.BaseTool, []ToolDefinition, error)`（私有）
  - `Manager.Load` 在读取配置后先 `cfg.Validate()`，失败时 `m.Register(&config, nil, err.Error())` 并返回 nil（启动期隔离）。
  - `Manager.GetTools` 返回自建工具。
  - 执行器在 `ctx, cancel := context.WithCancel(...)` 之后追加 `ctx = mcp.WithRequestState(ctx)`。

- [ ] **Step 1: 写失败测试**

在 `manager_test.go` 增加：

```go
func TestManager_InvalidErrorPolicyIsolation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.json")
	cfg := `{"name":"bad","type":"stdio","command":"/nonexistent","isActive":true,"error_policy":"ignore"}`
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewManager(logger.NewNop())
	if err := m.Load(path); err != nil {
		t.Fatalf("Load returned error, want isolation: %v", err)
	}
	if got := m.GetError("bad"); !strings.Contains(got, "error_policy") {
		t.Fatalf("discovery error = %q, want error_policy", got)
	}
}
```

并在 e2e 中补一条：加载 stdio echo server 后取 `invokableTool(t, m, name)`，调用成功返回非空结果，`error == nil`（验证自建适配器与 Server 互通）。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/mcp/... -run 'TestManager_InvalidErrorPolicyIsolation' -v`
Expected: 失败（`error_policy` 未校验，Load 会尝试创建客户端并记录其他错误）。

- [ ] **Step 3: 实现集成**

- `Load`：解析 JSON 后立即 `if err := config.Validate(); err != nil { m.Register(&config, nil, err.Error()); return nil }`。
- 用 `m.listTools` 替换 `mcpp.GetTools`：`cli.ListTools(ctx, mcp.ListToolsRequest{Header: headers})`；按 `config.Tools` 白名单过滤；每个 `mcp.Tool` 用 `json.Marshal(t.InputSchema)` 再 `json.Unmarshal` 到 `*jsonschema.Schema` 构造 `schema.NewParamsOneOfByJSONSchema`；`newMCPTool(t.Name, cli, &config, info, headers, availableNames, m.logger)`，`availableNames` 为该 MCP 全部发现的工具名。
- `ToolDefinition` 由 `mcp.Tool` 转换：`Name`、`Description`、`InputSchema`（`json.Marshal` 后再 `json.Unmarshal` 到 `map[string]interface{}`）。
- 保留发现失败时关闭 `cli` 的行为；保留 `m.clients` 登记与 `m.einoTools` 按名存储。
- 删除 `mcpp` import；`go build ./...` 不得有未使用依赖。`go.mod` 中 `eino-ext/components/tool/mcp` 可保留（`go mod tidy` 若移除需单独确认不影响其他包）。
- `executor.Execute`：在 `ctx, cancel := context.WithCancel(logger.NewContext(...))` 之后加 `ctx = mcp.WithRequestState(ctx)`（`internal/agent` 已 import `internal/mcp`）。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/mcp/... -v && go test ./internal/agent/... -run TestExecutor -v`
Expected: 全部 PASS（含现有 stdio/SSE/streamable HTTP e2e）。

- [ ] **Step 5: 记录悬空快照**

```bash
git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "task 5: manager uses own mcp adapter"
```

---

### Task 6: 错误码贯通 SSE 与非流式响应

**Files:**
- Modify: `internal/agent/event_writer.go`（接口与 nop）
- Modify: `internal/agent/engine.go`（`ProgressCallback.WriteError` 签名）
- Modify: `internal/agent/sse.go`（`WriteError`）
- Modify: `internal/agent/aggregator.go`（记录 code）
- Modify: `internal/agent/executor.go`（调用处先传 `codeExecutionError`）
- Modify: `internal/api/handler/chat.go`（非流式 error 对象与 panic 路径）
- Test: `internal/agent/sse_test.go`、`internal/agent/aggregator_test.go`、`internal/api/handler/chat_test.go`

**Interfaces:**
- Consumes: 现有 `errbody`。
- Produces:
  - `EventWriter.WriteError(src EventSource, code, message string) error`
  - `ProgressCallback.WriteError func(src EventSource, code, message string) error`
  - `Aggregator.Result` 新增 `ErrorCode string`
  - `completionError` 新增 `Code string `json:"code,omitempty"``；`completionErrorOf(msg, code string) *completionError`
  - agent 包导出常量 `CodeExecutionError = "execution_error"`（Task 9 还会用到 `CodeAgentUnavailable`）

- [ ] **Step 1: 写失败测试**

- `sse_test.go`：`WriteError(EventSource{}, "llm_unavailable", "模型服务暂时不可用")` 后读输出，断言 `"code":"llm_unavailable"` 与 `"type":"api_error"`；`code` 为空时仍序列化为 `null`。
- `aggregator_test.go`：`WriteError(EventSource{}, "max_iterations_exceeded", "步数耗尽")` 后 `Result()` 的 `Error` 与 `ErrorCode` 均正确。
- `chat_test.go`：非流式失败响应中 `choices[0].message.error.code == "execution_error"`、`message == "..."`；成功响应无 `error` 字段。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/agent/... -run 'TestSSEWriter|TestAggregator' -v && go test ./internal/api/handler/... -run TestChat -v`
Expected: 编译失败（签名不匹配）。

- [ ] **Step 3: 实现签名与调用点**

- `SSEWriter.WriteError`：`errbody.New(message, errbody.TypeAPI, "", code).Bytes()`。
- `Aggregator`：新增 `errCode` 字段；`WriteError` 记录两者；`Result` 返回 `ErrorCode`。
- `executor.go:201` 临时调用 `events.WriteError(EventSource{}, codeExecutionError, runErr.Error())`（Task 9 再改为动态 code）。
- `chat.go` 两处 panic 路径传 `agent.CodeExecutionError`；非流式 `completionErrorOf(res.Error, res.ErrorCode)`；流式 error 事件已由执行器写出，不变。
- 更新所有实现与测试替身（`recordingWriter` 若定义 `WriteError`）以匹配新签名。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/agent/... ./internal/api/handler/... -v`
Expected: PASS。

- [ ] **Step 5: 记录悬空快照**

```bash
git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "task 6: error code on the wire"
```

---

### Task 7: 终止判定与 `RunError`

**Files:**
- Create: `internal/agent/run_error.go`
- Test: `internal/agent/run_error_test.go`

**Interfaces:**
- Consumes: `github.com/cloudwego/eino/adk`（`ErrExceedMaxIterations`）、`internal/llm` 的 `ErrModelNotFound`/`ErrModelDisabled`/`ErrNoDefaultModel`、Task 4 的 `mcp.AbortError`、Task 1 的 `toolerr` 码。
- Produces:
  - `type RunError struct { Code, Message string; Cause error }`，`Error() string` 返回 `Message`，`Unwrap() error` 返回 `Cause`
  - 常量：`CodeLLMUnavailable = "llm_unavailable"`、`CodeContextLengthExceeded = "context_length_exceeded"`、`CodeMaxIterationsExceeded = "max_iterations_exceeded"`、`CodeAgentUnavailable = "agent_unavailable"`；`CodeExecutionError` 已在 Task 6 定义，本任务直接复用，不重复声明
  - `func classifyTermination(ctx context.Context, err error) *RunError`：`ctx.Err() != nil` 返回 nil（按取消处理）；否则返回非 nil
  - `func isMaxIterations(err error) bool`
  - 用户文案常量：`msgLLMUnavailable = "模型服务暂时不可用，请稍后重试"`、`msgLLMTimeout = "模型响应超时，请稍后重试"`、`msgContextLength = "上下文过长，建议新开会话或减少引用内容"`、`msgMaxIterations = "已达到最大执行步数，任务未完成；已产出的内容已保留，可继续追问或拆分任务"`、`msgExecution = "执行失败，请稍后重试或联系管理员"`、`msgAgentUnavailable = "指定的 Agent 不存在或不可用"`

- [ ] **Step 1: 写失败测试**

表驱动 `TestClassifyTermination`：

| 输入 | 期望 code | message 断言 |
|------|-----------|--------------|
| `errors.Is` 链含 `adk.ErrExceedMaxIterations` | `max_iterations_exceeded` | 含 "最大执行步数" |
| `errors.Is` 链含 `llm.ErrNoDefaultModel` | `agent_unavailable` | 含 "Agent" |
| `context.DeadlineExceeded`（ctx 未取消） | `llm_unavailable` | 含 "超时" |
| `errors.New("401 Unauthorized")` | `llm_unavailable` | 含 "模型服务" |
| `errors.New("rate limit exceeded (429)")` | `llm_unavailable` | 含 "模型服务" |
| `errors.New("maximum context length is 128000 tokens")` | `context_length_exceeded` | 含 "上下文" |
| `&mcp.AbortError{Code: toolerr.CodeToolExecutionError, Message: "扣款失败"}` | `tool_execution_error` | `扣款失败` |
| `errors.New("boom")` | `execution_error` | 含 "执行失败" |

另测：`ctx` 已取消时 `classifyTermination` 返回 nil；`isMaxIterations` 对包装错误返回 true。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/agent/... -run 'TestClassifyTermination|TestIsMaxIterations' -v`
Expected: 编译失败。

- [ ] **Step 3: 实现分类（类型优先、文本兜底）**

顺序：`ctx.Err()` → nil；`errors.As(*mcp.AbortError)` → 用其 code/message，`Cause: err`；`isMaxIterations` → max；`errors.Is(err, llm.ErrModelNotFound|ErrModelDisabled|ErrNoDefaultModel)` → agent_unavailable；`errors.Is(err, context.DeadlineExceeded)` → llm_unavailable + 超时文案；文本兜底（全部小写比较）：含 `context length` / `maximum context` / `context_length_exceeded` / `too many tokens` / `prompt is too long` → context；含 `401`/`403`/`429`/`quota`/`rate limit`/`connection refused`/`dial tcp`/`no such host`/`timeout`/`unauthorized`/`invalid api key` → llm_unavailable；`errors.Is(err, adk.ErrExceedMaxIterations)` 或文本含 `exceeds max iterations` → max；其余 execution_error。原始错误放进 `Cause` 供日志记录。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/agent/... -run 'TestClassifyTermination|TestIsMaxIterations' -v`
Expected: PASS。

- [ ] **Step 5: 记录悬空快照**

```bash
git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "task 7: typed termination classification"
```

---

### Task 8: 引擎识别信封、abort 与终止事件

**Files:**
- Modify: `internal/agent/engine.go`（事件循环、`handleToolResult`、删除 `classifyRunError`/`actionForRunError`）
- Modify: `internal/agent/execution_tree.go`（新增 `FailOpenSteps`）
- Test: `internal/agent/engine_test.go`、`internal/agent/execution_tree_test.go`

**Interfaces:**
- Consumes: Task 1 `toolerr.Parse`、Task 7 `classifyTermination`、Task 4 `mcp.AbortError`、Task 6 `WriteError` 新签名。
- Produces:
  - 引擎事件循环：`event.Err != nil` 时若 `ctx.Err() != nil` 按取消结束；否则 `return nil, classifyTermination(ctx, event.Err)`。
  - `func (t *ExecutionTree) FailOpenSteps(chatID, code, message string)`：把该节点上 `StatusRunning` 且 `EndTime == nil` 的步骤置为 `StatusFailed`，补 `EndTime` 与 `Error{Code, Message}`。
  - `handleToolResult`：`toolerr.Parse(output)` 命中时 `StageFailure(chatID, toolCallID, env.Code, env.Message)` 后再 `FinishStep`。

- [ ] **Step 1: 写失败测试**

- `TestEngine_MCPEnvelopeMarksStepFailed`（engine_test 现有测试栈）：顶层模型先返回 `read_file` 工具调用，工具返回 `toolerr.New(CodeToolExecutionError, "读取失败", "").JSON()`，随后模型直接回答。断言：该 tool 的 SSE 事件 `isError == true`；会话记录中该步骤 `status=failed`、`error.code=tool_execution_error`；整轮 `StatusCompleted`。
- `TestEngine_ForeignJSONToolResultIsNotFailed`：工具结果返回 `{"type":"other","code":"x"}`，步骤应为 completed，`isError == false`。
- `TestEngine_AbortErrorTerminatesWithCode`：工具返回 `&mcp.AbortError{Code: toolerr.CodeToolExecutionError, Message: "扣款失败"}`；断言 `Run` 返回 `*RunError` 且 code、message 正确；`FailOpenSteps` 后记录中该步骤 failed。
- `TestExecutionTree_FailOpenSteps`：两步 running、一步 completed；调用后前两步 failed 且带错误，已完成的不变。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/agent/... -run 'TestEngine_(MCPEnvelope|ForeignJSON|AbortError)|TestExecutionTree_FailOpenSteps' -v`
Expected: 失败/编译失败。

- [ ] **Step 3: 实现**

- 事件循环中在返回错误前：若 `errors.As(event.Err, &abortErr)`，调用 `e.tree.FailOpenSteps(event.AgentName, abortErr.Code, abortErr.Message)` 并记录 ERROR 日志。
- 删除旧字符串分类函数 `classifyRunError`/`actionForRunError` 及 `runErrorKind`/`runErrorAction` 常量；同步删除 `engine_test.go` 中的 `TestClassifyRunError` 与 `TestActionForRunError`（约 495–535 行），其覆盖场景已由 Task 7 的 `TestClassifyTermination` 承接。
- `handleToolResult` 中解析信封并登记失败（信封 detail 不进步骤错误，只存 code/message）。
- 步骤失败日志用 `Warn`，字段 `code`、`tool_name`、`chat_id`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/agent/... -v`
Expected: PASS。

- [ ] **Step 5: 记录悬空快照**

```bash
git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "task 8: engine handles tool envelopes and abort"
```

---

### Task 9: Executor 使用终止原因并落库部分内容

**Files:**
- Modify: `internal/agent/executor.go`
- Test: `internal/agent/executor_test.go`

**Interfaces:**
- Consumes: Task 7 `RunError`/`CodeMaxIterationsExceeded`、Task 6 `WriteError` 新签名。
- Produces:
  - `Execute` 失败分支：`var re *RunError; if !errors.As(runErr, &re) { re = &RunError{Code: CodeExecutionError, Message: runErr.Error()} }`；`events.WriteError(EventSource{}, re.Code, re.Message)`；`task.Error = &TaskError{Code: re.Code, Message: re.Message}`。
  - Agent 不存在时构造 `&RunError{Code: CodeAgentUnavailable, Message: ...}`。
  - `result := ""`；当 `re.Code == CodeMaxIterationsExceeded` 时 `result = tree.Content(root)`；`tree.Finish(root, result, string(StatusFailed), task.Error, time.Now())`。

- [ ] **Step 1: 写失败测试**

- `TestExecutor_MaxIterationsKeepsPartialContent`：模型始终返回工具调用（用现有假模型构造触发 `MaxIterations`，或将 `React.MaxIterations` 设 1 并让模型首轮返回工具调用）；断言 `task.Status == StatusFailed`、`task.Error.Code == "max_iterations_exceeded"`、`task.Result` 含已产出正文；记录 `status=failed` 且 `result` 非空。
- `TestExecutor_LLMUnavailableLeavesResultEmpty`：假模型返回 `errors.New("connection refused")`；断言 code=`llm_unavailable`、`task.Result == ""`、记录 `result == ""`、error 事件 code 正确。
- `TestExecutor_ErrorEventCarriesCode`：`recordingWriter` 记录 error 事件的 code，断言与 `task.Error.Code` 一致。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/agent/... -run TestExecutor_(MaxIterations|LLMUnavailable|ErrorEventCarriesCode) -v`
Expected: 失败。

- [ ] **Step 3: 实现**

按 Interfaces 修改 `Execute`；`recordingWriter.WriteError` 同步记录 code。日志 ERROR 行加入 `code` 字段。用户可见 message 已由 `RunError.Message` 提供，直接写事件，不再拼前缀。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/agent/... -v`
Expected: PASS（含既有 executor 测试）。

- [ ] **Step 5: 记录悬空快照**

```bash
git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "task 9: executor persists termination code and partial content"
```

---

### Task 10: 未知工具纠正

**Files:**
- Modify: `internal/agent/agent_build.go`
- Test: `internal/agent/agent_build_test.go`

**Interfaces:**
- Consumes: `compose.ToolsNodeConfig.UnknownToolsHandler`、`tool.BaseTool.Info(ctx)`。
- Produces:
  - `func toolNames(ctx context.Context, tools []tool.BaseTool) []string`：逐个 `Info(ctx)`，跳过错误与空名，按出现顺序去重。
  - `func newUnknownToolsHandler(tools []tool.BaseTool, log *logger.Logger) func(ctx context.Context, name, input string) (string, error)`：
    - `ctx.Err() != nil` → `return "", ctx.Err()`；
    - 否则返回 `fmt.Sprintf("未知工具 %q。当前可用工具：%s。请从可用工具中选择，或直接回答用户，不要重复调用不存在的工具。", name, strings.Join(names, "、"))`；无工具时可用工具部分为 `（无）`；
    - 记 WARN 日志（`tool_name`、`code=tool_not_found`）。
  - `agent_build.go` 中 `ToolsNodeConfig` 追加 `UnknownToolsHandler: newUnknownToolsHandler(tools, scope.Log)`。

- [ ] **Step 1: 写失败测试**

用假工具（`Info` 返回固定名）：
- `TestNewUnknownToolsHandler_ReturnsAvailableList`：names 含 `read_file`、`search`，handler 返回串包含两者且 `err == nil`。
- `TestNewUnknownToolsHandler_CanceledContextReturnsErr`：取消 ctx 后调用，返回 `context.Canceled`。
- `TestToolNames_SkipsErroredInfo`：一个工具 `Info` 返回 error，不出现在列表。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/agent/... -run 'TestNewUnknownToolsHandler|TestToolNames' -v`
Expected: 编译失败。

- [ ] **Step 3: 实现**

按 Interfaces 实现；`log` 为 nil 时跳过日志。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/agent/... -run 'TestNewUnknownToolsHandler|TestToolNames' -v`
Expected: PASS。

- [ ] **Step 5: 记录悬空快照**

```bash
git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "task 10: unknown tool correction"
```

---

### Task 11: `call_agent` 入参错误与子执行终止降级

**Files:**
- Modify: `internal/agent/delegation.go`
- Modify: `internal/agent/run_error.go`（如需导出 `classifyChildFailure`）
- Test: `internal/agent/delegation_test.go`

**Interfaces:**
- Consumes: Task 1 `toolerr`、Task 7 `classifyTermination`/`isMaxIterations`。
- Produces:
  - `InvokableRun` 入参 JSON 非法时：`ctx.Err()` 非 nil → 返回 `ctx.Err()`；否则 `stageFailure(ctx, "", toolerr.CodeToolArgumentsInvalid, "call_agent 入参不是合法 JSON")`，返回 `toolerr.New(CodeToolArgumentsInvalid, "call_agent 入参不是合法 JSON，应形如 {\"agent_name\":\"...\",\"task\":\"...\"}。请修正后重试。", err.Error()).JSON(), nil`。
  - `runChild` 的执行失败分支（`agentTool.InvokableRun` 返回 error）：
    - 若 `isMaxIterations(err)`：`partial := tree.Content(childID)`；工具结果 = `failedFormat` 文案 + `"\n\n⚠️ 该次执行未完成，已产出但未完成的内容：\n" + partial`（partial 为空时省略该段）；`tree.Finish(childID, partial, "failed", &TaskError{Code: "max_iterations_exceeded", Message: ...})`；
    - 其他错误维持现有 `delegation_failed` 行为，但子记录 `TaskError.Code` 取 `classifyTermination(ctx, err).Code`（ctx 存活时非 nil），message 为面向用户文案；
    - 发起方 ctx 已取消的分支保持不变。

- [ ] **Step 1: 写失败测试**

- `TestDelegation_InvalidJSONReturnsToolResult`：`InvokableRun` 传 `{bad}`；断言返回串 `toolerr.Parse` 成功、code=`tool_arguments_invalid`，`error == nil`，且发起方步骤 `StageFailure` 已登记（用 `ExecutionTree` 断言 `FinishStep` 返回 true）。
- `TestDelegation_ChildMaxIterationsReturnsPartial`：子 Agent 模型持续返回工具调用直到步数耗尽（用现有假模型与 `MaxIterations: 1`）；断言 tool 结果含 "未完成"，子记录 `status=failed`、`error.code=max_iterations_exceeded`，父执行未终止。
- `TestDelegation_ChildLLMFailureReturnsDelegationFailed`：子模型返回连接错误；断言父继续、tool 结果为 `delegation_failed` 文案。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/agent/... -run 'TestDelegation_(InvalidJSON|ChildMaxIterations|ChildLLMFailure)' -v`
Expected: 失败。

- [ ] **Step 3: 实现**

修改 `delegationArgument` 解析失败分支与 `runChild` 的错误分支；`stageFailure` 的 code 统一取 `classifyTermination` 的结果（取消分支除外）。`fail()` 函数签名改为接收 `runErr error` 与 `partial string` 由调用点按 `isMaxIterations` 计算。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/agent/... -v`
Expected: PASS。

- [ ] **Step 5: 记录悬空快照**

```bash
git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "task 11: delegation argument and child termination handling"
```

---

### Task 12: 全量验证与日志检查

**Files:**
- Modify: 无（只跑验证；如发现遗漏按对应任务修正）
- Test: 现有全部 Go 单元测试

**Interfaces:**
- Consumes: Task 1–11 全部产出。
- Produces: 无新接口。

- [ ] **Step 1: 运行全量单元测试**

Run: `go test ./internal/... -v`
Expected: 全部 PASS。

- [ ] **Step 2: 逐条对照设计文档验收**

| 设计要求 | 验证点 |
|----------|--------|
| 1.3.2 MCP `isError` 回传不终止 | Task 4 `TestMCPTool_IsErrorEnvelope` + Task 8 `TestEngine_MCPEnvelopeMarksStepFailed` |
| 1.3.2 超时/断连降级并熔断 | Task 4 `TestMCPTool_Timeout`、`TestMCPTool_BreakerOpensAndShortCircuits` |
| 1.3.2 工具不存在不熔断 | Task 4 `TestMCPTool_ToolNotFound` |
| 1.3.2 未知工具/非法参数纠正 | Task 10、Task 11 `TestDelegation_InvalidJSONReturnsToolResult` |
| 1.3.2 终止类错误码 | Task 7、Task 9 |
| 1.3.3 信封 4096 截断 | Task 1 `TestNew_TruncatesDetail` |
| 1.3.4 配置三项与控制语义 | Task 2、Task 5 |
| 1.3.6 最大步数保留部分正文 | Task 9、Task 11 |
| 1.3.7 `error.code` 下发 | Task 6 |
| 1.3.8 日志字段 | Task 4、Task 8 的日志断言（用 `Capture` 或记录 logger 检查 `code`、`mcp_name`、`tool_name`） |

- [ ] **Step 3: 运行格式与构建检查**

Run: `gofmt -l internal/ && go build ./... && go vet ./internal/...`
Expected: `gofmt -l` 无输出；构建与 vet 通过。

- [ ] **Step 4: 记录最终悬空快照**

```bash
git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "task 12: full verification"
```


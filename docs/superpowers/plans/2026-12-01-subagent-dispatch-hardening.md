# 子 Agent 调度加固实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 消除空注册表下模型编造子 Agent 名导致的整轮失败，并让 `call_agent` 的可纠正失败与真正的运行失败各归其位。

**Architecture:** 三处改动：注册表增加 `HasEntries`，主 Agent 与 `/tools` 只在非空时暴露 `call_agent`；`CallAgentTool.InvokableRun` 把可纠正失败转成工具结果返回；引擎把 `NodeRunError` 映射为终止本轮并由 Executor 落库 `failed`。

**Tech Stack:** Go 1.x、cloudwego/eino v0.9.23、标准 `testing`。

**Spec:** `docs/superpowers/specs/2026-12-01-subagent-dispatch-hardening-design.md`

## Global Constraints

- 所有测试为 Go 单元测试，与源码同包；禁止新增测试工具或目录。
- 所有改动留在工作区，**不执行 git commit / push**；每个任务结束时用悬空快照记录工作区（见各任务最后一步）。
- 命名一致性：子 Agent 名单统一用 `SubAgentRegistry.Names()`；工具结果消息使用设计文档 1.3.2 的固定文案。
- 不改变 Solo 模式（`X-Agent-Name` 指向子 Agent）的行为；Solo 模式始终不挂 `call_agent`。
- Go 代码用 `gofmt` 格式化。

## Review Focus

- 父 ctx 取消时 `call_agent` 仍必须返回 error（不能被包装成工具结果）。
- 构建失败/执行失败路径必须释放 `tokenAccumulators` 登记，且 `memory != nil` 时写入 `failed` 子 ChatRecord。
- 空注册表时 `/tools` 与 Executor 的挂载判断一致，不能一个挂一个不挂。
- `NodeRunError` 终止后 Executor 的落库状态必须是 `failed`，且只写一条 error 事件。
- 已有 MCP 错误路径（`runErrMCP` → tool_result 继续）不受影响。

---

### Task 1: 空注册表不暴露 `call_agent`

**Files:**
- Modify: `internal/agent/subagent_registry.go`（`Get` 之后新增 `HasEntries`）
- Modify: `internal/agent/executor.go`（新增 `shouldMountCallAgent`，替换挂载条件）
- Modify: `internal/api/handler/tools.go`（`/tools` 的 `_builtin` 判断）
- Test: `internal/agent/subagent_registry_test.go`、`internal/agent/executor_test.go`、`internal/api/handler/tools_test.go`

**Interfaces:**
- Produces: `func (r *SubAgentRegistry) HasEntries() bool`
- Produces: `func shouldMountCallAgent(reg *SubAgentRegistry) bool`（agent 包内未导出，供 executor 与测试使用）

- [ ] **Step 1: 写失败测试 `TestSubAgentRegistry_HasEntries`**

在 `internal/agent/subagent_registry_test.go` 追加：

```go
func TestSubAgentRegistry_HasEntries(t *testing.T) {
	reg := NewRegistryForTest(1)
	if reg.HasEntries() {
		t.Fatal("empty registry must report no entries")
	}
	reg.SetEntryForTest("weather", &SubAgentEntry{Name: "weather"})
	if !reg.HasEntries() {
		t.Fatal("registry with one entry must report entries")
	}
	if err := reg.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if reg.HasEntries() {
		t.Fatal("closed registry must report no entries")
	}
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./internal/agent/ -run TestSubAgentRegistry_HasEntries -v`
Expected: FAIL，`reg.HasEntries undefined`

- [ ] **Step 3: 实现 `HasEntries`**

在 `internal/agent/subagent_registry.go` 的 `Get` 方法之后新增：

```go
// HasEntries 报告注册表是否有可调度的子 Agent。
// 空注册表不挂载 call_agent：eino 不会把工具错误回灌给模型，没有目标时
// 暴露该工具只会诱导模型编造名称并终止整轮对话。
func (r *SubAgentRegistry) HasEntries() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.entries) > 0
}
```

- [ ] **Step 4: 运行并通过**

Run: `go test ./internal/agent/ -run TestSubAgentRegistry_HasEntries -v`
Expected: PASS

- [ ] **Step 5: 写失败测试 `TestShouldMountCallAgent`**

在 `internal/agent/executor_test.go` 追加：

```go
func TestShouldMountCallAgent(t *testing.T) {
	if shouldMountCallAgent(nil) {
		t.Fatal("nil registry must not mount call_agent")
	}
	empty := NewRegistryForTest(1)
	if shouldMountCallAgent(empty) {
		t.Fatal("empty registry must not mount call_agent")
	}
	withEntry := NewRegistryForTest(1)
	withEntry.SetEntryForTest("weather", &SubAgentEntry{Name: "weather"})
	if !shouldMountCallAgent(withEntry) {
		t.Fatal("registry with entries must mount call_agent")
	}
}
```

- [ ] **Step 6: 运行并确认失败**

Run: `go test ./internal/agent/ -run TestShouldMountCallAgent -v`
Expected: FAIL，`shouldMountCallAgent undefined`

- [ ] **Step 7: 实现 helper 并替换挂载条件**

在 `internal/agent/executor.go` 新增：

```go
// shouldMountCallAgent 报告主 Agent 是否挂载 call_agent。
// 只有注册表非空时才挂载：没有任何可调度目标时，该工具只会诱导模型
// 编造子 Agent 名，而 eino 的工具错误会直接终止本轮 ReAct 图。
func shouldMountCallAgent(reg *SubAgentRegistry) bool {
	return reg != nil && reg.HasEntries()
}
```

把 `Executor.Execute` 编排分支中的 `if e.subAgentRegistry != nil {` 改为 `if shouldMountCallAgent(e.subAgentRegistry) {`，并同步更新该分支上方注释为「空注册表不挂 call_agent」。

- [ ] **Step 8: 更新 `/tools`**

在 `internal/api/handler/tools.go` 中把 `if requestedAgent == "" && h.registry != nil {` 改为：

```go
if requestedAgent == "" && h.registry != nil && h.registry.HasEntries() {
```

并把注释里的「registry 非 nil」改为「registry 非空」。

- [ ] **Step 9: 写 `/tools` 空注册表测试，并修现有测试**

在 `internal/api/handler/tools_test.go` 追加：

```go
// TestToolsHandler_EmptyRegistryHidesCallAgent 验证没有任何子 Agent 时，
// 主 Agent 不暴露 call_agent：与 Executor 的空注册表不挂载保持一致。
func TestToolsHandler_EmptyRegistryHidesCallAgent(t *testing.T) {
	h := NewToolsHandler(nil, agent.NewRegistryForTest(1), logger.NewNop())
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	h.Serve(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("expected 200, got %d", rc.Response.StatusCode())
	}
	var grouped map[string]types.ToolsGroup
	if err := json.Unmarshal(rc.Response.Body(), &grouped); err != nil {
		t.Fatalf("解析失败：%v body=%s", err, rc.Response.Body())
	}
	if _, ok := grouped["_builtin"]; ok {
		t.Fatalf("空注册表不应含 _builtin (call_agent)，实际 %+v", grouped)
	}
}
```

同时修改下列三个原本依赖「空注册表也出现 `_builtin`」的测试：在 `NewToolsHandler` 之前先 `SetEntryForTest` 一个条目：
`TestToolsHandler_MainAgentExposesCallAgent`、`TestToolsHandler_GrootHeaderEquivalentToOmit`、`TestToolsHandler_GroupCarriesMCPTypeAndDescription`。统一写法：

```go
reg := agent.NewRegistryForTest(1)
reg.SetEntryForTest("weather", &agent.SubAgentEntry{Name: "weather"})
h := NewToolsHandler(nil, reg, logger.NewNop()) // GroupCarries... 的 mgr 参数保持原值
```

- [ ] **Step 10: 运行相关测试**

Run: `go test ./internal/agent/ ./internal/api/handler/ -v`
Expected: PASS（若 `internal/api/handler` 依赖数据库而失败，单独运行 `-run 'TestToolsHandler'` 并记录原因）

- [ ] **Step 11: 悬空快照**

```bash
TMP_INDEX=$(mktemp -u); GIT_INDEX_FILE=$TMP_INDEX git add -A; TREE=$(GIT_INDEX_FILE=$TMP_INDEX git write-tree); SNAP=$(git commit-tree "$TREE" -m "snapshot: task 1 subagent mount gating"); rm -f "$TMP_INDEX"; echo "task1 snapshot=$SNAP"
```

---

### Task 2: `call_agent` 可纠正失败回灌为工具结果

**Files:**
- Modify: `internal/agent/call_agent.go`
- Test: `internal/agent/call_agent_test.go`

**Interfaces:**
- Produces（agent 包内未导出，供测试直接断言）：
  - `func unknownAgentToolResult(name string, names []string) string`
  - `func subagentUnavailableToolResult(name string, err error) string`
  - `func subagentRunFailedToolResult(name string, err error) string`
- Consumes: `SubAgentRegistry.Names()`、`tokenAccumulators.PopChild`、`saveChildChatRecord`（均为现有接口）

- [ ] **Step 1: 写失败测试（消息 helper + 行为）**

在 `internal/agent/call_agent_test.go` 追加/替换：

```go
func TestCallAgentTool_UnknownAgent(t *testing.T) {
	reg := NewRegistryForTest(2)
	reg.entries["alpha"] = newFakeEntry("alpha", &fakeAgentTool{result: "ok"})
	reg.entries["beta"] = newFakeEntry("beta", &fakeAgentTool{result: "ok"})
	tl := newTestCallAgentTool(reg, 100, 100)
	out, err := tl.InvokableRun(context.Background(), `{"agent_name":"translator","task":"do it"}`)
	if err != nil {
		t.Fatalf("unknown agent must be a tool result, got error: %v", err)
	}
	for _, want := range []string{"translator", "alpha", "beta", "不要再次调用 call_agent"} {
		if !strings.Contains(out, want) {
			t.Errorf("result missing %q: %q", want, out)
		}
	}
}

func TestCallAgentTool_UnknownAgentNoEntries(t *testing.T) {
	tl := newTestCallAgentTool(NewRegistryForTest(1), 100, 100)
	out, err := tl.InvokableRun(context.Background(), `{"agent_name":"translator","task":"t"}`)
	if err != nil {
		t.Fatalf("must be a tool result, got error: %v", err)
	}
	if !strings.Contains(out, "没有可用的子 Agent") {
		t.Errorf("result should say no agents are available: %q", out)
	}
}

func TestCallAgentTool_TaskTooLong(t *testing.T) {
	reg := NewRegistryForTest(2)
	reg.entries["fake"] = newFakeEntry("fake", &fakeAgentTool{result: "ok"})
	tool := newTestCallAgentTool(reg, 5, 100)
	out, err := tool.InvokableRun(context.Background(), `{"agent_name":"fake","task":"too long task"}`)
	if err != nil {
		t.Fatalf("task too long must be a tool result, got error: %v", err)
	}
	for _, want := range []string{"上限", "5", "13", "缩短"} {
		if !strings.Contains(out, want) {
			t.Errorf("result missing %q: %q", want, out)
		}
	}
}

func TestCallAgentTool_RunErrorBecomesToolResult(t *testing.T) {
	reg := NewRegistryForTest(2)
	reg.entries["fake"] = newFakeEntry("fake", &fakeAgentTool{err: errors.New("boom")})
	tool := newTestCallAgentTool(reg, 100, 100)
	out, err := tool.InvokableRun(context.Background(), `{"agent_name":"fake","task":"t"}`)
	if err != nil {
		t.Fatalf("subagent run failure must be a tool result, got error: %v", err)
	}
	for _, want := range []string{"fake", "执行失败", "boom"} {
		if !strings.Contains(out, want) {
			t.Errorf("result missing %q: %q", want, out)
		}
	}
}

func TestCallAgentTool_ParentCancelReturnsError(t *testing.T) {
	reg := NewRegistryForTest(1)
	reg.entries["slow"] = newFakeEntry("slow", &fakeAgentTool{sleep: time.Second})
	tool := newTestCallAgentTool(reg, 100, 100)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	_, err := tool.InvokableRun(ctx, `{"agent_name":"slow","task":"t"}`)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("parent cancellation must stay an error, got: %v", err)
	}
}
```

func TestCallAgentTool_BuildErrorBecomesToolResult(t *testing.T) {
	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("db open: %v", err)
	}
	t.Cleanup(func() { sqlxDB.Close() })
	models := llm.NewModelService(modeldb.New(sqlxDB, dialect))

	reg := NewRegistryForTest(1)
	// 无 testTool，空模型库 → BuildAgentTool 在 GetByName 失败
	reg.SetEntryForTest("broken", &SubAgentEntry{Name: "broken", Models: models})

	tool := newTestCallAgentTool(reg, 100, 100)
	out, err := tool.InvokableRun(context.Background(), `{"agent_name":"broken","task":"t"}`)
	if err != nil {
		t.Fatalf("build failure must be a tool result, got error: %v", err)
	}
	for _, want := range []string{"broken", "不可用"} {
		if !strings.Contains(out, want) {
			t.Errorf("result missing %q: %q", want, out)
		}
	}
}

同时把现有 `TestCallAgentTool_PropagatesErr` 删除（由 `TestCallAgentTool_RunErrorBecomesToolResult` 取代），并修改 `TestCallAgentTool_ExecTimeoutFires` 的断言：

```go
out, err := tool.InvokableRun(context.Background(), `{"agent_name":"fake","task":"t"}`)
if err != nil {
	t.Fatalf("exec timeout must be a tool result, got error: %v", err)
}
if !strings.Contains(out, "执行失败") {
	t.Errorf("timeout result should report failure: %q", out)
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./internal/agent/ -run 'TestCallAgentTool_(UnknownAgent|UnknownAgentNoEntries|TaskTooLong|RunErrorBecomesToolResult|BuildErrorBecomesToolResult|ParentCancelReturnsError|ExecTimeoutFires)' -v`
Expected: 至少 UnknownAgent / TaskTooLong / RunErrorBecomesToolResult / ExecTimeoutFires 因仍返回 error 而 FAIL

- [ ] **Step 3: 实现消息 helper**

在 `internal/agent/call_agent.go` 新增：

```go
// unknownAgentToolResult 把「名称未注册」转成模型可读的工具结果。
// 返回字符串而不是 error：eino 的工具 error 会终止整轮 ReAct 图，
// 模型没有机会换名字或改为直接回答。
func unknownAgentToolResult(name string, names []string) string {
	if len(names) == 0 {
		return fmt.Sprintf("未知的子 Agent %q。当前没有可用的子 Agent，请直接完成用户请求，不要调用 call_agent。", name)
	}
	return fmt.Sprintf("未知的子 Agent %q。当前可用的子 Agent：%s。请从可用列表中选择；若都不合适，请直接完成用户请求，不要再次调用 call_agent。", name, strings.Join(names, "、"))
}

func subagentUnavailableToolResult(name string, err error) string {
	return fmt.Sprintf("子 Agent %q 当前不可用：%v。请尝试其他子 Agent，或直接完成用户请求。", name, err)
}

func subagentRunFailedToolResult(name string, err error) string {
	return fmt.Sprintf("子 Agent %q 执行失败：%v。你可以简化 task 后重试、换用其他子 Agent，或直接完成用户请求。", name, err)
}
```

需要新增 `strings` import。测试文件需新增 `internal/db`、`internal/llm`、`internal/repo/memorydb` 三个 import（与 `executor_test.go` 的用法一致）。

- [ ] **Step 4: 改造 `InvokableRun`**

按下述语义改写（保持现有委托链路与累加器/记录调用）：

1. `Get` 失败：`return unknownAgentToolResult(input.AgentName, t.registry.Names()), nil`
2. task 超长：`return fmt.Sprintf("task 长度超过 %d 字符上限（实际 %d 字符），请缩短后重试。", t.maxTaskLen, len(input.Task)), nil`
3. `Acquire` 失败：保持返回 error。
4. `BuildAgentTool` 失败：
   - `aggregate := ChatAggregate{}`；`t.tokenAccumulators != nil` 时 `aggregate = t.tokenAccumulators.PopChild(t.parentChatID, input.AgentName, childChatID)`；
   - `t.memory != nil` 时 `t.saveChildChatRecord(childChatID, input, "", buildErr, startTime, time.Now(), aggregate)`；
   - `return subagentUnavailableToolResult(input.AgentName, buildErr), nil`
5. 执行结束后：先按现有顺序截断 `result`、`PopChild`、`saveChildChatRecord(childChatID, input, result, runErr, startTime, endTime, aggregate)`；然后：
   - `runErr != nil && ctx.Err() == nil` → `return subagentRunFailedToolResult(input.AgentName, runErr), nil`
   - 否则 → `return result, runErr`
6. JSON 反序列化失败保持返回 error（本次范围外）。

- [ ] **Step 5: 运行并通过**

Run: `go test ./internal/agent/ -run 'TestCallAgentTool' -v`
Expected: PASS

- [ ] **Step 6: 运行整个 agent 包**

Run: `go test ./internal/agent/ -v`
Expected: PASS

- [ ] **Step 7: 悬空快照**

```bash
TMP_INDEX=$(mktemp -u); GIT_INDEX_FILE=$TMP_INDEX git add -A; TREE=$(GIT_INDEX_FILE=$TMP_INDEX git write-tree); SNAP=$(git commit-tree "$TREE" -m "snapshot: task 2 call_agent tool-result errors"); rm -f "$TMP_INDEX"; echo "task2 snapshot=$SNAP"
```

---

### Task 3: `NodeRunError` 终止本轮并落库 `failed`

**Files:**
- Modify: `internal/agent/engine.go`
- Test: `internal/agent/engine_test.go`

**Interfaces:**
- Produces: `type runErrorAction int` 与 `func actionForRunError(kind runErrorKind) runErrorAction`（agent 包内未导出，供测试断言）
- Removes: `const AgentErrorToolName = "agent_error"`

- [ ] **Step 1: 写失败测试 `TestActionForRunError` 并更新分类测试**

在 `internal/agent/engine_test.go` 追加：

```go
func TestActionForRunError(t *testing.T) {
	cases := []struct {
		kind runErrorKind
		want runErrorAction
	}{
		{runErrMCP, runErrorMCPToolResult},
		{runErrFatalConn, runErrorAbortLLMConn},
		{runErrAgentFailed, runErrorAbortAgent},
		{runErrIgnored, runErrorContinue},
	}
	for _, c := range cases {
		if got := actionForRunError(c.kind); got != c.want {
			t.Errorf("actionForRunError(%v) = %v, want %v", c.kind, got, c.want)
		}
	}
}
```

把 `TestClassifyRunError` 中的 `runErrRecoverable` 改为 `runErrAgentFailed`，并删除 `TestAgentErrorToolName`。

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./internal/agent/ -run 'TestActionForRunError|TestClassifyRunError' -v`
Expected: FAIL（`runErrorAction` / `runErrAgentFailed` 未定义）

- [ ] **Step 3: 实现动作映射**

在 `internal/agent/engine.go` 中：

1. 重命名 `runErrRecoverable` 为 `runErrAgentFailed`，注释改为「其他 NodeRunError：eino 图已终止，本轮不能继续」。
2. 删除 `AgentErrorToolName` 常量及其注释。
3. 新增：

```go
// runErrorAction 是事件循环对运行错误的处理方式。
type runErrorAction int

const (
	// runErrorContinue 仅记录日志，继续读事件。
	runErrorContinue runErrorAction = iota
	// runErrorMCPToolResult 以 mcp_tool 的 tool_result 下发后继续。
	runErrorMCPToolResult
	// runErrorAbortLLMConn 终止本轮，按 LLM 连接失败上报。
	runErrorAbortLLMConn
	// runErrorAbortAgent 终止本轮，按 Agent 执行失败上报。
	runErrorAbortAgent
)

// actionForRunError 把错误分类映射为事件循环动作。
// MCP 工具错误保持原有的 tool_result 下发；其余 NodeRunError 说明
// eino 的图已经终止，本轮必须失败，不能伪装成成功。
func actionForRunError(kind runErrorKind) runErrorAction {
	switch kind {
	case runErrMCP:
		return runErrorMCPToolResult
	case runErrFatalConn:
		return runErrorAbortLLMConn
	case runErrAgentFailed:
		return runErrorAbortAgent
	default:
		return runErrorContinue
	}
}
```

- [ ] **Step 4: 改写事件循环的错误分支**

把 `switch classifyRunError(errStr) { ... }` 替换为：

```go
switch actionForRunError(classifyRunError(errStr)) {
case runErrorMCPToolResult:
	toolCallID := extractToolCallID(errStr)
	if cb.WriteToolResult != nil {
		cb.WriteToolResult(errEventAgentName, toolCallID, "mcp_tool", "MCP 工具错误: "+formatMCPError(errStr), true)
	}
	continue
case runErrorAbortLLMConn:
	return fail(fmt.Errorf("LLM 服务连接失败: %w", event.Err))
case runErrorAbortAgent:
	return fail(fmt.Errorf("Agent 执行失败: %w", event.Err))
default:
	continue
}
```

- [ ] **Step 5: 运行并通过**

Run: `go test ./internal/agent/ -run 'TestActionForRunError|TestClassifyRunError' -v`
Expected: PASS

- [ ] **Step 6: 运行整个 agent 包**

Run: `go test ./internal/agent/ -v`
Expected: PASS

- [ ] **Step 7: 悬空快照**

```bash
TMP_INDEX=$(mktemp -u); GIT_INDEX_FILE=$TMP_INDEX git add -A; TREE=$(GIT_INDEX_FILE=$TMP_INDEX git write-tree); SNAP=$(git commit-tree "$TREE" -m "snapshot: task 3 node run error fails the run"); rm -f "$TMP_INDEX"; echo "task3 snapshot=$SNAP"
```

---

## 完成前验证

- [ ] `gofmt -l internal/agent internal/api/handler` 输出为空
- [ ] `go test ./internal/agent/ ./internal/api/handler/ -v` 全部通过
- [ ] `git status --porcelain` 只包含本计划涉及的文件与三份文档
- [ ] 未执行任何 commit / push

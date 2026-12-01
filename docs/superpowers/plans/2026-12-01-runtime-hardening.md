# 运行时加固实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 增加请求级工具开关、统一错误终结、补子 Agent 调度引导与枚举、保证子 chat ID 长度，并同步文档与测试用例。

**Architecture:** 五个任务：`tools`/`tool_choice` 解析与 Engine 工具/中间件开关；事件错误一律终结；`call_agent` 枚举 + 系统提示段 + 日志；`GenerateChildChatID` 超长父 ID 摘要回退；TEST_CASES/README 收尾。

**Tech Stack:** Go 1.x、cloudwego/eino v0.9.23、Vue 3、Python pytest。

**Spec:** `docs/superpowers/specs/2026-12-01-runtime-hardening-design.md`

## Global Constraints

- Go 测试与源码同包；不新增测试工具或目录。
- 所有改动留在工作区，**不执行 git commit / push**；每个任务结束用悬空快照记录工作区。
- 不改变未携带 `tools`/`tool_choice` 时的既有行为。
- `DisableTools` 只影响本轮工具与 skill 中间件，不影响 GROOT.md / SESSION / 客户端 prompt。
- 所有错误终结点只写一条 error 事件，后跟 `[DONE]`。
- Go 代码 gofmt；文档沿用现有风格。

## Review Focus

- `tools: []` 与 `tool_choice:"none"` 同时生效；非空 `tools` 不改变现状。
- 禁用工具时 `call_agent`、MCP 工具、skill 中间件三者都不出现。
- MCP/未识别事件错误不再产生 `tool_result` 伪完成，落库 `failed`。
- Enum 与系统提示段只在挂载 `call_agent` 时出现；空注册表不产生提示段。
- 超长父 ID 的子 chat ID 字符数 ≤64，普通父 ID 保持原格式。

---

### Task 1: 请求级工具开关

**Files:**
- Modify: `internal/api/handler/chat_req.go`、`internal/api/handler/chat.go`
- Modify: `internal/agent/executor.go`、`internal/agent/engine.go`
- Test: `internal/api/handler/chat_req_test.go`、`internal/agent/engine_test.go`
- Docs: `README.md`

**Interfaces:**
- Produces: `parsedRequest.DisableTools bool`、`agent.Task.DisableTools bool`、`EngineConfig.DisableTools bool`
- Produces: `func toolsDisabled(tools, toolChoice json.RawMessage) bool`（handler 包内未导出）
- Produces: `func (e *Engine) effectiveTools() []tool.BaseTool`、`func (e *Engine) effectiveMiddlewares() []adk.ChatModelAgentMiddleware`

- [ ] **Step 1: 写失败测试**

`internal/api/handler/chat_req_test.go` 追加：

```go
func TestParseChatRequest_ToolOptOut(t *testing.T) {
	cases := []struct {
		name string
		body string
		want bool
	}{
		{"absent", `{"messages":[{"role":"user","content":"hi"}]}`, false},
		{"empty tools array", `{"tools":[],"messages":[{"role":"user","content":"hi"}]}`, true},
		{"tool_choice none", `{"tool_choice":"none","messages":[{"role":"user","content":"hi"}]}`, true},
		{"non-empty tools", `{"tools":[{"type":"function","function":{"name":"x"}}],"messages":[{"role":"user","content":"hi"}]}`, false},
		{"tool_choice auto", `{"tool_choice":"auto","messages":[{"role":"user","content":"hi"}]}`, false},
		{"null tools", `{"tools":null,"messages":[{"role":"user","content":"hi"}]}`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, rerr := parseChatRequest([]byte(c.body))
			if rerr != nil {
				t.Fatalf("unexpected request error: %v", rerr)
			}
			if p.DisableTools != c.want {
				t.Errorf("DisableTools = %v, want %v", p.DisableTools, c.want)
			}
		})
	}
}
```

`internal/agent/engine_test.go` 追加：

```go
func TestEngine_EffectiveToolsAndMiddlewares(t *testing.T) {
	mgr := mcp.NewManager(logger.NewNop())
	fake := &fakeBaseTool{}
	enabled := &Engine{mcpManager: mgr, extraTools: []tool.BaseTool{fake}, middlewares: []adk.ChatModelAgentMiddleware{&fakeMW{}}}
	if len(enabled.effectiveTools()) != 1 {
		t.Fatal("enabled engine should expose extra tools")
	}
	if len(enabled.effectiveMiddlewares()) != 1 {
		t.Fatal("enabled engine should expose middlewares")
	}
	disabled := &Engine{disableTools: true, mcpManager: mgr, extraTools: []tool.BaseTool{fake}, middlewares: []adk.ChatModelAgentMiddleware{&fakeMW{}}}
	if got := disabled.effectiveTools(); got != nil {
		t.Fatalf("disabled engine must expose no tools, got %d", len(got))
	}
	if got := disabled.effectiveMiddlewares(); got != nil {
		t.Fatalf("disabled engine must expose no middlewares, got %d", len(got))
	}
}
```

测试文件需要的桩（若不存在则添加，放在 engine_test.go 内）：

```go
type fakeBaseTool struct{}
func (f *fakeBaseTool) Info(context.Context) (*schema.ToolInfo, error) { return &schema.ToolInfo{Name: "fake"}, nil }

type fakeMW struct{ adk.BaseChatModelAgentMiddleware }
```

并补 import：`github.com/cloudwego/eino/adk`、`github.com/cloudwego/eino/components/tool`、`github.com/cloudwego/eino/schema`、`github.com/zfd81/groot/internal/logger`、`github.com/zfd81/groot/internal/mcp`。

- [ ] **Step 2: 运行并确认失败**
Run: `go test ./internal/api/handler/ -run TestParseChatRequest_ToolOptOut -v`、`go test ./internal/agent/ -run TestEngine_EffectiveToolsAndMiddlewares -v`
Expected: 编译失败（字段/方法未定义）。

- [ ] **Step 3: 实现解析**

`chat_req.go`：`parsedRequest` 增加 `DisableTools bool`；`parseChatRequest` 在 `out.Title` 之前加：

```go
out.DisableTools = toolsDisabled(req.Tools, req.ToolChoice)
```

文件末尾新增：

```go
// toolsDisabled 按 OpenAI 语义判断本轮是否禁用工具：
//   - tools 显式为空数组；
//   - tool_choice 为字符串 "none"。
// 非空 tools、其它 tool_choice 形状（auto/required/对象/null）保持现状（不禁用）。
func toolsDisabled(tools, toolChoice json.RawMessage) bool {
	if bytes.Equal(bytes.TrimSpace(tools), []byte("[]")) {
		return true
	}
	var choice string
	if err := json.Unmarshal(toolChoice, &choice); err == nil && choice == "none" {
		return true
	}
	return false
}
```

`chat.go` 构建 `agent.Task` 时加 `DisableTools: p.DisableTools`。

- [ ] **Step 4: 实现 Executor/Engine 开关**

`executor.go`：`Task` 增加 `DisableTools bool`（放在 `AgentName` 附近）；编排分支条件改为：

```go
if !task.DisableTools && shouldMountCallAgent(e.subAgentRegistry) {
```

`NewEngine(EngineConfig{
...
})` 增加 `DisableTools: task.DisableTools`。

`engine.go`：`Engine` 与 `EngineConfig` 增加 `DisableTools bool`（字段名 `disableTools`）；`NewEngine` 赋值；`Run` 中：

```go
tools := e.effectiveTools()
...
if len(e.effectiveMiddlewares()) > 0 {
	agentConfig.Handlers = e.effectiveMiddlewares()
}
```

新增：

```go
// effectiveTools 返回本轮可用工具；请求级禁用时为空。
func (e *Engine) effectiveTools() []tool.BaseTool {
	if e.disableTools {
		return nil
	}
	return e.buildTools()
}

// effectiveMiddlewares 返回本轮中间件；请求级禁用工具时一并禁用（skill 中间件会注入工具）。
func (e *Engine) effectiveMiddlewares() []adk.ChatModelAgentMiddleware {
	if e.disableTools {
		return nil
	}
	return e.middlewares
}
```

- [ ] **Step 5: 运行并通过**
Run: 上述两个测试 + `go test ./internal/api/handler/ ./internal/agent/`
Expected: PASS

- [ ] **Step 6: README**
在 Anthropic/OpenAI 请求字段说明处补充：`tools: []` 或 `tool_choice: "none"` 表示本轮不使用任何工具；Groot 不解析客户端自定义工具定义。

- [ ] **Step 7: 悬空快照**
```bash
TMP_INDEX=$(mktemp -u); GIT_INDEX_FILE=$TMP_INDEX git add -A; TREE=$(GIT_INDEX_FILE=$TMP_INDEX git write-tree); SNAP=$(git commit-tree "$TREE" -m "snapshot: runtime hardening task 1 tool opt-out"); rm -f "$TMP_INDEX"; echo "snap=$SNAP"
```

---

### Task 2: 事件错误一律终结本轮

**Files:**
- Modify: `internal/agent/engine.go`
- Test: `internal/agent/engine_test.go`
- Docs: `README.md`

- [ ] **Step 1: 更新失败测试**

`engine_test.go` 的 `TestActionForRunError` 改为：

```go
func TestActionForRunError(t *testing.T) {
	cases := []struct {
		kind runErrorKind
		want runErrorAction
	}{
		{runErrFatalConn, runErrorAbortLLMConn},
		{runErrMCP, runErrorAbortAgent},
		{runErrAgentFailed, runErrorAbortAgent},
		{runErrIgnored, runErrorAbortAgent},
	}
	for _, c := range cases {
		if got := actionForRunError(c.kind); got != c.want {
			t.Errorf("actionForRunError(%v) = %v, want %v", c.kind, got, c.want)
		}
	}
}
```

删除 `formatMCPError`/`extractToolCallID` 的测试（若存在）。

- [ ] **Step 2: 运行并确认失败**
Run: `go test ./internal/agent/ -run TestActionForRunError -v`
Expected: FAIL（仍引用 `runErrorMCPToolResult` 等）。

- [ ] **Step 3: 实现**

`engine.go`：

- `runErrorAction` 只保留 `runErrorAbortLLMConn`、`runErrorAbortAgent`；删除 `runErrorContinue`、`runErrorMCPToolResult`。
- `actionForRunError`：

```go
func actionForRunError(kind runErrorKind) runErrorAction {
	if kind == runErrFatalConn {
		return runErrorAbortLLMConn
	}
	return runErrorAbortAgent
}
```

- 事件循环错误分支改为：

```go
switch actionForRunError(classifyRunError(errStr)) {
case runErrorAbortLLMConn:
	return fail(fmt.Errorf("LLM 服务连接失败: %w", event.Err))
default:
	return fail(fmt.Errorf("Agent 执行失败: %w", event.Err))
}
```

- 删除 `errEventAgentName` 计算、`extractToolCallID`、`formatMCPError` 及其注释。

- [ ] **Step 4: 运行并通过**
Run: `go test ./internal/agent/`
Expected: PASS

- [ ] **Step 5: README**
更新 error 事件规则：MCP 工具错误与其它 `NodeRunError` 一样是终结性错误，写入一条 error + `[DONE]`，ChatRecord `failed`。删除"可恢复错误以 tool_result 下发后继续"的表述。

- [ ] **Step 6: 悬空快照**
```bash
TMP_INDEX=$(mktemp -u); GIT_INDEX_FILE=$TMP_INDEX git add -A; TREE=$(GIT_INDEX_FILE=$TMP_INDEX git write-tree); SNAP=$(git commit-tree "$TREE" -m "snapshot: runtime hardening task 2 terminal errors"); rm -f "$TMP_INDEX"; echo "snap=$SNAP"
```

---

### Task 3: 子 Agent 枚举、调度提示与排障日志

**Files:**
- Modify: `internal/agent/call_agent.go`、`internal/agent/subagent_registry.go`
- Modify: `internal/agent/executor.go`、`internal/agent/engine.go`
- Test: `internal/agent/call_agent_test.go`、`internal/agent/subagent_registry_test.go`、`internal/agent/engine_test.go`

**Interfaces:**
- Produces: `func (r *SubAgentRegistry) BuildInstruction() string`
- Produces: `EngineConfig.SubAgentInstruction string`；`buildSystemInstruction(prompt, sessionMd, agentMd, subAgentInstruction string)`

- [ ] **Step 1: 写失败测试**

`subagent_registry_test.go`：

```go
func TestSubAgentRegistry_BuildInstruction(t *testing.T) {
	reg := NewRegistryForTest(1)
	if got := reg.BuildInstruction(); got != "" {
		t.Fatalf("empty registry must produce no instruction, got %q", got)
	}
	reg.SetEntryForTest("weather", &SubAgentEntry{Name: "weather", Description: "查天气"})
	got := reg.BuildInstruction()
	for _, want := range []string{"weather", "查天气", "call_agent", "不要使用"} {
		if !strings.Contains(got, want) {
			t.Errorf("instruction missing %q: %q", want, got)
		}
	}
}
```

`call_agent_test.go`：

```go
func TestCallAgentTool_InfoEnumAgentNames(t *testing.T) {
	reg := NewRegistryForTest(1)
	reg.SetEntryForTest("weather", &SubAgentEntry{Name: "weather"})
	tl := newTestCallAgentTool(reg, 100, 100)
	info, err := tl.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	js, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := js.Properties.Get("agent_name")
	if !ok || len(p.Enum) != 1 || p.Enum[0] != "weather" {
		t.Fatalf("agent_name enum = %+v, want [weather]", p)
	}
}

func TestCallAgentTool_UnknownAgentLogsNames(t *testing.T) {
	logDir := t.TempDir()
	log := newExecutorFileLogger(t, logDir)
	reg := NewRegistryForTest(1)
	reg.SetEntryForTest("weather", &SubAgentEntry{Name: "weather"})
	tl := newTestCallAgentTool(reg, 100, 100)
	tl.log = log
	if _, err := tl.InvokableRun(context.Background(), `{"agent_name":"translator","task":"t"}`); err != nil {
		t.Fatal(err)
	}
	lines := readExecutorLogLines(t, logDir)
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"translator", "weather", "call_agent"} {
		if !strings.Contains(joined, want) {
			t.Errorf("log missing %q: %s", want, joined)
		}
	}
}
```

`engine_test.go` 的 `TestEngine_BuildSystemInstruction`（若已有同名测试则扩展）追加断言：传入 `subAgentInstruction` 时，结果以该段结尾且包含其文本。若现有签名测试调用 `buildSystemInstruction(prompt, sessionMd, agentMd)`，统一改为四个参数并在无提示段时传 `""`。

- [ ] **Step 2: 运行并确认失败**
Run: `go test ./internal/agent/ -run 'TestSubAgentRegistry_BuildInstruction|TestCallAgentTool_InfoEnumAgentNames|TestCallAgentTool_UnknownAgentLogsNames' -v`
Expected: 编译失败。

- [ ] **Step 3: 实现**

`subagent_registry.go` 新增：

```go
// BuildInstruction 生成挂载 call_agent 时追加到系统提示词的子 Agent 调度说明。
// 空注册表返回空串：没有可调度目标时不产生提示段。
func (r *SubAgentRegistry) BuildInstruction() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.entries) == 0 {
		return ""
	}
	names := make([]string, 0, len(r.entries))
	for n := range r.entries {
		names = append(names, n)
	}
	sort.Strings(names)
	var sb strings.Builder
	sb.WriteString("# 子 Agent 调度\n\n可以通过 call_agent 工具把独立任务委派给以下子 Agent：\n\n")
	for _, n := range names {
		fmt.Fprintf(&sb, "- %s: %s\n", n, r.entries[n].Description)
	}
	sb.WriteString("\n使用时机：任务与某个子 Agent 的描述匹配，且可以独立完成。\n")
	sb.WriteString("不要使用：任务简单、只需直接回答，或没有合适的子 Agent。\n")
	sb.WriteString("调用时 task 必须自带完成任务所需的完整上下文，子 Agent 看不到主对话历史。\n")
	return sb.String()
}
```

`call_agent.go` 的 `Info`：

```go
agentParam := &schema.ParameterInfo{Desc: "子 Agent 名称", Required: true, Type: schema.String}
if names := t.registry.Names(); len(names) > 0 {
	agentParam.Enum = names
}
```

`InvokableRun` 未注册分支先记日志（需要 `zap` import）：

```go
if t.log != nil {
	t.log.Error("call_agent unknown subagent",
		zap.String("agent_name", input.AgentName),
		zap.Strings("available", t.registry.Names()),
		zap.String("parent_chat_id", t.parentChatID),
		zap.String("session_id", t.sessionID))
}
```

`executor.go`：编排分支挂载时构建 `subAgentInstruction := e.subAgentRegistry.BuildInstruction()`，传给 `EngineConfig.SubAgentInstruction`。

`engine.go`：`Engine`/`EngineConfig` 增加 `SubAgentInstruction string`；`Run` 调用 `e.buildSystemInstruction(prompt, sessionMdContent, agentMdContent, e.subAgentInstruction)`；`buildSystemInstruction` 在 prompt 之后追加：

```go
if subAgentInstruction != "" {
	sb.WriteString(subAgentInstruction)
	sb.WriteString("\n\n")
}
```

- [ ] **Step 4: 运行并通过**
Run: `go test ./internal/agent/`
Expected: PASS

- [ ] **Step 5: 悬空快照**
```bash
TMP_INDEX=$(mktemp -u); GIT_INDEX_FILE=$TMP_INDEX git add -A; TREE=$(GIT_INDEX_FILE=$TMP_INDEX git write-tree); SNAP=$(git commit-tree "$TREE" -m "snapshot: runtime hardening task 3 subagent guidance"); rm -f "$TMP_INDEX"; echo "snap=$SNAP"
```

---

### Task 4: 子 chat ID 长度保证

**Files:**
- Modify: `internal/memory/idgen.go`
- Test: `internal/memory/idgen_test.go`
- Docs: `README.md`

- [ ] **Step 1: 写失败测试**

```go
func TestGenerateChildChatID_LongParentCompacts(t *testing.T) {
	longParent := strings.Repeat("task-check-daily-report-", 3) // > 17 字符
	name := strings.Repeat("a", MaxChildAgentNameLen)
	id := GenerateChildChatID(longParent, name)
	if got := utf8.RuneCountInString(id); got > 64 {
		t.Fatalf("child chat id must fit 64 chars, got %d: %q", got, id)
	}
	if !strings.HasPrefix(id, "p") {
		t.Fatalf("long parent should be replaced by a compact token: %q", id)
	}
	short := GenerateChildChatID("20260101120000000", "weather")
	if !strings.HasPrefix(short, "20260101120000000_") {
		t.Fatalf("short parent must keep the readable prefix: %q", short)
	}
}
```

- [ ] **Step 2: 运行并确认失败**
Run: `go test ./internal/memory/ -run TestGenerateChildChatID_LongParentCompacts -v`
Expected: FAIL（长父 ID 生成 >64 字符或未加 `p` 前缀）。

- [ ] **Step 3: 实现**

`idgen.go` 增加 imports `crypto/sha256`、`unicode/utf8`，在返回前加：

```go
id := fmt.Sprintf("%s_%s_%s_%s", parentChatID, timeStr, random, agentName)
if utf8.RuneCountInString(id) <= 64 {
	return id
}
// 父 ID 超长（如定时任务）时用固定 17 字符摘要替代父前缀，保证 VARCHAR(64) 可写。
sum := sha256.Sum256([]byte(parentChatID))
compactParent := fmt.Sprintf("p%x", sum[:8])
return fmt.Sprintf("%s_%s_%s_%s", compactParent, timeStr, random, agentName)
```

- [ ] **Step 4: 运行并通过**
Run: `go test ./internal/memory/ ./internal/agent/`
Expected: PASS

- [ ] **Step 5: README**
在 5.3.1 的 31 字符说明后补一句：父 chat ID 过长时（如定时任务），子 chat ID 的父前缀会替换为固定长度摘要，保证不超过 64 字符。

- [ ] **Step 6: 悬空快照**
```bash
TMP_INDEX=$(mktemp -u); GIT_INDEX_FILE=$TMP_INDEX git add -A; TREE=$(GIT_INDEX_FILE=$TMP_INDEX git write-tree); SNAP=$(git commit-tree "$TREE" -m "snapshot: runtime hardening task 4 child id length"); rm -f "$TMP_INDEX"; echo "snap=$SNAP"
```

---

### Task 5: 测试用例与文档收尾

**Files:**
- Modify: `tests/TEST_CASES.md`
- Modify: `README.md`（若前序任务遗漏）

- [ ] **Step 1: 更新系统测试期望**

在 2.21.3/2.21.4 附近补充：
- `tools: []` / `tool_choice: "none"` → SSE 无 tool_calls、工具不执行。
- MCP 工具错误 → 一条 error + `[DONE]`，ChatRecord failed（不再是 tool_result + completed）。
- 子 Agent 调度提示段与 `agent_name` 枚举仅在挂载 call_agent 时出现。
- 超长父 ID（定时任务）子 chat ID ≤64，父前缀为 `p` + 16 位十六进制。

在 1.20 或新增 1.21 单元测试表补充：
`TestParseChatRequest_ToolOptOut`、`TestEngine_EffectiveToolsAndMiddlewares`、`TestSubAgentRegistry_BuildInstruction`、`TestCallAgentTool_InfoEnumAgentNames`、`TestCallAgentTool_UnknownAgentLogsNames`、`TestGenerateChildChatID_LongParentCompacts`。

- [ ] **Step 2: 更新统计数字**

Run: `grep -rho '^func Test[A-Za-z0-9_]*' internal --include='*_test.go' | sort -u | wc -l`
把结果写入 `tests/TEST_CASES.md` 的「统计汇总」行（替换 `1226`）。

- [ ] **Step 3: 验证**

Run: `grep -n "1226" tests/TEST_CASES.md` → 无输出；`grep -n "tools: \[\]\|tool_choice" tests/TEST_CASES.md` → 命中新行。

- [ ] **Step 4: 悬空快照**
```bash
TMP_INDEX=$(mktemp -u); GIT_INDEX_FILE=$TMP_INDEX git add -A; TREE=$(GIT_INDEX_FILE=$TMP_INDEX git write-tree); SNAP=$(git commit-tree "$TREE" -m "snapshot: runtime hardening task 5 docs"); rm -f "$TMP_INDEX"; echo "snap=$SNAP"
```

---

## 完成前验证

- [ ] `gofmt -l internal/agent internal/api/handler internal/memory` 输出为空
- [ ] `go test ./...` 通过
- [ ] `cd web && npm run build` 通过（本计划不改前端，作为回归）
- [ ] `git status --porcelain` 只包含计划涉及的文件
- [ ] 未执行任何 commit / push

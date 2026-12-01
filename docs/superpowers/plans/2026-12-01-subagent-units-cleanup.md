# 子 Agent 计量与遗留清理实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 子 Agent 链路的长度计量改为字符（码点）、子 Agent 名称增加长度上限，并清理上一轮遗留的 `agent_error` 引用与过期测试用例文档。

**Architecture:** 四个独立任务：`call_agent` 的 rune 计量与截断；`memory` 名称上限常量 + 扫描/脚手架校验；Web 与 Python 测试的过时代码清理；`tests/TEST_CASES.md` 汇总更新。

**Tech Stack:** Go 1.x、Vue 3 + TypeScript、Python pytest。

**Spec:** `docs/superpowers/specs/2026-12-01-subagent-units-cleanup-design.md`

## Global Constraints

- 所有 Go 测试与源码同包；不新增测试工具或目录。
- 所有改动留在工作区，**不执行 git commit / push**；每个任务结束用悬空快照记录工作区。
- 字符 = Unicode 码点（Go rune）；PostgreSQL/MySQL 的 `VARCHAR` 按字符计数。
- 子 Agent 名称上限只约束 agent；skill/mcp 名称仍为 64 字符。
- 不改变 Solo 模式、MCP 错误路径、OpenAI 兼容层的 `tools`/`tool_choice` 行为。
- Go 代码用 `gofmt`；Web 改动后 `cd web && npm run build` 必须成功。

## Review Focus

- 中文 task 在"字符未超但字节超"时必须通过（回归点）。
- 结果截断后必须 `utf8.ValidString` 为真，且警告中的长度是字符数。
- 31 字符名称必须能生成 64 字符的 child chat_id；32 字符在扫描与 UI 创建两处都被拒绝。
- Web 删除 `agentError` 后 `vue-tsc` 构建通过，无残留引用。
- TEST_CASES 不得再声称 `groot init` 写入调度引导段。

---

### Task 1: `call_agent` 长度按字符计量与 UTF-8 安全截断

**Files:**
- Modify: `internal/agent/call_agent.go`
- Test: `internal/agent/call_agent_test.go`

**Interfaces:**
- Produces: `func truncateWithWarning(s string, maxLen int) string` 语义变更（maxLen 为字符数）
- Consumes: 现有 `CallAgentTool`、`fakeAgentTool`

- [ ] **Step 1: 写失败测试**

在 `internal/agent/call_agent_test.go` 追加：

```go
func TestCallAgentTool_TaskLimitCountsCharacters(t *testing.T) {
	reg := NewRegistryForTest(1)
	reg.entries["fake"] = newFakeEntry("fake", &fakeAgentTool{result: "ok"})
	tool := newTestCallAgentTool(reg, 3, 100)

	// "你好世" = 3 个字符 / 9 字节：按字节会被误拒，按字符应通过。
	out, err := tool.InvokableRun(context.Background(), `{"agent_name":"fake","task":"你好世"}`)
	if err != nil || out != "ok" {
		t.Fatalf("3 个中文字符不应超限: out=%q err=%v", out, err)
	}

	// "你好世界" = 4 个字符 / 12 字节：超限，返回可纠正工具结果并给出字符数。
	out, err = tool.InvokableRun(context.Background(), `{"agent_name":"fake","task":"你好世界"}`)
	if err != nil {
		t.Fatalf("超限应是工具结果: %v", err)
	}
	for _, want := range []string{"4 字符", "3 字符", "上限"} {
		if !strings.Contains(out, want) {
			t.Errorf("result missing %q: %q", want, out)
		}
	}
}

func TestCallAgentTool_TruncatesByCharacters(t *testing.T) {
	reg := NewRegistryForTest(1)
	reg.entries["fake"] = newFakeEntry("fake", &fakeAgentTool{result: "你好世界"})
	tool := newTestCallAgentTool(reg, 100, 3)

	out, err := tool.InvokableRun(context.Background(), `{"agent_name":"fake","task":"t"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(out) {
		t.Fatalf("truncated output must be valid UTF-8: %q", out)
	}
	if !strings.Contains(out, "你好世") || strings.Contains(out, "你好世界") {
		t.Errorf("must keep exactly the first 3 characters: %q", out)
	}
	for _, want := range []string{"4 字符", "3 字符"} {
		if !strings.Contains(out, want) {
			t.Errorf("warning should count characters: %q", out)
		}
	}
}
```

如果测试文件未导入 `unicode/utf8`，加上该 import。

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./internal/agent/ -run 'TestCallAgentTool_(TaskLimitCountsCharacters|TruncatesByCharacters)' -v`
Expected: FAIL（`你好世` 被按字节拒绝；截断输出含半个汉字，`utf8.ValidString` 为 false 或内容不符）

- [ ] **Step 3: 实现**

`internal/agent/call_agent.go` 增加 `unicode/utf8` import，并做两处修改：

1. task 长度检查改为：

```go
if t.maxTaskLen > 0 {
	if n := utf8.RuneCountInString(input.Task); n > t.maxTaskLen {
		return fmt.Sprintf("task 长度超过 %d 字符上限（实际 %d 字符），请缩短后重试。", t.maxTaskLen, n), nil
	}
}
```

2. 结果截断调用改为无条件调用（函数内部短路），并重写函数：

```go
if t.maxResultLen > 0 {
	result = truncateWithWarning(result, t.maxResultLen)
}
```

```go
// truncateWithWarning 超过 maxLen 个字符时截断，并在结果前添加警告横幅。
// maxLen 与警告文案中的长度均为 Unicode 码点数；截断按 rune 边界，绝不切开多字节字符。
func truncateWithWarning(s string, maxLen int) string {
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return fmt.Sprintf(
		"⚠️ 结果已被截断（原始长度: %d 字符，仅显示前 %d 字符）。如需完整数据，请缩小 task 范围或指定输出字段。\n──────────────────\n%s",
		len(runes), maxLen, string(runes[:maxLen]),
	)
}
```

- [ ] **Step 4: 运行并通过**

Run: `go test ./internal/agent/ -run 'TestCallAgentTool' -v`
Expected: PASS

- [ ] **Step 5: 跑整个包**

Run: `go test ./internal/agent/`
Expected: `ok`

- [ ] **Step 6: 悬空快照**

```bash
TMP_INDEX=$(mktemp -u); GIT_INDEX_FILE=$TMP_INDEX git add -A; TREE=$(GIT_INDEX_FILE=$TMP_INDEX git write-tree); SNAP=$(git commit-tree "$TREE" -m "snapshot: round2 task 1 rune-safe limits"); rm -f "$TMP_INDEX"; echo "snap=$SNAP"
```

---

### Task 2: 子 Agent 名称长度上限

**Files:**
- Modify: `internal/memory/idgen.go`（新增常量）
- Modify: `internal/agent/subagent_registry.go`（扫描跳过）
- Modify: `internal/webfiles/scaffold.go`（agent 名称校验）
- Test: `internal/memory/idgen_test.go`、`internal/agent/subagent_registry_test.go`、`internal/webfiles/scaffold_test.go`

**Interfaces:**
- Produces: `const memory.MaxChildAgentNameLen = 31`
- Consumes: `GenerateChildChatID`、`scanSubAgentDirs`、`Scaffold`

- [ ] **Step 1: 写失败测试**

(a) `internal/memory/idgen_test.go` 追加：

```go
func TestGenerateChildChatID_MaxNameFitsColumn(t *testing.T) {
	parent := "20260101120000000" // GenerateChatID 的固定 17 位形态
	for _, name := range []string{
		strings.Repeat("a", MaxChildAgentNameLen),
		strings.Repeat("中", MaxChildAgentNameLen),
	} {
		id := GenerateChildChatID(parent, name)
		if got := utf8.RuneCountInString(id); got != 64 {
			t.Errorf("child chat id for %d-char name = %d chars, want 64: %q", MaxChildAgentNameLen, got, id)
		}
	}
}
```

（若测试文件未导入 `strings`/`unicode/utf8`，补上。）

(b) `internal/agent/subagent_registry_test.go` 追加：

```go
func TestScanSubAgentDirs_NameTooLong(t *testing.T) {
	root := t.TempDir()
	good := strings.Repeat("a", memory.MaxChildAgentNameLen)
	bad := strings.Repeat("a", memory.MaxChildAgentNameLen+1)
	for _, name := range []string{good, bad} {
		mustMkdir(t, filepath.Join(root, name))
		mustWrite(t, filepath.Join(root, name, "agent.md"), "---\ndescription: x\n---\nbody\n")
	}
	parsed := scanSubAgentDirs(root, newTestLogger(t))
	if len(parsed) != 1 || parsed[0].name != good {
		t.Fatalf("only the 31-char name should survive, got %+v", parsed)
	}
}
```

（若测试文件未导入 `strings`/`internal/memory`，补上。）

(c) `internal/webfiles/scaffold_test.go` 在 `TestScaffold_NameLimits` 末尾追加：

```go
	if _, err := svc.Scaffold("agent", strings.Repeat("a", memory.MaxChildAgentNameLen), ""); err != nil {
		t.Errorf("31 字符的 agent 名称应成功: %v", err)
	}
	if _, err := svc.Scaffold("agent", strings.Repeat("a", memory.MaxChildAgentNameLen+1), ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("32 字符的 agent 名称应 ErrInvalid, got %v", err)
	}
```

（若测试文件未导入 `internal/memory`，补上。）

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./internal/memory/ ./internal/agent/ ./internal/webfiles/ -run 'TestGenerateChildChatID_MaxNameFitsColumn|TestScanSubAgentDirs_NameTooLong|TestScaffold_NameLimits' -v`
Expected: 编译失败（`MaxChildAgentNameLen` 未定义）；定义后 32 字符名称用例仍失败。

- [ ] **Step 3: 实现**

(a) `internal/memory/idgen.go` 在 `childIDBase36Range` 常量附近新增：

```go
// MaxChildAgentNameLen 是子 Agent 名允许的最大字符数（Unicode 码点）。
// 子 chatID 形如 {17 位父 chatID}_{9 位时间}_{4 位随机}_{agentName}，
// 固定部分 33 个字符；memory_chats.chat_id 为 VARCHAR(64)，余量 31。
const MaxChildAgentNameLen = 31
```

(b) `internal/agent/subagent_registry.go` 的 `scanSubAgentDirs` 中，在"与主 Agent 同名"检查之后加：

```go
		if utf8.RuneCountInString(name) > memory.MaxChildAgentNameLen {
			log.Error("subagent name too long for child chat id, skip",
				zap.String("name", name),
				zap.Int("max_chars", memory.MaxChildAgentNameLen))
			continue
		}
```

（`utf8` 与 `memory` 的 import 按需补。）

(c) `internal/webfiles/scaffold.go` 的 `Scaffold` 中，在 `scaffoldNameRe` 校验之后加：

```go
	if kind == "agent" && utf8.RuneCountInString(name) > memory.MaxChildAgentNameLen {
		return "", ErrInvalid
	}
```

（`utf8` 与 `memory` 的 import 按需补。）

- [ ] **Step 4: 运行并通过**

Run: `go test ./internal/memory/ ./internal/agent/ ./internal/webfiles/ -v`
Expected: PASS

- [ ] **Step 5: 悬空快照**

```bash
TMP_INDEX=$(mktemp -u); GIT_INDEX_FILE=$TMP_INDEX git add -A; TREE=$(GIT_INDEX_FILE=$TMP_INDEX git write-tree); SNAP=$(git commit-tree "$TREE" -m "snapshot: round2 task 2 subagent name limit"); rm -f "$TMP_INDEX"; echo "snap=$SNAP"
```

---

### Task 3: 清理过时的 `agent_error` 客户端与测试引用

**Files:**
- Modify: `web/src/components/chat/TranscriptStep.vue`
- Modify: `web/src/i18n/messages/en.ts`
- Modify: `web/src/i18n/messages/zh-cn.ts`
- Modify: `web/src/stores/chat.ts`
- Modify: `tests/python/conftest.py`

**Interfaces:** 无新增接口

- [ ] **Step 1: 写检查（无自动化测试的删除任务）**

在改动前记录基线：

Run: `grep -rn "agent_error\|agentError" web/src tests/python/conftest.py`
Expected: 命中 TranscriptStep.vue（isAgentError + 注释）、en.ts/zh-cn.ts 的 `agentError` 键、chat.ts 注释、conftest.py 特判。

- [ ] **Step 2: 删除 Web 端死代码**

- `TranscriptStep.vue`：删除 `isAgentError` computed 及其注释；删除 `label` 中 `if (isAgentError.value) return t('transcript.agentError')` 分支。
- `en.ts` / `zh-cn.ts`：删除 `transcript.agentError` 行。
- `chat.ts`：把注释「tool_call_id 为空（如引擎可恢复错误 agent_error）或匹配不到时新建一条工具步」改为「tool_call_id 缺失或匹配不到时新建一条工具步（例如 MCP 工具错误）」，行为代码不动。

- [ ] **Step 3: 删除 Python 测试特判**

`tests/python/conftest.py` 中：

- 删除 `# agent_error 是服务端为可恢复的节点运行错误合成的 tool_result...` 注释。
- 把 `tool_results_indices` 简化为：

```python
        tool_results_indices = [
            i for i, e in enumerate(self.events) if e["event"] == "tool_result"
        ]
```

- [ ] **Step 4: 验证**

Run: `grep -rn "agent_error\|agentError" web/src tests/python/conftest.py` → 无输出。
Run: `cd web && npm run build` → 成功（含 `vue-tsc -b`）。
Run: `python3 -m py_compile tests/python/conftest.py` → 成功。

- [ ] **Step 5: 悬空快照**

```bash
TMP_INDEX=$(mktemp -u); GIT_INDEX_FILE=$TMP_INDEX git add -A; TREE=$(GIT_INDEX_FILE=$TMP_INDEX git write-tree); SNAP=$(git commit-tree "$TREE" -m "snapshot: round2 task 3 stale agent_error cleanup"); rm -f "$TMP_INDEX"; echo "snap=$SNAP"
```

---

### Task 4: `tests/TEST_CASES.md` 汇总更新

**Files:**
- Modify: `tests/TEST_CASES.md`

**Interfaces:** 无

- [ ] **Step 1: 修正 2.21.3 前提与期望**

- 把「要求 GROOT.md 含调度引导段（`groot init` 已自动写入）」改为「主 Agent 通过 `call_agent` 工具描述发现子 Agent；`groot init` 创建的是空 GROOT.md，不写调度引导」。
- 更新「主 Agent 工具列表含 `call_agent`」：仅在已注册 ≥1 个子 Agent 时出现；空注册表时主 Agent 工具列表与 `/tools` 都不含 `call_agent` / `_builtin`。
- 把「`call_agent` task 超 `max_task_length` | 工具调用拒绝并返回错误说明」改为「返回可纠正的工具结果（非 error 事件），模型可缩短后重试」。
- 新增行：
  - 未注册的 `agent_name`：返回工具结果，列出当前可用名单。
  - 子 Agent 执行失败/超时：返回工具结果，主对话继续。
  - 非 MCP 的 `NodeRunError`：SSE 一条 `error` + `[DONE]`，ChatRecord `status=failed`。
  - task / 结果含中文：上限与截断按字符计，截断结果仍是合法 UTF-8。
- 在 2.21.1 新增行：目录名超过 31 字符 → 启动跳过并记 ERROR；UI 创建超过 31 字符 → 400。

- [ ] **Step 2: 新增 1.20 单元测试汇总**

在 `## 二、系统测试` 之前新增：

```markdown
### 1.20 子 Agent 调度加固测试

| 测试函数 | 测试内容 |
|---------|---------|
| TestSubAgentRegistry_HasEntries | 空/非空/Close 后注册表是否有条目 |
| TestShouldMountCallAgent | nil、空、非空注册表的挂载判断 |
| TestToolsHandler_EmptyRegistryHidesCallAgent | 空注册表时 `/tools` 不含 `_builtin` |
| TestCallAgentTool_UnknownAgent | 未注册名称返回工具结果并列出可用名单 |
| TestCallAgentTool_UnknownAgentNoEntries | 空注册表的未注册名称文案 |
| TestCallAgentTool_TaskTooLong | task 超限返回可纠正工具结果 |
| TestCallAgentTool_RunErrorBecomesToolResult | 子 Agent 执行失败回灌为工具结果 |
| TestCallAgentTool_BuildErrorBecomesToolResult | 子 Agent 构建失败回灌为工具结果并释放累加项 |
| TestCallAgentTool_ParentCancelReturnsError | 父 ctx 取消仍返回 error |
| TestCallAgentTool_ExecTimeoutFires | 子 Agent 超时回灌为工具结果 |
| TestCallAgentTool_TaskLimitCountsCharacters | task 上限按字符而非字节 |
| TestCallAgentTool_TruncatesByCharacters | 结果按字符截断且为合法 UTF-8 |
| TestActionForRunError | NodeRunError/MCP/连接错误/忽略的动作映射 |
| TestScanSubAgentDirs_NameTooLong | 超过 31 字符的子 Agent 目录被跳过 |
| TestGenerateChildChatID_MaxNameFitsColumn | 31 字符名称生成 64 字符 chat_id |
| TestScaffold_NameLimits | agent 名称 31 字符可建、32 字符拒绝（含原有 skill/mcp 规则） |
```

- [ ] **Step 3: 验证**

Run: `grep -n "agent_error\|自动写入调度引导段\|工具调用拒绝并返回错误说明" tests/TEST_CASES.md` → 无输出。
Run: `grep -n "1.20 子 Agent 调度加固测试" tests/TEST_CASES.md` → 命中。

- [ ] **Step 4: 悬空快照**

```bash
TMP_INDEX=$(mktemp -u); GIT_INDEX_FILE=$TMP_INDEX git add -A; TREE=$(GIT_INDEX_FILE=$TMP_INDEX git write-tree); SNAP=$(git commit-tree "$TREE" -m "snapshot: round2 task 4 test cases summary"); rm -f "$TMP_INDEX"; echo "snap=$SNAP"
```

---

## 完成前验证

- [ ] `gofmt -l internal/agent internal/memory internal/webfiles` 输出为空
- [ ] `go test ./internal/agent/ ./internal/memory/ ./internal/webfiles/` 全部通过
- [ ] `cd web && npm run build` 成功
- [ ] `python3 -m py_compile tests/python/conftest.py` 成功
- [ ] `git status --porcelain` 只包含计划涉及的文件
- [ ] 未执行任何 commit / push

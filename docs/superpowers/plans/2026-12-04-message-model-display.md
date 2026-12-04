# 消息底部显示模型 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 Web 聊天界面每条助手回复的底部信息栏展示本轮实际使用的顶层模型名。

**Architecture:** 流式消息从 SSE chunk 顶层 `model` 字段解析（只采纳无 `chat_id` 的顶层事件）；历史消息由后端 `memory.Message` 新增 `model` 字段并在 `GetHistory` 回填；前端 `ChatMessage` 携带模型名，`MessageFooter` 在「输出 tok」与「用时」之间渲染。

**Tech Stack:** Go 1.x + Hertz（后端历史接口）；Vue 3 + TypeScript + Pinia + Element Plus（前端）。

**Spec:** `docs/superpowers/specs/2026-12-04-message-model-display-design.md`

## Global Constraints

- 所有开发直接在 `master` 工作区进行，不创建分支或 worktree。
- 不自动 git commit；每个任务结束用悬空快照记录工作区状态（命令见每个任务的 Snapshot 步骤）。
- 前端不引入测试框架、不新增依赖；验证方式为 `npx vue-tsc -b` 类型检查。
- 模型名直接展示模型配置名称，不做厂商名映射。
- Go 代码遵循 `gofmt`；新增/修改的 `internal/` 逻辑必须有单元测试。
- 字段命名统一为 `model`（Go `Model`），JSON 标签 `model`。

## Review Focus

- 旧历史记录 `model` 为空：底部不渲染该项，其余布局不能变化。
- 子 Agent 委派事件的 chunk 带自己的模型名：绝不能覆盖顶层模型。
- 未显式选择模型（跟随 Agent / 默认模型）：展示解析后的实际模型，而非空值或请求值。
- 超长模型名：不得撑破底栏，省略号截断且 `title` 可看全名。
- 同一会话中途切换模型：每条历史消息展示各自轮次的模型，而不是最后一轮的模型。

---

### Task 1: 后端历史消息携带模型名

**Files:**
- Modify: `internal/memory/types.go:26-43`（`Message` 结构体）
- Modify: `internal/memory/manager.go:151`（`GetHistory` 组装消息）
- Test: `internal/memory/memory_test.go`（追加新测试）

**Interfaces:**
- Consumes: `repo.ChatRecord.Model string`（已存在，DB 列 `memory_chats.model`）
- Produces: `memory.Message.Model string`，JSON 键 `model`

- [ ] **Step 1: 写失败测试**

在 `internal/memory/memory_test.go` 末尾追加：

```go
// GetHistory 的消息应携带该轮实际使用的模型名；旧记录为空时保持空串。
func TestManager_GetHistory_Model(t *testing.T) {
	mgr := newTestManager(t)

	sessionID := "test_session_model"
	mgr.CreateSession(sessionID, "", "", "")

	first := time.Now().Add(-time.Minute)
	records := []*ChatRecord{
		{
			ChatID: "chat_model_001", SessionID: sessionID, Round: 1,
			Instruction: "问1", Result: "答1", Status: "completed",
			StartedAt: first, EndedAt: first, Model: "qwen3-max",
		},
		{
			ChatID: "chat_model_002", SessionID: sessionID, Round: 2,
			Instruction: "问2", Result: "答2", Status: "completed",
			StartedAt: time.Now(), EndedAt: time.Now(),
		},
	}
	for _, rec := range records {
		if err := mgr.SaveChatRecord(sessionID, rec); err != nil {
			t.Fatalf("SaveChatRecord(%s) 失败: %v", rec.ChatID, err)
		}
	}

	history, err := mgr.GetHistory(sessionID)
	if err != nil {
		t.Fatalf("GetHistory() 失败: %v", err)
	}
	if len(history.Messages) != 2 {
		t.Fatalf("GetHistory().Messages 长度 = %d, want 2", len(history.Messages))
	}
	if got := history.Messages[0].Model; got != "qwen3-max" {
		t.Errorf("Messages[0].Model = %q, want %q", got, "qwen3-max")
	}
	if got := history.Messages[1].Model; got != "" {
		t.Errorf("Messages[1].Model = %q, want 空串", got)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/memory/ -run TestManager_GetHistory_Model -v`
Expected: FAIL — `history.Messages[0].Model undefined (type memory.Message has no field or method Model)`

- [ ] **Step 3: 实现字段与回填**

`internal/memory/types.go` 的 `Message` 结构体，在 `ParentChatID` 之后、token 字段之前加入：

```go
	// 本轮实际使用的顶层模型名（模型配置名称）；旧记录为空。
	Model string `json:"model"`
```

`internal/memory/manager.go` 的 `GetHistory` 中，在 `ParentChatID: c.ParentChatID,` 之后加入：

```go
			Model:            c.Model,
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/memory/ -run 'TestManager_GetHistory' -v`
Expected: `PASS`，包含 `TestManager_GetHistory_Model`

- [ ] **Step 5: 全量回归该包**

Run: `go test ./internal/memory/...`
Expected: `ok  	github.com/zfd81/groot/internal/memory`

- [ ] **Step 6: Snapshot（不提交）**

```bash
export GIT_INDEX_FILE=$(mktemp -u); git read-tree HEAD && git add -A && \
tree=$(git write-tree) && snap=$(git commit-tree "$tree" -p HEAD -m "snapshot: task1 history model") && \
rm -f "$GIT_INDEX_FILE"; unset GIT_INDEX_FILE; echo "SNAPSHOT=$snap"
```

记录输出的 `SNAPSHOT=` 值到 `.superpowers/sdd/message-model-display/progress.md`。

---

### Task 2: SSE 解析与前端 API 类型携带模型名

**Files:**
- Modify: `web/src/api/sseChunk.ts:17-41`（`SseEvent` 与 `flattenChunk`）
- Modify: `web/src/api/types.ts:40-57`（`HistoryMessage`）

**Interfaces:**
- Consumes: 后端 chunk 顶层 `model`（字符串，已存在）
- Produces: `SseEvent.model?: string`；`HistoryMessage.model?: string`

- [ ] **Step 1: 扩展 `SseEvent`**

在 `SseEvent` 接口的 `root_chat_id?: string` 之后加入：

```ts
  // chunk 顶层 model：顶层事件为顶层执行者实际使用的模型，
  // 被委派执行的事件为其自身模型（消费方只采纳无 chat_id 的事件）。
  model?: string
```

- [ ] **Step 2: `flattenChunk` 透出顶层 model**

把 `meta` 的类型与赋值改为：

```ts
  const meta: Pick<SseEvent, 'session_id' | 'root_chat_id' | 'model'> = {}
  if (typeof raw.session_id === 'string') meta.session_id = raw.session_id
  if (typeof raw.id === 'string') meta.root_chat_id = raw.id
  if (typeof raw.model === 'string') meta.model = raw.model
```

其余分支（error / usage / choices）已通过 `...meta` 透出，不需再改。

- [ ] **Step 3: 扩展 `HistoryMessage`**

在 `web/src/api/types.ts` 的 `HistoryMessage` 中，`parent_chat_id` 之后加入：

```ts
  // 本轮实际使用的顶层模型名；旧版后端可能缺失
  model?: string
```

- [ ] **Step 4: 类型检查**

Run: `cd web && npx vue-tsc -b`
Expected: 无输出、退出码 0

- [ ] **Step 5: Snapshot**

命令同 Task 1 Step 6，消息改为 `snapshot: task2 sse model`。

---

### Task 3: 聊天状态携带并回填模型名

**Files:**
- Modify: `web/src/stores/chat.ts:41-67`（`ChatMessage`）
- Modify: `web/src/stores/chat.ts:247-275`（`openSession` 历史映射）
- Modify: `web/src/stores/chat.ts:369-374`（`send` 结束后的回填）
- Modify: `web/src/stores/chat.ts:380-382`（`applyEvent` 开头）

**Interfaces:**
- Consumes: `SseEvent.model?: string`、`HistoryMessage.model?: string`（Task 2）；`ChatRecord.model: string`（已存在）
- Produces: `ChatMessage.model?: string`

- [ ] **Step 1: `ChatMessage` 增加字段**

在 `promptTokens` / `completionTokens` 之后加入：

```ts
  // 本轮实际使用的顶层模型名（模型配置名称）；历史消息回填，流式消息取自
  // 顶层 SSE chunk 或流结束后的详情兜底。空值时不展示。
  model?: string
```

- [ ] **Step 2: `openSession` 透传历史模型**

在历史助手消息对象的 `completionTokens: m.completion_tokens,` 之后加入：

```ts
        model: m.model || undefined,
```

- [ ] **Step 3: `applyEvent` 采集顶层模型**

在 `applyEvent` 函数体最前面（`if (ev.event === 'error')` 之前）加入：

```ts
    // 只采纳顶层事件（无 chat_id）的模型：被委派执行的 chunk.model 是子 Agent
    // 自己的模型，不能覆盖整条回复的执行者模型。首个顶层 chunk 到达即可展示。
    if (!ev.chat_id && ev.model && !msg.model) msg.model = ev.model
```

- [ ] **Step 4: 流结束后的详情兜底**

把 `send` 的 `finally` 中现有回填块：

```ts
      void fetchStats().then((rec) => {
        if (rec && (rec.prompt_tokens || rec.completion_tokens)) {
          live.promptTokens = rec.prompt_tokens || 0
          live.completionTokens = rec.completion_tokens || 0
        }
      })
```

替换为：

```ts
      void fetchStats().then((rec) => {
        if (!rec) return
        if (rec.prompt_tokens || rec.completion_tokens) {
          live.promptTokens = rec.prompt_tokens || 0
          live.completionTokens = rec.completion_tokens || 0
        }
        // SSE 没拿到模型时用落库值兜底；已拿到则不覆盖。
        if (rec.model && !live.model) live.model = rec.model
      })
```

- [ ] **Step 5: 类型检查**

Run: `cd web && npx vue-tsc -b`
Expected: 无输出、退出码 0

- [ ] **Step 6: Snapshot**

命令同 Task 1 Step 6，消息改为 `snapshot: task3 store model`。

---

### Task 4: 底部信息栏展示模型名

**Files:**
- Modify: `web/src/components/chat/MessageFooter.vue:141-144`（完成态模板）
- Modify: `web/src/components/chat/MessageFooter.vue` 的 `<style scoped>`
- Modify: `README.md:341`（Web 界面聊天能力描述）

**Interfaces:**
- Consumes: `ChatMessage.model?: string`（Task 3）

- [ ] **Step 1: 模板中渲染模型**

在「输出 token」的 `<span>` 之后、「用时」的 `<span>` 之前插入：

```html
    <span v-if="message.model" class="stat model" :title="message.model">
      {{ message.model }}
    </span>
```

- [ ] **Step 2: 增加截断样式**

在 `<style scoped>` 的 `.stat.time` 规则之前加入：

```css
/* 模型名可能较长：限制宽度并省略，完整名称由 title 提供 */
.stat.model {
  display: inline-block;
  max-width: 220px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  vertical-align: bottom;
}
```

- [ ] **Step 3: 更新 README 能力描述**

把 `README.md` 第 341 行「聊天」一行改为：

```markdown
| 聊天 | 与 Agent 对话，流式输出，展示思考过程与工具调用详情；每条回复底部展示所用模型、token 用量与用时；支持上传附件（含预览与删除）、切换模型与 Agent、中断执行中的对话 |
```

- [ ] **Step 4: 类型检查与构建**

Run: `cd web && npx vue-tsc -b && npx vite build`
Expected: 类型检查无输出；vite 输出 `✓ built in ...`，退出码 0

- [ ] **Step 5: Snapshot**

命令同 Task 1 Step 6，消息改为 `snapshot: task4 footer model`。

---

### Task 5: 整体验证

**Files:** 无新增

- [ ] **Step 1: 后端相关测试**

Run: `go test ./internal/memory/... ./internal/api/handler/... ./internal/agent/...`
Expected: 全部 `ok`

- [ ] **Step 2: 前端类型检查与构建**

Run: `cd web && npx vue-tsc -b && npx vite build`
Expected: 退出码 0

- [ ] **Step 3: 手工核对清单（交给用户运行系统测试）**

- 旧会话：历史回复底部显示各轮模型；`model` 为空的消息不显示该项。
- 新对话：未选模型（跟随 Agent）时，回复底部显示解析后的实际模型。
- 含子 Agent 委派的回复：底部显示顶层模型，不是子 Agent 的模型。
- 中途切换模型的会话：各轮显示各自模型。
- 超长模型名：省略号截断，悬停显示完整名称。

- [ ] **Step 4: 整理进度账本**

汇总 `.superpowers/sdd/message-model-display/progress.md` 的快照记录，留给整体评审；用户确认提交前不删除。

# chat_id 统一格式与会话内主键 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 所有来源的 `chat_id` 由同一个函数生成、格式统一为 `{YYYYMMDDHHMMSSmmm}_{后缀}`，`memory_chats` 以 `(session_id, chat_id)` 为主键，定时任务的每次执行有独立的 `chat_id` 和真实的开始时间。

**Architecture:** 先把生成函数换成统一实现并切换委派调用点；再改三种方言的建表语句；然后让仓储层的三个读取方法带上 `session_id`；最后改定时任务的三个调用点并让执行器对零值开始时间兜底。文档与注释在代码之后统一同步。每个任务结束时全量 Go 测试保持通过。

**Tech Stack:** Go、sqlx（SQLite / MySQL / PostgreSQL）、Hertz、pytest（系统测试只改不跑）。

**Spec:** [chat_id 统一格式与会话内主键设计文档](../specs/2026-12-04-chat-id-unification-design.md)。实施者必须同时阅读设计文档；本计划只写设计文档没有定下的决定。

## Global Constraints

- 直接在 `master` 工作区开发。不建分支、不建 worktree、不执行 `git commit`、不改动 HEAD 与真实索引。
- 每个任务结束时做悬空快照，SHA 记入 `.superpowers/sdd/2026-12-04-chat-id-unification/progress.md`。命令使用临时索引，真实索引不受影响：

  ```bash
  IDX="$(git rev-parse --git-dir)/sdd-snapshot-index"
  GIT_INDEX_FILE="$IDX" git read-tree HEAD
  GIT_INDEX_FILE="$IDX" git add -A
  tree=$(GIT_INDEX_FILE="$IDX" git write-tree)
  git commit-tree "$tree" -p HEAD -m "snapshot: task N <name>"
  ```

- 每个实现任务先加载 `superpowers:test-driven-development`：先写失败测试并看到失败，再写最小实现，再验证通过。完成前加载 `superpowers:verification-before-completion`。
- Go 单元测试与源码同目录，`*_test.go`，命名 `Test<功能名>` 或 `Test<结构体>_<方法名>`。不引入新的测试工具或目录。
- 修改的 Go 文件运行 `gofmt -w`。编译产物只输出到 `dist/`。
- `chat_id` 格式固定为 `^\d{17}_[0-9a-z]{4}$`，共 22 个字符；时间部分取本地时区。
- `memory.MaxChildAgentNameLen = 31` 的数值与全部校验逻辑不变。
- 表结构只改三种方言的建表语句，不写任何 `ALTER TABLE`、补列或数据回填。
- 对外接口的路径、请求与响应字段不变。
- Python 系统测试（`tests/python/`）只修改，不运行；由用户运行。
- 设计文档遵守项目的输出结构规范：功能设计部分只做正面陈述，差异写在迭代说明章节。

## Review Focus

设计文档隐含、容易漏测的五种情况，各自的测试已写入对应任务：

1. 系统时钟回退后继续生成：`chat_id` 不得与回退前的重复，时间部分保持回退前的毫秒。（Task 1）
2. 同一毫秒内后缀越过 `zzzz`：回绕到 `0000`，不 panic、不产生 5 位后缀。（Task 1）
3. 两个会话存在相同的 `chat_id` 时删除其中一个会话：另一个会话的记录与委派树完整保留。（Task 3）
4. 用会话 A 的 `sid` 读取只存在于会话 B 的 `cid`，或两个会话都有的 `cid`：前者按不存在处理，后者只返回会话 A 的记录。（Task 3）
5. 定时任务配置了通知：任务轮与通知轮在同一会话内，两者的 `chat_id` 不同。（Task 4）

---

### Task 1: 统一的 `chat_id` 生成函数

**Files:**
- Modify: `internal/memory/idgen.go`
- Modify: `internal/repo/memory.go:1-16`（删除 `CompactChildPrefix` 及随之不用的 import）
- Modify: `internal/agent/delegation.go:176`
- Test: `internal/memory/idgen_test.go`（整体重写）
- Test: `internal/memory/memory_test.go:66-80`（删除 `TestGenerateChatID`，由 `idgen_test.go` 取代）
- Test: `internal/agent/delegation_test.go`（`TestDelegation_ParallelSameAgent`）

**Interfaces:**
- Produces: `func GenerateChatID() string`，返回值匹配 `^\d{17}_[0-9a-z]{4}$`。
- Produces（包内，供测试使用）:

  ```go
  type chatIDGenerator struct {
      mu      sync.Mutex
      lastMs  int64
      counter uint32
      offset  uint32
  }
  // next 不加锁，调用方须持有 g.mu。now 由调用方在锁内读取。
  func (g *chatIDGenerator) next(now time.Time) string
  ```

- Removes: `memory.GenerateChildChatID`、`memory.ChildChatParentPrefix`、`memory.CompactChildPrefix`、`repo.CompactChildPrefix`。
- Keeps: `memory.MaxChildAgentNameLen`（数值不变）、`GenerateSessionID`、`GenerateStepID`。

- [ ] **Step 1: 重写 `internal/memory/idgen_test.go`**

删除文件中现有的全部测试，写入：

```go
var chatIDPattern = regexp.MustCompile(`^\d{17}_[0-9a-z]{4}$`)

const chatIDSuffixSpan = 36 * 36 * 36 * 36

func suffixValue(t *testing.T, id string) uint64 {
	t.Helper()
	v, err := strconv.ParseUint(id[18:], 36, 32)
	if err != nil {
		t.Fatalf("suffix of %q is not base36: %v", id, err)
	}
	return v
}

var fixedNow = time.Date(2026, 12, 4, 10, 30, 0, 523_000_000, time.Local)

func TestGenerateChatID_Format(t *testing.T) {
	id := GenerateChatID()
	if len(id) != 22 || !chatIDPattern.MatchString(id) {
		t.Fatalf("GenerateChatID() = %q, want 22 chars matching %s", id, chatIDPattern)
	}
}

func TestChatIDGenerator_TimePartIsLocalMillisecond(t *testing.T) {
	g := &chatIDGenerator{}
	if id := g.next(fixedNow); !strings.HasPrefix(id, "20261204103000523_") {
		t.Fatalf("id = %q, want prefix 20261204103000523_", id)
	}
}

func TestChatIDGenerator_SameMillisecondIncrements(t *testing.T) {
	g := &chatIDGenerator{}
	a, b, c := g.next(fixedNow), g.next(fixedNow), g.next(fixedNow)
	base := suffixValue(t, a)
	if suffixValue(t, b) != (base+1)%chatIDSuffixSpan || suffixValue(t, c) != (base+2)%chatIDSuffixSpan {
		t.Fatalf("suffixes %q %q %q are not consecutive", a[18:], b[18:], c[18:])
	}
}

func TestChatIDGenerator_SuffixWrapsAround(t *testing.T) {
	g := &chatIDGenerator{}
	g.next(fixedNow)
	g.offset, g.counter = chatIDSuffixSpan-1, 0
	if got := g.next(fixedNow)[18:]; got != "zzzz" {
		t.Fatalf("suffix = %q, want zzzz", got)
	}
	if got := g.next(fixedNow); got[18:] != "0000" || len(got) != 22 {
		t.Fatalf("id after wrap = %q, want 22 chars ending in 0000", got)
	}
}

func TestChatIDGenerator_ClockRollbackKeepsLastMillisecond(t *testing.T) {
	g := &chatIDGenerator{}
	first := g.next(fixedNow)
	second := g.next(fixedNow.Add(-5 * time.Second))
	if second[:17] != "20261204103000523" {
		t.Errorf("time part after rollback = %q, want 20261204103000523", second[:17])
	}
	if suffixValue(t, second) != (suffixValue(t, first)+1)%chatIDSuffixSpan {
		t.Errorf("suffix after rollback %q does not follow %q", second[18:], first[18:])
	}
}

func TestGenerateChatID_ConcurrentNoDuplicates(t *testing.T) {
	const workers, perWorker = 64, 2000
	ids := make(chan string, workers*perWorker)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < perWorker; j++ {
				ids <- GenerateChatID()
			}
		}()
	}
	wg.Wait()
	close(ids)
	seen := make(map[string]struct{}, workers*perWorker)
	for id := range ids {
		if !chatIDPattern.MatchString(id) {
			t.Fatalf("id %q does not match %s", id, chatIDPattern)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate chat id: %s", id)
		}
		seen[id] = struct{}{}
	}
}
```

同时删除 `internal/memory/memory_test.go` 中的 `TestGenerateChatID`。

- [ ] **Step 2: 给 `TestDelegation_ParallelSameAgent` 加格式断言**

在 `internal/agent/delegation_test.go` 该测试中，`if len(ids) != 2` 判断之后加入：

```go
	chatIDPattern := regexp.MustCompile(`^\d{17}_[0-9a-z]{4}$`)
	for _, rec := range children {
		if !chatIDPattern.MatchString(rec.ChatID) {
			t.Errorf("delegated chat_id = %q, want %s", rec.ChatID, chatIDPattern)
		}
	}
```

- [ ] **Step 3: 运行，确认失败**

Run: `go test ./internal/memory/ ./internal/agent/ -run 'ChatID|TestDelegation_ParallelSameAgent' 2>&1 | tail -20`
Expected: `internal/memory` 编译失败（`chatIDGenerator` 未定义）；`internal/agent` 的格式断言失败（旧格式带发起方 ID 与 Agent 名）。

- [ ] **Step 4: 实现**

`internal/memory/idgen.go`：

- `GenerateChatID()`：对包级 `chatIDGenerator` 加锁，锁内读取 `time.Now()`，调用 `next`。
- `next(now)` 按设计文档 1.4.2 的四个步骤实现。时钟回退时，时间部分由 `lastMs` 换算（本地时区）。随机起点用 `crypto/rand`，取值范围 `0` 到 `36^4-1`。
- 删除 `GenerateChildChatID`、`ChildChatParentPrefix`、`CompactChildPrefix` 及其包级状态变量；保留 `base36Encode4`。
- `MaxChildAgentNameLen` 的注释改为：`MaxChildAgentNameLen 是 Agent 名允许的最大字符数（Unicode 码点）。`

`internal/repo/memory.go`：删除 `CompactChildPrefix` 和不再使用的 `crypto/sha256`、`fmt` import。

`internal/agent/delegation.go:176`：改为 `childID := memory.GenerateChatID()`。

- [ ] **Step 5: 运行，确认通过**

Run: `gofmt -l internal/memory internal/repo internal/agent; go build ./... && go test ./internal/memory/ ./internal/agent/ ./internal/repo/... -count=1 2>&1 | tail -20`
Expected: `gofmt` 无输出；三个包全部 `ok`。`internal/agent` 中若有其它测试因委派 `chat_id` 不再含发起方 ID 或 Agent 名而失败，把该断言改为依据 `ParentChatID` 与 `AgentName` 字段判断。

- [ ] **Step 6: 快照**

按 Global Constraints 的命令做快照，SHA 与本任务的测试输出摘要记入 `progress.md`。

---

### Task 2: `memory_chats` 联合主键与索引

**Files:**
- Modify: `internal/db/migrate.go`（SQLite `:84`、`:109`；MySQL `:245`、`:265-269`；PostgreSQL `:406`、`:431`）
- Test: `internal/db/migrate_test.go`

**Interfaces:**
- Produces: `memory_chats` 主键 `(session_id, chat_id)`；索引 `idx_mc_root` 建在 `(session_id, root_chat_id)`。
- Consumes: 无。

- [ ] **Step 1: 修改与新增测试**

`TestDDLStatements_MemoryChatsRelationColumnsAndIndex` 中三个方言的索引期望值改为：

```go
{DialectSQLite, "CREATE INDEX IF NOT EXISTS idx_mc_root ON memory_chats(session_id, root_chat_id)"},
{DialectMySQL, "KEY idx_mc_root (session_id, root_chat_id)"},
{DialectPostgres, "CREATE INDEX IF NOT EXISTS idx_mc_root ON memory_chats(session_id, root_chat_id)"},
```

并在同一循环内加入主键断言：

```go
		if !strings.Contains(createStmt, "PRIMARY KEY (session_id, chat_id)") || strings.Count(createStmt, "PRIMARY KEY") != 1 {
			t.Errorf("dialect %v: memory_chats 的主键应只有 PRIMARY KEY (session_id, chat_id):\n%s", test.dialect, createStmt)
		}
```

`TestMigrate_FreshDBHasMemoryChatsRelationColumnsAndIndex` 的索引列断言改为：

```go
	if len(indexed) != 2 || indexed[0] != "session_id" || indexed[1] != "root_chat_id" {
		t.Errorf("idx_mc_root columns = %v, want [session_id root_chat_id]", indexed)
	}
```

新增：

```go
// TestMigrate_MemoryChatsPrimaryKeyIsSessionAndChat chat_id 的唯一范围是所属会话：
// 不同会话可以有相同的 chat_id，同一会话内重复被拒绝。
func TestMigrate_MemoryChatsPrimaryKeyIsSessionAndChat(t *testing.T) {
	sqlxDB := openEmptyDB(t)
	if err := Migrate(sqlxDB, DialectSQLite); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	insert := `INSERT INTO memory_chats (chat_id, session_id, round, instruction, status, started_at)
		VALUES (?, ?, 1, '', 'completed', 1757734800000)`
	for _, sid := range []string{"s1", "s2"} {
		if _, err := sqlxDB.Exec(insert, "20261204103000523_k3f9", sid); err != nil {
			t.Fatalf("insert into %s: %v", sid, err)
		}
	}
	if _, err := sqlxDB.Exec(insert, "20261204103000523_k3f9", "s1"); err == nil {
		t.Fatal("同一会话内重复的 chat_id 应违反主键约束")
	}
}
```

- [ ] **Step 2: 运行，确认失败**

Run: `go test ./internal/db/ -run 'MemoryChats' -count=1 2>&1 | tail -20`
Expected: 三个测试失败（缺少联合主键、索引列不符、向 `s2` 插入时主键冲突）。

- [ ] **Step 3: 修改三种方言的建表语句**

- `chat_id` 列去掉 `PRIMARY KEY`，保留 `NOT NULL`。
- 表内最后一列之后加 `PRIMARY KEY (session_id, chat_id)`。MySQL 中它位于各 `KEY` 子句之前。
- `idx_mc_root` 改为 `(session_id, root_chat_id)`。
- 列的顺序与其余定义不动。

- [ ] **Step 4: 运行，确认通过**

Run: `gofmt -l internal/db; go test ./internal/db/ -count=1 2>&1 | tail -5 && go test ./... 2>&1 | grep -v "no test files" | grep -v "^ok"; echo "exit=$?"`
Expected: `gofmt` 无输出；`internal/db` 为 `ok`；全量测试无失败行。

- [ ] **Step 5: 快照**

---

### Task 3: 仓储层按会话读取

**Files:**
- Modify: `internal/repo/memory.go:122-127`（接口与注释）
- Modify: `internal/repo/memorydb/memory.go:299-334`
- Modify: `internal/memory/manager.go:279-309`
- Test: `internal/repo/memorydb/memory_test.go`、`internal/repo/memorydb/parent_chat_test.go`（现有调用补上会话参数）
- Test: `internal/memory/manager_test.go`

**Interfaces:**
- Consumes: Task 2 的联合主键。
- Produces（`repo.MemoryRepo`）:

  ```go
  GetChat(ctx context.Context, sessionID, chatID string) (*ChatRecord, error)
  ListExecutions(ctx context.Context, sessionID, rootChatID string) ([]*ChatRecord, error)
  SumExecutionTokens(ctx context.Context, sessionID, rootChatID string) (TokenSum, error)
  ```

- 不变: `memory.Manager.GetChatRecord(sessionID, chatID string)`、`memory.Manager.ListExecutions(sessionID, rootChatID string)` 的签名与返回约定。

- [ ] **Step 1: 写失败测试（仓储层）**

在 `internal/repo/memorydb/memory_test.go` 新增：

```go
// TestMemoryRepo_SameChatIDInTwoSessions 两个会话各有一棵 chat_id 完全相同的委派树：
// 读取只返回本会话的数据，删除一个会话不影响另一个。
func TestMemoryRepo_SameChatIDInTwoSessions(t *testing.T) {
	r := newMemRepo(t)
	ctx := context.Background()
	base := time.UnixMilli(1700000000000)
	for _, sid := range []string{"s-a", "s-b", "s-empty"} {
		r.CreateSession(ctx, &repo.Session{SessionID: sid, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	}
	for _, s := range []struct {
		sid, instruction string
		rootPrompt       int
	}{{"s-a", "question a", 10}, {"s-b", "question b", 1000}} {
		root, children := treeRecords(s.sid, "root", base)
		root.Instruction, root.PromptTokens, root.TotalTokens = s.instruction, s.rootPrompt, s.rootPrompt+1
		if err := r.SaveChatTree(ctx, root, children); err != nil {
			t.Fatalf("SaveChatTree(%s): %v", s.sid, err)
		}
	}

	for sid, want := range map[string]string{"s-a": "question a", "s-b": "question b"} {
		got, err := r.GetChat(ctx, sid, "root")
		if err != nil || got.Instruction != want || got.SessionID != sid {
			t.Errorf("GetChat(%s, root) = %+v, %v; want instruction %q", sid, got, err, want)
		}
		recs, err := r.ListExecutions(ctx, sid, "root")
		if err != nil || len(recs) != 3 {
			t.Fatalf("ListExecutions(%s, root) = %d records, %v; want 3", sid, len(recs), err)
		}
		for _, rec := range recs {
			if rec.SessionID != sid {
				t.Errorf("ListExecutions(%s) returned a record of session %s", sid, rec.SessionID)
			}
		}
	}
	if _, err := r.GetChat(ctx, "s-empty", "root"); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("GetChat(s-empty, root) err = %v, want ErrNotFound", err)
	}

	sumA, _ := r.SumExecutionTokens(ctx, "s-a", "root")
	sumB, _ := r.SumExecutionTokens(ctx, "s-b", "root")
	if (sumA != repo.TokenSum{Prompt: 60, Completion: 6, Total: 66}) {
		t.Errorf("sum s-a = %+v, want 60/6/66", sumA)
	}
	if (sumB != repo.TokenSum{Prompt: 1050, Completion: 6, Total: 1056}) {
		t.Errorf("sum s-b = %+v, want 1050/6/1056", sumB)
	}

	if err := r.DeleteSession(ctx, "s-a"); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if _, err := r.GetChat(ctx, "s-a", "root"); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("GetChat(s-a, root) after delete err = %v, want ErrNotFound", err)
	}
	if recs, err := r.ListExecutions(ctx, "s-b", "root"); err != nil || len(recs) != 3 {
		t.Errorf("s-b tree after deleting s-a = %d records, %v; want 3", len(recs), err)
	}
}
```

把 `memory_test.go`（12 处）与 `parent_chat_test.go`（2 处）中现有的 `GetChat`、`ListExecutions`、`SumExecutionTokens` 调用补上各自测试已在使用的会话 ID。

- [ ] **Step 2: 写失败测试（Manager）**

在 `internal/memory/manager_test.go` 新增：

```go
func TestManager_SameChatIDInTwoSessions(t *testing.T) {
	mgr := newTestManager(t)
	base := time.UnixMilli(1700000000000)
	for _, s := range []struct {
		sid   string
		total int
	}{{"m-a", 11}, {"m-b", 500}} {
		if err := mgr.CreateSession(s.sid, "", "", ""); err != nil {
			t.Fatal(err)
		}
		root := &ChatRecord{ChatID: "root", Instruction: "q " + s.sid, Status: "completed", StartedAt: base, TotalTokens: s.total}
		children := []*ChatRecord{{ChatID: "child", ParentChatID: "root", AgentName: "weather", Status: "completed", StartedAt: base.Add(time.Second), TotalTokens: 1}}
		if err := mgr.SaveChatTree(s.sid, root, children); err != nil {
			t.Fatalf("SaveChatTree(%s): %v", s.sid, err)
		}
	}
	if err := mgr.CreateSession("m-empty", "", "", ""); err != nil {
		t.Fatal(err)
	}

	for sid, wantTotal := range map[string]int{"m-a": 12, "m-b": 501} {
		rec, err := mgr.GetChatRecord(sid, "root")
		if err != nil || rec.Instruction != "q "+sid {
			t.Errorf("GetChatRecord(%s, root) = %+v, %v", sid, rec, err)
		}
		recs, sum, err := mgr.ListExecutions(sid, "root")
		if err != nil || len(recs) != 2 || sum.Total != wantTotal {
			t.Errorf("ListExecutions(%s, root) = %d records, total %d, %v; want 2 records, total %d", sid, len(recs), sum.Total, err, wantTotal)
		}
	}
	if _, err := mgr.GetChatRecord("m-empty", "root"); err == nil {
		t.Error("GetChatRecord(m-empty, root) should fail: the record belongs to other sessions")
	}
	recs, sum, err := mgr.ListExecutions("m-empty", "root")
	if err != nil || recs == nil || len(recs) != 0 || sum.Total != 0 {
		t.Errorf("ListExecutions(m-empty, root) = %+v, %+v, %v; want empty non-nil slice and zero sum", recs, sum, err)
	}
}
```

- [ ] **Step 3: 运行，确认失败**

Run: `go test ./internal/repo/memorydb/ ./internal/memory/ -count=1 2>&1 | tail -20`
Expected: `internal/repo/memorydb` 编译失败（参数个数不符）。`internal/memory` 的新测试失败或编译失败。

- [ ] **Step 4: 实现**

- `internal/repo/memory.go`：按 Interfaces 修改三个方法的签名；注释写明查询限定在 `sessionID` 之内，`GetChat` 在该会话内找不到时返回 `ErrNotFound`。
- `internal/repo/memorydb/memory.go`：
  - `GetChat`：`WHERE session_id=? AND chat_id=?`
  - `ListExecutions`：`WHERE session_id=? AND root_chat_id=? ORDER BY started_at ASC, chat_id ASC`
  - `SumExecutionTokens`：`WHERE session_id=? AND root_chat_id=?`
- `internal/memory/manager.go`：`GetChatRecord` 与 `ListExecutions` 把 `sessionID` 传给仓储层，去掉读出记录后比对 `SessionID` 的判断。返回约定不变：记录不存在时 `GetChatRecord` 返回错误；根记录不存在时 `ListExecutions` 返回非 nil 空切片与零合计。

- [ ] **Step 5: 运行，确认通过**

Run: `gofmt -l internal/repo internal/memory; go build ./... && go vet ./internal/repo/... ./internal/memory/ && go test ./... 2>&1 | grep -v "no test files" | grep -v "^ok"; echo "exit=$?"`
Expected: `gofmt` 无输出；全量测试无失败行。

- [ ] **Step 6: 快照**

---

### Task 4: 定时任务的 `chat_id` 与开始时间

**Files:**
- Modify: `internal/schedule/runner.go:73-79`、`:93-103`、`:144-150`、`:160-168`
- Modify: `internal/schedule/notify.go:74-80`
- Modify: `internal/agent/executor.go:129-160`
- Create: `internal/schedule/export_test.go`
- Create: `internal/schedule/runner_test.go`（`package schedule_test`）
- Test: `internal/schedule/notify_test.go:157-159`
- Test: `internal/agent/executor_test.go`

**Interfaces:**
- Consumes: Task 1 的 `memory.GenerateChatID()`。
- Produces: 任务轮与通知轮的 `agent.Task.ID` 均为 `memory.GenerateChatID()` 的返回值；任务轮的 `agent.Task.StartTime` 等于 `ExecutionRecord.StartedAt`；`ExecutionRecord.ChatID` 等于任务轮的 `agent.Task.ID`（定时触发与立即执行两条路径）。
- Produces: `agent.Executor.Execute` 在 `task.StartTime` 为零值时把它设为执行开始的时刻。
- Produces（仅测试编译）:

  ```go
  // internal/schedule/export_test.go，package schedule
  func NewRunnerWithExecutor(exec taskExecutor, mem *memory.Manager, storage *Storage, log *logger.Logger) *Runner
  ```

说明：`scheduledb` 依赖 `schedule`，包内测试导入它会形成循环，因此 Runner 的测试放在 `schedule_test` 包，通过 `export_test.go` 注入执行器替身。

- [ ] **Step 1: 写失败测试（Runner）**

新建 `internal/schedule/runner_test.go`：

```go
package schedule_test

var chatIDPattern = regexp.MustCompile(`^\d{17}_[0-9a-z]{4}$`)

// recordingExecutor 记录每次调用收到的会话与任务，并把任务标记为完成。
type recordingExecutor struct {
	sessions []string
	tasks    []*agent.Task
}

func (e *recordingExecutor) Execute(_ context.Context, sessionID string, task *agent.Task, _ agent.EventWriter) {
	e.sessions = append(e.sessions, sessionID)
	e.tasks = append(e.tasks, task)
	task.Status = agent.StatusCompleted
}

// newRunnerFixture 用同一个 SQLite 库建会话库、调度库与 Runner。
func newRunnerFixture(t *testing.T) (*schedule.Runner, *schedule.Storage, *recordingExecutor)

func TestRunner_ChatIDPerExecution(t *testing.T) {
	runner, storage, exec := newRunnerFixture(t)
	scheduled, manual := sampleTask("t-run"), sampleTask("t-now")
	for _, task := range []*schedule.Task{scheduled, manual} {
		if err := storage.SaveTask(task); err != nil {
			t.Fatalf("SaveTask: %v", err)
		}
	}

	runner.Run("t-run")()
	if err := runner.RunImmediate(manual); err != nil {
		t.Fatalf("RunImmediate: %v", err)
	}

	if len(exec.tasks) != 2 {
		t.Fatalf("executor called %d times, want 2", len(exec.tasks))
	}
	if exec.tasks[0].ID == exec.tasks[1].ID {
		t.Errorf("both executions share chat_id %q", exec.tasks[0].ID)
	}
	for i, taskID := range []string{"t-run", "t-now"} {
		got := exec.tasks[i]
		if !chatIDPattern.MatchString(got.ID) {
			t.Errorf("%s chat_id = %q, want %s", taskID, got.ID, chatIDPattern)
		}
		records, err := storage.LoadExecutions(taskID)
		if err != nil || len(records) != 1 {
			t.Fatalf("LoadExecutions(%s) = %d records, %v; want 1", taskID, len(records), err)
		}
		rec := records[0]
		if rec.ChatID != got.ID {
			t.Errorf("%s execution record chat_id = %q, want %q", taskID, rec.ChatID, got.ID)
		}
		if rec.SessionID != exec.sessions[i] {
			t.Errorf("%s execution record session_id = %q, want %q", taskID, rec.SessionID, exec.sessions[i])
		}
		if got.StartTime.IsZero() || got.StartTime.UnixMilli() != rec.StartedAt.UnixMilli() {
			t.Errorf("%s task StartTime = %v, want execution record started_at %v", taskID, got.StartTime, rec.StartedAt)
		}
	}
}

func TestRunner_NotifyRoundHasOwnChatID(t *testing.T) {
	runner, storage, exec := newRunnerFixture(t)
	task := sampleTask("t-notify")
	task.Notification = schedule.NotificationConfig{OnSuccess: "发一封邮件"}
	if err := storage.SaveTask(task); err != nil {
		t.Fatalf("SaveTask: %v", err)
	}

	runner.Run("t-notify")()

	if len(exec.tasks) != 2 {
		t.Fatalf("executor called %d times, want 2 (task round, notify round)", len(exec.tasks))
	}
	taskRound, notifyRound := exec.tasks[0], exec.tasks[1]
	if notifyRound.Caller != "schedule_notify" {
		t.Fatalf("second call caller = %q, want schedule_notify", notifyRound.Caller)
	}
	if exec.sessions[0] != exec.sessions[1] {
		t.Errorf("notify round ran in session %q, want %q", exec.sessions[1], exec.sessions[0])
	}
	if !chatIDPattern.MatchString(notifyRound.ID) || notifyRound.ID == taskRound.ID {
		t.Errorf("notify chat_id = %q (task round %q), want a distinct id matching %s", notifyRound.ID, taskRound.ID, chatIDPattern)
	}
}
```

`newRunnerFixture` 的做法：`db.Open(nil, t.TempDir())` 得到连接与方言，`memory.NewManager(logger.NewNop(), memorydb.New(...))`，`schedule.NewStorage(scheduledb.New(...), logger.NewNop())`，再调用 `schedule.NewRunnerWithExecutor`。`sampleTask` 已在 `storage_test.go` 中定义。

新建 `internal/schedule/export_test.go`，内容为 Interfaces 中的 `NewRunnerWithExecutor`。

- [ ] **Step 2: 修改通知轮断言，写执行器测试**

`internal/schedule/notify_test.go:157-159` 改为：

```go
			if !regexp.MustCompile(`^\d{17}_[0-9a-z]{4}$`).MatchString(fe.task.ID) {
				t.Errorf("通知轮 ID 应为统一格式的 chat_id，实际 %q", fe.task.ID)
			}
```

`internal/agent/executor_test.go` 新增：

```go
// TestExecutor_ZeroStartTimeUsesExecutionStart 任务未设置开始时间时，
// 落库的 started_at 是执行开始的时刻，耗时不失真。
func TestExecutor_ZeroStartTimeUsesExecutionStart(t *testing.T) {
	fx := newExecutorFixture(t, 0, map[string]string{
		MainAgentName: agentMD("", "m-groot", "agents: []", "groot 的提示词"),
	})
	fx.setModel("m-groot", answerModel("回答"))

	before := time.Now().Truncate(time.Millisecond)
	fx.run(t, &Task{ID: "chat-zero-start", Instruction: "问题"})
	after := time.Now()

	rec := fx.record(t, "chat-zero-start")
	if rec.StartedAt.Before(before) || rec.StartedAt.After(after) {
		t.Errorf("started_at = %v, want between %v and %v", rec.StartedAt, before, after)
	}
	if rec.DurationMs < 0 || rec.DurationMs > 10_000 {
		t.Errorf("duration_ms = %d, want a real duration under 10s", rec.DurationMs)
	}
}
```

- [ ] **Step 3: 运行，确认失败**

Run: `go test ./internal/schedule/ ./internal/agent/ -run 'TestRunner_|TestExecutor_ZeroStartTime' -count=1 2>&1 | tail -30`
Expected: `TestRunner_ChatIDPerExecution` 失败（`chat_id` 为任务 ID、执行记录的 `chat_id` 不符、`StartTime` 为零值）；`TestRunner_NotifyRoundHasOwnChatID` 与 `TestRunner_Notify` 失败（ID 为 `{session_id}-notify`）；`TestExecutor_ZeroStartTimeUsesExecutionStart` 失败（`started_at` 为零值时间）。

- [ ] **Step 4: 实现**

- `runner.go` 的 `Run` 与 `RunImmediate`：`agentTask.ID = memory.GenerateChatID()`，`agentTask.StartTime = startTime`；两处 `ExecutionRecord` 的 `ChatID` 都取 `agentTask.ID`。
- `notify.go`：`notifyTask.ID = memory.GenerateChatID()`。
- `executor.go` 的 `Execute`：在 `NewExecutionTree` 之前，`task.StartTime` 为零值时设为 `time.Now()`。

- [ ] **Step 5: 运行，确认通过**

Run: `gofmt -l internal/schedule internal/agent; go build ./... && go vet ./internal/schedule/ ./internal/agent/ && go test ./... 2>&1 | grep -v "no test files" | grep -v "^ok"; echo "exit=$?"`
Expected: `gofmt` 无输出；全量测试无失败行。

- [ ] **Step 6: 快照**

---

### Task 5: 文档、注释与系统测试同步

**Files:**
- Modify: `README.md`
- Modify: `tests/TEST_CASES.md`
- Modify: `docs/superpowers/specs/` 下十份设计文档（见 Step 3）
- Modify: `internal/webfiles/service.go:272-274`（注释）
- Modify: `web/src/components/files/ScaffoldDialog.vue:24-27`（注释）
- Modify: `tests/python/conftest.py:603-608`、`tests/python/test_id_formats.py`、`tests/python/test_multi_agent_real_llm.py:704-719`

**Interfaces:**
- Consumes: Task 1 到 Task 4 的最终行为。
- Produces: 无代码接口。

本任务不改变任何程序行为，不需要先写失败测试。

- [ ] **Step 1: `README.md`**

- `:1054`：Agent 名最多 31 个字符的说明去掉"Agent 名会拼入被委派执行的 `chat_id`"这一理由，保留校验位置的说明。
- `:1157`：被委派事件字段表中 `chat_id` 的格式写为 `{YYYYMMDDHHMMSSmmm}_{后缀}`，固定 22 个字符。
- 附录 C（`:3705-3719`）：`chat_id` 合并为一行，格式 `{YYYYMMDDHHMMSSmmm}_{后缀}`，示例 `20261204103000523_k3f9`；说明写明所有来源（顶层对话、被委派执行、定时任务、定时任务通知）使用同一格式，在所属会话内唯一，父子关系以 `parent_chat_id`、`root_chat_id` 为准。删除紧凑前缀与"31 个字符由此而来"的说明。
- 附录 E 之后新增 `### F. 迭代说明：chat_id 统一格式`，内容取设计文档 2.1 中对使用者可见的条目（格式变化、主键变化需删库重建、定时任务的 `chat_id` 与开始时间）。原 `F. 联系与支持` 顺延为 `G`，并用 `grep -n "#f-联系与支持" README.md` 修正指向它的锚点。
- 用 `grep -nE "\-notify|HHMMSSmmm|紧凑" README.md` 检查其余遗留描述。

- [ ] **Step 2: `tests/TEST_CASES.md`**

- `:378` `TestRunner_Notify`：ID 的描述改为"统一格式的 `chat_id`"。
- `:759-760`：删除 `TestGenerateChildChatID_MaxNameFitsColumn`、`TestGenerateChildChatID_LongParentCompacts` 两行，以及文件中其余 `TestGenerateChildChatID_*`、`TestCompactChildPrefixUsesFullParentSHA`、旧 `TestGenerateChatID` 的行。
- `:1211` `TC-MA-120`：`chat_id` 的描述改为统一格式，关联以 `parent_chat_id`、`root_chat_id` 为准。
- 系统测试用例中描述 `chat_id` 为 17 位纯数字的条目（`TC-ID-005`、`TC-ID-006` 等）改为统一格式。
- 在对应章节加入 Task 1 到 Task 4 新增的全部测试函数及一句话说明。

- [ ] **Step 3: 设计文档**

每份文档：迭代说明章节之前的段落改为对新行为的正面陈述；在该文档的迭代说明章节加一条，写明日期 `2026-12-04` 与本次调整，并指向《chat_id 统一格式与会话内主键设计文档》。

| 文档 | 位置 | 改成什么 |
|------|------|----------|
| `2026-12-03-unified-agent-design.md` | `:251`、`:314` | 执行 ID 由 `memory.GenerateChatID()` 生成；索引 `idx_mc_root` 建在 `(session_id, root_chat_id)`，主键 `(session_id, chat_id)` |
| `2026-05-11-memory-design.md` | `:36-47`、`:76` | ID 表中 `chat_id` 只有一种格式；删除子 ID 的拼接规则与紧凑前缀；`chat_id` 与 `session_id` 组成主键 |
| `2026-05-16-api-design.md` | `:60-63`、`:256` | 同上的 ID 表；流程图中的生成函数说明 |
| `2026-06-10-database-backend-design.md` | `:255-263`、`:563` | ID 表、`memory_chats` 主键与 `chat_id` 列说明 |
| `2026-05-11-schedule-design.md` | `:205`、`:210`、`:228` | `agent.Task` 的 ID 与 `StartTime`；调度执行记录的 `chat_id` 取任务轮的顶层 `chat_id`；立即执行路径同样填写 |
| `2026-09-30-schedule-notification-design.md` | `:56` | 通知轮的 ID 由 `memory.GenerateChatID()` 生成 |
| `2026-12-01-subagent-units-cleanup-design.md` | `:39-44` | 31 个字符是 Agent 的命名规则，不再写由 `chat_id` 列宽推导 |
| `2026-12-02-solo-chat-history-design.md` | `:47` | 内部记录的 `chat_id` 由 `memory.GenerateChatID()` 生成 |
| `2026-12-01-runtime-hardening-design.md` | `:27` | 删除对 `GenerateChildChatID` 长度与紧凑前缀的描述，改述统一格式固定 22 个字符 |
| `2026-04-18-groot-agent-design.md` | `:310` | `GenerateChatID()` 的格式说明 |

行号以当前文件为准，改动前先用 `grep -nE "HHMMSSmmm|GenerateChildChatID|GenerateChatID|CompactChildPrefix|-notify|31 个字符" docs/superpowers/specs/*.md` 重新定位。

不改 `2026-05-24-multi-agent-design.md`。

- [ ] **Step 4: 代码注释**

- `internal/webfiles/service.go:272-274`：去掉"Agent 名会拼进 VARCHAR(64) 的 chat_id"。
- `web/src/components/files/ScaffoldDialog.vue:24-27`：`MAX_AGENT_NAME_LEN` 的注释改为"与后端 `memory.MaxChildAgentNameLen` 一致"，去掉列宽余量的推导。

只改注释文字，数值与逻辑不动，不需要重新构建前端。

- [ ] **Step 5: Python 系统测试**

- `tests/python/conftest.py` 的 `assert_chat_id_format`：断言 `re.fullmatch(r"\d{17}_[0-9a-z]{4}", chat_id)`，文档字符串同步。
- `tests/python/test_id_formats.py`：`len(chat_id) == 17` 与 `chat_id.isdigit()` 的断言改为调用 `assert_chat_id_format`；用例说明文字同步。
- `tests/python/test_multi_agent_real_llm.py:711-717`：删除"以发起方开头""以 Agent 名结尾"两条断言，改为被委派记录的 `chat_id` 符合统一格式；保留 `child_parent`、`child_root` 的断言。

- [ ] **Step 6: 验证**

Run:
```bash
python3 -m py_compile tests/python/conftest.py tests/python/test_id_formats.py tests/python/test_multi_agent_real_llm.py && echo py-ok
gofmt -l internal/webfiles; go build ./... && echo build-ok
grep -rnE "GenerateChildChatID|CompactChildPrefix|ChildChatParentPrefix" --include="*.go" internal cmd pkg tests; echo "go-residual-exit=$?"
grep -nE "GenerateChildChatID|\{发起方 chat_id\}|-notify" README.md tests/TEST_CASES.md
```
Expected: `py-ok`、`build-ok`；Go 源码中无残留（`go-residual-exit=1`）；README 与 `TEST_CASES.md` 中的残留只出现在迭代说明里。

- [ ] **Step 7: 快照**

---

### Task 6: 整体验证

**Files:** 无新增改动。

- [ ] **Step 1: 全量检查**

Run:
```bash
gofmt -l cmd internal pkg tests/sysdb
go vet ./...
go test ./... -count=1 2>&1 | grep -v "no test files"
go build -o dist/groot ./cmd/groot && echo build-ok
```
Expected: `gofmt` 只可能列出本计划未触碰的既有文件（`internal/db/dialect.go`）；`go vet` 无输出；所有包 `ok`；`build-ok`。

- [ ] **Step 2: 对照设计文档逐条核对**

逐项核对设计文档 1.3 能力清单的七条与 2.1 的每一条差异，各自指出对应的代码位置与测试。发现缺口时回到对应任务补齐，不在本任务内新增功能。

- [ ] **Step 3: 最终快照**

`progress.md` 中记录每个任务的快照 SHA 与真实验证输出摘要。整体评审通过后删除 `.superpowers/sdd/2026-12-04-chat-id-unification/`。

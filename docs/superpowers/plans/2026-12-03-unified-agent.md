# 统一 Agent 机制 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 `groot` 与其他 Agent 使用同一种定义、同一个注册表、同一条装配与执行路径、同一个 `call_agent` 委派工具和同一种落库记录，并支持多层委派。

**Architecture:** 先并行建好新部件（定义解析、`AgentRegistry`、执行树、装配函数、新委派工具），它们与旧代码共存且各自可测；再用一个切换任务把 Executor、Engine、事件写出和启动接线换到新部件上并删除旧实现；最后改 API 行为、`init`、Web 文件面板、同步和前端。委派继续使用 eino 的 `adk.NewAgentTool` 与 `EmitInternalEvents`，事件归属靠"把执行 ID 作为 eino Agent 名"。

**Tech Stack:** Go、eino v0.9.23（`adk`、`compose`）、sqlx（SQLite / MySQL / PostgreSQL）、Hertz、Vue 3 + TypeScript。

**Spec:** [统一 Agent 机制设计文档](../specs/2026-12-03-unified-agent-design.md)。实施者必须同时阅读设计文档；本计划只写设计文档没有定下的决定。

## Global Constraints

- 直接在 `master` 工作区开发。不建分支、不建 worktree、不执行 `git commit`、不改动 HEAD 与真实索引。
- 每个任务结束时做悬空快照，SHA 记入 `.superpowers/sdd/2026-12-03-unified-agent/progress.md`。命令使用临时索引，真实索引不受影响：

  ```bash
  IDX="$(git rev-parse --git-dir)/sdd-snapshot-index"
  GIT_INDEX_FILE="$IDX" git read-tree HEAD
  GIT_INDEX_FILE="$IDX" git add -A
  tree=$(GIT_INDEX_FILE="$IDX" git write-tree)
  git commit-tree "$tree" -p HEAD -m "snapshot: task N <name>"
  ```

- 每个实现任务先加载 `superpowers:test-driven-development`：先写失败测试并看到失败，再写最小实现，再验证通过。完成前加载 `superpowers:verification-before-completion`。
- Go 单元测试与源码同目录，`*_test.go`，命名 `Test<功能名>` 或 `Test<结构体>_<方法名>`。不引入新的测试工具或目录。Web 端没有单元测试框架，前端任务以 `npm run build`（含 `vue-tsc`）为验证。
- 修改的 Go 文件运行 `gofmt -w`。编译产物只输出到 `dist/`。
- 主 Agent 名固定为 `agent.MainAgentName = "groot"`。与它比较时：注册表与委派用精确匹配；文件面板与 Scaffold 的保护用 `strings.EqualFold`（macOS 文件系统不区分大小写）。
- Agent 名上限 `memory.MaxChildAgentNameLen = 31` 字符（码点）。所有长度按 Unicode 码点计。
- 命名一致性：JSON 与数据库列用 `agent_name`、`chat_id`、`parent_chat_id`、`root_chat_id`；Go 字段用 `AgentName`、`ChatID`、`ParentChatID`、`RootChatID`。设置键沿用 `subagent.*` 前缀。
- 代码中不得出现按"是否 groot"分叉的装配或执行路径。允许的例外只有设计文档 1.1 的四点。
- 设计文档 1.4.5 的工具结果文案、错误码，1.4.7 的状态判定表，逐字照用。
- 只报告有真实命令输出支撑的结果。没有运行的测试（MySQL / PostgreSQL 实例、Python 系统测试、浏览器整链）要明确写"未运行"。

## Review Focus

1. **同一发起方并行委派给同一个 Agent**：两次执行的 token、步骤、模型各归各的记录；并发名额只让出一次、只重取一次。Task 6 `TestDelegation_ParallelSameAgent`，Task 7 `TestEngine_ParallelSameAgentAttribution`。
2. **`groot` 的大小写变体**（`agents/Groot`、`GROOT`）：在不区分大小写的文件系统上它就是 `groot` 目录，不能被删除、改名或新建；在区分大小写的文件系统上不能被注册成另一个 Agent。Task 4 `TestScan_SkipsGrootCaseVariant`，Task 9 `TestDelete_GrootCaseVariantForbidden`、`TestScaffold_AgentNameGrootCaseVariantInvalid`。
3. **Agent 目录是符号链接时的递归删除**：只移除链接本身，不删除链接指向的目录内容。Task 9 `TestDelete_AgentSymlinkRemovesLinkOnly`。
4. **`agent.md` 在运行期间被改坏或写出意外的 `agents` 值**（标量 `agents: weather`、重复项、含自身、含 `groot`、含未注册名）：不崩溃，按设计文档沿用上一次有效定义或忽略非法项。Task 4 `TestDefinition_RereadKeepsLastGoodOnParseError`、`TestDelegates_IgnoresInvalidItems`、`TestParseAgentDefinition_ScalarAgentsIsError`。
5. **请求在委派进行中被取消**：已登记但没有终态的节点落库为 `cancelled`，已消耗的 token 仍下发 usage，并发名额全部归还。Task 7 `TestExecutor_CancelMidDelegationPersistsCancelledNodes`，Task 6 `TestDelegation_CallerCancelledReleasesSlots`。
6. **`root_chat_id` 为空的既有顶层记录**调用 `GET /chat/{sid}/{cid}/executions`：返回该记录自身，不返回 404 或空数组。Task 8 `TestExecutions_LegacyRecordWithoutRootID`。

---

### Task 1: 验证 eino 前提

本任务只写测试。任何一个测试失败时停止，报告 BLOCKED 并附失败断言，不开始后续任务（前提不成立时 Task 6、7 要按设计文档 1.4.7 的包装 Agent 方案重写）。

**Files:**
- Create: `internal/agent/fake_model_test.go`
- Create: `internal/agent/eino_premise_test.go`

**Interfaces:**
- Produces（供 Task 6、7 的测试使用）：
  - `type scriptedModel struct`：实现 `llm.NewChatModel` 返回值所满足的同一模型接口（含工具绑定方法）。并发安全。
  - `func newScriptedModel(script func(call int, input []*schema.Message) *schema.Message) *scriptedModel`：每次调用按脚本返回一条 assistant 消息；返回的消息带 `ResponseMeta.Usage{PromptTokens: 10, CompletionTokens: 5}`；流式调用返回只含这一条消息的流。
  - `func (m *scriptedModel) Inputs() [][]*schema.Message`、`func (m *scriptedModel) ToolInfos() [][]*schema.ToolInfo`：记录每次调用收到的消息与工具定义。
  - `func toolCallMsg(id, name, argsJSON string) *schema.Message`、`func textMsg(s string) *schema.Message`。
  - `func drainEvents(iter *adk.AsyncIterator[*adk.AgentEvent]) []*adk.AgentEvent`：读完迭代器，流式消息要读到 EOF 并拼成完整消息。

- [ ] **Step 1: 写 `fake_model_test.go`**，内容为上面的辅助类型与函数。

- [ ] **Step 2: 写三个测试**

  每个测试用 `adk.NewChatModelAgent` 建 Agent、`adk.NewRunner(EnableStreaming: true)` 运行。嵌套用一个测试内的直通工具：`InvokableRun(ctx, args, opts...)` 内部 `adk.NewAgentTool(ctx, inner)` 后调用其 `InvokableRun(ctx, args, opts...)`，原样传递 `opts`。持有直通工具的 Agent 打开 `ToolsConfig.EmitInternalEvents`。

  - `TestEinoPremise_EventAgentNameIsConfiguredName`：Agent `Name = "20261203120000000"`。断言所有事件的 `AgentName` 等于该值；断言 `scriptedModel.Inputs()` 的所有消息内容与 `ToolInfos()` 的所有名称、描述都不包含该字符串。
  - `TestEinoPremise_TwoLevelNestingForwardsEvents`：R → A → B 三个 Agent，名字分别为三个不同的 ID。断言顶层迭代器收到的事件 `AgentName` 集合恰为这三个 ID；断言 B 的 assistant 消息事件出现在 R 的最终 assistant 消息事件之前。
  - `TestEinoPremise_ParallelSameConfigDistinctNames`：R 在一条 assistant 消息里发出两个工具调用，直通工具每次用同一份配置但不同的 `Name`（两个不同 ID）建子 Agent。断言顶层收到的事件里两个 ID 都出现，且各自带一条 `Usage` 非空的 assistant 消息。

- [ ] **Step 3: 运行**

  Run: `go test ./internal/agent -run TestEinoPremise -count=1 -v`
  Expected: 三个测试 PASS。任一 FAIL 则停止并报告。

- [ ] **Step 4: 快照**（命令见 Global Constraints）。

---

### Task 2: 存储层：`root_chat_id`、整树保存与委派树查询

**Files:**
- Modify: `internal/db/migrate.go:18`（在 `MigrateParentChatID` 之后调用 `MigrateRootChatID`）、`:88`、`:247`、`:406`（三处 `memory_chats` 建表语句加列）
- Create: `internal/db/root_chat_migration.go`、`internal/db/root_chat_migration_test.go`
- Modify: `internal/repo/memory.go`（`ChatRecord`、`MemoryRepo`）
- Modify: `internal/repo/memorydb/memory.go`（`chatRow`、`chatSelectCols`、`saveChat`、新查询）
- Modify: `internal/memory/manager.go`
- Test: `internal/repo/memorydb/memory_test.go`、`internal/memory/manager_test.go`（沿用现有文件；不存在则在同目录新建）

**Interfaces:**
- Produces:

  ```go
  // internal/repo
  type ChatRecord struct { /* 既有字段 */ RootChatID string `json:"root_chat_id,omitempty"` }
  type TokenSum struct{ Prompt, Completion, Total int }
  type MemoryRepo interface {
      // 既有方法保留（SaveChildChatRecord 到 Task 7 才删除）
      SaveChatTree(ctx context.Context, root *ChatRecord, children []*ChatRecord) error
      ListExecutions(ctx context.Context, rootChatID string) ([]*ChatRecord, error)
      SumExecutionTokens(ctx context.Context, rootChatID string) (TokenSum, error)
  }
  // internal/memory
  func (m *Manager) SaveChatTree(sessionID string, root *ChatRecord, children []*ChatRecord) error
  func (m *Manager) ListExecutions(sessionID, rootChatID string) ([]*ChatRecord, repo.TokenSum, error)
  ```

- 行为决定：
  - `SaveChatTree` 在一个事务内完成：根记录以 `session.round+1` 插入，`parent_chat_id=''`，`root_chat_id=root.ChatID`；每条子记录的 `round` 取根记录插入的轮次，`root_chat_id=root.ChatID`，`parent_chat_id` 取记录自带的值；会话轮次只推进一次。任一子记录 `ParentChatID` 为空时在开事务前返回错误。任一插入冲突返回 `repo.ErrConflict`，整个事务回滚。会话不存在返回 `repo.ErrNotFound`。
  - `SaveChat(rec)` 等价于 `SaveChatTree(rec, nil)`。
  - `SaveChildChatRecord` 本任务只补写 `root_chat_id`（取 `rec.RootChatID`），其余不动。
  - `ListExecutions` 的 SQL：`WHERE root_chat_id = ? ORDER BY started_at ASC, chat_id ASC`。`SumExecutionTokens` 用 SQL `COALESCE(SUM(...),0)` 对同一条件求和。
  - `Manager.ListExecutions` 过滤 `SessionID != sessionID` 的情况：根记录不属于该会话时返回空结果与零合计。
  - 列定义三方言一致：`root_chat_id VARCHAR(128) NOT NULL DEFAULT ''`。
  - `MigrateRootChatID(db, dialect)`：列不存在则 `ALTER TABLE memory_chats ADD COLUMN ...`；然后确保索引 `idx_mc_root` 建在 `(root_chat_id)` 上。SQLite / PostgreSQL 用 `CREATE INDEX IF NOT EXISTS`；MySQL 先查 `information_schema.statistics`，不存在再 `CREATE INDEX`。不回填。索引只由这个函数创建，不写进建表语句列表（建表语句先于补列执行，既有库上会因列不存在而失败）。

- [ ] **Step 1: 写失败测试**

  - `TestMigrate_RootChatIDColumnAndIndex`（SQLite 内存库）：先用不含该列的旧建表语句建 `memory_chats`，运行 `Migrate`；断言列存在、索引 `idx_mc_root` 存在；再运行一次 `Migrate` 不报错。
  - `TestMigrate_RootChatIDNotBackfilled`：既有记录迁移后 `root_chat_id == ''`。
  - `TestRootChatMigration_SQLPerDialect`：对三种方言断言列探测 SQL 与 MySQL 索引探测 SQL 的形状（与 `parent_chat_migration_test.go` 的做法一致）。
  - `TestSaveChatTree_RootAndChildrenOneRound`：根加两条子记录（其中一条的父是另一条子记录）；断言三条的 `round` 相同且等于原轮次加一，`root_chat_id` 都等于根的 `chat_id`，会话 `round` 只加一。
  - `TestSaveChatTree_ChildWithoutParentRejected`：断言返回错误且库中没有新增记录。
  - `TestSaveChatTree_ConflictRollsBackAll`：子记录 `chat_id` 与既有记录重复；断言 `ErrConflict`，根记录没有写入，会话轮次没有变化。
  - `TestListExecutions_OrderAndSum`：三条记录的 `started_at` 乱序插入；断言返回顺序与 token 合计。
  - `TestLoadHistory_ExcludesChildrenOfTree`：`SaveChatTree` 之后 `LoadHistory` 只返回根记录。
  - `TestManager_ListExecutionsWrongSession`：返回空切片与零合计。

- [ ] **Step 2: 运行确认失败**

  Run: `go test ./internal/db ./internal/repo/memorydb ./internal/memory -count=1`
  Expected: FAIL（方法未定义或列不存在）。

- [ ] **Step 3: 实现**上面 Interfaces 中的全部内容。

- [ ] **Step 4: 运行确认通过**

  Run: `go test ./internal/db ./internal/repo/... ./internal/memory -count=1 -v`
  Expected: PASS。MySQL / PostgreSQL 实例测试若本机不可用，记为未运行。

- [ ] **Step 5: 快照。**

---

### Task 3: 设置项 `subagent.max_depth`（后端）

**Files:**
- Modify: `internal/config/config.go:46-52`
- Modify: `internal/setting/defaults.go:36-44`、`internal/setting/runtime.go`（键、区间、校验、`subAgentFrom`）以及该包中 `max_result_length` 写入配置表的位置
- Modify: `internal/api/types/types.go:361-`（`SubAgentSettings`）、`internal/api/handler/setting.go:254-290`
- Test: `internal/setting/runtime_test.go`、`internal/setting/defaults_test.go`、`internal/api/handler/setting_test.go`

**Interfaces:**
- Produces:

  ```go
  // config.SubAgentConfig
  MaxDepth int `yaml:"max_depth"` // 顶层执行之下允许的委派层数
  // setting
  const KeySubAgentMaxDepth = "subagent.max_depth"
  const MinSubAgentMaxDepth, MaxSubAgentMaxDepth = 1, 10
  // types.SubAgentSettings
  MaxDepth int `json:"max_depth"`
  ```

- 行为决定：默认值 3。`PUT` 请求体中 `max_depth` 缺省或为 0 时沿用当前值（前端在 Task 11 才发送该字段）；非 0 且不在 1..10 内返回与其他项相同的校验错误。实现方式照 `max_result_length` 的全链路逐处对应。

- [ ] **Step 1: 写失败测试**

  - `TestDefaultSubAgent_MaxDepth`：`defaultSubAgent().MaxDepth == 3`。
  - `TestRuntimeValidate_MaxDepthRange`：0、11 报错（`errors.Is(err, ErrInvalidSetting)`），1、10 通过。
  - `TestSubAgentFrom_MaxDepth`：`vals["subagent.max_depth"]="5"` 得到 5；值非法时保留 base。
  - `TestSettingHandler_MaxDepthRoundTrip`：PUT `max_depth: 4` 后 GET 得到 4。
  - `TestSettingHandler_MaxDepthOmittedKeepsCurrent`：当前为 4，PUT 不带该字段，GET 仍为 4。

- [ ] **Step 2: 运行确认失败** — `go test ./internal/setting ./internal/api/handler -run 'MaxDepth' -count=1`，Expected: FAIL。
- [ ] **Step 3: 实现。**
- [ ] **Step 4: 运行确认通过** — `go test ./internal/config ./internal/setting ./internal/api/handler -count=1`，Expected: PASS。
- [ ] **Step 5: 快照。**

---

### Task 4: Agent 定义解析与 `AgentRegistry`

新代码与旧的 `subagent_registry.go`、`subagent_md.go` 共存，本任务不改旧文件。

**Files:**
- Create: `internal/agent/agent_definition.go`、`internal/agent/agent_definition_test.go`
- Create: `internal/agent/agent_registry.go`、`internal/agent/agent_registry_test.go`

**Interfaces:**
- Consumes: `config.SubAgentConfig`、`llm.ModelService`、`mcp.Manager`、`BuildSkillMiddleware`（既有）。
- Produces:

  ```go
  type AgentDefinition struct {
      Description string
      Model       string
      Agents      *[]string // nil = 字段省略（全部）；非 nil 空切片 = 不委派
      Instruction string    // frontmatter 之后的正文
  }
  // 严格解析：必须有合法 frontmatter，description 非空。
  func parseAgentDefinition(raw []byte) (AgentDefinition, error)
  // groot 用：总是返回可用定义。无 frontmatter、frontmatter 未闭合或 YAML 非法时
  // 整个文件作为 Instruction、其余取省略值；后两种情况同时返回非 nil 的 error 供记日志。
  func parseMainAgentDefinition(raw []byte) (AgentDefinition, error)

  type DelegateInfo struct{ Name, Description string }

  // ModelResolver 把模型配置名解析为可用的模型实例与实际模型名；name 为空取默认对话模型。
  type ModelResolver func(ctx context.Context, name string, stepTimeout time.Duration) (model.BaseChatModel, string, error)

  type AgentEntry struct {
      Name       string
      Dir        string
      MCPManager *mcp.Manager                   // 非 nil
      SkillBK    einoskill.Backend              // 可为 nil
      SkillMW    adk.ChatModelAgentMiddleware   // 可为 nil
      // 未导出：上一次有效定义、是否已不可用、锁、日志
  }
  // 重读 Dir/agent.md。ok=false 表示该 Agent 已不可用（文件或目录缺失；groot 永不返回 false）。
  func (e *AgentEntry) Definition() (def AgentDefinition, ok bool)

  type AgentRegistry struct{ /* 未导出 */ }
  func BuildAgentRegistry(ctx context.Context, agentsDir string, subCfg config.SubAgentConfig, models *llm.ModelService, log *logger.Logger) *AgentRegistry
  func (r *AgentRegistry) SetModelResolverForTest(fn ModelResolver)
  func (r *AgentRegistry) ResolveModel(ctx context.Context, name string, stepTimeout time.Duration) (model.BaseChatModel, string, error)
  func (r *AgentRegistry) Main() *AgentEntry
  // name 为空或 "groot" 返回 groot。未注册或已不可用返回 ok=false。
  func (r *AgentRegistry) Get(name string) (entry *AgentEntry, def AgentDefinition, ok bool)
  // groot 在首位，其余可用 Agent 按名称升序。
  func (r *AgentRegistry) Names() []string
  // name 本次可委派的对象：按定义的 agents 字段解析，去掉自身、groot、未注册、已不可用、
  // 重复项和 chain 上已出现的 Agent，按名称升序，附各自当前的 description。
  func (r *AgentRegistry) Delegates(name string, chain []string) []DelegateInfo
  func (r *AgentRegistry) Acquire(ctx context.Context) (*Slot, error)
  func (r *AgentRegistry) SetMaxConcurrency(n int)
  func (r *AgentRegistry) MaxConcurrency() int
  func (r *AgentRegistry) Close() error

  type Slot struct{ /* 未导出 */ }
  func (s *Slot) Release()                      // 幂等
  func (s *Slot) Yield()                        // 等待自己发起的委派前调用
  func (s *Slot) Resume(ctx context.Context) error // 委派返回后调用
  ```

- 行为决定：
  - 生产用的 `ModelResolver` 是 `models.GetByName` 加 `llm.NewChatModel`，返回 `mdl.Name`。
  - 启动扫描 `agentsDir` 的一级目录（符号链接指向目录也算）。跳过并记 ERROR：名称与 `groot` 仅大小写不同、名称超过 31 字符、缺 `agent.md`、严格解析失败、MCP 或 skill 资源构建失败。
  - `agentsDir/groot/` 或其 `agent.md` 缺失时创建目录、空 `agent.md`、`mcp/`、`skills/`。groot 的 MCP 或 skill 构建失败时用空的 `mcp.NewManager(log)` 与 nil 中间件加载，并记 ERROR。
  - `Definition()` 每次读盘。文件存在但解析失败（非 groot）：返回上一次有效定义并记 ERROR，同一份坏内容只记一次。文件或目录不存在（非 groot）：标记为不可用并一直保持到进程退出。groot 文件不存在：返回空定义。
  - `Delegates` 中被忽略的非法项记 ERROR，同一 Agent 的同一非法项在其定义内容不变期间只记一次。
  - `Slot.Yield` / `Resume` 引用计数：未完成的委派数从 0 变 1 时归还名额，从 1 变 0 时重新取得名额。`Resume` 因 ctx 取消而失败时返回该错误，此后 `Release` 不再归还。释放时归还到取得时的那个信号量（沿用现有 `SubAgentRegistry.Acquire` 的做法）。
  - `SetMaxConcurrency`、`Close` 的语义与现有 `SubAgentRegistry` 相同；初始容量在配置值非正时取 5。

- [ ] **Step 1: 写失败测试**（注册表测试在 `t.TempDir()` 下写真实文件）

  定义解析：
  - `TestParseAgentDefinition_ThreeStatesOfAgents`：省略得到 `Agents == nil`；`agents: [a, b]` 得到 `[a b]`；`agents: []` 得到非 nil 且长度 0。
  - `TestParseAgentDefinition_RequiresFrontmatterAndDescription`：无 frontmatter、未闭合、`description` 为空白，均返回错误。
  - `TestParseAgentDefinition_ScalarAgentsIsError`：`agents: weather` 返回错误。
  - `TestParseMainAgentDefinition_NoFrontmatter`：空文件得到空定义且 error 为 nil；纯正文得到 `Instruction` 等于全文且 error 为 nil。
  - `TestParseMainAgentDefinition_BrokenFrontmatterKeepsWholeFile`：未闭合与非法 YAML 两种输入，`Instruction` 等于全文，`Agents == nil`，error 非 nil。
  - `TestParseMainAgentDefinition_ValidFrontmatterWithoutDescription`：`model` 与 `agents` 被读出，error 为 nil。

  注册表：
  - `TestBuildAgentRegistry_CreatesGrootWhenMissing`：空目录启动后 `agents/groot/agent.md`、`mcp/`、`skills/` 存在，`Main()` 非 nil。
  - `TestScan_SkipsInvalidDirs`：缺 `agent.md`、缺 `description`、名称 32 字符的目录都不在 `Names()` 中；31 字符的在。
  - `TestScan_SkipsGrootCaseVariant`：目录 `Groot`（文件系统不支持与 `groot` 并存时 `t.Skip`）不被注册。
  - `TestScan_SymlinkedDirIsRegistered`。
  - `TestGet_EmptyAndGrootReturnMain`、`TestNames_GrootFirstThenSorted`。
  - `TestDefinition_RereadPicksUpEdits`：改写 `agent.md` 后下一次 `Definition()` 返回新内容。
  - `TestDefinition_RereadKeepsLastGoodOnParseError`：改坏后仍返回旧定义，`ok == true`。
  - `TestDefinition_MissingFileMakesAgentUnavailable`：删除 `agent.md` 后 `Get` 返回 `ok == false`，`Names()` 不含它；重新写回文件后仍不可用。
  - `TestDefinition_GrootMissingFileIsEmptyDefinition`。
  - `TestDelegates_OmittedMeansAllButSelfAndGroot`、`TestDelegates_ListAndEmptyList`。
  - `TestDelegates_IgnoresInvalidItems`：`agents: [b, b, self, groot, ghost]` 只得到 `[b]`。
  - `TestDelegates_ExcludesChainAndUnavailable`。
  - `TestDelegates_GrootOmittedGetsAllOthers`。
  - `TestSlot_YieldResumeRefCount`：容量 1；取得名额后两次 `Yield`，另一方能取得名额；一次 `Resume` 不阻塞也不占名额；另一方释放后第二次 `Resume` 成功并占回名额。
  - `TestSlot_ResumeCancelledThenReleaseIsNoop`：`Resume` 在 ctx 取消时返回错误，随后 `Release` 不使可用名额超过容量。
  - `TestSetMaxConcurrency_ReleaseGoesToOriginalSemaphore`。

- [ ] **Step 2: 运行确认失败** — `go test ./internal/agent -run 'ParseAgentDefinition|ParseMainAgentDefinition|BuildAgentRegistry|Scan_|Get_|Names_|Definition_|Delegates_|Slot_|SetMaxConcurrency_' -count=1`，Expected: FAIL（未定义）。
- [ ] **Step 3: 实现** `agent_definition.go` 与 `agent_registry.go`。
- [ ] **Step 4: 运行确认通过** — `go test ./internal/agent -count=1 -race`，Expected: PASS（含既有测试）。
- [ ] **Step 5: 快照。**

---

### Task 5: 执行树

**Files:**
- Create: `internal/agent/execution_tree.go`、`internal/agent/execution_tree_test.go`

**Interfaces:**
- Consumes: `TokenUsage`、`StepRecord`、`TaskError`、`convertSteps`（既有，位于 `executor.go`、`token_accumulators.go`；本任务不动它们）。
- Produces:

  ```go
  type ExecutionInfo struct{ ChatID, ParentChatID, AgentName, Model string }

  type ExecutionTree struct{ /* 未导出，并发安全 */ }
  // agentName 传执行者的真实名字（groot 也传 "groot"）。
  func NewExecutionTree(rootChatID, agentName, instruction string, startedAt time.Time) *ExecutionTree
  func (t *ExecutionTree) RootChatID() string
  func (t *ExecutionTree) AddChild(parentChatID, chatID, agentName, instruction string, startedAt time.Time)
  func (t *ExecutionTree) Info(chatID string) (ExecutionInfo, bool)
  func (t *ExecutionTree) SetModel(chatID, model string)
  func (t *ExecutionTree) AddUsage(chatID string, prompt, completion int)
  func (t *ExecutionTree) AppendStep(chatID string, step StepRecord)
  // 把 stepID 对应的步骤记为完成；该步骤有暂存失败时记为 failed 并带上错误，返回 true。
  func (t *ExecutionTree) FinishStep(chatID, stepID string) (failed bool)
  func (t *ExecutionTree) StageFailure(chatID, toolCallID, code, message string)
  func (t *ExecutionTree) AppendContent(chatID, s string)
  func (t *ExecutionTree) Content(chatID string) string
  // status 取 "completed" / "failed" / "cancelled"；result 为该次执行的最终输出。
  func (t *ExecutionTree) Finish(chatID, result, status string, err *TaskError, endedAt time.Time)
  func (t *ExecutionTree) TotalUsage() TokenUsage
  // 生成落库记录。没有终态的节点记为 cancelled，EndedAt 取 now。
  func (t *ExecutionTree) Records(sessionID string, round int, caller, prompt string, now time.Time) (root *memory.ChatRecord, children []*memory.ChatRecord)
  ```

- 行为决定：
  - `Records` 的字段映射：根记录 `AgentName` 在执行者为 `groot` 时写空字符串，否则写 Agent 名；子记录写 Agent 名。`RootChatID` 都等于根的 `chat_id`。`Caller`、`Prompt` 只写在根记录上。`DurationMs`、`Duration` 由起止时间算出。`Result` 取 `Finish` 传入的值。`failed` 的 `Error.Code` 为 `Finish` 传入的错误码，为空时写 `execution_error`。
  - `children` 按登记顺序返回。
  - 对不存在的 `chatID` 的写操作是空操作，不 panic。`Finish` 之后到达的 `AddUsage` 仍然计入。

- [ ] **Step 1: 写失败测试**
  - `TestExecutionTree_RecordsParentAndRootLinks`：三层树；断言每条记录的 `ParentChatID`、`RootChatID`、`Round`。
  - `TestExecutionTree_RootAgentNameEmptyForGroot` 与 `..._KeptForOtherAgent`。
  - `TestExecutionTree_UnfinishedNodesBecomeCancelled`。
  - `TestExecutionTree_FailedDefaultsToExecutionError`。
  - `TestExecutionTree_UsagePerNodeAndTotal`：两个同名 Agent 的节点各自累加，`TotalUsage` 为全部之和。
  - `TestExecutionTree_StagedFailureMarksStepFailed`：`StageFailure` 先于 `AppendStep` 到达与后于 `AppendStep` 到达两种顺序，`FinishStep` 都返回 true，步骤 `Status == StatusFailed` 且带错误码。
  - `TestExecutionTree_FinishStepWithoutFailureCompletes`。
  - `TestExecutionTree_ContentPerNode`。
  - `TestExecutionTree_UnknownChatIDIsNoop`。
  - `TestExecutionTree_ConcurrentWrites`（`-race`）。

- [ ] **Step 2: 运行确认失败** — `go test ./internal/agent -run TestExecutionTree -count=1`，Expected: FAIL。
- [ ] **Step 3: 实现。**
- [ ] **Step 4: 运行确认通过** — `go test ./internal/agent -run TestExecutionTree -count=1 -race -v`，Expected: PASS。
- [ ] **Step 5: 快照。**

---

### Task 6: 装配函数与委派工具

新代码与旧的 `call_agent.go` 共存。新工具的 Go 类型名用 `delegationTool`，对模型暴露的工具名是 `call_agent`。

**Files:**
- Create: `internal/agent/agent_build.go`、`internal/agent/agent_build_test.go`
- Create: `internal/agent/delegation.go`、`internal/agent/delegation_test.go`
- Modify: `internal/agent/runtime_state.go`（`RemoveSubAgent`）、`internal/agent/runtime_state_test.go`

**Interfaces:**
- Consumes: Task 1 的 `scriptedModel` 等测试辅助；Task 4 的 `AgentRegistry`、`AgentEntry`、`Slot`、`DelegateInfo`；Task 5 的 `ExecutionTree`；`memory.GenerateChildChatID`；`truncateWithWarning`（既有，位于 `call_agent.go`，本任务原样使用）。
- Produces:

  ```go
  // 一次顶层请求内所有执行共享的依赖。
  type RunScope struct {
      Registry     *AgentRegistry
      Tree         *ExecutionTree
      SessionID    string
      MaxTaskLen   int
      MaxResultLen int
      MaxDepth     int
      ExecTimeout  time.Duration
      RuntimeState *RuntimeState // 可为 nil
      Log          *logger.Logger
  }
  type BuildRequest struct {
      ExecutionID  string
      RequestModel string   // 仅顶层
      CallerModel  string   // 仅被委派
      React        config.ReactConfig
      Chain        []string // 含本 Agent；长度 1 即顶层
      DisableTools bool
      ExtraPrompt  []string // 仅顶层：请求 prompt
      Scope        *RunScope
  }
  var ErrAgentUnavailable = errors.New("agent unavailable")
  // 读取一次自己的定义，解析模型，装配并返回 eino Agent 与实际模型名。
  // 成功后已调用 Scope.Tree.SetModel(ExecutionID, resolvedModel)。
  func (e *AgentEntry) Build(ctx context.Context, req BuildRequest) (adk.Agent, string, error)
  // 顶层：requestModel > definedModel > ""（默认）。
  func TopLevelModelName(requestModel, definedModel string) string
  // 被委派：definedModel > callerModel。
  func DelegatedModelName(definedModel, callerModel string) string
  ```

- 行为决定：
  - eino Agent 的 `Name` 为 `ExecutionID`，`Description` 用定义的 `description`，为空时写 `"Groot Agent"`（eino 不要求非空，仅为可读）。
  - 系统提示词各段以 `"\n\n"` 连接，顺序：定义正文、`ExtraPrompt` 各项、委派说明。空段跳过。
  - 挂载 `call_agent` 的条件：`!DisableTools`，`len(Chain) <= Scope.MaxDepth`，且 `Registry.Delegates(e.Name, Chain)` 非空。挂载时打开 `EmitInternalEvents`。
  - 委派说明（追加到系统提示词）固定为：

    ```
    # Agent 委派

    可以通过 call_agent 工具把独立任务委派给以下 Agent：

    - <name>: <description>

    使用时机：任务与某个 Agent 的描述匹配，且可以独立完成。
    不要使用：任务简单、只需直接回答，或没有合适的 Agent。
    调用时 task 必须自带完成任务所需的完整上下文，被委派的 Agent 看不到当前对话历史。
    ```

  - `call_agent` 的工具描述固定为：

    ```
    把任务委派给指定的 Agent 执行。可委派的 Agent：

    - <name>: <description>

    参数:
      - agent_name: Agent 名称（必填）
      - task: 任务描述（必填）。被委派的 Agent 看不到当前对话历史，task 必须自带完成任务所需的完整上下文
    ```

    参数 `agent_name` 的枚举为本次可委派名单；`task` 的描述为 `任务描述。被委派的 Agent 看不到当前对话历史，task 必须自带完成任务所需的完整上下文`。
  - `delegationTool` 是发起方专属实例，持有 `Scope`、发起方的 `ExecutionID`、发起方的实际模型名、发起方的 `Chain`、本次可委派名单、`React`。
  - `InvokableRun` 的步骤与失败语义照设计文档 1.4.5。补充决定：
    - 区分"未注册"与"被拒绝"：`Registry.Get(name)` 命中即 `delegation_denied`，否则 `delegation_unknown_agent`。
    - 子执行 ID：`memory.GenerateChildChatID(callerExecutionID, agentName)`。
    - 顺序：校验 → `Tree.AddChild` → 发起方 `Slot.Yield()`（发起方无名额句柄时跳过）→ `Registry.Acquire` → 以 `ExecTimeout` 派生超时 ctx 并把子执行的 `Slot` 放入该 ctx → `Build` → `adk.NewAgentTool(ctx, agent)` 的 `InvokableRun(execCtx, {"request": task}, opts...)`（`opts` 原样传递）→ 截断 → `Tree.Finish` → 子 `Slot.Release()` → 发起方 `Slot.Resume(ctx)`。任何提前返回的路径都要走完"释放子名额、恢复发起方名额"。
    - 发起方 ctx 已取消：子节点 `Finish(..., "cancelled", nil, ...)`，返回 ctx 的错误。`Resume` 失败同样返回错误。
    - 以工具结果返回的失败调用 `Tree.StageFailure(callerExecutionID, compose.GetToolCallID(ctx), code, message)`。构建失败与执行失败时子节点 `Finish(..., "failed", &TaskError{Code: "execution_error", Message: err.Error()}, ...)`。校验类失败（未注册、被拒绝、超长）不登记子节点。
    - `RuntimeState.AddSubAgent(sessionID, agentName)` 在取得名额后调用，结束时 `RemoveSubAgent`。
  - 名额句柄经 ctx 传递：`func withSlot(ctx context.Context, s *Slot) context.Context`、`func slotFromContext(ctx context.Context) *Slot`。
  - `RuntimeState.RemoveSubAgent` 改为每次只移除一个同名条目（同名并行时另一条仍显示为运行中）。

- [ ] **Step 1: 写失败测试**

  测试夹具：在 `t.TempDir()` 下写 `agents/` 目录，`BuildAgentRegistry` 后用 `SetModelResolverForTest` 注入按 Agent 名分配的 `scriptedModel`。运行方式：`Build` 出顶层 Agent，`adk.NewRunner(EnableStreaming: true)` 运行并 `drainEvents`。

  装配：
  - `TestModelName_Priority`：`TopLevelModelName("req","def")=="req"`，`("","def")=="def"`，`("","")==""`；`DelegatedModelName("def","caller")=="def"`，`("","caller")=="caller"`。
  - `TestBuild_TopLevelUsesRequestModelOverDefinition`、`TestBuild_DelegatedUsesDefinitionOverCaller`：断言传给 `ModelResolver` 的名字与 `Tree.Info(id).Model`。
  - `TestBuild_SystemPromptOrder`：断言模型收到的 system 消息依次包含正文、ExtraPrompt、`# Agent 委派`。
  - `TestBuild_DisableToolsMountsNothing`：`ToolInfos()` 为空，system 消息不含 `# Agent 委派`。
  - `TestBuild_NoCallAgentWithoutDelegates`（`agents: []`）与 `TestBuild_NoCallAgentAtMaxDepth`（`len(Chain) == MaxDepth+1`）。
  - `TestBuild_CallAgentEnumIsDelegatesOnly`：枚举不含自身、`groot`、调用链上的 Agent。
  - `TestBuild_UnavailableAgentReturnsErrAgentUnavailable`。
  - `TestBuild_AgentNameIsExecutionID`：事件 `AgentName` 等于 `ExecutionID`。

  委派：
  - `TestDelegation_ThreeLevels`：`MaxDepth=3`，groot → a → b → c。断言执行树有四个节点，父子与根 ID 正确；c 的 `ToolInfos()` 不含 `call_agent`；顶层迭代器收到 c 的事件。
  - `TestDelegation_UnknownAgent`、`TestDelegation_DeniedAgent`、`TestDelegation_TaskTooLong`、`TestDelegation_BuildFailure`、`TestDelegation_RunFailure`、`TestDelegation_Timeout`：直接调用 `InvokableRun`，断言 `error == nil`、返回文案与设计文档 1.4.5 逐字一致、`StageFailure` 记入的错误码正确。`TaskTooLong` 用中文 task 验证按字符计数。
  - `TestDelegation_InvalidJSONReturnsError`。
  - `TestDelegation_CallerCancelledReleasesSlots`：发起方 ctx 取消后返回 error，子节点状态为 `cancelled`，注册表可用名额回到容量。
  - `TestDelegation_ResultTruncatedByRunes`。
  - `TestDelegation_CalleeReceivesOnlyTask`：被委派 Agent 的模型输入只有 system 消息与内容为 `task` 的一条 user 消息。
  - `TestDelegation_SlotYieldedWhileWaiting`：并发上限 1，groot → a → b 在 5 秒内完成。
  - `TestDelegation_ParallelSameAgent`：并发上限 1，a 在一条消息里两次委派给 b；断言 5 秒内完成、执行树里有两个不同 `chat_id` 的 b 节点、结束后可用名额等于容量。
  - `TestRuntimeState_RemoveSubAgentRemovesOne`。

- [ ] **Step 2: 运行确认失败** — `go test ./internal/agent -run 'ModelName_|Build_|Delegation_|RemoveSubAgentRemovesOne' -count=1`，Expected: FAIL。
- [ ] **Step 3: 实现** `agent_build.go`、`delegation.go` 与 `RemoveSubAgent` 的改动。
- [ ] **Step 4: 运行确认通过** — `go test ./internal/agent -count=1 -race`，Expected: PASS（含既有测试）。
- [ ] **Step 5: 快照。**

---

### Task 7: 切换执行路径并删除旧实现

本任务结束时仓库中不再有 `SubAgentRegistry`、`CallAgentTool`、`TokenAccumulators`、`grootmd`。API 处理器在本任务只做能编译通过的机械替换，行为调整在 Task 8。

**Files:**
- Modify: `internal/agent/event_writer.go`、`sse.go`、`aggregator.go`、`engine.go`、`executor.go`、`consts.go`
- Modify: `cmd/groot/main.go:270-316`（删除根目录 skills / mcp 初始化）、`:368-377`、`:431-461`、`:507`、`:559-563`
- Modify: `internal/api/server.go`、`internal/api/handler/{chat,agents,tools,skills,setting,health}.go`（类型与取值的机械替换）
- Modify: `internal/repo/memory.go`、`internal/repo/memorydb/memory.go`、`internal/memory/manager.go`（删除 `SaveChildChatRecord`）
- Modify: `internal/setting/settings.go:84-88`、`internal/setting/runtime.go:92-94`（注释中对旧类型的引用）
- Modify: `internal/memory/memory.go:29`、`internal/memory/manager.go:295-301`（删除 `GetSessionMdContent`）、`internal/memory/memory_test.go`（删除对应测试）
- Delete: `internal/memory/session_rules.go`、`internal/memory/session_rules.md`（内容为空的会话规则残留，新执行路径不读取）
- Move: `truncateWithWarning` 从 `call_agent.go` 移到 `delegation.go`
- Delete: `internal/agent/subagent_registry.go`、`subagent_md.go`、`call_agent.go`、`token_accumulators.go` 及各自的 `_test.go`；`internal/agent/parent_chat_persistence_test.go`；`internal/grootmd/`
- Test: `internal/agent/{engine,executor,sse,aggregator}_test.go`，以及受签名变化影响的 `internal/api/handler/*_test.go`

**Interfaces:**
- Consumes: Task 2 的 `Manager.SaveChatTree`；Task 4–6 的全部产物。
- Produces:

  ```go
  // 事件来源。零值表示顶层执行者。
  type EventSource struct{ AgentName, ChatID, ParentChatID, Model string }

  type EventWriter interface {
      SetModel(model string) // 顶层执行实际使用的模型
      WriteThinking(src EventSource, content string) error
      WriteMessage(src EventSource, content string) error
      WriteToolCalls(src EventSource, toolCalls []ToolCall) error
      WriteFinish(src EventSource, reason string) error
      WriteToolResult(src EventSource, toolCallID, toolName, content string, isError bool) error
      WriteError(src EventSource, message string) error
      WriteUsage(usage TokenUsage) error
      WriteDone() error
  }
  // ProgressCallback 的各函数字段把 agentName 参数换成 EventSource，其余不变。

  type EngineConfig struct {
      Log  *logger.Logger
      Tree *ExecutionTree
  }
  type RunResult struct{ Cancelled bool }
  func (e *Engine) Run(ctx context.Context, ag adk.Agent, msgs []adk.Message, cb *ProgressCallback) (*RunResult, error)
  // 由 Engine 方法改为包级函数，逻辑不变：
  func buildMessageList(instruction string, history []memory.Message, attachments []MultimodalContent) []adk.Message

  func NewExecutor(memMgr *memory.Manager, registry *AgentRegistry, runtime *RuntimeState, settings *setting.Settings, log *logger.Logger) *Executor
  // Task 字段语义：
  //   ModelName     请求显式指定的模型名，未指定为空
  //   ResolvedModel Execute 回写：顶层执行实际使用的模型名
  //   AgentName     请求指定的执行者；空或 "groot" 即 groot
  ```

- 行为决定：
  - `SSEWriter`：`src.ChatID != ""` 时在 `delta` 中写入 `agent_name`、`chat_id`、`parent_chat_id`；`chunk.model` 取 `src.Model`，为空取 `SetModel` 设定的值。error chunk 中的 `agent_name` 处理方式不变，取 `src.AgentName`。删除 `SetAgentModel`、`ClearAgentModel`、`agentModels`。
  - `Aggregator`：只聚合 `src.ChatID == ""` 的 `content`、`reasoning_content` 与 `finish_reason`。`WriteError` 与 `WriteUsage` 不区分来源。
  - `Engine.Run`：按 `event.AgentName` 调 `Tree.Info` 找节点。等于 `Tree.RootChatID()` 时来源为 `EventSource{}`；其他节点来源为 `{AgentName, ChatID, ParentChatID, Model}`；找不到节点的事件记一条 ERROR 后跳过。token、步骤、正文都写入该节点（`AddUsage`、`AppendStep`、`AppendContent`）。工具结果事件调用 `FinishStep`，其返回值作为 `WriteToolResult` 的 `isError`。事件循环结束后 `Tree.TotalUsage().Total > 0` 时先 `WriteUsage` 再 `WriteDone`，取消路径同样下发。`classifyRunError` 与终止语义不变。Engine 不再读取模型配置、定义文件或工具列表。
  - `Executor.Execute` 的步骤照设计文档 1.4.8。补充决定：
    - `RunScope` 的 `MaxTaskLen`、`MaxResultLen`、`MaxDepth`、`ExecTimeout` 取自本次读取的运行时配置；`ExecTimeout` 解析失败或非正时取 5 分钟，`MaxDepth` 非正时取 3。
    - `BuildRequest`：`Chain = []string{entry.Name}`，`RequestModel = task.ModelName`，`ExtraPrompt` 为非空的 `task.Prompt`。
    - `Build` 成功后 `events.SetModel(resolved)` 并写 `task.ResolvedModel`。
    - 执行者不存在（`Registry.Get` 失败）或 `Build` 返回 `ErrAgentUnavailable`：写 error 事件与 `[DONE]`，落一条 `failed` 的顶层记录，`error.code = agent_unavailable`。`Build` 的其他错误（模型配置不可用等）按既有"执行失败"路径处理，`error.code = execution_error`。
    - 根节点终态：ctx 被取消或 `RunResult.Cancelled` 为 `cancelled`；`Run` 返回错误为 `failed`；否则 `completed`，`result` 取 `Tree.Content(root)`，为空时写 `任务执行完成，但未获得明确结果`。
    - 落库：`Tree.Records(...)` 后调用 `memoryManager.SaveChatTree`。`task.Status`、`task.Result`、`task.Error` 的回写不变。
  - `main.go`：`agentsDir := filepath.Join(homeDir, "agents")`，`reg := agent.BuildAgentRegistry(...)`。定时任务内置工具注册到 `reg.Main().MCPManager`。关闭时只调 `reg.Close()`。`api.NewServer` 接收注册表；原先传入的主 Agent skill backend 与 MCP manager 改为从 `reg.Main()` 取。
  - API 处理器本任务的替换规则：字段类型改为 `*agent.AgentRegistry`；原 `registry.Get(name)` 改为新的三返回值形式；原主 Agent 的 skill backend / MCP manager 改为 `registry.Main()` 的对应字段。`chat.go` 的模型解析逻辑本任务保持不变（仍把解析后的模型名传入 `Task.ModelName`），在 Task 8 调整。

- [ ] **Step 1: 写失败测试**（用 Task 6 的夹具与 `scriptedModel`；事件写出用测试内的记录型 `EventWriter`）

  事件写出：
  - `TestSSEWriter_DelegatedChunkCarriesIDs`：来源带 `ChatID` 时 `delta` 含 `agent_name`、`chat_id`、`parent_chat_id`，`chunk.model` 为来源的模型。
  - `TestSSEWriter_TopLevelChunkHasNoIDs`。
  - `TestAggregator_IgnoresDelegatedContent`：顶层与被委派的正文、思考交错写入，`Result()` 只含顶层部分。

  引擎：
  - `TestEngine_TwoLevelAttribution`：groot → a → b；每个节点的 token 等于该 Agent 模型调用次数乘以 15；步骤落在发起它的节点上。
  - `TestEngine_ParallelSameAgentAttribution`：两个并行的同名执行各有自己的 token 与步骤。
  - `TestEngine_RootContentExcludesDelegated`。
  - `TestEngine_StagedFailureMarksStepAndToolResult`：委派被拒绝时发起方的 `call_agent` 步骤为 `failed` 且带 `delegation_denied`，`WriteToolResult` 的 `isError == true`。
  - `TestEngine_UsageChunkIsTreeTotal`：`WriteUsage` 的值等于全部节点之和，且在 `WriteDone` 之前。
  - `TestEngine_UnknownEventNameIsSkipped`。
  - `TestEngine_NodeRunErrorAbortsRound`（保留既有语义）。

  执行器（内存 SQLite 的 `memory.Manager`）：
  - `TestExecutor_GrootAndOtherAgentSamePath`：分别以空 `AgentName` 与 `"a"` 执行；两条顶层记录的字段集合相同，`agent_name` 分别为空与 `a`。
  - `TestExecutor_UnknownAgentPersistsAgentUnavailable`。
  - `TestExecutor_PersistsTreeWithRootChatID`：groot → a → b 后库中三条记录，`root_chat_id` 相同，子记录 `round` 等于根的轮次，会话轮次只加一。
  - `TestExecutor_HistoryContainsOnlyTopLevel`：上例之后 `GetContextMessagesWithTokenLimit` 只返回一条，其 `Result` 不含 a、b 的输出。
  - `TestExecutor_TopLevelModelPriority`：请求模型、定义模型、都没有三种情况下的 `task.ResolvedModel`。
  - `TestExecutor_CancelMidDelegationPersistsCancelledNodes`：b 的模型调用阻塞时取消请求；断言根与未结束节点的 `status` 为 `cancelled`，`WriteUsage` 被调用，注册表可用名额等于容量。
  - `TestExecutor_DisableToolsMountsNothing`。
  - `TestExecutor_EmptyRootContentFallback`。

- [ ] **Step 2: 运行确认失败** — `go test ./internal/agent -count=1`，Expected: 编译失败或新测试 FAIL。
- [ ] **Step 3: 实现**：事件写出 → Engine → Executor → `main.go` 与 `api` 接线 → 删除旧文件与 `SaveChildChatRecord`。把被删除测试文件中仍然适用的断言（task 超长按字符计数、结果截断、`NodeRunError` 终止等）确认已由 Task 6 或本任务的新测试覆盖；`tests/TEST_CASES.md` 的更新在 Task 12。
- [ ] **Step 4: 运行确认通过**

  Run: `gofmt -l ./internal ./cmd && go build -o dist/groot ./cmd/groot && go vet ./... && go test ./... -count=1 -race`
  Expected: `gofmt -l` 无输出；构建成功；全部 PASS。
  Run: `grep -rn "SubAgentRegistry\|CallAgentTool\|TokenAccumulators\|grootmd\|GROOT\.md" --include="*.go" internal cmd`
  Expected: 只剩 `internal/cmd/init.go`、`internal/webfiles/`、`internal/sync/`、`internal/api/handler/agents.go` 中待 Task 8–10 处理的 `GROOT.md` 引用；其余无输出。
  Run: `grep -rn "SessionMd\|sessionMd\|SESSION\.md\|defaultSessionRules" --include="*.go" internal cmd`
  Expected: 无输出。

- [ ] **Step 5: 快照。**

---

### Task 8: API 行为

**Files:**
- Modify: `internal/api/handler/chat.go:85-125,235,300-325`、`agents.go`、`tools.go:45-115`、`skills.go:41-90`、`detail.go`
- Modify: `internal/api/router.go:150-152`（新增路由）、`internal/api/types/types.go:242-263`
- Test: `internal/api/handler/{chat,agents,tools,skills,detail}_test.go`

**Interfaces:**
- Consumes: `AgentRegistry.Get / Names / Delegates`、`agent.TopLevelModelName`、`Manager.ListExecutions`、`Task.ResolvedModel`。
- Produces:

  ```go
  // types
  type AgentInfo struct {
      Name        string      `json:"name"`
      Description string      `json:"description"`
      Skills      []SkillInfo `json:"skills"`
      Agents      []string    `json:"agents"` // 当前可委派名单，空时为 []
  }
  type ExecutionsResponse struct {
      Status     string              `json:"status"`
      SessionID  string              `json:"session_id"`
      Executions []memory.ChatRecord `json:"executions"`
      Usage      ExecutionsUsage     `json:"usage"`
  }
  type ExecutionsUsage struct {
      PromptTokens     int `json:"prompt_tokens"`
      CompletionTokens int `json:"completion_tokens"`
      TotalTokens      int `json:"total_tokens"`
  }
  // 路由
  GET /chat/:sid/:cid/executions → DetailHandler.Executions
  ```

  `Status` 与 `SessionID` 的取值、鉴权步骤与 `DetailHandler.Serve` 相同。

- 行为决定：
  - `chat.go` 模型处理：
    1. `agent_name` 校验提前到模型解析之前：`Registry.Get(p.AgentName)` 失败返回 400 `unknown_agent`（`groot` 与空等价）。
    2. `p.Model != ""` 时 `models.Resolve(ctx, p.Model, repo.DefaultChat)` 校验，错误映射不变。
    3. 用于上下文 token 预算与初始 `chunk.model` 的模型：`models.Resolve(ctx, agent.TopLevelModelName(p.Model, def.Model), repo.DefaultChat)`。该步因定义中的模型不可用而失败时，同样返回 400 `model_not_found`，消息为模型服务的原始错误。
    4. `Task.ModelName = p.Model`（未指定时为空）。
    5. 非流式响应的 `model` 取 `task.ResolvedModel`，为空时取第 3 步的模型名。
  - `GET /agents`：遍历 `Registry.Names()`。`groot` 的 `description` 为空时返回 `默认 Agent`。`agents` 取 `Registry.Delegates(name, []string{name})` 的名称。
  - `GET /tools`：`X-Agent-Name` 省略取 `groot`；`_builtin` 分组在 `Registry.Delegates(name, []string{name})` 非空时输出。
  - `GET /skills`：`X-Agent-Name` 省略取 `groot`。
  - `GET /web/agents/:name/definition`：`Registry.Get(name)` 命中后读 `entry.Dir/agent.md`；`file` 恒为 `agent.md`。
  - `Executions`：先按 `GET /chat/{sid}/{cid}` 的方式取记录并鉴权；记录不存在或 `ParentChatID != ""` 返回 404。`ListExecutions` 结果为空（既有记录没有 `root_chat_id`）时返回该记录自身，`usage` 取该记录的三项 token。

- [ ] **Step 1: 写失败测试**
  - `TestChat_UnknownAgentReturns400`、`TestChat_AgentNameGrootEqualsOmitted`。
  - `TestChat_ModelOmittedPassesEmptyModelName`：捕获传给执行器的 `Task.ModelName == ""`。
  - `TestChat_ModelSpecifiedIsValidatedAndPassed`、`TestChat_ModelSpecifiedUnknownReturns400`。
  - `TestChat_DefinitionModelUnavailableReturns400`。
  - `TestChat_NonStreamModelIsResolvedModel`。
  - `TestAgents_ListsGrootFirstWithDelegates`：`groot` 在首位、`description` 回落文案、每项的 `agents`。
  - `TestAgents_EmptyDelegatesIsEmptyArray`：JSON 中是 `[]` 而不是 `null`。
  - `TestAgentsDefinition_ReadsAgentMd`（groot 与其他 Agent）、`TestAgentsDefinition_UnknownReturns404`。
  - `TestTools_BuiltinGroupFollowsDelegates`：有可委派对象时出现，`agents: []` 时不出现，对 `groot` 与其他 Agent 同样成立。
  - `TestSkills_DefaultsToGroot`。
  - `TestExecutions_ReturnsTreeAndUsage`、`TestExecutions_ChildChatIDReturns404`、`TestExecutions_UnknownChatReturns404`、`TestExecutions_OwnershipEnforced`、`TestExecutions_LegacyRecordWithoutRootID`。

- [ ] **Step 2: 运行确认失败** — `go test ./internal/api/... -count=1`，Expected: FAIL。
- [ ] **Step 3: 实现。**
- [ ] **Step 4: 运行确认通过** — `go test ./internal/api/... ./internal/agent -count=1`，Expected: PASS。
- [ ] **Step 5: 快照。**

---

### Task 9: `groot init` 与 Web 文件面板后端

**Files:**
- Modify: `internal/cmd/init.go:55-185`、`internal/cmd/plugins.go:167`
- Modify: `internal/webfiles/service.go:195-290`、`internal/webfiles/scaffold.go:36-140`
- Modify: `internal/api/handler/files.go:204`（注释）
- Test: `internal/cmd/init_test.go`、`internal/webfiles/service_test.go`、`internal/webfiles/scaffold_test.go`

**Interfaces:**
- Produces（签名不变，行为变化）：`RunInit(homeDir string) error`、`(*Service).Delete(rel string) error`、`(*Service).Rename(fromRel, toRel string) error`、`(*Service).Scaffold(kind, name, agent string) (string, error)`。

- 行为决定：
  - `RunInit` 创建 `agents/groot/`、`agents/groot/mcp/`、`agents/groot/skills/`、空的 `agents/groot/agent.md`、`logs/`、`bootstrap.yaml`；已存在则跳过并打印"已存在，跳过创建"。不再创建根目录的 `skills/`、`mcp/`、`subagents/`、`GROOT.md`。
  - "下一步"第 4 条文案：`（可选）编辑 agents/groot/agent.md，填写默认 Agent 的系统提示词；在 agents/ 下新建目录并写入 agent.md 即可新增 Agent`，下一行打印 `vim <home>/agents/groot/agent.md`。
  - `plugins.go:167` 文案改为 `工作目录其余内容由 groot init 准备（agents/、logs/、bootstrap.yaml）`。
  - 文件面板保护规则照设计文档 1.4.11 的表。实现上的判定（路径已规范化为 `/` 分隔的相对路径，`groot` 的比较用 `strings.EqualFold`）：
    - 一级目录：禁止删除与改名。
    - `agents/<groot>` 及 `agents/<groot>/agent.md`：禁止删除与改名。
    - `agents/<name>/mcp`、`agents/<name>/skills`：禁止删除与改名。
    - `agents/<name>/agent.md`（非 groot）：允许删除，禁止改名。
    - `agents/<name>`（非 groot）：允许改名；删除为递归删除。
  - 递归删除只对"恰好两段、首段为 `agents`、非 groot"的路径生效。该路径是符号链接时只移除链接本身，不进入链接目标。其他目录的删除规则不变（仅空目录）。
  - `agents/<name>` 改名的目标名：沿用 `scaffoldNameRe`，不得与 `groot` 大小写不敏感相等，不得超过 31 字符，否则 `ErrInvalid`。
  - `Scaffold`：`kind=agent` 创建 `agents/<name>/`（`agent.md` 模板、`mcp/`、`skills/`），返回 `agents/<name>/agent.md`；名称与 `groot` 大小写不敏感相等或超过 31 字符返回 `ErrInvalid`；不接受 `agent` 参数。`kind=skill|mcp`：`agent` 为空取 `groot`，创建到 `agents/<agent>/skills/<name>/SKILL.md` 或 `agents/<agent>/mcp/<name>.json`；Agent 目录不存在返回 `ErrNotFound`。

- [ ] **Step 1: 写失败测试**
  - `TestRunInit_CreatesUnifiedLayout`：断言新布局的四个路径与 `logs/`、`bootstrap.yaml` 存在；`GROOT.md`、根 `skills/`、`mcp/`、`subagents/` 不存在。
  - `TestRunInit_DoesNotOverwriteExistingAgentMd`。
  - `TestDelete_AgentDirRecursive`：含 `agent.md`、`mcp/x.json`、`skills/s/SKILL.md` 的 Agent 目录被整体删除。
  - `TestDelete_GrootForbidden`、`TestDelete_GrootCaseVariantForbidden`（`agents/Groot`、`agents/GROOT/agent.md`）、`TestDelete_GrootAgentMdForbidden`。
  - `TestDelete_AgentsRootForbidden`、`TestDelete_AgentMcpAndSkillsDirForbidden`。
  - `TestDelete_NonGrootAgentMdAllowed`。
  - `TestDelete_OtherNonEmptyDirStillRejected`：`agents/a/skills/s`（非空）返回 `ErrNotEmpty`。
  - `TestDelete_AgentSymlinkRemovesLinkOnly`：`agents/link` 指向 home 内另一目录；删除后链接不存在，目标目录及其文件仍在。
  - `TestRename_GrootForbidden`、`TestRename_AgentMdForbidden`、`TestRename_NonGrootAgentAllowed`、`TestRename_AgentToGrootCaseVariantInvalid`、`TestRename_AgentNameTooLongInvalid`。
  - `TestScaffold_AgentUnderAgentsDir`、`TestScaffold_AgentNameGrootCaseVariantInvalid`、`TestScaffold_AgentNameTooLongInvalid`。
  - `TestScaffold_SkillAndMcpDefaultToGroot`、`TestScaffold_SkillForNamedAgent`、`TestScaffold_UnknownAgentNotFound`。

- [ ] **Step 2: 运行确认失败** — `go test ./internal/cmd ./internal/webfiles -count=1`，Expected: FAIL。
- [ ] **Step 3: 实现。**
- [ ] **Step 4: 运行确认通过** — `go test ./internal/cmd ./internal/webfiles ./internal/api/handler -count=1`，Expected: PASS。
- [ ] **Step 5: 快照。**

---

### Task 10: 文件同步

**Files:**
- Modify: `internal/sync/resource.go:27-100`、`internal/sync/resolver.go:9-75`、`internal/sync/webview.go:9-60`
- Test: `internal/sync/{resource,resolver,webview}_test.go`，以及该包其余测试中使用旧路径的夹具

**Interfaces:**
- Produces:

  ```go
  var SyncableResourceRoots = []string{"agents"}
  // status 为 "A" / "M" / "D"。
  func needsRestart(p, status string) bool
  ```

- 行为决定：
  - `ValidateSyncPath`：白名单根只有 `agents`。skill 单文件判定：路径段数不少于 5、首段为 `agents`、第 3 段为 `skills`；`parentSkillDir` 返回前 4 段。
  - 类别目录展开：`agents` 展开为 `agents/<name>`（与原 `subagents` 的展开方式相同）。原先对根 `skills`、`mcp` 的展开规则删除。
  - `needsRestart`（路径以 `/` 分段）：
    - `agents/<name>/mcp` 及其下任何路径：true。
    - `agents/<name>/agent.md`：状态 `A` 或 `D` 为 true（Agent 的新增或移除），`M` 为 false。
    - `agents/<name>`（整个目录作为一条记录）：true。
    - 其余（含 `agents/<name>/skills/...`）：false。
  - `BuildWebDiff` 把各条目的状态传给 `needsRestart`。

- [ ] **Step 1: 写失败测试**
  - `TestValidateSyncPath_AgentsRootOnly`：`agents`、`agents/a`、`agents/a/agent.md` 通过；`skills/x`、`mcp/x.json`、`subagents/a`、`GROOT.md`、`bootstrap.yaml`、含 `..` 的路径被拒绝。
  - `TestValidateSyncPath_SkillFileInsideAgentRejected`：`agents/a/skills/s/SKILL.md` 被拒绝，错误文本指向 `agents/a/skills/s`；`agents/a/skills/s` 通过。
  - `TestResolveLocalPaths_ExpandsAgents`。
  - `TestNeedsRestart`（表驱动）：`agents/a/mcp/x.json`+`M` 为 true；`agents/a/agent.md`+`M` 为 false、`+A` 为 true、`+D` 为 true；`agents/a`+`A` 为 true；`agents/a/skills/s`+`M` 为 false；`agents/groot/agent.md`+`M` 为 false。
  - `TestBuildWebDiff_NeedsRestartFlags`：按新规则更新既有断言。

- [ ] **Step 2: 运行确认失败** — `go test ./internal/sync -count=1`，Expected: FAIL。
- [ ] **Step 3: 实现**，并把该包其他测试夹具中的旧路径换成 `agents/...`。
- [ ] **Step 4: 运行确认通过** — `go test ./internal/sync ./internal/repo/... ./internal/api/handler -count=1`，Expected: PASS。
- [ ] **Step 5: 快照。**

---

### Task 11: Web 前端

**Files:**
- Modify: `web/src/components/files/FileTree.vue:76-118,172-180,352`、`FilePanel.vue:44-75`、`ScaffoldDialog.vue:50-60`、`syncTree.ts:40-46`、`web/src/api/files.ts:18`
- Modify: `web/src/api/sseChunk.ts`、`web/src/api/sse.ts`、`web/src/api/types.ts`、`web/src/stores/chat.ts:109-130,250-300,349-440`
- Modify: `web/src/components/chat/ChatInput.vue:27-32,168-218,328`
- Modify: `web/src/api/runtime.ts:15-21,72-77,101-106`、`web/src/components/settings/SettingsModal.vue`（子 Agent 设置分区与 Agent 卡片）
- Modify: `web/src/i18n/messages/zh-cn.ts`、`en.ts`

**Interfaces:**
- Consumes: Task 7 的 SSE `delta.chat_id` / `delta.parent_chat_id`；Task 8 的 `GET /agents` 的 `agents` 字段；Task 3 的 `subagent.max_depth`；Task 9 的后端规则。

- 行为决定：
  - **文件树保护**（与 Task 9 的后端规则逐条对应，`groot` 比较不区分大小写）：一级目录、`agents/groot`、`agents/groot/agent.md`、`agents/<name>/mcp`、`agents/<name>/skills` 禁用删除与改名；`agents/<name>/agent.md` 禁用改名。
  - **删除 Agent 的二次确认**：路径为 `agents/<name>`（非 groot）时，确认框文案用新键 `files.deleteAgentConfirm`：
    - zh-cn：`确定删除 Agent「{name}」吗？将删除其全部 skill 与 MCP 配置，且不可恢复。`
    - en：`Delete agent "{name}"? All of its skills and MCP configuration will be removed. This cannot be undone.`
  - **同步入口**：`SYNCABLE_ROOTS = ['agents']`；skill 单文件判定改为"段数不少于 5、首段 `agents`、第 3 段 `skills`"；`syncTree.ts` 同步修改。
  - **新建向导**：Agent 下拉列表取 `agents/` 的一级目录，默认选中 `groot`，请求始终带 `agent`。创建成功后展开的路径为 `agents`、`agents/<agent>`、`agents/<agent>/<dir>`；`kind=agent` 时展开 `agents`、`agents/<name>`。
  - **模型下拉框**：首项 `{ label: t('chat.followAgent'), value: '' }`，默认选中。选中它时发送请求不带 `model` 字段。已选的具体模型不在对话模型列表中时回到 `''`。删除"未选择时回落到默认模型"的逻辑。文案：zh-cn `跟随 Agent`，en `Follow agent`。下拉框宽度按当前显示的标签计算。
  - **SSE 事件**：`SseEvent` 增加 `chat_id?: string`、`parent_chat_id?: string`，从 `delta` 读取。`ToolInvocation` 增加 `chatId?: string`。`findToolDelta` 增加 `chatId` 参数，只在 `chatId` 相同的调用中匹配。带 `chat_id` 的 `content` 事件不追加到消息正文，也不送入朗读（被委派 Agent 的输出已经作为 `call_agent` 步骤的结果显示）；带 `chat_id` 的思考与工具事件按现有方式进入步骤列表。
  - **设置面板**：子 Agent 分区增加"委派层数上限"数字输入，范围 1 到 10，字段 `max_depth`，默认 3。文案：zh-cn 标签 `委派层数上限`，说明 `顶层 Agent 之下最多允许几层委派`；en 标签 `Max delegation depth`，说明 `How many levels of delegation are allowed below the top-level agent`。
  - 界面文案与注释中的 `subagents/`、`GROOT.md` 改为新路径。

- [ ] **Step 1: 实现**上述改动。
- [ ] **Step 2: 构建验证**

  Run: `cd web && npm run build`
  Expected: `vite build` 与 `vue-tsc -b` 均无错误退出。
  Run: `grep -rn "subagents\|GROOT\.md" web/src`
  Expected: 无输出。

- [ ] **Step 3: 重新构建后端**（Web 产物嵌入方式以仓库 Makefile 为准）

  Run: `go build -o dist/groot ./cmd/groot`
  Expected: 成功。

- [ ] **Step 4: 快照。** 报告中写明浏览器端的手工验证未执行，并列出 Task 12 中 `tests/TEST_CASES.md` 第四节新增的手工验证项。

---

### Task 12: 文档、测试汇总与整体回归

**Files:**
- Modify: `README.md`（所有提及 `GROOT.md`、`subagents/`、根目录 `skills/` 与 `mcp/`、子 Agent 调度、模型选择、`/agents`、`/tools`、对话历史与上下文的章节）
- Modify: `tests/TEST_CASES.md`（1.20、2.21、第四节手工验证、统计汇总）
- Modify: `tests/python/test_groot_md.py`、`test_multi_agent.py`、`test_multi_agent_real_llm.py`、`test_files_api.py`、`test_path_config.py`、`test_cli_commands.py`（目录布局与断言）
- Modify: `docs/superpowers/specs/2026-12-03-unified-agent-design.md`（状态改为"已实施"）
- Modify: `AGENTS.md`、`CLAUDE.md` 中若有对旧布局的描述则同步（当前检索未发现，执行时复查）

**行为决定：**
- `README.md` 是用户手册，功能设计章节用正面陈述，与上一版的差异单独放在迭代说明里。必须覆盖：目录布局、`agent.md` 字段与 `agents` 三态、委派规则（范围、调用链、`max_depth`）、模型优先级两张表、后续对话上下文只含顶层输入输出、`GET /agents` 的 `agents` 字段、`GET /chat/{sid}/{cid}/executions`、SSE 的 `chat_id` 与 `parent_chat_id`、Web 中删除 Agent 与"跟随 Agent"、从旧布局手工搬移的步骤（`GROOT.md` → `agents/groot/agent.md`，根 `skills/`、`mcp/` → `agents/groot/` 下，`subagents/<name>` → `agents/<name>`，需要保持纯执行者的 Agent 加 `agents: []`）。
- `tests/TEST_CASES.md`：把本计划各任务的单元测试点写入第一节；系统测试期望按新布局与新行为改写；第四节新增手工验证项：Web 删除 Agent 的确认与结果、groot 的删除与改名被禁用、"跟随 Agent"下不同 Agent 使用各自定义的模型、多层委派时步骤显示不串、设置面板的委派层数上限。
- Python 系统测试只改不跑，报告中写明"未运行，由用户执行"。

- [ ] **Step 1: 更新文档与 Python 测试。**
- [ ] **Step 2: 整体回归**

  Run: `gofmt -l ./internal ./cmd ./pkg`
  Expected: 无输出。
  Run: `go vet ./... && go test ./... -count=1 -race`
  Expected: 全部 PASS。
  Run: `go build -o dist/groot ./cmd/groot && cd web && npm run build`
  Expected: 均成功。
  Run: `grep -rn "subagents/\|GROOT\.md\|SubAgentRegistry\|grootmd" --include="*.go" --include="*.ts" --include="*.vue" internal cmd web/src`
  Expected: 无输出。
  Run: `git status --short`
  Expected: 根目录没有新增的临时目录或编译产物。

- [ ] **Step 3: 冒烟验证**（临时 home 放在 `tests/temp/` 下，结束后删除该临时目录）

  Run: `GROOT_HOME` 的指定方式以 `internal/cmd` 中 `GetDefaultHome` 的实现为准；对临时 home 执行 `dist/groot init`。
  Expected: 输出包含 `agents/groot` 的创建信息；目录中存在 `agents/groot/agent.md`、`agents/groot/mcp`、`agents/groot/skills`、`logs`、`bootstrap.yaml`，不存在 `GROOT.md` 与 `subagents`。

- [ ] **Step 4: 最终快照。** `progress.md` 中记录每个任务的快照 SHA 与真实验证输出摘要。

### 完成申报材料

- 每个任务的悬空快照 SHA。
- Task 1 的三个前提测试的实际输出。
- 未运行的验证清单：MySQL / PostgreSQL 实例测试、Python 系统测试、浏览器手工验证。
- 所有改动留在工作区，等用户明确要求时再提交。

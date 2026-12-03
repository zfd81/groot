# Solo Chat History Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 修复直接 Solo 记录的轮次、UI 历史、最近详情和共享上下文，同时用真实 `parent_chat_id` 保留内部委派的隔离与可追溯性。

**Architecture:** `parent_chat_id` 在 CallAgentTool 明确写入，在顶层/内部保存接口明确分开；三方言专门补列并按真实父记录回填旧记录。所有聚合读取按 `parent_chat_id='' AND status='completed'` 统一选择，recent 直接 SQL `LIMIT 1`。

**Tech Stack:** Go、sqlx、SQLite/MySQL/PostgreSQL、Hertz、Vue 3 + TypeScript。

**Spec:** [直接子 Agent 对话历史设计](../specs/2026-12-02-solo-chat-history-design.md)

## Global Constraints

- `master` 工作区直接开发，不建分支/worktree，不执行真实 commit，不改动 HEAD/索引。每项任务末尾 `git write-tree` + `git commit-tree` 做悬空快照，评审用它生成精确 diff。
- 每项实现任务先加载 `superpowers:test-driven-development`；需先写失败测试、看到红测、最小实现、再验证。
- `parent_chat_id VARCHAR(128) NOT NULL DEFAULT ''` 在三种方言完全一致；原始父 ID 不截断、不用代表 ID 替代。
- 迁移仅增加本字段、回填旧内部委派，不恢复通用补列逻辑，不删除/重建既有数据库。
- `MemoryRepo.SaveChat` 为顶层请求、`SaveChildChatRecord` 为内部委派。任何其它调用方不得根据 Agent 名在读取时猜父子关系。
- `LoadHistory`、`GetLatestChat`、`SearchChats` 共享顶层已完成记录条件；显式 `GetChat` 不做此限制；分页与 LIMIT 均在 SQL 完成。
- 前端不给 SQL/API 添加 Agent 过滤，不把内部任务插入对话流，不因 Agent 切换新建会话，不自动迁移旧 round。
- 遵守项目目录：Go 单元测试与源同目录；不新增测试模式/目录；不修改 `.venv`、数据库或用户生产历史实例作为验收手段。
- 文档按“功能设计/迭代说明”分开；写用户手册改根目录 `README.md`。

## Review Focus

1. **历史数据丢失/错误分类**：已有父记录缺失时旧子记录不能显式造假父关系；任务 1 的 `TestMigrate_ParentChatIDBackfillRequiresParent`。
2. **长父 ID 关联**：定时任务/通知 ID 和压缩子 ID 都必须能回填，且新写入保留原 ID；任务 1 的 `TestMigrate_ParentChatIDBackfillShortAndCompactParent` 和任务 2 的 `TestCallAgentTool_PersistsOriginalParentChatID`。
3. **内部子记录先写入**：父记录后到时不能丢掉 parent id；任务 1 的 `TestSaveChat_ExplicitTopLevelAndChildRecords` 覆盖事务与插入路径。
4. **过期/取消父记录混入上下文**：普通历史和搜索只读成功顶层；任务 1 的 `TestLoadHistory_TopLevelOnly` 和 `TestSearchChats_TopLevelOnly`。
5. **最近详情被内部子任务抢占或全表切片**：任务 1 的 `TestGetLatestChat_SQLLimitOneAndSkipsInternal` 检查 SQL 限一道，再行为测试；任务 2 的 `TestManager_GetLatestChatWithSoloAndChild` 检查接线。
6. **历史顺序/重复轮次**：任务 1 的 `TestLoadHistory_TopLevelOnly` 按 started_at 而非 round，验证载入无 Agent 名筛选。
7. **租户隔离/单一 detail 访问**：任务 3 的既有鉴权回归 + 新历史/搜索用例不得取消 `ownsOrAdmin` 或 API 用户过滤。
8. **三方言升级非幂等**：任务 1 的 `TestMigrate_ParentChatIDColumnEveryDialect` 检查 SQL 形状与 SQLite 实际 ALTER；MySQL/PG 如果本机未运行，不把其测试写成已通过。
9. **UI 看起来修复但实际只在内存中持有 Solo**：任务 3 `/sess/{sid}` 返回单测将验证再打开数据的来源；前端最终 `npm run build` 验证既有消息链。

---

### Task 1: 字段、幂等补列、旧记录回填与顶层仓储查询

**Files:**
- Modify: `internal/repo/memory.go:22-48,87-105`
- Modify: `internal/db/migrate.go:1-25` and 3 dialect `memory_chats` DDL
- Create: `internal/db/parent_chat_migration.go`
- Test: `internal/db/parent_chat_migration_test.go`
- Modify: `internal/db/migrate_test.go`
- Modify: `internal/repo/memorydb/memory.go:22-79,209-323,375-422`
- Test: `internal/repo/memorydb/memory_test.go`

**Interfaces:**
- Produces:
  - `ChatRecord.ParentChatID string 'json:"parent_chat_id,omitempty"'`（保留与已有字段的一致性）。
  - `MemoryRepo.SaveChat(ctx, rec)` 强制顶层、`rec.ParentChatID=''`，并推进会话 round。
  - `MemoryRepo.SaveChildChatRecord(ctx, rec)` 要求 ParentChatID 非空并保持 `rec.Round`，不推进会话 round；不以 `AgentName` 推断。
  - `MemoryRepo.GetLatestChat(ctx, sessionID)` 返回最新顶层已完成 SQL `LIMIT 1`，无结果 `repo.ErrNotFound`。
  - `LoadHistory` 返回所有顶层已完成按 `started_at ASC, chat_id ASC`。
- Consumes later: 新字段与上述接口；原字段类型和 `AgentName` 不变。

- [ ] **Step 1: 先存设计/计划，然后给 schema migration 写红测**

`TestMigrate_ParentChatIDColumnEveryDialect`：检查三方言 `ddlStatements` 中 memory_chats 的字段与类型；SQLite 在空库建表、删该列以构造旧表后重新 `Migrate`，验证列出现且第二次不会重复添加。
`TestMigrate_ParentChatIDBackfillShortAndCompactParent`：构造缺字段旧表、正常父记录 + 其子记录、超长父记录 + `p...` 前缀子记录（用现有 child ID 生成器的同等规则），迁移后 parent ID 必须为原始完整 ID两次执行幂等。
`TestMigrate_ParentChatIDBackfillRequiresParent`：未被任何真实父记录引用且有同名 Agent 的独立 Solo 不变，不给它错误父 ID，内部得到回填后正常识别。

- [ ] **Step 2: 运行红测并记录**
Run: `go test ./internal/db -run 'TestMigrate_ParentChatID' -v`
Expected: FAIL，提示生产环境中还不存在 helper/字段；写入实际输出到进度账本。
- [ ] **Step 3: 实现最小、专用补列与回填**

新增 `MigrateParentChatID(sqlx.DB, Dialect) error`（或同义专用名称，`Migrate` 调用原建表后首先执行）。
- 方言 columnExists: `PRAGMA table_info(memory_chats)` / `information_schema.columns` current_schema() / MySQL `DATABASE()`。
- 缺失但表存在时 `ALTER TABLE memory_chats ADD COLUMN parent_chat_id VARCHAR(128) NOT NULL DEFAULT ''`；SQLite 可等价 VARCHAR(128)定义。全部完整闭合错误。
- 提供一个私有父前缀 helper，使 `GenerateChildChatID` 在 64 字符超限处复用它，避免反向推导。通用候选从数据库 SELECT 有效 `session_id, chat_id`；为它们构建 `普通 chat_id` 与所需的 `p + sha256(原始ID)[:8]` 代表 ID；以 parameterized SQL 联合精确比较 `SUBSTR(child.chat_id,1,LENGTH(?)+1)=?`，除此外不做 Agent/round 归类；候选的直接顶层恰好伪造成指定 child ID 形状需要 `parent` 行实际 `round` 相同的附加条件（委托记录写父 round）。
- `UPDATE child SET parent_chat_id=parent.chat_id WHERE child.parent_chat_id='' AND child.agent_name<>'' AND ...`；EXISTS 求父即可选原 ID。不可匹配直接 Solo 保持空，不做额外自动 round 改写。
- 建表 DDL 同步 `parent_chat_id VARCHAR(128)` default 空；新空表的补列应幂等跳过，无需回充。不要触碰 SQLite `chat_id` VARCHAR64 / ID 生成类。
- [ ] **Step 4: 跑迁移 + 原 browse DB 测试并验证**
Run: `go test ./internal/db -count=1 -v`
Expected: PASS。不对用户 Postgres 实际启动运行，只测临时 SQLite 和方言片段。
- [ ] **Step 5: 给 repository 写行为红测**

`TestSaveChat_ExplicitTopLevelAndChildRecords`：顶层 `AgentName:"weather"` 也 round=1，下一条不同顶层 Agent 继续 round=2；内部有 ParentChatID 与 Round=1 不推进 round且可 GetChat；父后于子插入测试。原有 `SaveChat` sub-agent 推断测试改往显式接口方法。
`TestLoadHistory_TopLevelOnly`：混合父/内部/直接 Solo/失败/取消；规定每个 StartedAt 可控不同，预期顶层 direct+主 Agent 的时间正序、带原 AgentName/ParentChatID。
`TestGetLatestChat_SQLLimitOneAndSkipsInternal`：较旧 Solo 与更新内部记录，返回 Solo；AST/捕获常量字符串含 `LIMIT 1`，不靠最新递增 int 偶然经过。
`TestSearchChats_TopLevelOnly`：owner/keyword/LIKE 转义/limit 仍生效；直接 Solo 可搜，内部任务同关键词不能搜出来。
- [ ] **Step 6: 验证红测**
Run: `go test ./internal/repo/memorydb -run 'Test(SaveChat_Explicit|LoadHistory_TopLevel|GetLatestChat_SQL|SearchChats_TopLevel)' -v`
Expected: FAIL（字段/新接口不存在，原查询错误）。
- [ ] **Step 7: 实施 repository**
仓储私有插入 helper 明确顶层标记与 parent id。`ChatRecord.ParentChatID`，`chatRow` db 对应列；`SaveChat` 写空并 round+1/CAS，child 写原 ID和不推进 round；Error 与 JSON/step 行为原样保留。共享 `topLevelCompleted(alias)`。
`LoadHistory`, `GetLatestChat`, `SearchChats` 保持 owner/escape/order，新的历史/最近顺序见 Interfaces；placeholder 交给 `Rebind`。
- [ ] **Step 8: 验证并快照**
Run: `go test ./internal/db ./internal/repo/memorydb -count=1 -v`，`gofmt -w ...` 后一次回归。
Run: `tree=$(git write-tree) && git commit-tree "$tree" -m "snapshot: parent chat storage"`；SHA 存 `.superpowers/sdd/2026-12-02-solo-chat-history/progress.md`。

### Task 2: Manager、CallAgentTool 与共享上下文接线

**Files:**
- Modify: `internal/memory/memory.go:17-28`, `manager.go:126-155,199-285`, `types.go:21-42`
- Modify: `internal/agent/call_agent.go:247-277`, `executor.go` only if Solo ambiguity remains/tests require it
- Test: `internal/memory/manager_test.go`
- Modify: `internal/memory/memory_test.go:473-576`
- Test: `internal/agent/call_agent_test.go`
- Test: `internal/agent/executor_test.go`

**Interfaces:**
- Consumes: Task 1 `SaveChat`, `SaveChildChatRecord`, `GetLatestChat`。
- Produces: `(*Manager).SaveChildChatRecord`；History/context 全包含顶层 Solo，Message 保留 `parent_chat_id`，latest 返回相同集合。
- Caller 接线：CallAgentTool 的 `saveChildChatRecord` 一併写 `ParentChatID:t.parentChatID`，用 `SaveChildChatRecord`。

- [ ] **Step 1: 写历史/上下文红测**

`TestManager_TopLevelHistoryAndContext` 同构混合入库，顶层 Solo 可被 GetHistory / GetContextMessages 窗口 / token 限制共用，内部和失败父记录排除，但 `GetChatRecord` 依然能按 child id 返回，AgentName 为原样。
`TestManager_GetLatestChatWithSoloAndChild`：成功 Solo 后追加新内部记录，返回 Solo，nil empty 等价已有。
- [ ] **Step 2: 跑红测**
Run: `go test ./internal/memory -run 'TestManager_(TopLevelHistoryAndContext|GetLatestChatWithSoloAndChild)' -v`
Expected: FAIL（旧上层名称/接口未接线）。
- [ ] **Step 3: 最小实现 Manager**
接口和 types 加 `SaveChildChatRecord`、`ParentChatID`，latest 去加载全部，errors.Is ErrNotFound 保持 nil,nil，其他误差透传。不新增读取 Agent 名过滤或改变 existing window tokenset。
- [ ] **Step 4: 写 CallAgentTool 原始 ID/内部保存接线红测**

在临时内存 Manager / fake entry 使子工具真实返回，调用 `InvokableRun` 后 Load SQL 仓储记录检查 parent id 长度/原始值及无父记录也能保存（依赖已有 session）；创建超长 `parentChatID` 验收仍原样存字段。
增加小范围接线断言 `Record.ParentChatID=t.parentChatID` 并 manager `SaveChildChatRecord`；不让 CallAgentTool 用 `SaveChatRecord`，否则 red。不需改变 child ID 生成器或 token accumulator。
- [ ] **Step 5: 验证后实现**
Run red，改 `CallAgentTool.saveChildChatRecord` only；若 Executor 顶层当前使用 SaveChat 即不改动，不因 agent name 重新分流。
- [ ] **Step 6: 所有相关 Go 测试**
Run: `go test ./internal/agent ./internal/memory ./internal/repo/memorydb ./internal/db -count=1 -v`
Expected: PASS；根据实际错误修 fixture，不能删除数据隔离用例。
Run snapshot commit-tree。

### Task 3: HTTP/UI、手册、测试汇总与完整检查

**Files:**
- Modify: `internal/api/handler/session_test.go`, `detail_test.go`, `search_test.go`
- Modify: `README.md:45-56,1027-1067,2420-2488,2640-2700`, `2026-11-05-db-schema-create-only-design.md` iteration only
- Modify: `tests/TEST_CASES.md`
- Verify: `web/src/stores/chat.ts:199-245`, `web/src/api/types.ts:35-78`

**Interfaces:**
- Consumes: Task 2 权威 History/detail。前端已把所有 messages 装配成 user/assistant 对；已含 `agent_name` 类型，ParentChatID 可补 API type。
- Produces: 直接 Solo `/sess/:sid、/chat/:sid、/sess/search` 可见；聚合历史不带内部记录，原 clone API 无更改。

- [ ] **Step 1: HTTP 位点回归**

`TestGetSession_ReturnsDirectSoloButNotDelegatedChat`、`TestDetail_GetLatestReturnsDirectSolo`、`TestSearchSessions_FindsDirectSolo`，断言 `agent_name=weather`、`parent_chat_id=''`，旧的明确 child detail 对用户/tenant 仍允许本人查看，冒充他租户不能。保持 response 兼容旧 key。先运行；如因为此前 repair 已经绿，记录并解釈不需假造红测。
- [ ] **Step 2: UI 验证与必要修改**

读取最终 chat store，用既有 `HistoryMessage` 加 `parent_chat_id?: string` 字段；不用再写 UI 工具脚本，因为 source store 本来就消费成功 `GET /sess` 每条历史。若字段都不用，只需清楚 UI 没自有 Agent filter，不做额外改动。运行 `npm --prefix web run build` 校验 Vue3/TS，产物变更遵循仓库现状。
- [ ] **Step 3: 更新文档**
README 明确直接 Solo 历史正常轮次、共享上下文，内部委派只留档作为父执行过程且可按明确 cid 查。正常历史/搜索口径统一；`messages[].parent_chat_id` 文档；建表策略补充此定向幂等补列，保留旧政策的功能设计，增加“迭代说明”说明允许与原因，不任意泛化迁移系统。测试汇总列出真实已验证项。
- [ ] **Step 4: 完整验证**
```bash
go test ./internal/... -count=1
go test ./internal/memory ./internal/db ./internal/repo/memorydb ./internal/agent ./internal/api/handler -count=1 -v
npm --prefix web run build
go test ./... -count=1
```
顺序：gofmt 修改文件后上述命令；实际只跑本机可用方言，说明 MySQL/PostgreSQL live integration 未跑不冒充通过。
- [ ] **Step 5: 最终快照**
在 progress.md 保存 `tree=$(git write-tree) && git commit-tree "$tree" -m "snapshot: solo history complete"` SHA与真实验证结果；保留原工作区不自动提交，不删除 ledger 直到整体评审通过。

### 完成申报材料

- 每项任务真实快照 SHA（与用户 git commit 不同）。
- SQL 迁移和回填测试的实际覆盖、三方言 live 实例未测项。
- UI build 真实结论，未经浏览器整链验证时明确说明。
- 既有 session.round 不会自动改写的数据兼容说明。

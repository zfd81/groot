# Memory 模块设计

**日期**：2026-05-11（初版）/ 2026-06-10（迁移到数据库后端后重写）/ 2026-06-26（移除定时清理）
**状态**：实现稿
**作者**：zfd81 + Claude

---

## 一、功能设计

### 1.1 概述

Memory 模块负责 Groot 会话数据的持久化存储。通过 `repo.MemoryRepo` 接口落到 `memory_sessions` / `memory_chats` 两张数据库表。

**核心设计原则**：

- **两表存储**：`memory_sessions`（会话元数据） + `memory_chats`（每轮对话的结构化记录）
- **历史按需聚合**：不存独立的 `history.json`，每次 LLM 上下文构建时通过 `LoadHistory` 从 `memory_chats` 实时聚合
- **全量保存、按需截断**：DB 中保存全部轮次，传递给 LLM 的上下文只取最近 N 轮
- **Repository 抽象**：所有持久化操作走 `MemoryRepo` 接口；`memorydb` 实现层根据 dialect 选择 `INSERT IGNORE` / `ON CONFLICT` 等方言

**核心概念层级**：

```
Session（会话）
  └─ Round（顶层请求）
       └─ Chat（一次执行：顶层或被委派）
            └─ Step（步骤，一次工具调用或 LLM 输出）
```

### 1.2 ID 格式

三种 ID 由 `internal/memory/idgen.go` 生成。

| ID | 格式 | 示例 |
|----|------|------|
| `session_id` | `{YYYYMMDDHHMMSSmmm}_{random4}` | `20260418100000523_a1b2` |
| `chat_id` | `{YYYYMMDDHHMMSSmmm}_{后缀}`（后缀为 4 位 base36，固定 22 个字符） | `20261204103000523_k3f9` |
| `step_id` | `{YYYYMMDD}-{HHMMSSmmm}-{random6}` | `20260418-100005000-a1b2c3` |

- 时间戳精确到毫秒
- `random4` / `random6` 由小写字母 + 数字组成
- 随机源统一 `crypto/rand`
- `chat_id` 对所有来源使用同一种格式：接口发起的顶层对话、被委派的执行、定时任务执行、定时任务通知（已于 2026-12-05 移除，旧数据原样保留）。它只标识一次执行，记录之间的关系由 `parent_chat_id`、`root_chat_id`、`agent_name` 表达

#### 1.2.1 chat_id 唯一性

`GenerateChatID()` 在同一进程内严格不重复，包括同一毫秒内并行发起的多次委派：

- **每毫秒随机起点 + 同毫秒严格自增**：后缀 = `base36((offset + counter) mod 36^4, 4)`
- 同一毫秒内 `counter` 严格递增，不重抽 offset
- `offset` 仅在 ms 严格大于 lastMs 时重新随机
- 系统时钟回退（`ms < lastMs`）时用 lastMs 生成时间部分，`counter` 接着累加，避免与历史 ID 碰撞
- 在锁内取 `time.Now()`，保证同一锁观察到的 ms 单调非递减

`chat_id` 的唯一范围是所属会话：`memory_chats` 以 `(session_id, chat_id)` 为联合主键，不同会话可以出现相同的 `chat_id`。

### 1.3 数据载体

`memory_sessions` 与 `memory_chats` 两张表的 DDL、字段语义、索引设计、写入事务约定详见 [数据库后端设计 §1.9.6 / §1.9.7](2026-06-10-database-backend-design.md)。本节只列与 memory 业务直接相关的关键点：

#### 1.3.1 memory_sessions

会话元数据表，**不存对话历史正文**。轻量字段：

| 列 | 含义 |
|---|---|
| `session_id` | 主键，业务 ID |
| `tenant_id` / `user_id` | 会话归属标识；列表与搜索按两者过滤 |
| `title` | 会话标题，可经 `UpdateTitle` 单独修改 |
| `prompt` | 预留：长会话的历史压缩摘要 |
| `round` | 当前顶层请求轮数；`SaveChatTree` 在事务内 +1 |
| `updated_at` | 每次新增执行树时刷新；反映会话最后活跃时间 |

#### 1.3.2 memory_chats

每次执行的完整结构化记录：一条顶层请求对应一行，被委派执行每节点各一行。关键列：

| 列 | 类型 | 含义 |
|---|---|---|
| `chat_id` | 与 `session_id` 组成联合主键 | 业务 ID，在所属会话内唯一 |
| `session_id` / `round` | 外键风格 + INT | 所属 session + 该 session 内的轮次（顶层记录推进 round；被委派记录沿用顶层记录的 round） |
| `agent_name` | VARCHAR(64) | 执行者 Agent 名；顶层由 `groot` 执行时为空字符串，被委派执行为对应 Agent 名 |
| `parent_chat_id` | VARCHAR(128) | 直接发起方的 `chat_id`；顶层记录为空字符串 |
| `root_chat_id` | VARCHAR(128) | 所属顶层执行的 `chat_id`；顶层记录等于自身的 `chat_id` |
| `caller` | VARCHAR(64) | `user` / `schedule`（已于 2026-12-05 移除，仅为历史数据可能存在的值）/ `internal_system` 等 |
| `prompt` / `instruction` / `result` | LONGTEXT | 系统提示 + 用户指令 + 助手回复 |
| `steps` | LONGTEXT JSON | ReAct 步骤数组（每行的 steps 各自记录该 Agent 自身的工具调用序列） |
| `status` | VARCHAR(16) | `'running' \| 'completed' \| 'failed' \| 'cancelled'` |
| `error` | TEXT JSON | 失败原因 `{"code":"...","message":"..."}`；成功为空字符串 |
| `model` | VARCHAR(64) | 本次执行实际选用的模型 ID（如 `gpt-4o`、`claude-opus-4-7`） |
| `prompt_tokens` / `completion_tokens` / `total_tokens` | INT | LLM token 计数；按事件源 Agent 分别归属 |
| `duration_ms` | BIGINT | 执行耗时（毫秒） |
| `started_at` / `finished_at` | BIGINT | 毫秒戳；运行中 `finished_at = NULL` |

`(session_id, round)` 仅作非唯一索引——被委派记录沿用顶层记录的 round，会与顶层记录同 round 共存；顶层记录同 round 的唯一性靠 `SaveChatTree` 事务里的乐观锁（CAS `UPDATE memory_sessions SET round=next WHERE round=cur`）保证。

### 1.4 执行树记录策略

顶层执行与全部被委派执行**同表（`memory_chats`）持久化**，每次执行一行，通过 `parent_chat_id`、`root_chat_id`、`agent_name` 还原委派树：

- 顶层记录：`parent_chat_id = ''`，`root_chat_id` 等于自身的 `chat_id`；事务推进 `memory_sessions.round`
- 被委派记录：`parent_chat_id` 为直接发起方的 `chat_id`，`root_chat_id` 为顶层记录的 `chat_id`；沿用顶层记录的 round，**不推进 `memory_sessions.round`**
- 顶层由 `groot` 执行时 `agent_name = ''`；被委派记录的 `agent_name` 为对应 Agent 名

写入时机：顶层执行结束后，由 Executor 把整棵执行树交给 `SaveChatTree`，在一个事务内写入根记录与全部子记录；被委派执行不在 `call_agent` 返回时单独写库。

设计原因：

- session 的 round 是顶层请求的轮次，被委派执行不消耗 round
- `LoadHistory` 过滤 `status = 'completed' AND parent_chat_id = ''` 后得到的全是顶层轮次，上下文顺序清晰
- 每次执行仍以独立行存在，token / steps / model / duration 等字段不丢失，可观测性完整

### 1.5 Memory 接口

```go
type Memory interface {
    // Session 管理
    CreateSession(sessionID, tenantID, userID, title string) error
    RenameSession(sessionID, title string) error
    ExistsSession(sessionID string) bool
    OwnsSession(sessionID, tenantID, userID string) bool
    GetSessionInfo(sessionID string) (*SessionInfo, error)
    ListSessions(owner *repo.SessionOwner, limit, offset int) ([]SessionInfo, int, error)

    // History 管理
    AppendMessage(sessionID string, message *Message) error
    GetHistory(sessionID string) (*History, error)
    GetRoundCount(sessionID string) int
    GetContextMessages(sessionID string, windowSize int) ([]Message, error)
    GetContextMessagesWithTokenLimit(sessionID string, windowSize int, maxContextTokens int) ([]Message, error)

    // Chat 记录管理
    SaveChatRecord(sessionID string, record *ChatRecord) error
    GetChatRecord(sessionID string, chatID string) (*ChatRecord, error)
    GetLatestChatRecord(sessionID string) (*ChatRecord, error)
}
```

`Manager` 在接口之外还提供 `SaveChatTree(sessionID string, root *ChatRecord, children []*ChatRecord) error` 与 `ListExecutions(sessionID, rootChatID string) ([]*ChatRecord, repo.TokenSum, error)`，分别用于整棵执行树落库与委派树查询。

`Manager` 是 `Memory` 的唯一实现，构造签名：

```go
func NewManager(log *logger.Logger, memRepo repo.MemoryRepo) *Manager
```

**强约束**：`memRepo == nil` 时 `panic("memory: NewManager: memRepo must not be nil")`。Manager 必须持有 `MemoryRepo` 引用，启动期通过 `repofactory.NewRepos` 构造的进程级单例注入。

`Manager` 在接口之外额外提供 `DeleteSession(sessionID string) error` 方法，调用 `MemoryRepo.DeleteSession` 删除会话及其所有对话记录；该方法不在 `Memory` 接口中。

### 1.6 类型归属

数据类型归属于 `internal/repo/memory.go`，`internal/memory/types.go` 通过类型别名转发，避免业务包与实现层的循环依赖：

```go
// internal/memory/types.go
type ChatRecord = repo.ChatRecord
type Step      = repo.Step
type Error     = repo.Error
```

`memory` 包额外定义 `SessionInfo` / `Message` / `History` 三个 API/视图层结构体，由 `Manager.GetHistory` / `ListSessions` 等方法把 `repo.ChatRecord` 转换成对外结构。

### 1.7 两条读路径

```
                     ┌───────────────────────┐
                     │      Memory 模块       │
                     │  memory_chats 实时聚合  │
                     └──────┬────────────────┘
                            │
               ┌────────────┴────────────┐
               │                         │
               ▼                         ▼
     ┌──────────────────┐      ┌──────────────────────┐
     │   API 查询路径     │      │   LLM 上下文路径       │
     │  GetHistory()    │      │  GetContextMessages() │
     │  返回全部轮次      │      │  返回最近 N 轮（截断）  │
     └──────────────────┘      └──────────────────────┘
```

- **API 路径**（`GET /sess/{sid}`、`GET /chat/{sid}`）：`MemoryRepo.LoadHistory` 返回该 session 全部已完成的顶层轮次（`status='completed' AND parent_chat_id=''`，按 `round ASC` 排序）
- **LLM 上下文路径**：`GetContextMessages` 调用 `GetHistory` 后按 `windowSize` 截取最后 N 条；`windowSize <= 0` 不限制

### 1.8 持久化路径

#### 1.8.1 写入

| 接口方法 | 实现 |
|---|---|
| `CreateSession` | `MemoryRepo.CreateSession(ctx, &Session{...})`（INSERT，session_id 已存在返回 `repo.ErrConflict`） |
| `SaveChatTree` | `MemoryRepo.SaveChatTree(ctx, root, children)`：事务内 `SELECT round → INSERT` 根记录与全部子记录 `→ UPDATE memory_sessions`，任一冲突整棵树不写入 |

`SaveChatTree` 的并发写策略详见 [数据库后端设计 §1.9.7 写入新 chat 的事务约定](2026-06-10-database-backend-design.md#197-memory_chats)。

#### 1.8.2 读取

| 接口方法 | 实现 |
|---|---|
| `GetSessionInfo` | `MemoryRepo.GetSession`，`ErrNotFound` 包装为 `会话不存在: {sid}` |
| `GetHistory` | `MemoryRepo.GetSession` + `LoadHistory`，把 `[]ChatRecord` 转为 `History.Messages` |
| `GetChatRecord` | `MemoryRepo.GetChat(ctx, sessionID, chatID)`，查询条件为 `session_id = ? AND chat_id = ?`；`ErrNotFound` 包装为 `对话记录不存在: {cid}` |
| `GetLatestChatRecord` | `LoadHistory` 取末位 |
| `ExistsSession` | `MemoryRepo.ExistsSession` |
| `GetRoundCount` | `MemoryRepo.GetSession` 取 `Round` |

#### 1.8.3 列举

`ListSessions(limit, offset)` 调用 `MemoryRepo.ListSessions` 取全量按 `updated_at DESC` 排序，再在内存做 `[offset:offset+limit]` 切片。返回 `(infos, total, err)`，total 始终是全量计数。

### 1.9 系统提示词来源

Memory 模块不提供会话级系统提示词注入。每次执行的系统提示词由 Agent 的 `agent.md` 正文、请求提供的 `system` 消息（仅顶层）与委派说明（仅挂载 `call_agent` 时）组成，详见 [统一 Agent 机制设计](2026-12-03-unified-agent-design.md)。

### 1.10 配置

```yaml
memory:
  history_window: 20              # LLM 上下文窗口（轮次数），-1 不限制
```

| 配置项 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `history_window` | int | `20` | LLM 上下文最大轮次数；-1 不限制 |

> `MemoryConfig.Directory` 字段仍保留在结构体中作为兼容字段，业务代码不再读取——DB 模式下不存在"memory 目录"概念。

### 1.11 错误处理

| 场景 | 处理 |
|---|---|
| 会话不存在（`MemoryRepo.GetSession` 返 `repo.ErrNotFound`） | `GetSessionInfo` / `GetHistory` 返回 `"会话不存在: {sessionID}"` |
| 对话记录不存在（该会话内找不到这个 `chat_id`，`MemoryRepo.GetChat` 返 `repo.ErrNotFound`） | `GetChatRecord` 返回 `"对话记录不存在: {chatID}"` |
| `SaveChatTree` 乐观锁失败（`UPDATE memory_sessions SET round=... WHERE round=cur_round` 0 行） | 返 `repo.ErrConflict`，整棵树不写入；调用方需重新 `GetSession` 获取最新 round 重试 |

### 1.12 实现约束

**类型归属**

- `ChatRecord` / `Step` / `Error` 定义在 `internal/repo/memory.go`，`memory` 包通过类型别名导出
- `Session` 类型定义在 `internal/repo/memory.go`，`memory` 包用 `SessionInfo` 视图层结构对外
- `Message` / `History` / `SessionInfo` 由 `internal/memory/types.go` 拥有

**ID 生成**

- 所有 ID 生成函数收敛到 `memory/idgen.go`：`GenerateSessionID` / `GenerateChatID` / `GenerateStepID`
- 随机源统一 `crypto/rand`

**活跃状态管理**

- 活跃对话状态唯一数据源是 `RuntimeState.activeChats`（不在 DB 中）
- 状态查询走 `RuntimeState` 接口，不在 Memory 重复实现

**status 映射**

| 执行结果条件 | status 值 |
|---|---|
| `ctx.Err() == context.Canceled` | `cancelled` |
| `err != nil`（执行异常） | `failed` |
| `result.Cancelled == true` | `cancelled` |
| `result != nil`（正常完成） | `completed` |
| 其他未知情况 | `failed` |

ChatRecord 与 Message 的 status 映射逻辑只在 executor 中出现一次，Message 从 ChatRecord 拷贝。

**Repo 持有**

- Manager 必须持有 `repo.MemoryRepo` 引用（构造期校验非 nil）
- 启动期通过 `repofactory.NewRepos` 构造进程级单例后注入
- 运行期不切换后端

### 1.13 实现文件

| 文件 | 说明 |
|---|---|
| `internal/repo/memory.go` | `MemoryRepo` 接口 + `Session` / `ChatRecord` / `Step` / `Error` 数据结构 |
| `internal/repo/memorydb/memory.go` | `MemoryRepo` 数据库实现（SQLite / MySQL / PostgreSQL 共用一份 SQL） |
| `internal/memory/types.go` | `SessionInfo` / `Message` / `History` + ChatRecord 类型别名 |
| `internal/memory/memory.go` | `Memory` 接口定义 |
| `internal/memory/manager.go` | `Manager` 实现（持有 `MemoryRepo`） |
| `internal/memory/idgen.go` | ID 生成器（3 种 ID） |
| `internal/config/config.go` | `MemoryConfig` 配置项 |

### 1.14 启动与停止

**启动**：

1. `db.Open(cfg.Database, homeDir)` 初始化数据库连接
2. `repofactory.NewRepos(sqlxDB, dialect, homeDir)` 构造 `MemoryRepo`
3. `memory.NewManager(log, repos.Memory)`

**停止**：上层关闭 `*sqlx.DB`。Memory 模块自身无后台任务需要停止。

### 1.15 设计决策记录

| 决策 | 结论 | 原因 |
|---|---|---|
| 持久化抽象 | `MemoryRepo` 接口 + `memorydb` 实现 | 一套 SQL 同时支持 SQLite / MySQL / PostgreSQL，方言差异由 `db.Dialect` 适配 |
| 历史正文存放 | `memory_chats` 行式存储，无单独 history.json | 行式按 `(session_id, round)` 自然有序；`LoadHistory` 实时聚合避免主从写放大 |
| ChatRecord 字段拆列 vs 单 JSON | 关键字段（status / round / agent_name / *_tokens / duration_ms）拆列，剩余 JSON | 索引/查询走列；扩展信息保留 JSON 不破坏 schema |
| 被委派执行记录 | 与顶层记录同表存储，按 `parent_chat_id` / `root_chat_id` / `agent_name` 还原委派树；沿用顶层 round，不推进 session.round | token / steps / model / duration 完整可观测；`LoadHistory` 过滤 `parent_chat_id=''` 即可只取顶层轮次 |
| 系统提示词来源 | Agent 的 `agent.md` 与请求 `system` 消息 | Memory 不注入会话级规则，提示词随执行者定义与请求变化 |
| 会话生命周期 | 不做定时清理，会话长期保留在数据库中 | 数据库后端可承载长期数据；用户/运维可按需通过 SQL 或 `DeleteSession` 接口显式删除 |
| history.json 是否截断存储 | 不存 history.json，DB 全量保留 | API 需要返回完整历史；LLM 上下文按 round 截断 |
| LLM 上下文如何控制 | 读取时按轮次截断 | 简单有效，无需 token 计数 |
| 是否做摘要压缩 | 不做（`memory_sessions.prompt` 列预留以后用） | 先上纯截断；session 级长会话压缩摘要将来由 prompt 列承接 |
| 是否做行锁 | `SaveChatTree` 走「读 round → INSERT 整棵树 → CAS UPDATE round」乐观锁 | 同 session 并发写极少，乐观锁足够；整棵树在同一事务内写入，失败不留下半棵树 |
| 多租户隔离 | 不做（`user_id` 列预留） | 一个实例服务一个企业应用 |

## 二、迭代说明

### 2.1 与上一版差异

历史版本基于 `storage.Storage` 接口 + `history.json` + `chats/{chat_id}.json` 文件实现，文档详见 [`archive/2026-05-11-memory-design.md`](archive/2026-05-11-memory-design.md)。

#### 持久化抽象

- **新增**：`repo.MemoryRepo` 接口（`CreateSession` / `GetSession` / `ExistsSession` / `ListSessions` / `SaveChat` / `GetChat` / `LoadHistory` / `DeleteSession`）
- **退役**：`storage.Storage` 接口在 memory 模块内的全部使用；`Manager` 不再持有 `storage.Storage` 字段
- **新增**：`internal/repo/memorydb/` 实现 `MemoryRepo`

#### 数据载体

- **调整**：会话元数据从 `{memoryDir}/{session_id}/history.json` 文件迁移到 `memory_sessions` 表
- **调整**：每轮对话详情从 `{memoryDir}/{session_id}/chats/{chat_id}.json` 文件迁移到 `memory_chats` 表
- **调整**：对话历史不再独立落盘——`GetHistory` / `GetContextMessages` 实时聚合 `memory_chats`
- **新增**：`memory_chats` 拆出 `agent_name` / `caller` / `prompt` / `*_tokens` / `started_at` / `finished_at` 等结构化列
- **新增**：`(session_id, round)` 索引（非唯一）+ `SaveChat` 事务内 CAS 乐观锁防主 Agent 并发写冲突

#### 类型归属

- **调整**：`ChatRecord` / `Step` / `Error` 类型从 `internal/memory/types.go` 移到 `internal/repo/memory.go`；`memory` 包通过 `type ChatRecord = repo.ChatRecord` 别名转发，调用方无需改代码
- **保留**：`SessionInfo` / `Message` / `History` 仍在 `internal/memory/types.go`

#### 接口签名

- **调整**：`NewManager(memoryDir, retentionDays, log, store)` → `NewManager(log, memRepo)`
- **调整**：`Memory` 接口移除 `Cleanup(ctx) (int, error)` 方法
- **保留**：`Memory` 接口其余方法签名向后兼容；`AppendMessage` 在 DB 模式下退化为 no-op（`SaveChat` 已自动维护 round）；`GetMemoryDir()` 返回空字符串

#### 配置入口

- **移除**：`memory.retention_days`、`memory.cleanup_schedule` 配置项
- **移除**：`memory.directory` 配置项（DB 模式下无 memoryDir 概念）
- **移除**：`env.yaml` 中的 `minio` 节
- **新增**：`env.yaml` 中的 `database` 节决定后端
- **保留**：`memory.history_window` 不变

#### 定时清理

- **移除**：`internal/memory/cleanup.go` 整文件、`Manager.Cleanup` 方法、`MemoryRepo.DeleteExpiredSessions` 接口及其 `memorydb` 实现
- **移除**：`gocron` 注册的每日 memory 清理 Job
- **保留**：`MemoryRepo.DeleteSession` 显式删除单个会话能力不变（API 层的 delete session 仍走该接口）

#### 附件接口

- **保留**：`Memory` 接口不再包含附件相关方法（自上一版起就已经移除）；附件仅由 `internal/attachment/` 做请求级校验，不做持久化（详见 [附件与会话规则设计](2026-06-05-attachment-and-session-rules-design.md)）

### 2.2 2026-12-04 chat_id 统一格式与会话内主键

详见 [chat_id 统一格式与会话内主键设计文档](2026-12-04-chat-id-unification-design.md)。

- **调整**：`chat_id` 由两种格式（主 Agent 的 17 位纯数字时间戳、子 Agent 的 `{parentChatID}_{HHMMSSmmm}_{random4}_{agentName}`）调整为一种格式 `{YYYYMMDDHHMMSSmmm}_{后缀}`，固定 22 个字符；ID 表由四种 ID 调整为三种。
- **移除**：`GenerateChildChatID`、子 ID 的拼接规则，以及超长时的紧凑前缀。
- **调整**：`GenerateChatID` 沿用原函数名，内部采用原先子 Agent ID 的「每毫秒随机起点 + 同毫秒自增」机制。
- **调整**：`memory_chats` 的主键由 `chat_id` 单列调整为 `(session_id, chat_id)`。
- **调整**：`MemoryRepo.GetChat` 增加 `sessionID` 参数，会话条件下沉到 SQL；此前由 `Manager` 读出记录后比对会话归属。

### 2.3 统一 Agent 机制（2026-12-03）

详见 [统一 Agent 机制设计文档](2026-12-03-unified-agent-design.md)。

- **新增**：`memory_chats.parent_chat_id` / `root_chat_id` 与索引 `idx_mc_root (session_id, root_chat_id)`；一次顶层请求的整棵委派树每节点一行，同事务写入。
- **调整**：被委派执行的记录由顶层执行结束后的 `SaveChatTree` 统一写入，不再由 `call_agent` 在返回时单独写库。
- **调整**：历史、最近详情与搜索的顶层条件由 `agent_name=''` 调整为 `status='completed' AND parent_chat_id=''`。
- **移除**：`session_rules.md` 嵌入与会话级系统提示词注入；系统提示词改由 `agent.md` 与请求提供。

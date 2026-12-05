# chat_id 统一格式与会话内主键设计文档

> 注：Agent 对话定时任务（`/schedule` 接口、`schedule` 权限点、内置调度工具、`schedule_tasks` / `schedule_executions`）已于 2026-12-05 移除；旧数据原样保留，不再产生新数据。详见 [移除 Agent 定时任务层设计文档](2026-12-05-remove-agent-schedule-design.md)。本文中涉及"定时任务执行""定时任务通知"来源的描述，仅用于说明这些历史数据的 `chat_id` 格式。

## 一、功能设计

### 1.1 功能概述

`chat_id` 标识一次执行。一次执行可以是接口发起的顶层对话、一次被委派的执行、一次定时任务执行，或一次定时任务通知。每次执行在 `memory_chats` 中对应一条记录。

所有来源的 `chat_id` 使用同一种格式，由同一个生成函数产生。`chat_id` 的唯一范围是所属会话：`memory_chats` 以 `(session_id, chat_id)` 为联合主键，定位一条记录需要同时给出这两个值。

这样设计的目的有两个：

- `chat_id` 只表达"哪一次执行"，不携带发起方、Agent 名或任务名。记录之间的关系由 `parent_chat_id`、`root_chat_id`、`agent_name` 三列表达。
- 不同会话各自生成 `chat_id`，互不影响。两个会话出现相同的 `chat_id` 是合法状态。

### 1.2 目标与非目标

**目标**

- 四种来源的 `chat_id` 格式一致，长度固定。
- 同一会话内 `chat_id` 不重复，包括同一毫秒内并行发起的多次委派。
- 同一个定时任务的每次执行各有一个 `chat_id`，每次执行的对话记录都能落库。
- 定时任务执行的顶层记录带有真实的开始时间与耗时。
- 对外接口以 `/chat/{sid}/{cid}` 定位一次执行；`chat_id` 在路径与响应字段中作为不透明字符串使用。

**非目标**

- `session_id`、`step_id`、`task_id` 的格式不在本设计范围内，包括定时任务会话 ID 的秒级精度（见 1.4.3）。
- 不为多实例同毫秒碰撞提供重试（见 1.4.2）。
- 不提供历史库的结构升级，遵循《数据库建表策略设计文档》的只新建原则。
- Agent 名的长度上限不在本设计范围内（见 1.4.6）。

### 1.3 能力清单

1. 一个生成函数 `memory.GenerateChatID()` 产生全部 `chat_id`，格式为 `{YYYYMMDDHHMMSSmmm}_{后缀}`，固定 22 个字符。
2. 同一进程生成的 `chat_id` 互不相同。
3. `memory_chats` 的主键为 `(session_id, chat_id)`，三种方言一致。
4. 按 `chat_id` 或 `root_chat_id` 读取记录的查询都带 `session_id` 条件。
5. 定时任务的每次执行、每次通知各生成一个 `chat_id`。
6. 调度执行记录中的 `chat_id` 等于该次执行在 `memory_chats` 中顶层记录的 `chat_id`。
7. 每条顶层记录的开始时间都是真实时刻，耗时由开始时间到结束时间计算。

### 1.4 设计细节

#### 1.4.1 格式

| 部分 | 内容 | 长度 |
|------|------|------|
| 时间 | 生成时刻，`YYYYMMDDHHMMSSmmm`，本地时区，精确到毫秒 | 17 |
| 分隔符 | `_` | 1 |
| 后缀 | 4 位 base36，字符集为 `0-9a-z` | 4 |

示例：`20261204103000523_k3f9`。

格式与 `session_id`（`{YYYYMMDDHHMMSSmmm}_{random4}`）外形相同。两者出现在不同的字段与路径位置，不会混用。

`chat_id` 的字符串顺序在不同毫秒之间与生成顺序一致；同一毫秒内的先后不由字符串顺序保证。

#### 1.4.2 唯一性

**同一进程内严格不重复。** 生成函数持有一把进程级互斥锁，锁内完成以下步骤：

1. 读取当前毫秒。
2. 当前毫秒大于上次记录的毫秒时：记录新毫秒，计数清零，抽取一个 `0` 到 `36^4-1` 之间的随机起点。
3. 当前毫秒小于上次记录的毫秒时（系统时钟回退）：使用上次记录的毫秒生成时间部分，计数继续累加。
4. 后缀取 `(起点 + 计数) mod 36^4` 的 4 位 base36 编码，然后计数加一。

同一毫秒内后缀依次递增，生成 `36^4`（1,679,616）个之后才会回绕，实际达不到这个数量。

时间部分取本地时间。夏令时回拨使某一小时的本地时间出现两次时，这一小时内先后生成的两个 `chat_id` 的时间部分可能相同，此时由随机起点区分，两者相同的概率与多实例情形相同。

一次顶层请求及其整棵委派树在同一个进程内执行，因此一棵委派树内的 `chat_id` 互不相同。

**多实例之间依靠随机起点区分。** 两个实例在同一毫秒为同一个会话各生成一个 `chat_id` 时，两者相同的概率约为 168 万分之一。发生时，后写入的那棵委派树整体不落库，`SaveChatTree` 返回 `repo.ErrConflict`，执行器记一条错误日志；已落库的记录不受影响。

#### 1.4.3 生成位置

| 来源 | 生成位置 | 说明 |
|------|----------|------|
| 接口发起的顶层对话 | `internal/api/handler/chat.go` | 注册活跃状态之前生成 |
| 被委派的执行 | `internal/agent/delegation.go` | 每次 `call_agent` 调用生成一个 |
| 定时任务执行 | `internal/schedule/runner.go` 的 `Run` 与 `RunImmediate` | 作为 `agent.Task.ID` |
| 定时任务通知 | `internal/schedule/notify.go` | 作为通知轮的 `agent.Task.ID` |

`agent.Task.ID` 即顶层执行的 `chat_id`，执行器用它作为执行树的根节点 ID。

定时任务的任务轮与通知轮在同一个会话中先后执行，是两条顶层记录，各有一个 `chat_id`。

定时任务每次执行使用一个独立的会话，会话 ID 为 `{task_id}-{YYYYMMDDTHHMMSS}-sched`，精确到秒。同一任务在同一秒内的第二次触发在创建会话时结束，不产生执行，也不生成 `chat_id`。

调度执行记录 `schedule.ExecutionRecord` 的 `chat_id` 字段取任务轮的 `agent.Task.ID`，定时触发与立即执行两条路径都填写。通过它与 `session_id` 可以查到该次执行在 `memory_chats` 中的顶层记录。

#### 1.4.4 表结构

`memory_chats` 的主键为 `(session_id, chat_id)`：

| 方言 | 写法 |
|------|------|
| SQLite | 表内 `PRIMARY KEY (session_id, chat_id)` |
| MySQL | 表内 `PRIMARY KEY (session_id, chat_id)` |
| PostgreSQL | 表内 `PRIMARY KEY (session_id, chat_id)` |

`chat_id` 与 `session_id` 两列均为 `NOT NULL`，列类型为 SQLite `TEXT`、MySQL 与 PostgreSQL `VARCHAR(64)`。

索引 `idx_mc_root` 建在 `(session_id, root_chat_id)` 上，用于读取一棵委派树：SQLite 与 PostgreSQL 为 `CREATE INDEX IF NOT EXISTS idx_mc_root ON memory_chats(session_id, root_chat_id)`，MySQL 为表内 `KEY idx_mc_root (session_id, root_chat_id)`。

`parent_chat_id` 与 `root_chat_id` 存放同一会话内另一条记录的 `chat_id`，引用范围限定在本记录的 `session_id` 之内。

#### 1.4.5 读取

`repo.MemoryRepo` 中按 `chat_id` 定位的三个方法都以 `session_id` 为第一个定位参数：

| 方法 | 查询条件 |
|------|----------|
| `GetChat(ctx, sessionID, chatID)` | `session_id = ? AND chat_id = ?` |
| `ListExecutions(ctx, sessionID, rootChatID)` | `session_id = ? AND root_chat_id = ?`，按 `started_at ASC, chat_id ASC` |
| `SumExecutionTokens(ctx, sessionID, rootChatID)` | `session_id = ? AND root_chat_id = ?` |

`GetChat` 在该会话内找不到这个 `chat_id` 时返回 `repo.ErrNotFound`。

`memory.Manager` 的 `GetChatRecord(sessionID, chatID)` 与 `ListExecutions(sessionID, rootChatID)` 把两个参数原样传给仓储层。

对外接口按路径中的 `sid` 与 `cid` 定位记录：

| 接口 | 定位方式 |
|------|----------|
| `GET /chat/{sid}/{cid}` | `(sid, cid)` 对应的记录 |
| `GET /chat/{sid}/{cid}/executions` | 会话 `sid` 内 `root_chat_id = cid` 的全部记录 |
| `POST /chat/{sid}/{cid}/stop` | 会话 `sid` 当前正在执行且 `chat_id = cid` 的对话 |

流式响应中，顶层 chunk 的 `id` 为顶层执行的 `chat_id`；被委派执行的事件在 delta 中携带 `agent_name`、`chat_id`、`parent_chat_id`。前端按 `chat_id` 归属同一条消息内的事件。

#### 1.4.6 Agent 名长度

Agent 名最多 31 个字符。这是 Agent 的命名规则，由常量 `memory.MaxChildAgentNameLen` 定义，在 Agent 注册与 Web 文件面板创建时校验。它与 `chat_id` 的长度无关。

#### 1.4.7 错误处理

- 写入时主键冲突：`SaveChatTree` 返回 `repo.ErrConflict`，整棵树不写入，会话轮次不推进。
- 读取时记录不存在或不属于该会话：仓储层返回 `repo.ErrNotFound`，接口返回 HTTP 404，错误类型 `invalid_request_error`，错误码 `task_not_found`，消息"对话记录不存在"。

#### 1.4.8 执行开始时间

顶层执行的开始时间取 `agent.Task.StartTime`，它写入顶层记录的 `started_at`，并与结束时间一起决定 `duration_ms`。

- 接口发起的顶层对话：入口在构造任务时取当前时间。
- 定时任务的任务轮：取本次触发的时刻，与调度执行记录的 `started_at` 是同一个值。定时触发与立即执行两条路径相同。
- 定时任务通知：通知轮开始时取当前时间。

`StartTime` 为零值时，执行器在执行开始时取当前时间。任何调用方构造的任务都能得到真实的开始时间。

### 1.5 测试

**Go 单元测试**

| 包 | 覆盖内容 |
|----|----------|
| `internal/memory` | `GenerateChatID` 的格式（22 个字符，匹配 `^\d{17}_[0-9a-z]{4}$`）；同一毫秒内连续生成不重复；并发生成不重复 |
| `internal/db` | 三种方言的建表语句声明联合主键与 `idx_mc_root (session_id, root_chat_id)`；新建库中两个会话可写入相同的 `chat_id`，同一会话写入相同的 `chat_id` 被拒绝 |
| `internal/repo/memorydb` | 两个会话存在相同 `chat_id` 时，`GetChat`、`ListExecutions`、`SumExecutionTokens` 各自只返回本会话的数据；会话不匹配时 `GetChat` 返回 `ErrNotFound`；冲突时整棵树回滚 |
| `internal/agent` | 被委派执行的 `chat_id` 符合统一格式；同一 Agent 被并行委派两次得到两个不同的 `chat_id`；`StartTime` 为零值的任务落库后 `started_at` 为执行开始的时刻 |
| `internal/schedule` | 定时触发与立即执行各执行一次，两次的顶层 `chat_id` 符合统一格式、互不相同，且不等于任务 ID；通知轮的 `chat_id` 符合统一格式且不同于任务轮；调度执行记录的 `chat_id` 等于任务轮的顶层 `chat_id`；任务轮的 `StartTime` 等于调度执行记录的 `started_at` |

**Python 系统测试**

`tests/python/` 中断言 `chat_id` 格式的用例按统一格式书写，由用户运行。

### 1.6 留给实现者

- 生成函数内部状态的命名与组织方式。
- `memory.Manager.ListExecutions` 中先读根记录再查询的步骤是否合并为一次查询。
- 测试用例的拆分与命名。

## 二、迭代说明

### 2.1 与上一版差异

**格式**

- 调整：顶层对话的 `chat_id` 由 17 位纯数字时间戳调整为 `{YYYYMMDDHHMMSSmmm}_{后缀}`。
- 调整：被委派执行的 `chat_id` 由 `{发起方 chat_id}_{HHMMSSmmm}_{random4}_{agent_name}` 调整为统一格式，不再包含发起方 ID 与 Agent 名。
- 调整：定时任务执行的 `chat_id` 由任务 ID 调整为统一格式，每次执行生成一个。
- 调整：定时任务通知的 `chat_id` 由 `{session_id}-notify` 调整为统一格式。
- 移除：`memory.GenerateChildChatID`、`memory.ChildChatParentPrefix`、`memory.CompactChildPrefix`、`repo.CompactChildPrefix`，以及超长时的 `p` + 16 位十六进制紧凑前缀。
- 调整：`memory.GenerateChatID` 沿用原函数名，内部采用原先被委派 ID 的"每毫秒随机起点 + 同毫秒自增"机制。

**表结构与查询**

- 调整：`memory_chats` 的主键由 `chat_id` 单列调整为 `(session_id, chat_id)`。列的顺序与其余列定义未调整。
- 调整：索引 `idx_mc_root` 由 `(root_chat_id)` 调整为 `(session_id, root_chat_id)`。
- 调整：`repo.MemoryRepo` 的 `GetChat`、`ListExecutions`、`SumExecutionTokens` 增加 `sessionID` 参数。此前这三个查询不带会话条件，会话归属由 `memory.Manager` 读出记录后比对。

**定时任务**

- 修复：同一定时任务从第二次执行起，根记录的 `chat_id` 与第一次相同，触发主键冲突，对话记录无法落库。
- 修复：调度执行记录的 `chat_id` 此前为秒级时间戳，与 `memory_chats` 中的实际值不一致；立即执行路径此前不填写该字段。
- 修复：定时任务的任务轮此前不设置 `StartTime`，顶层记录的 `started_at` 落库为零值时间，`duration_ms` 随之失真。
- 新增：执行器对零值 `StartTime` 取当前时间。

**Agent 名**

- 调整：31 个字符的上限此前由 `chat_id` 的列宽推导而来，本版起为独立的命名规则，数值不变。

**数据**

- 主键变化不提供升级路径。已有的开发库按《数据库建表策略设计文档》1.4 删除后重启重建。

### 2.2 需要同步的文档与测试

- `README.md`：附录 C 的 ID 格式表与说明；被委派事件字段表中 `chat_id` 的格式说明；Agent 名 31 个字符上限的说明。
- `tests/TEST_CASES.md`：ID 生成、通知轮 ID、被委派记录关联等用例说明。
- 现行设计文档中描述 `chat_id` 格式、主键或生成函数的段落：统一 Agent 机制、记忆、API、数据库后端、定时任务（`agent.Task` 的 ID、调度执行记录的 `chat_id`、立即执行路径）、定时任务通知、子 Agent 单元清理、直接 Solo 历史、运行时加固、Groot Agent 总体设计。
- 不同步：`2026-05-24-multi-agent-design.md`。该文档描述的是统一 Agent 机制之前的子 Agent 实现，已落后于现有代码。
- 代码注释：把 31 个字符解释为 `chat_id` 列宽余量的三处注释（`internal/memory/idgen.go`、`internal/webfiles/service.go`、`web/src/components/files/ScaffoldDialog.vue`），只改文字，数值与逻辑不变。
- Go 测试：`internal/memory/idgen_test.go`、`internal/memory/memory_test.go` 中的格式断言；`internal/schedule/notify_test.go` 中对 `{session_id}-notify` 的断言；仓储层与数据库包中依赖单列主键的用例。
- Python 系统测试：`tests/python/conftest.py` 的 `assert_chat_id_format`、`tests/python/test_id_formats.py`、`tests/python/test_multi_agent_real_llm.py` 中对旧格式的断言。

## 三、方案选择

### 3.1 主键

| 方案 | 做法 | 取舍 |
|------|------|------|
| `chat_id` 单列 | `chat_id` 全表唯一 | 查询最简单；不同会话的 `chat_id` 互相牵制，纯时间戳在跨会话同毫秒时冲突，定时任务以任务 ID 为值时每次执行都冲突 |
| **`(session_id, chat_id)`（采用）** | `chat_id` 在会话内唯一 | 与接口路径 `/chat/{sid}/{cid}` 的定位方式一致；查询需要带 `session_id` |
| `(session_id, chat_id, agent_name)` | 再加入 Agent 名 | 同一 Agent 可在同一毫秒被并行委派两次，三个值完全相同，区分不了；同时会允许同一会话出现 `chat_id` 相同而 Agent 名不同的记录，与接口、`parent_chat_id`、前端按 `chat_id` 定位的前提冲突 |

### 3.2 格式

| 方案 | 做法 | 取舍 |
|------|------|------|
| 纯毫秒时间戳 | `{YYYYMMDDHHMMSSmmm}` | 最短；同一会话内并行委派会落在同一毫秒，不唯一 |
| 分来源各用一种格式 | 顶层用时间戳，委派拼接发起方 ID 与 Agent 名 | 从 ID 能读出层级；长度随层级增长，需要紧凑前缀兜底，Agent 名长度受列宽限制，定时任务另有两种写法 |
| **时间戳加自增后缀（采用）** | `{YYYYMMDDHHMMSSmmm}_{后缀}` | 长度固定，所有来源一致，同一进程内严格唯一；从 ID 读不出层级，层级由 `parent_chat_id`、`root_chat_id` 表达 |

### 3.3 由设计者决定的事项

以下事项未经用户逐项确认，由设计者决定：

- 生成函数沿用 `memory.GenerateChatID` 这个名字。
- 仓储层三个读取方法增加 `sessionID` 参数，会话条件下沉到 SQL。
- 索引 `idx_mc_root` 调整为 `(session_id, root_chat_id)`。
- 调度执行记录的 `chat_id` 改为任务轮的顶层 `chat_id`，立即执行路径同样填写。
- 定时任务会话 ID 的秒级精度不调整，同一任务同一秒内只执行一次的现状保持不变。
- `2026-05-24-multi-agent-design.md` 不同步。
- 开始时间的修复分两处：定时任务传入触发时刻，执行器对零值兜底。

# 统一 Agent 机制设计文档

| 属性 | 内容 |
|------|------|
| 日期 | 2026-12-03 |
| 状态 | 已实施 |

## 一、功能设计

### 1.1 功能概述

Groot 中的每个 Agent 是一份磁盘上的定义。所有 Agent（含默认 Agent `groot`）使用同一种定义格式，由同一个注册表加载，由同一段代码装配和执行，通过同一个 `call_agent` 工具互相委派，并以同一种记录落库。

目的是让 Agent 的能力可以自由组合：任何 Agent 都可以作为用户请求的入口，也可以把独立任务委派给其他 Agent，被委派的 Agent 还可以继续委派。

`groot` 与其他 Agent 的区别只有五点：

1. 请求未指定 Agent 时由它执行；
2. 它只发起委派，不接受委派；
3. 它的 `description` 可以省略；
4. 它的定义不可删除、不可改名，缺失时启动自动补建；
5. 内置定时任务工具只注册给它（已于 2026-12-05 移除，旧数据原样保留），健康检查接口报告的是它的 skill 与 MCP 状态。

### 1.2 目标与非目标

**目标**

- 一种定义格式、一个目录布局、一个注册表。
- 一条装配路径：顶层请求与被委派执行产出同一种 eino Agent。
- 任意 Agent 之间按定义声明的范围委派，多层嵌套。
- 每次执行（顶层或被委派）一条同构的记录，可按一次用户请求查出整棵委派树及其 token 合计。

**非目标**

- 不提供把其他目录布局下的用户文件搬入 `agents/` 的迁移工具。
- 不提供 Agent 之间共享 skill / MCP 的全局层；需要共用时使用符号链接。
- 不在 Web 对话界面提供逐层展开委派过程的视图。
- 不提供 Agent 目录增删与 `mcp/` 变更的热加载；这两类变更在重启后生效。
- `agent.md` 中的 `temperature`、`max_tokens` 不参与装配。

**反目标**（即使功能可用也算失败）

- 代码中存在按"是否 groot"分叉的装配或执行路径（1.1 列出的五点除外）。
- 委派可以形成循环或无界嵌套。
- 同一棵委派树里，某次执行的 token 或步骤被记到另一次执行的记录上。

### 1.3 能力清单

- 所有 Agent 位于 `{GROOT_HOME}/agents/{name}/`，各自拥有 `agent.md`、`mcp/`、`skills/`。
- `agent.md` 的 `agents` 字段声明可委派范围：省略为全部，列表为指定，空列表为不委派。
- 任何 Agent 都可作为顶层请求的执行者（请求的 `agent_name`）。
- 任何有可委派对象的 Agent 持有 `call_agent`；被委派的 Agent 同样可以持有。
- 委派受三重约束：定义声明的范围、调用链去重、深度上限。
- 被委派执行的流式事件逐层透出到顶层调用方，带执行者的 `agent_name`。
- 每次执行一条 `memory_chats` 记录，带直接父记录与顶层记录的 ID。
- `groot init` 生成 `agents/groot/`；Web 工作台中 `groot` 不可删除、不可改名。

### 1.4 设计细节

#### 1.4.1 目录布局

```
{GROOT_HOME}/
├── bootstrap.yaml          # 实例级
├── logs/                   # 实例级
├── plugins/                # 实例级
└── agents/
    ├── groot/
    │   ├── agent.md
    │   ├── mcp/
    │   └── skills/
    └── {name}/
        ├── agent.md
        ├── mcp/
        └── skills/
```

`agents/` 下的一级目录名即 Agent 名。指向目录的符号链接视为目录。

#### 1.4.2 定义格式

`agent.md` 由 YAML frontmatter 与 Markdown 正文组成，正文是该 Agent 的系统提示词。

```markdown
---
description: 出行规划
model: gpt-x
agents: [weather, booking]
---
你是出行规划助手……
```

| 字段 | 含义 | 规则 |
|------|------|------|
| `description` | 该 Agent 的用途，出现在其他 Agent 的委派清单中 | `groot` 可省略，其他 Agent 必填且非空 |
| `model` | 该 Agent 使用的模型配置名，优先级见 1.4.4 | 可选 |
| `agents` | 可委派的 Agent 名单 | 可选，写法见下 |

`agents` 的写法：

| 写法 | 含义 |
|------|------|
| 省略该字段 | 可委派给所有其他 Agent |
| `agents: [a, b]` | 只能委派给 a、b |
| `agents: []` | 不委派 |
| `agents:`（写了键但值留空） | 不委派，与 `agents: []` 相同 |

"所有其他 Agent"不包含自身，也不包含 `groot`。列表中出现自身、`groot` 或未注册的名字时，忽略该项并记 ERROR 日志，其余项照常生效。解析必须区分"字段省略"与"空列表"；写了 `agents` 键但值留空（YAML null）按空列表处理。

`groot` 的 `agent.md` 允许没有 frontmatter（含空文件）：整个文件视为正文，所有字段取省略值。`groot` 的 frontmatter 未闭合或 YAML 非法时，同样把整个文件视为正文、所有字段取省略值，并记 ERROR 日志指出文件与原因；用户写下的提示词不会被丢弃，默认入口保持可用。其他 Agent 的 `agent.md` 必须有合法的 frontmatter。

#### 1.4.3 注册表

`AgentRegistry` 在启动时扫描 `agents/`，为每个合法目录构建一个 `AgentEntry`：

| 内容 | 来源 |
|------|------|
| `Name` | 目录名 |
| `Description`、`Instruction`、`Model` | `agent.md` |
| `Delegates` | 由 `agents` 字段解析出的可委派名单（已排序、已去除非法项） |
| MCP Manager | `{dir}/mcp/` |
| Skill Backend 与 skill 中间件 | `{dir}/skills/` |

加载规则：

- 非 `groot` 的目录出现以下任一情况时跳过并记 ERROR，不阻断启动：目录名超过 `memory.MaxChildAgentNameLen`（31 字符）、缺少 `agent.md`、解析失败、缺少 `description`。`groot` 的解析容错见 1.4.2。
- `agents/groot/` 或其 `agent.md` 缺失：启动时创建目录与空的 `agent.md` 后加载。`groot` 的 `agent.md` 存在但读取失败时，以空定义加载并记 ERROR 日志指出文件与原因。`groot` 的条目始终存在。
- `Delegates` 依赖完整的 Agent 名单，在取用时由注册表中的 Agent 名单与已加载的定义解析；两者都在启动时确定，同一个 Agent 的可委派范围在进程运行期间保持一致。`agents` 中的无效项在全部条目加载后各记一条 ERROR。

定义的生效时机：

- Agent 的集合（有哪些 Agent）与各自的 MCP 连接在启动时确定，重启后才变化。
- `agent.md` 的内容（正文、`description`、`model`、`agents`）在启动时读取并解析一次，保存在注册表中。执行、委派与列表接口都使用这份已加载的定义，运行期间不读取 `agent.md`。修改 `agent.md` 后重启生效。
- 启动时解析失败的处理见上面的加载规则：非 `groot` 的 Agent 不加载，`groot` 按 1.4.2 的容错规则加载。
- 运行期间 `agent.md` 或其目录被删除、改名：该 Agent 仍按启动时加载的定义可用，重启后才从注册表中消失。
- `skills/` 是唯一在运行期间生效的内容：每次请求实时扫描该 Agent 的 `skills/` 目录，目录不存在时视为没有 skill。
- MCP 或 skill 资源构建失败的非 `groot` Agent 跳过并记 ERROR；`groot` 的 MCP 或 skill 构建失败时以空工具集加载并记 ERROR，保证默认入口可用。

注册表同时持有委派并发信号量（见 1.4.6）。关闭时释放所有条目的 MCP 连接。

注册表是 API、Executor、`call_agent` 取得 Agent 信息的唯一入口。任何调用方不直接按路径读取某个 Agent 的 MCP、skill 或定义文件（Web 定义查看接口除外，它按 `agents/{name}/agent.md` 实时读盘，名称必须先命中注册表）。

#### 1.4.4 装配

一个装配函数负责把 `AgentEntry` 变成可运行的 eino `ChatModelAgent`，顶层请求与被委派执行都调用它：

```go
type BuildRequest struct {
    ExecutionID   string             // 本次执行的 chat_id
    RequestModel  string             // 仅顶层：请求显式指定的模型名，未指定为空
    CallerModel   string             // 仅被委派：发起方本次执行实际使用的模型名
    React         config.ReactConfig // 本次请求读取的推理参数
    Chain         []string           // 调用链上的 Agent 名，含本 Agent
    DisableTools  bool               // 请求级工具开关，仅顶层可为 true
    ExtraPrompt   []string           // 追加到系统提示词的段落（请求 prompt）
    // 委派所需的请求级依赖（事件输出、执行树、会话信息等）
}

func (e *AgentEntry) Build(ctx context.Context, req BuildRequest) (adk.Agent, resolvedModel string, err error)
```

装配规则对所有 Agent 相同：

- **模型**：按执行的位置取优先级，每次执行现场解析，设置面板中的模型变更对下一次执行生效。

  | 执行位置 | 优先级（从高到低） |
  |----------|--------------------|
  | 顶层执行 | 请求显式指定的模型 > `agent.md` 的 `model` > 系统默认模型 |
  | 被委派执行 | `agent.md` 的 `model` > 发起方本次执行实际使用的模型 |

  "请求显式指定"指调用方在请求中给出了模型名（`/chat/completions` 的 `model`、定时任务定义中的模型（已于 2026-12-05 移除，旧数据原样保留））。请求入口在调用方给出模型名时校验其可用性，未给出时把空值交给装配，由装配按上表解析；请求入口不提前把空值替换成默认模型。"发起方实际使用的模型"是发起方按本表解析出的结果，因此逐层向下传递。
- **推理参数**：最大迭代、单步超时、失败重试来自本次请求读取的运行时配置。
- **工具**：该 Agent 的 MCP 工具，加上 `call_agent`（满足 1.4.5 的挂载条件时）。
- **skill**：该 Agent 的 skill 中间件。
- **系统提示词**：按顺序拼接 `agent.md` 正文、请求 `prompt`（仅顶层）、委派说明（仅挂载 `call_agent` 时）。空段落跳过。
- **`DisableTools`**：为真时不挂任何工具、skill 中间件与 `call_agent`。
- **内部事件透出**：挂载 `call_agent` 的 Agent 打开 eino 的 `EmitInternalEvents`，使其委派对象的事件向上透出。
- **eino Agent 名**：使用 `ExecutionID` 而不是 Agent 名，见 1.4.7。

#### 1.4.5 委派

委派使用 eino 的 `adk.NewAgentTool` 包装被委派 Agent，由 `call_agent` 工具发起。`call_agent` 是请求级、且按发起方构造的实例：每个持有它的 Agent 有自己的一份，记录发起方的执行 ID、调用链与本次可委派名单。

**挂载条件**

一次执行的可委派名单 = `Delegates` − 调用链上已出现的 Agent。满足以下全部条件时挂载 `call_agent`：

1. 可委派名单非空；
2. 调用链深度未达上限；
3. `DisableTools` 为假。

`call_agent` 的 `agent_name` 参数枚举、工具描述与系统提示词中的委派说明都只列出本次可委派名单。因此循环与超深委派在工具暴露层面就不存在；下文的运行时校验用于兜住模型编造的名称。

**深度上限**

`subagent.max_depth`（设置面板可改，默认 3，合法区间 1..10）是顶层执行之下允许的委派层数。默认值下 `groot → a → b → c` 合法，`c` 不持有 `call_agent`。

**调用链**

调用链是从顶层执行者到当前 Agent 的 Agent 名序列，经 ctx 逐层传递。一个 Agent 不会出现在自己的下游调用链中。

**`call_agent` 的执行流程**

1. 解析入参；非法 JSON 返回 error。
2. 校验 `agent_name` 在本次可委派名单内；不在则返回工具结果（文案见下）。
3. 校验 `task` 长度（字符数）不超过 `subagent.max_task_length`。
4. 在执行树登记子节点（1.4.7），生成子执行 ID。
5. 取得并发名额（1.4.6）。
6. 以 `subagent.exec_timeout` 派生超时 ctx，调用被委派 Agent 的 `Build`，再经 AgentTool 运行。
7. 结果按 `subagent.max_result_length` 截断（字符数）。
8. 在执行树写入子节点的终态（结果、状态、错误、起止时间）。
9. 返回。

**失败语义**

模型可以纠正的失败以工具结果返回（`error == nil`），ReAct 循环继续；没有后续步骤可恢复的失败返回 error，终止本轮。

| 失败 | 返回 | 步骤错误码 |
|------|------|-----------|
| `agent_name` 未注册 | 工具结果 | `delegation_unknown_agent` |
| `agent_name` 已注册但不在本次可委派名单内（超出声明范围、在调用链上、是 `groot`） | 工具结果 | `delegation_denied` |
| `task` 超长 | 工具结果 | `delegation_task_too_long` |
| 被委派 Agent 构建失败（模型配置不可用等） | 工具结果 | `delegation_unavailable` |
| 被委派 Agent 执行失败或超时 | 工具结果 | `delegation_failed` |
| 发起方 ctx 已取消；入参非法 JSON | error | — |

工具结果文案使用固定格式，包含本次可委派名单与下一步建议：

- 未注册或被拒绝：`无法委派给 Agent "<name>"：<原因>。当前可委派的 Agent：a、b。请从列表中选择；若都不合适，请直接完成任务，不要再次调用 call_agent。`
  - 原因取值：`该 Agent 不存在`、`该 Agent 不在可委派范围内`。
- task 超长：`task 长度超过 <max> 字符上限（实际 <n> 字符），请缩短后重试。`
- 构建失败：`Agent "<name>" 当前不可用：<err>。请尝试其他 Agent，或直接完成任务。`
- 执行失败或超时：`Agent "<name>" 执行失败：<err>。你可以简化 task 后重试、换用其他 Agent，或直接完成任务。`

以工具结果返回的失败，同时记到发起方对应的 `call_agent` 步骤上（步骤 `status="failed"`，带 `error`），使被拦下的委派在发起方的记录里可查。做法：`call_agent` 用 `compose.GetToolCallID(ctx)` 取得本次工具调用的 ID，把错误码与原因暂存到发起方节点上；顶层事件循环在处理该工具调用的结果事件时合并暂存内容，有暂存失败的步骤记为 `failed`，其余记为 `completed`。步骤序列因此始终只由事件循环写入。

**被委派 Agent 的输入**

被委派 Agent 只收到 `task` 作为用户消息，看不到发起方的对话历史。

#### 1.4.6 并发与超时

- 并发上限 `subagent.max_concurrency` 约束同一时刻正在运行的被委派执行数，全实例共享。
- 一个被委派执行在等待自己发起的委派返回期间让出名额，委派返回后重新取得名额再继续。因此持有名额的始终是正在推理的执行，嵌套委派不会因为上层占着名额而互相等待。让出与重取由 ctx 中携带的名额句柄完成；顶层执行不占名额，也没有句柄。
- `subagent.exec_timeout` 对每次委派单独计时，自取得名额后开始。嵌套委派的超时 ctx 派生自发起方的 ctx，上层超时或取消会同时结束其下游的全部执行。

#### 1.4.7 执行树、事件归属与审计

**执行 ID**

每次执行有一个 `chat_id`，由 `memory.GenerateChatID()` 生成，格式为 `{YYYYMMDDHHMMSSmmm}_{后缀}`，固定 22 个字符。顶层执行的 `chat_id` 由请求入口生成；被委派执行的 `chat_id` 由 `call_agent` 在每次调用时生成。`chat_id` 在所属会话内唯一，只标识一次执行；执行之间的关系由 `parent_chat_id`、`root_chat_id`、`agent_name` 表达。

**执行树**

每个顶层请求持有一棵内存中的执行树，节点按 `chat_id` 索引：

| 节点字段 | 写入方 |
|----------|--------|
| `chat_id`、`parent_chat_id`、`root_chat_id`、`agent_name`、`instruction`、开始时间 | 登记时（顶层由 Executor，子节点由 `call_agent`） |
| `model` | `Build` 解析出模型后 |
| token 用量、步骤序列、正文输出 | 顶层事件循环 |
| 委派失败的暂存（按工具调用 ID） | `call_agent`，由事件循环合并进步骤 |
| 结果、状态、错误、结束时间 | 执行结束时（顶层由 Executor，子节点由 `call_agent`） |

执行树并发安全，生命周期与顶层请求相同。

**事件归属**

装配时把 `ExecutionID` 作为 eino Agent 的名字，因此每个事件的 `AgentName` 就是产生它的那次执行的 `chat_id`。顶层事件循环是事件的唯一消费者，按 `event.AgentName` 在执行树中找到节点，把 token 用量与步骤记到该节点上。同一个 Agent 在一棵树里被调用多次（含并行）时，每次执行的 ID 不同，归属不会混淆。

写给调用方的事件使用节点的 `agent_name`：顶层执行者的事件不带 `agent_name`，被委派执行的事件带其 Agent 名。被委派执行的事件另带 `chat_id` 与 `parent_chat_id`（与 `agent_name` 同在 `delta` 中），使调用方能区分同名 Agent 的多次执行；顶层执行者的事件不带这两个字段。`chunk.model` 取事件所属节点的 `model`，事件写出层按执行 ID 而不是 Agent 名查找模型。Web 对话面板把各层执行的步骤放在同一个步骤列表中，按 `chat_id` 区分归属并标注执行者的 Agent 名，不做分层嵌套。

正文输出按节点分别累积。顶层记录的 `result`、非流式响应的 `content` 与进入会话历史的内容只取根节点的正文，不包含被委派执行的输出；被委派执行的正文只出现在它自己的记录与流式事件中。

事件逐层透出要求两点：每个挂载 `call_agent` 的 Agent 打开 `EmitInternalEvents`；`call_agent` 把收到的工具选项原样传给 AgentTool 的 `InvokableRun`。

这一做法依赖一个前提：eino 的 `ChatModelAgent` 把配置的 `Name` 原样写入事件的 `AgentName`，且该名字不进入模型输入。实施的第一步用单元测试验证这一前提（含两层嵌套与同名并行两种情况）。前提不成立时，改为给每次执行套一层转发事件并改写 `AgentName` 的包装 Agent，其余设计不变。

**落库**

顶层事件循环结束后，由一个函数把执行树的全部节点写入 `memory_chats`，每个节点一条记录，顶层与被委派执行使用同一套字段映射与状态判定：

| 条件 | `status` | `error.code` |
|------|----------|--------------|
| 正常返回 | `completed` | — |
| 执行出错 | `failed` | `execution_error` |
| 被取消（请求断开、用户停止、上层超时） | `cancelled` | — |
| 节点已登记但没有终态（上层提前终止） | `cancelled` | — |

每条记录包含：`chat_id`、`session_id`、`round`、`parent_chat_id`、`root_chat_id`、`agent_name`、`instruction`、`result`、`steps`、`status`、`error`、`model`、三项 token 用量、起止时间与耗时。

- `agent_name`：执行者的 Agent 名。顶层由 `groot` 执行时为空字符串。
- `parent_chat_id`：直接发起方的 `chat_id`；顶层记录为空字符串。
- `root_chat_id`：所属顶层执行的 `chat_id`；顶层记录等于自身的 `chat_id`。
- `round`：顶层记录占用新的会话轮次；被委派记录沿用顶层记录的轮次。

顶层记录同时追加到会话历史；被委派记录不进入会话历史。

**后续对话的上下文**

同一会话中，新一轮对话的模型上下文只由此前各轮顶层执行的输入（用户指令）与输出（顶层执行者的最终回答）组成。被委派执行的 `task`、正文、步骤与工具结果都不进入后续上下文，无论它位于委派树的哪一层。这由两条规则共同保证：上下文只读取顶层已完成记录；顶层记录的 `result` 只含根节点的正文。

**查询**

- 一次用户请求的整棵委派树：`WHERE session_id = ? AND root_chat_id = ?`，按 `started_at ASC, chat_id ASC`。
- 整棵树的 token 合计：对同一条件求和，在 SQL 中完成。
- 普通历史、最近详情、搜索的"顶层已完成记录"条件为 `status = 'completed' AND parent_chat_id = ''`。
- `GET /chat/{sid}/{cid}` 按 `(session_id, chat_id)` 读取任意一条记录。

流式响应末尾的 usage chunk 是整棵树的 token 合计，取自执行树。执行出错或被取消时，只要已经消耗 token 同样下发，位于 error 事件（如有）之后、`[DONE]` 之前。

**数据库**

`memory_chats` 以 `(session_id, chat_id)` 为联合主键。表中含 `root_chat_id VARCHAR(128) NOT NULL DEFAULT ''` 列，三种方言一致，并在 `(session_id, root_chat_id)` 上建索引 `idx_mc_root`。主键、该列与索引都写在建表语句中，随建表一次建出。

#### 1.4.8 Executor

`Executor.Execute` 对所有顶层请求走同一条路径：

1. 解析执行者：`task.AgentName` 为空或等于 `groot` 时取 `groot`，否则取注册表中的同名条目；不存在时写出 error 事件并落一条 `failed` 记录（`error.code = agent_unavailable`）。这是 Executor 自身对执行者名字的守卫：对话接口在进入 Executor 之前已校验执行者（见 1.4.9），指定未加载 Agent 的对话请求在校验阶段返回 400 `unknown_agent`，到达 Executor 的执行者名字都已命中注册表。
2. 读取运行时配置，创建执行树并登记根节点。
3. 调用 `AgentEntry.Build` 得到 Agent。
4. 运行并消费事件（Engine）。
5. 写入根节点终态，落库整棵执行树。会话历史由顶层记录派生，不另行写入。

Engine 负责运行 eino Agent、消费事件、把事件写给调用方并记入执行树。它不读取任何 Agent 的定义文件，也不决定挂载哪些工具。

#### 1.4.9 API

| 接口 | 行为 |
|------|------|
| `POST /chat/completions` | `agent_name` 省略或为 `groot` 时由 `groot` 执行；其他值必须命中注册表，否则 400 `unknown_agent` |
| `GET /web/agents` | 列出注册表中的全部 Agent，`groot` 在首位，其余按名称排序；每项含 `name`、`description`、`skills`、`agents`（解析后的可委派名单）。`groot` 未写 `description` 时返回固定文案"默认 Agent" |
| `GET /web/tools`、`GET /web/skills` | `X-Agent-Name` 省略时取 `groot`；数据来自注册表中对应条目。该 Agent 有可委派对象时 `/web/tools` 输出含 `call_agent` 的 `_builtin` 分组 |
| `GET /chat/{sid}/{cid}/executions` | `cid` 为顶层记录的 `chat_id`。返回该请求的整棵委派树：`executions`（会话 `sid` 内 `root_chat_id = cid` 的全部记录，按 `started_at ASC, chat_id ASC`，字段与单条记录详情相同）与 `usage`（整棵树的 token 合计，SQL 求和）。归属校验与 `GET /chat/{sid}/{cid}` 相同；`cid` 不存在或不是顶层记录返回 404。`root_chat_id` 为空的顶层记录（补列之前写入）返回只含它自身的 `executions`，`usage` 取该记录的 token 用量。本接口只提供数据，Web 界面不使用 |
| `GET /web/agents/:name/definition` | 名称命中注册表后读取 `agents/{name}/agent.md`，`file` 字段恒为 `agent.md` |

#### 1.4.10 `groot init`

`groot init` 创建：

- `{GROOT_HOME}/agents/groot/`，含空的 `agent.md`、`mcp/`、`skills/`；
- `{GROOT_HOME}/logs/`；
- `bootstrap.yaml`。

已存在的条目跳过，不覆盖。"下一步"提示指向 `agents/groot/agent.md`，说明它是默认 Agent 的系统提示词，并说明新增 Agent 的方式是在 `agents/` 下建目录。`groot plugins init` 的提示文案使用同样的目录名。

#### 1.4.11 Web 工作台

文件面板的保护规则：

| 路径 | 删除 | 改名 |
|------|------|------|
| `agents/`（及其他一级目录） | 禁止 | 禁止 |
| `agents/groot/` | 禁止 | 禁止 |
| `agents/groot/agent.md` | 禁止 | 禁止 |
| `agents/{name}/mcp/`、`agents/{name}/skills/` | 禁止 | 禁止 |
| `agents/{name}/`（非 groot） | 允许，整体递归删除 | 允许 |
| `agents/{name}/agent.md`（非 groot） | 允许 | 禁止 |

`agents/groot/agent.md` 的内容可以编辑。后端 `webfiles` 与前端文件树使用同一套规则。

删除一个非 `groot` 的 Agent 是对 `agents/{name}/` 的整体递归删除，连同其 `agent.md`、`mcp/`、`skills/` 及其中全部内容。这是文件面板中唯一的递归删除，只对 `agents/` 下的一级目录开放，且该目录必须是真实目录、真实位置就是 `agents/{name}`（`agents` 或其上级经符号链接到达时不递归删除）；其余目录只能在为空时删除。前端在执行前弹出二次确认，写明 Agent 名与"将删除其全部 skill 与 MCP 配置，且不可恢复"。删除与改名都在重启后生效（见 1.4.3）：重启前该 Agent 仍按启动时加载的定义可用，其 MCP 连接在重启时释放；改名后的 Agent 在重启后以新名字加载。在面板中编辑 `agent.md` 同样在重启后生效。面板在这些操作上写明"重启服务后生效"：保存任一 Agent 的 `agent.md` 或 `mcp/` 下 MCP 配置文件（`.json`）的成功提示、删除 Agent 的二次确认（并说明重启前该 Agent 仍可使用）、Agent 目录改名成功后的提示，以及创建向导创建 Agent 或 MCP 配置成功后的提示；创建 skill 没有该提示，skill 在下一次请求即可用。

新建向导（Scaffold）：

- `kind=agent`：创建 `agents/{name}/`，含 `agent.md` 模板、`mcp/`、`skills/`。名称为 `groot` 或超过 31 字符返回 `ErrInvalid`。
- `kind=skill|mcp`：`agent` 参数省略时取 `groot`，资源创建到 `agents/{agent}/skills/{name}/` 或 `agents/{agent}/mcp/{name}.json`；指定的 Agent 目录不存在返回 `ErrNotFound`。
- 向导中的 Agent 下拉列表来自 `agents/` 的一级目录，默认选中 `groot`。

对话面板的 Agent 选择、`agent_name` 徽章与委派步骤的渲染按 1.4.7 的事件约定工作。

对话面板的模型下拉框首项为"跟随 Agent"，是默认选中项，其后是可用的对话模型列表。选中"跟随 Agent"时请求不带 `model`，模型由 1.4.4 的优先级决定（执行者 `agent.md` 的 `model`，其次系统默认模型）；选中具体模型时请求带该模型名，作为请求显式指定的模型。已选的具体模型不在对话模型列表中时（被禁用或改为语音模型），回到"跟随 Agent"。

#### 1.4.12 文件同步

- 同步白名单根为 `agents`。
- skill 以目录为同步单位：`agents/{agent}/skills/{skill}/` 下的单个文件不可单独操作。
- "拉取后需要重启"的判定对所有 Agent 使用同一条规则，按资源类型区分，与实际加载行为一致：`agents/{name}/skills/` 下的变更不需要重启；`agents/{name}/agent.md` 的任何变更、`agents/{name}/mcp/` 的变更、Agent 目录的新增与删除需要重启。

#### 1.4.13 设置项

委派相关设置位于 `subagent` 分组：

| 键 | 含义 | 默认 |
|----|------|------|
| `max_concurrency` | 同时运行的被委派执行数上限 | 5 |
| `exec_timeout` | 单次委派的执行超时 | 5m |
| `max_task_length` | `task` 最大字符数 | 16000 |
| `max_result_length` | 委派结果截断长度（字符） | 8000 |
| `max_depth` | 委派层数上限（1..10） | 3 |

### 1.5 留给实现者

- Go 标识符与文件的具体命名（建议 `AgentRegistry`、`AgentEntry`、`agent_registry.go`、`agent_md.go`），遵循命名一致性规范。
- 执行树的数据结构与锁粒度。
- 并发名额句柄的具体实现。
- `RuntimeState` 中"正在运行的被委派 Agent"列表在同名并行时的增删细节。
- 文件同步"需要重启"规则的具体路径表达式。
- 单元测试的组织；测试用例点更新到 `tests/TEST_CASES.md`，用户手册更新到根目录 `README.md`。

## 二、迭代说明

### 2.1 与上一版差异

- **移除**：`{GROOT_HOME}/GROOT.md`、根目录 `mcp/`、`skills/`、`subagents/`；`internal/grootmd` 包；Executor 中的 Solo / 编排两个分支；`SubAgentEntry.BuildAgentTool`；`TokenAccumulators` 按"主 chatID + Agent 名"的轮次登记（`RegisterChild`、`ChildFor`、`PopChild`、`PopRound`）；Engine 对定义文件的读取；`call_agent` 中的 `saveChildChatRecord`；会话规则注入的残留代码（`memory.Manager.GetSessionMdContent`、内容为空的 `session_rules.md` 及其嵌入变量，系统提示词中对应的拼接段）。
- **新增**：`agents/` 统一目录；`agent.md` 的 `agents` 字段；多层委派；调用链去重与 `subagent.max_depth`；执行树；`memory_chats.root_chat_id`；委派步骤的错误码；`GET /web/agents` 响应的 `agents` 字段；并发名额在嵌套委派时的让出与重取。
- **调整**：
  - `groot` 由"`GROOT.md` + 根目录资源"改为 `agents/groot/` 下的一份普通定义。
  - `SubAgentRegistry` 调整为包含 `groot` 的 `AgentRegistry`；main.go 不再单独构建主 Agent 的 MCP Manager 与 skill 中间件。
  - `call_agent` 由仅主 Agent 持有，调整为任何有可委派对象的 Agent 持有；可委派名单由"注册表全部"调整为按发起方计算。
  - 被委派 Agent 的系统提示词由仅 `agent.md` 正文，调整为与顶层相同的拼接规则（挂载 `call_agent` 时追加委派说明）。
  - 被委派执行的记录由 `call_agent` 在返回时写入，调整为顶层执行结束后与整棵树一起写入。
  - 模型优先级：顶层执行调整为"请求显式指定 > `agent.md` 的 `model` > 默认模型"（此前直接对话某个 Agent 时 `agent.md` 的 `model` 覆盖请求指定的模型；`groot` 没有定义级模型）。被委派执行保持"`agent.md` 的 `model` > 发起方的模型"。对话接口不再在入口把未指定的模型解析成默认模型后下传，改为下传空值。
  - 未命中注册表时的错误码由 `subagent_unavailable` 调整为 `agent_unavailable`；`call_agent` 的拒绝文案由"未知的子 Agent"调整为 1.4.5 的格式。
  - `groot init`、Web 文件面板、Scaffold、文件同步白名单中的路径随目录布局调整。
  - `groot` 的定义由每次请求读盘（`GROOT.md`）调整为启动时加载，与其他 Agent 一致；所有 Agent 的 `agent.md` 修改后重启生效，只有 `skills/` 在运行期间生效。
  - Web 文件面板对非 `groot` 的 Agent 目录由"仅空目录可删"（实际无法删除）调整为整体递归删除。
  - 顶层记录的 `result` 与非流式响应的 `content` 由"混入被委派 Agent 的正文"调整为只含顶层执行者的输出。
  - 被委派执行的流式事件新增 `chat_id`、`parent_chat_id`；新增 `GET /chat/{sid}/{cid}/executions`。
  - Web 对话面板的模型下拉框新增"跟随 Agent"选项并设为默认；此前未选择时自动回落到默认模型并始终随请求发送模型名。
- **实施后订正**（按实现核对设计文字，并记录实施中确定的规则）：
  - `groot` 的区别由四点订正为五点：内置定时任务工具与健康检查接口只覆盖 `groot`，沿用上一版的行为。
  - `agents` 写了键但值留空按不委派处理。
  - Agent 列表、工具、skill 接口的路径为 `/web/agents`、`/web/tools`、`/web/skills`。
  - 对话请求指定的执行者不存在时在校验阶段返回 400 `unknown_agent`；`agent_unavailable` 是 Executor 自身对注册表中没有的执行者名字的守卫，对话接口的请求不会到达这一步。
  - 执行出错或被取消且已消耗 token 时也下发 usage chunk。
  - 递归删除要求 Agent 目录是真实目录且真实位置为 `agents/{name}`。
  - `agent.md` 的任何变更（新增、修改、删除）都提示需要重启。
  - Web 对话面板的委派步骤为扁平列表，按 `chat_id` 归属并标注 Agent 名。
  - `agent.md` 启动时加载一次，运行期间不重读；面板中删除、改名 Agent 与编辑 `agent.md` 在重启后生效。
  - `root_chat_id` 为空的顶层记录查询执行树时返回它自身。
  - Executor 不单独追加会话历史，历史由顶层记录派生。
- **行为变化提示**：未写 `agents` 字段的 Agent 默认可委派给所有其他 Agent。需要保持"纯执行者"行为的 Agent 应写 `agents: []`。
- **数据**：开发阶段不迁移用户文件；按新布局重新执行 `groot init` 并手工搬移已有定义。数据库的 `root_chat_id` 列与索引由建表语句建出，带旧结构的开发库删除后重启重建。

### 2.2 2026-12-04 chat_id 统一格式与会话内主键

详见 [chat_id 统一格式与会话内主键设计文档](2026-12-04-chat-id-unification-design.md)。

- **调整**：被委派执行的 `chat_id` 由 `memory.GenerateChildChatID(parentChatID, agentName)` 生成的 `{发起方 chat_id}_{HHMMSSmmm}_{random4}_{agent_name}` 调整为与顶层执行相同的统一格式 `{YYYYMMDDHHMMSSmmm}_{后缀}`，由 `memory.GenerateChatID()` 生成，不再包含发起方 ID 与 Agent 名。
- **移除**：`memory.GenerateChildChatID`，以及父 ID 过长时的 17 字符紧凑前缀。
- **调整**：`memory_chats` 的主键由 `chat_id` 单列调整为 `(session_id, chat_id)`；索引 `idx_mc_root` 由 `(root_chat_id)` 调整为 `(session_id, root_chat_id)`。
- **调整**：委派树与 token 合计的查询条件由 `root_chat_id = ?` 调整为 `session_id = ? AND root_chat_id = ?`；按 `chat_id` 读取单条记录的查询同样带 `session_id` 条件。
- **数据**：主键变化不提供升级路径，带旧结构的开发库删除后重启重建。

## 三、方案选择

### 3.1 委派范围的表达

| 方案 | 做法 | 取舍 |
|------|------|------|
| 显式声明 | 只有写了 `agents` 的 Agent 能委派 | 关系可读可审计；每新增一个 Agent 都要改调用方定义 |
| 全部互通 | 不需要声明 | 零配置；提示词膨胀，循环只能靠运行时拦截 |
| **省略即全部，可收窄（采用）** | 省略为全部，列表为指定，空列表为不委派 | `groot` 无需特例即可调用所有 Agent；纯执行者需要显式写 `agents: []` |

### 3.2 groot 定义的位置

| 方案 | 做法 | 取舍 |
|------|------|------|
| 原地不动 | `GROOT.md` 支持同样的 frontmatter，加载器把根目录映射为 groot 的目录 | 不动用户文件；磁盘布局仍有一处特例 |
| **搬进统一目录（采用）** | `agents/groot/agent.md` | 磁盘结构完全一致；`init`、Web、同步、README 的路径都要改。开发阶段无需迁移，代价可接受 |

### 3.3 执行机制

| 方案 | 做法 | 取舍 |
|------|------|------|
| 自建递归执行 | 写一个"运行 Agent"函数，委派时递归调用，自行逐层转发事件 | 归属最直接；重复实现 eino AgentTool 已有的事件透传与取消传播 |
| 采用 eino `prebuilt/deep` | 用 DeepAgent 及其 `task` 工具 | 子 Agent 名单在创建时固定为一棵树，无法表达互相可调；名称错误直接返回 error 终止本轮；没有超时、并发、长度限制与审计；模型在创建时固定；附带不需要的内置提示词与通用子 Agent |
| **统一装配 + eino AgentTool 嵌套（采用）** | 一个装配函数产出 eino Agent；委派继续使用 `adk.NewAgentTool` 与 `EmitInternalEvents`；`call_agent` 保留并扩展保护；归属按执行 ID | 复用框架的嵌套、事件透传与取消传播；自有代码集中在装配、保护与审计。依赖 1.4.7 所述前提，实施首步验证 |

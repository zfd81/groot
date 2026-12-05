# Groot AI Agent 设计文档

**版本:** 1.0.0
**日期:** 2026-04-18

---

## 一、概述

### 1.1 项目定位

Groot 是面向业务系统的 AI Agent 服务。通过 REST API 接入，让你的系统立刻拥有智能任务执行能力——理解指令、调用工具、自主完成任务。

**核心特性：**
- 自然语言交互：接收指令 + 附件，无需编写代码逻辑
- 智能决策执行：自动判断意图，自主选择调用 Skills 或 MCP 工具完成任务
- 流式进度反馈：通过 SSE 实时推送 thinking / tool_calls / tool_result / message 事件
- 多 Agent 协作：所有 Agent 使用同一种定义，任何 Agent 都可以通过 `call_agent` 工具把任务委派给其他 Agent
- 热插拔扩展：Skills 支持动态添加，无需重启服务

### 1.2 技术栈

| 组件 | 技术选型 |
|------|---------|
| HTTP 框架 | Hertz（字节开源） |
| Agent 框架 | eino / eino-ext（字节开源） |
| LLM 调用 | OpenAI 兼容协议（eino-ext openai） |
| 持久化存储 | 数据库（SQLite / MySQL / PostgreSQL） |
| 运行时状态 | 内存管理（sync.Map） |
| 配置格式 | YAML |
| 日志格式 | JSON 结构化（zap） |

### 1.3 LLM 配置

支持多模型配置，通过 `default_model` 指定默认使用的模型。

**配置示例：**

```yaml
llm:
  default_model: gpt-4o           # 默认模型
  models:
    gpt-4o:                      # 模型名称（自定义）
      base_url: https://api.openai.com/v1
      api_key: ${OPENAI_API_KEY}
      model: gpt-4o              # 实际模型名称
      max_completion_tokens: 4096
      temperature: 0.7
    claude-3.5:
      base_url: https://api.anthropic.com/v1
      api_key: ${ANTHROPIC_API_KEY}
      model: claude-3-5-sonnet-20241022
      max_completion_tokens: 4096
      temperature: 0.7
```

**字段说明：**

| 字段 | 说明 |
|------|------|
| `default_model` | 默认模型名称，对应 models 中的某个 key |
| `base_url` | LLM API 地址（OpenAI 兼容协议） |
| `api_key` | API 密钥，支持环境变量引用 `${VAR_NAME}` |
| `model` | 实际调用时的模型名称 |
| `max_completion_tokens` | 最大输出 Token 数，默认 4096 |
| `temperature` | 输出随机性（0.0~2.0），默认 0.7 |
| `top_p` | 核采样系数（0.0~1.0），默认 1.0 |
| `frequency_penalty` | 频率惩罚（-2.0~2.0），默认 0.0 |
| `presence_penalty` | 存在惩罚（-2.0~2.0），默认 0.0 |
| `seed` | 随机种子，0 表示不设置 |
| `stop` | 停止序列列表，默认空 |
| `thinking` | 深度思考模式（Qwen/DeepSeek 等），默认 false |

**模型切换：**

每次 `POST /chat/completions` 请求可以通过请求体 `model` 字段显式指定模型；省略时由 Agent 装配按「执行者 `agent.md` 的 `model` > 系统默认模型」解析。修改默认模型需要重启服务才能生效。

---

## 二、架构设计

### 2.1 三层架构图

```
┌───────────────────────────────────────────────────────────────────────────┐
│                           Access Layer（接入层）                           │
├───────────────────────────────────────────────────────────────────────────┤
│                                                                           │
│  ┌─────────────────────────────────┐  ┌─────────────────────────────────┐ │
│  │         REST API (Hertz)        │  │      Security & Control         │ │
│  ├─────────────────────────────────┤  ├─────────────────────────────────┤ │
│  │  POST   /chat/completions       │  │  Auth Middleware (API Key)      │ │
│  │  GET    /chat/status/{sid}      │  │  Rate Limit Middleware          │ │
│  │  GET    /chat/{sid}             │  │  SSE Stream Handler             │ │
│  │  GET    /chat/{sid}/{cid}       │  │  Attachment Validator           │ │
│  │  GET    /sess/{sid}             │  │                                 │ │
│  │  GET    /sess/history           │  │                                 │ │
│  │  GET    /web/agents             │  │                                 │ │
│  │  GET    /web/skills             │  │                                 │ │
│  │  GET    /web/tools              │  │                                 │ │
│  │  GET    /models                 │  │                                 │ │
│  │  GET    /web/health             │  │                                 │ │
│  │                                 │  │                                 │ │
│  └─────────────────────────────────┘  └─────────────────────────────────┘ │
│                                                                           │
└───────────────────────────────────────────────────────────────────────────┘
                                    │
                                    ▼
┌───────────────────────────────────────────────────────────────────────────┐
│                        Intelligence Layer（智能层）                        │
├───────────────────────────────────────────────────────────────────────────┤
│                                                                           │
│  ┌─────────────────────────────────────────────────────────────────────┐  │
│  │                      ReAct Agent Engine（eino ChatModelAgent）      │  │
│  ├─────────────────────────────────────────────────────────────────────┤  │
│  │                                                                     │  │
│  │   ┌────────────┐      ┌────────────┐      ┌────────────┐            │  │
│  │   │  Reasoning │ ───▶ │   Acting   │ ───▶ │ Observation│ ───┐       │  │
│  │   │            │      │            │      │            │    │       │  │
│  │   │  LLM调用   │      │  Skill调用 │      │  结果处理  │    │       │  │
│  │   │  上下文    │      │  MCP工具   │      │  状态更新  │    │       │  │
│  │   │  决策判断  │      │  call_agent│      │  终止检查  │ ◀──┘       │  │
│  │   └────────────┘      └────────────┘      └────────────┘            │  │
│  │                                                                     │  │
│  └─────────────────────────────────────────────────────────────────────┘  │
│                          │              │              │                  │
│                          ▼              ▼              ▼                  │
│  ┌───────────────────────┐┌───────────────────────┐┌───────────────────┐ │
│  │        Skills         ││          MCP          ││       Memory      │ │
│  ├───────────────────────┤├───────────────────────┤├───────────────────┤ │
│  │  目录扫描             ││  MCP 配置加载         ││  Session 元数据   │ │
│  │  描述注入到 prompt    ││  工具自动发现         ││  ChatRecord 持久化│ │
│  │  按需加载完整指令     ││  stdio/sse/http       ││  历史按需聚合     │ │
│  │  热插拔               ││                       ││  RuntimeState     │ │
│  │  einoskill middleware ││                       ││  会话定时清理     │ │
│  └───────────────────────┘└───────────────────────┘└───────────────────┘ │
│                                                                           │
│  ┌───────────────────────┐                                               │
│  │      Sub-Agents       │                                               │
│  ├───────────────────────┤                                               │
│  │  agent.md 注册表      │                                               │
│  │  call_agent 工具      │                                               │
│  │  独立 MCP / Skills    │                                               │
│  │  semaphore 并发控制   │                                               │
│  └───────────────────────┘                                               │
│                                                                           │
└───────────────────────────────────────────────────────────────────────────┘
                                    │
                                    ▼
┌───────────────────────────────────────────────────────────────────────────┐
│                           System Layer（系统层）                           │
├───────────────────────────────────────────────────────────────────────────┤
│                                                                           │
│  ┌──────────────┐ ┌──────────────┐ ┌──────────────┐ ┌──────────────────┐ │
│  │    Config    │ │    Logger    │ │   Cluster    │ │   DB / Repo      │ │
│  ├──────────────┤ ├──────────────┤ ├──────────────┤ ├──────────────────┤ │
│  │  YAML 加载   │ │  zap JSON    │ │  成员注册    │ │  sqlx 抽象       │ │
│  │  环境变量    │ │  按日期滚动  │ │  Leader 选举 │ │  SQLite/MySQL/PG │ │
│  │  参数校验    │ │  按天保留    │ │  心跳        │ │  Repo 工厂       │ │
│  │  默认值      │ │              │ │              │ │                  │ │
│  └──────────────┘ └──────────────┘ └──────────────┘ └──────────────────┘ │
│                                                                           │
└───────────────────────────────────────────────────────────────────────────┘
```

### 2.2 模块职责总览

**Access Layer（接入层）**

| 组件 | 职责 |
|------|------|
| REST API (Hertz) | HTTP 接口暴露、请求解析、SSE 流式响应、响应封装 |
| Auth Middleware | API Key 验证（`X-API-Key` header）、按 key 粒度的权限范围控制 |
| Rate Limit Middleware | 全局 / 按 key 的 QPS + 并发限流 |
| SSE Stream Handler | 流式响应，按事件类型推送 thinking / message / tool_calls / tool_result / finish / error / [DONE] |
| Attachment Validator | 上传校验（数量 / 单大小 / 总大小 / 类型白名单），不持久化 |

**Intelligence Layer（智能层）**

| 组件 | 职责 |
|------|------|
| Agent Engine（[engine.go](internal/agent/engine.go)） | 基于 eino `ChatModelAgent` + `Runner` 的 ReAct 执行；构造 system instruction、消息列表、工具集；事件循环转发 SSE；token / step 累积 |
| Executor（[executor.go](internal/agent/executor.go)） | 解析执行者、读取运行时配置，委托 `AgentEntry.Build` 装配 Agent，运行事件循环并把整棵执行树落库 |
| Agent Registry（[agent_registry.go](internal/agent/agent_registry.go)） | 启动时扫描 `agents/{name}/agent.md`，加载全部 Agent（含 `groot`）的定义与各自独立的 MCP / Skills，提供可委派名单与委派并发控制 |
| Skills | 通过 eino `einoskill` 中间件挂载：扫描 `{GROOT_HOME}/agents/{name}/skills/`，向该 Agent 的 system prompt 注入 skill 摘要表，按需通过工具加载完整指令 |
| MCP（[internal/mcp/](internal/mcp)） | 加载 `{GROOT_HOME}/agents/{name}/mcp/*.json` 配置，自动 `tools/list` 发现，向该 Agent 注册 BaseTool 列表 |
| Memory（[internal/memory/](internal/memory)） | Session 元数据与执行记录持久化（`memory_sessions` / `memory_chats`），按需聚合历史消息；一次顶层请求的整棵委派树在同一事务内写入 |
| Runtime State（[runtime_state.go](internal/agent/runtime_state.go)） | 活跃对话注册 / 并发互斥（`sync.Map`）、被委派执行运行状态快照 |

**System Layer（系统层）**

| 组件 | 职责 |
|------|------|
| Config（[internal/config/](internal/config)） | YAML 解析、环境变量展开、参数范围校验、默认值生成 |
| Logger（[internal/logger/](internal/logger)） | zap JSON 结构化日志、按日期文件名滚动、`max_age` 天数清理 |
| Cluster（[internal/cluster/](internal/cluster)） | 节点注册 / 心跳 / Leader 选举，Leader 启停内置调度作业（集群消息清理） |
| DB / Repo（[internal/db/](internal/db) / [internal/repo/](internal/repo)） | sqlx 抽象、SQLite/MySQL/PG 三方言、Repo 工厂统一注入 |

### 2.3 依赖关系说明

**层间依赖：**
- Access Layer → Intelligence Layer：API 请求转发给 Executor 执行
- Intelligence Layer → System Layer：读取配置、写入日志、读写数据库

**智能层内部依赖：**
- Executor → Engine：构造 EngineConfig 并调用 `Engine.Run`；Agent 的装配由 `AgentEntry.Build` 完成
- AgentEntry.Build → MCP Manager / Skill 中间件：装配该 Agent 的工具与 skill
- Engine → einoskill middleware：通过 `agentConfig.Handlers` 挂载 skill 处理
- Executor → Memory：写入 `ChatRecord` 与历史 Message
- Executor → RuntimeState：注册活跃对话、被委派执行状态记账

**工具注册机制：**

**Skills 注册给 Agent：**
- 每个 Agent 启动时由 `einoskill.NewBackendFromFilesystem` 扫描 `{GROOT_HOME}/agents/{name}/skills/{skill}/SKILL.md`
- `einoskill.NewMiddleware` 通过 `CustomSystemPrompt` 把 skill 名称 + 描述拼成"可用 Skill"摘要表注入 system prompt
- 用户请求触发匹配时，LLM 通过框架自带的 skill 工具按需加载完整指令（progressive disclosure）

**MCP 工具注册给 Agent：**
- 每个 Agent 启动时 `mcp.Manager.LoadAll` 扫描 `{GROOT_HOME}/agents/{name}/mcp/*.json`，连接 MCP Server
- 自动调用 `tools/list` 发现工具，缓存为 `tool.BaseTool` 列表
- `AgentEntry.Build` 把该 Agent 的 MCP 工具、skill 中间件与（满足条件时的）`call_agent` 一起装入 eino Agent

**Agent 工具列表示例：**

| 工具类型 | 名称 | 描述 |
|---------|------|------|
| 内置 | call_agent | 把任务委派给本次可委派名单中的 Agent（任何持有该工具的 Agent 都可发起） |
| Skill | （由 `einoskill` 工具加载，工具名 = skill 名） | 由 SKILL.md 定义；摘要进 system prompt，正文按需通过 skill 工具加载 |
| MCP | 由 MCP Server `tools/list` 自动发现 | 名称、描述、参数定义来自 MCP Server |

### 2.4 目录结构

默认工作目录：`~/.groot`，可通过环境变量 `GROOT_HOME` 更改。

```
{GROOT_HOME}/
├── bootstrap.yaml                 # 启动配置（服务端口、日志、数据库连接等）
├── agents/                        # 全部 Agent 的定义与资源
│   ├── groot/                     # 默认 Agent
│   │   ├── agent.md               # 定义文件（frontmatter + 系统提示词）
│   │   ├── mcp/                   # 该 Agent 的 MCP 配置
│   │   └── skills/                # 该 Agent 的 Skills
│   └── {agent-name}/              # 其他 Agent，目录名即 Agent 名
│       ├── agent.md
│       ├── mcp/
│       └── skills/
├── {logDir}/                      # 日志目录（可配置位置，默认 logs）
│   └── groot-{date}.log           # 日志文件
└── groot.db                       # SQLite 模式下的本地数据库
```

**目录说明：**
- `agents/` 目录固定在 `{GROOT_HOME}` 下，其下一级目录名即 Agent 名；每个 Agent 的 `mcp/` 与 `skills/` 固定在自己的目录内
- 运行时数据（cluster 成员注册 / memory 会话与对话）落到数据库后端：
  - SQLite 模式（默认）：`~/.groot/groot.db`
  - MySQL/PG 模式：远端数据库的 `cluster_members` / `memory_sessions` / `memory_chats` 三张表
  详见 [数据库后端设计](2026-06-10-database-backend-design.md)
- 集群共享配置（`agents/`）：本地 HOME 是运行时读取入口；MySQL/PG 模式下通过 Web 工作空间面板的同步功能同步到 `shared_resources` 表，详见 [sync 模块设计](2026-06-08-sync-design.md)
- `logs` 目录可通过 `logging.file.directory` 配置，支持相对/绝对路径，永远落本地磁盘（不参与同步）
- `bootstrap.yaml` 是节点本地配置（含数据库连接凭据），不参与集群同步；详见 [启动配置设计](2026-09-27-bootstrap-config-design.md)

---

## 三、Access Layer（接入层）

### 3.1 API 设计

> API 端点定义（请求/响应格式、SSE 事件协议、ID 生成规则等）已抽取至 [API 设计文档](2026-05-16-api-design.md)。

**完整处理流程：**

```
请求到达 → 请求校验 → 会话处理 → 注册活跃状态 → 返回响应 Header → 异步执行 →
│
├─ 1. 请求校验
│   ├─ 解析 JSON 请求体
│   ├─ 校验 instruction 非空
│   ├─ 提取请求体 model，校验模型名是否在 LLM 配置中
│   ├─ 提取 X-User-ID header
│   ├─ 解析 agent_name（请求体字段；省略或为 "groot" 时由 groot 执行，其他值必须命中 Agent 注册表）
│   ├─ 附件校验（attachment.Handler.Validate）：数量、单/总大小、扩展名白名单
│   └─ 任一校验失败 → 返回 400 + 对应 status code，终止
│
├─ 2. 并发预检
│   ├─ 提取 X-Session-ID
│   └─ sessionID 非空 AND RuntimeState.IsRunning(sid) → 返回 409 chat_limit_exceeded
│
├─ 3. 会话处理
│   ├─ sid 为空 OR memory.ExistsSession(sid) = false（新建会话）
│   │   ├─ sessionID = memory.GenerateSessionID()（格式 {YYYYMMDDHHMMSSmmm}_{random4}）
│   │   ├─ isNew = true、round = 1、historyMessages = []
│   │   └─ 标记需要后续创建 session
│   │
│   └─ sid 有值 AND memory.ExistsSession(sid) = true（继续会话）
│       ├─ isNew = false
│       ├─ round = memory.GetRoundCount(sid) + 1
│       └─ historyMessages = memory.GetContextMessages(sid, history_window)
│
├─ 4. 生成 chatID + 注册活跃状态
│   ├─ chatID = memory.GenerateChatID()（格式 {YYYYMMDDHHMMSSmmm}_{后缀}，固定 22 个字符）
│   ├─ RuntimeState.Register(sessionID, chatID)（LoadOrStore 原子操作）
│   │   └─ 已存在 → 返回 409 chat_limit_exceeded
│   └─ 若是新会话则 memory.CreateSession(sessionID, userID)
│
├─ 5. 附件处理
│   ├─ 遍历 req.Attachments：image/audio/video/file
│   ├─ 对每个附件 base64 解码原文（file 类型保留 DecodedContent，其余只保留 Base64Data）
│   ├─ 校验失败（缺 content / 解码失败 / 非法 type）→ 400 错误，终止
│   └─ 转为 []agent.MultimodalContent，写入 Task.MultiModalContents
│
├─ 6. 构建 Task 对象
│   └─ ID, Instruction, Prompt, StartTime, Round, HistoryMessages, ModelName, AgentName,
│      MultiModalContents, Status=running, Steps=[]
│
├─ 7. 设置 SSE 响应头并启动流式响应
│   ├─ X-Session-ID / X-Chat-ID
│   ├─ Content-Type: text/event-stream
│   ├─ Cache-Control: no-cache
│   ├─ Connection: keep-alive
│   └─ rc.SetBodyStream(io.PipeReader, -1) + Response.ImmediateHeaderFlush
│
├─ 8. 异步 goroutine 执行 Agent
│   ├─ 启动协程 → defer 注销 RuntimeState、关闭 pipe
│   ├─ recover panic → 写 [DONE]
│   └─ Executor.Execute(ctx, sessionID, task, sseWriter)
│
└─ 9. Executor 内部执行（详见 4.1 Engine 流程）
    ├─ 解析执行者，读取运行时配置，调用 AgentEntry.Build 装配 Agent
    ├─ 构造 Engine 并调用 Engine.Run（事件循环转发 SSE）
    ├─ 结束执行树，汇总每个节点的 status / result / steps / tokens / model
    ├─ memory.SaveChatTree（事务内写整棵树 + 更新 memory_sessions.round）
    └─ 关闭 pipe → SSE 连接结束
```

> Engine 事件循环（[engine.go](internal/agent/engine.go) `Run`）的处理：每个 `adk.AgentEvent` 按 `Role` 分流——`Assistant` 流式分支拆分 `ReasoningContent` / `Content` / `ToolCalls` / `FinishReason` 与 token Usage 多路 chunk，`Tool` 分支按 `ToolCallID` 翻 step 状态，结束时写 `[DONE]`。

**会话处理逻辑总结：**

| 条件 | sid | 会话存在 | 处理方式 | isNew | round | historyMessages |
|------|-----|---------|---------|-------|-------|-----------------|
| 新会话 | 空 | - | 生成新 sid 并创建 | true | 1 | [] |
| 会话不存在 | 有值 | false | 生成新 sid 并创建 | true | 1 | [] |
| 继续会话 | 有值 | true | 使用传入 sid，检查并发 | false | count+1 | `GetContextMessages(sid, history_window)` |

### 附件到 LLM 的透传方式

附件在服务端不落盘：完成 `attachment.Handler.Validate` 校验后，ChatHandler 把每个附件 base64 解码并构造成 `agent.MultimodalContent`，仅在请求生命周期内驻留。

因 eino 框架不支持 `file_url` 类型的消息部分，不同附件类型采用不同的透传方式：

#### image / audio / video — Base64 data URL 透传

对于图片、音频、视频附件，通过 OpenAI 的 `UserInputMultiContent` 消息格式，以 Base64 data URL 方式直接发送给 LLM：

```
用户指令 + 附件 → buildUserMessage()
  ├─ image  → ChatMessagePartTypeImageURL  → data:image/png;base64,{data}
  ├─ audio  → ChatMessagePartTypeAudioURL  → data:audio/wav;base64,{data}
  └─ video  → ChatMessagePartTypeVideoURL  → data:video/mp4;base64,{data}
```

LLM 直接解析 data URL 获取二进制内容。此方式依赖 LLM 模型本身支持多模态输入（如 Qwen3.5、GPT-4o 等视觉/音频模型）。

#### file — 解码后拼入指令

对于文件附件，eino 不支持 `file_url` 类型（会报 `unsupported chat message part type: file_url`），因此采用服务端解码后拼入 instruction 的方式：

```
用户指令 + 附件 → buildUserMessage()
  ├─ Base64 解码 → 原文（string）
  └─ 拼接为："{原指令}\n\n{文件名} 的文件内容如下：\n{原文}"
```

发送给 LLM 的消息示例：

```
帮我看看文件内容是什么

数据文件.txt 的文件内容如下：
Hello from test file
Line 2: test data
```

LLM 收到的是自然可读的文本，无需自身解码 Base64。

#### 混合附件

当同时存在 image/audio/video 和 file 附件时：

```
buildUserMessage()
  ├─ instruction 文本部分 = 原指令 + file 解码内容
  ├─ image/audio/video → UserInputMultiContent 的 data URL 部分
  └─ 消息类型 → schema.User（UserInputMultiContent）
```

- file 解码内容拼接在 instruction 文本中
- image/audio/video 以 data URL 附带在消息的额外部分

**会话数据存放位置：**

会话元数据与对话历史不再以文件形式存放，而是落到数据库（详见 [Memory 模块设计](2026-05-11-memory-design.md) 与 [数据库后端设计 §1.9.6 / §1.9.7](2026-06-10-database-backend-design.md)）：

| 数据 | 表 / 列 |
|---|---|
| 会话元数据（session_id / round / created_at / updated_at） | `memory_sessions` 行 |
| 一次执行记录（chat_id / parent_chat_id / root_chat_id / agent_name / instruction / result / steps / tokens / status） | `memory_chats` 行；一次顶层请求的整棵委派树每个节点一行 |
| 历史消息按需聚合 | `LoadHistory` 在 `memory_chats` 上实时查询 `status='completed' AND parent_chat_id=''` |

**特点：**

- SQLite 模式（默认）：以上两张表落在 `~/.groot/groot.db`
- MySQL/PG 模式：以上两张表落在远端数据库，多节点实时共享
- 附件不持久化（详见 [附件设计 §1.5](2026-06-05-attachment-and-session-rules-design.md)）；附件内容随 `Task.MultiModalContents` 入参传给 Engine，仅在请求生命周期内驻留

**系统指令构造（`AgentEntry.Build`）：**

`AgentEntry.Build` 按序拼接以下片段，最终作为 ChatModelAgent 的 `Instruction`：

1. **agent.md 正文**：该 Agent 定义文件的正文，空则跳过
2. **prompt（调用方传入）**：仅顶层执行，来自请求的 `system` 消息（`ChatRequest.prompt`）
3. **委派说明**：仅本次挂载 `call_agent` 时追加，列出本次可委派名单

> Skill 摘要表（"## 可用 Skill"）由 `einoskill.NewMiddleware` 的 `CustomSystemPrompt` 在系统提示外补充，由 eino 框架在调用模型前与 Engine 的 instruction 合并；Engine 自身不直接拼接 skill 信息。

**历史消息传递方式：**

继续会话时，通过 `GetContextMessages(sid, history_window)` 获取最近 N 轮历史消息，构建为 schema.Message 格式传递给 Agent：

```
历史构建逻辑：
  1. 调用 GetContextMessages(sid, history_window) 获取最近 N 轮消息
  2. 遍历截断后的 historyMessages
  3. 每轮对话构建两条消息：
     - UserMessage：instruction
     - AssistantMessage：stripThinking(result)
       （strip 掉 <think>...</think> 标签再传给 LLM；数据库中原始内容不变）
  4. 添加当前用户消息
  5. 传递给 Agent 的 messages 数组

**为何 strip thinking：** 部分模型（如 MiniMax）把推理过程以 `<think>...</think>` 标签内嵌在 Content 里而非独立 ReasoningContent 字段。若把 thinking 带入上轮历史上下文，会显著增加 prompt token 消耗（thinking 通常比回答本身更长），且可能干扰模型行为。strip 只影响传给 LLM 的历史，不影响数据库存储和 API 返回。

示例（history_window=2，会话共4轮，仅最近2轮进入上下文）：
  [
    UserMessage("再画个图表"),          ← 第3轮
    AssistantMessage("图表已生成..."),   ← 第3轮
    UserMessage("继续分析"),             ← 当前指令（第4轮）
  ]
```

> **注意：** `GET /sess/{sid}` API 返回全部历史（不受 history_window 影响），只有传递给 LLM 的上下文才进行窗口截断。

**关键节点说明：**

| 步骤 | 说明 | 失败处理 |
|------|------|---------|
| 请求校验 | 验证 messages / model / agent_name / 附件参数合法性 | 返回 400，不创建会话 |
| 会话处理 | 判断新建或继续会话，检查并发 | 返回 409 chat_limit_exceeded（并发冲突） |
| RuntimeState.Register | LoadOrStore 原子注册活跃对话状态 | 已存在 → 返回 409 |
| 附件处理 | base64 解码、构建 MultimodalContent | SSE 推送 error，终止 |
| SSE thinking | 流式输出推理内容（`reasoning_content`） | 上层 SSE 写失败终止 |
| SSE tool_calls | LLM 决定调用工具，含 `tool_calls` 数组 | - |
| SSE tool_result | 工具执行结果（`role=tool`），可带 `error: true` | MCP 错误也通过 tool_result 推送 |
| SSE message | 流式输出最终回答（`content`） | 写失败终止 |
| SSE finish | 当前响应阶段结束，含 `finish_reason` | - |
| SSE [DONE] | 整个对话结束 | - |
| Memory.SaveChatTree | 事务内落库整棵委派树（每个节点一行）并更新 `memory_sessions.round` | 日志记录错误，不影响响应 |
| RuntimeState.Delete | goroutine 收尾时移除活跃状态（`defer`） | - |

> SSE 事件详细定义见 [API 设计文档 - 1.4.7 SSE 响应协议](2026-05-16-api-design.md#147-sse-响应协议)。

---

> API 请求/响应示例及查询端点（`/chat/{sid}`、`/sess/{sid}`、`/web/health`、`/web/skills`、`/web/tools` 等）定义已抽取至 [API 设计文档](2026-05-16-api-design.md)。

### 3.2 Attachment Validator

附件校验器只负责对用户上传的附件做请求级合规校验，不做任何持久化（详见 [internal/attachment/handler.go](internal/attachment/handler.go)）。

#### 3.2.1 附件配置

```yaml
attachment:
  max_size: 50                     # 单个附件最大大小（MB）
  max_total_size: 100              # 附件总大小上限（MB）
  max_count: 10                    # 附件数量上限
  allowed_types: []                # 允许的扩展名列表（空数组 = 允许全部）
```

**配置字段说明：**

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `max_size` | int | 否 | 单个附件最大大小（MB），默认 50 |
| `max_total_size` | int | 否 | 所有附件总大小上限（MB），默认 100 |
| `max_count` | int | 否 | 单次请求附件数量上限，默认 10 |
| `allowed_types` | []string | 否 | 允许的文件扩展名列表（小写、不带点）。空数组表示允许所有类型 |

#### 3.2.2 校验流程

```
收到附件 → 逐个校验 →
│
├─ 1. 数量校验
│     attachments.length > max_count → ErrCodeCountExceeded（400）
│
├─ 2. 必填字段校验
│     name 为空 → ErrCodeMissingName
│     content 为空 → ErrCodeMissingContent
│
├─ 3. 类型校验
│     type 不属于 file/image/audio/video → ErrCodeInvalidType
│     file/image 扩展名不在 allowed_types 中 → ErrCodeTypeNotAllowed（仅 allowed_types 非空时启用）
│
├─ 4. 大小校验（仅 file 类型计入）
│     单个 base64 解码后预估大小（len*3/4） > max_size → ErrCodeSizeExceeded
│     总大小 > max_total_size → ErrCodeTotalSizeExceeded
│
└─ 全部通过 → 进入下一步处理
```

> 校验在 ChatHandler 内调用 `attachment.Handler.Validate`；Validator 不持久化任何字节。Base64 解码与 `MultimodalContent` 构造由 ChatHandler 在校验通过后完成，附件原文仅在请求生命周期内驻留。

#### 3.2.3 处理流程

```
校验通过 → ChatHandler 解码为 agent.MultimodalContent →
│
├─ image / audio / video → 仅保留 Base64Data，等待 Engine.buildUserMessage 拼成 data URL
└─ file → 同时保留 Base64Data 与 DecodedContent，由 Engine 把原文拼入 instruction 文本
```

> 附件不写文件系统：不再有 `memory/{session_id}/attachments/` 目录，也不会在 ChatRecord 里持久化附件正文。如需 LLM 解析结构化内容，由对应 MCP 工具在请求生命周期内直接处理 base64。

> 附件校验错误码、API 认证与鉴权设计（API Key、权限定义）已抽取至 [API 设计文档](2026-05-16-api-design.md)。

---

## 四、Intelligence Layer（智能层）

### 4.1 Agent Engine

Agent Engine（[engine.go](internal/agent/engine.go)）封装 eino `adk.ChatModelAgent`，是 Groot 内 ReAct 执行的核心。

#### 4.1.1 入口与构造

`Engine.Run` 由 `Executor.Execute`（[executor.go](internal/agent/executor.go)）调用。每次执行：

1. Executor 读取本次请求的运行时配置（记忆、ReAct、委派、附件），解析执行者条目
2. `AgentEntry.Build` 按优先级解析模型（顶层：请求 `model` > `agent.md.model` > 系统默认；被委派：`agent.md.model` > 发起方实际模型）
3. 通过 [llm.NewChatModel](internal/llm/chatmodel.go) 创建带 `step_timeout` 的 OpenAI 兼容 ChatModel
4. 装配该 Agent 的工具：自己的 MCP 工具、自己 skills 的中间件；本次可委派名单非空且未达深度上限时追加 `call_agent`
5. 拼接 system prompt：`agent.md` 正文 + 请求 `prompt`（仅顶层）+ 委派说明（仅挂载 `call_agent` 时）
6. `ModelRetryConfig.MaxRetries` 来自 `react.error_retry`，覆盖瞬时网络抖动 / 5xx / 超时
7. 创建 `adk.NewChatModelAgent` + `adk.NewRunner`（开启 streaming）
8. `Engine.buildMessageList` 把历史 + 当前 user message 组装为 `[]adk.Message`
9. `runner.Run` 拿到事件流，进入事件循环

#### 4.1.2 ReAct 执行模式

eino `ChatModelAgent` 内部按 ReAct 模式循环：模型推理（含工具调用决策）→ 工具执行 → 结果反馈 → 再推理。Engine 只是把这个事件流折叠成 SSE 推送：

```
Runner.Run() 返回 AgentEvent 流
│
├─ event.AgentName 是该次执行的 chat_id（装配时写入 eino Agent 的 Name）；事件循环据此把 token、步骤与正文记到执行树的对应节点，写给调用方时再转换为 agent_name
│
├─ event.Err 分支
│   ├─ 含 "mcp" / "command_not_allowed" → 写 tool_result(isError=true)，循环继续
│   ├─ 含 "connection refused" / "dial tcp" / "no such host" / "timeout" → 写 error 并返回致命错误
│   └─ 其他 NodeRunError → 写 error，循环继续
│
├─ msgOutput.Role == schema.Assistant
│   ├─ 流式分支（IsStreaming + MessageStream.Recv 直到 EOF）
│   │   ├─ ReasoningContent 非空 → WriteThinking
│   │   ├─ Content 非空且 ReasoningContent 为空 → WriteMessage（同时累加 finalResult）
│   │   ├─ ToolCalls 非空 → 过滤掉空名+空ID+空参的 streaming artifact 后 WriteToolCalls，记一条 running step
│   │   └─ ResponseMeta：FinishReason 写 finish；Usage 累加 token（每个 chunk 都加，不限于 finish）
│   └─ 非流式分支（msgOutput.Message != nil）：一次性处理上述四类
│
├─ msgOutput.Role == schema.Tool
│   └─ processToolEvent：写 tool_result，按 toolCallID 把对应 step 翻为 completed
│
└─ 循环结束 → WriteDone（[DONE]）
```

事件循环用 `eventCh` + 独立读取 goroutine 处理，让 `ctx.Done()`（SSE 客户端断开 → 父 ctx 取消）能及时打断。

#### 4.1.3 循环终止条件

| 条件 | 触发位置 | SSE 表现 |
|------|---------|---------|
| 模型生成最终答案 | finish_reason=stop / tool_calls 空 | `finish` + `[DONE]` |
| `MaxIterations` 上限 | eino ChatModelAgent 内部 | `error`（来源于 NodeRunError）+ `[DONE]` |
| 单次 LLM 调用超时 | `react.step_timeout` 作为 ChatModel.Timeout | NodeRunError → 命中 LLM 连接错误分支，致命错误 + `[DONE]` |
| 客户端断开（SSE 取消） | `ctx.Err() == context.Canceled` | 直接走 `agentCancelled` 分支：`[DONE]` |
| 致命 LLM 错误 | connection refused / dial tcp / no such host / timeout | `error` + 返回 error 终止 Run |

> 事件循环没有"最大 token"硬终止逻辑：token 用量只用于累加和后续 ChatRecord 持久化。上下文规模的实际约束来自两处：`memory.history_window`（按轮数截断）和模型的 `max_context_tokens`（按 token 预算截断）。

#### 4.1.4 客户端断开处理

Engine 没有专门的"取消 API"。客户端关闭 SSE 连接 → Hertz 取消 request ctx → `Engine.Run` 在事件循环顶层 `select` 命中 `ctx.Done()` → 把 `agentCancelled = true`、写 `[DONE]`、返回 `RunResult{Cancelled: true}`，Executor 据此把 ChatRecord 落库为 `cancelled` 状态。

#### 4.1.5 执行者与委派

Executor 对所有顶层请求走同一条路径（[executor.go](internal/agent/executor.go)、[agent_build.go](internal/agent/agent_build.go)）：

| 维度 | 行为 |
|---|---|
| 执行者 | 请求体 `agent_name` 省略或为 `groot` 时由 `groot` 执行；其他值必须命中 Agent 注册表 |
| 定义来源 | 全部来自注册表启动时加载的 `agents/{name}/agent.md` |
| MCP / Skills | 每个 Agent 使用自己目录下的 `mcp/` 与 `skills/` |
| `call_agent` | 本次可委派名单非空、未达 `delegation.max_depth` 且请求未关闭工具时挂载；任何 Agent 都可能持有 |
| 事件归属 | eino Agent 的 Name 使用本次执行的 `chat_id`，事件按执行 ID 归属到执行树节点 |
| 系统提示词 | `agent.md` 正文 + 请求 `prompt`（仅顶层）+ 委派说明（仅挂载 `call_agent` 时） |
| `model` | 顶层：请求 `model` > `agent.md.model` > 系统默认；被委派：`agent.md.model` > 发起方实际模型 |

### 4.2 Skills

Skills 通过 SKILL.md 文件以自然语言定义技能，由 eino 的 `einoskill` 中间件接入。

**核心能力：**

| 能力 | 说明 |
|------|------|
| 声明式定义 | 通过 SKILL.md（YAML frontmatter + Markdown）描述技能 |
| 自动发现 | `einoskill.NewBackendFromFilesystem` 扫描 `{GROOT_HOME}/agents/{name}/skills/{skill}/SKILL.md` |
| Progressive disclosure | 启动时把 skill 名 + 描述拼成"可用 Skill"摘要表注入 system prompt；正文按需通过 skill 工具加载 |
| 符号链接支持 | `filesystem.SymlinkBackend` 包装本地后端，支持 skill 目录是符号链接 |
| CLI 管理 | `groot skills list/install/uninstall` 命令管理 Skills |

> 详细设计见 [Skills 设计文档](2026-05-10-skills-design.md)。

### 4.3 MCP

MCP（Model Context Protocol）是 Groot 集成外部工具的标准化协议，支持 stdio/sse/streamable_http 三种连接类型。

**核心能力：**

| 能力 | 说明 |
|------|------|
| 多连接类型 | stdio（本地命令行）、sse（远程单向推送）、streamable_http（远程双向流式） |
| 自动工具发现 | 连接 MCP Server 后自动调用 `tools/list` 发现可用工具，无需手动配置 |
| 独立配置 | 每个 MCP Server 以独立 JSON 文件存放在 `{GROOT_HOME}/mcp/` 目录 |
| CLI 管理 | `groot mcp list` 命令查看已配置的 MCP Server |

> 详细设计见 [MCP 设计文档](2026-05-10-mcp-design.md)。

### 4.4 Memory

Memory 模块负责会话数据的持久化存储。基于 `repo.MemoryRepo` 接口落到数据库（SQLite / MySQL / PostgreSQL）。

**核心设计：**
- **两表结构**：`memory_sessions`（会话元数据）+ `memory_chats`（每轮对话的结构化记录）
- **历史按需聚合**：不存独立的 history.json，每次 LLM 上下文构建时通过 `LoadHistory` 从 `memory_chats` 实时聚合
- **全量保存、按需截断**：DB 中保存全部轮次，传递给 LLM 的上下文只取最近 N 轮
- **事务原子性**：`SaveChat` 在事务内完成 `INSERT memory_chats + UPDATE memory_sessions.round`，乐观锁防并发同 round 冲突

> 详细设计见 [Memory 模块设计](2026-05-11-memory-design.md)。

### 4.5 Runtime State

#### 4.5.1 数据结构

```go
// ActiveChat 活跃对话状态（仅在内存中）
type ActiveChat struct {
    SessionID string        `json:"session_id"`
    ChatID    string        `json:"chat_id"`
    Status    string        `json:"status"`      // running, cancelled, completed
    Progress  *ChatProgress `json:"progress"`
    StartTime time.Time     `json:"start_time"`

    mu sync.RWMutex `json:"-"`
}

// ChatProgress 对话进度
type ChatProgress struct {
    CurrentStep    int                `json:"current_step"`
    StepsCompleted int                `json:"steps_completed"`
    Percentage     int                `json:"percentage"`
    DelegatedAgents      []DelegatedAgentProgress `json:"delegated_agents,omitempty"`
}

// DelegatedAgentProgress 单次被委派执行的运行时状态
type DelegatedAgentProgress struct {
    Name   string `json:"name"`
    Status string `json:"status"`
}
```

#### 4.5.2 接口定义

```go
type RuntimeState struct {
    activeChats sync.Map // session_id -> *ActiveChat
}

func NewRuntimeState() *RuntimeState
func (r *RuntimeState) Register(sessionID, chatID string) (*ActiveChat, error)
func (r *RuntimeState) Get(sessionID string) (*ActiveChat, bool)
func (r *RuntimeState) UpdateProgress(sessionID string, progress *ChatProgress) error
func (r *RuntimeState) Delete(sessionID string)                // 移除活跃状态（goroutine 收尾时 defer）
func (r *RuntimeState) IsRunning(sessionID string) bool
func (r *RuntimeState) RunningCount() int
func (r *RuntimeState) SnapshotProgress(sessionID string) *ChatProgress
func (r *RuntimeState) AddDelegatedAgent(sessionID, name string)
func (r *RuntimeState) RemoveDelegatedAgent(sessionID, name string)
```

**职责边界：**

RuntimeState 只负责**活跃对话状态管理**（注册、查询、清理、被委派执行运行状态记账），**不参与数据持久化**。对话结果持久化由 `Executor.Execute` 直接写 Memory。

| 方法 | 说明 |
|------|------|
| `Register` | LoadOrStore 原子注册活跃对话；session 已存在活跃对话时返回错误 |
| `Get` | 取出 ActiveChat 引用；不存在返回 false |
| `UpdateProgress` | 在 mu 保护下更新 Progress 引用 |
| `SnapshotProgress` | mu 持锁深拷贝 Progress + DelegatedAgents，handler 序列化期间不会被并发写污染 |
| `Delete` | 直接 `sync.Map.Delete`；不返回任何 ChatRecord |
| `IsRunning` | 仅检查是否存在，不读取内部字段 |
| `RunningCount` | 遍历 `sync.Map` 累加，O(N) |
| `AddDelegatedAgent` | mu 持锁 copy+append（不复用底层数组），被委派执行取得并发名额后调用 |
| `RemoveDelegatedAgent` | mu 持锁过滤新 slice，被委派执行退出时 defer 调用 |

#### 4.5.3 并发控制

**同一会话并发限制：**

ChatHandler 在两处做并发预检：

```
POST /chat/completions（已知 sessionID）:
  │
  ├─ 1) RuntimeState.IsRunning(sid) → 提前返回 409，规避竞态
  │
  ├─ 2) RuntimeState.Register(sid, chat_id)
  │       └─ LoadOrStore 落空 → 返回 409 chat_limit_exceeded
  │
  └─ 3) goroutine 内 defer RuntimeState.Delete(sid) 释放
```

#### 4.5.4 与 Memory 协作

```
对话生命周期：
  │
  ├─ 1. POST /chat/completions 请求
  │     ├─ RuntimeState.IsRunning(sid) 提前检查
  │     ├─ RuntimeState.Register(session_id, chat_id)（LoadOrStore）
  │     └─ 启动 goroutine 执行
  │
  ├─ 2. 执行过程
  │     ├─ call_agent 的 AddDelegatedAgent / RemoveDelegatedAgent 标记被委派执行运行状态
  │     └─ 客户端断开 SSE 连接 → request ctx 取消 → Engine.Run 走 cancelled 分支
  │
  ├─ 3. 执行完成（Executor.Execute 主体后段）
  │     ├─ Executor 结束整棵执行树，为每个节点构造一条 ChatRecord
  │     ├─ Memory.SaveChatTree（事务内写入整棵树 + UPDATE memory_sessions.round）
  │     └─ Memory.AppendMessage（DB 模式 no-op）
  │
  ├─ 4. goroutine 收尾 defer RuntimeState.Delete(sid)
  │
  └─ 5. 历史查询
        ├─ GET /sess/{sid}      → Memory.GetHistory
        ├─ GET /chat/{sid}      → Memory.GetLatestChatRecord
        └─ GET /chat/{sid}/{cid} → Memory.GetChatRecord
```

### 4.6 多 Agent 协作

每个 Agent 是一份磁盘定义，所有 Agent（含默认 Agent `groot`）使用同一种格式，由同一个注册表加载，按同一套规则装配和执行。

**核心能力：**

| 能力 | 说明 |
|------|------|
| 声明式注册 | `{GROOT_HOME}/agents/{name}/agent.md` 用 YAML frontmatter（description / model / agents）+ Markdown 正文 |
| 独立资源 | 每个 Agent 有自己的 MCP Manager 和 Skills Backend |
| 委派范围 | `agents` 字段省略表示可委派给所有其他 Agent；列表为指定范围；空列表为不委派 |
| 多层委派 | 被委派的 Agent 在有可委派对象时同样持有 `call_agent`，受调用链去重与 `delegation.max_depth` 限制 |
| 并发控制 | 全局 `delegation.max_concurrency` semaphore；等待下游委派返回期间让出名额 |
| 工具入口 | `call_agent(agent_name, task)`；可委派名单、参数枚举与系统提示词只列出本次可委派对象 |
| 模型选择 | 被委派执行：`agent.md.model` > 发起方实际模型 |
| 截断保护 | `delegation.max_task_length` 限制 task 入参；`delegation.max_result_length` 截断结果（带警告横幅） |
| 独立持久化 | 每次执行一条 ChatRecord，带 `agent_name`、`parent_chat_id`、`root_chat_id`，与顶层记录同表、同事务落库 |

**执行者：** 请求体 `agent_name` 指定本次请求由哪个 Agent 执行；省略或为 `groot` 时由 `groot` 执行。`groot` 只发起委派，不接受委派。

> 详细设计见 [统一 Agent 机制设计文档](2026-12-03-unified-agent-design.md)。

---

## 五、System Layer（系统层）

### 5.1 Config

#### 5.1.1 配置优先级

| 配置项 | 来源 |
|------|------|
| 工作目录 | 环境变量 `GROOT_HOME` > 默认 `~/.groot` |
| HTTP 端口 | 命令行 `-p` > 配置文件 |
| 其他配置 | 配置文件 `config.yaml` |
| 数据库连接 | `~/.groot/env.yaml`（与 `config.yaml` 解耦，支持 `${VAR}` 环境变量展开） |

#### 5.1.2 配置加载

> 本节描述的是历史配置布局。当前启动配置为 `bootstrap.yaml`，业务配置存于数据库配置表，详见 [启动配置设计](2026-09-27-bootstrap-config-design.md)。

启动时一次性读取启动配置，与默认值合并、展开环境变量。修改启动配置项需要重启服务才能生效；运行期生效的内容是各 Agent 的 `skills/` 目录扫描。

### 5.2 Logger

#### 5.2.1 日志配置

```yaml
logging:
  level: info                      # 日志级别：debug/info/warn/error
  format: json                     # 日志格式：json/text
  output: [stdout, file]           # 输出目标：stdout/file（可同时输出）
  file:
    directory: logs                # 日志文件目录（相对路径基于 GROOT_HOME）
    filename_pattern: groot-{date}.log  # 文件名模式，{date} 替换为 YYYY-MM-DD
    max_age: 7                     # 日志保留天数
```

**配置字段说明：**

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `level` | string | 否 | 日志级别，默认 `info` |
| `format` | string | 否 | 输出格式，`json` 或 `text`，默认 `json` |
| `output` | array | 否 | 输出目标列表，默认 `[stdout, file]` |
| `file.directory` | string | 否 | 日志目录，默认 `logs`；相对路径基于 `GROOT_HOME` 解析 |
| `file.filename_pattern` | string | 否 | 文件名模式，默认 `groot-{date}.log` |
| `file.max_age` | int | 否 | 保留天数，默认 7 |

#### 5.2.2 日志格式

JSON 结构化日志：

```json
{
  "timestamp": "2026-04-18T10:30:00Z",
  "level": "INFO",
  "event": "chat_completed",
  "data": {
    "chat_id": "chat_xxx",
    "session_id": "20260418103000523_a1b2",
    "duration": 45,
    "status": "success"
  }
}
```

**日志事件类型：**

| event 值 | 用途 |
|----------|------|
| `api_request` | API 调用记录 |
| `chat_completed` | 对话完成事件 |

#### 5.2.3 日志存储与轮转

- 目录：`{GROOT_HOME}/logs/`
- 格式：`groot-{date}.log`
- 保留：7天，自动删除过期日志

**日志级别：**

| 级别 | 说明 |
|------|------|
| `debug` | 详细调试信息 |
| `info` | 常规运行信息（默认） |
| `warn` | 警告信息 |
| `error` | 错误信息 |

#### 5.2.4 日志采集（ELK集成）

JSON 结构化日志可直接用于监控采集，通过 ELK 或类似日志系统分析。

### 5.3 Health

`GET /web/health` 由 [internal/api/handler/health.go](internal/api/handler/health.go) 提供，单接口同时承担存活探针和依赖健康检查；不需要鉴权。

#### 5.3.1 响应结构

```json
{
  "status": "healthy",
  "version": "1.0.0",
  "uptime": "2h30m",
  "checks": {
    "llm":         {"status": "healthy", "info": {"model": "gpt-4o"}},
    "mcp_servers": {"status": "healthy", "info": [{"name": "file_operations", "type": "stdio", "tools_count": 7, "isActive": true}]},
    "skills":      {"status": "healthy", "info": {"count": 4}},
    "memory":      {"status": "healthy", "info": {"sessions": 10}}
  },
  "metrics": {
    "chats_running": 1
  }
}
```

#### 5.3.2 依赖健康检查

| 检查项 | 检查方式 | 说明 |
|-------|---------|------|
| `llm` | [llm.CheckConnection](internal/llm/chatmodel.go) → 调用 `/v1/models` | 验证 default_model 的 base_url 可达 + API key 鉴权有效 |
| `mcp_servers` | 遍历 `mcp.Manager.ListWithToolCount()` | 列出每个 MCP Server 的 type / 工具数 / `isActive` / 错误（若有） |
| `skills` | `einoskill.Backend.List` 计数 | 统计已发现的 skill 数 |
| `memory` | `memory.Manager.ListSessions(1, 0)` 取 total | 统计会话总数，验证数据库可读 |
| `metrics.chats_running` | `RuntimeState.RunningCount()` | 当前活跃对话数 |

LLM 异常时 `checks.llm.info.error` 会带具体错误（如 `connection failed: timeout` / `authentication failed`），整体 `status` 字段仍返回 `healthy`（因为只是依赖标注），用调用方按需自行决定是否报警。

---

## 六、性能与并发

### 6.1 ReAct 执行限制

```yaml
react:
  max_iterations: 20          # ChatModelAgent 最大迭代次数（透传到 eino）
  step_timeout: 60            # 单次 LLM API 调用超时（秒）
  error_retry: 2              # ChatModel 瞬时错误（5xx / 网络抖动 / 超时）的重试次数
```

`react` 节的三个配置项全部生效，没有仅作占位的字段：

| 配置项 | 实际效果 | 默认值 |
|--------|---------|--------|
| `max_iterations` | 通过 `adk.ChatModelAgentConfig.MaxIterations` 透传给 eino，作为 ReAct 循环上限 | 20 |
| `step_timeout` | 作为 `openai.ChatModelConfig.Timeout`，控制每次 LLM HTTP 调用的最长时间 | 60 |
| `error_retry` | `> 0` 时启用 `adk.ModelRetryConfig{MaxRetries}`，对 LLM 瞬时错误自动重试 | 2 |

### 6.2 错误处理

Engine 事件循环按错误内容分流：

| 错误特征 | 处理 |
|---------|------|
| 错误信息含 `mcp` 或 `command_not_allowed` | 写 `tool_result(isError=true)`，循环继续 |
| 错误信息含 `connection refused` / `dial tcp` / `no such host` / `timeout` | 写 `error` 事件并结束 Run，Executor 标 `failed` |
| 其他 `NodeRunError` | 写 `error` 事件后继续循环 |

LLM 瞬时错误重试由 `react.error_retry` 控制，由 eino `ModelRetryConfig` 实现，无需业务层显式配置间隔。MCP 工具错误以 `tool_result` 形式回流给 LLM，不会自动重试。

---

## 七、部署与运维

### 7.1 启动参数

无子命令时启动 HTTP 服务；带子命令时进入对应 CLI。

| 参数 | 缩写 | 说明 | 默认值 |
|------|------|------|--------|
| `--port` | `-p` | HTTP 端口 | 配置文件值 |
| `--help` | `-h` | 显示帮助 | - |
| `--version` | `-v` | 显示版本 | - |

**支持的子命令（[main.go](cmd/groot/main.go)）：**

| 子命令 | 功能 |
|------|------|
| `init` | 初始化 `~/.groot` 工作目录与默认配置 |
| `status` | 查看运行实例状态 |
| `skills` | Skills 管理（list / install / uninstall） |
| `mcp` | MCP Servers 管理（list） |
| `chat` | 启动交互式聊天 TUI（HTTP+SSE 连接到 groot 服务） |
| `tail` | 实时日志查看（支持 `-n` / `-l` / `-k` 过滤） |
| `push` / `pull` / `diff` | MySQL/PG 模式下与 `shared_resources` 表的双向同步 |

### 7.2 环境变量

| 变量 | 说明 | 必需 |
|------|------|------|
| `GROOT_HOME` | 工作目录，默认 `~/.groot` | 否 |
| `OPENAI_API_KEY` | LLM API 密钥，配合 `${OPENAI_API_KEY}` 引用 | 否（也可在配置文件直填） |
| `GROOT_API_KEY` | 默认 API Key 配置中引用的认证密钥 | 是（`security.auth.enabled=true` 时） |
| `ANTHROPIC_API_KEY` | Anthropic 系列模型 API 密钥 | 否 |

### 7.3 优雅关闭

收到 `SIGINT` / `SIGTERM` 后，按以下顺序退出：

1. 集群离线（`cluster.Leave`），把当前节点从 `cluster_members` 移除并触发 leader 重选
2. 停止 HTTP 服务，等待飞行中的请求完成（30 秒上限）
3. 关闭 MCP 客户端连接
4. 关闭 Agent 注册表（释放每个 Agent 自带的 MCP）
5. 调度器（若是 Leader）通过 `stopLeaderTasks` 回调关闭
6. zap logger Sync，进程退出

---

## 八、配置模板

### 8.1 完整 config.yaml

> 本节为历史 `config.yaml` 模板。当前启动配置为 `bootstrap.yaml`，业务配置（记忆、推理循环、委派、附件、限流等）存放在数据库配置表，详见 [启动配置设计](2026-09-27-bootstrap-config-design.md)。

```yaml
# Groot Agent 配置文件
# 生成时间: 2026-04-18

# Agent 基础配置
agent:
  name: groot                      # Agent 名称
  version: 1.0.0                   # Agent 版本号

# HTTP 服务配置
server:
  host: 0.0.0.0                    # 服务监听地址
  port: 8080                       # 服务监听端口

# LLM 配置（OpenAI兼容协议）
llm:
  default_model: gpt-4o             # 默认模型名称
  models:
    gpt-4o:                        # 模型配置名称（自定义）
      base_url: https://api.openai.com/v1    # LLM API 地址
      api_key: ${OPENAI_API_KEY}             # API 密钥（支持环境变量引用）
      model: gpt-4o                          # 实际调用时的模型名称
      max_completion_tokens: 4096            # 最大输出 Token 数
      temperature: 0.7                       # 输出随机性（0.0~2.0）
      top_p: 1.0                             # 核采样系数（0.0~1.0）
      frequency_penalty: 0.0                 # 频率惩罚（-2.0~2.0）
      presence_penalty: 0.0                  # 存在惩罚（-2.0~2.0）
      seed: 0                                # 随机种子（0 表示不设置）
      stop: []                               # 停止序列
      thinking: false                        # 深度思考模式（Qwen/DeepSeek 等模型）
    claude-3.5:
      base_url: https://api.anthropic.com/v1
      api_key: ${ANTHROPIC_API_KEY}
      model: claude-3-5-sonnet-20241022
      max_completion_tokens: 4096
      temperature: 0.7

# ReAct 执行配置
react:
  max_iterations: 20               # ChatModelAgent 最大迭代次数
  step_timeout: 60                 # LLM API 单次调用超时（秒）
  error_retry: 2                   # ChatModel 瞬时错误重试次数

# 附件处理配置
attachment:
  max_size: 50                     # 单个附件最大大小（MB）
  max_total_size: 100              # 附件总大小上限（MB）
  max_count: 10                    # 附件数量上限
  allowed_types: []                # 允许的扩展名（空数组 = 允许全部）

# 记忆模块配置
memory:
  history_window: 20               # LLM 上下文窗口（轮次数），-1 不限制

# 委派配置（配置表键：delegation.*）
delegation:
  max_concurrency: 5               # 全局 semaphore 大小（FIFO 排队）
  exec_timeout: "5m"               # 单次委派的执行超时（排队不计入）
  max_task_length: 16000           # task 参数最大字符数
  max_result_length: 8000          # 委派结果截断长度

# 安全配置
security:
  auth:
    enabled: false                 # 是否开启认证
    type: api_key                  # 认证类型
    api_key:
      header_name: X-API-Key       # 认证 Header 名称
      keys:
        - name: default            # Key 名称（唯一标识）
          key: ${GROOT_API_KEY}    # Key 值（支持环境变量引用）
          permissions: [all]       # 权限范围：[all] 或 [chat, status, ...]
  rate_limit:
    enabled: false                 # 是否启用速率限制
    global_qps: 0                  # 全局 QPS（0 = 不限制）
    global_concurrency: 0          # 全局并发（0 = 不限制）
    default_qps: 10                # 每个 API Key 默认 QPS
    default_concurrency: 5         # 每个 API Key 默认并发
    cleanup_interval: 5m           # 空闲限流器清理间隔

# 调度器构造参数
schedule:
  max_concurrent_tasks: 3          # 最大并发执行数

# 日志配置
logging:
  level: info                      # 日志级别：debug/info/warn/error
  format: json                     # 日志格式：json/text
  output: [stdout, file]           # 输出目标：stdout/file（可同时输出）
  file:
    directory: logs                # 日志文件目录（相对 GROOT_HOME）
    filename_pattern: groot-{date}.log  # 文件名模式
    max_age: 7                     # 日志保留天数
```

> 数据库连接（`driver` / `dsn` / 连接池等）当前通过 `~/.groot/bootstrap.yaml` 配置。详见 [启动配置设计](2026-09-27-bootstrap-config-design.md)。

**固定目录说明：**

以下目录位置固定，不可配置：
- `{GROOT_HOME}/agents` - 全部 Agent 的定义目录
- `{GROOT_HOME}/agents/{name}/skills` - 该 Agent 的 Skills 目录
- `{GROOT_HOME}/agents/{name}/mcp` - 该 Agent 的 MCP 配置目录

---

## 九、迭代说明

### 9.1 配置项清理（2026-09-01）

对配置定义、`groot init` 生成的模板与代码实际引用做了一致性核对，移除了不再生效的配置项，补齐了缺失的配置节。

**移除：**

| 配置项 | 移除原因 |
|--------|---------|
| `react.max_tokens` | 除 config 包自身外无任何代码引用，事件循环从不据此终止；上下文规模由 `memory.history_window` 与模型 `max_context_tokens` 共同约束 |
| `react.nesting_max_depth` | 子 Agent 不具备 `call_agent` 工具，嵌套深度恒为 1，该字段无检查点 |
| `memory.directory` | 会话数据整体迁入数据库，`groot init` 已不创建 `memory/` 目录，字段填了默认值后无人读取 |
| `memory.retention_days` / `memory.cleanup_schedule` | 仅存在于本文档，`MemoryConfig` 中从未定义 |
| `Memory.GetMemoryDir()` | 数据库模式下恒返回空字符串的兼容签名，无生产调用方 |
| 模板中"存储抽象层配置"注释段 | 指向 `env.yaml` 中已不存在的 MinIO 开关；`push/pull/diff` 现走数据库同步 |

**新增：**

- 配置模板补充 `message` 节（队列容量、工作协程数、webhook / email 发送器）。该配置在 `main.go` 中用于注册定时任务的通知渠道，此前仅有 README 记录，生成的配置文件中不可见。
- `applyDefaults()` 补充 `memory.history_window` 默认值兜底。此前用户未显式配置时该值为 0，`windowSize > 0` 判断不成立，导致轮数不做截断，与文档声明的默认 20 轮不符。

**调整：**

- `groot --help` 中 `push` / `pull` / `diff` 的说明由"MinIO（minio 模式）"改为"数据库（MySQL/PG 模式）"，与实际行为一致。
- README 目录说明移除会话数据文件目录表项，明确会话、对话历史、附件内容均存于数据库。

### 9.2 定时任务通知改由 LLM + MCP 完成（2026-09-30）

- 移除：消息层 `internal/message`（队列、worker、webhook sender）及配置模板中的 `message` 节，关闭流程去掉"关闭消息层 worker"一步。
- 新增：4.8 节 Notify，定时任务结束后的收尾通知轮，由 LLM 按自然语言通知要求调用 MCP 工具发送。
- 调整：架构图与组件表中的 Message 模块替换为 Notify；依赖关系改为 Schedule.Runner 复用 Executor 执行通知轮。

### 9.3 chat_id 统一格式（2026-12-04）

详见 [chat_id 统一格式与会话内主键设计文档](2026-12-04-chat-id-unification-design.md)。

- 调整：`memory.GenerateChatID()` 生成的 `chat_id` 由 17 位纯数字时间戳调整为 `{YYYYMMDDHHMMSSmmm}_{后缀}`（后缀为 4 位 base36），固定 22 个字符。接口发起的顶层对话、被委派的执行、定时任务执行与定时任务通知都由它生成。
- 调整：`memory_chats` 的主键由 `chat_id` 单列调整为 `(session_id, chat_id)`，`chat_id` 的唯一范围由全表调整为所属会话。

### 9.4 移除 Agent 定时任务层（2026-12-05）

- 移除：`/schedule` 接口、`schedule` 权限点、定时任务表与内置调度工具。详见 [移除 Agent 定时任务层设计文档](2026-12-05-remove-agent-schedule-design.md)。

### 9.5 统一 Agent 机制（2026-12-03）

详见 [统一 Agent 机制设计文档](2026-12-03-unified-agent-design.md)。

- 移除：`{GROOT_HOME}/GROOT.md`、根目录 `skills/`、`mcp/`、`subagents/`；`internal/grootmd` 包；Executor 的 Solo / 编排分支；`SubAgentRegistry`、`CallAgentTool`、`TokenAccumulators`；`session_rules.md` 嵌入规则。
- 新增：`agents/{name}/` 统一目录（默认 Agent 为 `agents/groot/`）；`agent.md` 的 `agents` 字段；多层委派与调用链去重；执行树与 `memory_chats.root_chat_id`；`GET /chat/{sid}/{cid}/executions`。
- 调整：任何 Agent 都可作为顶层执行者，也可按声明范围委派；`call_agent` 由“仅主 Agent 持有”改为“任何有可委派对象的 Agent 持有”；系统提示词与模型优先级按统一规则计算；被委派执行的记录与顶层记录同表、同事务落库。

---

## 附录

### A. Skill 示例

> 详见 [Skills 设计文档 - 七、Skill 示例](2026-05-10-skills-design.md#七skill-示例)。

> 错误码速查表已抽取至 [API 设计文档](2026-05-16-api-design.md)。

### C. 文件路径与数据存放约定

**本地文件系统**

| 路径 | 说明 |
|------|------|
| `{GROOT_HOME}/bootstrap.yaml` | 启动配置（服务端口、日志、数据库连接等） |
| `{GROOT_HOME}/agents/{name}/agent.md` | Agent 定义文件（固定位置） |
| `{GROOT_HOME}/agents/{name}/skills/{skill}/SKILL.md` | 该 Agent 的 Skill 定义文件（固定位置） |
| `{GROOT_HOME}/agents/{name}/mcp/{mcp}.json` | 该 Agent 的 MCP 配置文件（固定位置） |
| `{GROOT_HOME}/groot.db` | SQLite 模式下的本地数据库（不参与同步） |
| `{logDir}/groot-{date}.log` | 日志文件 |

**数据库表（详见 [数据库后端设计](2026-06-10-database-backend-design.md)）**

| 表 | 说明 |
|---|---|
| `cluster_members` | 集群成员注册 / 心跳 |
| `memory_sessions` / `memory_chats` | 会话元数据 / 单轮对话记录 |
| `shared_resources` | MySQL/PG 模式下集群共享配置的远端权威副本（push/pull/diff 同步对象） |

**说明：**
- `{logDir}` 由 `logging.file.directory` 配置决定，默认 `{GROOT_HOME}/logs`
- 附件不写文件系统，仅在请求生命周期内驻留（详见 [附件设计 §1.5](2026-06-05-attachment-and-session-rules-design.md)）
- 会话元数据 / 执行记录 / 集群成员全部落数据库；本地文件系统只存配置、文档、各 Agent 的 Skills/MCP 资产、日志和 SQLite 数据库

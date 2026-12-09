# groot MCP 设计文档

## 概述

MCP（Model Context Protocol）是 Groot 集成外部工具的标准化协议。通过配置 MCP Server，Groot 可以调用外部工具（如文件操作、网络请求、数据库查询等），从而扩展 Agent 的能力边界。

**核心特性：**
- **多连接类型**：支持 stdio、sse、streamable_http 三种连接方式，覆盖本地和远程场景
- **自动工具发现**：连接 MCP Server 后自动调用 `tools/list` 发现可用工具，无需手动配置
- **独立配置**：每个 MCP Server 以独立 JSON 文件管理，配置清晰可维护

**MCP 在架构中的位置：**

MCP 属于 Intelligence Layer（智能层），外部 MCP 工具从配置文件加载并注册给 Agent，每个工具包含名称、描述、参数定义。

Agent 工具列表示例（MCP 工具）：

| 名称 | 所属 MCP | 描述 |
|------|---------|------|
| file_read | filesystem | 读取文件内容 |
| file_write | filesystem | 写入文件内容 |
| http_get | http_request | 发送 HTTP GET 请求 |
| web_search | web_search | 网络搜索 |

## 核心原则

- **一个 MCP 一个文件**：每个 MCP Server 以独立 JSON 文件存放在所属 Agent 的 `{GROOT_HOME}/agents/{agent}/mcp/` 目录
- **按 Agent 隔离**：每个 Agent 从自己的 `{GROOT_HOME}/agents/{agent}/mcp/` 目录加载 MCP，Agent 之间不共享 MCP 配置与工具
- **工具发现优先**：配置中不指定 `tools` 时，自动发现 MCP Server 的全部工具；指定 `tools` 时按名过滤，仅注册匹配的工具
- **统一连接流程**：无论是否指定 `tools`，都需要连接 MCP Server 并完成 Initialize 握手，工具的真实描述和参数 Schema 始终由 Server 提供
- **变更需重启**：MCP 配置修改后需重启该 Agent 所属服务才能生效，不支持热插拔
- **错误不阻塞**：单个 MCP 加载失败不阻塞其他 MCP 的加载和整体服务启动

## 目录结构

### 源码目录

```
internal/mcp/
  ├── config.go             # MCP 配置结构体定义
  ├── manager.go            # MCP 运行时管理（连接、工具发现、注册、关闭等）
  └── manager_test.go       # Manager 单元测试
```

代码位置：[`internal/mcp/`](../../../internal/mcp/)。

### 数据目录

```
{GROOT_HOME}/agents/{agent}/mcp/
├── database_tool.json
├── WebParser.json
└── web_search.json
```

MCP 目录固定为 Agent 定义目录下的 `mcp/`（即 `{GROOT_HOME}/agents/{agent}/mcp`），不可配置。每个 Agent 各自加载本目录的配置。

## Manager 内部结构

定义见 [`internal/mcp/manager.go`](../../../internal/mcp/manager.go)：

> 注：Agent 对话定时任务（`/schedule` 接口、`schedule` 权限点、内置调度工具、`schedule_tasks` / `schedule_executions`）已于 2026-12-05 移除；旧数据原样保留，不再产生新数据。详见 [移除 Agent 定时任务层设计文档](2026-12-05-remove-agent-schedule-design.md)。

```go
type Manager struct {
    mcps         map[string]*MCPConfig       // MCP 配置（name → config）
    clients      map[string]client.MCPClient // mcp-go 客户端（name → client）
    einoTools    map[string]tool.BaseTool    // eino 工具（来自 MCP Server）
    builtinTools map[string]tool.BaseTool    // 内置工具（如 schedule）
    toolInfos    map[string]*ToolInfo        // 工具元数据（供 API 查询）
    errors       map[string]string           // MCP 发现错误（供 /health 展示）
    missingTools map[string][]string         // 配置了但 Server 未报告的工具名（MCP name → 名称）
    logger       *logger.Logger
    mu           sync.RWMutex
}
```

关键方法：

| 方法 | 说明 |
|------|------|
| `LoadAll(dir)` | 启动时扫描目录，加载所有 `.json` 配置 |
| `Load(path)` | 加载单个配置文件（解析、连接、发现、注册） |
| `Register(config, tools, error)` | 注册 MCP 的工具元数据，记录或清除发现错误；同时核对配置 `tools`，记录或清除缺失工具 |
| `missingConfiguredTools(configured, discovered)` | 包级函数：按配置顺序去重返回配置中存在、但发现结果中没有的工具名 |
| `Unregister(name)` | 注销指定 MCP，移除其全部工具并关闭客户端 |
| `RegisterBuiltinTools(tools)` | 注册内置工具（如 schedule 工具），以 `"schedule"` 为 MCP 名 |
| `UnregisterBuiltinTools()` | 移除全部内置工具及其元数据 |
| `Get(name)` | 按名获取 MCP 配置 |
| `GetTool(name)` | 按名获取工具元数据 |
| `GetError(name)` | 获取指定 MCP 的发现错误 |
| `GetTools()` | 获取所有 eino 工具 + 内置工具，供 Agent Engine 调用 |
| `List()` | 获取所有已注册 MCP 配置 |
| `ListTools()` | 获取所有工具元数据，供 `/tools` API 使用 |
| `ListWithToolCount()` | 获取所有 MCP 及其工具计数与错误信息，供 `/health` API 使用 |
| `Count()` | 已注册 MCP 数量 |
| `ToolCount()` | 已注册工具数量 |
| `Close()` | 关闭所有 MCP 客户端连接 |

## 配置文件格式

每个 MCP Server 以独立 JSON 文件存放在所属 Agent 的 `{GROOT_HOME}/agents/{agent}/mcp/` 目录下。

### stdio 类型（本地工具）

```json
{
  "name": "database_tool",
  "type": "stdio",
  "description": "数据库查询和操作工具",
  "isActive": true,
  "command": "mcp-server-postgres",
  "args": ["--connection", "${DB_CONNECTION}"],
  "env": {
    "DB_CONNECTION": "${DB_CONNECTION}"
  }
}
```

### sse 类型（远程服务）

```json
{
  "name": "WebParser",
  "type": "sse",
  "description": "网页解析 MCP 服务",
  "isActive": true,
  "baseUrl": "https://dashscope.aliyuncs.com/api/v1/mcps/WebParser/sse",
  "headers": {
    "Authorization": "Bearer ${DASHSCOPE_API_KEY}"
  }
}
```

### streamable_http 类型

```json
{
  "name": "web_search",
  "type": "streamable_http",
  "description": "网络搜索工具",
  "isActive": true,
  "baseUrl": "https://mcp-search.example.com/api",
  "headers": {
    "X-API-Key": "${SEARCH_API_KEY}"
  }
}
```

### 字段说明

配置结构体定义见 [`internal/mcp/config.go`](../../../internal/mcp/config.go)：

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `name` | string | 是 | MCP Server 名称（Agent 内唯一），缺失时 `Load()` 返回错误并跳过 |
| `type` | string | 是 | 连接类型：`stdio`、`sse`、`streamable_http`，未识别类型在创建客户端时报错 |
| `description` | string | 否 | MCP Server 描述，用于 `/health` 展示 |
| `isActive` | bool | 否 | 是否激活，false 时跳过加载（不进行连接和工具发现） |
| `command` | string | stdio 必填 | 启动命令（仅 stdio 类型） |
| `args` | array | 否 | 命令参数（仅 stdio 类型），支持环境变量 `${VAR}` 与 `~` 展开 |
| `env` | object | 否 | 环境变量（仅 stdio 类型），支持 `${VAR}` 引用，最终与 `os.Environ()` 合并后传给子进程 |
| `baseUrl` | string | sse / streamable_http 必填 | 服务地址 |
| `headers` | object | 否 | 自定义请求头，支持 `${VAR}` 引用 |
| `tools` | array | 否 | 按名过滤工具列表，每项含 `name`（必填）。不填则自动发现 Server 报告的全部工具 |

## 连接类型

| 类型 | 说明 | 适用场景 |
|------|------|---------|
| `stdio` | 启动子进程，通过标准输入输出通信 | 本地命令行工具 |
| `sse` | Server-Sent Events 长连接 | 远程 HTTP 服务（单向推送） |
| `streamable_http` | Streamable HTTP 双向流式通信 | 远程 HTTP 服务（双向流式） |

底层使用 [mcp-go](https://github.com/mark3labs/mcp-go) 客户端库实现三种连接类型的客户端创建和协议握手。

## 工具发现与加载

### 加载流程

服务启动时，`Manager.LoadAll()` 扫描所属 Agent 的 `{GROOT_HOME}/agents/{agent}/mcp/` 目录下所有 `.json` 文件，逐个调用 `Load()` 加载。每个 Agent 使用独立的 `Manager` 加载自己的目录。

两种模式统一走同一流程，唯一区别在于 `ToolNameList` 是否设置：

```
读取 JSON 文件 → 解析为 MCPConfig →
│
├─ name 为空 → 返回错误
│
├─ isActive=false → 跳过，记录 INFO 日志
│
└─ isActive=true → 连接并发现
    ├─ 根据 type 创建对应的 mcp-go 客户端
    ├─ 执行 MCP Initialize 协议握手（30s 超时）
    │   └─ 失败 → 记录错误到 m.errors，跳过（不阻塞其他 MCP）
    │
    ├─ 构建 mcpp.Config：
    │   ├─ 始终设置 Cli、CustomHeaders
    │   ├─ config.Tools 不为空 → 提取 name 列表设置 ToolNameList（按名过滤）
    │   └─ config.Tools 为空 → ToolNameList 为空（获取全部）
    │
    ├─ 调用 mcpp.GetTools(ctx, mcppConf)
    │   └─ 失败 → 记录错误到 m.errors，跳过（不阻塞其他 MCP）
    │
    └─ 成功 → 注册工具元数据并校验缺失工具、存储客户端与 eino 工具
```

### 自动发现 vs 按名过滤

**自动发现（config.Tools 为空）：**

不指定 `tools` 字段，MCP Server 报告的所有工具都会被注册给 Agent。

```json
{
  "name": "filesystem",
  "type": "stdio",
  "description": "文件系统操作",
  "isActive": true,
  "command": "npx",
  "args": ["-y", "@modelcontextprotocol/server-filesystem", "/path/to/allowed"]
}
```

**按名过滤（config.Tools 不为空）：**

在配置文件中列出需要的工具名，只将匹配的工具注册给 Agent。工具名按字符串精确相等匹配，区分大小写，不支持通配符与正则。适用于：
- MCP Server 提供大量工具，只需其中几个
- 需要限制 Agent 可见的工具范围

```json
{
  "name": "filesystem",
  "type": "stdio",
  "description": "文件系统操作（仅读取）",
  "isActive": true,
  "command": "npx",
  "args": ["-y", "@modelcontextprotocol/server-filesystem", "/path/to/allowed"],
  "tools": [
    {"name": "read_file"},
    {"name": "list_directory"}
  ]
}
```

> `tools` 数组每项只需填 `name`，`description` 和 `inputSchema` 字段由 MCP Server 自动发现填充，不在配置中覆盖。

### 加载期校验

MCP 连接成功、工具发现完成后，`Manager` 核对配置 `tools` 中的名称是否都出现在本次发现结果里：

- 工具名按字符串精确相等匹配，区分大小写，不支持通配符与正则。
- 配置中有、发现结果中没有的名称即「缺失工具」；按配置顺序保留，重复名称只记一次。
- 缺失工具不改变加载结果：MCP 仍按已发现的工具正常注册，工具调用不受影响。
- 连接失败或工具发现失败时不做校验：此时已有发现错误，缺失工具无从判断。
- `isActive=false` 的 MCP 不建立连接、不发现工具，也不参与校验。
- 每次加载出现缺失工具时记一条 WARN 日志，字段包含 MCP 名称与缺失名称列表。

校验结果保存在 `Manager` 的运行时状态中，不写回配置文件。`ListWithToolCount()` 将其填入 `MCPInfo.MissingTools []string`，`GET /web/health` 的 `checks.mcp_servers.info[]` 条目据此返回可选字段 `missing_tools`：

```json
{
  "name": "filesystem",
  "type": "stdio",
  "description": "文件系统操作",
  "isActive": true,
  "tools_count": 2,
  "missing_tools": ["read_filee"]
}
```

`missing_tools` 仅在非空时出现，避免正常配置下的响应膨胀。缺失工具是配置告警，不把 `mcp_servers` 置为 `unhealthy`。

### 内置工具注册（已于 2026-12-05 移除）

除 MCP 配置外，系统支持直接注册内置工具（非 MCP Server 来源）。这些工具以 `"schedule"` 为 MCP 名注册：

```go
// 注册内置工具（如定时任务工具）
mcpMgr.RegisterBuiltinTools(scheduleTools)
```

内置工具通过 `GetTools()` 返回给 Agent Engine，与 MCP 工具一起提供给 Agent 调用。

### 工具注册元数据

工具注册到 `Manager` 后，包含以下元数据：

| 字段 | 说明 |
|------|------|
| `Name` | 工具名称（Agent 内唯一；不同 MCP 同名时后加载者覆盖） |
| `Description` | 工具描述 |
| `InputSchema` | 参数 Schema（可选） |
| `MCP` | 所属来源（MCP Server 名称或 `"schedule"`） |

已注册的 eino 工具（可被 Agent 调用）通过 `Manager.GetTools()` 获取；工具元数据（供 API 查询）通过 `Manager.ListTools()` 获取。

### 错误记录与暴露

MCP 加载失败时，错误信息记录在 `Manager.errors` map 中：

- `Load()` 中客户端创建失败 → 调用 `Register(&config, nil, err.Error())` 记录错误
- `Load()` 中工具发现失败 → 调用 `Register(&config, nil, err.Error())` 记录错误
- `/health` API 通过 `ListWithToolCount()` 获取每个 MCP 的 Error 字段并展示

### 配置变更

MCP 配置变更需要重启服务才能生效。如需添加/修改/删除 MCP Server：
1. 在所属 Agent 的 `{GROOT_HOME}/agents/{agent}/mcp/` 目录下添加/修改/删除对应的 `.json` 文件
2. 重启 Groot 服务

## 错误处理

| 场景 | 处理 |
|------|------|
| 配置文件 JSON 解析失败 | 记录错误日志，跳过该文件，继续加载其他配置 |
| 配置缺少 name 字段 | 返回错误，跳过该文件 |
| isActive=false | 跳过加载，记录 INFO 日志 |
| MCP 客户端创建失败 | 记录错误到 m.errors，不阻塞其他 MCP 加载 |
| tools/list 发现失败 | 记录错误到 m.errors，不阻塞其他 MCP 加载 |

## 测试

- [`internal/mcp/manager_test.go`](../../../internal/mcp/manager_test.go) — Manager 单元测试，覆盖：
  - `Register` / `RegisterWithError` / `RegisterBuiltinTools` / `Unregister` / `RegisterOverwrite`
  - `ListTools` / `ListWithToolCount` / `List_Empty` / `GetTools_Empty` / `GetTools_Type`
  - `ConfigParsing`（含 `WithoutTools`、`Inactive`、`StreamableHTTP`、`MissingName` 等场景）
  - `LoadAll_DirectoryNotExists` / `LoadAll_EmptyDirectory` / `LoadAll_IgnoresNonJSON` / `LoadAll_InvalidJSON`
  - `Load_MissingNameField` / `Load_InactiveConfig` / `Load_NonexistentFile`
  - 工具函数：`BuildEnv`、`ExpandArgs`、`ExpandHeaders`
  - 类型与结构：`MCPTypeConstants`、`ToolDefinition`、`ToolInfo`、`MCPInfoStruct`、`ConfigToolsFieldRoundTrip`
  - 边界：`NewManager_NilLogger`、`Close`
  - 缺失工具：`MissingConfiguredTools`、`RegisterRecordsMissingTools`、`RegisterClearsMissingTools`、`RegisterDiscoveryErrorSkipsMissingTools`、`UnregisterClearsMissingTools`

## 迭代说明

### 与上一版差异

- 新增：MCP 工具加载期校验。注册阶段核对配置 `tools` 与 Server 发现结果，缺失的工具名按配置顺序去重记录，并记一条 WARN 日志。
- 新增：`Manager.missingTools` 运行时状态与 `MCPInfo.MissingTools` 字段，由 `ListWithToolCount()` 填充，不写回配置文件。
- 新增：`GET /web/health` 的 MCP 条目在存在缺失工具时返回 `missing_tools`，为空的正常配置不出现该字段。
- 新增：本文档「加载期校验」小节及对应单元测试条目。
- 修正：MCP 配置目录由全局目录改为按 Agent 隔离的 `{GROOT_HOME}/agents/{agent}/mcp/`，并说明各 Agent 独立加载、修改后需重启。
- 移除：不存在的命令行工具章节及其源码目录、错误处理、测试章节中的相关条目。
- 修正：`Manager` 结构体与方法表补充缺失工具相关的字段与函数说明。

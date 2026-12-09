# MCP 工具可用范围与加载期校验设计文档

## 一、功能设计

### 1.1 功能概述

MCP Server 连接成功后由 Server 报告工具清单，Groot 决定其中哪些工具注册给 Agent。注册的范围同时是模型可见与可调用的范围：未注册的工具不出现在系统提示的工具列表中，也不存在绕过 Agent 直接调用的入口。

在 MCP 配置中声明 `tools` 数组，即把该 MCP 提供给 Agent 的工具限定为数组列出的名称；不声明时取 Server 报告的全部工具。加载时核对配置的工具名是否真实存在于 Server 报告的工具清单，不一致时记录告警并通过健康检查接口暴露，避免"名字写错导致工具被静默漏配"。

### 1.2 能力清单

- 按名放行：配置 `tools` 后，只有列出的工具被注册给 Agent；模型看不到、也无法调用其余工具。
- 默认全量：省略 `tools` 或写空数组时，注册 Server 报告的全部工具。
- 精确匹配：工具名按字符串精确相等匹配，区分大小写，不支持通配符与正则。
- 定义以 Server 为准：配置项只需 `name`；工具描述与参数 Schema 始终取自 Server，配置中的同名字段不覆盖。
- 加载期校验：配置了但 Server 未报告的工具名被识别为"缺失工具"，加载时记 WARN 日志。
- 状态可见：健康检查接口 `GET /web/health` 在对应 MCP 条目中返回 `missing_tools`；无缺失时不出现该字段。
- 影响面一致：过滤结果同时作用于模型工具列表与 `GET /web/tools` 的分组内容；`GET /web/health` 的 `tools_count` 反映过滤后的数量。

### 1.3 设计细节

#### 1.3.1 配置

MCP 配置包含可选字段 `tools`：

| 字段 | 类型 | 说明 |
|------|------|------|
| `tools` | array | 放行的工具清单，每项至少含 `name`。省略或空数组表示放行全部 |

```json
{
  "name": "filesystem",
  "type": "stdio",
  "description": "文件系统操作",
  "isActive": true,
  "command": "npx",
  "args": ["-y", "@modelcontextprotocol/server-filesystem", "/data"],
  "tools": [{"name": "read_file"}, {"name": "list_directory"}]
}
```

过滤发生在工具发现阶段：`Manager.Load` 把 `tools` 的名称列表作为 eino-ext 的 `ToolNameList` 传入，由其在构造 eino 工具时跳过未列出的工具。`Load` 只把通过过滤的工具写入注册表与 eino 工具表。

#### 1.3.2 校验规则

- 校验在注册阶段完成，比较两个集合：配置 `tools` 中的名称、本次发现得到的工具名。
- 配置中有、发现结果中没有的名称即"缺失工具"。结果按配置顺序保留，重复名称只记一次。
- 缺失工具不改变加载结果：MCP 仍按已发现的工具正常注册，工具调用不受影响。
- 连接失败或工具发现失败时不做校验：此时已有发现错误，缺失工具无从判断，不写入 `missing_tools`。
- `isActive` 为 false 的 MCP 不建立连接、不发现工具，也不参与校验。
- 日志：每次加载出现缺失工具时记一条 WARN，字段包含 MCP 名称与缺失名称列表。

#### 1.3.3 数据与接口

`mcp.MCPInfo` 包含 `MissingTools []string` 字段，由 `ListWithToolCount()` 填充。该值存放在 `Manager` 的运行时状态中，不写回配置文件。

`GET /web/health` 的 `checks.mcp_servers.info[]` 条目包含可选字段 `missing_tools`（存在缺失工具时出现）：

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

`missing_tools` 仅在非空时出现，避免正常配置下的响应膨胀。健康检查整体状态判定不变：缺失工具是配置告警，不把 `mcp_servers` 置为 `unhealthy`。

#### 1.3.4 边界与约束

- 校验粒度为单个 MCP 配置，不跨 MCP 汇总，也不区分 Agent。
- 同名工具在不同 MCP 间不共享命名空间：Agent 内工具名是唯一键，后加载的同名工具覆盖先加载的。白名单不能解决该冲突。
- 配置变更在下次启动时生效，运行期不热加载。
- 校验结果不持久化，重启后由配置与 Server 当时的工具清单重新计算。

## 二、迭代说明

### 2.1 与上一版差异

- 新增：加载期对 `tools` 与 Server 工具清单的核对，缺失名称记 WARN。
- 新增：`GET /web/health` 的 MCP 条目返回 `missing_tools`。
- 调整：用户手册补充 MCP 工具放行配置、校验方式与配置语义，并修正字段说明、目录说明等与实现不一致之处。
- 调整：MCP 设计文档修正 MCP 配置目录为 `{GROOT_HOME}/agents/{agent}/mcp/`，并补充本设计涉及的校验与接口内容。

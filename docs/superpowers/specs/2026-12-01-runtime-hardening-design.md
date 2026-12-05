# 运行时加固设计（工具开关、错误终止、子 Agent 引导、ID 上限）

> **已被取代（2026-12-03）**：本文基于 `SubAgentRegistry`、`CallAgentTool` 与 `subagents/` 的旧实现。统一 Agent 机制沿用其中的部分加固规则，但标识符、目录与挂载条件以 [统一 Agent 机制设计文档](2026-12-03-unified-agent-design.md) 为准；本文仅作历史记录。

| 属性 | 内容 |
|------|------|
| 日期 | 2026-12-01 |
| 状态 | 已被统一 Agent 机制取代（历史） |

## 一、功能设计

### 1.1 功能概述

本设计处理子 Agent 调度与 OpenAI 兼容运行时的四类边界：

1. **请求级工具开关**：调用方可以通过 OpenAI 标准字段 `tools: []` 或 `tool_choice: "none"` 要求本轮不使用任何工具，Groot 据此不挂载 MCP 工具、`call_agent` 与 skill 中间件。
2. **错误一律终结本轮**：eino 的事件错误意味着 ReAct 图已经终止，本轮不再出现"空结果 + completed"的伪完成；所有 `NodeRunError`（含 MCP 工具错误与未识别错误）都写出唯一 error 事件并以 `failed` 落库。
3. **子 Agent 调度引导**：`call_agent` 的 `agent_name` 参数带枚举约束；挂载该工具时向系统提示词追加一段子 Agent 名单与使用时机；未注册名称的调用记录可排障日志。
4. **子 chat ID 长度保证**：子 chat ID 使用统一格式，固定 22 个字符，长度与父 chat ID、Agent 名、委派层数无关，始终不超过 `VARCHAR(64)`。

### 1.2 能力清单

- `tools: []` 或 `tool_choice: "none"` 的请求，本轮模型看不到任何工具；MCP 工具、`call_agent`、skill 能力均不生效。
- 未携带这些字段、或 `tools` 非空且 `tool_choice` 非 none 时，行为与现状一致。
- 任何 `event.Err` 结束本轮：Executor 写一条 `error` 事件并紧跟 `[DONE]`，ChatRecord `status=failed`。
- `agent_name` 的 JSON Schema 枚举已注册子 Agent 名。
- 挂载 `call_agent` 时，系统提示词末尾包含子 Agent 名单、description、何时使用/不使用、task 自带上下文的说明。
- 未注册名称的调用写 ERROR 日志，字段含 `agent_name`、可用名单、`parent_chat_id`、`session_id`。
- 子 chat ID 由 `memory.GenerateChatID()` 生成，格式 `{YYYYMMDDHHMMSSmmm}_{后缀}`，固定 22 个字符。

### 1.3 设计细节

#### 1.3.1 工具开关

- `chatRequest.Tools` 与 `ToolChoice` 保持 `json.RawMessage`。`parseChatRequest` 计算 `DisableTools`：`tools` 显式为空数组，或 `tool_choice` 为字符串 `"none"`。
- `agent.Task` 增加 `DisableTools bool`，由 handler 赋值。
- `Executor.Execute`：`DisableTools` 时不挂 `call_agent`、`EmitInternalEvents=false`；`EngineConfig` 增加同名开关。
- `Engine.Run`：禁用时工具列表为空、`Handlers` 为空（skill 中间件不注入）。系统提示词（GROOT.md / SESSION / 客户端 prompt）保持注入。
- 非空 `tools` 数组仍不注入客户端工具定义：Groot 的工具始终由服务端配置决定。

#### 1.3.2 错误终结

- 事件循环对 `event.Err` 只分两类：连接类前缀 `LLM 服务连接失败`，其余前缀 `Agent 执行失败`；两者都 `return fail(...)`。
- 移除 MCP 的 `tool_result` 下发分支、`runErrorMCPToolResult` / `runErrorContinue`、`extractToolCallID` / `formatMCPError` 及其测试。
- Executor 现有错误路径负责唯一 error 事件、`[DONE]` 与 `status=failed`。

#### 1.3.3 子 Agent 引导

- `CallAgentTool.Info`：`agent_name` 的 `schema.ParameterInfo.Enum = registry.Names()`。
- `SubAgentRegistry.BuildInstruction()` 返回一段 Markdown：名单（名称 + description）、使用时机、不使用时机、task 必须自带完整上下文；空注册表返回空串。
- `Executor` 挂载 `call_agent` 时把该段传给 `EngineConfig.SubAgentInstruction`；`buildSystemInstruction` 把它追加在客户端 prompt 之后（最后一段）。
- `InvokableRun` 未注册名称分支写 ERROR 日志（agent_name、available、parent_chat_id、session_id），再返回可纠正工具结果。

#### 1.3.4 子 chat ID 长度

- 子 chat ID 由 `memory.GenerateChatID()` 生成：17 位毫秒时间戳、分隔符 `_`、4 位 base36 后缀（`0-9a-z`），共 22 个字符。
- 长度固定，与父 chat ID 的长度、Agent 名、委派层数无关，`VARCHAR(64)` 的列宽始终够用。
- 子记录与父记录的关联由 `memory_chats.parent_chat_id`、`root_chat_id` 与 `agent_name` 表达。

## 二、迭代说明

### 2.1 相对上一版的差异

- 新增：请求级 `tools: []` / `tool_choice: "none"` 关闭工具。
- 调整：MCP 工具错误与未识别事件错误由"tool_result + 继续"改为"error 事件 + failed 落库"；移除对应的合成工具结果与解析 helper。
- 新增：`agent_name` 枚举、子 Agent 调度提示段、未注册名称的排障日志。
- 调整：子 chat ID 对超长父 ID 使用摘要前缀，保证 ≤64。
- 文档：README、TEST_CASES 同步；统计数字按实际测试函数数更新。

### 2.2 2026-12-04 chat_id 统一格式

详见 [chat_id 统一格式与会话内主键设计文档](2026-12-04-chat-id-unification-design.md)。

- 调整：子 chat ID 由 `GenerateChildChatID` 生成的 `{父ID}_{9}_{4}_{名称}` 调整为 `memory.GenerateChatID()` 生成的统一格式，固定 22 个字符。
- 移除：`GenerateChildChatID`，以及超长父 ID 时用 `p` + 16 位十六进制摘要替代父前缀的规则；长度保证由固定长度的格式本身提供。

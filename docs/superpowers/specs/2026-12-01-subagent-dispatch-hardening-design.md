# 子 Agent 调度加固设计

> **已被取代（2026-12-03）**：本文基于 `SubAgentRegistry`、`CallAgentTool` 与 `subagents/` 的旧实现。统一 Agent 机制沿用其中的部分加固规则，但标识符、目录与挂载条件以 [统一 Agent 机制设计文档](2026-12-03-unified-agent-design.md) 为准；本文仅作历史记录。

| 属性 | 内容 |
|------|------|
| 日期 | 2026-12-01 |
| 状态 | 已被统一 Agent 机制取代（历史） |

## 一、功能设计

### 1.1 功能概述

子 Agent 调度是主 Agent 通过 `call_agent` 工具把独立任务委派给 `{GROOT_HOME}/subagents/{name}` 下已注册子 Agent 的能力。本设计规定三件事：

1. **工具的可见性由注册表内容决定**：只有存在可调度的子 Agent 时，主 Agent 才持有 `call_agent`。
2. **工具内可纠正的失败以工具结果返回**：模型能从失败中恢复（名称错误、task 超长、子 Agent 构建或执行失败、子 Agent 超时），这类信息作为 `call_agent` 的返回值进入 ReAct 循环，模型可据此换名称、缩短任务或直接回答。
3. **不可继续的运行失败使本轮失败**：eino 的工具节点错误会终止本轮 ReAct 图，此时本轮必须向调用方发出 error 事件，并以 `failed` 状态落库，不再伪装成完成。

### 1.2 能力清单

- 主 Agent 仅在注册表非空时挂载 `call_agent`（编排模式）。
- `/tools` 的 `_builtin` 合成分组与主 Agent 的实际挂载保持一致：注册表为空时不出现。
- `call_agent` 对以下失败返回描述性工具结果（`error == nil`），结果中包含可用子 Agent 名单与下一步建议：
  - `agent_name` 未注册；
  - `task` 超过长度上限；
  - 子 Agent 现场构建失败（模型配置不可用等）；
  - 子 Agent 执行失败或执行超时。
- 父任务上下文被取消时，`call_agent` 仍返回 error：调用方已消失，没有可供模型恢复的循环。
- `call_agent` 的失败仍写入子 Agent 的 `ChatRecord`，`Status="failed"`，`Error` 保留原始原因。
- 引擎事件循环收到 `NodeRunError` 时终止本轮：返回错误，由 Executor 写出唯一的 error 事件，`memory_chats.status="failed"`。

### 1.3 设计细节

#### 1.3.1 挂载条件

`SubAgentRegistry` 新增 `HasEntries() bool`（读锁下判断 `len(entries) > 0`）。`Executor.Execute` 仅在 `shouldMountCallAgent(reg)` 为真时构造 `CallAgentTool` 并设置 `EmitInternalEvents=true`；`/tools` 处理器使用同一个 `HasEntries()` 判断是否输出 `_builtin` 分组。

空注册表不挂载的理由：eino 的工具错误不会转换成 tool result 回灌给模型，而是终止整轮图（见 1.3.2）。没有可调度目标时暴露一个"派活"工具，只会诱发模型编造子 Agent 名并把整轮对话带崩。

#### 1.3.2 工具错误的两种语义

eino `compose.ToolsNode` 在工具返回 Go error 时以 `failed to stream tool call <id>: <err>` 终止节点，上层包成 `[NodeRunError]`，模型看不到该错误。因此 `call_agent` 区分两类失败：

| 失败 | 返回 | 理由 |
|------|------|------|
| 名称未注册、task 超长、子 Agent 构建失败、子 Agent 执行失败/超时 | 描述性字符串，`error=nil` | 模型可据此纠正或改为直接回答；ReAct 循环继续 |
| 父 ctx 取消/超时；入参不是合法 JSON | error | 没有可恢复的后续步骤（父调用方已结束，或入参已损坏） |

结果消息固定格式（便于测试与排障）：

- 未注册：`未知的子 Agent "<name>"。当前可用的子 Agent：a、b。请从可用列表中选择；若都不合适，请直接完成用户请求，不要再次调用 call_agent。`
- 未注册且注册表为空：`未知的子 Agent "<name>"。当前没有可用的子 Agent，请直接完成用户请求，不要调用 call_agent。`
- task 超长：`task 长度超过 <max> 字符上限（实际 <n> 字符），请缩短后重试。`
- 构建失败：`子 Agent "<name>" 当前不可用：<err>。请尝试其他子 Agent，或直接完成用户请求。`
- 执行失败/超时：`子 Agent "<name>" 执行失败：<err>。你可以简化 task 后重试、换用其他子 Agent，或直接完成用户请求。`

构建失败与执行失败路径都必须调用 `tokenAccumulators.PopChild`，并在 `memory != nil` 时写入子 Agent ChatRecord，避免累加项泄漏与失败不可见。

#### 1.3.3 运行失败的传播

引擎把 `classifyRunError` 的结果映射为 `runErrorAction`：

| 分类 | 动作 |
|------|------|
| `runErrMCP` | 以 `mcp_tool` 的 tool_result 下发给客户端，继续 |
| `runErrFatalConn` | 终止本轮，`LLM 服务连接失败: <err>` |
| `runErrAgentFailed`（其他 `NodeRunError`） | 终止本轮，`Agent 执行失败: <err>` |
| `runErrIgnored` | 仅记录日志，继续 |

终止路径复用 Executor 现有的错误处理：写 error 事件、紧跟 `[DONE]`，ChatRecord 以 `failed` 落库。原先把 `NodeRunError` 包成 `agent_error` 的 tool_result 下发给客户端的做法与 `AgentErrorToolName` 常量一并移除：它没有把错误交给模型，还让失败被记录成 `completed`。

## 二、迭代说明

### 2.1 相对 v3.8 的差异

- 移除：空注册表仍挂载 `call_agent` 的行为；`NodeRunError` 以 `agent_error` tool_result 下发并继续的行为；`AgentErrorToolName` 常量。
- 调整：主 Agent 挂载条件改为"注册表非空"；`/tools` 的 `_builtin` 分组同步；`call_agent` 的可纠正失败由 Go error 改为工具结果；`runErrRecoverable` 更名为 `runErrAgentFailed`，语义由"继续"改为"终止并落库 failed"。
- 修正：原设计 §4.1"工具仍然可见，LLM 调用返回错误后会停止尝试"与 §4.5"ChatModelAgent 会将工具错误转换为 tool result 文本提供给 LLM"在 eino v0.9.23 下不成立，以本设计的 1.3.2/1.3.3 为准。
- 暂不包含（后续迭代）：`agent_name` 枚举约束；挂载时向系统提示词注入子 Agent 调度说明；JSON 入参错误的回灌；MCP 工具错误路径的语义调整；`call_agent` 失败日志补充。

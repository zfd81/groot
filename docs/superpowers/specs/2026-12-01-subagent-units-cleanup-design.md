# 子 Agent 计量与遗留清理设计

> **已被取代（2026-12-03）**：本文基于 `SubAgentRegistry`、`CallAgentTool` 与 `subagents/` 的旧实现。统一 Agent 机制沿用其中的部分加固规则，但标识符、目录与挂载条件以 [统一 Agent 机制设计文档](2026-12-03-unified-agent-design.md) 为准；本文仅作历史记录。

| 属性 | 内容 |
|------|------|
| 日期 | 2026-12-01 |
| 状态 | 已被统一 Agent 机制取代（历史） |

## 一、功能设计

### 1.1 功能概述

本设计统一子 Agent 调度链路里的长度计量口径与名称上限，并保持测试与文档同实现一致：

1. **长度按字符计**：`call_agent` 的 `task` 上限、子 Agent 返回结果上限都按 Unicode 码点（字符）计量，截断不破坏 UTF-8 编码。中文、日文等场景下"字符"与"字节"的差异会直接决定配置值是否可用。
2. **子 Agent 名称有上限**：子 Agent 名最多 31 个字符，这是 Agent 的命名规则。名称超过上限时，注册阶段跳过并报错，UI 创建阶段直接拒绝，让配置问题在源头显性化。
3. **测试与文档一致**：Web 端与 Python 系统测试按当前工具结果约定渲染和断言；本模块的测试用例点汇总到 `tests/TEST_CASES.md`。

### 1.2 能力清单

- `call_agent` 的 `task` 长度上限按字符（码点）判断，错误文案中的"实际 N 字符"是真实字符数。
- 子 Agent 返回结果超过上限时按字符截断，截断结果始终是合法 UTF-8；警告文案给出字符数。
- 子 Agent 目录名超过 31 个字符时，启动扫描跳过该目录并记 ERROR 日志。
- 通过 Web 文件面板创建子 Agent 时，名称超过 31 个字符返回 `ErrInvalid`（HTTP 400）。
- 子 Agent 名称上限只约束"agent"类型；skill / mcp 名称使用 64 字符上限。
- Web 对话面板与 Python 系统测试按当前工具结果约定渲染与断言，不含 `agent_error` 专用分支。
- `tests/TEST_CASES.md` 包含本模块的单元测试点与系统测试期望。

### 1.3 设计细节

#### 1.3.1 字符计量

- 计量单位：Unicode 码点（Go `rune`）。PostgreSQL / MySQL 的 `VARCHAR(n)` 按字符计数，与之一致。
- `task` 检查：`utf8.RuneCountInString(task) > max_task_length` 时返回可纠正的工具结果，文案带字符上限与实际字符数。
- 结果截断：先以字节长度做快速短路（字节数不超过上限时字符数必然不超过），超过后再转 `[]rune` 按字符截断；警告横幅中的"原始长度 / 显示前 N"均为字符数。
- 截断函数保持纯函数，便于单测直接覆盖中文边界。

#### 1.3.2 子 Agent 名称长度

子 Agent 名最多 31 个字符（Unicode 码点）。这是 Agent 的命名规则，由常量 `memory.MaxChildAgentNameLen` 定义，在 Agent 注册与 Web 文件面板创建时校验。

- 常量：`memory.MaxChildAgentNameLen = 31`，定义在 `internal/memory/idgen.go`。
- 启动扫描：`scanSubAgentDirs` 在"与主 Agent 同名"检查之后，跳过 `utf8.RuneCountInString(name) > MaxChildAgentNameLen` 的目录并记 ERROR（与其它非法目录一致，不阻断启动）。
- UI 创建：`webfiles.Scaffold` 在现有名称正则之后，对 `kind == "agent"` 额外检查名称长度；超限返回 `ErrInvalid`。skill / mcp 不受影响。

#### 1.3.3 测试与文档

- `web/src/components/chat/TranscriptStep.vue`：按当前工具结果约定渲染，不含 `agent_error` 专用判断与标签分支。
- `web/src/i18n/messages/{en,zh-cn}.ts`：文案中不含 `transcript.agentError`。
- `web/src/stores/chat.ts`：注释描述"无 tool_call_id 时新建工具步"的当前行为。
- `tests/python/conftest.py`：要求每个 `tool_result` 都对应先前的 `tool_calls`。
- `tests/TEST_CASES.md`：2.21.3 以"`groot init` 创建空 GROOT.md"为前提，task 超限期望按字符数表述，并包含空注册表、未注册名称、子 Agent 失败、`NodeRunError` 终止、名称超长、CJK 计量等用例；提供 1.20 单元测试汇总。

## 二、迭代说明

### 2.1 相对上一版的差异

- 调整：`call_agent` 的 `task` 上限与结果截断由字节改为字符；超限文案中的长度改为字符数。
- 调整：子 Agent 名称新增 31 字符上限（启动扫描跳过、UI 创建拒绝）；skill / mcp 名称上限不变。
- 移除：Web 端与 Python 测试中的 `agent_error` 特殊处理（该事件约定已在上一次迭代移除）。
- 修正：`tests/TEST_CASES.md` 中关于 GROOT.md 调度引导段、task 超限行为的过期描述，并补齐测试用例汇总。
- 不变：OpenAI 兼容层对 `tools` / `tool_choice` 的处理、MCP 工具错误路径、子 Agent 调度提示词注入均不在本次范围。

### 2.2 2026-12-04 chat_id 统一格式

详见 [chat_id 统一格式与会话内主键设计文档](2026-12-04-chat-id-unification-design.md)。

- 调整：31 个字符的上限此前由子 `chat_id` 的列宽推导而来（`{17 位父 chatID}_{9 位时间}_{4 位随机}_{agentName}` 的固定部分占 33 个字符，`VARCHAR(64)` 留给名称 31 个字符）。子 `chat_id` 调整为统一格式后不再包含 Agent 名，该上限成为独立的命名规则，数值与校验位置不变。
- 移除：功能设计中由 `chat_id` 列宽推导上限的算式，以及「不在 `GenerateChildChatID` 内截断名称」的论述；`GenerateChildChatID` 已删除。

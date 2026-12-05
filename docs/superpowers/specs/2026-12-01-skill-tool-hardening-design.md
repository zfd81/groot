# Skill 工具加固设计

> **已被取代（2026-12-03）**：本文基于 `SubAgentRegistry`、`CallAgentTool` 与 `subagents/` 的旧实现。统一 Agent 机制沿用其中的部分加固规则，但标识符、目录与挂载条件以 [统一 Agent 机制设计文档](2026-12-03-unified-agent-design.md) 为准；本文仅作历史记录。

| 属性 | 内容 |
|------|------|
| 日期 | 2026-12-01 |
| 状态 | 已被统一 Agent 机制取代（历史） |

## 一、功能设计

### 1.1 功能概述

Groot 的 skill 能力通过 eino skill 中间件提供一个 `skill` 工具。本设计让该工具与实际安装的 Skill 保持一致，并保证模型给出错误或臆造的名称时不会终止整轮对话：

1. **描述真实**：工具描述与系统提示只列出当前实际存在的 Skill；没有 Skill 时明确说明"当前没有可用 Skill"。
2. **参数受约束**：`skill` 参数带 JSON Schema 枚举，取值来自当前 Skill 名单。
3. **未知名称可纠正**：调用不存在的 Skill 时返回一段可纠正的工具结果（列出可用名称），模型可以继续回答；不会产生 `NodeRunError`。
4. **主 Agent 与子 Agent 一致**：两者使用同一套中间件构建逻辑，子 Agent 的 Skill 名单同样被枚举与校验。

### 1.2 能力清单

- 有 Skill 时：工具描述包含每个 Skill 的名称与描述，并明确"只能使用以下名称"。
- 无 Skill 时：工具描述说明没有可用 Skill，并建议直接回答；调用该工具返回同样的提示，不报错。
- `skill` 参数的枚举等于当前 Skill 名单（名单为空时不设置枚举）。
- 调用未知名称：返回"Skill 不存在，可用：…"的工具结果，当前轮继续。
- 调用已知名称：行为与现有 Skill 加载一致（内容原样返回/按 frontmatter 执行）。
- 运行期新增 Skill：下一次模型调用即可在描述/枚举中看到（中间件保持挂载，名单动态扫描）。

### 1.3 设计细节

#### 1.3.1 中间件构建

新增 `agent.BuildSkillMiddleware(ctx, backend)`：

- `backend == nil` 时返回 `(nil, nil)`。
- 用 `gracefulSkillBackend` 包装原 backend：
  - `List` 原样委托。
  - `Get` 先 `List` 校验名称：存在则委托原 `Get`；不存在则返回一个合成 `Skill`（`Name` 为请求名，`Content` 为纠正提示），错误为 `nil`。
- 配置项：
  - `CustomSystemPrompt`：沿用现有 Groot 提示；名单为空时返回空串。
  - `CustomToolDescription`：名单非空时列出 `- 名称: 描述` 并声明只能使用这些名称；名单为空时说明没有可用 Skill、不要调用此工具。
  - `CustomToolParams`：把 `defaults["skill"].Enum` 设为名单（名单为空时不设置），并覆盖 `defaults["skill"].Desc`：名单非空时为 `Skill 名称，只能取下面枚举中的值`，名单为空时为 `当前没有可用的 Skill，不要调用此工具`，避免残留 eino 默认的 `pdf`/`xlsx` 示例描述。

#### 1.3.2 接入点

- `cmd/groot/main.go`：用 `agent.BuildSkillMiddleware` 替换直接的 `einoskill.NewMiddleware` 与内联 `CustomSystemPrompt`。
- `internal/agent/subagent_registry.go`：子 Agent 解析时用同一函数构建 `SkillMW`。
- `internal/agent/executor.go` Solo 模式：优先复用 `entry.SkillMW`；为空时用 `BuildSkillMiddleware(entry.SkillBK)`，不再直接使用 eino 默认配置。

#### 1.3.3 提示文案

未知名称的工具结果：

- 名单为空：`Skill "<name>" 不存在。当前没有可用的 Skill，请直接回答，不要再次调用此工具。`
- 名单非空：`Skill "<name>" 不存在。可用 Skill：a、b。请从列表中选择；若都不匹配，请直接回答。`

## 二、迭代说明

### 2.1 相对上一版的差异

- 新增：`agent.BuildSkillMiddleware` 统一主/子 Agent 的 skill 中间件构建。
- 调整：skill 工具描述改为真实名单；无 Skill 时明确说明；参数增加枚举。
- 调整：未知 Skill 由 error 改为可纠正的工具结果，不再触发 `NodeRunError` 终止本轮。
- 不变：已知 Skill 的加载、fork/inline 语义与前端展示保持不变。

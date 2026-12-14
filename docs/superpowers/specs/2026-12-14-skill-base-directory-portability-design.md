# Skill 目录便携化设计文档

| 属性 | 内容 |
|------|------|
| 日期 | 2026-12-14 |
| 状态 | 实施中 |

## 一、功能设计

### 1.1 功能概述

Groot 的 `skill` 工具把 Skill 的完整指令作为工具结果返回给模型，并附带一条 Base directory，供模型把 Skill 指令中的相对路径（如 `scripts/run.py`）解析为可访问路径。

本功能让这条 Base directory 以**便携形式**呈现：位于用户家目录下写作 `~/...`，位于 Groot 工作目录下写作 `$GROOT_HOME/...`。宿主机绝对路径（含操作系统用户名与安装目录布局）不出现在模型上下文、SSE 事件、OpenAI 兼容接口响应以及前端对话记录中的任何位置，同时保留模型解析相对路径所需的信息。

### 1.2 能力清单

- **家目录下的 Skill**：Base directory 写作 `~/<相对路径>`，例如 `~/.groot/agents/researcher/skills/web-research`。
- **不在家目录、但在 Groot 工作目录下的 Skill**：Base directory 写作 `$GROOT_HOME/<相对路径>`。
- **无法归入上述两类根目录的目录**：省略 Base directory 行，不输出宿主机绝对路径。
- **Skill 目录未知**（例如调用不存在的 Skill 时由中间件合成的纠正结果）：省略 Base directory 行，只保留启动行与指令正文。
- **相对路径原样保留**：Backend 给出的 Base directory 本身是相对路径时原样输出，不做改写。
- **工具描述提示**：skill 工具的描述说明 Base directory 可能以 `~` 或 `$GROOT_HOME` 开头，模型据此展开。
- **格式稳定**：启动行、Base directory 行、空行、Skill 正文的四段结构与原有一致，模型侧提示词无需调整。

### 1.3 设计细节

#### 1.3.1 结果文本构建

`BuildSkillMiddleware` 在 eino skill 中间件的 `BuildContent` 钩子上接管工具结果文本，由 `skillToolContent` 生成：

```
Launching skill: <名称>
Base directory for this skill: <便携目录>

<Skill 正文>
```

没有可用目录时（目录为空或无法便携化），省略 `Base directory` 行，正文前保留一个空行。

#### 1.3.2 便携化规则

`portableSkillDir(dir, userHome, grootHome)` 的判定顺序：

1. `dir` 为空 → 返回空串。
2. `dir` 不是绝对路径 → 返回 `filepath.ToSlash(dir)`。
3. `dir` 位于用户家目录下 → 返回 `~/<相对路径>`。
4. `dir` 位于 Groot 工作目录下 → 返回 `$GROOT_HOME/<相对路径>`。
5. 其余情况 → 返回空串。

「位于某目录下」用 `filepath.Rel` 判定：相对结果不得为 `..` 或以 `../` 开头，`..` 与 `..foo` 这类同前缀目录不会被误判。

#### 1.3.3 根目录来源

- **用户家目录**：`os.UserHomeDir()`；取不到时视为空，跳过家目录规则。
- **Groot 工作目录**：`GROOT_HOME` 环境变量优先；未设置时为 `<用户家目录>/.groot`，与 `cmd.GetDefaultHome` 的解析一致。

#### 1.3.4 工具描述

skill 工具描述的收尾提示在原有「相对路径按 Base directory 转为绝对路径」之后，补充说明 Base directory 可能以 `~`（用户家目录）或 `$GROOT_HOME`（Groot 工作目录）开头。

#### 1.3.5 安全性

宿主机绝对路径只在 `portableSkillDir` 内部参与比较，不进入返回值；无法便携化时宁可少给模型一个路径，也不降级输出绝对路径。该函数是纯函数，根目录由参数注入，便于单元测试覆盖各类边界。

## 二、迭代说明

### 2.1 与上一版差异

- 新增：`BuildContent` 钩子接管 skill 工具结果文本，`skillToolContent` 与 `portableSkillDir` 负责格式化与便携化。
- 调整：Base directory 由宿主机绝对路径改为 `~/...` 或 `$GROOT_HOME/...`；无法便携化时省略该行。
- 调整：调用不存在的 Skill 时不再输出空的 `Base directory` 行。
- 调整：skill 工具描述补充 `~` 与 `$GROOT_HOME` 前缀说明。
- 不变：Skill 名单、参数枚举、未知 Skill 的纠正提示、Skill 正文内容与整体四段格式。

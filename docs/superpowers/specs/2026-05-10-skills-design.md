# groot Skills 设计文档

## 一、功能设计

### 1.1 功能概述

Skills 是 Groot 的核心扩展机制，允许用户通过 Markdown 文件定义自定义技能，从而扩展 Agent 的能力边界。

- **声明式定义**：通过 SKILL.md 文件以自然语言描述技能，无需编写代码
- **自动注册**：启动时为每个 Agent 挂载 `skill` 工具，调用时实时扫描其 `skills/` 目录
- **热插拔**：运行时动态添加、修改、删除 Skills，无需重启服务
- **渐进披露**：Agent 先看到 Skill 概览（名称 + 描述），按需加载完整指令内容
- **Web 管理**：通过 Web 工作台的文件面板与新建向导管理各 Agent 的 `skills/` 目录
- **多 Agent 隔离**：每个 Agent 各自拥有独立的 Skills 目录与后端

Skills 基于 eino 框架（[`github.com/cloudwego/eino/adk/middlewares/skill`](../../../go.mod)）的 skill 中间件实现，属于 Intelligence Layer（智能层）：

```
Agent → ChatModelAgentMiddleware（skill 中间件）
  ├── System Prompt 注入：列出可用 Skill 概览（`groot` 使用自定义 Markdown 表格）
  └── skill 工具注册：Agent 按需调用加载完整 SKILL.md
```

### 1.2 核心原则

- **声明式定义**：Skill 通过 Markdown 文件定义，无需编写代码，降低扩展门槛
- **文件即接口**：每个 Skill 一个目录，目录下放 SKILL.md，结构简单直观
- **热插拔优先**：eino Backend 无缓存设计，每次调用实时读取文件系统，Skills 变更即时生效
- **框架复用**：Skill 加载、解析、注册均由 eino 框架提供，Groot 只做目录管理与符号链接支持

### 1.3 目录结构

#### 源码目录

| 路径 | 说明 |
|------|------|
| [`cmd/groot/main.go`](../../../cmd/groot/main.go) | 程序入口：加载 Agent 注册表，各 Agent 各自构建 Skills 后端与中间件 |
| [`internal/agent/agent_registry.go`](../../../internal/agent/agent_registry.go) | 启动时扫描 `agents/`，为每个 Agent 构建独立的 Skill Backend 与 Middleware |
| [`internal/agent/agent_build.go`](../../../internal/agent/agent_build.go) | 装配时挂载该 Agent 的 skill 中间件 |
| [`internal/api/handler/skills.go`](../../../internal/api/handler/skills.go) | `GET /web/skills` API 处理器，按 `X-Agent-Name` 选择 Agent，省略时取 `groot` |
| [`internal/api/types/types.go`](../../../internal/api/types/types.go) | `SkillsResponse` / `SkillInfo` 类型定义 |
| [`internal/filesystem/symlink_backend.go`](../../../internal/filesystem/symlink_backend.go) | 包装 eino local backend，使 Glob 跟随符号链接，支持以软链方式安装 Skill |

#### 数据目录

每个 Agent 的 Skills 目录固定为 `{GROOT_HOME}/agents/<agent>/skills/`：

```
{GROOT_HOME}/
└── agents/
    ├── groot/
    │   ├── agent.md
    │   └── skills/               # groot 专属
    │       ├── pdf_analyzer/
    │       │   └── SKILL.md
    │       └── code_generator/
    │           └── SKILL.md
    └── researcher/
        ├── agent.md
        └── skills/               # researcher 专属
            └── web_search/
                └── SKILL.md
```

每个一级子目录下的 `SKILL.md` 即为一个 Skill 定义，eino 框架只扫描一级子目录。`groot init` 与新建 Agent 向导会创建 `skills/` 目录；目录不存在或为空即视为该 Agent 没有 Skill。

### 1.4 Skill 定义格式

遵循 Claude Code 官方标准（YAML frontmatter + Markdown），frontmatter 字段由 eino 框架解析。

#### SKILL.md 结构

```markdown
---
name: skill_name
description: "技能描述，用于 Agent 工具列表展示"
context: fork              # 可选，执行模式
agent: default             # 可选，指定执行 Agent
model: gpt-4o              # 可选，指定执行模型
---

# Skill 标题

技能的详细指令和说明内容...
```

#### Frontmatter 字段说明

字段定义见 eino 的 `FrontMatter` 结构。

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `name` | string | 是 | Skill 名称（全局唯一） |
| `description` | string | 是 | Skill 描述，用于 Agent 工具列表展示 |
| `context` | string | 否 | 执行模式：空（inline，默认）/ `fork`（新 Agent 不带历史）/ `fork_with_context`（新 Agent 带历史） |
| `agent` | string | 否 | 指定执行此 Skill 的 Agent 名称，空则使用默认 Agent |
| `model` | string | 否 | 指定执行此 Skill 的 LLM 模型名称，空则使用默认模型 |

`description` 字段支持带引号和不带引号两种写法，由 eino 框架解析时去除两侧的引号。

### 1.5 加载与注册

Skills 的加载、解析、注册由 eino 框架的 `skill` 中间件完成。Groot 只负责目录管理、符号链接支持以及为 `groot` 自定义 System Prompt 的渲染。

#### Agent 初始化流程（[`internal/agent/agent_registry.go`](../../../internal/agent/agent_registry.go)）

```
启动时扫描 {GROOT_HOME}/agents/
  └── 对每个 <agent>/
      ├── os.MkdirAll(agents/<agent>/skills)
      ├── local.NewBackend                                  # eino 提供的本地文件系统后端
      ├── filesystem.NewSymlinkBackend(localBackend)        # 包装：让 Glob 跟随符号链接
      ├── einoskill.NewBackendFromFilesystem
      │     BaseDir = {GROOT_HOME}/agents/<agent>/skills
      ├── einoskill.NewMiddleware
      │     Backend = skillBackend
      │     CustomSystemPrompt = 仅 groot 渲染 "## 可用 Skill" Markdown 表格
      └── log "Skills 加载完成 agent=<name> count=N dir=..."
```

注入的 System Prompt 形如：

```
## 可用 Skill

以下 Skill 提供专业能力和结构化工作流程。当用户请求与某个 Skill 描述匹配时，
必须使用 `skill` 工具加载完整指令后执行。

| Skill | 描述 |
|-------|------|
| **<name>** | <description> |
...

**重要**：以上仅为概要，完整操作指令需通过 `skill("<名称>")` 工具获取。
匹配到 Skill 时必须先加载再执行，不要跳过。
```

`skillBackend.List` 出错或返回空时，`CustomSystemPrompt` 直接返回空字符串，不向 Prompt 注入任何内容。

#### 每个 Agent 的 Skill 资源

`AgentEntry` 保存该 Agent 的 Skill 资源：

- `SkillBK`：该 Agent 的 Skill Backend，供 `/web/skills` 查询元数据
- `SkillMW`：该 Agent 的 skill 中间件，装配时挂载

`AgentEntry.Build` 在每次执行装配时把 `SkillMW` 加入中间件列表；顶层执行与被委派执行走同一条装配路径，不存在按 Agent 类型分叉的挂载逻辑。MCP 或 Skill 构建失败的非 `groot` Agent 跳过并记 ERROR；`groot` 的构建失败时以空工具集加载，保证默认入口可用。

#### 渐进披露与执行流程

Skill 中间件通过两个层面将 Skills 暴露给 Agent：

1. **System Prompt 注入**：`BeforeAgent` 阶段注入当前可用的 Skills 概览（`groot` 是自定义 Markdown 表格，其他 Agent 是 eino 默认渲染），使 Agent 知道有哪些 Skill 可用
2. **skill 工具注册**：注册一个名为 `skill` 的工具，Agent 调用 `skill("<名称>")` 时，中间件从 Backend 加载完整的 SKILL.md 内容返回给 Agent

```
Agent 收到用户消息
  │
  ├── BeforeAgent: System Prompt ⇐ 可用 Skill 概览
  ├── Agent 识别到匹配的 Skill → 调用 skill("pdf_analyzer")
  │     │
  │     ├── skillTool.Info(): 调用 Backend.List() 获取最新 Skill 列表
  │     └── skillTool.InvokableRun(): 调用 Backend.Get("pdf_analyzer")
  │           │
  │           ├── inline 模式（默认）: 返回 SKILL.md 完整内容
  │           ├── fork 模式: 创建独立 Agent 执行，不带历史消息
  │           └── fork_with_context 模式: 创建独立 Agent 执行，带历史消息
  │
  └── Agent 根据 Skill 指令执行任务
```

#### eino Backend 接口

Groot 直接使用 eino 提供的 `Backend` 接口（无自定义实现）：

```go
type Backend interface {
    List(ctx context.Context) ([]FrontMatter, error)  // 列出所有 Skill 元数据
    Get(ctx context.Context, name string) (Skill, error)  // 获取完整 Skill
}
```

`einoskill.NewBackendFromFilesystem` 返回的实现 **无缓存设计**：每次 `List()` / `Get()` 调用都会重新扫描目录、读取文件。这意味着 Skills 变更后，下一次 Agent 调用 `skill` 工具时即生效，无需重启服务。

#### 符号链接支持（[`internal/filesystem/symlink_backend.go`](../../../internal/filesystem/symlink_backend.go)）

`SymlinkBackend` 包装 eino 的 `local` 文件系统后端，重写 `GlobInfo` 使其在遍历 `{skillsDir}/*/SKILL.md` 时跟随目录级别的符号链接，其余方法直接转发给被包装的 backend。这使得 Skill 既可以拷贝安装，也可以以 `ln -s` 软链方式接入。

### 1.6 热插拔机制

Skills 热插拔由 eino Backend 天然支持，无需额外组件。

`filesystemBackend` 不缓存任何数据，`List()` 和 `Get()` 每次都实时扫描 `{skillsDir}/*/SKILL.md`。因此 Skills 的增/删/改在下一次 Agent 调用 `skill` 工具时自动生效，无需重启服务，无需配置开关。

> 热插拔是 eino Backend 无缓存设计的自然结果，不是独立功能。

### 1.7 管理方式（Web 工作台）

Skill 的增删改通过 Web 工作台完成，不提供独立的 CLI 子命令：

- 文件面板直接编辑 `agents/{name}/skills/{skill}/` 下的文件、新建或删除 Skill 目录。保存后下一次请求即生效（见 1.6）。
- 新建向导（`kind=skill`）在指定 Agent 的 `skills/` 下创建 Skill 目录与模板；`agent` 参数省略时取 `groot`。
- 集群同步以 Skill 目录为最小单位，`agents/{name}/skills/{skill}/` 下的单个文件不可单独推送或拉取（见 [sync 设计](2026-06-08-sync-design.md)）。

Skill 目录的结构与管理方式无关：一个一级子目录即一个 Skill，`SKILL.md` 为其定义。

### 1.8 API 端点

`GET /web/skills` 返回指定 Agent 的 Skill 列表，请求头 `X-Agent-Name` 省略时取 `groot`，详细约定见 [`SkillsHandler`](../../../internal/api/handler/skills.go)：

- 名称命中注册表：返回该 Agent 的 `SkillBK` 列表
- 名称未命中注册表：返回 400 `unknown_agent`
- 后端为 nil 或 `List` 出错：降级返回 `200 + 空数组`，并通过日志记录原因

响应类型（[`internal/api/types/types.go`](../../../internal/api/types/types.go)）：

```go
type SkillsResponse struct {
    Skills []SkillInfo `json:"skills"`
    Total  int         `json:"total"`
}

type SkillInfo struct {
    Name        string `json:"name"`
    Description string `json:"description"`
}
```

> 完整 API 路由、Schema 见 [API 设计文档](2026-05-16-api-design.md)。Skills 热插拔基于 eino Backend 的无缓存设计，无需额外配置。

### 1.9 Skill 示例

#### pdf_analyzer（inline 模式）

```markdown
---
name: pdf_analyzer
description: "分析PDF文档内容，提取关键信息并生成结构化摘要报告"
---

# PDF 文档分析

你是一个专业的PDF文档分析助手。

## 执行步骤

1. 使用 groot_file_read 内置工具按文件名读取 PDF 附件
2. 提取文档的关键内容和结构
3. 根据文档类型生成相应的结构化摘要
4. 输出结构化的分析结果

## 输出格式

{
  "document_type": "文档类型",
  "title": "文档标题",
  "key_points": ["关键要点"],
  "summary": "详细摘要",
  "recommendations": ["建议"]
}
```

#### report_generator（fork 模式）

使用 `context: fork` 创建独立 Agent 执行，不带父 Agent 的历史消息：

```markdown
---
name: report_generator
description: "综合分析多种来源的资料，生成完整的分析报告"
context: fork
agent: default
---

# 报告生成

你是一个报告生成助手，可调用其他 Skills 完成综合分析。

## 执行步骤

1. 分析用户提供的资料类型
2. 根据资料类型调用相应的分析 Skills
3. 整合各 Skills 的分析结果
4. 生成结构化的综合报告
5. 使用 file_operations.file_write 保存报告
```

### 1.10 测试

API Handler 测试见 [`internal/api/handler/skills_test.go`](../../../internal/api/handler/skills_test.go)，符号链接后端测试见 [`internal/filesystem/symlink_backend_test.go`](../../../internal/filesystem/symlink_backend_test.go)，Scaffold 的 Skill 创建测试见 [`internal/webfiles/scaffold_test.go`](../../../internal/webfiles/scaffold_test.go)。

#### API Handler 测试要点

| 测试项 | 验证内容 |
|--------|----------|
| `X-Agent-Name` 不存在 | 返回 400 + `unknown_agent` |
| 未传 `X-Agent-Name` | 返回 `groot` 的 Skill 列表 |
| `X-Agent-Name = <已注册 Agent>` | 返回该 Agent 的 Skill 列表 |
| 后端为 nil | 返回 `200 + 空 SkillsResponse` |
| 后端 `List` 报错 | 降级返回 `200 + 空 SkillsResponse` |

## 二、迭代说明

### 2.1 与上一版差异

- **新增**：子 Agent 专属 Skills 目录与后端的描述（`{GROOT_HOME}/subagents/<name>/skills/`、`buildSubAgentEntry`、`SubAgentEntry.SkillBK/SkillMW`）
- **新增**：Executor 在 Solo 模式下基于子 Agent `SkillBK` 临时构建中间件并降级处理失败的说明
- **新增**：主 Agent 的 `CustomSystemPrompt` 渲染细节（"## 可用 Skill" Markdown 表格 + 重要提示）
- **新增**：`SymlinkBackend` 的角色与 `GlobInfo` 重写说明，并加入到源码目录表
- **新增**：`GET /skills` 通过 `X-Agent-Name` 选择主/子 Agent 后端、降级与日志策略，并把响应类型从外链补回文档
- **新增**：CLI `list` 输出末尾的汇总行规则、列宽下界以及描述按 rune 截断的细节
- **新增**：CLI 错误处理表的具体错误文案、`-h` / `--help` 行为、文件权限保留方式
- **新增**：API Handler 测试要点
- **调整**：源码目录从 ASCII 树改为表格 + 仓库链接，覆盖更全（增加 `subagent_registry.go`、`executor.go`、`symlink_backend.go`）
- **调整**：将「概述 / 核心原则 / 目录结构 / Skill 定义 / 加载与注册 / 热插拔 / CLI / 示例 / 测试」收纳到第一章「功能设计」，按项目设计文档结构规范分章节
- **移除**：原文中「Groot 使用 eino 提供的 `Backend` 接口，实现为 `filesystemBackend`」的说法（仓库内并无名为 `filesystemBackend` 的自定义实现，全部走 eino 框架）
- **移除**：错误处理表中重复的「未知子命令」条目（已合并为单条带具体文案）
- **移除**：散落在文末的孤立行 `internal/cmd/skills_test.go — CLI 参数解析测试`（已并入测试章节并补充链接）

### 2.2 统一 Agent 机制（2026-12-03）

详见 [统一 Agent 机制设计文档](2026-12-03-unified-agent-design.md)。

- **调整**：Skill 目录由 `{GROOT_HOME}/skills`（主 Agent）与 `{GROOT_HOME}/subagents/<name>/skills`（子 Agent）统一为 `{GROOT_HOME}/agents/<name>/skills`。
- **调整**：Skill Backend 与中间件由 `AgentRegistry` 为每个 Agent 构建，`AgentEntry.Build` 装配时按执行者挂载；移除 `SubAgentEntry.SkillBK/SkillMW` 与 Executor 的 Solo 分支。
- **调整**：`GET /skills` 改为 `GET /web/skills`，`X-Agent-Name` 省略时取 `groot`。
- **移除**：`groot skills list/install/uninstall` 子命令；Skill 的增删改由 Web 工作台文件面板与新建向导完成。

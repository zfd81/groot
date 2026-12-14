# 工作空间资源管理与目录权限设计文档

> 位置：`docs/superpowers/specs/2026-12-13-workspace-resource-import-design.md`
> 日期：2026-12-13

## 一、功能设计

### 1.1 功能概述

工作空间面板头部按资源类型分为 Skill、MCP、Agent、Plugin 四组入口，每组提供「新建」与「上传」两项操作。新建按固定模板生成资源骨架；上传把本地已有的资源目录或 MCP 配置文件纳入 Groot home（`~/.groot`，或 `GROOT_HOME` 指向的目录）下的固定位置。

上传的落点由资源类型决定，使用者只需要选择本地资源与（Skill / MCP 的）所属 Agent，不需要了解 `agents/<agent>/skills` 这类目录布局。服务端在发布前校验资源形态与名称，校验不通过或目标已存在时整批拒绝，不产生只导入了一半的资源。

文件树同时按目录用途收敛操作入口：`agents`、`agents/groot`、`plugins` 是系统目录，只提供配置同步；除默认 Agent 外的每个 Agent 目录提供重命名、同步与删除；每个插件目录提供重命名、上传文件、上传目录与删除。Plugin 的基础设施目录（`.sdk`、`.venv`、`_template`）完全不可见。

Python 插件目录纳入配置同步，`plugins` 目录的差异、推送与拉取与其他资源一样通过同步对话框完成。

该能力解决的问题：

- 资源落点分散在 `agents/`、`plugins/` 的固定层级中，手工放置容易放错位置或写错名称。
- 从别处拿来的 Skill、Agent、Plugin 目录可能缺少入口文件（`SKILL.md`、`agent.md`、`app/main.py`），直接放进工作目录后资源不可用，且错误往往要到重启后才暴露。
- 系统目录与基础设施目录需要稳定的操作边界，避免误删、误改导致 Agent 或插件运行时失效。
- Cluster / 数据库模式下，插件代码与配置需要像 Agent 资源一样在节点间共享。

### 1.2 能力清单

| 能力 | 说明 |
|---|---|
| 四组入口 | 头部按 Skill / MCP / Agent / Plugin 分组，每组一个图标，点开菜单选择「新建」或「上传」 |
| 插件入口可见性 | home 根下存在 `plugins` 目录时显示 Plugin 组；不存在（未运行 `groot plugins init`）时只显示前三组 |
| 新建 | 按模板生成 Skill、MCP、Agent、Plugin 的骨架 |
| 上传 Skill | 选择本地目录，导入到 `agents/<agent>/skills/<目录名>/` |
| 上传 MCP | 选择本地 `.json` 文件，导入到 `agents/<agent>/mcp/<文件名>.json` |
| 上传 Agent | 选择本地目录，导入到 `agents/<目录名>/` |
| 上传 Plugin | 选择本地目录，导入到 `plugins/<目录名>/` |
| 归属选择 | Skill / MCP 的上传与新建都提供「所属 Agent」下拉，默认 `groot` |
| 形态校验 | 入口文件、frontmatter、JSON 结构与名称规则在发布前校验 |
| 冲突拒绝 | 目标已存在时整批拒绝，不覆盖 |
| 暂存发布 | 资源先写入目标父目录下的暂存位置，校验通过后原子占位目标名并迁入 |
| 完成后定位 | 上传成功后展开目标目录链并刷新文件树 |
| 生效提示 | Skill 即时生效；MCP、Agent、Plugin 提示重启服务后生效 |
| 系统目录 | `agents`、`agents/groot`、`plugins` 只提供配置同步 |
| Agent 目录 | 非默认 Agent 目录提供重命名、配置同步、递归删除 |
| 插件目录 | 每个插件目录提供重命名、上传文件、上传目录、递归删除 |
| 锁定目录 | `plugins/.sdk`、`plugins/.venv`、`plugins/_template` 及其内容完全不可见 |
| 插件同步 | `plugins` 参与配置同步；插件代码在拉取后重启服务生效 |

### 1.3 界面设计

#### 1.3.1 头部入口

```
┌──────────────────────────────────────────────────┐
│ 工作空间   ⚡▾  🔧▾  🤖▾  🧩▾        ⇅   ⛶   ▢  │
└──────────────────────────────────────────────────┘
    点 ⚡ → ┌ 新建 Skill  ┐
            └ 上传 Skill… ┘
```

- 四个图标依次对应 Skill（实心闪电 `BoltIcon.vue`）、MCP（实心扳手 `WrenchIcon.vue`）、Agent（🤖 emoji）、Plugin（🧩 emoji，15px，与 🤖 同字号）。图标尺寸、按钮尺寸与悬浮态使用 `.head-icon`。
- home 根列表中没有 `plugins` 目录（或它不是目录）时，Plugin 组整体不渲染；其余三组不受影响。目录在面板使用过程中被创建或删除时，下一次刷新根列表即更新可见性。
- 每个按钮右下角有一个 7px 的 `▾` 角标，提示点击后有菜单；角标透明度 0.5，不参与布局。
- 点击图标打开菜单，菜单两项：`新建 <类型>`、`上传 <类型>…`（省略号表示会打开文件/目录选择）。
- 悬浮提示使用 `el-tooltip`（`show-after` 200ms，向下弹出），内容为 `Skill 资源` / `MCP 资源` / `Agent 资源` / `Plugin 资源`。
- 浏览器不支持目录选择（`'webkitdirectory' in HTMLInputElement.prototype` 为 false，主要是移动端）时，Skill / Agent / Plugin 的菜单只保留「新建」，隐藏「上传」；MCP 的「上传」（文件选择）不受影响。
- 面板宽度拖到最小时（280px），标题文字允许收缩并显示省略号（`min-width: 0; flex-shrink: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap`），资源按钮与右侧的同步、全屏、收起按钮保持完整可见。
- 同步、全屏、收起按钮的位置与行为不变。

#### 1.3.2 新建对话框

`ScaffoldDialog.vue` 覆盖四种资源：

| 类型 | 字段 | 名称规则 | 生成内容 | 创建后 |
|---|---|---|---|---|
| Skill | 所属 Agent、名称 | 字母开头，仅字母、数字、下划线、连字符，≤64 字符 | `agents/<agent>/skills/<名称>/SKILL.md` | 打开 SKILL.md 编辑 |
| MCP | 所属 Agent、名称 | 同上 | `agents/<agent>/mcp/<名称>.json` | 打开 json 编辑，提示重启 |
| Agent | 名称 | 同上，≤31 字符，不能是 `groot`（大小写不敏感） | `agents/<名称>/agent.md` + `mcp/`、`skills/` | 打开 agent.md 编辑，提示重启 |
| Plugin | 名称 | 小写字母或数字开头，仅小写字母、数字、下划线、连字符，不能是保留名 `healthz` | `plugins/<名称>/app/__init__.py`、`app/main.py`、`requirements.txt` | 打开 app/main.py 编辑，提示重启 |

- Plugin 新建不提供「所属 Agent」字段。
- Plugin 新建要求 `plugins/` 目录已存在（`groot plugins init` 创建）。打开对话框时读取 `plugins/` 列表，失败则显示「插件目录不存在，请先运行 groot plugins init」，并禁用创建按钮。
- Plugin 名称不满足规则时，内联提示「插件名只能包含小写字母、数字、下划线和连字符，且以小写字母或数字开头」；保留名提示「healthz 是保留名称」。
- 新建 Plugin 的权限点使用全局配置：`plugins/plugin.yaml` 中未配置该插件时默认为 `all`。插件自身的 `requirements.txt` 只随目录创建，不由本功能安装依赖；依赖安装通过 `groot plugins` 提供的共享环境完成。

#### 1.3.3 上传对话框

四类上传共用一个 `ImportDialog.vue`，按类型切换标题、选择器与校验提示：

```
┌─ 上传 Skill ─────────────────────────────┐
│ 所属 Agent   [ groot（默认 Agent）    ▾ ] │
│ 资源目录     [ 选择目录… ]                 │
│              my-skill · 12 个文件          │
│ ⚠ 所选目录根下没有 SKILL.md，不是有效的 Skill │
│                          [取消]  [上传]   │
└──────────────────────────────────────────┘
```

- 字段：
  - 所属 Agent（仅 Skill / MCP）：下拉选择，首项为 `groot（默认 Agent）`，其余为 `agents/` 下的一级目录；默认选中打开对话框时正在预览或编辑的文件所属 Agent，不在任何 Agent 内时默认 `groot`。
  - 资源选择：
    - Skill / Agent / Plugin：按钮「选择目录…」，使用 `webkitdirectory multiple`。
    - MCP：按钮「选择文件…」，`accept=".json,application/json"`。
  - 选择后显示摘要：资源名与文件数（MCP 显示文件名）。
- 上传按钮在选择完成且本地校验通过前禁用。提交中按钮显示加载态与「正在上传…」；一次导入只有一个请求，因此不显示逐文件进度。
- 本地校验（即时反馈，服务端仍会完整复验）：
  - 名称规则（见 1.3.4）。
  - Skill：目录根下存在 `SKILL.md`。
  - Agent：目录根下存在 `agent.md`。
  - Plugin：目录根下存在 `app/__init__.py`、`app/main.py`、`requirements.txt`。
  - MCP：扩展名为 `.json`；按文本读取后在浏览器内 `JSON.parse` 成功，且 `name` 字段非空。
  - 文件数 ≤ 500、单文件 ≤ 20MB、合计 ≤ 64MB。
  - 任意相对路径段以 `.` 开头的文件在前端过滤，不参与计数与上传。
  - `__pycache__` 目录、`*.pyc` 文件在前端过滤；Plugin 目录根下的 `models/` 同样过滤（运行资产，与同步的排除规则一致）。选择 Plugin 时提示这些路径不会上传。
  - 过滤后没有任何文件时提示「所选目录没有可上传的文件」。
- 服务端返回的名称规则错误、冲突与形态错误以 `ElMessage.error` 显示服务端给出的具体原因。
- 上传成功后关闭对话框；不自动打开编辑器，资源在文件树中展开定位（见 1.3.5）。

#### 1.3.4 上传规则

| 类型 | 本地选择 | 目标位置 | 资源名来源 | 必需内容 |
|---|---|---|---|---|
| Skill | 目录 | `agents/<agent>/skills/<名称>/` | 所选目录名 | 根下 `SKILL.md`，frontmatter 可解析且 `name` 非空 |
| MCP | `.json` 文件 | `agents/<agent>/mcp/<名称>.json` | 文件名去掉 `.json` | JSON 可解析、`name` 非空、`error_policy` / 超时字段合法、`type` 与连接字段符合活动状态的要求 |
| Agent | 目录 | `agents/<名称>/` | 所选目录名 | 根下 `agent.md`，严格定义可解析且 `description` 非空 |
| Plugin | 目录 | `plugins/<名称>/` | 所选目录名 | 根下 `app/__init__.py`、`app/main.py`、`requirements.txt` |

名称规则：

| 类型 | 规则 |
|---|---|
| Skill / MCP | `^[A-Za-z][A-Za-z0-9_-]{0,63}$`（与新建一致） |
| Agent | `^[A-Za-z][A-Za-z0-9_-]{0,63}$`，≤31 字符，不能是 `groot`（大小写不敏感） |
| Plugin | `^[a-z0-9][a-z0-9_-]*$`，不能是 `healthz`，不能与已有插件重名（`-` 与 `_` 换算后相同也算重名） |

Agent 目录导入后在目标目录内补齐空的 `mcp/` 与 `skills/` 子目录（若所选目录没有），与新建 Agent 的形态一致。

Skill 的目录名与 `SKILL.md` 的 frontmatter `name` 不要求相同：加载器以 frontmatter 的 `name` 作为技能标识，目录名只决定落点。MCP 配置同理：文件名决定落点，配置内的 `name` 是运行时标识，两者可以不同。

运行时标识在所属 Agent 内必须唯一：导入时扫描该 Agent 已有的 Skill frontmatter `name` 与 MCP 配置 `name`，与本次导入的标识重复时拒绝（409），避免加载器按标识取第一个匹配项造成遮蔽。已有文件中解析失败的不参与比较。

#### 1.3.5 完成后的定位与提示

- 上传成功后：关闭对话框，向 `files.expandedKeys` 追加目标目录链并刷新文件树。
  - Skill / MCP：`agents`、`agents/<agent>`、`agents/<agent>/skills` 或 `agents/<agent>/mcp`
  - Agent：`agents`、`agents/<名称>`
  - Plugin：`plugins`、`plugins/<名称>`、`plugins/<名称>/app`
- 新建成功后：展开目录链并把主文件载入编辑弹窗。
- 成功提示：
  - Skill：「已上传」。
  - MCP / Agent / Plugin：「已上传，重启服务后生效」。
  - 新建 Plugin：「创建成功，重启服务后生效」。

#### 1.3.6 文件树行菜单

行菜单只列出对条目可用的操作；不可用的项不出现。目录的完整菜单：

| 路径 | 行菜单 |
|---|---|
| `agents`（系统目录） | 同步此项 |
| `agents/groot`（系统目录，默认 Agent） | 同步此项 |
| `agents/<name>`（非默认 Agent） | 重命名 / 同步此项 / 删除 |
| `agents/<name>/mcp` | 上传文件 / 同步此项 |
| `agents/<name>/skills` | 同步此项 |
| `agents/<name>/skills/<skill>`（skill 目录本身） | 重命名 / 上传文件 / 同步此项 / 删除 |
| skill 目录内的子目录 | 重命名 / 上传文件 / 删除 |
| `plugins`（系统目录） | 同步此项 |
| `plugins/<name>`（插件目录） | 重命名 / 上传文件 / 上传目录 / 删除 |
| `plugins/<name>` 下的子目录 | 重命名 / 上传文件 / 上传目录 / 删除 |
| `plugins/.sdk`、`plugins/.venv`、`plugins/_template` 及内部 | 不显示 |
| 其他一级目录（如 `logs`） | 保持现状 |

- 「同步此项」只在同步功能启用且路径可同步时出现（见 1.4.11）。
- 非默认 Agent 目录的「删除」是整目录递归删除，确认文案写明将删除其全部 skill 与 MCP 配置。
- 插件目录的「删除」是整目录递归删除，确认文案写明将删除整个插件目录且不可恢复；重启服务后生效。
- 插件目录的「重命名」「上传文件」「上传目录」成功后提示「重启服务后生效」。
- 插件目录的「重命名」只接受合法的插件名，且不能与其他插件重名（`-`/`_` 换算后相同也算重名）。
- 普通目录的「删除」只允许空目录；文件行提供重命名、下载、删除。
- Agent 定义文件 `agent.md` 的行菜单只有下载；文件可编辑但不可重命名、不可删除。
- 「上传文件」用于放入或补回单个文件，不做资源形态校验；资源目录的整目录导入由头部入口承担。
- 「上传目录」只在插件目录及其子目录出现。

#### 1.3.7 系统目录与锁定目录

- `agents`、`agents/groot`、`plugins` 是系统目录：不可重命名、不可删除、不可上传，只提供配置同步。
- `agents/<name>`（非默认 Agent）是 Agent 资源目录：可重命名、可递归删除、可同步；不接受上传。
- `plugins/<name>` 是可维护的插件目录：可重命名、可递归删除、可上传文件与目录；不提供单插件同步入口，插件同步从 `plugins` 目录发起。
- `plugins/.sdk`、`plugins/.venv`、`plugins/_template` 是插件基础设施：从文件树与所有接口中完全隐藏，直接访问返回 404，不参与同步。

### 1.4 后端设计

#### 1.4.1 路由

`internal/api/handler/files.go` 提供导入接口与新建接口：

```
POST /web/files/scaffold   {kind: skill|mcp|agent|plugin, name, agent?}
POST /web/files/import     multipart：kind、agent?、按文件分部的表单字段
```

上传与同步使用以下路由：`POST /web/files/upload`、`POST /web/files/upload/prepare`、`POST /web/sync/*`。全部位于 `/web` 分组，由 WebSession 中间件保护。

#### 1.4.2 导入请求格式

multipart 表单字段：

| 字段 | 说明 |
|---|---|
| `kind` | `skill` / `mcp` / `agent` / `plugin` |
| `agent` | 仅 Skill / MCP：所属 Agent 名；缺省或空取默认 Agent `groot` |
| 其余字段 | 每个文件一个表单分部，字段名为该文件相对路径经 `encodeURIComponent` 编码后的字符串，分部内容为该文件 |

示例（上传名为 `pdf-tools` 的 Skill 目录）：

```
kind=skill
agent=groot
pdf-tools%2FSKILL.md      → <SKILL.md 内容>
pdf-tools%2Fscripts%2Fextract.py → <extract.py 内容>
```

服务端对字段名做 `url.PathUnescape`，解码失败按 400 处理。

#### 1.4.3 处理流程

`webfiles.Service.Import(kind, agent, files)` 接收与 HTTP 无关的文件集合（相对路径、大小、打开函数），处理流程：

1. 校验 `kind`；校验文件数（1–500）。
2. 解码后的相对路径逐段校验（见 1.4.5），过滤运行资产排除项（见 1.4.5），并确定资源名：
   - Skill / Agent / Plugin：所有路径的首段必须相同，该段即资源名；后续段构成目录内结构。
   - MCP：必须正好一个文件，路径为单段 `<名称>.json`。
3. 按类型校验名称规则。
4. Skill / MCP 校验所属 Agent：取默认 Agent（`agent` 为空时），`agents/<agent>` 必须存在且是目录；目标父目录 `agents/<agent>/skills`、`agents/<agent>/mcp` 允许尚不存在，由导入按需创建（`MkdirAll`）。Agent / Plugin 的父目录 `agents`、`plugins` 必须已存在，`plugins` 不存在时返回 `ErrPluginsNotInitialized`。
5. 校验必需文件在提交的文件集合中存在（大小写与路径段完全一致）。
6. 校验每个文件大小与合计大小。
7. Skill / MCP 校验运行时标识唯一性（见 1.3.4），重复时返回 409。
8. 解析目标位置（复用 `Resolver.Resolve` 的路径安全规则），目标已存在时快速返回 409；真正的冲突判定由第 12 步的原子占位完成。
9. 清理目标父目录下超过 24 小时的 `.groot-import-*` 暂存目录（上一次进程崩溃的残留），本次新建的暂存目录不受影响。
10. 在目标父目录下创建暂存位置 `.groot-import-<随机>/`：
    - 目录类：在暂存目录内写出一份完整的 `<名称>/` 子树。
    - MCP：在暂存目录内写出 `<名称>.json`。
    逐个写入文件，中间目录按需创建；任一步失败即删除暂存目录并返回错误。
11. 在暂存位置上做内容校验（Skill frontmatter、Agent 严格定义、MCP JSON，见 1.4.5）。
12. 原子占位目标名称：
    - 目录类：`os.Mkdir(target, 0755)`。
    - MCP：`os.OpenFile(target, O_WRONLY|O_CREATE|O_EXCL, 0644)`。
    目标已存在（含并发导入先占位）返回 409，删除暂存目录。
13. 发布内容：
    - 目录类：把暂存目录内的内容逐个 `os.Rename` 进已占位的目标目录。Skill 的 `SKILL.md`、Agent 的 `agent.md` 最后移动；Plugin 先移动其余条目与 `app/__init__.py`、`requirements.txt`，最后移动 `app/main.py`。Agent 发布后补齐空的 `mcp/`、`skills/`。
    - MCP：把已校验的暂存文件内容写入占位的目标文件。
    任一步失败即删除已占位的目标与暂存目录并返回错误。
14. 删除暂存目录，返回 `{"status":"success","path":"<目标相对路径>"}`。

目标相对路径：

| 类型 | 返回路径 |
|---|---|
| Skill | `agents/<agent>/skills/<名称>` |
| MCP | `agents/<agent>/mcp/<名称>.json` |
| Agent | `agents/<名称>` |
| Plugin | `plugins/<名称>` |

#### 1.4.4 新建 Plugin

`Scaffold("plugin", name, agent)`：

- `agent` 必须为空，否则 400（Plugin 不归属某个 Agent）。
- 名称规则见 1.3.4 的 Plugin 行。
- `plugins/` 必须先存在；否则返回 400，原因「插件目录不存在，请先运行 groot plugins init」。
- 名称格式由 `plugin.ValidPluginName` 判定，不通过返回 400（`ImportError` 给出具体原因）。
- 格式合法后调用 `plugin.ValidateNewPluginName` 判定重名与保留名；失败返回 409。随后调用 `plugin.CreatePlugin(plugin.PluginsDir(home), name)` 生成骨架；调用失败时若目标已存在返回 409，其余返回 500。
- 返回 `{"status":"success","path":"plugins/<名称>/app/main.py"}`。
- 生成失败时清理由 `CreatePlugin` 自身负责（先写临时目录再改名）；本层不留下半成品。

#### 1.4.5 校验细节

**统一路径规则**（对每个相对路径的每一段）：

- 非空，不等于 `.` / `..`，不以 `.` 开头，不以 `.` 或空格结尾；
- 不含路径分隔符、控制字符与 Windows 保留字符 `: * ? " < > |`；
- 单段不超过 255 字节；
- 其余字符（下划线、数字、Unicode、空格、加号等）允许，与单文件上传的名称规则一致。

**导入排除项**：`__pycache__/`、`*.pyc` 与插件根下的 `models/` 不参与导入；前端过滤，服务端对显式提交的这些路径返回 400。排除项不计入文件数与大小限制。同步侧的对应排除范围更窄：`__pycache__/` 与 `*.pyc` 仅在 `plugins` 下排除，`models/` 也只针对插件根。

**Skill**：读取根下 `SKILL.md`，要求以 `---` 开头、存在闭合 `---`，闭合前的 YAML 可解析为对象，`name` 非空。校验逻辑与 `eino` skill 加载器的 frontmatter 要求一致，避免一个坏文件让该 Agent 的技能列表整体降级。

**Agent**：读取根下 `agent.md`，按非默认 Agent 的严格规则解析：必须存在合法 frontmatter，`description` 非空。复用 `internal/agent` 导出的定义校验函数，规则与启动加载一致。

**MCP**：按 `mcp.MCPConfig` 解析 JSON，要求 `name` 非空、`MCPConfig.Validate()` 通过，且 `type` 必须是 `stdio` / `sse` / `streamable_http` 之一。`isActive=true` 时，`stdio` 要求 `command` 非空，`sse` / `streamable_http` 要求 `baseUrl` 非空；`isActive=false` 的配置只校验 `type`，`command` / `baseUrl` 允许为空，与新建模板一致。这些条件与 `mcp.Manager` 构建客户端的实际要求对齐，避免导入成功却在重启后加载失败。

**Plugin**：名称通过 `plugin.ValidPluginName`（匹配 `^[a-z0-9][a-z0-9_-]*$` 且不是 `healthz`）；与已有插件重名（含 `-`/`_` 换算后相同）或目标已存在时返回 409。

#### 1.4.6 冲突、暂存与发布

- 不覆盖：目标名称通过 `Mkdir` / `O_CREATE|O_EXCL` 原子占位；已存在（含并发导入先占位）返回 409，不写入任何内容。不依赖 `os.Rename` 覆盖语义，各平台行为一致。
- 暂存隔离：文件先写在目标父目录下的 `.groot-import-<随机>/` 中，校验通过后才进入目标。暂存目录对扫描器不可见：
  - Skill 扫描 `skills/*/SKILL.md` 只匹配一层，暂存内容在 `.groot-import-<随机>/<名称>/` 内，不会命中；
  - MCP 的 `LoadAll` 只读 `mcp/` 下的直接 `.json` 文件，暂存内容是目录；
  - Plugin 发现跳过 `.` 开头的目录；
  - Agent 注册表忽略 `agents/` 下 `.` 开头的目录。
- 发布顺序：目标目录占位成功后，内容逐条迁入；Skill 的清单 `SKILL.md`、Agent 的 `agent.md`、Plugin 的 `app/main.py` 最后迁入。对持续扫描的加载器而言，资源在清单出现前不可见，出现时其余文件已就位。
- 请求失败（校验失败、冲突、写入错误）会删除暂存目录与已占位的目标，不留下半成品。
- 进程在发布过程中被强制终止时，可能留下已占位的部分目标或 `.groot-import-*` 暂存目录。暂存目录在下一次同父目录导入时按 24 小时阈值清理；部分目标需要人工确认后删除（清单最后迁入，未完成的目标不会被 Skill / Agent / Plugin 加载器当作有效资源）。
- 按需创建的父目录（如 `agents/<agent>/mcp`）在导入失败时保留：它是结构性目录，面板中既不可删除也不可改名。
- 与单文件上传一致，不做暂存之外的清理：失败时不改动父目录中的其他内容。

#### 1.4.7 限制

| 限制 | 值 | 执行方 |
|---|---|---|
| 单批文件数 | ≤ 500 | 前端提示 + 服务端拒绝 |
| 单文件大小 | ≤ 20MB（`MaxUploadSize`） | 前端提示 + 服务端拒绝 |
| 单批合计大小 | ≤ 64MB | 前端提示 + 服务端拒绝 |
| 请求体大小 | ≤ 200MB（服务端硬上限） | 框架 |
| 隐藏文件 | 相对路径任一段以 `.` 开头的一律不导入 | 前端过滤 + 服务端拒绝 |
| 空目录 | 浏览器目录选择不上报空目录，导入结果不保留空目录（Agent 的 `mcp/`、`skills/` 由服务端补齐） | 设计约束 |

返回码：单文件超过 20MB 与合计超过 64MB 返回 413（`file_too_large`）；文件数超过 500 返回 400（`invalid_request`，`message` 给出数量与上限）。

#### 1.4.8 错误响应

面向用户的错误来源有两类：

- `webfiles.ImportError{Status int, Code, Reason string}`：形态、名称、必需文件、运行时标识冲突等校验失败。`Status` 缺省 400，`Code` 缺省 `invalid_request`；冲突类错误使用 409 / `exists`。`message` 使用 `Reason`。
- `webfiles.ErrPluginsNotInitialized`：`plugins/` 不存在，映射为 400，`message` 为「插件目录不存在，请先运行 groot plugins init」，`code` 为 `plugins_not_initialized`。

其余错误的映射：

| 错误 | HTTP | code / message |
|---|---|---|
| `ErrExists` | 409 | `exists` / 同名文件或目录已存在 |
| `ErrNotFound` | 404 | `not_found` / 文件或目录不存在 |
| `ErrTooLarge` | 413 | `file_too_large` |
| `ErrForbidden` | 403 | `insufficient_permissions` |
| `ErrInvalid` | 400 | `invalid_request` / 参数非法 |
| 其他 | 500 | `internal_error` |

#### 1.4.9 隐藏与上传许可

**隐藏规则**（`Resolver.Hidden`，列表过滤 + 直接访问 404）：

| 路径 | 说明 |
|---|---|
| home 根下 `groot.db*` | 数据库文件 |
| 任意目录下的 `.DS_Store` | Finder 元数据，仅列表过滤 |
| `plugins/.sdk`、`plugins/.venv`、`plugins/_template` 及其全部内容 | 插件基础设施，完全不可见 |
| 任意层级的 `.groot-import-*` 目录及其内容 | 导入暂存位置，对外不可见 |

导入自身通过解析后的父目录绝对路径直接创建、改名与清理暂存位置，不经过 `Resolver.Hidden`，隐藏规则不妨碍导入流程。暂存位置同样不参与配置同步。

**上传许可**：

| 上传类型 | 允许的目标目录 |
|---|---|
| 单文件 | `agents/<name>/mcp`、`agents/<name>/skills/<skill>` 及其子目录、`plugins/<name>` 及其子目录、`logs` 等非系统一级目录 |
| 目录（`upload/prepare` + 带 `relpath` 的逐文件上传） | 仅 `plugins/<name>` 及其子目录 |

- 拒绝：home 根、`agents`、任一 `agents/<name>`、`agents/<name>/skills`、`plugins`、隐藏路径。
- 单文件上传与目录上传使用不同的许可判定（`CanUploadFile` / `CanUploadDir`）；带多段 `relpath` 的上传按目录上传判定。
- 目标条目本身仍受只读与隐藏规则约束。

#### 1.4.10 重命名与删除规则

| 路径 | 重命名 | 删除 |
|---|---|---|
| home 一级目录（`agents`、`plugins`、`logs` 等） | 禁止 | 禁止 |
| `agents/groot`、`agents/groot/agent.md` | 禁止 | 禁止 |
| `agents/<name>`（非默认 Agent） | 允许，新名字须是合法 Agent 名 | 允许，整目录递归删除 |
| `agents/<name>/agent.md`（任意 Agent） | 禁止 | 禁止 |
| `agents/<name>/mcp`、`agents/<name>/skills` | 禁止 | 禁止 |
| `plugins/<name>`（插件目录） | 允许，新名字须是合法插件名且不与其他插件重名 | 允许，整目录递归删除 |
| `plugins/<name>` 的子目录与文件 | 允许（通用规则） | 空目录或文件允许；非空目录 409 |
| `plugins/.sdk`、`.venv`、`_template` 及内部 | 404 | 404 |

- 任一 Agent 的定义文件 `agents/<name>/agent.md` 不可重命名、不可删除；文件内容可编辑，保存后重启服务生效。
- 插件目录改名的名称校验与导入一致：`plugin.ValidPluginName` 且与已有插件不重名（`-`/`_` 换算后相同也算重名）；校验时排除当前插件自身，因此允许只把 `-` 换成 `_`（或反向）的改名。
- 插件目录改名成功后，把 `plugins/plugin.yaml` 中 `permission:` 下对应的键迁移到新名称；删除成功后移除该键。迁移使用 `yaml.Node` 保留文件注释；文件不存在、没有对应键或解析失败时跳过并记日志，不阻断改名/删除（新名称的权限按默认 `all` 生效，重启后加载）。
- 插件目录与 Agent 目录的递归删除只对真实 home 下的真实目录生效；符号链接只移除链接本身。
- 递归删除插件目录在重启服务后生效；重启前插件进程仍持有已加载的代码。

#### 1.4.11 配置同步

`internal/sync` 的白名单为 `agents` + `plugins`：

- **同步范围**：`plugins` 作为类别目录，展开为其下直接子项（每个插件目录、`plugin.yaml`、`requirements.txt`）；同步对话框与文件树只从 `plugins` 目录发起插件同步，插件目录行不提供单插件同步入口。同步引擎本身接受 `plugins` 及其非排除子路径。
- **排除项**（不推送、不拉取、不参与差异）：
  - `plugins/.sdk`、`plugins/.venv`、`plugins/_template` 及其内容；
  - `plugins/<name>/models/` 及其内容（模型权重是节点本地的运行资产，体积大，不进数据库）；
  - `plugins/<name>/__pycache__/` 与 `*.pyc`（Python 生成的缓存）。
- **差异与推送**：与其他资源一致，按文件内容哈希比较；`plugins` 的变更在同步对话框中按目录树展示。
- **拉取**：把数据库内容写回本地插件目录；拉取完成后刷新文件树。插件代码与配置在重启服务后生效；插件依赖变更需要重新安装到共享虚拟环境。
- **重启提示**：`plugins` 下任何差异都标记为「重启服务后生效」。
- **启用条件**：与配置同步其余能力一致，仅在 MySQL/PostgreSQL 模式下可用；local 模式下同步入口不显示。
- **本地未初始化**：本地 `plugins` 目录不存在时，全量同步不包含 `plugins` 根，避免把数据库中的插件记录判为「远端多余」而在推送时删除；显式请求 `plugins` 范围返回 400（原因「插件目录不存在，请先运行 groot plugins init」）。`plugins` 目录存在即参与同步，不要求 `.venv` 已就绪。
- **路径校验**：`ValidateSyncPath` 对 `plugins` 应用白名单与插件排除目录的拒绝规则；`ResolveLocalPaths` 将 `plugins` 作为类别目录展开。

#### 1.4.12 生效时机

| 资源 | 生效时机 | 说明 |
|---|---|---|
| Skill | 下一次请求 | skill backend 每次列举时扫描目录 |
| MCP | 重启服务 | MCP 配置在 Agent 构建时加载 |
| Agent | 重启服务 | Agent 集合在启动时确定 |
| Plugin | 重启服务 | 插件在启动时发现；插件依赖需先安装到共享虚拟环境 |
| 插件同步拉取 | 重启服务 | 插件代码与配置在启动时加载 |

### 1.5 前端设计

#### 1.5.1 组件

`web/src/components/files/`：

| 组件 | 职责 |
|---|---|
| `FilePanel.vue` | 头部四组入口与菜单（Plugin 组按 `plugins` 目录可见性渲染）；打开新建 / 上传对话框；导入完成后的目录展开、刷新与提示 |
| `ScaffoldDialog.vue` | 新建四种资源的对话框（含 Plugin） |
| `ImportDialog.vue` | 上传四种资源的对话框：所属 Agent、资源选择、本地校验、单请求提交 |
| `agentOptions.ts` | 默认 Agent 常量、`loadAgentNames()`、`agentOfPath()`，供两个对话框与 `FilePanel` 共用 |
| `FileTree.vue` | 行菜单按 1.3.6 的矩阵收敛；插件目录保留上传文件与上传目录；根列表回填 `pluginsAvailable` |
| `agentPath.ts` | 上传许可、可同步路径、系统目录判定的前端镜像；`uploadNeedsRestart` 覆盖插件目录 |
| `files.ts` store | `pluginsAvailable` |

#### 1.5.2 API 与状态

- `api/files.ts`：`importResource(kind, agent, items: {path, file}[])` 构造 multipart，字段名为 `encodeURIComponent(path)`；走原生 `fetch`，错误解析与多部分上传一致。`upload` 与 `uploadPrepare` 继续用于单文件与目录上传。
- `files.ts` store：`pluginsAvailable` 由根列表（`list('')`）中是否存在 `plugins` 目录回填；文件树刷新时同步更新。
- Pinia store 不保存对话框状态：打开状态与所选文件为组件内部状态。
- i18n：`zh-cn.ts` / `en.ts` 的 `files.*` 包含四组入口、上传对话框、导入校验、插件同步与目录权限相关文案；`uploadDir*` 继续使用。

#### 1.5.3 样式

- 头部按钮使用 `.head-icon`；标题使用省略号收缩规则。
- `▾` 角标绝对定位在按钮右下角，不增加按钮宽度。
- 对话框使用 `ScaffoldDialog.vue` 的 `el-dialog`（380px、`align-center`、`append-to-body`）与表单项布局。

### 1.6 错误处理

- 本地校验失败：对话框内联提示，上传按钮禁用。
- 服务端校验失败：`ElMessage.error` 显示服务端 `message`；对话框保持打开，已选文件不丢失，用户可修正后重试。
- 冲突：提示目标已存在，由用户删除后重试（不提供覆盖开关）。
- 隐藏路径：列表不显示；直接操作按 404 处理。
- 401 由既有拦截跳转登录。
- 网络中断：提示操作失败，对话框保持打开。

### 1.7 测试设计

**Go 单元测试**（`internal/webfiles/import_test.go`、`service_test.go`、`scaffold_test.go`、`resolver_test.go`，`internal/api/handler/files_test.go`，`internal/sync/*_test.go`，`internal/agent/agent_registry_test.go`）：

- 四类导入成功：文件落点、目录结构、返回路径正确。
- Skill：缺 `SKILL.md`、frontmatter 缺失/未闭合/YAML 非法/`name` 为空分别拒绝。
- Agent：缺 `agent.md`、`description` 为空拒绝；成功时补齐 `mcp/`、`skills/`；名称 `groot`、超过 31 字符拒绝。
- MCP：非 `.json`、JSON 非法、缺 `name`、`error_policy` 非法、`type` 非法、活跃配置缺 `command`/`baseUrl` 分别拒绝。
- Plugin：缺任一必需文件拒绝；名称大写、下划线开头、保留名 `healthz` 拒绝；`-`/`_` 换算重名拒绝；`plugins/` 不存在返回 `ErrPluginsNotInitialized`。
- 路径安全：`..` 段、绝对路径、以 `.` 开头的段、含非法字符的段、非统一根段拒绝；符号链接逃逸由 Resolver 拒绝。
- 冲突：目标已存在返回 `ErrExists`，且不留下暂存位置；目标在预检查之后、占位之前被创建时返回 409。
- 限制：超过 500 个文件、单文件超过 20MB、合计超过 64MB 拒绝。
- 失败清理：内容校验失败后暂存目录不存在、目标位置不存在；占位后发布失败时已占位目标被删除。
- 暂存清理：超过 24 小时的 `.groot-import-*` 被清理，新暂存目录不受影响。
- 父目录补齐：`agents/<agent>/mcp` 缺失时导入自动创建；Agent 导入后补齐 `mcp/`、`skills/`。
- 运行时标识：Skill frontmatter `name` 或 MCP 配置 `name` 与已有资源重复时 409；已有文件解析失败时不参与比较。
- 隐藏目录：`plugins/.sdk`、`.venv`、`_template` 不出现在列表，直接 list/content/download/save/rename/delete/upload 均 404。
- 上传许可：单文件上传允许 mcp、skill 目录、插件目录；目录上传只允许插件目录；系统目录与 Agent 目录拒绝。
- 重命名与删除：非默认 Agent 目录可改名/递归删除；插件目录可改名（合法插件名）/递归删除；`agents`、`agents/groot`、`plugins`、基础设施目录拒绝；插件重名（含 `-`/`_` 换算）拒绝。
- Agent 定义文件：任一 `agents/<name>/agent.md` 的改名与删除都返回 403，内容保存保持可用。
- 新建 Plugin：模板文件齐全、返回路径正确、重名 409、`plugins/` 缺失 400。
- Handler：multipart 解析与字段名解码、错误信封（400/409/413）、`ImportError` 使用具体原因、`plugins_not_initialized` 映射。
- 同步：`plugins` 纳入白名单与类别展开；`ValidateSyncPath` 接受 `plugins`、拒绝基础设施目录；差异包含插件文件、排除 `.venv`/`.sdk`/`_template`/`models`/`__pycache__`/`*.pyc`；`needsRestart` 对插件路径为 true；拉取写回插件文件。
- 导入排除项：`__pycache__`、`*.pyc`、插件根 `models/` 被过滤；显式提交时 400。
- 暂存隐藏：`.groot-import-*` 不出现在列表，直接访问 404，不参与同步；导入自身仍可创建与改名。
- 插件权限迁移：改名迁移 `plugin.yaml` 的权限键（保留注释），删除移除键；配置缺失或损坏时操作成功且权限按默认值生效。
- 插件改名校验：允许 `-`/`_` 互换，仍拒绝与其他插件重名。
- 同步本地未初始化：`plugins` 不存在时全量同步不包含插件、显式范围返回 400，推送不删除远端插件记录。
- Agent 注册表：`agents/` 下 `.` 开头的目录不会被当作 Agent 加载。

**Python 系统测试**（`tests/python/test_files_api.py`，用户自行运行）：

- 四种导入的端到端用例；冲突、非法形态、限制。
- 系统目录、Agent 目录、插件目录的菜单相关接口行为（改名/删除/上传）。
- 隐藏目录不可见与直接访问 404。
- 插件同步端到端用例（数据库模式）。

**前端**：无单元测试框架；以 `vue-tsc` 类型检查与 `npm run build` 通过为验证，菜单矩阵、Plugin 图标可见性、上传对话框、窄宽度布局与导入流程由页面人工确认。

### 1.8 方案取舍

**头部交互**：

- A. 每组一个图标，点开菜单选择新建 / 上传（采用）。四组语义一致，头部在 280px 宽度下仍可用。
- B. 每组两个并排按钮。新建少一次点击，但 8 个按钮在最小宽度下溢出，需要缩小图标或换行。
- C. 四个新建图标 + 一个统一上传图标。上传入口与资源类型分离，与「每组都要新建和上传」不一致。

**导入机制**：

- A. 一个资源一个 multipart 请求，服务端写暂存位置、校验后原子占位并迁入（采用）。整批拒绝、无半成品，结构校验与测试都在服务端，且不依赖 `os.Rename` 的覆盖语义。
- B. 复用逐文件上传：设「按类型准备目标目录」接口，前端逐文件上传并做结构校验，最后再校验。可复用进度显示，但结构校验只能信任前端，失败会留下半成品。
- C. 纯前端编排，不设新接口。改动最小，但校验完全在前端，服务端无法阻止不完整资源，也难以做 Go 单元测试。

**范围取舍**：

- 上传目录只在插件目录保留；Agent 子树不提供目录上传。单文件上传按 1.4.9 的白名单执行。（采用）
- 系统目录与锁定目录的边界同时在前端菜单与服务端许可中实现，不只依赖界面隐藏。（采用）
- 导入不覆盖同名资源，冲突时由用户先删除。（采用）
- 上传成功后不自动打开编辑器，只展开定位；新建成功后打开编辑器。（采用）
- 插件同步排除模型权重与 Python 缓存，避免把节点本地的大文件推进数据库。（采用）
- 单插件不提供「同步此项」入口；插件同步从 `plugins` 目录发起。（采用，遵循操作能力清单）

### 1.9 影响面

| 位置 | 变化 |
|---|---|
| `internal/webfiles/import.go` | 导入实现 |
| `internal/webfiles/scaffold.go` | 支持 `kind=plugin` |
| `internal/webfiles/service.go` | 提供 `CanUploadFile` / `CanUploadDir` 判定；插件目录改名校验与递归删除 |
| `internal/webfiles/resolver.go` | `Hidden` 覆盖插件基础设施目录；上传许可按文件/目录拆分 |
| `internal/api/handler/files.go` | `Import` 接口；`Scaffold` 支持 Plugin；错误映射 |
| `internal/api/router.go` | `/files/import` 路由 |
| `internal/plugin/create.go` | `ValidPluginName`；插件改名校验（排除自身） |
| `internal/plugin/permission.go` | `plugin.yaml` 权限键迁移与移除 |
| `internal/agent/agent_definition.go` | 导出定义校验函数 |
| `internal/agent/agent_registry.go` | 忽略 `agents/` 下 `.` 开头的目录 |
| `internal/sync/resource.go` | 白名单包含 `plugins`；路径校验与排除规则 |
| `internal/sync/resolver.go` | `plugins` 作为类别目录展开 |
| `internal/sync/diff.go` / `ignore.go` | 插件排除项、`.groot-import-*` 与目录级跳过 |
| `internal/sync/sync.go` | 全量同步按本地 `plugins` 存在性裁剪范围 |
| `internal/sync/webview.go` | 插件路径标记重启生效 |
| `web/src/components/files/*` | 头部四组入口、`ImportDialog.vue`、`agentOptions.ts`、`ScaffoldDialog.vue` 支持四类资源、`FileTree.vue` 菜单矩阵、`agentPath.ts` 规则、store 的 `pluginsAvailable` |
| `web/src/api/files.ts`、`types.ts` | 导入调用 |
| i18n | 入口、上传、插件同步与权限文案 |
| `README.md` | 更新工作空间能力、目录权限、插件同步与上传规则 |
| `tests/python/test_files_api.py` | 更新接口覆盖，包含导入与插件同步用例 |
| `tests/TEST_CASES.md` | 补充本功能的测试点 |

## 二、迭代说明

### 2.1 与上一版差异

- 新增：头部 Plugin 入口，四类资源均可新建；Plugin 新建生成 `plugins/<名称>/` 骨架并打开 `app/main.py`。
- 新增：`plugins` 目录不存在（未运行 `groot plugins init`）时隐藏 Plugin 组，只显示 Skill / MCP / Agent。
- 新增：`POST /web/files/import` 导入接口，支持 Skill（目录）、MCP（`.json` 文件）、Agent（目录）、Plugin（目录）四种上传；服务端做名称、形态与必需文件校验，以暂存目录 + 原子占位发布。
- 新增：`ImportDialog.vue` 上传对话框与 `agentOptions.ts`；Skill / MCP 上传提供「所属 Agent」。
- 新增：`webfiles.ImportError`（可读原因）与 `ErrPluginsNotInitialized`（插件目录未初始化）两类错误映射。
- 新增：单批导入限制（500 文件、单文件 20MB、合计 64MB）、运行时标识唯一性校验，以及 Agent 导入后补齐 `mcp/`、`skills/` 空目录。
- 调整：头部三个新建按钮改为 Skill / MCP / Agent / Plugin 四组「图标 + 菜单」入口，菜单包含新建与上传；标题在窄面板下省略显示。
- 调整：`agents`、`agents/groot`、`plugins` 三个系统目录只保留「同步此项」；移除 `agents/groot` 与 `plugins` 的单文件上传、以及全部 Agent 目录的单文件上传。
- 调整：非默认 Agent 目录的行菜单为「重命名 / 同步此项 / 删除」，删除为整目录递归删除。
- 调整：任一 Agent 的定义文件 `agents/<name>/agent.md` 不可删除（改名此前已禁止）；文件内容仍可编辑，保存后重启生效，Agent 定义不会再因误删而丢失。
- 调整：插件目录的行菜单为「重命名 / 上传文件 / 上传目录 / 删除」，删除为整目录递归删除；插件目录改名使用插件名规则并检查重名。
- 调整：上传目录只在插件目录及其子目录提供；Agent 子树移除上传目录。`upload/prepare` 与带 `relpath` 的逐文件上传保留，仅服务于插件目录。
- 新增：`plugins/.sdk`、`plugins/.venv`、`plugins/_template` 及其全部内容完全隐藏；直接访问 404；不可编辑、上传、改名、删除、下载。
- 调整：Agent 注册表忽略 `agents/` 下 `.` 开头的目录；该规则同时用于导入暂存目录的隔离。
- 新增：配置同步白名单从 `agents` 扩展到 `agents` + `plugins`；`plugins` 行提供同步入口；同步排除插件基础设施、`models/`、`__pycache__/` 与 `*.pyc`；插件路径的差异标记为重启生效。
- 新增：插件目录改名/删除同步维护 `plugins/plugin.yaml` 的 `permission` 键（保留注释，失败不阻断操作）；允许只改变 `-`/`_` 归一化的改名。
- 新增：导入排除 `__pycache__`、`*.pyc` 与插件根 `models/`，与同步的排除规则一致。
- 新增：`.groot-import-*` 暂存目录对外隐藏并排除同步。
- 调整：本地没有 `plugins` 目录时，全量同步不包含插件资源，避免误删数据库中的插件记录。
- 新增：上传许可在服务端按文件/目录拆分；系统目录、Agent 目录与隐藏路径拒绝上传，与前端菜单一致。
- 文档：本设计文档描述新能力；`2026-09-13-file-panel-design.md` 中文件树菜单、上传规则与头部按钮相关内容同步更新并链接到本文档。

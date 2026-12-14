# 文件面板（Web 文件管理器）设计文档

> 位置：`docs/superpowers/specs/2026-09-13-file-panel-design.md`
> 日期：2026-09-13

## 一、功能设计

### 1.1 功能概述

文件面板是 Groot Web 对话界面中的文件管理器，让用户在不离开对话的情况下浏览、查看和管理 Groot home 目录（`~/.groot`，或 `GROOT_HOME` 指向的目录）中的内容。

它解决的问题：Groot 的全部 Agent 定义、Skill 与 MCP 配置以文件形式存放在 home 目录的 `agents/<name>/` 下，Python 插件存放在 `plugins/<name>/` 下，只能通过终端或本地文件管理器修改；文件面板把这些能力搬进 Web 界面，用户在与 agent 对话的同时即可查看 Agent 的运行环境、编辑 Skill 和配置、创建或上传 Skill / MCP / Agent / Plugin，并把 `agents` 与 `plugins` 的配置在本地目录与数据库之间同步。

面板头部按资源类型分为 Skill、MCP、Agent、Plugin 四组入口，每组提供「新建」与「上传」；文件树按目录用途收敛操作入口，系统目录只提供配置同步，Agent 目录与插件目录提供与其内容匹配的管理操作，插件基础设施目录完全不可见。

### 1.2 能力清单

1. **浏览**：树形展示 home 目录的目录与文件，目录懒加载展开/折叠
2. **预览**：单击文件在面板内只读预览（Markdown 渲染、代码高亮、图片显示、二进制提示下载）
3. **编辑**：在大弹窗中用代码编辑器编辑文本文件，Markdown 支持左右分屏实时预览
4. **语义化创建**：头部按 Skill、MCP、Agent、Plugin 四组入口新建资源，按各自的目录/文件模板生成骨架并直接进入编辑
5. **资源上传**：把本地 Skill 目录、MCP `.json` 文件、Agent 目录或 Plugin 目录整批导入 home 下的固定落点；服务端校验形态、名称与必需文件，冲突时整批拒绝
6. **文件管理**：重命名、删除（文件、空目录、非默认 Agent 的整个目录、插件目录、含名为 `SKILL.md` 的常规文件（同名目录不算）的技能目录）、下载；单文件与目录上传入口按目录用途显示
7. **目录边界**：`agents`、`agents/groot`、`plugins` 是系统目录，只提供配置同步；非默认 Agent 目录可改名与递归删除；插件目录可改名、上传文件、上传目录与递归删除；含 `SKILL.md` 常规文件的技能目录（`agents/<agent>/skills/<skill>`）可整体递归删除；`plugins/.sdk`、`.venv`、`_template` 完全不可见
8. **配置同步**：MySQL/PostgreSQL 模式下，`agents` 与 `plugins` 的配置资源可在本地目录与数据库之间推送、拉取
9. **安全边界**：所有操作限制在 home 目录内；数据库文件对用户完全不可见；核心配置文件只读

### 1.3 界面设计

#### 1.3.1 入口与面板形态

- 对话页顶栏、日志图标右侧有文件夹图标按钮
- 点击后从主区右侧推入**抽屉面板**，挤压（非遮盖）对话区宽度；再次点击收起
- 面板默认宽 390px，左边缘可拖动调节（280–600px）
- 面板开关状态与宽度持久化到 localStorage，刷新后保持

#### 1.3.2 面板结构（自上而下）

1. **头部工具栏**：标题「文件」+ 四组资源入口 + 同步、全屏、收起按钮
   - Skill（实心闪电，`BoltIcon.vue` 内联 SVG，琥珀黄填充 + 深色描边，17px）
   - MCP（实心扳手，`WrenchIcon.vue` 内联 SVG，钢灰填充 + 深色描边，17px）
   - Agent（🤖 emoji，15px）
   - Plugin（🧩 emoji，15px）
   - 四个图标语义与对话区步骤行首的技能 ⚡ / 工具 🔧 / 被委派 Agent 🤖 一致；闪电与扳手以实心 SVG 手绘，避免系统字体下 emoji 笔画偏细，视觉体量与 🤖、🧩 相当
   - 每个入口右下角有 7px 的 `▾` 角标，提示点击后展开菜单；菜单含「新建 <类型>」与「上传 <类型>…」两项
   - `plugins/` 目录不存在（未运行 `groot plugins init`）时 Plugin 组不渲染；根列表刷新后更新可见性
   - 同步按钮在配置同步可用时显示，比较全部白名单资源
   - 全屏（面板临时扩展为覆盖整个主区，再点恢复）
   - 收起面板
   - 头部按钮的悬浮提示统一使用 `el-tooltip`（`show-after` 200ms，向下弹出），不用原生 `title`：原生提示的出现延迟由浏览器固定约 1 秒，偏慢
2. **路径栏**：显示 home 目录绝对路径；右侧刷新按钮（重新加载整棵树，保持已展开状态）
3. **文件树**：主体区域
4. **预览区**：选中文件后在树下方（或替换树，见 1.3.4）展示预览

#### 1.3.3 文件树

- 树形结构，目录节点可展开/折叠，子内容在首次展开时向后端请求（懒加载）
- 排序：目录在前、文件在后，各自按名称排序
- 文件行显示类型图标（按扩展名区分 md/yaml/json/图片等）；只读文件显示 🔒 标记
- 行悬停浮现「⋯」按钮，点击弹出操作菜单：
  - 文件：重命名 / 下载 / 同步此项 / 删除；Agent 定义文件 `agents/<name>/agent.md` 只有下载，内容可编辑
  - 目录：按下方矩阵中的行菜单显示
  - 菜单只列出对该条目可用的操作，不可用的操作不出现在菜单中；一个条目没有任何可用操作时，该行不显示「⋯」按钮
  - 「同步此项」只对可同步的路径显示：`agents` 及其下的路径、`plugins` 根目录；某个 skill 目录内部的条目除外（skill 以整个目录为单位同步），插件目录行不提供单插件同步入口；同步功能是否启用的判定见 `2026-09-14-web-sync-design.md`
  - 「上传文件」与「上传目录」是两个独立菜单项：浏览器的文件选择与目录选择是两种系统对话框，无法合并为一个入口
  - 不支持目录选择的浏览器（主要是移动端）隐藏「上传目录」项
  - 上传入口与目录用途匹配：单文件上传出现在 `agents/<name>/mcp`、skill 目录及其子目录、插件目录及其子目录、`logs` 等非系统目录；目录上传只出现在插件目录及其子目录。`agents`、`agents/<name>`、`agents/<name>/skills`、`plugins` 与 home 根不提供上传入口
  - 上传项的显示规则是界面层的引导，只决定行菜单里有哪些入口；服务端上传接口的受理范围见 1.4.4
  - Skill、MCP、Agent、Plugin 的创建与整目录导入入口在面板头部，不在行菜单中
- 「重命名」只对可改名的条目显示，「删除」只对可删除的条目显示。只读文件、home 下的一级目录、默认 Agent 的目录、任一 Agent 的 `mcp` 与 `skills` 目录、任一 Agent 的定义文件 `agent.md`、插件基础设施目录既不可改名也不可删除；非默认 Agent 目录与插件目录可改名、可整体递归删除；含 `SKILL.md` 常规文件的技能目录（`agents/<agent>/skills/<skill>`）可整体递归删除
- 目录的完整行菜单（同步功能未启用时不含「同步此项」）：

  | 路径 | 行菜单 |
  |---|---|
  | `agents`（系统目录） | 同步此项 |
  | `agents/groot`（系统目录，默认 Agent） | 同步此项 |
  | `agents/<name>`（非默认 Agent） | 重命名 / 同步此项 / 删除 |
  | `agents/<name>/mcp` | 上传文件 / 同步此项 |
  | `agents/<name>/skills` | 同步此项 |
  | `agents/<name>/skills/<skill>` | 重命名 / 上传文件 / 同步此项 / 删除 |
  | skill 目录内的子目录 | 重命名 / 上传文件 / 删除 |
  | `plugins`（系统目录） | 同步此项 |
  | `plugins/<name>`（插件目录） | 重命名 / 上传文件 / 上传目录 / 删除 |
  | `plugins/<name>` 下的子目录 | 重命名 / 上传文件 / 上传目录 / 删除 |
  | `plugins/.sdk`、`.venv`、`_template` 及内部 | 不显示 |
  | 其他一级目录（如 `logs`） | 上传文件（一级目录本身不可改名、不可删除） |

- `plugins/.sdk`、`plugins/.venv`、`plugins/_template` 及其全部内容同时从列表、预览、编辑、下载与所有操作接口中隐藏；直接访问返回 404。

#### 1.3.4 预览

- 单击文件，面板内容切换为预览视图（顶部返回按钮回到树；树的展开状态保留）
- Markdown：使用与对话消息一致的渲染器（MarkdownView）渲染
- 代码/文本：语法高亮只读展示
- 图片（png/jpg/gif/svg/webp）：直接显示
- 其他二进制：提示「无法预览」并提供下载按钮
- 可编辑的文本文件在预览顶部显示「编辑」按钮

#### 1.3.5 编辑弹窗

- 从预览点「编辑」打开居中大弹窗（约 80% 视口宽高）
- 编辑器：CodeMirror 6，语法高亮（markdown/yaml/json 等）+ 行号，按需动态加载（不影响首屏体积）
- Markdown 文件：左侧源码、右侧实时渲染预览（复用 MarkdownView），预览可一键收起变全宽编辑；非 Markdown 文件无分屏
- 顶部：文件名、保存按钮、关闭按钮；内容有改动未保存时关闭需确认
- 保存走后端写入接口；只读文件不会出现编辑按钮，后端同时拒绝写入

#### 1.3.6 语义化创建

四组入口的创建交互一致：点击图标 → 菜单「新建 <类型>」→ 创建对话框（`ScaffoldDialog.vue`）填写 → 后端按模板生成 → 树展开并定位到新条目 → 自动打开主文件编辑弹窗。

对话框内容：

- **所属 Agent**（仅 Skill / MCP）：下拉选择，首项为默认 Agent「groot（默认 Agent）」，其余为 `agents/` 下默认 Agent 之外的一级目录。默认选默认 Agent；若打开对话框时正在预览或编辑某个 Agent 目录内的文件，则默认选中该 Agent。`agents/` 下只有默认 Agent 时下拉只有一项
- **名称**：Skill / MCP 与 Agent 使用标识符规则（ASCII 字母开头，之后仅字母、数字、下划线、连字符），Skill / MCP 不超过 64 字符，Agent 不超过 31 字符；创建 Agent 时使用默认 Agent 名 `groot`（大小写不敏感）会被后端拒绝。Plugin 使用插件名规则：小写字母或数字开头，之后仅小写字母、数字、下划线、连字符，不能是保留名 `healthz`。格式或长度不合法时按钮禁用并显示提示；回车即提交
- Plugin 不提供「所属 Agent」字段（插件不归属某个 Agent），并要求 `plugins/` 目录已存在（`groot plugins init` 创建）；目录不存在时对话框提示「插件目录不存在，请先运行 groot plugins init」并禁用创建按钮

生成模板：

| 类型 | 生成内容 | 创建后 |
|---|---|---|
| Skill | `agents/<agent>/skills/<名称>/SKILL.md`，frontmatter 含 `name`、`description` 占位 | 打开 SKILL.md 编辑 |
| MCP | `agents/<agent>/mcp/<名称>.json`，含 `name`/`type`/`description`/`isActive`/`command`/`args` 骨架 | 打开 json 编辑，提示重启 |
| Agent | `agents/<名称>/agent.md`（frontmatter 含 `description` 占位）+ 空目录 `mcp/`、`skills/` | 打开 agent.md 编辑，提示重启 |
| Plugin | `plugins/<名称>/app/__init__.py`、`app/main.py`、`requirements.txt` | 打开 app/main.py 编辑，提示重启 |

Skill 与 MCP 的归属决定生成位置，与 Agent 加载器按固定名称查找的目录一致；Skill 在下一次调用时即可用，MCP、Agent、Plugin 在重启服务后生效。

#### 1.3.7 资源上传

四类上传共用一个 `ImportDialog.vue`，按类型切换标题、选择器与校验提示：

```
┌─ 上传 Skill ─────────────────────────────────────┐
│ 所属 Agent   [ groot（默认 Agent）    ▾ ]         │
│ 资源目录   ┌─────────────────────────┐ [选择目录] │
│            │ my-skill/SKILL.md       │            │
│            │ my-skill/scripts/run.py │            │
│            └─────────────────────────┘            │
│ ⚠ 所选目录根下没有 SKILL.md，不是有效的 Skill     │
│                          [取消]  [上传]           │
└─────────────────────────────────────────────────┘
```

- **所属 Agent**（仅 Skill / MCP）：默认选中打开对话框时正在预览或编辑的文件所属 Agent，不在任何 Agent 内时默认 `groot`
- **资源选择**：Skill / Agent / Plugin 使用「选择目录」（`webkitdirectory multiple`）；MCP 使用「选择文件」（`accept=".json,application/json"`）。选择框是只读路径框，逐行展示所选文件的完整相对路径（`webkitRelativePath`，如 `my-skill/SKILL.md`；MCP 显示 JSON 文件名），内容超出高度时滚动，未选择时显示占位文案；浏览器不提供本地绝对路径；输入框右侧的按钮触发目录或文件选择
- **本地校验**（服务端会完整复验）：名称规则；Skill 根下存在 `SKILL.md`；Agent 根下存在 `agent.md`；Plugin 根下存在 `app/__init__.py`、`app/main.py`、`requirements.txt`；MCP 是可解析且 `name` 非空的 `.json`；文件数 ≤ 500、单文件 ≤ 20MB、合计 ≤ 64MB；相对路径任一段以 `.` 开头的文件、`__pycache__/`、`*.pyc` 以及 Plugin 根下的 `models/` 在前端过滤
- **提交**：一次导入只有一个请求（`POST /web/files/import`），上传按钮在本地校验通过前禁用，提交中显示加载态；服务端返回的名称、形态与冲突错误以具体原因提示
- **完成**：上传成功后关闭对话框，展开目标目录链并刷新文件树，不自动打开编辑器。Skill 提示「已上传」；MCP、Agent、Plugin 提示「已上传，重启服务后生效」

### 1.4 后端设计

#### 1.4.1 处理器与路由

`internal/api/handler/files.go` 提供文件操作接口，`FilesHandler` 构造时注入 `homeDir`。全部路由挂在 `/web` 分组（WebSession 中间件保护，需登录会话）：

```
GET    /web/files/list?path=       目录单层列表（树懒加载）
GET    /web/files/content?path=    读文件内容（含 readonly/binary 标记）
PUT    /web/files/content          保存文件 {path, content}
POST   /web/files/rename           重命名 {from, to}
DELETE /web/files?path=            删除文件、空目录、非默认 Agent 的整个目录或插件目录（一级目录除外）
POST   /web/files/upload           上传（multipart：目标目录 + 文件 + 可选相对路径）
POST   /web/files/upload/prepare   目录上传占位 {path, name}：创建目标根目录
GET    /web/files/download?path=   下载（attachment 流式输出）
POST   /web/files/scaffold         语义化创建 {kind: skill|mcp|agent|plugin, name, agent?}
POST   /web/files/import           资源导入（multipart：kind、agent?、每个文件一个分部）
```

`list` 返回条目结构：`{name, type: dir|file, size, mtime, readonly}`。

`scaffold` 的 `agent` 字段可选：为空或缺省时 Skill / MCP 创建到默认 Agent 目录 `agents/groot/`；非空时创建到 `agents/<agent>/` 下，要求该目录已存在且是目录（否则 404），`agent` 名称与 `name` 同规则校验（否则 400）；`kind` 为 agent 或 plugin 时不接受 `agent` 字段（400）。

`import` 的 multipart 字段：`kind` 为 `skill` / `mcp` / `agent` / `plugin`；`agent` 仅 Skill / MCP 使用，缺省取默认 Agent `groot`；每个文件一个表单分部，字段名为该文件相对路径经 `encodeURIComponent` 编码后的字符串。服务端对字段名做 `url.PathUnescape`，解码失败按 400 处理。成功返回 `{"status":"success","path":"<目标相对路径>"}`。

#### 1.4.2 路径安全（所有端点共用）

统一的路径解析函数，任何端点收到的 `path` 都必须经过它：

1. 拒绝空路径与含 NUL 的路径
2. `filepath.Clean` 后与 homeDir 拼接
3. `filepath.EvalSymlinks` 解析真实路径
4. 校验真实路径以 homeDir（同样经 EvalSymlinks）为前缀，否则返回 404
5. 命中隐藏规则的路径返回 404（与不存在不可区分）

#### 1.4.3 文件可见性与权限规则

| 规则 | 内容 |
|---|---|
| 隐藏 | home 根目录下基名匹配 `groot.db*` 的文件（含 `-wal`、`-shm`）：列表中过滤，直接访问返回 404 |
| 隐藏 | 所有目录下的 `.DS_Store`：仅列表过滤 |
| 隐藏 | `plugins/.sdk`、`plugins/.venv`、`plugins/_template` 及其全部内容：列表过滤，直接访问返回 404 |
| 隐藏 | 任意层级的 `.groot-import-*` 目录及其内容：导入暂存位置，对外不可见且不参与同步 |
| 只读 | home 根目录下的 `bootstrap.yaml`，以及老部署迁移遗留的 `config.yaml`、`env.yaml`：可列出（带 readonly 标记）、可读、可下载；保存/重命名/删除返回 403 |
| 结构保护 | home 下的一级目录（含 `agents`、`plugins`）、任一 Agent 的 `mcp`/`skills` 目录、默认 Agent 的目录：禁止重命名与删除（403）；任一 Agent 的定义文件 `agent.md` 既不可改名也不可删除 |
| 资源目录 | 非默认 Agent 的 `agents/<name>` 可改名为合法的 Agent 名，可整目录递归删除；`plugins/<name>` 可改名为合法且不重名的插件名，可整目录递归删除；含 `SKILL.md` 常规文件的 `agents/<agent>/skills/<skill>` 可整目录递归删除；插件基础设施目录不可见 |

#### 1.4.4 上传范围

上传许可按上传形态分为单文件与目录两种，目标路径必须落在 home 内，否则拒绝：

| 上传类型 | 允许的目标目录 |
|---|---|
| 单文件 | `agents/<name>/mcp`、`agents/<name>/skills/<skill>` 及其子目录、`plugins/<name>` 及其子目录、`logs` 等非系统一级目录 |
| 目录（`upload/prepare` + 带 `relpath` 的逐文件上传） | 仅 `plugins/<name>` 及其子目录 |

- 拒绝：home 根、`agents`、任一 `agents/<name>`、`agents/<name>/skills`、`plugins`、隐藏路径。
- 单文件上传与目录上传使用不同的许可判定（`CanUploadFile` / `CanUploadDir`）；带多段 `relpath` 的上传按目录上传判定。
- 目标条目本身受只读与隐藏规则约束。

**单文件上传**：目标目录必须已存在，同名文件已存在时拒绝（409）。

**目录上传**：把本地目录 A 上传到面板中的目录 B，结果是 B 下出现完整的 A。流程分两步：

1. **占位**：前端从文件相对路径的首段取得 A 的名字，调用 `POST /web/files/upload/prepare` 创建 `B/A`。服务层用 `os.Mkdir`（非 `MkdirAll`）实现——创建成功即证明该名字原先不存在，一次调用同时完成占位与冲突检测，无先查后建的竞态。`B/A` 已存在时返回 409，前端终止整个上传，一个文件都不传；不检查已存在目录的内容。
2. **逐文件上传**：占位成功后，前端按每个文件的相对路径（形如 `A/skills/get/SKILL.md`）逐个调用上传接口，multipart 中以 `relpath` 字段携带该路径。服务端按 `/` 切段、每段单独过文件名校验，然后按需创建中间目录。路径遍历防线不因此放宽：校验规则不变，只是从校验一个名字变为逐段校验一串名字。每个路径段按文件系统中的真实名称校验：非空且不是 `.` / `..`，不以 `.` 开头（隐藏项），不以 `.` 或空格结尾，不含控制字符、路径分隔符与 Windows 保留字符（`: * ? " < > |`），单段不超过 255 字节；下划线或数字开头、含 Unicode、空格、加号等其余字符的名称一律允许——`__init__.py`、`__pycache__/` 等代码目录中的常见名称不会导致上传中断。

`relpath` 缺省时行为与单文件上传完全一致（等价于 `relpath = 文件名`）。冲突检测的守卫在流程第 1 步，上传接口本身允许创建中间目录；客户端绕过第 1 步直接嵌套上传的后果是合并语义而非越权——每个文件经过全套路径校验。

**资源导入**：Skill / MCP / Agent / Plugin 的整目录（MCP 为单文件）导入走 `POST /web/files/import`。服务端逐段校验相对路径，前端导入对话框过滤相对路径中任一段以 `.` 开头的文件、`__pycache__/`、`*.pyc` 与 Plugin 根下的 `models/`；服务端对显式提交这些排除路径返回 400。服务端同时校验名称、必需文件、内容形态与大小，先写入目标父目录下的暂存位置，校验通过后原子占位目标名并迁入；目标已存在或校验失败时整批拒绝，不覆盖、不留下半成品。完整的请求格式、校验细节与发布流程见 [工作空间资源管理与目录权限设计](2026-12-13-workspace-resource-import-design.md)。

编辑保存、重命名、删除、下载不受上传规则约束（只受只读与隐藏规则约束）。

#### 1.4.5 限制与约束

- 读取/保存文本：≤ 2MB，超限返回明确错误
- 上传单文件：≤ 20MB（目录上传与资源导入中的每个文件同样适用）
- 目录上传单批：≤ 500 个文件，超出前端直接提示不发起上传（服务端逐文件受理，看不到整批，此限制为前端兜底）
- 资源导入单批：1–500 个文件、单文件 ≤ 20MB、合计 ≤ 64MB；文件数超限返回 400，单文件或合计超限返回 413
- 目录上传跳过项：相对路径中任一段以 `.` 开头的文件（`.DS_Store`、`.git/` 内容等）由前端过滤，不发起请求；空目录不会被上传（浏览器目录选择只上报文件）
- 资源导入排除项：前端导入对话框过滤相对路径中任一段以 `.` 开头的文件、`__pycache__/`、`*.pyc` 与 Plugin 根下的 `models/`；服务端对显式提交这些路径返回 400。空目录同样不保留
- 目录上传中途失败：保留已上传部分，提示失败位置与已传数量，由用户删除目标目录后重试；不自动清理。资源导入失败时删除暂存位置与已占位的目标，不留下半成品
- 删除：文件、空目录、非默认 Agent 的整个目录、插件目录、含名为 `SKILL.md` 的常规文件（同名目录不算）的技能目录（`agents/<agent>/skills/<skill>`，整体递归删除）；home 一级目录、默认 Agent 目录、任一 Agent 的 `mcp`/`skills` 目录与任一 Agent 的 `agent.md` 禁删（403），其余非空目录返回 409
- 重命名：仅同目录；home 一级目录、默认 Agent 的目录、任一 Agent 的 `mcp`/`skills` 目录与任一 `agent.md` 禁改名（403）；非默认 Agent 的目录可改名为合法的 Agent 名；插件目录可改名为合法且不与其他插件重名的插件名（`-` 与 `_` 换算后相同也算重名）
- 插件基础设施：`plugins/.sdk`、`.venv`、`_template` 及其内容在路径解析阶段按隐藏项返回 404，不进入文件树，也不提供删除、改名、上传等任何操作入口
- 内容读取对不可见字符/编码不做转换，按 UTF-8 处理；探测为二进制（含 NUL 字节）时 content 接口返回 binary 标记而非内容

### 1.5 前端设计

#### 1.5.1 组件

`web/src/components/files/` 下的组件：

| 组件 | 职责 |
|---|---|
| `FilePanel.vue` | 抽屉容器：标题、四组资源入口与菜单（Plugin 组按 `plugins` 目录可见性渲染）、同步/全屏/收起、路径栏、宽度拖动、树/预览切换；打开新建与上传对话框，导入完成后的目录展开、刷新与提示 |
| `FileTree.vue` | 树渲染、懒加载、行悬停「⋯」菜单、重命名/删除对话框；行菜单按 1.3.3 的矩阵收敛；文件上传与目录上传各用一个隐藏 input（目录选择用 `webkitdirectory multiple`，从 `webkitRelativePath` 取相对路径），目录上传顺序逐文件提交并显示「正在上传 n/N」进度；根列表回填 `pluginsAvailable` |
| `ScaffoldDialog.vue` | 新建 Skill / MCP / Agent / Plugin 的对话框：所属 Agent（仅 Skill / MCP）、名称、本地校验 |
| `ImportDialog.vue` | 上传 Skill / MCP / Agent / Plugin 的对话框：所属 Agent（仅 Skill / MCP）、资源选择、本地校验、单请求提交 |
| `agentOptions.ts` | 默认 Agent 常量、`loadAgentNames()`、`agentOfPath()`，供两个对话框与 `FilePanel` 共用 |
| `agentPath.ts` | 上传许可、可同步路径、系统目录判定的前端镜像；`uploadNeedsRestart` 覆盖插件目录 |
| `FilePreview.vue` | 面板内只读预览（md/代码/图片/二进制分派） |
| `FileEditorModal.vue` | 大编辑弹窗：CodeMirror 动态加载、md 分屏预览、保存 |

`files.ts` store 提供 `pluginsAvailable`，由根列表（`list('')`）中是否存在 `plugins` 目录回填；`api/files.ts` 提供 `importResource(kind, agent, items)`，构造 multipart，字段名为 `encodeURIComponent(path)`。

#### 1.5.2 状态与数据

- Pinia store `stores/files.ts`：面板开关、宽度、全屏态、树节点缓存、当前预览路径、编辑状态、`pluginsAvailable`
- API 封装加在 `api/client.ts` 之上的 `api/files.ts`；类型定义入 `api/types.ts`
- localStorage 键：`groot-files-open`、`groot-files-width`

#### 1.5.3 依赖

- 编辑器使用 CodeMirror 6（`codemirror`、`@codemirror/lang-markdown`、`@codemirror/lang-yaml`、`@codemirror/lang-json`），仅在 `FileEditorModal` 内 `import()` 动态加载
- Markdown 预览、代码高亮复用现有 `MarkdownView.vue` / highlight.js，不引新库

#### 1.5.4 ChatView 集成

- 顶栏在日志按钮右侧有文件夹图标按钮（样式与 `topbar-logs` 一致，始终可用，不依赖会话）
- 主区布局为 `main` + `FilePanel` 水平排列，面板展开时对话区自然变窄
- i18n：`zh-cn.ts` / `en.ts` 提供 `files.*` 文案组

### 1.6 错误处理

- 后端错误统一 JSON 信封 `{error: {message, type, param, code}}`，前端 `ElMessage` 提示服务端给出的具体原因
- 资源导入的形态、名称、必需文件与运行时标识冲突使用可读原因；目标已存在返回 409，`plugins/` 未初始化返回 400（`plugins_not_initialized`）
- 树加载失败：节点上显示重试
- 保存冲突不做乐观锁（单用户场景），保存失败保留编辑器内容
- 401 沿用现有拦截跳登录

### 1.7 测试设计

Go 单元测试（`internal/webfiles`、`internal/api/handler/files_test.go`、`internal/sync`、`internal/plugin`、`internal/agent`）：

- 路径安全：`../` 穿越、绝对路径注入、符号链接逃逸（链接指向 home 外）、NUL 字节
- 隐藏规则：列表过滤 `groot.db*`；直接 GET/PUT/DELETE `groot.db` 返回 404；`plugins/.sdk`、`.venv`、`_template` 完全不出现且所有接口 404
- 只读规则：`bootstrap.yaml`、`env.yaml`/`config.yaml` 可读、写/删/改名 403
- 上传许可：单文件与目录上传的允许/拒绝矩阵；系统目录、Agent 目录、隐藏路径拒绝
- 目录上传占位：`Mkdir` 正常创建、目标已存在 409、父目录不存在 404、只读区域 403、非法名字 400
- 嵌套路径上传：`relpath` 正常建出中间目录、`..` 段被拒、以 `.` 开头的段被拒、含非法字符的段被拒、目标文件已存在被拒、缺省 `relpath` 时与单文件上传行为一致
- 资源导入：四类导入的落点、返回路径与目录结构；缺必需文件、形态非法、名称非法、冲突、运行时标识重复、大小超限与排除项分别拒绝；失败清理暂存与已占位目标
- 删除与改名：空的二级目录成功、非默认 Agent 目录、插件目录与含 `SKILL.md` 的技能目录递归删除成功、一级目录与默认 Agent 目录 403、不含 `SKILL.md` 的非空目录（含同名 `SKILL.md` 为目录的情况）返回 409；`agents/<agent>/skills` 根禁删；任一 `agent.md` 禁删禁改名；插件改名校验与重名（含 `-`/`_` 归一化）拒绝
- scaffold：四种模板生成正确、重名冲突报错；指定 Agent 时生成到 `agents/<agent>/` 下，Agent 不存在 404、Agent 类型携带 agent 字段 400、Plugin 在 `plugins/` 缺失时 400
- 配置同步：`plugins` 纳入白名单与类别展开；插件排除项（基础设施、`models/`、`__pycache__`、`*.pyc`）不参与差异；插件路径标记重启生效；本地 `plugins` 缺失时全量同步跳过它
- 插件权限：改名迁移与删除移除 `plugin.yaml` 的 `permission` 键，配置缺失或损坏不阻断操作
- 大小限制：超限读取/保存/上传被拒

系统测试（Python，用户自行运行）：`tests/python/test_files_api.py` 覆盖四类资源导入、冲突与非法形态、隐藏目录、上传许可、Agent 定义保护、插件改名/删除与插件同步。

## 二、迭代说明

### 2.1 与上一版差异

本功能为全新增加，无上一版。相关的既有能力衔接：

- 新增：Web 界面文件面板全部能力（浏览/预览/编辑/创建/管理）
- 复用：`MarkdownView.vue`（预览渲染）、`/web` 分组的 WebSession 认证与限流中间件、`api/client.ts` 请求封装
- 调整：`ChatView.vue` 顶栏与主区布局（加图标、右侧挂面板）；`RegisterRoutes` 与 `NewServer` 增加 files 处理器装配
- 新依赖：CodeMirror 6（动态加载）

### 2.2 更早迭代

- 移除：行菜单中的「新建文件」与「新建子目录」两项；`/web/files/mkdir`、`/web/files/create` 两个端点及其服务层与前端 API 封装；`newFile`/`newDir` 两条 i18n 词条。创建资源统一走面板头部的 Skill / MCP / Agent 入口
- 调整：上传范围从白名单目录（`skills/` 及其子目录、`mcp/`、`subagents/` 及其子目录）放开为 home 内任意已存在目录，含 home 根目录；目标不存在或不是目录时返回 404
- 调整：目录折叠改为对任意层级直接生效——折叠一个目录时同步清理其整棵子树的展开状态，重新展开时子目录一律为收起态
- 新增：目录上传能力（1.4.4），行菜单「上传」拆分为「上传文件」与「上传目录」两项
- 新增：`POST /web/files/upload/prepare` 端点与服务层 `Mkdir`——目录上传流程的占位原语，不是此前移除的「新建子目录」功能的回归：不在行菜单提供入口，仅服务于上传流程的冲突检测
- 调整：上传接口 multipart 增加可选 `relpath` 字段承载相对路径，服务层 `UploadTarget` 由单文件名改为接受相对路径（逐段校验、按需创建中间目录）；`relpath` 缺省时行为不变
- 调整：收回此前对 home 根目录的上传许可——根下一级目录是结构性目录（面板不可删除、不可改名），在根上传会造出用户清理不掉的条目；现在根目录对文件与目录上传一律返回 403
- 新增：目录上传的批量上限（500 文件）、隐藏项过滤、中途失败保留已传部分等约束（1.4.5）
- 调整：头部工具栏「创建 skill / mcp / agent」三个按钮的图标由 Element Plus 的 MagicStick / Connection / Avatar 线性图标改为与对话区技能 ⚡ / 工具 🔧 / 子 Agent 🤖 同语义的图标，使工作空间入口与对话中的标识一致；其中闪电与扳手以实心 SVG（`BoltIcon.vue` / `WrenchIcon.vue`）绘制而非 emoji，避免系统字体下笔画过细、不如 🤖 饱满；按钮尺寸与位置不变。对话区 `TranscriptStep.vue` 步骤行首的技能 / 工具图标同步改用这两个 SVG 组件，两处共用一套图标
- 调整：头部工具栏按钮的悬浮提示由原生 `title` 改为 `el-tooltip`，出现延迟从浏览器固定的约 1 秒缩短到 200ms，写法与设置弹窗中 Agent 卡片按钮一致

### 2.3 上一次迭代

- 新增：创建 Skill / MCP 时可选择「所属 Agent」，资源可直接生成到子 Agent 的 `subagents/<agent>/skills/`、`subagents/<agent>/mcp/` 目录下；此前面板只能创建主 Agent 的 skill / mcp，子 Agent 的资源需要在终端手工建目录
- 调整：`POST /web/files/scaffold` 请求体增加可选 `agent` 字段，服务层 `Scaffold(kind, name, agent)` 增加第三个参数；`agent` 缺省时行为不变
- 调整：创建对话框由 `ElMessageBox.prompt` 单输入框改为独立组件 `ScaffoldDialog.vue`（名称 + 所属 Agent 下拉），以承载第二个字段；预览或编辑子 Agent 内文件时默认选中该子 Agent
- 调整：创建成功后展开目录链从单个一级目录扩展为 `subagents/<agent>/<skills|mcp>` 整条路径，保证新条目可见（该次迭代使用的 `subagents/` 布局已在统一 Agent 布局中改为 `agents/<name>/`，见 [统一 Agent 设计](2026-12-03-unified-agent-design.md)）
- 调整：创建名称规则收紧为 ASCII 字母开头（不能以数字开头），之后仅字母、数字、下划线、连字符；不再接受 Unicode 字母与数字开头的名称，前后端校验与提示语同步

### 2.4 统一 Agent 布局迭代

- 调整：行菜单的上传项由「所有目录都提供上传文件与上传目录」改为按目录用途显示（1.3.3）：`agents` 与 `agents/<name>/skills` 不再提供「上传文件」，`agents/<name>/mcp` 与 `agents/<name>` 不再提供「上传目录」。其余目录不变
- 调整：不可用的「重命名」「删除」由置灰显示改为不出现在菜单中，对所有条目统一生效（含 `agents` 之外的一级目录与只读文件），避免同一个菜单里隐藏与置灰两种处理并存；条目没有任何可用操作时不显示「⋯」按钮（如同步功能未启用、浏览器又不支持目录选择时的 `agents` 与 `agents/<name>/skills`；同步是否启用由前端在首次打开同步对话框时探测，探测前这些行仍显示「同步此项」）
- 范围：只改前端行菜单。服务端上传接口、`CanUpload` 规则与返回码均不变，经上层目录整体上传带入这些目录的内容不受影响
- 实现：`agentPath.ts` 增加两个路径判定函数（目录的行菜单是否提供上传文件 / 是否提供上传目录）；`FileTree.vue` 把各菜单项的显示条件收敛为一组判定函数，菜单项统一用 `v-if`
- 方案取舍：
  - 不允许的上传项**隐藏**（采用）还是**置灰**：采用隐藏，与菜单对「此处不适用」操作的既有处理一致（目录没有「下载」、不可同步的路径没有「同步此项」）；置灰能保持各目录菜单结构一致，但用户看到灰项得不到原因说明
  - `agents/<name>` 是否提供「上传文件」：提供（采用）。该目录下非默认 Agent 的 `agent.md` 可以删除，不提供上传的话，删除后除配置同步外在界面上无法补回，缺少 `agent.md` 的 Agent 重启后加载失败；备选是不提供上传并接受这一后果，或同时隐藏 `agent.md` 的「删除」
  - 前端控制（采用）还是前后端同时拦截：按需求只控制页面上看到的入口，后端不动；后端按落点拦截会让整体上传 Agent 目录的流程在中途失败并留下半截内容
- 测试：前端无单元测试框架，本次不引入；路径与上传判定函数用一次性 Node 断言核对取值，组件以 `vue-tsc` 类型检查与前端构建通过为验证，菜单显示与上传提示由页面人工确认
- 新增：单文件上传成功后提示「已上传」，目标为 Agent 定义文件或 MCP 配置文件时提示重启服务后生效；目录上传完成时，目标在 `agents` 下且本批包含这两类文件时，完成提示说明重启服务后生效
- 调整：上传路径段、占位建目录与改名目标的名称校验由 `validName`（标识符规则：字母或数字开头、≤64 字符）改为 `validFileName`（文件系统合法名规则：下划线/数字/Unicode 开头与长文件名均允许）。修复上传含 `__init__.py`、`__pycache__/` 等名称的插件目录时在首个此类文件处返回 400「参数非法」并中断整批上传的问题；`.` 开头、`.`/`..` 段、路径分隔符、Windows 保留字符、尾点/尾空格与超过 255 字节的名称仍拒绝。创建 skill/mcp/agent 的标识符规则（`scaffoldNameRe`）不变

### 2.5 本次迭代

本次迭代的完整设计见 [工作空间资源管理与目录权限设计](2026-12-13-workspace-resource-import-design.md)。

- 新增：头部 Plugin 入口，四类资源均可新建；Plugin 新建生成 `plugins/<名称>/` 骨架并打开 `app/main.py`。
- 新增：`plugins` 目录不存在（未运行 `groot plugins init`）时隐藏 Plugin 组，只显示 Skill / MCP / Agent。
- 新增：`POST /web/files/import` 导入接口，支持 Skill（目录）、MCP（`.json` 文件）、Agent（目录）、Plugin（目录）四种上传；服务端做名称、形态与必需文件校验，以暂存目录 + 原子占位发布，失败不留下半成品。
- 新增：`ImportDialog.vue` 上传对话框与 `agentOptions.ts`；Skill / MCP 上传提供「所属 Agent」。
- 新增：单批导入限制（500 文件、单文件 20MB、合计 64MB）、运行时标识唯一性校验，以及 Agent 导入后补齐 `mcp/`、`skills/` 空目录。
- 新增：`plugins/.sdk`、`plugins/.venv`、`plugins/_template` 及其全部内容完全隐藏；直接访问 404；不可编辑、上传、改名、删除、下载。
- 新增：`.groot-import-*` 暂存目录对外隐藏并排除同步；Agent 注册表忽略 `agents/` 下 `.` 开头的目录。
- 新增：配置同步白名单从 `agents` 扩展到 `agents` + `plugins`；`plugins` 行提供同步入口；同步排除插件基础设施、`models/`、`__pycache__/` 与 `*.pyc`；插件路径的差异标记为重启生效；本地没有 `plugins` 目录时全量同步不包含插件资源，显式同步 `plugins` 返回错误。
- 新增：插件目录改名/删除同步维护 `plugins/plugin.yaml` 的 `permission` 键（保留注释，失败不阻断操作）；允许只改变 `-`/`_` 归一化的改名。
- 新增：导入排除 `__pycache__`、`*.pyc` 与插件根 `models/`，与同步的排除规则一致。
- 新增：上传许可在服务端按文件/目录拆分；系统目录、Agent 目录与隐藏路径拒绝上传，与前端菜单一致。
- 调整：头部三个新建按钮改为 Skill / MCP / Agent / Plugin 四组「图标 + 菜单」入口，菜单包含新建与上传；标题在窄面板下省略显示。
- 调整：`agents`、`agents/groot`、`plugins` 三个系统目录只保留「同步此项」；移除 `agents/groot` 与 `plugins` 的单文件上传、以及全部 Agent 目录的单文件上传。
- 调整：非默认 Agent 目录的行菜单为「重命名 / 同步此项 / 删除」，删除为整目录递归删除。
- 调整：任一 Agent 的定义文件 `agents/<name>/agent.md` 不可删除（改名此前已禁止）；文件内容仍可编辑，保存后重启生效，Agent 定义不会再因误删而丢失。
- 调整：插件目录的行菜单为「重命名 / 上传文件 / 上传目录 / 删除」，删除为整目录递归删除；插件目录改名使用插件名规则并检查重名。
- 调整：上传目录只在插件目录及其子目录提供；Agent 子树移除上传目录。`upload/prepare` 与带 `relpath` 的逐文件上传保留，仅服务于插件目录。

### 2.6 技能目录递归删除迭代

本次迭代的完整设计见 [工作空间技能目录递归删除设计](2026-12-14-skill-recursive-delete-design.md)。

- 调整：`agents/<agent>/skills/<skill>` 且直接存在 `SKILL.md` 常规文件的目录，由「必须为空才能删除」改为「一次整体递归删除」；删除入口与前端菜单不变。
- 保留：技能目录删除前仍弹出二次确认；不含 `SKILL.md` 的普通目录仍需为空才能删除（`SKILL.md` 为目录时同样不算技能目录）；`agents/<agent>/skills` 根目录不可删除；经符号链接或目录别名访问时不递归。
- 不变：其他目录、Agent 与插件的删除规则，上传与同步规则均保持不变。

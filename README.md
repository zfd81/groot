<p>&nbsp;</p>

<img src="groot.png" alt="Groot Logo" width="108" style="width:104px" align="left" hspace="12">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="groot-title-dark.png">
  <img src="groot-title.png" width="271" alt="Groot AI Agent">
</picture>

**面向业务系统的 AI Agent 服务**

通过 REST API 接入，让你的系统立刻拥有智能任务执行能力  
理解指令 · 调用工具 · 自主完成任务

<img alt="Version" src="https://img.shields.io/badge/version-1.0.0-blue"> <img alt="License" src="https://img.shields.io/badge/license-MIT-green"> <img alt="Go" src="https://img.shields.io/badge/Go-1.26+-00ADD8">

<br clear="left">

## 一、产品介绍

### 1.1 什么是 Groot

Groot 是面向业务系统的 AI Agent 服务。通过 REST API 接入，让你的系统立刻拥有智能任务执行能力——理解指令、调用工具、自主完成任务。

**一句话概括：** 把 AI Agent 能力嵌入你的业务系统，像调用普通 API 一样使用智能执行能力。

### 1.2 核心特性

| 特性 | 说明 |
|------|------|
| **多轮对话** | 支持会话（Session）概念，同一会话内可进行多轮对话，Agent 自动记住历史上下文 |
| **自然语言交互** | 接收文字指令与图片、音频、文本类文件等内容片段，无需编写代码逻辑，AI 自动理解意图 |
| **智能决策执行** | 自动判断意图，自主选择调用 Skills 或 MCP 工具完成任务 |
| **多 Agent 协作** | 所有 Agent（含默认 Agent `groot`）使用同一种定义；任何 Agent 都可作为请求的执行者，并按定义声明的范围把任务委派给其他 Agent，支持多层委派 |
| **多模型切换** | 支持创建多个 LLM 模型（Web UI 管理），按请求通过 `model` 字段指定，Web 界面可视化切换 |
| **OpenAI 兼容接口** | 对话、模型列表、语音、图片接口遵循 OpenAI 的路径、请求与响应形状，可直接使用 OpenAI 官方 SDK 接入（`base_url` 指向 Groot 即可） |
| **流式进度反馈** | 实时返回执行过程和结果，调用方全程可见 |
| **热插拔扩展** | Skills 支持动态添加，无需重启服务 |
| **数据库后端** | 运行数据统一存储在数据库中，默认 SQLite 零配置，可切换 MySQL/PostgreSQL 支持多实例集群部署 |
| **集群管理** | 多实例共享数据库自动组成集群并选举 Leader；Web 界面查看成员状态、远程重启任意实例，MySQL/PostgreSQL 模式下可在实例间同步配置资源 |
| **速率限制** | 支持按 API Key 的 QPS 和并发数限制，防止滥用 |
| **Web 界面** | 内置图形化界面，浏览器访问 `/ui` 即可聊天、搜索会话、查看日志、管理模型与 API Key、在线编辑工作目录文件，无需额外部署 |

### 1.3 会话与对话

**会话（Session）：**
- 会话是多轮对话的容器，每个会话有唯一的 `session_id`
- 会话内用户直接发起的问答共享历史上下文，Agent 能记住之前的交流。轮流指定不同的 Agent 作为执行者，上下文保持连续
- 后续对话的上下文只由此前各轮的用户指令与顶层执行者的最终回答组成。被委派执行的记录独立于用户问答，不占用会话轮次、不进入普通历史，也不进入后续模型的上下文
- 会话可以按“只归组留档”的方式使用：请求带 `no_history: true` 时，对话照常归入会话并按轮次留档，但服务端不把该会话的历史作为上下文，每轮独立回答
- 会话数据统一存储在数据库中（默认 SQLite，可切换 MySQL/PostgreSQL）

**对话（Chat）：**
- 每次调用 `POST /chat/completions` 都会产生一次对话
- 对话属于某个会话，同一会话内的对话按轮次编号
- 每次对话的详细执行记录独立存储

**标识的获取方式：**

- 新会话：不传 `session_id`（OpenAI 扩展字段），服务端新建会话
- 继续会话：下一次请求的 `session_id` 传上一次拿到的值（`/chat/completions` 是请求体字段，会话类查询接口是路径中的 `sid`）
- 会话 ID 与对话 ID 都在响应体中返回：非流式响应顶层 `session_id` 是会话 ID、`id` 是本次对话 ID；流式响应的每个 chunk 顶层同样带 `session_id`，`id` 是对话 ID

**关系图：**

```
Session（会话）
  ├── Chat 1（第1轮对话）→ 历史 + 结果
  ├── Chat 2（第2轮对话）→ 历史 + 结果 + 第1轮上下文
  ├── Chat 3（第3轮对话）→ 历史 + 结果 + 第1、2轮上下文
  └── ...
```

### 1.4 技术架构

```
┌─────────────────────────────────────────────────────────────┐
│                      你的业务系统                             │
│  (Java / Python / Go / 任意支持 HTTP 的系统)                  │
└─────────────────────────────────────────────────────────────┘
                              │ HTTP API
                              ▼
┌─────────────────────────────────────────────────────────────┐
│                      Groot Agent 服务                         │
│  ┌─────────────┐  ┌─────────────┐  ┌─────────────┐          │
│  │ REST API    │  │ Agent Engine│  │ MCP Tools   │          │
│  │ (SSE流式)   │→ │ (ReAct模式) │→ │ (文件/HTTP) │          │
│  └─────────────┘  └─────────────┘  └─────────────┘          │
│                              ↓                               │
│  ┌─────────────┐  ┌─────────────┐                           │
│  │ Memory 存储 │  │ Skills 注册 │                           │
│  │ (数据库)    │  │             │                           │
│  └─────────────┘  └─────────────┘                           │
└─────────────────────────────────────────────────────────────┘
                              ↓
┌─────────────────────────────────────────────────────────────┐
│                      LLM API 服务                             │
│  (OpenAI / Claude / 任意 OpenAI 兼容服务)                     │
└─────────────────────────────────────────────────────────────┘
```

---

## 二、安装部署

### 2.1 系统要求

| 要求 | 说明 |
|------|------|
| 操作系统 | Linux / macOS / Windows |
| Go 版本 | Go 1.26+（仅源码编译需要） |
| 内存 | 建议 512MB+ |
| 磁盘 | 建议 1GB+（用于附件存储和会话数据） |

### 2.2 安装方式

#### 方式一：直接运行（推荐）

从 [Releases](https://github.com/zfd81/groot/releases) 页面下载对应平台的压缩包（`make build-all` 产出的同名文件），解压即得可执行文件：

```bash
# Linux
wget https://github.com/zfd81/groot/releases/download/v1.0.0/groot-linux-amd64.zip
unzip groot-linux-amd64.zip
chmod +x groot
mv groot /usr/local/bin/groot

# macOS
wget https://github.com/zfd81/groot/releases/download/v1.0.0/groot-darwin-arm64.zip
unzip groot-darwin-arm64.zip
chmod +x groot
mv groot /usr/local/bin/groot

# Windows
# 下载 https://github.com/zfd81/groot/releases/download/v1.0.0/groot-windows-amd64.zip
# 解压后得到 groot.exe
```

#### 方式二：源码编译

```bash
# 克隆仓库
git clone https://github.com/zfd81/groot.git
cd groot

# 编译当前平台
go build -o dist/groot ./cmd/groot

# 或使用 Makefile
make build            # 编译当前平台（含 Web 界面）
make build-all        # 编译所有平台并打包 zip（macOS/Linux/Windows，含 Web 界面）

# 运行
./dist/groot
```

> **关于 Web 界面：** Web 前端在 Go 编译时通过 `go:embed` 嵌入二进制。`make build` 与
> `make build-all` 会先构建前端（需要 Node.js 18+）再编译，其中 `make build-all` 前端只构建一次，
> 三个平台共享同一份产物。`make build-darwin` / `build-linux` / `build-windows` / `build-go`
> **不会**构建前端，直接复用 `web/dist/` 中现有的产物——全新 clone 后单独执行这些命令得到的
> 二进制不包含 Web 界面（访问 `/ui/` 显示未构建提示页，API 功能不受影响）；若之前构建过前端，
> 则嵌入的是该版本。修改前端代码后，需重新执行 `make web`（或 `make build`）才能更新界面。

**Makefile 编译命令：**

| 命令 | 说明 |
|------|------|
| `make build` | 构建前端 + 编译当前平台可执行文件（`dist/groot`） |
| `make build-all` | 构建前端 + 编译三个平台并打包为 zip |
| `make build-darwin` | 编译 macOS ARM64 并打包（复用现有前端产物） |
| `make build-linux` | 编译 Linux AMD64 并打包（复用现有前端产物） |
| `make build-windows` | 编译 Windows AMD64 并打包（复用现有前端产物） |
| `make build-go` | 仅编译当前平台后端（复用现有前端产物，无需 Node.js） |
| `make web` | 仅构建 Web 前端（输出到 `web/dist/`） |
| `make clean` | 清理编译产物（删除 `dist/`） |

**编译产物（`make build-all`）：**

| 文件 | 平台 | 解压后 |
|------|------|--------|
| `dist/groot-darwin-arm64.zip` | macOS ARM64 | `groot` |
| `dist/groot-linux-amd64.zip` | Linux AMD64 | `groot` |
| `dist/groot-windows-amd64.zip` | Windows AMD64 | `groot.exe` |

三个 zip 可直接上传 GitHub Release 作为发布产物（即「方式一」的下载来源）；整个 `dist/` 目录被 gitignore，不入库。

> **关于分发：** zip 内不含目录层级，解压即得可执行文件。编译产物是**单文件自包含程序**，Web 界面与 SQLite 引擎都编译进了同一个二进制，
> 目标机器无需安装 Node.js、SQLite、C 运行库或任何第三方组件，拷贝过去直接运行即可。
> 全部数据库驱动（SQLite / MySQL / PostgreSQL）均为纯 Go 实现，不需要 cgo，
> 因此 `make build-all` 可在一台开发机上一次性交叉编译出三个平台的完整可用产物。

### 2.3 工作目录结构

Groot 启动时会创建一个工作目录（Home 目录），默认位置为 `~/.groot`，可通过环境变量 `GROOT_HOME` 更改。

```
{GROOT_HOME}/
├── bootstrap.yaml                 # 配置文件（服务、日志、数据库连接等启动配置）
├── groot.db                       # SQLite 数据库文件（默认模式；MySQL/PG 模式下无此文件）
├── agents/                        # 全部 Agent 的定义目录
│   ├── groot/                     # 默认 Agent
│   │   ├── agent.md               # 定义文件，正文是系统提示词
│   │   ├── mcp/                   # 该 Agent 的 MCP 配置
│   │   │   └── {mcp-name}.json
│   │   └── skills/                # 该 Agent 的 Skills
│   │       └── {skill-name}/SKILL.md
│   └── {agent-name}/              # 其他 Agent，目录名即 Agent 名
│       ├── agent.md               # 定义文件（frontmatter + 系统提示词）
│       ├── mcp/
│       │   └── {mcp-name}.json
│       └── skills/
│           └── {skill-name}/SKILL.md
├── plugins/                       # Python 插件根目录（groot plugins init 创建布局）
│   ├── plugin.yaml                # 全局配置（启动/请求超时、插件权限点）
│   ├── requirements.txt           # 基础依赖（fastapi、uvicorn、python-multipart）
│   ├── .venv/                     # 共享虚拟环境，由 groot plugins init 创建
│   ├── .sdk/                      # 运行时解压的 Python SDK
│   ├── _template/                 # 手工复制用模板副本；groot plugins create 使用内嵌模板
│   └── {plugin-name}/             # 插件（如 my-plugin）
├── logs/                          # 日志目录
│   └── groot-{date}.log           # 日志文件
```

> **运行时数据存储在数据库中：** 会话与对话历史、附件内容、集群成员注册信息统一存储在数据库中（默认 SQLite，文件为 `{GROOT_HOME}/groot.db`；可通过 `bootstrap.yaml` 切换为 MySQL/PostgreSQL），没有对应的文件目录。

### 2.4 目录说明

**固定目录/文件（不可配置）：**

| 目录/文件 | 说明 |
|----------|------|
| `bootstrap.yaml` | 启动配置文件（服务监听、日志、数据库连接等），业务配置在 Web 设置面板中维护；默认全注释即 SQLite 本地模式 |
| `agents/` | 全部 Agent 的定义目录（固定位置），一级目录名即 Agent 名，详见 [5.3 多 Agent](#53-多-agent) |
| `agents/groot/` | 默认 Agent 的目录，启动时缺失会自动创建 |
| `agents/{name}/agent.md` | Agent 定义文件，正文是系统提示词；启动时加载，修改后重启服务生效 |
| `agents/{name}/skills/` | 该 Agent 的 Skills 定义目录，支持热插拔 |
| `agents/{name}/mcp/` | 该 Agent 的 MCP 工具配置目录，修改需重启服务 |
| `plugins/` | Python 插件根目录（固定位置），`groot plugins init` 创建布局，详见 [7.8](#78-python-插件---插件托管与-pluginsname) |

**可配置目录（支持相对/绝对路径）：**

| 目录/文件 | 说明 |
|----------|------|
| `logs/` | 日志存储目录（默认位置），可通过 `logging.file.directory` 配置 |

> **说明：** `logs` 目录支持通过配置文件修改位置，详见 [四、配置详解](#四配置详解)。固定目录（`agents/` 及各 Agent 目录下的 `mcp/`、`skills/`）位置不可更改。

### 2.5 工作目录配置方式

| 方式 | 示例 | 优先级 |
|------|------|--------|
| 环境变量 | `export GROOT_HOME=/opt/groot` | 高 |
| 默认值 | `~/.groot` | 低 |

### 2.6 环境变量

**固定环境变量：**

| 变量 | 说明 | 默认值 |
|------|------|--------|
| `GROOT_HOME` | 工作目录 | `~/.groot` |

**用户自定义环境变量：**

配置文件与 Web UI 模型配置中 `${VAR_NAME}` 引用的变量名由用户自定义，是否需要设置取决于填写方式：

```bash
# 示例（变量名可自定义）
export OPENAI_API_KEY="sk-xxxx"
export DEEPSEEK_API_KEY="sk-xxxx"
```

> **判断方法：** 配置中有 `${VAR_NAME}` 引用则需设置，直接写密钥则不需要。

### 2.7 配置文件

`groot init` 会生成一个配置文件：

| 文件 | 用途 |
|------|------|
| `~/.groot/bootstrap.yaml` | 启动配置文件（服务监听、日志、数据库连接及常驻组件构造参数），默认全注释即 SQLite 本地模式 |

`bootstrap.yaml` 中所有配置项均已注释并标注默认值，按需取消注释即可；改动本文件需重启服务生效。

> **业务配置不在配置文件中**：模型、限流、附件限制、记忆、推理循环、委派等业务配置存放在数据库配置表中，登录 Web 界面后在设置面板中维护，保存即生效。模型配置在 设置 → 模型，其余业务配置在 设置 → 配置。

> 完整配置项说明见 [四、配置详解](#四配置详解)，数据库配置见 [4.7 数据库配置（bootstrap.yaml）](#47-数据库配置bootstrapyaml)。

### 2.8 停止服务

```bash
# 发送终止信号
kill -SIGTERM <pid>

# 或使用 Ctrl+C（前台运行时）
```

服务会优雅关闭：
- 停止接受新请求
- 等待当前对话完成（超时 30 秒）
- 停止统一调度器（gocron）
- 关闭 MCP 连接
- 刷新日志
- 退出程序

## 三、快速开始

> 如果还没安装 Groot，请先查看 [二、安装部署](#二安装部署)。

### 3.1 初始化

```bash
groot init
```

初始化会在 `~/.groot` 下生成 `bootstrap.yaml`（全注释模板，权限 0600）、默认 Agent 的目录 `agents/groot/`（含空的 `agent.md` 与 `mcp/`、`skills/`）以及 `logs/`。JWT 签名密钥由服务首次启动时自动生成并存入数据库，init 不生成密钥。数据默认使用 SQLite 本地存储，零配置即可运行；如需 MySQL/PostgreSQL，见 [4.7 数据库配置](#47-数据库配置bootstrapyaml)。如需 Python 插件能力，执行 `groot plugins init` 创建布局、共享虚拟环境并安装基础依赖（可选）。

### 3.2 启动服务

```bash
groot
```

`groot` 以「监督进程 + 工作进程」方式运行：监督进程只负责拉起工作进程，业务全部在工作进程中执行。工作进程异常退出时监督进程会自动重新拉起，并支持在 Web 界面中重启实例。`ps` 中会看到两个 `groot` 进程，属正常现象。

### 3.3 打开 Web 界面

服务启动后，浏览器访问：

```
http://localhost:8080/ui/
```

即可使用图形化界面聊天、查看历史会话与服务状态。界面内容随二进制一起分发，无需单独部署前端。

**主要功能：**

| 功能 | 说明 |
|------|------|
| 聊天 | 与 Agent 对话，流式输出，展示思考过程与工具调用详情；每条回复底部展示所用模型、token 用量与用时；支持上传附件（含预览与删除）、切换模型与 Agent、中断执行中的对话 |
| 语音朗读 | 设置了默认 TTS 模型后，聊天窗口顶部栏出现喇叭开关（默认开启，状态保存在浏览器本地）：开启时回复在流式输出过程中按句合成并连续播放；每条回复底部有一个小喇叭，点击可朗读或停止朗读该条内容。音色、风格指令在 设置 → 通用 的「语音朗读」分组中配置，见 [4.3 配置字段详解](#43-配置字段详解) |
| 会话管理 | 侧边栏查看历史会话列表、继续会话、分页加载 |
| 会话搜索 | 侧边栏搜索图标或快捷键 `Ctrl`/`⌘` + `K`，按关键词搜索历史对话的指令与执行结果，点击结果跳转到对应会话并定位轮次 |
| 会话日志 | 顶部栏「查看日志」按钮，查看当前会话的运行日志（扫描最近 7 天，最多 1000 条），支持按级别过滤 |
| 资源监控 | 顶部栏资源监控图标打开查询式模态弹窗，查看各主机 CPU、物理内存及 Groot 工作进程内存，详见下文「资源监控」 |
| 文件面板 | 顶部栏文件夹图标打开右侧面板，浏览 Groot home 目录（`~/.groot`）：树形导航、文件预览（Markdown 渲染/代码高亮/图片）、在线编辑（Markdown 支持分屏实时预览）、下载。头部按 Skill / MCP / Agent / Plugin 四组资源提供「新建」与「上传」，Plugin 组在 `plugins/` 存在时显示；`agents`、`agents/groot`、`plugins` 是系统目录，只提供配置同步，非默认 Agent 目录可改名与递归删除，插件目录可改名、上传文件、上传目录与递归删除，含 `SKILL.md` 常规文件的技能目录可整体递归删除，`plugins/.sdk`、`.venv`、`_template` 完全不可见。`bootstrap.yaml`（及老部署迁移遗留的 `config.yaml`、`env.yaml`）为只读，`groot.db` 不显示。MySQL/PostgreSQL 模式下 `agents` 与 `plugins` 的配置可在本地与数据库之间同步，见 [4.7.1](#471-配置同步web-工作空间) |

**资源监控：**

- 对话页右上角工具栏在工作空间收起时依次显示日志、资源监控、工作空间图标，工作空间图标位于最右侧；工作空间展开时，这三个入口中顶部只保留日志和资源监控图标，工作空间的收起图标保留在右侧面板头部；默认 TTS 模型的朗读开关不受此布局影响。点击资源监控后打开与「查询」同类型的居中模态弹窗，不切换路由、不改变当前会话，也不改变文件面板。
- 弹窗打开时立即查询，之后每 3 秒自动刷新，也可手动刷新；刷新间隔从上次请求完成后计算，在途请求不叠加。关闭弹窗停止轮询，浏览器页面隐藏时暂停，重新可见时立即刷新。整轮刷新失败会保留上次成功快照，显示「刷新失败，当前展示的是上次数据」和成功时间，不能视为本轮实时数据。弹窗高度只随浏览器窗口变化，桌面上下各保留 50px；内容超出时主体区域滚动、顶部工具行保持可见。当前提供服务的实例所在主机标为「当前主机」并置顶，该实例标为「当前实例」。
- 浏览器请求的 `GET /web/monitoring/overview` 每次只读取一次集群成员清单。当前实例直接在进程内采样，其他成员通过各自现有 HTTP 服务的 `GET /web/monitoring/local` 并行查询，最多同时处理 8 个成员。每个远端请求上限 1.5 秒，包括成员清单读取在内的整轮聚合上限 2 秒；超时、拒绝连接、地址错误、认证失败、非 200、非 JSON、响应超过 64 KiB、字段非法或身份不符只使对应实例查询失败，不取消其他实例查询，也不在当轮自动重试。实例间监控请求使用独立直连传输，不读取 `HTTP_PROXY`、`HTTPS_PROXY`、`NO_PROXY` 等环境代理配置。
- 主机卡片展示整机 CPU 使用率和逻辑核心数，以及物理内存的已用量、总量和使用率；物理内存不包含 Swap。每个工作进程只在收到本机监控请求时采样，没有后台定时采集器。CPU 使用率由相邻两次请求的整机累计计数计算，首次没有基线时显示 `—`，不写成 0，也不使用启动以来的平均值；后续正常刷新通常从第二次约 3 秒区间开始显示。本机返回的 `host_id` 与 `hostname` 去除首尾空白后必须非空且 UTF-8 编码不超过 128 字节（多字节字符按字节计数），本机生产者与远端消费端均执行这一限制；主机身份为空或超过 128 字节时，该实例不执行系统采样并整体查询失败，进入「主机归属待确认」组，其他实例继续正常查询，不截断主机名或伪造替代身份。
- 实例表格依次展示地址、角色、PID、工作进程 RSS、RSS 占主机物理总内存的百分比、处理中、已结束和状态。「占总内存」按 `工作进程 RSS / 主机物理总内存 × 100%` 计算，不是占主机已用内存的比例。RSS 只统计对应 Groot 工作进程，不包含监督进程，也不递归汇总 Agent、MCP、Python 插件或其他子进程。
- 「处理中」只统计已进入执行且尚未结束的顶层 `/chat/completions` 请求；子 Agent 委派、ReAct 轮次、工具调用、删除会话的临时占位、监控刷新及其他 HTTP 请求不计入。「已结束」统计当前工作进程启动以来已结束执行的顶层对话，包含正常完成、执行失败和取消，记录保存失败仍计入；未进入执行的请求不计入。进程重启后已结束从 0 重新开始。有效计数 0 显示 0；查询失败时该实例保留地址、角色和 PID，指标与计数显示 `—`，状态显示「查询失败」。
- 查询失败的实例统一归入「主机归属待确认」，不通过 IP、端口、角色或同机其他实例猜测主机归属；仅当该组包含当前实例时才标为当前主机。同机查询成功的实例仍保留有效主机指标，主机快照取成功响应中 `sampled_at` 最新的一份。单次远端故障不会抹掉其他成功实例的结果，但本功能不展示故障前最后一轮指标；只有整轮聚合刷新失败时才使用上述带警告的上次成功快照。
- 多主机监控仍要求所有实例连接同一个 MySQL/PostgreSQL 数据库以共享成员清单，SQLite 仅支持同机单实例或多实例监控。成员登记的主机地址和端口必须能被查询方直接访问，主机名需唯一稳定，各节点时钟需同步以通过签名时间校验。成员地址只接受主机名/IP 与端口，不接受 scheme、路径、Query、用户信息或另行拼接的端口。
- 实例间接口使用集群共享的认证密钥进行 HMAC-SHA256 签名，时间戳允许偏差 ±30 秒；密钥轮换后前一个密钥只在最后一次观察到变化后保留不足 60 秒用于验签。该接口不转发浏览器 Cookie，也不复用业务 API Key。所有实例必须运行同一实时查询协议版本，不提供旧监控接口、数据库快照或混合版本兼容。签名不是加密：当前内部查询使用 HTTP，不提供传输加密，跨不可信网络部署需另行建立可信网络边界。
- 指标只存在于本次请求和进程内存中，不启动定时 UPSERT，不建立、读取或维护 `instance_metrics`，也不保存历史。已有数据库若遗留 `instance_metrics` 表，会被完全忽略；Groot 不迁移、不删除该表，也不自动清空任何数据库，是否手工清理由用户决定。无需为启用本功能重建整个数据库。
- 本功能只显示当前状态，不提供历史记录或趋势曲线，不采集 GPU 指标，也不提供监督进程或子进程的独立内存行。

> **已有数据库说明：** 实时监控不依赖 `instance_metrics`。遗留的该表会被忽略且保持原样，不迁移、不删除，是否手工清理由用户决定；不需要为本功能重建整个数据库。其他表仍遵循 [4.7 数据库配置](#47-数据库配置bootstrapyaml) 的「只新建」策略，确有结构变更时才由使用者评估手工重建的风险。Groot 不会代替使用者删库；重建会丢失会话历史、附件、集群成员和配置等数据。

**设置界面导航**（右上角进入）：

| 菜单 | 说明 |
|------|------|
| 通用 | 界面语言（中文/English）、外观主题（浅色/深色/跟随系统）、运行环境信息（工作目录、数据库类型、日志目录） |
| 模型 | 模型管理（创建、编辑、删除、启用/禁用、测试连接、设置默认对话 / ASR / 视觉 / TTS 模型），见 [3.4 创建模型](#34-创建模型) |
| Agents | 以卡片展示全部 Agent（`groot` 在首位），每个卡片显示所配置的模型（未配置时显示默认对话模型并附灰色「默认」标签，两者均未配置时显示「未配置」）与可委派名单，并可查看定义文件（`agent.md`）、Skills 列表和 MCP 工具 |
| API Keys | API Key 管理（创建、查看、复制、删除），见 [3.5 第一次调用](#35-第一次调用) |
| 集群管理 | 查看集群成员列表（地址、角色、进程 PID、心跳时间，Leader 排首位，当前实例标「本机」）并可重启指定实例；SQLite 单机多实例与 MySQL/PostgreSQL 集群均适用 |
| 修改密码 | 修改登录密码 |

Web 界面登录认证始终启用：

- **首次使用**：用户表为空时自动进入「创建用户」页面，输入用户名、密码（至少 8 位）和确认密码完成创建，随后跳转登录页登录。
- **日常使用**：输入用户名和密码登录。登录会话有效期 1 小时，活跃使用时自动续期。
- **修改密码**：在「设置 → 修改密码」中输入原始密码、新密码和确认新密码。修改成功后其他浏览器的登录会话立即失效。
- **重置用户**：忘记密码时在服务器上执行 `groot user reset`（删除用户表全部数据），重启服务后重新进入创建用户流程。

> 用户名和密码保存在数据库中（密码以 bcrypt 加密存储），无需任何配置。
> 经 https 反向代理部署时，会话 Cookie 会根据 `X-Forwarded-Proto` 自动置 `Secure`。

### 3.4 创建模型

模型配置通过 Web UI 管理：登录后进入 **设置 → 模型**，点击「新建模型」，填写模型名称、API 地址（`base_url`）、API 密钥（`api_key`）和 Model ID 后保存。首个创建的模型自动成为默认对话模型；默认 ASR 模型、默认视觉模型、默认 TTS 模型在模型卡片的「···」菜单中设置。

- 可创建、编辑、删除模型，设置默认对话 / ASR / 视觉 / TTS 模型，启用/禁用模型并测试连接；ASR 模型用于音频转录，视觉模型用于图片解析，TTS 模型用于文本转语音
- API Key 支持填写 `${ENV_VAR}` 引用环境变量，例如填写 `${OPENAI_API_KEY}` 后：

```bash
export OPENAI_API_KEY="sk-xxxx"
```

> **从旧版本升级**：原 `config.yaml` 中的 `llm` 配置不再生效，需登录 Web UI 在 设置 → 模型 中重新创建模型。

### 3.5 第一次调用

API 认证始终开启，调用前先创建 API Key：登录 Web 界面，进入 **设置 → API Keys**，创建时设置名称、租户、过期时间与权限范围，创建后复制 Key。

API 请求统一用 `Authorization: Bearer <API Key>` 携带凭证。会话类接口（`/chat/*`、`/sess/*`）还需要声明当前用户：`POST /chat/completions` 用请求体字段 `user`，其余会话类接口用请求头 `user`。groot 以（Key 所属租户，用户）记录会话归属：

```bash
curl -X POST http://localhost:8080/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer 在Web界面创建的APIKey" \
  -d '{"user": "alice", "messages": [{"role": "user", "content": "你好，请介绍一下你自己"}]}'
```

响应是标准的 OpenAI `chat.completion` 对象，另带扩展字段 `session_id`：

```json
{
  "id": "20260419103000523_k3f9",
  "object": "chat.completion",
  "created": 1762056000,
  "model": "qwen-max",
  "session_id": "20260419103000523_a1b2",
  "choices": [
    {
      "index": 0,
      "message": { "role": "assistant", "content": "你好，我是 Groot……" },
      "finish_reason": "stop"
    }
  ],
  "usage": { "prompt_tokens": 32, "completion_tokens": 128, "total_tokens": 160 }
}
```

> 路径不带 `/v1` 前缀，`base_url` 直接写 `http://localhost:8080` 即可。如果反向代理把 `/v1/*` 改写到 `/*`，也可以把 `base_url` 写成 `http://localhost:8080/v1`。
>
> 更多安装方式见 [二、安装部署](#二安装部署)，完整配置说明见 [四、配置详解](#四配置详解)，API 详细说明见 [七、REST API](#七rest-api)。

### 3.6 从老版本升级

老版本使用 `config.yaml` + `env.yaml` 两个配置文件。升级到当前版本无需手工迁移，新版本服务在原工作目录上**首次启动时自动完成迁移**：

- `config.yaml` 中的启动项（server、logging 等）与 `env.yaml` 中的 `database` 节合并生成 `bootstrap.yaml`
- 业务配置项（记忆、推理循环、委派、附件、限流等）与 JWT 签名密钥迁入数据库配置表，此后经 Web 设置面板维护
- 老文件 `config.yaml`、`env.yaml` 原地保留但不再生效（文件面板中以只读展示），确认迁移无误后可自行删除
- JWT 签名密钥原样迁入配置表，**已签发的 API Key 不受影响**，无需重新创建
- 单进程运行参数 `--single-process` 已移除，Groot 仅以「监督进程 + 工作进程」双进程方式运行；启动脚本中仍带该参数会在参数解析阶段报错（退出码 2），删除该参数即可
- 老配置中的 `message` 节（队列参数与 webhook / email 渠道）不再使用，迁移时忽略

如迁移结果不符合预期，删除生成的 `bootstrap.yaml` 后重启服务即可重新触发文件侧迁移（配置表中已有的键不会被覆盖）。

工作目录中的 `GROOT.md` 与根目录下的 `skills/`、`mcp/`、`subagents/` 不会自动迁移，需按 [附录 E.2](#e2-从旧目录布局手工搬移) 的步骤手工搬到 `agents/` 下。

---

## 四、配置详解

### 4.1 配置文件位置

配置文件由 `groot init` 生成：

- `{GROOT_HOME}/bootstrap.yaml`：启动配置（服务监听、日志、数据库连接及常驻组件构造参数），权限 0600

未初始化直接启动会报错并提示先运行 `groot init`。

业务配置（模型、记忆、推理循环、委派、附件、限流等）不在配置文件中，存放于数据库配置表，登录 Web 界面后在设置面板中维护，保存即生效（见 [4.3 配置字段详解](#43-配置字段详解)）。

### 4.2 完整配置文件示例

`bootstrap.yaml` 的全部配置项如下。每一项都有代码默认值，`groot init` 生成的模板保持全注释即可正常启动（即 SQLite 本地模式），只需取消注释并修改需要变动的行；**改动本文件需重启服务生效**。

```yaml
# Groot 配置文件（bootstrap.yaml）

# Agent 元信息
agent:
  name: groot                      # Agent 名称
  version: 1.0.0                   # Agent 版本号

# HTTP 服务配置
server:
  host: 0.0.0.0                    # 服务监听地址
  port: 8080                       # 服务监听端口

# 日志配置
logging:
  level: info                      # 日志级别：debug/info/warn/error
  format: json                     # 日志格式：json/text
  output: [stdout, file]           # 输出目标：stdout/file（可同时输出）
  file:
    directory: logs                # 日志文件目录（相对路径以 GROOT_HOME 为基准）
    filename_pattern: groot-{date}.log  # 文件名模式，{date} 替换为 YYYY-MM-DD
    max_age: 7                     # 日志保留天数

# 调度器构造参数
schedule:
  max_concurrent_tasks: 3          # 最大并发执行任务数

# 限流后台协程（限流开关与各项阈值在 Web 设置面板中配置）
security:
  rate_limit:
    cleanup_interval: 5m           # 空闲限流器清理间隔

# 数据库配置（整节省略即 SQLite 本地模式；MySQL/PostgreSQL 示例见 4.7）
#database:
#  driver: mysql
#  dsn: "user:${GROOT_DB_PASSWORD}@tcp(host:3306)/groot?charset=utf8mb4&parseTime=True&loc=UTC"
```

### 4.3 配置字段详解

#### Agent 配置

| 字段 | 必需 | 说明 |
|------|------|------|
| `name` | 否 | Agent 名称，用于日志标识，默认 `groot` |
| `version` | 否 | Agent 版本号，默认 `1.0.0` |

#### Server 配置

| 字段 | 必需 | 说明 |
|------|------|------|
| `host` | 否 | 监听地址，默认 `0.0.0.0`（所有网卡） |
| `port` | 否 | 监听端口，默认 `8080` |

#### 模型配置（Web UI 管理）

模型配置通过 Web UI 管理：登录后进入 **设置 → 模型**，可创建、编辑、删除模型，设置默认对话 / ASR / 视觉 / TTS 模型，启用/禁用模型并测试连接。API Key 支持填写 `${ENV_VAR}` 引用环境变量。模型配置存储在数据库中，增删改**立即生效，无需重启**。

模型参数说明（在 Web UI 表单中填写）：

| 字段 | 必填 | 说明 |
|------|------|------|
| 模型名称 | **是** | 模型的逻辑名称，全局唯一，即请求体 `model` 字段的取值，也是 `GET /models` 列出的 `id` |
| `base_url` | **是** | LLM API 地址（OpenAI 兼容协议），如 `http://host:8000/v1`；末尾缺少 `/v1` 时自动补齐，`http://host:8000` 与 `http://host:8000/v1` 等价 |
| `api_key` | **是** | API 密钥，支持 `${VAR_NAME}` 引用环境变量 |
| `model` | **是** | 实际调用时的模型名称（Model ID） |
| `max_completion_tokens` | 否 | 最大输出 Token 数，默认 `4096` |
| `max_context_tokens` | 否 | 输入上下文 Token 预算，超出时自动截断最早的历史轮次，`0` 表示不限制，默认 `0` |
| `temperature` | 否 | 输出随机性（0.0~2.0），默认 `0.7` |
| `top_p` | 否 | 核采样系数（0.0~1.0），默认 `1.0` |
| `frequency_penalty` | 否 | 频率惩罚（-2.0~2.0），默认 `0.0` |
| `presence_penalty` | 否 | 存在惩罚（-2.0~2.0），默认 `0.0` |
| `seed` | 否 | 随机种子，`0` 表示不设置 |
| `stop` | 否 | 停止序列列表，默认空 |
| `thinking` | 否 | 深度思考模式（Qwen/DeepSeek 等），默认 `false` |

默认模型规则：

- 模型有四种默认类型：默认对话模型、默认 ASR 模型、默认视觉模型、默认 TTS 模型；每种类型至多一个模型持有，一个模型可同时持有多种
- ASR 模型用于音频转录（`/audio/transcriptions`，音频转文字），视觉模型用于图片解析（`/image/understanding`，图片转文字），TTS 模型用于文本转语音（`/audio/speech`，文字转音频）
- 调用方不指定模型时按用途取对应默认：对话取默认对话模型，音频转录取默认 ASR 模型，图片解析取默认视觉模型，文本转语音取默认 TTS 模型
- 首个创建的模型自动成为默认对话模型；默认 ASR、默认视觉、默认 TTS 模型需手动设置
- 持有任一默认类型的模型不允许删除或禁用，需先取消其默认标记
- 默认 ASR、默认视觉、默认 TTS 可直接取消；默认对话不能取消，只能通过把其他模型设为默认对话模型来转移
- 禁用的模型不可设为默认，也不会出现在聊天下拉框中；持有 ASR 或 TTS 默认标记的模型是语音模型，同样不进入聊天下拉框

> **从旧版本升级**：原 `config.yaml` 中的 `llm` 配置不再生效，需登录 Web UI 在 设置 → 模型 中重新创建模型。

> **目录固定**：每个 Agent 的 Skills 目录固定为 `{GROOT_HOME}/agents/{name}/skills`，无需配置。Skills 热插拔天然支持，无需配置开关。

#### Schedule 配置

`bootstrap.yaml` 中承载调度器的构造参数：

| 字段 | 必需 | 说明 |
|------|------|------|
| `max_concurrent_tasks` | 否 | 最大并发执行任务数，超出的任务跳过当次执行，默认 `3` |

> 调度器用于运行系统内置作业（集群消息清理），不面向对话创建任务。

#### Security 配置

`bootstrap.yaml` 中只承载限流后台协程的定时参数：

| 字段 | 必需 | 说明 |
|------|------|------|
| `rate_limit.cleanup_interval` | 否 | 空闲限流器清理间隔，默认 `5m` |

限流开关与各项阈值（启用开关、默认/全局的 QPS 与并发）在 Web 设置面板中维护，见下文 [业务配置（Web 设置面板）](#业务配置web-设置面板)。

**JWT 签名密钥**存放在数据库配置表中，不在配置文件里，登录 Web 界面后在 **设置 → 配置 → 认证** 分组中维护（本分组改动需重启服务生效）：

- JWT 签名密钥（`security.auth.secret`）：服务首次启动时自动生成并写入配置表，`groot init` 不生成密钥。集群各节点共享同一数据库即共享同一密钥，A 节点签发的 API Key 在 B 节点可以验证
- 密钥不以明文经界面或接口暴露，面板只展示脱敏值；需要更换时点击「重新生成」（带二次确认），**更换后所有已签发的 API Key 立即失效**，重启各节点后生效。亦可直接改数据库配置表

> **速率限制说明：**
> - **限流维度**：按 API Key 名称（caller）维度限流
> - **容错降级**：限流器配置异常时自动禁用限流，不影响服务正常启动

> **API 认证说明：**
> - **API 认证始终开启**：对外 API 请求需在 `Authorization: Bearer <API Key>` 请求头中携带 API Key
> - **API Key 管理**：登录 Web 界面，进入 **设置 → API Keys** 创建；每个 Key 设置名称、租户、过期时间（1天/7天/1个月/半年/1年/10年）与权限范围，创建后可随时查看、复制，删除后立即失效
> - **权限点**：`chat`、`status`、`detail`、`history`、`session`、`delete`、`all`（各权限对应的 API 见 [4.5 权限说明](#45-权限说明)）
> - **租户与用户**：每个 Key 绑定一个租户，会话按（租户，用户）记录归属；调用会话类接口时须声明用户（`POST /chat/completions` 用请求体 `user`，其余会话类接口用请求头 `user`），详见 [4.5 权限说明](#45-权限说明)

> **Web 登录说明：**
> - Web 界面登录认证始终启用，无需配置；用户名和密码保存在数据库 `users` 表中（密码 bcrypt 加密），首次访问 Web 界面时引导创建
> - 登录成功后下发 HttpOnly Cookie（`groot_web_session`），会话令牌保存在服务端内存中，进程重启后需重新登录；会话有效期固定 1 小时，活跃访问自动续期
> - 会话 Cookie 的 `Secure` 标志自动判断：TLS 直连或反向代理注入 `X-Forwarded-Proto: https` 时置位
> - 受 API 认证保护的端点同时接受 Cookie 与 `Authorization: Bearer` 两种凭证，程序化调用不受影响；Web 会话通过后即赋予 `all` 等效权限（登录用户即管理员）
> - 登录失败限速以真实 TCP 对端地址为来源键（不采信 `X-Forwarded-For`）；同一来源在 10 分钟滑动窗口内失败达 5 次后暂时拒绝登录，返回 `429`；另设全局兜底，窗口内所有来源合计失败过多时一律锁定
> - 忘记密码时在服务器上执行 `groot user reset` 重置用户，重启服务后重新创建

#### Logging 配置

| 字段 | 必需 | 说明 |
|------|------|------|
| `level` | 否 | 日志级别：`debug`/`info`/`warn`/`error`，默认 `info` |
| `format` | 否 | 日志格式：`json`/`text`，默认 `json` |
| `output` | 否 | 输出目标：`[stdout, file]`，可同时输出 |
| `file.directory` | 否 | 日志文件目录，默认 `logs` |
| `file.filename_pattern` | 否 | 文件名模式，`{date}` 替换为 YYYY-MM-DD |
| `file.max_age` | 否 | 日志保留天数，默认 `7` |

#### 业务配置（Web 设置面板）

记忆、推理循环、委派、附件、限流、认证等业务配置存放在数据库配置表中，登录 Web 界面后在 **设置 → 配置** 中按分组维护，**保存即生效**，无需重启（「认证」分组例外：启动时读取一次，改动需重启生效）。集群部署时各节点共享同一数据库，业务配置天然共享同一份值。

| 面板分组 | 面板项 | 默认值 | 说明 |
|------|------|------|------|
| 记忆 | 上下文轮次 | `20` | 每次请求带给模型的历史对话轮数，`-1` 表示不限制 |
| 推理循环 | 最大迭代次数 | `20` | 单次任务中「思考—调用工具」的最多轮数（ReAct 循环） |
| 推理循环 | 单步超时（秒） | `60` | 一次模型调用的最长等待时间 |
| 推理循环 | 错误重试次数 | `2` | 单步失败后的重试次数，`0` 表示不重试 |
| 委派 | 并发上限 | `5` | 同时运行的被委派执行数上限（全实例共享，超出时排队），对保存后新发起的委派生效 |
| 委派 | 委派层数上限 | `3` | 顶层执行之下允许的委派层数（`max_depth`），取值 1 到 10，对保存后的下一次请求生效 |
| 委派 | 执行超时 | `5m` | 单次委派的执行时限（Go duration 格式，如 `5m`/`90s`，排队不计入） |
| 委派 | 任务描述上限 | `16000` | `call_agent` 工具 `task` 参数最大字符数；超出时返回可纠正的工具结果，告知模型该上限与实际长度，模型可缩短后重试 |
| 委派 | 返回结果上限 | `8000` | 委派结果的最大字符数，超出截断并附警告 |
| 附件 | 单文件上限（MB） | `50` | 单个附件允许的最大体积 |
| 附件 | 单次合计上限（MB） | `100` | 一次上传所有附件的体积之和上限 |
| 附件 | 单次数量上限 | `10` | 一次最多上传的附件个数 |
| 附件 | 允许的扩展名 | 空 | 逗号分隔（如 `.png, .jpg, .pdf`），留空表示不限制类型 |
| 限流 | 启用限流 | 关 | 按调用方限制接口的请求速率与并发；已建立的调用方保留原上限，新调用方按新值 |
| 限流 | 默认 QPS | `10` | 每个调用方每秒允许的请求数，`0` 表示不限制 |
| 限流 | 默认并发 | `5` | 每个调用方同时进行的对话数上限（仅 `/chat/completions` 生效），`0` 表示不限制 |
| 限流 | 全局 QPS | `0` | 所有调用方合计的每秒请求数上限，`0` 表示不限制 |
| 限流 | 全局并发 | `0` | 所有调用方合计的同时对话数上限，`0` 表示不限制 |
| 认证 | 签名密钥 | 首次启动自动生成 | 只展示脱敏值；「重新生成」更换密钥（带二次确认），所有已签发的 API Key 立即失效；**改动需重启生效** |

> **说明：**
> - 「委派」分组是 Agent 之间委派的参数；每个 Agent 的 `agent.md`、MCP 与 Skills 配置放在 `{GROOT_HOME}/agents/<name>/` 下，详见 [五、扩展能力](#五扩展能力) 中的「5.3 多 Agent」
> - 语音输入在 **设置 → 通用** 的「语音输入」分组中维护，同样存放于配置表。在设置中选定识别模型后，聊天输入框即显示话筒按钮；取消选择后按钮隐藏。该模型只作用于 Web 界面的语音输入。浏览器只允许在安全上下文中使用麦克风：通过 `http://` 访问非 `localhost` 地址时无法录音，请改用 HTTPS 或 `localhost` 访问
> - 语音朗读（文本转语音）在 **设置 → 通用** 的「语音朗读」分组中维护，两个字段存放于配置表：`speech.voice` 音色（音色名，不同模型可选值不同，如 OpenAI 系的 `alloy`、Qwen3-TTS 的 `vivian`，合成时作为规范字段 `voice` 下发）、`speech.instructions` 风格指令（朗读风格描述，仅支持指令的模型有效）。留空的字段不下发给 TTS 上游，由模型取默认行为。这些值只作用于 Web 界面的朗读，对外接口 `/audio/speech` 由调用方自行传参。旧版本保存的风格指令（配置键 `speech.instruct`）不会自动迁移，升级后请在设置页重新填写

### 4.4 目录配置说明

所有目录配置支持相对路径和绝对路径：

- **相对路径**：相对于 `~/.groot` 目录（GROOT_HOME）
- **绝对路径**：直接使用指定路径

示例配置：

```yaml
# 相对路径示例（目录位于 ~/.groot/logs）
logging:
  file:
    directory: logs

# 绝对路径示例（目录位于 /data/logs）
logging:
  file:
    directory: /data/logs
```

可配置的目录包括：

| 配置项 | 默认值 | 说明 |
|--------|--------|------|
| `logging.file.directory` | `logs` | 日志文件目录（支持相对/绝对路径） |

**固定目录（不可配置）：**

| 目录 | 位置 | 说明 |
|------|------|------|
| `agents` | `{GROOT_HOME}/agents` | 全部 Agent 的定义目录，一级目录名即 Agent 名 |
| `skills` | `{GROOT_HOME}/agents/{name}/skills` | 该 Agent 的 Skills 定义目录 |
| `mcp` | `{GROOT_HOME}/agents/{name}/mcp` | 该 Agent 的 MCP 配置目录 |

### 4.5 权限说明

| 权限 | 对应 API | 说明 |
|------|---------|------|
| `chat` | POST /chat/completions、GET /models、POST /chat/{sid}/{cid}/stop、POST /audio/transcriptions、POST /audio/speech、POST /image/understanding | 执行对话、列出模型、中止对话、音频转录、文本转语音、图片解析 |
| `status` | GET /chat/status/{sid} | 查询对话状态 |
| `detail` | GET /chat/{sid}、GET /chat/{sid}/{cid}、GET /chat/{sid}/{cid}/executions | 查询对话详情与委派树 |
| `session` | GET /sess/{sid}、PATCH /sess/{sid}、GET /sess/search | 查询会话详情、重命名会话、搜索历史对话 |
| `history` | GET /sess/history | 查询会话列表 |
| `delete` | DELETE /sess/{sid} | 删除会话及其全部对话记录 |
| `all` | 以上全部 | 全部权限 |

> `GET /web/health` 不需要认证和权限，可直接访问（`groot status` 也使用该端点）。
> 权限点只作用于本章的对外 API；通过 Web 界面登录的用户即管理员，不受权限点限制。

**租户与用户隔离**

groot 面向多个业务系统后端提供服务，会话按（租户，用户）记录归属并隔离：

- **租户由 API Key 决定**：每个 API Key 创建时绑定一个租户标识（1 到 64 个字符，仅限字母、数字、下划线、短横线），多把 Key 可以属于同一租户，便于轮换 Key 而不影响会话归属。租户不可通过请求头指定或覆盖。
- **用户由调用方声明**：业务系统完成自身用户鉴权后，在每个请求中声明当前用户（格式要求同租户标识）：`POST /chat/completions` 用请求体字段 `user`，其余会话类接口用请求头 `user`。groot 信任持有有效 Key 的调用方对用户的声明。
- **会话类接口**（`POST /chat/completions`、`POST /chat/{sid}/{cid}/stop`、`GET /chat/status/{sid}`、`GET /chat/{sid}`、`GET /chat/{sid}/{cid}`、`GET /chat/{sid}/{cid}/executions`、`GET /sess/{sid}`、`PATCH /sess/{sid}`、`DELETE /sess/{sid}`、`GET /sess/history`、`GET /sess/search`）要求完整归属：Key 未绑定租户返回 `403`，错误码 `tenant_not_bound`（消息"API Key 未绑定租户"）；`user` 缺失或非法返回 `400 invalid_request`（消息"缺少或非法的 user"）。
- **归属不符等同于不存在**：读取或续写他人会话时，接口的可观测行为与会话不存在完全一致（`/chat/completions` 续聊生成新 session_id，`/chat/status` 返回 `idle`，详情、中止、重命名、删除接口返回 404），不泄漏会话 ID 是否真实存在。列表与搜索只返回当前归属的会话。
- `/audio/transcriptions`、`/audio/speech`、`/image/understanding`、`/models` 与会话无关，不要求 `user`。
- 通过 Web 界面登录的管理员不受租户与用户隔离限制，可查看、重命名、中止、删除全部会话；归属为空的旧会话同样只能由 Web 管理员查看、重命名与删除。

### 4.6 配置热更新

**支持热更新的配置：**
- 模型配置：存储在数据库中，Web 界面（设置 → 模型）增删改立即生效
- 业务配置（记忆、推理循环、委派、附件、限流）：在 Web 设置面板「配置」分区调整，保存即生效
- Skills 配置：修改 SKILL.md 文件自动生效
- API Key：创建后立即可用，删除后立即失效

**不支持热更新的配置：**
- `bootstrap.yaml` 的全部配置项（Agent 元信息、Server、Logging、数据库连接、Schedule 的 `max_concurrent_tasks`、Rate Limit 的 `cleanup_interval`）需重启服务
- JWT 签名密钥（设置面板 **设置 → 配置 → 认证** 分组维护，存于数据库配置表，启动时读取一次）需重启服务
- MCP 配置：修改 `{GROOT_HOME}/agents/<name>/mcp/*.json` 文件需重启服务
- Agent 的集合：在 `agents/` 下新增、删除、改名 Agent 目录需重启服务
- Agent 定义（`agents/<name>/agent.md` 的正文、`description`、`model`、`agents`）：启动时加载，修改后需重启服务

> 重启可在 Web 界面 **设置 → 集群管理** 中完成，无需登录服务器，见 [Q12](#q12-配置修改后需要重启吗)。

---

### 4.7 数据库配置（bootstrap.yaml）

Groot 的运行时数据（会话与对话历史、附件、集群成员信息）统一存储在数据库中。数据库连接凭据写在 `{GROOT_HOME}/bootstrap.yaml` 的 `database` 节。

**三种模式：**

| 模式 | 配置方式 | 适用场景 |
|------|---------|---------|
| SQLite（默认） | `bootstrap.yaml` 的 `database` 节保持全注释，零配置 | 单机部署，数据文件为 `{GROOT_HOME}/groot.db` |
| MySQL | 取消 MySQL 示例块注释并填写连接信息 | 多实例集群部署、集中管理数据 |
| PostgreSQL | 取消 PostgreSQL 示例块注释并填写连接信息 | 多实例集群部署、集中管理数据 |

**配置示例（MySQL）：**

```yaml
database:
  driver: mysql
  dsn: "user:${GROOT_DB_PASSWORD}@tcp(host:3306)/groot?charset=utf8mb4&parseTime=True&loc=UTC"
  max_open_conns: 20                   # 最大打开连接数（默认 20）
  max_idle_conns: 5                    # 最大空闲连接数（默认 5）
  conn_max_lifetime: 30m               # 连接最大生命周期（默认 30m）
```

**配置示例（PostgreSQL）：**

```yaml
database:
  driver: postgres
  dsn: "host=host port=5432 user=groot password=${GROOT_DB_PASSWORD} dbname=groot sslmode=disable TimeZone=UTC"
  max_open_conns: 20
  max_idle_conns: 5
  conn_max_lifetime: 30m
```

**字段说明：**

| 字段 | 必需 | 说明 |
|------|------|------|
| `driver` | 是 | 数据库驱动：`mysql` / `postgres`（缺省整节即 SQLite 模式） |
| `dsn` | 是 | 连接字符串，密码等敏感信息建议用 `${ENV_VAR}` 引用环境变量 |
| `max_open_conns` | 否 | 最大打开连接数，默认 `20` |
| `max_idle_conns` | 否 | 最大空闲连接数，默认 `5` |
| `conn_max_lifetime` | 否 | 连接最大生命周期，默认 `30m` |

**注意事项：**

- `bootstrap.yaml` 中同一时间只能存在一个 `database` 节（MySQL/PostgreSQL 二选一）
- 数据库连接只认 `bootstrap.yaml` 的 `database` 节；老部署迁移遗留的 `env.yaml` 不再生效（见 [3.6 从老版本升级](#36-从老版本升级)）
- 多实例共享同一数据库即组成集群（SQLite 模式下为同一台机器上的多个实例，MySQL/PostgreSQL 模式下可跨主机），自动进行 Leader 选举（Leader 负责运行系统内置调度作业）；成员状态可在 Web 界面 **设置 → 集群管理** 中查看，并可在该面板重启指定实例
- MySQL/PostgreSQL 模式下可在 Web 工作空间面板中将 `agents` 与 `plugins` 两类配置资源（各 Agent 的 `agent.md`、MCP 配置与 Skills，以及插件目录、`plugin.yaml` 与插件级 `requirements.txt`）在本地目录与数据库之间同步，详见 [4.7.1 配置同步](#471-配置同步web-工作空间)
- 启动时创建尚不存在的表和索引；库中已存在的表与记录保持原样，不补列、不改索引、不回填数据。表结构有变更时，手工删除历史库后重启，服务按当前建表语句重新建库：
  - SQLite：删除 `{GROOT_HOME}/groot.db`、`groot.db-shm`、`groot.db-wal`
  - MySQL / PostgreSQL：`DROP DATABASE <库名>` 后重新 `CREATE DATABASE <库名>`

  删除会丢失库中的会话历史、附件、集群成员与配置表数据，请确认无需保留后再执行。

#### 4.7.1 配置同步（Web 工作空间）

在 MySQL/PostgreSQL 模式下（需配置 `~/.groot/bootstrap.yaml` 中的 `database` 节），集群共享的配置资源以数据库中的镜像为准，通过 Web 工作空间面板在本地工作目录与数据库之间同步。同步白名单的根是 `agents` 与 `plugins`：前者包含各 Agent 的 `agent.md`、`mcp/` 与 `skills/`，后者包含插件目录、`plugin.yaml` 与插件级的 `requirements.txt`。插件同步从 `plugins` 目录发起，插件目录行不提供单插件同步入口。`plugins/.sdk`、`plugins/.venv`、`plugins/_template`、各插件根下的 `models/`、`__pycache__/` 与 `*.pyc` 不参与同步；插件代码与配置在拉取后重启服务生效。本地没有 `plugins/` 目录（未运行 `groot plugins init`）时，全量同步不包含插件资源；显式请求 `plugins` 范围返回错误，提示先运行 `groot plugins init`。面板工具栏的同步按钮比较全部白名单资源，文件树的行菜单可只比较单个资源；Skill 以目录为同步单位，`agents/<agent>/skills/<skill>` 是可操作的最小单元，其下的单个文件不可单独同步。对话框列出差异清单后，由使用者选择推送方向：

| 状态 | 含义 |
|---|---|
| 本地独有 | 本地有此文件，数据库没有有效记录 |
| 内容不同 | 两侧都有，但内容不一致 |
| 数据库独有 | 数据库有此文件，本地没有 |

- **推送**：将勾选的本地文件写入数据库（本地独有 → 新增记录；内容不同 → 覆盖远端；数据库独有 → 删除远端记录）
- **拉取**：将勾选的数据库记录写入本地（数据库独有 → 新增本地文件；内容不同 → 覆盖本地；本地独有 → 删除本地文件）

数据库中被删除的资源保留删除标记，因此「本地独有」会进一步标注是否为他人删除。操作将删除文件时（推送删除数据库记录、拉取删除本地文件）对话框会二次确认并告知数量。拉取后需要重启服务才生效的变更有四类：Agent 目录的新增或删除、`agents/<name>/mcp` 下的任何变更、`agent.md` 的任何变更（新增、修改、删除）以及 `plugins` 下的任何变更；`skills/` 下的变更不需要重启。存在需要重启的变更时对话框会提示；可在 **设置 → 集群管理** 中直接重启对应实例。从数据库拉取会覆盖本地文件并关闭面板中已打开的文件。SQLite 模式（单机）下配置直接读取本地文件，面板中不提供同步入口。

> **配置不经文件同步**：业务配置存放在数据库配置表中，各节点连同一个库即读到同一份值，天然共享；`bootstrap.yaml` 描述的是单节点自身的环境（本机端口、日志目录、数据库地址），各节点内容本就允许不同，因此不在同步范围内。

---

### 4.8 默认 Agent 的系统提示词（agents/groot/agent.md）

`{GROOT_HOME}/agents/groot/agent.md` 是默认 Agent `groot` 的定义文件，正文是它的系统提示词，适合写入项目规范、回答风格与工作目标。

**功能特点：**
- `groot init` 生成空文件，按需填写；文件为空或缺失时 `groot` 以空的系统提示词执行
- 服务启动时加载，修改后重启服务生效
- 可以只写正文；需要指定模型或收窄可委派范围时，在文件开头加 YAML frontmatter（字段见 [5.3.1](#531-目录与定义文件)）

**使用示例：**

在 `~/.groot/agents/groot/agent.md` 中写入：

```markdown
# 项目规范

- 使用中文回答
- 代码风格遵循 Go 标准
- 优先使用已安装的工具
```

由 `groot` 执行的每次对话都以这段正文作为系统提示词的开头，无需每次手动指定。

**系统提示词的拼接顺序：**

```
agent.md 正文
→ 调用方系统提示（messages 中 role=system 的消息）
→ 委派说明（本次执行持有 call_agent 时）
```

空段落跳过；Skill 的使用说明由 Skill 能力另行附加。其他 Agent 的 `agent.md` 按同样的顺序拼接，见 [5.3 多 Agent](#53-多-agent)。

---

## 五、扩展能力

本章介绍 Groot 的三个扩展能力：Skills、MCP 工具、多 Agent。

### 5.1 Skills 配置

每个 Agent 的 Skills 目录固定位于 `{GROOT_HOME}/agents/{name}/skills`，无需在配置文件中指定；默认 Agent 的 Skills 位于 `agents/groot/skills`。一个 Agent 只能使用自己目录下的 Skills。

#### 5.1.1 Skills 目录结构

```
{GROOT_HOME}/agents/groot/skills/
├── pdf_analyzer/
│   └── SKILL.md
├── code_generator/
│   └── SKILL.md
└── data_analyzer/
    └── SKILL.md
```

#### 5.1.2 Skill 文件格式

每个 Skill 是一个目录，包含一个 `SKILL.md` 文件，采用 YAML frontmatter + Markdown 格式：

```markdown
---
name: pdf_analyzer                    # Skill 名称（全局唯一）
description: "分析PDF文档并生成摘要"   # Skill 描述（Agent 工具列表展示）
dependencies: []                      # 依赖的其他 Skill（可选）
---

# PDF 文档分析

你是一个专业的 PDF 文档分析助手。

## 执行步骤

1. 使用 file_operations.file_read 工具读取 PDF 文件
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

#### 5.1.3 热插拔机制

Skills 热插拔由 eino Backend 无缓存设计天然支持，无需配置或重启：

- 新增 Skill：创建目录和 `SKILL.md` 文件，下次 Agent 调用时自动生效
- 修改 Skill：编辑 `SKILL.md` 内容，下次 Agent 调用时自动生效
- 删除 Skill：删除对应目录，下次 Agent 调用时自动生效

> **工具行为**：`skill` 工具的描述与参数枚举始终来自当前实际存在的 Skill。没有可用 Skill 时，工具会说明情况并提示直接回答；调用不存在的名称会返回可用名单，本轮对话继续，不会中断。

---

### 5.2 MCP 工具配置

MCP（Model Context Protocol）Server 为 Agent 提供外部工具。每个 MCP 使用一份独立的 JSON 配置，Groot 在启动时连接、握手并发现工具，再把工具注册给对应的 Agent。

#### 5.2.1 配置目录与生效方式

每个 Agent 的 MCP 配置目录固定位于 `{GROOT_HOME}/agents/{agent}/mcp/`，无需在配置文件中指定，Groot 启动时自动读取其中所有 `.json` 文件。一个 Agent 只能使用自己目录下配置的 MCP 工具；默认 Agent 的配置目录同样是其 Agent 目录下的 `mcp` 子目录。

```
{GROOT_HOME}/agents/{agent}/mcp/
├── database_tool.json     # 数据库查询工具（stdio 类型）
├── web_parser.json        # 网页解析服务（sse 类型）
└── web_search.json        # 网络搜索服务（streamable_http 类型）
```

一个 MCP 对应一个 JSON 文件。同一 Agent 内 `name` 应保持唯一：出现重名时，后加载的配置覆盖先加载的。

新增、修改或删除配置文件后需要重启服务才能生效，运行期不热加载。

#### 5.2.2 连接类型

| 类型 | 说明 | 适用场景 |
|------|------|---------|
| `stdio` | 标准输入输出通信 | 本地命令行工具（如数据库客户端） |
| `sse` | Server-Sent Events（单向推送） | 远程 HTTP 服务，服务端主动推送事件 |
| `streamable_http` | Streamable HTTP（双向流式） | 远程 HTTP 服务，支持请求和响应双向流式 |

#### 5.2.3 配置字段

所有连接类型共用的字段：

| 字段 | 必填 | 说明 |
|------|------|------|
| `name` | 是 | MCP 名称。同时作为 `GET /web/tools` 的分组名与 `GET /web/health` 条目的 `name` |
| `type` | 是 | 连接类型：`stdio`、`sse`、`streamable_http` |
| `description` | 否 | 展示用描述，出现在 `GET /web/tools` 的分组标题和 `GET /web/health` 中；它不是工具描述，工具描述始终来自 MCP Server |
| `isActive` | 否 | 是否启用。省略或为 `false` 时该 MCP 不连接、不发现工具，也不会出现在 `GET /web/health` 中；要启用必须显式写 `true` |
| `tools` | 否 | 工具放行清单，每项至少含 `name`。省略或空数组表示放行 Server 报告的全部工具，详见 [5.2.4 工具发现与可用范围](#524-工具发现与可用范围) |
| `timeout_seconds` | 否 | 单次工具调用超时（秒），缺省 60。超时只结束本次调用，不取消整个请求，并按传输失败计入熔断 |
| `error_policy` | 否 | `report`（缺省）：工具错误作为结果回传，回合继续；`abort`：该 MCP 的工具错误终止本轮。语义详见 [5.2.5 MCP 工具错误处理](#525-mcp-工具错误处理) |
| `max_consecutive_failures` | 否 | 同一 MCP 连续传输失败达到该值后熔断，缺省 2；显式写 `0` 表示不熔断 |

JSON 解析失败或缺少 `name` 的配置文件会被跳过，启动日志记录一条 ERROR，其余配置不受影响。

**stdio 类型（本地命令行工具）：**

```json
{
  "name": "database_tool",
  "type": "stdio",
  "description": "数据库查询工具",
  "isActive": true,
  "command": "mcp-server-postgres",
  "args": ["--connection", "${DB_CONNECTION}", "--home", "~/mcp-data"],
  "env": {
    "DB_CONNECTION": "${DB_CONNECTION}"
  },
  "tools": [{"name": "query"}, {"name": "list_tables"}]
}
```

| 字段 | 说明 |
|------|------|
| `command` | **必填**。要执行的可执行程序名称 |
| `args` | 命令行参数数组。每项支持 `${VAR}` 环境变量展开；以 `~` 开头的参数会展开为当前用户主目录 |
| `env` | 传给子进程的环境变量映射，值支持 `${VAR}`；配置项与 Groot 进程的环境变量合并后传给子进程 |

**sse 类型（远程 SSE 服务）：**

```json
{
  "name": "WebParser",
  "type": "sse",
  "description": "网页解析服务",
  "isActive": true,
  "baseUrl": "https://dashscope.aliyuncs.com/api/v1/mcps/WebParser/sse",
  "headers": {
    "Authorization": "Bearer ${DASHSCOPE_API_KEY}"
  }
}
```

| 字段 | 说明 |
|------|------|
| `baseUrl` | **必填**。远程服务的 SSE 接口地址 |
| `headers` | HTTP 请求头，用于认证等，支持环境变量引用 `${VAR}`；连接、初始化、工具发现与工具调用均携带。配置的请求头不应覆盖传输层必需的头（如 `Content-Type`、`Mcp-Session-Id`、`Mcp-Protocol-Version`） |

**streamable_http 类型（HTTP 流式服务）：**

```json
{
  "name": "web_search",
  "type": "streamable_http",
  "description": "网络搜索服务",
  "isActive": true,
  "baseUrl": "https://mcp-search.example.com/api",
  "headers": {
    "Authorization": "Bearer ${SEARCH_API_KEY}"
  },
  "tools": [{"name": "web_search"}]
}
```

| 字段 | 说明 |
|------|------|
| `baseUrl` | **必填**。远程服务的 API 地址 |
| `headers` | HTTP 请求头，用于认证等，支持环境变量引用 `${VAR}`；连接、初始化、工具发现与工具调用均携带。配置的请求头不应覆盖传输层必需的头（如 `Content-Type`、`Mcp-Session-Id`、`Mcp-Protocol-Version`） |

#### 5.2.4 工具发现与可用范围

Groot 启动时逐个连接 `isActive` 为 `true` 的 MCP：初始化握手与工具发现共用一个 30 秒超时，SSE 建连另有独立的 30 秒上限，随后向 Server 索取工具清单。单个 MCP 连接或发现失败不会影响其他 MCP 的加载。

配置中的 `tools` 决定该 MCP 有哪些工具可以注册给 Agent：

- 不写 `tools`：放行 Server 报告的全部工具。
- 写 `tools`：只放行列出的工具；`"tools": []` 与不写等价，同样放行全部。
- 工具名按字符串精确匹配、区分大小写，不支持通配符或正则。
- 每项只需 `name`；条目中的 `description`、`inputSchema` 不会覆盖 Server 的定义，工具描述与参数 Schema 始终来自 Server。

未放行的工具不会被注册：模型在工具列表中看不到、也无法调用，`GET /web/tools` 不会列出，`GET /web/health` 的 `tools_count` 也只统计放行后的数量。该字段按 Agent、按 MCP 分别生效。

#### 5.2.5 MCP 工具错误处理

MCP 工具调用失败不会中断整个对话。失败以工具结果返回给模型与前端：`error` 为 `true`，`content` 为统一错误信封，模型据此决定换参数、换工具或直接向用户说明，本轮对话继续。

```json
{
  "type": "groot_tool_error",
  "code": "tool_execution_error",
  "message": "读取文件失败：permission denied",
  "detail": "原始错误或工具返回内容（超过 4096 字符时截断）"
}
```

| `code` | 含义 | 计入熔断 |
|--------|------|----------|
| `tool_execution_error` | Server 正常响应但工具执行失败（`isError: true`） | 否 |
| `tool_timeout` | 超过 `timeout_seconds` 仍未返回 | 是 |
| `tool_unavailable` | 连接断开、进程退出、协议错误，或该 MCP 在本次请求中已熔断 | 是 |
| `tool_not_found` | Server 不再提供该工具；信封同时给出当前可调用的工具名清单 | 否 |
| `tool_arguments_invalid` | 工具入参不是合法 JSON，或 Server 以参数不合法（JSON-RPC `INVALID_PARAMS`）拒绝；模型修正参数后可重试 | 否 |

熔断按「一次请求 × 一个 MCP」生效：同一 MCP 连续传输失败达到 `max_consecutive_failures` 后，本次请求内对该 MCP 的后续调用直接返回 `tool_unavailable`，不再访问 Server；任意一次成功清零计数。熔断状态不跨请求、不持久化。工具调用不会自动重试——工具可能带副作用，是否重试由模型根据错误内容决定。

`error_policy: abort` 用于「工具失败后继续会产生不可信结果」的关键依赖（如扣款、下单、写入类工具）：该 MCP 的工具错误与传输错误改为终止本轮，错误码与错误内容仍写入 `error` 事件和日志，不会静默。该策略按 MCP 生效，同一 MCP 下的全部工具共享；不提供「完全忽略错误」的选项。

#### 5.2.6 配置核对

启动加载完成后，可以通过 `GET /web/health` 的 `mcp_servers` 项与 `GET /web/tools` 核对配置是否按预期生效。需要注意 `GET /web/health` 只报告默认 Agent `groot`；核对其他 Agent 时，用 `X-Agent-Name` 请求 `GET /web/tools`。非默认 Agent 的 `missing_tools` 只能从启动日志查看（WARN），`/web/health` 只覆盖 `groot`。核对要点如下：

- **工具名写错**：`tools` 中列出、但 Server 未报告的名称会在启动日志中记录 WARN，并在 `GET /web/health` 对应 MCP 条目中出现在 `missing_tools` 数组里；加载本身不受影响，Server 上实际存在的工具照常注册。
- **工具发现失败**：该 MCP 在 `GET /web/health` 中出现 `error` 字段，`tools_count` 为 `0`，其他 MCP 不受影响。
- **同名工具冲突**：不同 MCP 暴露同名工具时，Agent 内的工具名是唯一键，后加载的覆盖先加载的；`tools` 放行清单不能解决这一冲突。
- **修改未生效**：配置变更在下次重启后生效，运行期不热加载。

---

### 5.3 多 Agent

Groot 中的每个 Agent 是磁盘上的一份定义，位于 `{GROOT_HOME}/agents/{name}/`。所有 Agent（含默认 Agent `groot`）使用同一种定义格式，由同一个注册表加载，按同一套规则装配和执行，通过 `call_agent` 工具互相发起委派，并以同一种记录落库。任何 Agent 都可以作为请求的执行者，也可以把独立任务委派给其他 Agent，被委派的 Agent 还可以继续委派。

`groot` 与其他 Agent 的区别只有五点：

1. 请求未指定 `agent_name` 时由它执行；
2. 它只发起委派，不接受委派；
3. 它的 `description` 可以省略；
4. 它的定义不可删除、不可改名，缺失时启动自动补建；
5. 健康检查接口报告的是它的 Skills 与 MCP 状态。

#### 5.3.1 目录与定义文件

```
{GROOT_HOME}/agents/
├── groot/                # 默认 Agent
│   ├── agent.md          # 定义文件，正文是系统提示词
│   ├── mcp/              # 该 Agent 的 MCP 配置
│   └── skills/           # 该 Agent 的 Skills
└── db-agent/             # 目录名即 Agent 名
    ├── agent.md
    ├── mcp/
    └── skills/
```

`agents/` 下的一级目录名即 Agent 名，指向目录的符号链接视为目录。每个 Agent 的 MCP 工具与 Skills 只对自己可见；多个 Agent 需要共用同一个 Skill 或 MCP 配置时，使用符号链接。

`agent.md` 由 YAML frontmatter 与 Markdown 正文组成，正文是该 Agent 的系统提示词：

```markdown
---
description: 出行规划，负责拆解行程并汇总结果
model: kimi-k2.5
agents: [weather, booking]
---

你是出行规划助手……
```

frontmatter 字段：

| 字段 | 必填 | 说明 |
|------|------|------|
| `description` | `groot` 可省略，其他 Agent 必填且非空 | 该 Agent 的用途，出现在其他 Agent 的委派清单中，模型据此选择委派对象 |
| `model` | 否 | 该 Agent 使用的模型名称（Web 界面 设置 → 模型 中配置的名称），优先级见 [5.3.3](#533-模型选择) |
| `agents` | 否 | 可委派的 Agent 名单，写法见下表 |

`agents` 的写法：

| 写法 | 含义 |
|------|------|
| 省略该字段 | 可委派给所有其他 Agent |
| `agents: [a, b]` | 只能委派给 a、b |
| `agents: []` | 不委派（纯执行者） |
| `agents:`（写了键但值留空） | 不委派，与 `agents: []` 相同 |

"所有其他 Agent"不包含自身，也不包含 `groot`。列表中出现自身、`groot` 或未加载的名字时，该项被忽略并记 ERROR 日志，其余项照常生效。frontmatter 中的其他字段（如 `temperature`、`max_tokens`）不参与装配。

`groot` 的 `agent.md` 允许没有 frontmatter（含空文件）：整个文件视为系统提示词，所有字段取省略值。`groot` 的 frontmatter 未闭合或 YAML 非法时，同样把整个文件视为系统提示词并记 ERROR 日志，默认入口保持可用。其他 Agent 的 `agent.md` 必须有合法的 frontmatter。

**启动时加载：**

- 服务启动时扫描 `agents/`，为每个合法目录加载一个 Agent。`agents/groot/` 或其 `agent.md` 缺失时，启动会创建目录、空的 `agent.md`、`mcp/` 与 `skills/`，`groot` 始终存在。`groot` 的 `agent.md` 存在但读取失败时，`groot` 以空定义加载并记 ERROR 日志。
- 非 `groot` 的目录出现以下任一情况时被跳过并记 ERROR 日志，不影响其他 Agent 与服务启动：目录名超过 31 个字符、目录名与 `groot` 仅大小写不同、缺少 `agent.md`、`agent.md` 解析失败、缺少 `description`、MCP 或 Skills 资源构建失败。
- `groot` 的 MCP 或 Skills 资源构建失败时以空工具集加载并记 ERROR 日志。
- Agent 名最多 31 个字符。Web 文件面板的创建向导与改名会校验该长度；以其他方式创建的目录由启动时的加载规则把关。

**生效时机：**

| 变更 | 生效时机 |
|------|---------|
| Agent 目录的新增、删除、改名 | 重启服务后 |
| `agents/{name}/mcp/` 下的 MCP 配置 | 重启服务后 |
| `agent.md` 的内容（正文、`description`、`model`、`agents`） | 重启服务后 |
| `agents/{name}/skills/` 下的 Skill | 下一次调用时 |

`agent.md` 在服务启动时读取并解析一次，执行、委派与 Agent 列表都使用这份已加载的定义，运行期间不读取 `agent.md`：

- 运行期间修改 `agent.md`（包括改成无法解析的内容）：已加载的定义保持原样，重启服务后按新内容加载；届时解析失败的处理见上面的加载规则。
- 运行期间 `agent.md` 或其目录被删除、改名：该 Agent 仍按启动时加载的定义可用，可以作为执行者，也可以被委派；重启服务后它才从 Agent 列表与可委派名单中消失。
- `agents` 列表中的自身、`groot` 与未加载的名字被忽略，每项在启动时记一条 ERROR 日志，其余项照常生效。
- `skills/` 是唯一在运行期间生效的内容：每次请求实时扫描该 Agent 的 `skills/` 目录，目录不存在时视为没有 Skill。

#### 5.3.2 执行者与委派

**指定执行者：** 请求体 `agent_name` 指定本次请求由哪个 Agent 执行；省略或为 `groot` 时由 `groot` 执行，其他值必须是已加载的 Agent，否则返回 HTTP 400，错误码 `unknown_agent`。

```bash
# 由 groot 执行，groot 按需委派
curl -X POST http://localhost:8080/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer 在Web界面创建的APIKey" \
  -d '{"user":"alice","messages":[{"role":"user","content":"查询昨天的订单总金额"}]}'

# 由 db-agent 执行
curl -X POST http://localhost:8080/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer 在Web界面创建的APIKey" \
  -d '{"agent_name":"db-agent","user":"alice","messages":[{"role":"user","content":"查询昨天的订单总金额"}]}'
```

**委派工具：** 委派由 `call_agent` 工具发起，参数为 `agent_name`（委派对象）与 `task`（任务描述）。被委派的 Agent 只收到 `task` 作为用户消息，看不到发起方的对话历史，因此 `task` 需要自带完成任务所需的完整上下文。

一次执行的可委派名单 = 定义声明的范围（`agents` 字段）− 调用链上已出现的 Agent。满足以下全部条件时，该次执行持有 `call_agent`：

1. 可委派名单非空；
2. 调用链深度未达上限（`max_depth`）；
3. 请求没有关闭工具（`tools: []` 或 `tool_choice: "none"` 时不挂载任何工具）。

`call_agent` 的 `agent_name` 参数枚举、工具描述与系统提示词中的委派说明都只列出本次可委派名单及各自的 `description`。

**委派受三重约束：**

| 约束 | 规则 |
|------|------|
| 范围 | 只能委派给定义的 `agents` 字段允许的 Agent；`groot` 不接受委派 |
| 调用链 | 调用链是从顶层执行者到当前 Agent 的 Agent 名序列。一个 Agent 不会出现在自己的下游调用链中，委派不会形成循环 |
| 深度 | `max_depth`（设置面板「委派层数上限」，默认 `3`，取值 1 到 10）是顶层执行之下允许的委派层数。默认值下 `groot → a → b → c` 合法，`c` 不持有 `call_agent` |

**系统提示词：** 每次执行的系统提示词按顺序拼接 `agent.md` 正文、调用方系统提示（`messages` 中 `role` 为 `system` 的消息，仅顶层执行）、委派说明（仅持有 `call_agent` 时），空段落跳过。

**失败处理：** 模型可以纠正的委派失败以工具结果返回，本轮对话继续；发起方已被取消时委派以错误结束。以工具结果返回的失败同时记在发起方对应的 `call_agent` 步骤上（步骤 `status` 为 `failed`，带 `error.code`），流式响应中该工具结果的 `error` 为 `true`。

| 失败 | 步骤错误码 | 工具结果文案 |
|------|-----------|-------------|
| `agent_name` 未加载 | `delegation_unknown_agent` | `无法委派给 Agent "<name>"：该 Agent 不存在。当前可委派的 Agent：a、b。请从列表中选择；若都不合适，请直接完成任务，不要再次调用 call_agent。` |
| `agent_name` 已加载但不在本次可委派名单内（超出声明范围、在调用链上、是 `groot`） | `delegation_denied` | 同上，原因为 `该 Agent 不在可委派范围内` |
| `task` 超过任务描述上限 | `delegation_task_too_long` | `task 长度超过 <max> 字符上限（实际 <n> 字符），请缩短后重试。` |
| 被委派 Agent 装配失败（模型配置不可用等） | `delegation_unavailable` | `Agent "<name>" 当前不可用：<原因>。请尝试其他 Agent，或直接完成任务。` |
| 被委派 Agent 执行失败或超时 | `delegation_failed` | `Agent "<name>" 执行失败：<原因>。你可以简化 task 后重试、换用其他 Agent，或直接完成任务。` |

委派结果超过返回结果上限时按字符截断，并在开头附警告说明原始长度。

**并发与超时：**

- 并发上限约束同一时刻正在运行的被委派执行数，全实例共享，超出时排队。顶层执行不占名额。
- 一个被委派执行在等待自己发起的委派返回期间让出名额，委派返回后重新取得名额再继续，嵌套委派不会因为上层占着名额而互相等待。
- 执行超时对每次委派单独计时，自取得名额后开始，排队时间不计入。上层超时或被取消时，其下游的全部执行同时结束。

#### 5.3.3 模型选择

每次执行在开始时按所处位置解析模型，设置面板中的模型变更对下一次执行生效。

| 执行位置 | 优先级（从高到低） |
|----------|--------------------|
| 顶层执行 | 请求显式指定的模型 > `agent.md` 的 `model` > 系统默认对话模型 |
| 被委派执行 | `agent.md` 的 `model` > 发起方本次执行实际使用的模型 |

"请求显式指定"指调用方给出了模型名：`/chat/completions` 的 `model` 字段。"发起方实际使用的模型"是发起方按本表解析出的结果，因此逐层向下传递。

实际效果：

| 场景 | 实际使用的模型 |
|------|---------------|
| 请求带 `model: gpt-4o`，由 `db-agent` 执行，其 `agent.md` 写了 `model: kimi-k2.5` | `gpt-4o` |
| 请求不带 `model`，由 `db-agent` 执行，其 `agent.md` 写了 `model: kimi-k2.5` | `kimi-k2.5` |
| 请求不带 `model`，执行者的 `agent.md` 未写 `model` | 系统默认对话模型 |
| `groot` 使用 `gpt-4o` 执行并委派给 `db-agent`，其 `agent.md` 写了 `model: kimi-k2.5` | `db-agent` 使用 `kimi-k2.5` |
| `groot` 使用 `gpt-4o` 执行并委派给 `weather`，其 `agent.md` 未写 `model` | `weather` 使用 `gpt-4o` |

顶层执行要使用的模型不存在、已禁用，或未配置默认对话模型时，请求返回 400 `model_not_found`。

#### 5.3.4 执行记录与对话上下文

每次执行（顶层或被委派）在 `memory_chats` 中有一条记录，顶层与被委派执行使用同一套字段与状态判定：

| 字段 | 顶层记录 | 被委派记录 |
|------|---------|-----------|
| `chat_id` | 本次请求的对话 ID，格式 `{YYYYMMDDHHMMSSmmm}_{后缀}`，固定 22 个字符（见[附录 C](#c-id-格式说明)） | 该次被委派执行的 ID，格式与顶层记录相同：`{YYYYMMDDHHMMSSmmm}_{后缀}`，固定 22 个字符 |
| `agent_name` | 由 `groot` 执行时为空字符串，由其他 Agent 执行时为该 Agent 名 | 执行者的 Agent 名 |
| `parent_chat_id` | 空字符串 | 直接发起方的 `chat_id` |
| `root_chat_id` | 等于自身的 `chat_id` | 所属顶层执行的 `chat_id` |
| `round` | 占用新的会话轮次 | 沿用顶层记录的轮次 |
| `instruction` | 用户指令 | `task` |
| `result` | 顶层执行者的输出 | 该次执行的输出 |

记录状态：

| 条件 | `status` | `error.code` |
|------|----------|--------------|
| 正常返回 | `completed` | — |
| 执行出错 | `failed` | `execution_error`。执行器收到注册表中没有的执行者名字时为 `agent_unavailable`；这是执行器自身的守卫，对话接口对未加载的 Agent 在校验阶段返回 400 `unknown_agent`，请求不会到达这一步 |
| 被取消（请求断开、用户停止、上层超时） | `cancelled` | — |
| 上层提前终止时尚未结束的被委派执行 | `cancelled` | — |

每次执行的 token 用量与步骤只记在自己的记录上。整棵委派树的记录在顶层执行结束后一并写入。

**顶层结果只含顶层执行者的输出：** 顶层记录的 `result`、非流式响应的 `content` 与进入会话历史的内容只取顶层执行者的正文；被委派执行的正文只出现在它自己的记录与流式事件中。

**后续对话的上下文：** 同一会话中，新一轮对话的模型上下文只由此前各轮顶层执行的输入（用户指令）与输出（顶层执行者的最终回答）组成。被委派执行的 `task`、正文、步骤与工具结果都不进入后续上下文，无论它位于委派树的哪一层。会话历史、最近对话详情与搜索同样只包含已完成的顶层记录；轮流指定不同的 Agent 作为执行者，会话上下文保持连续。

**查询：** `GET /chat/{sid}/{cid}` 按 `chat_id` 读取任意一条记录；`GET /chat/{sid}/{cid}/executions` 返回一次请求的整棵委派树及 token 合计，见 [7.10](#710-get-chatsidcid---查询对话详情)。

#### 5.3.5 Web 界面

**对话面板：**

- 输入框左下角的 Agent 下拉选择本次对话的执行者，`groot` 位于列表首位并标注「默认」。选择其他 Agent 时请求带对应的 `agent_name`。每条助手回复底部都显示执行者名称（默认的 `groot` 同样显示）与本轮所用模型、用时。
- 模型下拉框首项为「跟随 Agent」，是默认选中项，其后是可用的对话模型。选中「跟随 Agent」时请求不带 `model`，模型由 [5.3.3](#533-模型选择) 的优先级决定（执行者 `agent.md` 的 `model`，其次系统默认对话模型）；选中具体模型时请求带该模型名，作为请求显式指定的模型。已选的具体模型不再属于对话模型时（被禁用、删除或改为语音模型），选择回到「跟随 Agent」。
- `call_agent` 调用显示为「调用 Agent」步骤。被委派执行的思考与工具调用显示在同一个平铺的步骤列表中，按事件的 `chat_id` 归属到各自的执行并标注执行者的 Agent 名，同一个 Agent 被多次或并行委派时各次执行的步骤互不混淆。被委派执行的正文作为「调用 Agent」步骤的结果显示，不进入回复正文。

**设置 → Agents：** 以卡片展示全部 Agent，`groot` 在首位。每张卡片显示用途说明、所配置的模型（未配置时显示默认对话模型并附灰色「默认」标签，两者均未配置时显示「未配置」）与当前可委派名单，并可查看定义文件（`agent.md`）、Skills 列表和 MCP 工具。

**文件面板：**

面板头部按资源类型分为 Skill、MCP、Agent、Plugin 四组入口，每组点开后提供「新建 <类型>」与「上传 <类型>…」。`plugins/` 目录不存在（未运行 `groot plugins init`）时 Plugin 组不显示。

| 路径 | 行菜单 |
|------|------|
| `agents`（系统目录） | 同步此项 |
| `agents/groot`（系统目录，默认 Agent） | 同步此项 |
| `agents/{name}`（非 groot） | 重命名 / 同步此项 / 删除 |
| `agents/{name}/mcp` | 上传文件 / 同步此项 |
| `agents/{name}/skills` | 同步此项 |
| `agents/{name}/skills/{skill}` | 重命名 / 上传文件 / 同步此项 / 删除 |
| skill 目录内的子目录 | 重命名 / 上传文件 / 删除 |
| `plugins`（系统目录） | 同步此项 |
| `plugins/{name}`（插件目录） | 重命名 / 上传文件 / 上传目录 / 删除 |
| `plugins/{name}` 下的子目录 | 重命名 / 上传文件 / 上传目录 / 删除 |
| `plugins/.sdk`、`plugins/.venv`、`plugins/_template` 及内部 | 不显示，直接访问返回 404 |
| 其他一级目录（如 `logs`） | 上传文件（一级目录本身不可改名、不可删除） |

- 「同步此项」只在同步功能启用且路径可同步时出现。`plugins` 的同步从该目录发起；插件目录不提供单插件同步入口；skill 以整个目录为单位同步，skill 目录内的单个文件不可单独同步。
- 四组入口的「新建」按模板生成资源：「新建 Skill」生成 `agents/{agent}/skills/{name}/SKILL.md`；「新建 MCP」生成 `agents/{agent}/mcp/{name}.json`；「新建 Agent」生成 `agents/{name}/agent.md` 与空的 `mcp/`、`skills/`；「新建 Plugin」生成 `plugins/{name}/app/__init__.py`、`app/main.py` 与 `requirements.txt`。Skill / MCP 的「所属 Agent」下拉默认 `groot`；Agent 与 Plugin 不归属 Agent。新建 Plugin 要求 `plugins/` 已存在。
- 四组入口的「上传」把本地资源导入固定落点：Skill 目录 → `agents/<agent>/skills/<名称>/`（根下必须有 `SKILL.md` 且 frontmatter 的 `name` 非空）；MCP `.json` 文件 → `agents/<agent>/mcp/<名称>.json`（JSON 可解析且 `name` 非空）；Agent 目录 → `agents/<名称>/`（根下必须有带 `description` 的 `agent.md`，导入后补齐空 `mcp/`、`skills/`）；Plugin 目录 → `plugins/<名称>/`（根下必须有 `app/__init__.py`、`app/main.py`、`requirements.txt`）。目标已存在时整批拒绝（409），不覆盖；缺少必需文件或形态不合法返回 400。
- 浏览器不支持目录选择（主要是移动端）时，Skill / Agent / Plugin 的菜单只保留「新建」；MCP 的文件上传不受影响。
- 上传限制：一次最多 500 个文件，单文件不超过 20MB，合计不超过 64MB；相对路径中任一段以 `.` 开头的文件、`__pycache__/`、`*.pyc` 以及 Plugin 根下的 `models/` 不上传。
- 单文件上传与目录上传的范围不同：单文件可上传到 `agents/<name>/mcp`、`agents/<name>/skills/<skill>` 及其子目录、`plugins/<name>` 及其子目录，以及 `logs` 等非系统一级目录；目录上传只在 `plugins/<name>` 及其子目录提供。`agents`、任一 `agents/<name>`、`agents/<name>/skills`、`plugins` 与 home 根不接受上传。
- Agent 的定义文件 `agents/{name}/agent.md` 的行菜单只有「下载」；内容可以编辑并保存，文件本身不可改名、不可删除。删除整个非 `groot` Agent 目录时，定义文件随目录一并删除。
- 删除一个非 `groot` 的 Agent 是对 `agents/{name}/` 的整体递归删除，连同其 `agent.md`、`mcp/`、`skills/` 及其中全部内容。删除前弹出二次确认，写明 Agent 名、「将删除其全部 skill 与 MCP 配置，且不可恢复」与生效时机。
- 删除一个插件目录是对 `plugins/{name}/` 的整体递归删除，二次确认写明将删除整个插件目录且不可恢复；插件目录改名要求新名字是合法的插件名，且不与其他插件重名（`-` 与 `_` 换算后相同也算重名）。
- 删除一个技能目录（`agents/{name}/skills/{skill}` 且其下直接存在名为 `SKILL.md` 的常规文件，同名目录不算）是对该目录的整体递归删除，一次移除其中的代码、脚本与说明文件；删除前同样弹出二次确认。不含 `SKILL.md` 的普通目录必须为空才能删除；`agents/{name}/skills` 根目录不可删除。
- 递归删除只对真实 home 下 `agents/` 与 `plugins/` 的直接子目录，以及 `agents/{name}/skills/` 下含 `SKILL.md` 的直接子目录开放。`agents`、`plugins` 或其上级目录是符号链接时，面板只在该目录为空时删除它；目录本身是符号链接时只移除链接，不进入其指向的目录。
- 删除与改名都在重启服务后生效：重启前 Agent 按启动时加载的定义可用，插件进程继续持有已加载的代码；改名后的 Agent 或插件在重启服务后以新名字加载。在面板中编辑 `agent.md` 或 `mcp/` 下的 MCP 配置文件（`.json`）同样在重启服务后生效。
- 面板在这些操作上提示「重启服务后生效」：保存任一 Agent 的 `agent.md` 或 `mcp/` 下的 MCP 配置文件（`.json`）时成功提示为「已保存，重启服务后生效」；删除 Agent 的二次确认写明「重启服务后生效，重启前该 Agent 可使用」；Agent 目录与插件目录改名、上传或新建 Agent / MCP / Plugin、在 `plugins` 下上传文件或目录成功后显示「重启服务后生效」。创建 Skill 与上传 Skill 没有该提示，Skill 在下一次调用时即可用。
- 创建向导与上传对话框：创建 Agent 时名称以字母开头，仅含字母、数字、下划线、连字符，最多 31 个字符，且不能是 `groot`；创建 Plugin 时名称以小写字母或数字开头，仅含小写字母、数字、下划线、连字符，且不能是保留名 `healthz`。新建的 Agent 在填写 `description` 并重启服务后加载。上传成功后关闭对话框并把资源定位到文件树；Plugin 的 `.sdk`、`.venv`、`_template` 不出现在文件树，也不能通过接口读取、上传、改名或删除。

> 工作空间资源的上传格式、校验规则与目录权限矩阵见 [工作空间资源管理与目录权限设计](docs/superpowers/specs/2026-12-13-workspace-resource-import-design.md)。

#### 5.3.6 相关接口

| 接口 | 行为 |
|-----|------|
| `POST /chat/completions` | `agent_name` 省略或为 `groot` 时由 `groot` 执行；其他值必须是已加载的 Agent，否则 400 `unknown_agent`。流式事件的归属字段见 [7.3](#73-post-chatcompletions---执行对话核心接口) |
| `GET /chat/status/{sid}` | 对话运行期间 `progress.delegated_agents` 列出当前正在运行的被委派 Agent |
| `GET /chat/{sid}/{cid}` | 按 `chat_id` 读取任意一条执行记录（顶层或被委派） |
| `GET /chat/{sid}/{cid}/executions` | 返回一次请求的整棵委派树与 token 合计 |
| `GET /web/agents` | Web 登录会话可用。列出全部可用 Agent，`groot` 在首位，其余按名称排序；每项含 `name`、`description`、`model`、`skills`、`agents`。`model` 是该 Agent 自身配置的模型名称，未配置时为空字符串。`agents` 是该 Agent 作为顶层执行者时的可委派名单，没有可委派对象时为 `[]`。`groot` 未写 `description` 时返回固定文案「默认 Agent」 |
| `GET /web/tools`、`GET /web/skills` | Web 登录会话可用。请求头 `X-Agent-Name` 指定 Agent，省略时取 `groot`，未加载的名字返回 400 `unknown_agent`。该 Agent 有可委派对象时，`/web/tools` 的输出含 `_builtin` 分组，其中是 `call_agent` |
| `GET /web/agents/{name}/definition` | Web 登录会话可用。返回该 Agent 的 `agent.md` 原文，`file` 字段恒为 `agent.md` |

`GET /web/agents` 响应示例：

```json
{
  "agents": [
    { "name": "groot", "description": "默认 Agent", "model": "", "skills": [], "agents": ["booking", "planner", "weather"] },
    { "name": "booking", "description": "预订机票与酒店", "model": "gpt-4o", "skills": [], "agents": [] },
    { "name": "planner", "description": "出行规划", "model": "", "skills": [], "agents": ["booking", "weather"] },
    { "name": "weather", "description": "查询天气信息", "model": "weather-model", "skills": [], "agents": [] }
  ]
}
```

#### 5.3.7 配置项（Web 设置面板）

委派参数存放在数据库配置表中，登录 Web 界面后在 **设置 → 配置** 的「委派」分组中维护，保存即生效：

| 面板项 | 配置键 | 默认值 | 说明 |
|------|------|------|------|
| 并发上限 | `delegation.max_concurrency` | `5` | 同时运行的被委派执行数上限，对保存后新发起的委派生效 |
| 委派层数上限 | `delegation.max_depth` | `3` | 顶层执行之下允许的委派层数，取值 1 到 10，对保存后的下一次请求生效 |
| 执行超时 | `delegation.exec_timeout` | `5m` | 单次委派的执行超时（排队不计入） |
| 任务描述上限 | `delegation.max_task_length` | `16000` | `call_agent` 的 `task` 参数最大字符数 |
| 返回结果上限 | `delegation.max_result_length` | `8000` | 委派结果的最大字符数，超出截断 |

#### 5.3.8 完整示例：从零创建一个 Agent

以创建一个「天气查询 Agent」为例：

**1. 创建目录与 agent.md**

```bash
mkdir -p ~/.groot/agents/weather/mcp
mkdir -p ~/.groot/agents/weather/skills

cat > ~/.groot/agents/weather/agent.md <<'EOF'
---
description: 查询天气信息，当用户询问天气相关问题时使用
agents: []
---

你是天气查询专家，根据用户提问调用 weather MCP 工具返回结果，
不要回答与天气无关的问题。
EOF
```

`agents: []` 表示 `weather` 只执行任务，不委派给其他 Agent。

**2.（可选）配置该 Agent 的 MCP 工具**

```bash
cat > ~/.groot/agents/weather/mcp/api-proxy.json <<'EOF'
{
  "name": "api-proxy",
  "type": "stdio",
  "command": "uvx",
  "args": ["mcp-server-api-proxy"],
  "env": { "WEATHER_API_KEY": "your-key" }
}
EOF
```

**3. 重启服务（Agent 目录的新增与 MCP 配置在重启后生效）**

可在 Web 界面 **设置 → 集群管理** 中重启实例，或在服务器上重新执行：

```bash
groot
```

**4. 验证 Agent 已加载**

登录 Web 界面（`http://localhost:8080/ui/`），进入 **设置 → Agents** 应能看到 `weather` 卡片，`groot` 卡片的可委派名单中出现 `weather`；点击卡片上的「查看 MCP 工具」按钮可查看 weather 加载的 MCP 工具，点击「查看 Skills」按钮可查看其 Skills。

**5. 调用**

```bash
# 由 groot 执行，groot 根据 weather 的 description 决定是否委派
curl -X POST http://localhost:8080/chat/completions \
  -H 'Content-Type: application/json' \
  -H 'Authorization: Bearer 在Web界面创建的APIKey' \
  -d '{"user":"alice","messages":[{"role":"user","content":"今天北京天气怎么样？"}]}'

# 由 weather 执行
curl -X POST http://localhost:8080/chat/completions \
  -H 'Content-Type: application/json' \
  -H 'Authorization: Bearer 在Web界面创建的APIKey' \
  -d '{"agent_name":"weather","user":"alice","messages":[{"role":"user","content":"今天北京天气怎么样？"}]}'
```

**6. Web 界面中选择执行者**

打开 Web 界面（`http://localhost:8080/ui/`），在输入框左下角的 Agent 下拉中选择 `groot`（默认）或 `weather`；模型下拉保持「跟随 Agent」即使用所选 Agent 定义的模型。

详见 [设计文档](docs/superpowers/specs/2026-12-03-unified-agent-design.md)。

---

## 六、CLI 命令参考

Groot 提供一套命令行工具用于初始化工作目录、初始化与进入 Python 插件环境、查看实例状态、查看日志和重置 Web 用户。

### 6.1 命令总览

| 命令 | 说明 |
|------|------|
| `groot` | 启动 Groot 服务 |
| `groot init` | 初始化工作目录 |
| `groot plugins` | 进入 Python 插件环境（工作目录为 `plugins`，共享虚拟环境已激活，`exit` 或 Ctrl+C 退出） |
| `groot plugins init` | 初始化 Python 插件环境（布局、共享虚拟环境、基础依赖） |
| `groot plugins create [插件名]` | 创建插件骨架（交互提示或直接指定插件名） |
| `groot status` | 查看运行中实例的状态 |
| `groot tail` | 实时日志查看 |
| `groot user reset` | 重置 Web 登录用户（删除用户表全部数据） |

**全局选项：**

| 选项 | 说明 | 默认值 |
|------|------|--------|
| `-p, --port` | HTTP 端口 | 配置文件值 |
| `-h, --help` | 显示帮助 | - |
| `-v, --version` | 显示版本 | - |

### 6.2 启动服务（groot）

启动 Groot AI Agent 服务。默认以「监督进程 + 工作进程」双进程运行，见 [3.2 启动服务](#32-启动服务)。

```bash
groot                      # 使用默认配置启动
groot -p 9090              # 指定端口启动
```

**退出码约定**（供 systemd / 容器编排参考）：

| 进程 | 退出码 | 含义 |
|------|--------|------|
| 监督进程 | 0 | 收到 SIGINT/SIGTERM 后工作进程正常退出 |
| 监督进程 | 1 | 工作进程连续快速失败达 10 次后放弃，或关闭时工作进程异常 |
| 工作进程 | 3 | 请求重启（内部约定，由监督进程处理） |

systemd 单元建议使用默认 `KillMode=control-group`，`Restart=on-failure` 只在监督进程放弃时介入。

### 6.3 初始化工作目录（groot init）

初始化工作目录，创建必要的目录结构和配置文件。

```bash
groot init
```

创建的目录和文件：

| 目录/文件 | 说明 |
|------|------|
| `agents/groot/` | 默认 Agent 的目录 |
| `agents/groot/agent.md` | 默认 Agent 的定义文件（初始为空，正文是默认 Agent 的系统提示词，按需填写规则、风格、目标） |
| `agents/groot/mcp/` | 默认 Agent 的 MCP 配置目录 |
| `agents/groot/skills/` | 默认 Agent 的 Skills 定义目录 |
| `logs/` | 日志文件目录 |
| `bootstrap.yaml` | 配置文件（全注释模板，权限 0600；默认全注释即 SQLite 本地模式） |

已存在的目录与文件跳过，不覆盖。结束时的「下一步」提示指向 `agents/groot/agent.md`；新增 Agent 的方式是在 `agents/` 下新建目录并写入 `agent.md`，见 [5.3 多 Agent](#53-多-agent)。

> Python 插件环境由 `groot plugins init` 单独初始化。
>
> 会话、集群等运行时数据存储在数据库中，init 不创建对应目录。init 不生成 JWT 签名密钥——密钥由服务首次启动时自动生成并存入数据库配置表。

### 6.4 初始化 Python 插件环境（groot plugins init）

创建 `{GROOT_HOME}/plugins/` 的固定目录布局、所有插件共用的虚拟环境 `plugins/.venv`，并在该环境中安装基础依赖（fastapi、uvicorn、python-multipart）。命令幂等：已存在的目录、模板与虚拟环境跳过，不覆盖使用者维护的内容。

```bash
groot plugins init                             # 自动探测 Python 解释器
groot plugins init --py /usr/bin/python3.12    # 指定解释器
```

| 选项 | 说明 |
|------|------|
| `--py <路径>` | 指定 Python 解释器；指定后只使用该解释器，不再自动探测 |
| `-h, --help` | 显示帮助 |

创建的目录和文件：

| 目录/文件 | 说明 |
|------|------|
| `plugins/` | 插件根目录 |
| `plugins/plugin.yaml` | 全局配置模板（全注释，等价于全部默认值） |
| `plugins/requirements.txt` | 基础依赖清单（fastapi、uvicorn、python-multipart） |
| `plugins/_template/` | 手工复制用模板副本；groot plugins create 使用内嵌模板 |
| `plugins/.sdk/` | Python SDK 目录（Groot 启动时解压） |
| `plugins/.venv/` | 共享虚拟环境，并安装基础依赖 |

Python 要求 3.9+；本机没有可用解释器或版本过低时初始化失败，并打印各平台安装指引。`--py` 指定后只使用该解释器，失败直接报错、不回退。基础依赖安装失败不影响退出码：命令打印 pip 输出末尾与手动安装命令，仍以成功结束。插件的业务依赖不在命令范围内，由使用者在创建插件后安装。

**退出码**：初始化成功（含基础依赖安装失败）为 0；目录布局创建失败、解释器不可用或版本过低、虚拟环境创建或校验失败为 1。

需要新建插件时执行 `groot plugins create <插件名>`：命令校验插件名后从二进制内嵌模板生成 `app/__init__.py`、`app/main.py`、`requirements.txt`。模板内容不受磁盘上 `_template/` 改动影响。命令不安装依赖、不改 `plugin.yaml`、不重启服务；重启 Groot 后即可发现新插件。不带插件名时进入交互模式，校验失败会重新提示，输入空行或 EOF 视为取消。**退出码**：成功或交互取消为 0；插件环境未初始化、插件名非法、创建或复核失败为 1。

### 6.5 进入 Python 插件环境（groot plugins）

不带子命令时，`groot plugins` 在 `{GROOT_HOME}/plugins` 下启动交互式 shell，并激活所有插件共用的虚拟环境：

```bash
groot plugins      # 进入 Python 插件环境（exit 或 Ctrl+C 退出）
```

进入后的环境：

| 项目 | 说明 |
|------|------|
| 激活变量 | `VIRTUAL_ENV` 指向 `{GROOT_HOME}/plugins/.venv`；其 `bin/`（Windows 为 `Scripts/`）前置到 `PATH` |
| 工作目录 | `{GROOT_HOME}/plugins` |
| shell | Unix 取 `$SHELL`（未设置时用 `/bin/sh`），Windows 取 `%COMSPEC%`（未设置时用 `cmd.exe`） |
| 退出 | 输入 `exit` 或在提示符处按 Ctrl+C 退出（退出码 130）；Ctrl+D 不退出；运行命令时 Ctrl+C 仍只中断该命令。shell 的退出码原样作为 `groot plugins` 的退出码 |

进入的 zsh/bash 先加载用户自己的配置（`~/.zshrc`、`~/.bashrc`），再重新激活 `{GROOT_HOME}/plugins/.venv`，因此配置中激活的其它虚拟环境不会覆盖共享环境；其它 shell 只通过环境变量激活。

共享虚拟环境不存在时，命令输出 `共享虚拟环境不存在: <venv>` 并询问 `是否现在初始化？[y/N]`：回答 `y` 后执行与 `groot plugins init` 相同的初始化，成功后再进入；其它回答以退出码 1 结束，并提示先执行 `groot plugins init`。`.venv` 目录存在但解释器缺失时同样走上面的确认初始化，初始化失败会给出 `rm -rf <venv>` 重建提示；解释器路径为目录（环境已损坏）时直接报错，并给出相同的 `rm -rf <venv>` 重建提示。

该命令固定进入 `plugins` 根目录，不会自动进入某个插件目录。安装插件依赖可在进入环境后自行切换目录：

```bash
groot plugins
pip install -r my-plugin/requirements.txt
```

命令需要在交互终端中运行；stdin 或 stdout 不是字符设备（管道、重定向、CI 等）时报错退出，退出码为 1：

```
groot plugins 需要在交互终端中运行；初始化环境请执行: groot plugins init
```

### 6.6 查看实例状态（groot status）

查看运行中 Groot 实例的状态和组件健康信息。

```bash
groot status                # 查看默认端口实例
groot status -p 9090        # 查看指定端口实例
```

| 选项 | 说明 |
|------|------|
| `-p <port>` | 指定服务端口 |
| `-h, --help` | 显示帮助 |

**输出示例（实例运行中）：**

```
Groot 实例状态

状态:      healthy
版本:      1.0.0
运行时间:  2h35m
端口:      8080
进程模式:  监督进程 + 工作进程（支持重启）
PID:       12345

组件状态:
  LLM:          healthy (gpt-4o)
  MCP Servers:  healthy (3 个)
  Skills:       healthy (5 个)
  Memory:       healthy (12 个会话)
  Plugins:      healthy (1/1 运行中, 进程 pid 1234)

活跃对话: 1
```

**输出示例（实例未运行）：**

```
未检测到运行中的 Groot 实例（端口 8080）
提示: 请确认 Groot 是否已启动，或使用 -p 指定其他端口
```

### 6.7 日志查看（groot tail）

实时查看 Groot 日志，类似 `tail -f`，支持格式化和过滤。

```bash
groot tail                  # 实时查看日志
groot tail -n 50            # 查看最近 50 行后实时跟踪
groot tail -l error         # 只查看错误级别日志
groot tail -k "api_request" # 过滤包含关键词的日志
```

| 选项 | 说明 |
|------|------|
| `-n <N>` | 显示最后 N 行历史日志，默认 100 |
| `-l <level>` | 按级别过滤：error/warn/info/debug |
| `-k <keyword>` | 按关键词过滤 |
| `-h, --help` | 显示帮助 |

退出方式：按 `Ctrl+C`。

### 6.8 重置 Web 登录用户（groot user reset）

删除数据库用户表中的全部数据。重置后再次访问 Web 界面将重新进入创建用户流程，适用于忘记密码等场景。

```bash
groot user reset      # 显示将删除的用户数量，交互确认后执行
groot user reset -y   # 跳过确认直接执行
```

> **注意：** 正在运行的服务其内存中的登录会话不会随重置立即失效，需重启服务（或等原会话过期）后生效。

## 七、REST API

本章的接口路径不带 `/v1` 前缀：`base_url` 直接指向服务地址即可。请求与响应形状对齐 OpenAI 的 Chat Completions 规范，可直接使用 OpenAI 官方 SDK。

### 7.1 API 列表

| API | 方法 | 权限点 | 用途 |
|-----|------|--------|------|
| `/chat/completions` | POST | `chat` | 执行对话（OpenAI 兼容），`stream` 控制流式或一次性返回 |
| `/models` | GET | `chat` | 模型列表（OpenAI 格式） |
| `/audio/transcriptions` | POST | `chat` | 音频转文字（multipart 上传） |
| `/audio/speech` | POST | `chat` | 文本转语音（返回音频二进制） |
| `/image/understanding` | POST | `chat` | 图片解析（Base64 上传，返回文本） |
| `/plugins/{name}` | 任意（由插件 `METHODS` 决定） | 插件声明（默认 `all`） | 代理到 Python 插件，见 7.8 |
| `/chat/status/{sid}` | GET | `status` | 查询最近一次对话状态 |
| `/chat/{sid}` | GET | `detail` | 查询最近一次对话详情（完整步骤记录） |
| `/chat/{sid}/{cid}` | GET | `detail` | 查询指定对话详情 |
| `/chat/{sid}/{cid}/executions` | GET | `detail` | 查询一次请求的整棵委派树与 token 合计 |
| `/chat/{sid}/{cid}/stop` | POST | `chat` | 中止正在执行的对话 |
| `/sess/{sid}` | GET | `session` | 查询会话详情（完整对话历史） |
| `/sess/{sid}` | PATCH | `session` | 重命名会话 |
| `/sess/{sid}` | DELETE | `delete` | 删除会话及其全部对话记录 |
| `/sess/history` | GET | `history` | 查询会话列表 |
| `/sess/search` | GET | `session` | 搜索历史对话（关键词匹配指令与结果） |
| `/web/health` | GET | 无（免认证） | 健康检查 |

### 7.2 认证方式

API 认证始终开启，请求需在 `Authorization` 请求头中以 Bearer 方式携带 API Key：

```http
Authorization: Bearer 在Web界面创建的APIKey
```

`Authorization` 是唯一的凭证传递位置。API Key 在 Web 界面 **设置 → API Keys** 中创建与管理（设置名称、租户、过期时间与权限范围），删除后立即失效。创建时需填写名称（1 到 64 字节，唯一，`web` 为保留名）、租户标识（1 到 64 个字符，仅限字母、数字、下划线、短横线，创建后不可修改）、有效期（`1d` / `7d` / `1mo` / `6mo` / `1y` / `10y`）与权限点（见 [4.5 权限说明](#45-权限说明)）。

会话类接口（`/chat/*`、`/sess/*`）还需声明当前用户，会话按（Key 所属租户，用户）记录归属并隔离，规则见 [4.5 权限说明](#45-权限说明)。`POST /chat/completions` 的 `user` 放在请求体里（OpenAI 标准字段）：

```json
{"user": "alice", "messages": [{"role": "user", "content": "你好"}]}
```

其余会话类接口没有请求体，使用请求头 `user`：

```http
Authorization: Bearer 在Web界面创建的APIKey
user: alice
```

在浏览器中通过 Web 界面登录后，受 API 认证保护的端点也接受登录 Cookie 作为凭证，两者任一有效即可通过认证；Cookie 凭证代表管理员，不受租户与用户隔离限制。

---

### 7.3 POST /chat/completions - 执行对话（核心接口）

遵循 OpenAI Chat Completions 规范：请求体是 `messages`，响应体是 `chat.completion`（非流式）或 `chat.completion.chunk` 流（流式）。Groot 在标准之外增加了少量扩展字段（`session_id`、`no_history`、`agent_name`），标准客户端会忽略它们。

**请求 Header：**

| Header | 必填 | 说明 |
|--------|------|------|
| `Authorization` | 是 | `Bearer <API Key>`（在 Web 界面 设置 → API Keys 中创建，绑定租户） |
| `Content-Type` | 是 | `application/json` |

**请求 Body：**

```json
{
  "model": "qwen-max",
  "messages": [
    { "role": "system", "content": "你是一名严谨的财务助手。" },
    { "role": "user", "content": "帮我看下这张发票" }
  ],
  "stream": true,
  "stream_options": { "include_usage": true },
  "session_id": "20260419103000523_a1b2",
  "agent_name": "analyst",
  "user": "alice"
}
```

**参数说明：**

| 参数 | 必填 | 说明 |
|------|------|------|
| `messages` | 是 | 消息数组，至少一条，最后一条的 `role` 必须是 `user`；`role` 仅支持 `system`、`user`、`assistant` |
| `messages[].content` | 是 | 字符串，或内容片段数组（仅 `user` 支持数组，见下） |
| `model` | 否 | 模型逻辑名（Web 界面 设置 → 模型 中配置的名称，即 `GET /models` 的 `id`）。省略时依次取执行者 `agent.md` 的 `model`、系统默认对话模型（见 [5.3.3](#533-模型选择)）；要使用的模型不存在或已禁用时返回 400 `model_not_found`，不回落 |
| `stream` | 否 | `true` 走 SSE 流式返回，缺省或 `false` 时一次性返回 |
| `stream_options.include_usage` | 否 | 为 `true` 时在流末尾下发 token 用量 chunk；未开启时各 chunk 的 `usage` 为 `null` |
| `user` | 否 | 终端用户标识，作为会话归属的用户（1 到 64 个字符，仅限字母、数字、下划线、短横线）。省略时回落到请求头 `user`；两者都没有时返回 `400 invalid_request`，API Key 未绑定租户返回 `403 tenant_not_bound`。Web 登录 Cookie 凭证可免 |
| `session_id` | 否 | **扩展字段**。会话 ID，为空则新建会话；有值但会话不存在或不属于当前（租户，用户）则按新会话处理 |
| `no_history` | 否 | **扩展字段**。为 `true` 时本轮仍归入 `session_id` 指定的会话并按轮次留档，但不把该会话的历史作为上下文，每轮独立回答；缺省或 `false` 时按会话历史构建上下文。未传 `session_id` 时无实际影响 |
| `agent_name` | 否 | **扩展字段**。本次请求的执行者（见 [5.3.2](#532-执行者与委派)）；省略或为 `groot` 时由默认 Agent `groot` 执行；其他值必须是已加载的 Agent，否则返回 400 `unknown_agent` |
| `n` | 否 | 仅支持 `1`，其它取值返回 400 |
| `tools` / `tool_choice` | 否 | 仅用于**关闭本轮工具**：`tools: []`（空数组）或 `tool_choice: "none"` 时，本轮不挂载 MCP 工具、Agent 委派（`call_agent`）与 skill 能力，模型看不到任何工具。Groot 不解析客户端自定义工具定义，非空 `tools` 数组与其它 `tool_choice` 取值（如 `auto`、`required`）只表示「不禁用」，不会把客户端工具注入本轮 |
| 其它采样参数 | 否 | `temperature`、`top_p`、`max_tokens`、`max_completion_tokens`、`stop`、`presence_penalty`、`frequency_penalty`、`seed`、`response_format`、`logprobs`、`top_logprobs` 被接受但不生效；采样参数以 Web 界面中模型记录的配置为准 |

`role` 为 `tool`、`function`、`developer` 的消息返回 400 `invalid_request`：Groot 的工具调用由服务端 Agent 执行过程产生，不接受调用方注入工具结果。

**内容片段（`user` 消息的 `content` 为数组时）：**

| `type` | 载荷 | 说明 |
|--------|------|------|
| `text` | `{"type":"text","text":"..."}` | 作为文本，多个 `text` 片段按出现顺序拼接 |
| `image_url` | `{"type":"image_url","image_url":{"url":"data:image/png;base64,..."}}` | 图片，`url` 必须是 `data:<mime>;base64,<payload>` 形式；`detail` 被接受但忽略 |
| `input_audio` | `{"type":"input_audio","input_audio":{"data":"<base64>","format":"wav"}}` | 音频，`format` 仅支持 `wav`、`mp3` |
| `file` | `{"type":"file","file":{"filename":"a.csv","file_data":"data:text/csv;base64,..."}}` | 文本类文件，解码后拼进该条消息的文本部分；非文本 MIME（如 `application/pdf`）返回 400 `unsupported_file_type` |
| `video_url` | — | 不支持，出现时返回 400 |

`image_url`、`input_audio`、`file` 三种片段受 Web 设置面板中的附件数量、单文件体积、总体积与扩展名白名单约束，校验不通过返回错误信封，`code` 取 `invalid_request`（数量超限、缺少文件名或内容、Base64 解码失败）、`unsupported_type`（类型不在白名单内或类型无法识别）或 `file_too_large`（单文件或合计体积超限，HTTP 状态码为 413；其余为 400）。

**消息组装：** 调用方传入的 `messages` 接在服务端已构造的上下文之后——`role: system` 的消息（可多条，按出现顺序以空行连接）作为本次请求的系统提示；除系统消息与最后一条 `user` 之外的其它消息作为调用方历史追加在服务端会话历史之后；最后一条 `user` 的文本部分是本轮指令。系统提示与调用方历史只作用于本次请求，不写入会话记忆。请求中 `no_history` 为 `true` 时，服务端会话历史这一步为空，模型只看到本次请求自带的系统提示、调用方历史与本轮问题。

**两个非标准字段的获取方式：**

`session_id`（会话 ID）与 `chat_id`（对话 ID，即响应体的 `id`）是 OpenAI 标准之外的扩展字段，不在响应头里，按以下方式读取：

| 响应形态 | `session_id` | `chat_id` |
|----------|--------------|-----------|
| 非流式 | 响应体顶层 `session_id` | 响应体顶层 `id` |
| 流式 | 每个 chunk 顶层的 `session_id`（首个 chunk 即可取一次，整条流内不变） | 每个 chunk 顶层的 `id` |

上表说的是原始 JSON 响应体的位置。官方 SDK 会为未知的顶层字段保留属性访问（Python 的 pydantic v2 与 v1 下 `resp.session_id` 都能直接取到），pydantic v2 还会把它们收进 `model_extra` 容器。**推荐先取属性、取不到再取容器**，两种形状都做兼容：

- Python（`openai`）：先取 `resp.session_id` 属性，取不到时再从 `resp.model_extra`（dict）中取 `session_id`；流式 chunk 同理（`chunk.session_id` → `chunk.model_extra`）
- Java（`com.openai:openai-java`）：`resp._additionalProperties()`（`Map<String, JsonValue>`）中取 `session_id`，再用 `convert(String.class)` 转成 `String`；流式 chunk 同为 `chunk._additionalProperties()`

```python
from openai import OpenAI

client = OpenAI(base_url="http://localhost:8080", api_key="在Web界面创建的APIKey")

# 非流式：先取响应对象的 session_id 属性，取不到再从 model_extra 容器取
resp = client.chat.completions.create(
    model="qwen-max",
    messages=[{"role": "user", "content": "你好"}],
    extra_body={"user": "alice"},
)
session_id = getattr(resp, "session_id", None) or (getattr(resp, "model_extra", None) or {}).get("session_id")

# 流式：chunk 同样先取属性、再取容器
stream = client.chat.completions.create(
    model="qwen-max",
    messages=[{"role": "user", "content": "继续"}],
    stream=True,
    extra_body={"session_id": session_id, "user": "alice"},
)
for event in stream:
    sid = getattr(event, "session_id", None) or (getattr(event, "model_extra", None) or {}).get("session_id")
    if sid:
        session_id = sid  # 首个 chunk 取一次即可
    ...
```

不同 SDK 版本对未知顶层字段的处理并不一致，流式与非流式也可能表现不同。因此取值时先试属性访问、再试额外字段容器（`model_extra` / `_additionalProperties()`），两种途径都取不到时，用 `client.chat.completions.with_raw_response.create(...)`（Java 为 `client.chat().completions().withRawResponse().create(...)`）拿原始响应自行解析，或先发起一次非流式调用取得 `session_id` 再用于后续流式请求。

Java 取法示例：

```java
JsonValue raw = resp._additionalProperties().get("session_id");
String sessionId = raw == null ? null : raw.convert(String.class);
```

**非流式响应（`stream` 为 `false` 或缺省）：**

```json
{
  "id": "20260419103000523_k3f9",
  "object": "chat.completion",
  "created": 1762056000,
  "model": "qwen-max",
  "session_id": "20260419103000523_a1b2",
  "choices": [
    {
      "index": 0,
      "message": { "role": "assistant", "content": "这张发票的开票日期是 2026-10-21，金额 1280.00 元。" },
      "finish_reason": "stop"
    }
  ],
  "usage": { "prompt_tokens": 1024, "completion_tokens": 128, "total_tokens": 1152 }
}
```

| 字段 | 说明 |
|------|------|
| `id` | 本次对话 ID（即 `chat_id`） |
| `object` | 固定 `chat.completion` |
| `created` | 本轮开始的 Unix 秒时间戳 |
| `model` | 实际使用的模型逻辑名 |
| `session_id` | 扩展字段，本轮对应的会话 ID |
| `choices[0].message.content` | 顶层执行者输出的正文；被委派执行的正文不包含在内 |
| `choices[0].message.reasoning_content` | 扩展字段，顶层执行者的思考过程；模型未产出时省略 |
| `choices[0].message.error` | 扩展字段，执行失败时给出 `{"message":"...","code":"..."}`；`code` 为终止类错误码（`llm_unavailable`、`context_length_exceeded`、`max_iterations_exceeded`、`agent_unavailable`、`execution_error`），取消时不带 |
| `choices[0].finish_reason` | 结束原因，如 `stop`、`length`、`tool_calls`；执行失败时为 `"error"` |
| `usage` | 整棵委派树（顶层执行与全部被委派执行）的 token 用量合计 |

Agent 执行失败时 HTTP 状态码仍为 `200`，`finish_reason` 为 `"error"`，错误详情与错误码在 `message.error` 中给出。非流式响应没有工具结果通道，工具级失败由模型在最终回答中说明。本轮未产出任何正文时，`content` 为「任务执行完成，但未获得明确结果」。

**流式响应（`stream` 为 `true`）：**

响应 Header：

| Header | 取值 |
|--------|------|
| `Content-Type` | `text/event-stream` |
| `Cache-Control` | `no-cache` |
| `Connection` | `keep-alive` |

响应体为 SSE 流，每条事件使用标准 `data:` 行承载一个 JSON 对象，流结束时发送 `data: [DONE]`（非 JSON）。

```
data: <JSON内容>\n\n
data: [DONE]
```

JSON 对象采用 OpenAI Chat Completions 流式分块格式（`chat.completion.chunk`），任何兼容 OpenAI 流式接口的客户端库都可以直接解析这条流。工具执行结果（`role:"tool"` 的 delta）与被委派执行的归属字段（`agent_name`、`chat_id`、`parent_chat_id`）是 Groot 在 `delta` 内的扩展。这两类事件的 `delta.content` 同样有值，客户端拼接回答正文时需要把它们排除，做法见下文[使用标准 OpenAI 客户端拼接正文](#使用标准-openai-客户端拼接正文)。

**分块外层字段：**

| 字段 | 类型 | 取值 |
|------|------|------|
| `id` | string | 本次对话 ID（即 `chat_id`），整条流内不变 |
| `object` | string | 固定 `"chat.completion.chunk"` |
| `created` | int | 对话开始时间的 Unix 秒，整条流内不变 |
| `model` | string | 生成该事件的模型逻辑名称（Web 界面 设置 → 模型 中配置的名称）。顶层执行者的事件为顶层执行实际使用的模型名；被委派执行的事件（`delta` 带 `agent_name`）为该次执行实际使用的模型名 |
| `session_id` | string | **扩展字段**，本轮对应的会话 ID；每个 chunk 都带，整条流内不变 |
| `choices` | array | 普通事件恒为单元素数组，`choices[0].index` 恒为 `0`；usage chunk 为空数组 `[]` |
| `usage` | object \| null | 普通事件为 `null`；开启 `stream_options.include_usage` 时，末尾的 usage chunk 为 `{prompt_tokens, completion_tokens, total_tokens}`，为整棵委派树（顶层执行与全部被委派执行）的合计 |

`choices[0]` 结构：

| 字段 | 类型 | 说明 |
|------|------|------|
| `index` | int | 恒为 `0` |
| `delta` | object | 本块增量内容，事件类型由其中的字段组合判定（见下文） |
| `finish_reason` | string \| null | 阶段结束原因，非结束块为 `null` |

流内执行失败时下发一个 `data: {"error":{...}}\n\n` 事件（错误信封形状，`type` 为 `api_error`），随后是 `data: [DONE]`。出错前已经消耗 token 且请求带 `stream_options.include_usage: true` 时，error 事件与 `[DONE]` 之间有一条 usage 事件。执行被取消（用户停止、上层超时）且已经消耗 token 时，同样在 `[DONE]` 之前下发一条 usage 事件，此时没有 error 事件。

---

#### SSE 事件识别规则

```
data == "[DONE]"                     → 流结束
存在顶层 error                        → error 事件（终结性）
choices 为空数组且 usage 非 null       → usage 事件（位于 [DONE] 之前）
d = choices[0].delta
  d.role == "tool"                   → tool_result 事件
  d.tool_calls 存在                   → tool_calls 事件（按 function.name 区分 skill / call_agent / 普通工具）
  d.reasoning_content 存在            → thinking 事件
  d.content 存在                      → message 事件
choices[0].finish_reason 非 null      → finish 事件
```

每条事件只承载一种类型，`reasoning_content` 与 `content` 不会出现在同一个 `delta` 中。

**事件归属：** 被委派执行产生的事件在 `delta` 内附带三个字段；顶层执行者的事件三者都不带。

| 字段 | 类型 | 说明 |
|------|------|------|
| `agent_name` | string | 产生该事件的被委派 Agent 的名字 |
| `chat_id` | string | 该次被委派执行的 `chat_id`。同一个 Agent 在一次请求中被多次或并行委派时，各次执行的 `chat_id` 不同，客户端据此区分 |
| `parent_chat_id` | string | 发起这次委派的执行的 `chat_id`；由顶层执行者发起时等于 chunk 顶层的 `id` |

委派可以多层嵌套，各层的事件都透出到同一条流中，客户端按 `chat_id` 归属、按 `parent_chat_id` 还原层级。

#### SSE 事件类型与处理方式

| 事件 | delta 字段 | finish_reason | 标准客户端可见 | 客户端处理 |
|------|-----------|---------------|---------------|-----------|
| `thinking` | `role:"assistant"`, `reasoning_content` | `null` | 可见（事实标准字段） | 思考过程区（折叠/灰色），**不放入正文** |
| `message` | `role:"assistant"`, `content` | `null` | 可见 | **正文区逐字追加渲染** |
| `tool_calls` | `role:"assistant"`, `tool_calls[]` | `null` | 可见 | 「正在调用 xxx」提示；skill 调用为 `function.name == "skill"`，Agent 委派为 `function.name == "call_agent"` |
| `finish` | `{}`（被委派执行的事件含 `agent_name`、`chat_id`、`parent_chat_id`） | 上游模型返回的 OpenAI 结束原因，原样透传；常见为 `"stop"` / `"tool_calls"` / `"length"` / `"content_filter"` | 可见 | 阶段结束标记，位于 `choices[0].finish_reason`；一次对话可出现多次（每轮 ReAct 一次），不展示 |
| `tool_result` | `role:"tool"`, `tool_call_id`, `tool_name`, `content`, `error` | `null` | 可见（Groot 扩展；`delta.content` 有值，按 `role:"tool"` 排除） | **工具调用结果区（调用详情面板）**，不放入正文；`error` 为 `true` 表示这是一次以工具结果返回的失败（MCP 工具错误信封、`call_agent` 的委派失败、未知工具纠正等），本轮对话继续，详见 [5.2.5](#525-mcp-工具错误处理)；其余情况为 `false` |
| `usage` | —（`choices` 为 `[]`，顶层 `usage` 对象） | — | 可见（OpenAI `include_usage` 标准形状） | 本次请求整棵委派树的 token 用量合计；一次对话最多一条，紧邻 `[DONE]` 之前；执行出错或被取消时只要已经消耗 token 同样下发；仅在请求带 `stream_options.include_usage: true` 时下发，未开启时不出现 |
| `error` | —（无 `choices`，顶层为 `error` 对象） | — | 可见 | **终结性**：致命错误（LLM 连接失败、Agent 执行失败即 `NodeRunError`（含 `failed to stream tool call ...`）、Agent 执行 panic、执行者装配失败等），之后不再有 `choices` 事件，流以 `[DONE]` 结束（已消耗 token 且开启 `include_usage` 时中间有一条 usage 事件），收到即视为对话结束；此时该对话以 `failed` 状态持久化 |
| `done` | — | — | 可见 | `data: [DONE]`，对话流结束 |

**关键规则：**

- `message` 事件 —— **唯一放入正文区的内容**，逐 chunk 拼接
- `tool_result` 事件 —— **不应出现在正文区**，放入独立的调用详情面板（含 tool_name、error、content）
- `thinking` 事件 —— 放入思考过程折叠区，用户可选展开
- `finish` 事件 —— 只用于判断 `stop` / `tool_calls`，不展示
- `error` 事件 —— 只用于无法继续执行的致命错误，且具备终结性：任何执行级致命错误（LLM 连接失败、上下文超限、最大步数耗尽、Agent 装配或执行失败、未识别的执行错误等）都不可恢复——Groot 下发一条 `error` 事件并以 `[DONE]` 结束流，同时将该对话记录为 `failed`；工具级失败已降级为 `tool_result`（`error: true`），不再以 `error` 事件呈现
- 带 `chat_id` 的事件来自被委派的执行 —— 其 `message` 正文属于该次委派的输出，不属于本次对话的最终回答；最终回答只由不带 `chat_id` 的 `message` 事件拼接而成

#### 使用标准 OpenAI 客户端拼接正文

标准 OpenAI 客户端通常把每个 chunk 的 `choices[0].delta.content` 直接拼接成回答。Groot 的流中有三类事件的 `delta.content` 有值：

| 事件 | 识别方式 | `delta.content` 的内容 | 是否属于最终回答 |
|------|---------|----------------------|----------------|
| 顶层执行者的 `message` | `delta.role == "assistant"`，`delta` 中没有 `chat_id` | 最终回答的正文分片 | 是 |
| 被委派执行的 `message` | `delta.role == "assistant"`，`delta` 中有 `chat_id` | 被委派 Agent 的输出分片 | 否 |
| `tool_result` | `delta.role == "tool"` | 工具返回的结果全文；委派工具 `call_agent` 的结果是被委派 Agent 的最终输出 | 否 |

一次委派的输出因此在流中出现两次：先是被委派执行的 `message` 分片，再是 `call_agent` 的 `tool_result` 全文。顶层执行者随后基于该结果给出自己的回答。把所有 `delta.content` 无条件拼接，得到的是工具结果、被委派 Agent 的输出与最终回答混在一起的文本。

拼接最终回答的规则：只取 `delta.role` 不是 `"tool"` 且 `delta` 中没有 `chat_id` 的 chunk 的 `content`。多层委派时各层被委派执行的事件都带 `chat_id`，同一条规则即可全部排除。

```python
for chunk in stream:
    if not chunk.choices:  # usage chunk 的 choices 为空
        continue
    delta = chunk.choices[0].delta
    # chat_id 是扩展字段：先按属性取，取不到再从 model_extra 取
    chat_id = getattr(delta, "chat_id", None) or (delta.model_extra or {}).get("chat_id")
    if delta.role == "tool" or chat_id:
        continue
    if delta.content:
        print(delta.content, end="")
```

思考过程在 `delta.reasoning_content` 中，与 `content` 不在同一个 chunk 内，按 `content` 拼接时不会混入。

只需要最终回答、不展示执行过程的调用方可以使用非流式请求（`stream` 为 `false` 或缺省）：响应的 `choices[0].message.content` 只含顶层执行者的正文，不含工具结果与被委派 Agent 的输出。

---

#### SSE 事件 JSON 结构

以下每种事件均给出完整的 chunk 示例。`id/object/created/model` 在每条事件中都存在；`id` 与 `created` 整条流内不变。示例中省略了扩展字段 `session_id`（实际每个 chunk 顶层都带，值整条流内不变）。

**thinking：**

```json
{
  "id": "chat_abc",
  "object": "chat.completion.chunk",
  "created": 1760947200,
  "model": "qwen-max",
  "choices": [
    {
      "index": 0,
      "delta": {
        "role": "assistant",
        "reasoning_content": "思考内容"
      },
      "finish_reason": null
    }
  ]
}
```

**message：**

```json
{
  "id": "chat_abc",
  "object": "chat.completion.chunk",
  "created": 1760947200,
  "model": "qwen-max",
  "choices": [
    {
      "index": 0,
      "delta": {
        "role": "assistant",
        "content": "回答内容"
      },
      "finish_reason": null
    }
  ]
}
```

注意：thinking 和 message 是独立的两个 chunk，不会在同一条中出现 `reasoning_content` + `content`。

**tool_calls：**

```json
{
  "id": "chat_abc",
  "object": "chat.completion.chunk",
  "created": 1760947200,
  "model": "qwen-max",
  "choices": [
    {
      "index": 0,
      "delta": {
        "role": "assistant",
        "tool_calls": [
          {
            "index": 0,
            "id": "call_xxx",
            "type": "function",
            "function": {
              "name": "工具名称",
              "arguments": "JSON 格式参数字符串"
            }
          }
        ]
      },
      "finish_reason": null
    }
  ]
}
```

> `tool_calls[]` 元素结构与 OpenAI 一致。`index` 和 `extra` 字段为 omitempty，存在多工具调用或模型附加元数据时才出现。

**finish：**

```json
{
  "id": "chat_abc",
  "object": "chat.completion.chunk",
  "created": 1760947200,
  "model": "qwen-max",
  "choices": [
    {
      "index": 0,
      "delta": {},
      "finish_reason": "stop"
    }
  ]
}
```

`finish_reason` 为上游模型返回的 OpenAI 结束原因，原样透传：

| finish_reason | 含义 | 后续事件 |
|--------------|------|---------|
| `tool_calls` | LLM 决定调用工具 | 下一个事件通常为 `tool_result`；工具执行失败同样以 `tool_result`（`error: true`）呈现，仅执行级致命错误才为 `error` + `[DONE]` |
| `stop` | 当前回答正常完成 | 可能继续下一轮 tool_calls，最终 `[DONE]` |
| `length` | 达到最大 token 限制 | 当前回答截断，可能继续或 `[DONE]` |
| `content_filter` | 内容被安全过滤 | 当前回答中断 |
| `null` | 非结束块 | 流式传输中的中间状态（thinking / message / tool_calls / tool_result 事件） |

**tool_result：**

```json
{
  "id": "chat_abc",
  "object": "chat.completion.chunk",
  "created": 1760947200,
  "model": "qwen-max",
  "choices": [
    {
      "index": 0,
      "delta": {
        "role": "tool",
        "tool_call_id": "call_xxx",
        "tool_name": "list_directory",
        "content": "执行结果（可能是纯文本或 JSON 字符串）",
        "error": false
      },
      "finish_reason": null
    }
  ]
}
```

`tool_result` 的 `error` 字段在工具正常返回且结果不是错误信封时为 `false`；工具失败时为 `true`，`content` 携带错误信封（`type` 为 `groot_tool_error`，见 [5.2.5](#525-mcp-工具错误处理)），本轮对话继续。参数不合法、工具名不存在、MCP 工具错误、委派失败都属于此类。只有执行级致命错误（LLM 连接失败、上下文超限、最大步数耗尽且无法继续、Agent 装配或执行失败等）才不经 `tool_result`，而是由 Groot 下发一条 `error` 事件、紧跟 `[DONE]`，并将该对话记录为 `failed`。

**error：**

```json
{
  "error": {
    "message": "模型服务暂时不可用，请稍后重试",
    "type": "api_error",
    "param": null,
    "code": "llm_unavailable"
  }
}
```

错误事件不含 `choices`。错误事件是**终结性**的：之后没有任何 `choices` 事件，流以 `data: [DONE]` 结束，客户端收到 `error` 即可视为本次对话结束。`error.code` 为终止类错误码：`llm_unavailable`、`context_length_exceeded`、`max_iterations_exceeded`、`agent_unavailable`、`execution_error`；启用 `error_policy: abort` 的 MCP 沿用该次工具错误的码（如 `tool_timeout`）。执行被取消时不写 error 事件，该项为空。出错前已经消耗 token 且请求带 `stream_options.include_usage: true` 时，error 事件与 `[DONE]` 之间有一条 usage 事件。执行被取消且已经消耗 token 时没有 error 事件，usage 事件同样位于 `[DONE]` 之前。

**被委派执行的事件：**

事件来自被委派的执行时，`delta` 内多出 `agent_name`、`chat_id`、`parent_chat_id` 三个字段，`model` 为该次执行实际使用的模型名。适用于 thinking / message / tool_calls / finish / tool_result 全部五种事件。

```json
{
  "id": "20260419103000523_k3f9",
  "object": "chat.completion.chunk",
  "created": 1760947200,
  "model": "kimi-k2.5",
  "session_id": "20260419103000523_a1b2",
  "choices": [
    {
      "index": 0,
      "delta": {
        "role": "assistant",
        "content": "北京今天晴，气温 18 到 27 度。",
        "agent_name": "weather",
        "chat_id": "20260419103002118_p7q2",
        "parent_chat_id": "20260419103000523_k3f9"
      },
      "finish_reason": null
    }
  ],
  "usage": null
}
```

---

#### SSE 事件流示例

以下示例中，每个场景的首条事件给出完整外层结构；后续各行以 `{..., "choices":[...]}` 的形式省略与首条相同的 `id/object/created/model/usage` 字段（实际流中每条事件都完整携带这五个字段，`usage` 仅在末尾的 usage chunk 中非 null）。

**场景1：纯 LLM 回答（无 thinking）**

> 以下请求带 `stream_options.include_usage: true`；未开启该选项时末尾的 usage 事件不会下发，`[DONE]` 之前不再有该行。

```
data: {"id":"chat_abc","object":"chat.completion.chunk","created":1760947200,"model":"qwen-max","choices":[{"index":0,"delta":{"role":"assistant","content":"回答内容..."},"finish_reason":null}],"usage":null}
data: {..., "choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}
data: {"id":"chat_abc","object":"chat.completion.chunk","created":1760947200,"model":"qwen-max","choices":[],"usage":{"prompt_tokens":120,"completion_tokens":45,"total_tokens":165}}
data: [DONE]
```

**场景2：LLM 回答带 thinking**

> 以下请求带 `stream_options.include_usage: true`；未开启时末尾的 usage 事件不会下发。

```
data: {"id":"chat_abc","object":"chat.completion.chunk","created":1760947200,"model":"qwen-max","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"思考过程..."},"finish_reason":null}],"usage":null}
data: {..., "choices":[{"index":0,"delta":{"role":"assistant","content":"回答内容..."},"finish_reason":null}]}
data: {..., "choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}
data: {"id":"chat_abc","object":"chat.completion.chunk","created":1760947200,"model":"qwen-max","choices":[],"usage":{"prompt_tokens":130,"completion_tokens":96,"total_tokens":226}}
data: [DONE]
```

**场景3：工具调用**

> 以下请求带 `stream_options.include_usage: true`；未开启时末尾的 usage 事件不会下发。

```
data: {"id":"chat_abc","object":"chat.completion.chunk","created":1760947200,"model":"qwen-max","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"我需要读取文件"},"finish_reason":null}],"usage":null}
data: {..., "choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_abc123","type":"function","function":{"name":"file_read","arguments":"{\"path\":\"/etc/hosts\"}"}}]},"finish_reason":null}]}
data: {..., "choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}
data: {..., "choices":[{"index":0,"delta":{"role":"tool","tool_call_id":"call_abc123","tool_name":"file_read","content":"127.0.0.1 localhost\n::1 localhost","error":false},"finish_reason":null}]}
data: {..., "choices":[{"index":0,"delta":{"role":"assistant","content":"文件内容如下：127.0.0.1 localhost"},"finish_reason":null}]}
data: {..., "choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}
data: {"id":"chat_abc","object":"chat.completion.chunk","created":1760947200,"model":"qwen-max","choices":[],"usage":{"prompt_tokens":410,"completion_tokens":72,"total_tokens":482}}
data: [DONE]
```

**场景4：委派给其他 Agent**

> 顶层执行者 `groot`（模型 `qwen-max`）把任务委派给 `weather`（模型 `kimi-k2.5`）。带 `chat_id` 的行来自被委派的执行；以下请求带 `stream_options.include_usage: true`。

```
data: {"id":"chat_abc","object":"chat.completion.chunk","created":1760947200,"model":"qwen-max","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_d1","type":"function","function":{"name":"call_agent","arguments":"{\"agent_name\":\"weather\",\"task\":\"查询北京今天的天气\"}"}}]},"finish_reason":null}],"usage":null}
data: {..., "choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}
data: {..., "model":"kimi-k2.5", "choices":[{"index":0,"delta":{"role":"assistant","content":"北京今天晴，18 到 27 度。","agent_name":"weather","chat_id":"chat_def","parent_chat_id":"chat_abc"},"finish_reason":null}]}
data: {..., "model":"kimi-k2.5", "choices":[{"index":0,"delta":{"agent_name":"weather","chat_id":"chat_def","parent_chat_id":"chat_abc"},"finish_reason":"stop"}]}
data: {..., "choices":[{"index":0,"delta":{"role":"tool","tool_call_id":"call_d1","tool_name":"call_agent","content":"北京今天晴，18 到 27 度。","error":false},"finish_reason":null}]}
data: {..., "choices":[{"index":0,"delta":{"role":"assistant","content":"北京今天天气晴朗，气温 18 到 27 度。"},"finish_reason":null}]}
data: {..., "choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}
data: {"id":"chat_abc","object":"chat.completion.chunk","created":1760947200,"model":"qwen-max","choices":[],"usage":{"prompt_tokens":620,"completion_tokens":88,"total_tokens":708}}
data: [DONE]
```

末尾的 usage 是 `groot` 与 `weather` 两次执行的合计。

#### SSE 前端实现伪代码

```javascript
// 第一步：把 chunk 摊平成扁平事件对象
function flattenChunk(chunk) {
  if (chunk.error) {
    // 顶层 error → 终结性错误事件；code 为终止类错误码，可用于分支提示
    return { event: "error", message: chunk.error.message, code: chunk.error.code };
  }
  const choice = chunk.choices[0];
  // delta 字段 + finish_reason 合并为一个扁平对象
  return { ...choice.delta, finish_reason: choice.finish_reason };
}

// 第二步：按字段分派
const pendingTools = new Map(); // tool_call_id → 开始时间，用于统计工具环节耗时

eventSource.onmessage = (e) => {
  if (e.data === "[DONE]") { /* 流结束 */ return; }
  const c = JSON.parse(e.data);
  if (Array.isArray(c.choices) && c.choices.length === 0 && c.usage) { /* usage 事件 */ return; }
  const data = flattenChunk(c);

  if (data.event === "error") {
    // error → 终结性，提示用户并结束本次对话（随后会收到 [DONE]）
    showError(data.message);
    return;
  }

  if (data.role === "tool") {
    // tool_result → 工具调用详情面板，不放入正文
    const startedAt = pendingTools.get(data.tool_call_id);
    pendingTools.delete(data.tool_call_id);
    showToolResult(data.tool_name, data.content, data.error, startedAt && Date.now() - startedAt);
  } else if (data.role === "assistant") {
    if (data.reasoning_content) {
      // thinking → 思考区折叠显示
      appendThinking(data.reasoning_content);
    } else if (data.tool_calls) {
      // tool_calls → 工具调用中提示，记录每个 tool_call_id 的起点
      data.tool_calls.forEach(c => {
        pendingTools.set(c.id, Date.now());
        showToolCalling(c.function.name);
      });
    } else if (data.content) {
      // message → 唯一放入正文区的内容；带 chat_id 的是被委派执行的输出，不进入最终回答
      if (!data.chat_id) appendMessage(data.content);
    }
  }
  // finish → 内部判断，不展示（finish 事件的 delta 为空对象，没有 role）
  if (data.finish_reason === "stop") { /* 阶段结束 */ }
};
```

环节耗时由客户端自行计算：工具环节在收到 `tool_calls` 事件时记起点、收到同 `tool_call_id` 的 `tool_result` 时结算；思考环节在首个 `thinking` 块记起点、下一个非 `thinking` 事件到达时结算。

**请求示例：**

**新会话（非流式）：**
```bash
curl -X POST http://localhost:8080/chat/completions \
  -H "Authorization: Bearer 在Web界面创建的APIKey" \
  -H "Content-Type: application/json" \
  -d '{
        "user": "alice",
        "messages": [
          {"role": "user", "content": [
            {"type": "text", "text": "帮我分析这份 CSV 财务报告"},
            {"type": "file", "file": {"filename": "Q3_Report.csv", "file_data": "data:text/csv;base64,..."}}
          ]}
        ]
      }'
```

**继续会话（流式）：**
```bash
curl -N -X POST http://localhost:8080/chat/completions \
  -H "Authorization: Bearer 在Web界面创建的APIKey" \
  -H "Content-Type: application/json" \
  -d '{
        "stream": true,
        "stream_options": {"include_usage": true},
        "session_id": "20260419103000523_a1b2",
        "user": "alice",
        "messages": [{"role": "user", "content": "根据刚才的分析，生成一份总结报告"}]
      }'
```

续聊时 `user` 须与会话创建时一致，且使用同一租户的 API Key；归属不符时按新会话处理并在响应中返回新的 `session_id`，即使该会话 ID 正有对话在运行也不返回 409。

---

### 7.4 GET /models - 模型列表

需要携带具有 `chat` 权限的 API Key。返回 Groot 中配置的全部启用模型，采用 OpenAI 的列表格式，可直接供 OpenAI SDK 的模型选择与校验使用：

```bash
curl http://localhost:8080/models \
  -H "Authorization: Bearer 在Web界面创建的APIKey"
```

响应：

```json
{
  "object": "list",
  "data": [
    {
      "id": "qwen-max",
      "object": "model",
      "created": 1762000000,
      "owned_by": "groot"
    }
  ]
}
```

| 字段 | 说明 |
|------|------|
| `object` | 固定为 `list` |
| `data[].id` | 模型逻辑名，即 `/chat/completions` 的 `model` 取值 |
| `data[].object` | 固定为 `model` |
| `data[].created` | 模型记录的创建时间，Unix 秒 |
| `data[].owned_by` | 固定为 `groot` |

只列启用的模型；被禁用的模型不能用于对话，不会出现在列表中。模型的上游地址、密钥、默认类型等配置细节不在本接口暴露，请在 Web 界面 **设置 → 模型** 中查看。

---

### 7.5 POST /audio/transcriptions - 音频转录

需要携带具有 `chat` 权限的 API Key。本接口与会话无关，不要求 `user`。

把音频转成文字。请求为 `multipart/form-data`：

| 字段 | 必填 | 说明 |
|------|------|------|
| `file` | 是 | 音频文件，支持 `.webm`、`.mp3`、`.mp4`、`.mpeg`、`.mpga`、`.m4a`、`.wav`、`.ogg`、`.flac` |
| `model` | 否 | 转录模型名（表单字段），省略时使用默认 ASR 模型 |
| `language` | 否 | 音频语种的 ISO-639-1 代码，如 `zh`、`en`，可提升准确率 |
| `prompt` | 否 | 提示文本，透传给上游 |
| `response_format` | 否 | 响应格式：`json`、`text`、`srt`、`verbose_json`、`vtt`，缺省 `json` |
| `temperature` | 否 | 透传给上游 |
| `timestamp_granularities[]` | 否 | 透传给上游 |

```bash
curl -X POST http://localhost:8080/audio/transcriptions \
  -H "Authorization: Bearer 在Web界面创建的APIKey" \
  -F "file=@recording.webm" \
  -F "model=whisper-1"
```

**响应：** Groot 把上游的响应体与 `Content-Type` 原样透传，不解析、不改写，也不在响应中附加字段。不同 `response_format` 的响应形态由上游决定：

| `response_format` | 响应体 |
|-------------------|--------|
| `json`（缺省） | `{"text": "打开登录日志"}` |
| `text` | 纯文本正文 |
| `srt` / `vtt` | 字幕文本 |
| `verbose_json` | 带分段与时间戳的完整对象 |

上游返回非 2xx 且响应体是 OpenAI 错误信封时，原样转发上游的状态码、`Content-Type` 与响应体；其它情况（网关错误页、连接失败、超时）返回 502 `upstream_error`。

**错误响应：**

| HTTP 状态码 | 错误码 | 说明 |
|------------|--------|------|
| 400 | `invalid_request` | 缺少 `file` 字段 |
| 400 | `unsupported_type` | 扩展名不受支持 |
| 400 | `model_not_found` | 模型不存在、已禁用或未配置默认 ASR 模型 |
| 413 | `file_too_large` | 超过 Web 设置面板中的单文件上限（`attachment.max_size`） |
| 500 | `internal_error` | 内部错误 |
| 502 | `upstream_error` | 上游转录服务出错，`message` 透传原文 |

模型名取用顺序为表单 `model` → 默认 ASR 模型（在 设置 → 模型 中设置）。显式指定的模型不存在或已禁用时直接返回 400，不回落到默认 ASR 模型。

---

### 7.6 POST /audio/speech - 文本转语音

需要携带具有 `chat` 权限的 API Key。本接口与会话无关，不要求 `user`。

把文本合成为语音。请求为 `application/json`，字段与 OpenAI 语音合成规范一致：

| 字段 | 必填 | 说明 |
|------|------|------|
| `input` | 是 | 要合成的文本，去除首尾空白后不能为空，最长 4096 个字符 |
| `voice` | 是 | 音色，原样透传给上游模型（如 `alloy`），长度上限 64 个字符 |
| `model` | 否 | 合成模型名，省略时使用默认 TTS 模型 |
| `language` | 否 | 合成语种，取值由上游定义（如 vLLM-Omni 的 `Chinese`、`English`、`Auto`），长度上限 16 个字符；省略时不下发，由上游自行判断 |
| `instructions` | 否 | 风格指令（OpenAI 规范字段，如「用轻快的语气朗读」），长度上限 500 个字符，原样透传，仅支持指令的模型有效；省略时不下发 |
| `speed` | 否 | 语速，透传给上游 |
| `response_format` | 否 | 音频格式，可选 `mp3`、`opus`、`aac`、`flac`、`wav`、`pcm`；省略时由上游决定（通常为 `mp3`） |

`voice`、`language`、`instructions` 均去除首尾空白后透传，超出长度上限返回 400 `invalid_request`。请求体中出现的其他未知字段会被忽略，不下发也不报错。

```bash
curl -X POST http://localhost:8080/audio/speech \
  -H "Authorization: Bearer 在Web界面创建的APIKey" \
  -H "Content-Type: application/json" \
  -d '{"input": "你好，欢迎使用 Groot。", "model": "tts-1", "voice": "alloy", "instructions": "用轻快的语气朗读", "response_format": "mp3"}' \
  -o out.mp3
```

**响应：**

- 状态码 `200`，响应体为音频二进制，上游音频流直接转发
- `Content-Type` 透传上游的值；上游未给出时按 `response_format` 推断（`mp3` → `audio/mpeg`、`opus` → `audio/ogg`、`aac` → `audio/aac`、`flac` → `audio/flac`、`wav` → `audio/wav`、`pcm` → `audio/pcm`），未指定格式时为 `audio/mpeg`
- 响应不带任何自定义头

**错误响应：**

| HTTP 状态码 | 错误码 | 说明 |
|------------|--------|------|
| 400 | `invalid_request` | 请求体不是合法 JSON、`input` 为空或超过 4096 个字符、缺少 `voice`、`voice` / `language` / `instructions` 超过长度上限、`response_format` 不在允许值内 |
| 400 | `model_not_found` | 模型不存在、已禁用或未配置默认 TTS 模型 |
| 500 | `internal_error` | 内部错误 |
| 502 | `upstream_error` | 上游语音合成服务出错，`message` 透传原文 |

模型名取用顺序为 JSON `model` → 默认 TTS 模型（在 设置 → 模型 中设置）。显式指定的模型不存在或已禁用时直接返回 400，不回落到默认 TTS 模型。

---

### 7.7 POST /image/understanding - 图片解析

需要携带具有 `chat` 权限的 API Key。本接口与会话无关，不要求 `user`。

本接口在 OpenAI 中没有对应路由，请求结构沿用 Groot 自有形状，参数命名与 OpenAI 对齐（模型名用 `model` 字段）。提交一张图片和一段可选的解析指令，返回模型输出的文本。请求为 `application/json`：

| 字段 | 必填 | 说明 |
|------|------|------|
| `attachments` | 是 | 图片附件数组，长度必须为 1 |
| `attachments[].type` | 是 | 必须为 `"image"` |
| `attachments[].name` | 是 | 文件名，扩展名用于文件头识别失败时判定类型 |
| `attachments[].content` | 是 | 图片的纯 Base64 内容，不带 `data:` 前缀 |
| `instruction` | 否 | 解析指令，如「把这张发票转成 JSON，字段：金额、日期、开票方」。省略或为空白时使用内置默认指令：请详细描述这张图片的内容；如果图片中包含文字，请完整识别并逐字输出。 |
| `model` | 否 | 模型逻辑名，省略时使用默认视觉模型 |

图片类型由文件头识别（`image/*`，含 ICO）；文件头无法识别时按扩展名兜底：`.png`、`.jpg`、`.jpeg`、`.webp`、`.gif`、`.bmp`。

**请求示例：**

```bash
# 生成不带换行的 Base64（带换行的同样可用）
BASE64=$(base64 -w 0 invoice.png)   # macOS: base64 -i invoice.png | tr -d '\n'

curl -X POST http://localhost:8080/image/understanding \
  -H "Authorization: Bearer 在Web界面创建的APIKey" \
  -H "Content-Type: application/json" \
  -d '{"model":"qwen-vl-max","instruction":"把这张发票转成 JSON，字段：金额、日期、开票方",
       "attachments":[{"type":"image","name":"invoice.png","content":"'"$BASE64"'"}]}'
```

**响应：**

```json
{
  "text": "金额：1280.00 元；日期：2026-10-21；开票方：某某科技有限公司",
  "model": "qwen-vl-max",
  "usage": { "prompt_tokens": 1024, "completion_tokens": 48, "total_tokens": 1072 }
}
```

- `text`：模型输出的原文，原样返回，Groot 不解析、不改写。
- `model`：实际使用的模型名。
- `usage`：上游返回 token 用量时给出，未返回时省略该字段。

**错误响应：**

| HTTP 状态码 | 错误码 | 说明 |
|---|---|---|
| 400 | `invalid_request` | 请求体非法、`attachments` 数量不为 1、附件缺少文件名或内容、`content` 不是合法 Base64 |
| 400 | `unsupported_type` | 附件 `type` 不是 `image`；文件头识别出明确的非图片类型，或无法识别且扩展名不匹配 |
| 413 | `file_too_large` | 附件超过单文件或单次合计体积上限 |
| 400 | `model_not_found` | 模型不存在、已禁用或未配置默认视觉模型 |
| 499 | `client_closed_request` | 调用方在拿到响应前放弃请求（连接中断、超时取消等）。与 `502` 分开：这不是上游故障，日志记录为「图片解析已中断」而非「图片解析失败」 |
| 500 | `internal_error` | 内部错误（读取附件配置失败等） |
| 502 | `upstream_error` | 上游图片解析服务出错，`message` 透传上游原文 |

模型名取用顺序为请求体 `model` → 默认视觉模型（在 设置 → 模型 中设置）。显式指定的模型不存在或已禁用时直接返回 400，不回落到默认视觉模型。

---

### 7.8 Python 插件 - 插件托管与 /plugins/{name}

**插件开发手册：** 要创建自定义 Python 插件、调试流式响应或编写插件单测，请阅读 [Python 插件开发手册](docs/plugin-development.md)。它包含完整可运行的 `word-count` 与 SSE 示例、入口契约、依赖安装、鉴权和故障排查。

Groot 可托管 Python 插件并对外代理。`groot plugins init` 在 `{GROOT_HOME}/plugins/` 下创建固定布局：

```
plugins/
├── plugin.yaml                # 全局配置：启动/请求超时、插件权限点、插件日志级别（全注释模板）
├── requirements.txt           # 基础依赖：fastapi、uvicorn、python-multipart（所有插件共用）
├── .sdk/                      # 运行时解压的 Python SDK（由 Groot 维护）
├── _template/                 # 手工复制用模板副本；groot plugins create 使用内嵌模板
└── .venv/                     # 共享虚拟环境，由 groot plugins init 创建
```

新建自定义插件执行 `groot plugins create <插件名>`，它校验插件名后从内嵌模板生成骨架；生成的目录结构与 `_template/` 一致，之后编辑 `app/main.py` 并按需安装业务依赖。在 `{GROOT_HOME}/plugins/` 下手工复制 `_template/` 仍然可用。

Web 工作空间面板的 Plugin 组同样提供「新建」与「上传」：新建按内嵌模板生成 `plugins/<插件名>/app/__init__.py`、`app/main.py` 与 `requirements.txt`；上传把本地插件目录整体导入到 `plugins/<插件名>/`，要求目录根下存在上述三个文件。两者都要求 `plugins/` 已初始化，名称须以小写字母或数字开头、仅含小写字母、数字、下划线与连字符，且不能是保留名 `healthz`。生成或导入的插件在重启服务后加载。Web 新建与上传不会安装依赖，插件依赖仍按下文安装到共享虚拟环境（`groot plugins`）。

插件通过 `/plugins/<插件名>` 访问（路由接受任意方法，实际允许的方法由插件的 `METHODS` 决定），
复用与其它接口一致的 API Key 验签、吊销检查、权限点与限流；请求去掉 `/plugins` 前缀后转发给
Python 进程。Python 进程只监听本机环回地址，不直接对外。

运行模型与访问边界：

- **一对一**：每个 Groot 实例启动时拉起自己的 Python 进程，退出时随之结束；实例之间不共享进程、令牌与端口。受监督模式下由工作进程负责拉起，监督进程不加载业务资源。
- **按需启用**：只有 `{GROOT_HOME}/plugins/` 下存在通过校验的插件时才启动 Python 进程；没有有效插件、或共享解释器 `.venv` 缺失时进程保持停用，`/web/health` 的 `checks.plugins` 与 `groot status` 显示停用原因，Groot 主服务与其它接口不受影响。
- **共享环境**：所有插件共用一个 `plugins/.venv`，运行在同一个 Python 进程中；插件不单独创建虚拟环境，插件目录中即使出现 `.venv` 也不参与解析，因此各插件的依赖版本必须互相兼容。
- **访问边界**：插件只能通过 Groot 的 `/plugins/<插件名>` 访问。Python 进程只绑定 `127.0.0.1` 上的临时端口，除 `GET /healthz` 外所有请求都要求携带每次启动随机生成、不落盘的内部令牌；外部主机无法连接，本机其他应用即使探测到端口也无法调用插件。

#### 安装运行环境与依赖

执行 `groot plugins init` 创建布局与共享虚拟环境，并在其中安装基础依赖（fastapi、uvicorn、python-multipart）。
基础依赖安装失败时命令只打印 pip 输出与手动安装命令，仍以成功结束；此时先补装基础依赖，再安装插件业务依赖，例如 my-plugin：

```bash
groot plugins init        # 创建布局与共享虚拟环境，安装基础依赖
groot plugins             # 进入已激活共享虚拟环境的 shell（工作目录为 plugins）
pip install -r requirements.txt
pip install -r my-plugin/requirements.txt
```

不进入交互式 shell 时，也可以直接用绝对路径调用共享环境的 pip：

```bash
"$GROOT_HOME/plugins/.venv/bin/pip" install -r "$GROOT_HOME/plugins/requirements.txt"
"$GROOT_HOME/plugins/.venv/bin/pip" install -r "$GROOT_HOME/plugins/my-plugin/requirements.txt"
```

`fastapi`、`uvicorn` 与 `python-multipart`（表单/文件上传所需）只在 `plugins/requirements.txt` 中声明一次；每个插件的 `requirements.txt`
只列业务依赖。缺少 `.venv` 时 Python 插件保持停用，停用原因提示运行 `groot plugins init`，Groot 主服务与其它接口不受影响。

#### 配置插件权限

`plugins/plugin.yaml` 是全局配置模板，默认全注释（等价于全部默认值）：

```yaml
# startup_timeout: 180s    # 插件进程启动超时
# request_timeout: 120s    # 插件请求处理超时
# stop_timeout: 30s        # 插件进程停止超时（优雅关闭等待时间）
# permission:
#   my-plugin: chat
```

**配置说明：**
- `startup_timeout`: 插件进程启动超时，默认 180 秒。如果插件启动时需要加载大模型等耗时操作，可以适当增大此值。
- `request_timeout`: 插件请求处理超时，默认 120 秒。适用于耗时较长的推理请求。
- `stop_timeout`: 插件进程优雅停止的等待上限，默认 30 秒。超时后插件进程会被强制杀死。如果插件关闭时需要清理大量资源（如卸载大模型、关闭连接池），可以适当增大此值。

取消 `permission` 两行注释即把 `my-plugin` 归入 `chat` 权限点；未列出的插件使用 `all`。改动在重启后生效。
`/web/health` 的 `checks.plugins` 报告插件整体状态（没有插件时为 `healthy`）。

#### 配置插件日志

`plugins/plugin.yaml` 的 `logging` 段控制插件日志级别：

```yaml
# logging:
#   level: info          # 所有插件默认日志级别：debug/info/warn/error
#   plugins:             # 单插件覆盖，键为插件目录名
#     my-plugin: debug
```

- `logging.level`：所有插件的默认级别，取值为 `debug`、`info`、`warn`、`error`（`warning` 为 `warn` 的别名）。未配置时跟随 `~/.groot/bootstrap.yaml` 的 `logging.level`；两者都为空时使用 `info`。
- `logging.plugins`：按插件覆盖级别，键是 `{GROOT_HOME}/plugins/` 下的插件目录名；未列出的插件使用默认级别。
- 级别在插件进程启动时读取：低于生效级别的日志在插件进程内直接丢弃，不写入宿主日志。修改后重启生效。

插件代码使用 SDK 的 `get_logger` 记录日志，不要配置根 logger 或调用 `logging.basicConfig`。下面是一个完整可运行的 `handle`：

```python
from fastapi import File, UploadFile

from groot_plugin_sdk import get_logger

log = get_logger(__name__)  # 模块级创建一次，日志自动归属本插件


async def handle(file: UploadFile = File(...)) -> dict:
    content = await file.read()
    log.info("收到文件", extra={"file_name": file.filename, "size": len(content)})
    try:
        text = content.decode("utf-8")
    except UnicodeDecodeError:
        log.exception("文件不是 UTF-8 文本")  # 自动附带当前异常堆栈
        raise
    lines = text.count("\n") + 1 if text else 0
    log.debug("解码完成", extra={"lines": lines})
    return {"file_name": file.filename, "bytes": len(content), "lines": lines}
```

`extra` 中的字段随日志一起转发；`log.exception` 把当前异常堆栈追加到消息。插件日志写入宿主日志文件，可用 `groot tail` 查看，日志条目带有 `plugin`（插件名）、`plugin_logger`（插件内 logger 名，如 `app.main`）、`plugin_fields`（`extra` 字段）与 `plugin_pid`。Web 会话日志面板按 `session_id` 过滤，插件日志不属于任何会话，因此不会显示在该面板中。

---

### 7.9 GET /chat/status/{sid} - 查询对话状态

需要携带具有 `status` 权限的 API Key，并使用请求头 `user` 声明当前用户（缺失或非法返回 `400 invalid_request`，API Key 未绑定租户返回 `403 tenant_not_bound`）。

查询指定会话中最近一次对话的运行状态。

**请求参数：**

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `sid` | string | 是 | 会话 ID（路径参数） |

**有对话运行中的响应：**
```json
{
  "status": "success",
  "session_id": "20260419103000523_a1b2",
  "chat": {
    "chat_id": "20260419103000523_k3f9",
    "round": 4,
    "status": "running",
    "progress": {
      "current_step": 2,
      "steps_completed": 1,
      "percentage": 50,
      "delegated_agents": [
        {"name": "db-agent", "status": "running"}
      ]
    },
    "started_at": "2026-04-19T10:30:00Z",
    "elapsed_time": "15s"
  }
}
```

> `progress.delegated_agents` 列出当前正在运行的被委派 Agent（任意委派层级），没有委派在运行时省略。
> `chat.status` 在对话执行期间为 `running`；收到中止请求（`POST /chat/{sid}/{cid}/stop`）后、执行链路收尾完成之前为 `cancelled`。收尾完成后本接口回到 `idle`，`last_message.status` 为 `cancelled`。

**无运行中对话的响应（会话存在）：**
```json
{
  "status": "idle",
  "session_id": "20260419103000523_a1b2",
  "round_count": 3,
  "last_message": {
    "round": 3,
    "chat_id": "20260419102000123_m4x8",
    "status": "completed"
  },
  "chat": null
}
```

会话不存在时同样返回 `200`，`status` 为 `idle`、`round_count` 为 `0`、`chat` 为 `null`（不返回 404）。会话不属于当前（租户，用户）时与不存在完全一致：即使该会话正有对话运行，也返回 `idle`、`round_count` 为 `0`。

---

### 7.10 GET /chat/{sid}/{cid} - 查询对话详情

需要携带具有 `detail` 权限的 API Key，并使用请求头 `user` 声明当前用户（缺失或非法返回 `400 invalid_request`，API Key 未绑定租户返回 `403 tenant_not_bound`）。

查询指定会话中某次对话的完整详情，包括指令、结果、执行步骤记录。省略 `cid`（即 `GET /chat/{sid}`）时返回该会话最近一次已完成的顶层对话详情（执行者可以是任何 Agent，不含被委派执行的记录）；数据按开始时间排序，在 SQL 中限一条。指定 `cid` 时按 `chat_id` 读取任意一条记录，包括被委派执行的记录。

只能查询当前（租户，用户）自己的会话：会话不存在或归属不符返回 `404 session_not_found`；`cid` 不属于该 `sid` 返回 `404 task_not_found`。

**请求参数：**

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `sid` | string | 是 | 会话 ID（路径参数） |
| `cid` | string | 否 | 对话 ID（路径参数），省略时返回最近一次对话 |

**响应示例：**
```json
{
  "status": "success",
  "session_id": "20260419103000523_a1b2",
  "chat": {
    "chat_id": "20260419103000523_k3f9",
    "round": 1,
    "instruction": "用户指令内容",
    "result": "执行结果...",
    "status": "completed",
    "started_at": "2026-04-19T10:30:00Z",
    "ended_at": "2026-04-19T10:30:45Z",
    "duration": 45,
    "steps": [
      {
        "step_id": "20260419-103000000-a1b2c3",
        "type": "skill",
        "name": "pdf_analyzer",
        "start_time": "2026-04-19T10:30:00Z",
        "end_time": "2026-04-19T10:30:30Z",
        "status": "success"
      }
    ]
  }
}
```

记录中与委派有关的字段：

| 字段 | 说明 |
|------|------|
| `chat.agent_name` | 执行者的 Agent 名；顶层记录由 `groot` 执行时为空字符串，响应中省略 |
| `chat.parent_chat_id` | 直接发起方的 `chat_id`；顶层记录为空字符串，响应中省略 |
| `chat.root_chat_id` | 所属顶层执行的 `chat_id`；顶层记录等于自身的 `chat_id` |
| `chat.model` | 该次执行实际使用的模型名 |
| `chat.prompt_tokens` / `completion_tokens` / `total_tokens` | 该次执行自身的 token 用量，不含它发起的委派 |
| `chat.steps[].status` | 步骤状态；被拦下或失败的委派对应的 `call_agent` 步骤为 `failed`，`steps[].error.code` 为 `delegation_*` 错误码（见 [5.3.2](#532-执行者与委派)） |

#### GET /chat/{sid}/{cid}/executions - 查询委派树

返回一次请求的整棵委派树：顶层执行与它之下各层被委派执行的全部记录，以及整棵树的 token 合计。权限点 `detail`，请求头 `user` 与会话归属校验同 `GET /chat/{sid}/{cid}`。本接口只提供数据，Web 界面不使用它。

`cid` 必须是顶层记录的 `chat_id`：`cid` 不存在、不属于该 `sid`，或是一条被委派执行的记录时，返回 `404 task_not_found`。

**响应示例：**
```json
{
  "status": "success",
  "session_id": "20260419103000523_a1b2",
  "executions": [
    {
      "chat_id": "20260419103000523_k3f9",
      "round": 1,
      "root_chat_id": "20260419103000523_k3f9",
      "instruction": "规划周末去北京的行程",
      "result": "行程建议如下……",
      "status": "completed",
      "model": "qwen-max",
      "prompt_tokens": 620,
      "completion_tokens": 88,
      "total_tokens": 708,
      "steps": [
        { "step_id": "call_d1", "type": "tool", "name": "call_agent", "status": "completed" }
      ]
    },
    {
      "chat_id": "20260419103002118_p7q2",
      "round": 1,
      "agent_name": "weather",
      "parent_chat_id": "20260419103000523_k3f9",
      "root_chat_id": "20260419103000523_k3f9",
      "instruction": "查询北京周末的天气",
      "result": "北京周末晴，18 到 27 度。",
      "status": "completed",
      "model": "kimi-k2.5",
      "prompt_tokens": 210,
      "completion_tokens": 34,
      "total_tokens": 244,
      "steps": []
    }
  ],
  "usage": { "prompt_tokens": 830, "completion_tokens": 122, "total_tokens": 952 }
}
```

| 字段 | 说明 |
|------|------|
| `executions` | `root_chat_id` 等于 `cid` 的全部记录，按开始时间升序、同一时刻按 `chat_id` 升序；每个元素的字段与 `GET /chat/{sid}/{cid}` 的 `chat` 相同（示例省略了部分字段） |
| `executions[].parent_chat_id` | 直接发起方的 `chat_id`，据此还原委派层级 |
| `usage` | 整棵树的 token 合计，在 SQL 中求和 |

`root_chat_id` 为空的既有记录（该列建立之前写入）作为只含自身的一棵树返回：`executions` 只有这一条记录，`usage` 取它自己的 token 用量。

---

### 7.11 POST /chat/{sid}/{cid}/stop - 中止对话

中止会话 `sid` 中正在执行的对话 `cid`。权限点 `chat`。只能中止当前（租户，用户）自己的会话：会话不存在或归属不符返回 `404 session_not_found`，响应体与 `GET /sess/{sid}` 的 404 完全相同。要求请求头 `user`，缺失或非法返回 `400 invalid_request`，API Key 未绑定租户返回 `403 tenant_not_bound`；Web 登录的管理员可中止任意会话的对话。

**请求参数：**

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `sid` | string | 是 | 会话 ID（路径参数），为空返回 `400 invalid_request` |
| `cid` | string | 是 | 对话 ID（路径参数），为空返回 `400 invalid_request` |

**请求示例：**

```bash
curl -X POST http://localhost:8080/chat/20260419103000523_a1b2/20260419103000523_k3f9/stop \
  -H "Authorization: Bearer 在Web界面创建的APIKey" \
  -H "user: alice"
```

**响应：**

对话正在本节点执行，已下发取消 → `200`：
```json
{
  "status": "success",
  "session_id": "20260419103000523_a1b2",
  "chat_id": "20260419103000523_k3f9",
  "message": "对话已请求中止"
}
```

本节点没有该对话，且集群中存在其他存活节点，取消指令已通过集群消息广播到所有节点 → `202`：
```json
{
  "status": "accepted",
  "session_id": "20260419103000523_a1b2",
  "chat_id": "20260419103000523_k3f9",
  "message": "中止请求已广播到集群"
}
```

本地未在执行，且集群中没有其他存活节点或广播失败 → `409`：
```json
{
  "error": {
    "message": "该对话未在执行",
    "type": "invalid_request_error",
    "param": null,
    "code": "chat_still_running"
  }
}
```

已经结束的对话、`cid` 与当前活跃对话不匹配，在集群中没有其他存活节点时都返回 `409 chat_still_running`。"存活"以成员心跳为准：心跳距今 7 秒内的其他成员视为存活。

**说明：**

- 中止是异步的。接口返回 `200` 时执行链路正在收尾，返回 `202` 时取消指令正在集群中传播。调用方通过 `POST /chat/completions` 的 SSE 流结束、或 `GET /chat/status/{sid}` 回到 `idle` 确认中止完成。
- 被中止的对话 SSE 流正常收尾（以 `[DONE]` 结束），对话记录以 `status` 为 `cancelled` 落库，之后仍可通过 `GET /chat/{sid}/{cid}` 查看；普通 `/sess/{sid}` 只包含成功的顶层问答，因此不会显示失败的内部委派。
- `202` 表示广播已发出，不保证远端命中：若对话此时已经结束，或 `cid` 与各节点的活跃对话都不匹配，所有节点均为空操作。
- 多实例集群下取消指令随心跳轮询传递（周期 3 秒），远端节点收到后在下一个检查点退出。

---

### 7.12 GET /sess/{sid} - 查询会话详情

需要携带具有 `session` 权限的 API Key，并使用请求头 `user` 声明当前用户（缺失或非法返回 `400 invalid_request`，API Key 未绑定租户返回 `403 tenant_not_bound`）。

查询会话详情，包括所有轮次的已完成顶层对话，执行者可以是任何 Agent；被委派执行的记录与失败、取消的轮次不进入普通历史。只能查询当前（租户，用户）自己的会话，会话不存在或归属不符均返回 `404 session_not_found`。

**请求参数：**

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `sid` | string | 是 | 会话 ID（路径参数） |

**响应示例：**
```json
{
  "status": "success",
  "session_id": "20260419103000523_a1b2",
  "session": {
    "session_id": "20260419103000523_a1b2",
    "title": "帮我分析这个数据文件",
    "created_at": "2026-04-19T10:00:00Z",
    "round_count": 2,
    "last_active_at": "2026-04-19T10:05:30Z"
  },
  "history": {
    "session_id": "20260419103000523_a1b2",
    "created_at": "2026-04-19T10:00:00Z",
    "messages": [
      {
        "round": 1,
        "chat_id": "20260419100000123_c8d2",
        "timestamp": "2026-04-19T10:00:00Z",
        "instruction": "帮我分析这个数据文件",
        "result": "好的，分析结果如下...",
        "status": "completed",
        "duration": 45,
        "duration_ms": 45300,
        "model": "qwen3-max",
        "prompt_tokens": 3588,
        "completion_tokens": 244,
        "total_tokens": 3832,
        "steps_count": 3
      },
      {
        "round": 2,
        "chat_id": "20260419100500456_w5n1",
        "timestamp": "2026-04-19T10:05:00Z",
        "instruction": "生成图表",
        "result": "图表已生成...",
        "status": "completed",
        "duration": 30,
        "duration_ms": 30100,
        "model": "deepseek-v3",
        "prompt_tokens": 4102,
        "completion_tokens": 356,
        "total_tokens": 4458,
        "steps_count": 2
      }
    ]
  }
}
```

| 字段 | 说明 |
|------|------|
| `session.title` | 会话标题（创建时取首轮指令前 100 个字符，可通过 `PATCH /sess/{sid}` 修改） |
| `messages[].status` | 该轮对话状态：`completed` / `failed` / `cancelled` |
| `messages[].duration` | 该轮耗时（秒） |
| `messages[].duration_ms` | 该轮耗时（毫秒） |
| `messages[].prompt_tokens` | 该轮输入 token 数 |
| `messages[].completion_tokens` | 该轮输出 token 数 |
| `messages[].total_tokens` | 该轮 token 合计 |
| `messages[].steps_count` | 该轮执行步骤数 |
| `messages[].agent_name` | 该轮执行者的 Agent 名；由 `groot` 执行时省略 |
| `messages[].parent_chat_id` | 普通历史只返回顶层对话，恒为空字符串 |
| `messages[].model` | 该轮实际使用的顶层模型名（模型配置名称）；无模型信息的旧记录为空字符串 |

---

### 7.13 PATCH /sess/{sid} - 重命名会话

修改会话标题。权限点 `session`。只能重命名当前（租户，用户）自己的会话：会话不存在或归属不符返回 `404 session_not_found`，响应体与 `GET /sess/{sid}` 的 404 完全相同。要求请求头 `user`，缺失或非法返回 `400 invalid_request`，API Key 未绑定租户返回 `403 tenant_not_bound`。Web 登录的管理员可重命名任意会话，包括归属为空的旧会话。

**标题规则：**

- 每个会话都有标题。会话创建时，标题取首轮对话的用户指令去首尾空白后的前 100 个字符（按 Unicode 字符计数，不加省略号）。
- 重命名时，`title` 去首尾空白后长度须在 1 到 100 个字符之间，不限制字符集。
- 标题是会话的元数据：重命名只修改标题，不改变会话排序与最后活跃时间。
- `GET /sess/{sid}` 的 `session.title`、`GET /sess/history` 的 `sessions[].title`、`GET /sess/search` 的 `results[].title` 返回的都是会话当前标题，重命名后立即生效。

**请求参数：**

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `sid` | string | 是 | 会话 ID（路径参数），为空返回 `400 invalid_request` |

**请求 Header：**

| Header | 必填 | 说明 |
|--------|------|------|
| `Authorization` | 是 | `Bearer <含 session 权限的 API Key>` |
| `user` | 是 | 用户标识，只能操作（API Key 所属租户，该用户）的会话；Web 登录 Cookie 凭证免此头 |
| `Content-Type` | 是 | `application/json` |

**请求体：**

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `title` | string | 是 | 会话标题，去首尾空白后 1 到 100 个字符 |

**请求示例：**

```bash
curl -X PATCH http://localhost:8080/sess/20260419103000523_a1b2 \
  -H "Authorization: Bearer 在Web界面创建的APIKey" \
  -H "user: alice" \
  -H "Content-Type: application/json" \
  -d '{"title": "销售数据分析"}'
```

**响应：**

重命名成功 → `200`，`title` 为去首尾空白后实际保存的标题：
```json
{
  "status": "success",
  "session_id": "20260419103000523_a1b2",
  "title": "销售数据分析"
}
```

请求体不是合法 JSON，或 `title` 类型不是字符串 → `400`：
```json
{
  "error": {
    "message": "请求参数错误",
    "type": "invalid_request_error",
    "param": null,
    "code": "invalid_request"
  }
}
```

`title` 为空、纯空白或超过 100 个字符 → `400`：
```json
{
  "error": {
    "message": "标题不能为空，且长度不能超过 100 个字符",
    "type": "invalid_request_error",
    "param": "title",
    "code": "invalid_request"
  }
}
```

API Key 未绑定租户 → `403`：
```json
{
  "error": {
    "message": "API Key 未绑定租户",
    "type": "permission_error",
    "param": null,
    "code": "tenant_not_bound"
  }
}
```

会话不存在或归属不符 → `404`：
```json
{
  "error": {
    "message": "会话不存在",
    "type": "invalid_request_error",
    "param": null,
    "code": "session_not_found"
  }
}
```

写库失败 → `500`，错误码 `internal_error`，消息"重命名失败"。

---

### 7.14 GET /sess/history - 查询会话列表

需要携带具有 `history` 权限的 API Key。

查询当前（租户，用户）的会话列表，支持分页，`total` 同样按归属统计。参数通过 URL Query String 传递。要求请求头 `user`，缺失或非法返回 `400 invalid_request`，API Key 未绑定租户返回 `403 tenant_not_bound`。Web 登录的管理员看到全部会话。

**请求示例：**

```http
GET /sess/history?limit=10&offset=0
Authorization: Bearer 在Web界面创建的APIKey
user: alice
```

**Query 参数：**

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `limit` | int | 否 | 返回数量，默认 20，最大 100 |
| `offset` | int | 否 | 分页偏移，默认 0 |

**响应示例：**
```json
{
  "status": "success",
  "total": 50,
  "limit": 10,
  "offset": 0,
  "sessions": [
    {
      "session_id": "20260419103000523_a1b2",
      "created_at": "2026-04-19T10:00:00Z",
      "round_count": 4,
      "last_active_at": "2026-04-19T10:30:00Z",
      "title": "帮我分析这个数据文件"
    }
  ]
}
```

> `title` 为会话标题（创建时取首轮指令前 100 个字符，可通过 `PATCH /sess/{sid}` 修改），供列表展示。

---

### 7.15 GET /sess/search - 搜索历史对话

需要携带具有 `session` 权限的 API Key。`q` 为空时直接返回空结果，此时不校验 `user`；`q` 非空时要求请求头 `user`。

按关键词在当前（租户，用户）历史对话（已完成的顶层轮次，执行者可以是任何 Agent，不含被委派执行的记录）的指令与执行结果中模糊搜索，返回轮次级结果，按轮次开始时间倒序。Web 登录的管理员搜索全部会话。

**请求示例：**

```http
GET /sess/search?q=销售报表&limit=20
Authorization: Bearer 在Web界面创建的APIKey
user: alice
```

**Query 参数：**

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `q` | string | 是 | 搜索关键词，匹配轮次的指令（instruction）与结果（result） |
| `limit` | int | 否 | 返回数量，默认 20，最大 50 |

**请求 Header：**

| Header | 必填 | 说明 |
|--------|------|------|
| `user` | 是 | 用户标识（与 `/chat/completions` 请求体的 `user` 对应），只搜索（API Key 所属租户，该用户）的会话；缺失或非法返回 `400 invalid_request`，API Key 未绑定租户返回 `403 tenant_not_bound`。Web 登录 Cookie 凭证免此头 |

**响应示例：**

```json
{
  "status": "success",
  "results": [
    {
      "session_id": "20260419103000523_a1b2",
      "chat_id": "20260419103000523_k3f9",
      "round": 2,
      "title": "帮我分析这个数据文件",
      "snippet": "…销售报表已生成完毕…",
      "matched_field": "result",
      "timestamp": 1776561000000
    }
  ]
}
```

| 字段 | 说明 |
|------|------|
| `title` | 会话标题（创建时取首轮指令前 100 个字符，可通过 `PATCH /sess/{sid}` 修改） |
| `snippet` | 命中位置的上下文摘要（关键词前后各截取若干字符） |
| `matched_field` | 命中字段：`instruction`（用户指令）/ `result`（执行结果） |
| `timestamp` | 该轮开始时间（毫秒时间戳） |

> `q` 为空（或全空白）时直接返回空结果，不视为错误。
> Web 界面侧边栏的搜索入口（快捷键 `Ctrl`/`⌘` + `K`）即调用此接口，点击结果跳转到对应会话并定位轮次。

---

### 7.16 DELETE /sess/{sid} - 删除会话

删除会话及其全部对话记录。权限点 `delete`。只能删除当前（租户，用户）自己的会话：会话不存在或归属不符返回 `404 session_not_found`，响应体与 `GET /sess/{sid}` 的 404 完全相同。要求请求头 `user`，缺失或非法返回 `400 invalid_request`，API Key 未绑定租户返回 `403 tenant_not_bound`。Web 登录的管理员可删除任意会话，包括归属为空的旧会话。

**请求参数：**

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `sid` | string | 是 | 会话 ID（路径参数），为空返回 `400 invalid_request` |

**请求示例：**

```bash
curl -X DELETE http://localhost:8080/sess/20260419103000523_a1b2 \
  -H "Authorization: Bearer 在Web界面创建的APIKey" \
  -H "user: alice"
```

**响应：**

删除成功 → `200`：
```json
{
  "status": "success",
  "session_id": "20260419103000523_a1b2"
}
```

对话仍在执行 → `409`，不删除任何数据：
```json
{
  "error": {
    "message": "对话仍在执行，请稍后重试",
    "type": "invalid_request_error",
    "param": null,
    "code": "chat_still_running"
  }
}
```

删除写库失败 → `500`，错误码 `internal_error`，消息"删除会话失败"。

**处理流程：**

1. 会话正在本节点执行对话：先中止该对话，最多等待 10 秒让执行链路收尾；超时返回 `409 chat_still_running`。
2. 本节点没有活跃对话：集群中存在其他存活节点时广播取消该会话任意活跃对话的指令并等待 5 秒，否则跳过本步。
3. 占住该会话再删库：等待期间若有并发的 `POST /chat/completions` 续聊抢先注册，返回 `409 chat_still_running`，不删除任何数据；占位期间到达的 `POST /chat/completions` 续聊收到 `409 chat_limit_exceeded`。
4. 在一个事务内删除 `memory_sessions` 与 `memory_chats` 中该会话的全部记录。

删除是终态：删除后对该 `sid` 的所有读取接口按"不存在"响应（`GET /sess/{sid}`、`GET /chat/{sid}` 返回 `404 session_not_found`，`GET /chat/status/{sid}` 返回 `idle`），携带该 `sid` 的 `POST /chat/completions` 续聊开启新会话。

**已知边角：**

- 多实例集群下，远端节点收尾晚于 5 秒固定等待时，同样是该轮记录被拒绝写入并记日志，不产生残留。
- 删除接口在等待结束到占位之间若有新的 `POST /chat/completions` 续聊抢先注册并返回 `409 chat_still_running`，之后该节点会在下一轮消息轮询（3 秒内）消费到自己刚广播的 `chat.cancel`（chat_id 为空，匹配任意对话），把这条新对话取消。这是删除意图的自然延伸，不是数据丢失。

---

### 7.17 GET /web/health - 健康检查

不需要认证和权限，可直接访问（`groot status` 也使用该端点）。

查询服务健康状态，检查各组件运行情况。

**检查项说明：**

| 检查项 | 说明 | 检查内容 |
|-------|------|---------|
| `llm` | LLM 服务 | 实际调用 API 检查连接状态；尚未创建任何模型时状态为 `unconfigured` |
| `mcp_servers` | MCP 工具 | 默认 Agent `groot` 的各 MCP 服务状态和工具数量。条目可含 `error`（工具发现失败时）与 `missing_tools`（配置了但 Server 未报告的工具名，仅在非空时出现） |
| `skills` | Skills | 默认 Agent `groot` 的 Skills 数量 |
| `memory` | 会话存储 | 当前会话数量 |
| `environment` | 运行环境 | 工作目录、数据库类型（sqlite/mysql/postgres）、日志目录、进程 PID、进程模式（`supervised`：由监督进程看护，支持重启） |

**响应示例（健康）：**
```json
{
  "status": "healthy",
  "version": "1.0.0",
  "uptime": "2h30m",
  "checks": {
    "llm": {"status": "healthy", "info": {"model": "gpt-4o"}},
    "mcp_servers": {"status": "healthy", "info": [{"name": "file_operations", "type": "stdio", "description": "文件操作", "tools_count": 7, "isActive": true}, {"name": "web_search", "type": "streamable_http", "description": "网络搜索服务", "tools_count": 0, "isActive": true, "error": "connection refused"}, {"name": "database_tool", "type": "stdio", "description": "数据库查询工具", "tools_count": 2, "isActive": true, "missing_tools": ["list_table"]}]},
    "skills": {"status": "healthy", "info": {"count": 4}},
    "memory": {"status": "healthy", "info": {"sessions": 10}},
    "environment": {"status": "healthy", "info": {"home_dir": "/home/user/.groot", "database": "sqlite", "log_dir": "/home/user/.groot/logs", "pid": "12345", "process_mode": "supervised"}}
  },
  "metrics": {
    "chats_running": 2
  }
}
```

**响应示例（LLM 异常）：**
```json
{
  "status": "healthy",
  "version": "1.0.0",
  "uptime": "2h30m",
  "checks": {
    "llm": {"status": "unhealthy", "info": {"model": "gpt-4o", "error": "connection failed: timeout"}},
    "mcp_servers": {"status": "healthy", "info": [...]},
    "skills": {"status": "healthy", "info": {"count": 4}},
    "memory": {"status": "healthy", "info": {"sessions": 10}},
    "environment": {"status": "healthy", "info": {"home_dir": "/home/user/.groot", "database": "sqlite", "log_dir": "/home/user/.groot/logs", "pid": "12345", "process_mode": "supervised"}}
  },
  "metrics": {
    "chats_running": 0
  }
}
```

---

## 八、客户端代码示例

Groot 的接口与 OpenAI Chat Completions 一致，接入时只需替换 `base_url` 与 `api_key`，扩展字段 `session_id`、`agent_name`、`user` 通过请求体附加。完整的客户端代码见 [`examples/`](examples/) 目录。

### 8.1 Python

使用 OpenAI 官方 Python SDK（`pip install openai`）：

```python
from openai import OpenAI

client = OpenAI(base_url="http://localhost:8080", api_key="在Web界面创建的APIKey")

# 新会话：user 标识当前业务用户，session_id 由服务端生成
resp = client.chat.completions.create(
    model="qwen-max",
    messages=[{"role": "user", "content": "分析这份财报"}],
    extra_body={"user": "alice"},
)
# 扩展字段先取响应对象的 session_id 属性，取不到再从额外字段容器 model_extra 取
session_id = getattr(resp, "session_id", None) or (getattr(resp, "model_extra", None) or {}).get("session_id")
print(resp.choices[0].message.content)
print(f"会话ID: {session_id}")

# 继续会话：把 session_id 放在请求体里
resp2 = client.chat.completions.create(
    model="qwen-max",
    messages=[{"role": "user", "content": "生成摘要"}],
    extra_body={"session_id": session_id, "user": "alice"},
)

# 流式 + 指定执行者 Agent
stream = client.chat.completions.create(
    model="qwen-max",
    messages=[{"role": "user", "content": "生成摘要"}],
    stream=True,
    extra_body={"session_id": session_id, "user": "alice", "agent_name": "analyst"},
)
for chunk in stream:
    if not chunk.choices:
        continue
    delta = chunk.choices[0].delta
    # 只拼接最终回答：排除工具结果与被委派 Agent 的输出（见 7.3「使用标准 OpenAI 客户端拼接正文」）
    chat_id = getattr(delta, "chat_id", None) or (delta.model_extra or {}).get("chat_id")
    if delta.role == "tool" or chat_id:
        continue
    if delta.content:
        print(delta.content, end="")

# 模型列表
for m in client.models.list().data:
    print(m.id)
```

### 8.2 Java

使用 OpenAI 官方 Java SDK（`com.openai:openai-java`）：

```java
import com.openai.client.OpenAIClient;
import com.openai.client.okhttp.OpenAIOkHttpClient;
import com.openai.core.JsonValue;
import com.openai.models.chat.completions.ChatCompletion;
import com.openai.models.chat.completions.ChatCompletionCreateParams;

// OpenAIClient 是接口，实例由 OpenAIOkHttpClient.builder() 构造
OpenAIClient client = OpenAIOkHttpClient.builder()
        .baseUrl("http://localhost:8080")
        .apiKey("在Web界面创建的APIKey")
        .build();

// 新会话
ChatCompletion resp = client.chat().completions().create(
        ChatCompletionCreateParams.builder()
                .model("qwen-max")
                .addUserMessage("分析这份财报")
                .putAdditionalBodyProperty("user", JsonValue.from("alice"))
                .build());
System.out.println(resp.choices().get(0).message().content().orElse(""));

// session_id 在响应体的额外字段容器中，SDK 不提供专用访问器
JsonValue raw = resp._additionalProperties().get("session_id");
String sessionId = raw == null ? null : raw.convert(String.class);

// 继续会话
ChatCompletion resp2 = client.chat().completions().create(
        ChatCompletionCreateParams.builder()
                .model("qwen-max")
                .addUserMessage("生成摘要")
                .putAdditionalBodyProperty("session_id", JsonValue.from(sessionId))
                .putAdditionalBodyProperty("user", JsonValue.from("alice"))
                .build());
```

> `session_id` 与 `agent_name` 是 OpenAI 标准之外的扩展字段，具体获取方式见 [7.3](#73-post-chatcompletions---执行对话核心接口)。
>
> 完整代码见 [examples/python/](examples/python/) 与 [examples/java/](examples/java/)。

---

## 九、使用场景

### 9.1 多轮文档分析

```python
from openai import OpenAI

client = OpenAI(base_url="http://localhost:8080", api_key="在Web界面创建的APIKey")

# 第1轮：上传文档（file 内容片段，文本类文件）并分析
resp1 = client.chat.completions.create(
    model="qwen-max",
    messages=[{
        "role": "user",
        "content": [
            {"type": "text", "text": "分析这份财报，提取营收、利润等关键指标"},
            {"type": "file", "file": {"filename": "report.csv",
                                      "file_data": "data:text/csv;base64,...."}},
        ],
    }],
    extra_body={"user": "alice"},
)
sid = getattr(resp1, "session_id", None) or (getattr(resp1, "model_extra", None) or {}).get("session_id")

# 第2轮：追问细节
resp2 = client.chat.completions.create(
    model="qwen-max",
    messages=[{"role": "user", "content": "重点分析利润增长的主要原因"}],
    extra_body={"session_id": sid, "user": "alice"},
)

# 第3轮：生成报告
resp3 = client.chat.completions.create(
    model="qwen-max",
    messages=[{"role": "user", "content": "生成一份分析报告摘要"}],
    extra_body={"session_id": sid, "user": "alice"},
)
```

### 9.2 渐进式代码开发

```python
from openai import OpenAI

client = OpenAI(base_url="http://localhost:8080", api_key="在Web界面创建的APIKey")

# system 消息作为本次请求的系统提示
resp1 = client.chat.completions.create(
    model="qwen-max",
    messages=[
        {"role": "system", "content": "你是资深 Python 开发者"},
        {"role": "user", "content": "写一个 Python 数据处理工具类，包含 CSV 读取功能"},
    ],
    extra_body={"user": "alice"},
)
sid = getattr(resp1, "session_id", None) or (getattr(resp1, "model_extra", None) or {}).get("session_id")

for prompt in ["添加数据清洗功能", "写单元测试代码"]:
    client.chat.completions.create(
        model="qwen-max",
        messages=[{"role": "user", "content": prompt}],
        extra_body={"session_id": sid, "user": "alice"},
    )
```

## 十、常见问题

### Q1: 启动时报错 "配置文件不存在，请先运行 'groot init' 初始化"

**原因：** 未初始化工作目录。

**解决：**
```bash
groot init
```

---

### Q2: 模型调用报错 API Key 无效或环境变量未生效

**原因：** Web UI 模型配置中 api_key 填写了环境变量引用（如 `${OPENAI_API_KEY}`），但服务进程的环境变量未设置。

**解决：**
```bash
export OPENAI_API_KEY="your-api-key"
```
设置后重启服务（环境变量需在服务进程中生效），或在 Web UI 的模型配置中直接填写 api_key（不使用环境变量引用）。可在 设置 → 模型 → 编辑 中使用「测试连接」验证。

---

### Q3: 多轮对话时 Agent 没记住之前的内容

**原因：** `session_id` 传错、会话不存在，或请求 `user` 与会话创建时不一致（归属不符按新会话处理）。

**解决：**
1. 从上一轮响应的 `session_id` 取值：非流式读响应体顶层 `session_id`，流式读任一 chunk 顶层的 `session_id`（走官方 SDK 时优先取响应对象的 `session_id` 属性，取不到再从 `model_extra`（Python）/ `_additionalProperties()`（Java）取，见 [7.3](#73-post-chatcompletions---执行对话核心接口)）
2. 续聊时把该值放进请求体 `session_id`，并保持 `user` 与会话创建时一致、使用同一租户的 API Key

---

### Q4: 请求返回 429 或同一会话并发调用报错

**原因：**
- `429 rate_limit_exceeded`：请求频率超过配置的 QPS 或并发限制（启用限流时）。按 API Key 名称维度统计：`POST /chat/completions` 计入并发与 QPS，其余接口只计 QPS；全局 QPS 与全局并发也参与判定
- `409 chat_limit_exceeded`：同一会话只能有一个活跃对话，防止执行冲突；`DELETE /sess/{sid}` 删库前的短暂占位期间也返回此码

**解决：**
- 降低请求频率，等待当前请求完成后再发起下一条
- 可在 Web 设置面板「配置」分区调整默认 QPS 与默认并发（对应 `rate_limit.default_qps` 和 `rate_limit.default_concurrency`），保存即生效

---

### Q5: 附件上传失败

**原因：** 内容片段类型不允许或大小超限。

**解决：**
- 检查 Web 设置面板「配置 → 附件」中的单文件上限、单次合计上限、单次数量上限与允许的扩展名（`max_size`、`max_total_size`、`max_count`、`allowed_types`）
- 对话接口的附件以 `messages[].content` 的内容片段表达：图片用 `image_url`（`data:<mime>;base64,...`），音频用 `input_audio`，文本类文件用 `file`；`file` 只接受文本类 MIME，其它类型返回 `400 unsupported_file_type`
- 错误体中的 `code` 只取公开码：`file_too_large`（单文件或合计体积超限，HTTP 状态码 413）或 `invalid_request` / `unsupported_type`（400），具体原因看 `message`

---

### Q6: 认证失败 401 Unauthorized

**原因：** API Key 缺失、格式不对、已过期、已删除，或签名密钥被重新生成。

**解决（按顺序排查）：**
1. 确认请求头是 `Authorization: Bearer <API Key>`：scheme 为 `Bearer`（大小写不敏感），token 与 `Bearer` 之间有一个空格，且没有把 Key 放进其它自定义请求头（服务端只读 `Authorization`）
2. 登录 Web 界面，在 设置 → API Keys 中确认 Key 存在且未过期；Key 被删除或过期后立即失效，需重新创建
3. 确认目标实例与签发 Key 的实例共享同一数据库：JWT 签名密钥随数据库共享，签名密钥被「重新生成」后所有已签发的 Key 立即失效（重启各节点后生效）
4. 若目标接口返回的是 `403` 而非 `401`，说明 Key 有效但缺权限点（`insufficient_permissions`）或未绑定租户（`tenant_not_bound`）；若返回 `400 invalid_request`，通常是会话类接口缺少或非法的 `user`（请求头 `user`，`POST /chat/completions` 为请求体 `user`），与凭证无关

---

### Q7: 会话数据如何清理

**说明：** 会话数据长期保留在数据库中，不做内置定时清理。

- 单个会话通过 `DELETE /sess/{sid}`（权限点 `delete`）删除，会话及其全部对话记录一并删除，见 [7.16](#716-delete-sesssid---删除会话)
- 运维侧如需按时间批量清理，可直接对数据库执行 SQL（`memory_chats` 配有 `idx_started_at` 索引，`memory_sessions` 配有 `idx_updated_at` 索引）
- SQLite 模式下数据库文件为 `{GROOT_HOME}/groot.db`

---

### Q12: 配置修改后需要重启吗

**需要重启的配置：**
- `bootstrap.yaml` 的全部配置项：Agent 元信息、Server、Logging、数据库连接、Schedule 的 `max_concurrent_tasks`、Rate Limit 的 `cleanup_interval`
- JWT 签名密钥（数据库配置表，启动时读取一次）
- MCP 配置文件（`agents/<name>/mcp/*.json`）
- Agent 目录的新增、删除、改名（`agents/<name>/`）
- Agent 定义（`agents/<name>/agent.md` 的内容）：启动时加载

**如何重启：** 登录 Web 界面，进入 **设置 → 集群管理**，点击目标实例卡片右侧的重启按钮并确认。重启本机时页面会等待实例恢复后跳转登录页。也可以在服务器上向监督进程发送 SIGTERM 后重新执行 `groot`。

**不需要重启的配置：**
- 模型配置：通过 Web UI（设置 → 模型）管理，存储在数据库中，增删改立即生效
- 业务配置（记忆、推理循环、委派、附件、限流）：在 Web 设置面板「配置」分区调整，保存即生效
- Skills（`SKILL.md`）：支持热加载

---

## 附录

### A. 环境变量

**固定环境变量（程序识别）：**

| 变量 | 说明 | 默认值 |
|------|------|--------|
| `GROOT_HOME` | 工作目录 | `~/.groot` |

**用户自定义环境变量：**

配置文件或 Web UI 模型配置中使用 `${VAR_NAME}` 引用的环境变量，变量名由用户自定义。以下是常见示例：

| 变量（示例） | 用途 | 必需性 |
|------|------|------|
| `OPENAI_API_KEY` | OpenAI API 密钥 | Web UI 模型配置的 api_key 填写 `${OPENAI_API_KEY}` 时需设置 |
| `DEEPSEEK_API_KEY` | DeepSeek API 密钥 | Web UI 模型配置的 api_key 填写 `${DEEPSEEK_API_KEY}` 时需设置 |
| `GROOT_DB_PASSWORD` | 数据库密码 | `bootstrap.yaml` 的 DSN 中有引用时需设置 |

> **判断方法：** 查看配置文件或 Web UI 模型配置中是否使用 `${VAR_NAME}` 格式引用。如果引用了某个变量，则需设置对应的环境变量；如果直接写明文密钥，则不需要设置环境变量。变量名可自定义。

### B. 文件路径约定

**固定路径（不可配置）：**

| 路径 | 说明 |
|------|------|
| `{GROOT_HOME}/bootstrap.yaml` | 配置文件（服务、日志、数据库连接等启动配置） |
| `{GROOT_HOME}/groot.db` | SQLite 数据库文件（默认模式） |
| `{GROOT_HOME}/agents/groot/agent.md` | 默认 Agent 的定义文件（正文是系统提示词，frontmatter 可省略） |
| `{GROOT_HOME}/agents/{name}/agent.md` | Agent 定义文件（frontmatter + 系统提示词） |
| `{GROOT_HOME}/agents/{name}/mcp/{mcp-name}.json` | 该 Agent 的 MCP 配置文件 |
| `{GROOT_HOME}/agents/{name}/skills/{skill-name}/SKILL.md` | 该 Agent 的 Skill 定义文件 |

**可配置目录（默认位置）：**

| 路径 | 说明 |
|------|------|
| `{logsDir}/groot-{date}.log` | 日志文件（logsDir 可通过 `logging.file.directory` 配置，默认 `{GROOT_HOME}/logs`） |

> **说明：** 会话历史、附件、集群成员等运行时数据存储在数据库中，没有对应的文件路径。

### C. ID 格式说明

| ID 类型 | 格式 | 示例 |
|---------|------|------|
| `session_id` | `{YYYYMMDDHHMMSSmmm}_{random4}` | `20260419103000523_a1b2` |
| `chat_id` | `{YYYYMMDDHHMMSSmmm}_{后缀}` | `20261204103000523_k3f9` |

**说明：**
- `session_id`：会话唯一标识，毫秒级时间戳 + 4位随机字符
- `chat_id`：一次执行的标识，毫秒级时间戳 + `_` + 4 位后缀（字符集 `0-9a-z`），固定 22 个字符。所有来源使用同一种格式：接口发起的顶层对话、被委派的执行
- `chat_id` 在所属会话内唯一，定位一条记录需要同时给出 `session_id` 与 `chat_id`（即接口路径中的 `{sid}` 与 `{cid}`）；不同会话可以出现相同的 `chat_id`
- `chat_id` 只标识「哪一次执行」，不包含发起方、Agent 名或任务名。记录之间的父子关系以 `parent_chat_id` 与 `root_chat_id` 字段为准，执行者以 `agent_name` 字段为准

### D. 错误码速查表

所有由应用处理的请求（含 `/sess/*`、`/web/*` 与限流、鉴权中间件，以及未匹配的路径与方法）的错误响应统一为 OpenAI 信封：

```json
{
  "error": {
    "message": "模型不存在: gpt-4o",
    "type": "invalid_request_error",
    "param": "model",
    "code": "model_not_found"
  }
}
```

| 字段 | 说明 |
|------|------|
| `message` | 可读的错误描述 |
| `type` | 错误大类：`invalid_request_error`、`authentication_error`、`permission_error`、`rate_limit_error`、`api_error` |
| `param` | 出错的请求参数名；与具体参数无关时为 `null` |
| `code` | 具体错误码；无细分时为 `null` |

流式响应中出错时 HTTP 状态码保持 `200`，错误以 `data: {"error":{...}}\n\n` 事件下发，随后是 `data: [DONE]`。

> **大请求体（超过 200MB）：** 200MB 是传输层硬上限。`Content-Length` 已知且超过 200MB 的请求，在所有路由上都会在进入业务处理前返回 413 JSON 错误信封（`code=file_too_large`）。`/plugins/{name}` 代理路由的分块（未知长度）请求在转发过程中超过 200MB 时同样返回 413 信封；其他非代理路由的分块请求可能在 handler 读取请求体时退化为该 handler 的 400 响应。客户端仍应在发送前自行控制请求体大小。

| HTTP 状态码 | `type` | `code` | 说明 |
|------------|--------|--------|------|
| 400 | `invalid_request_error` | `invalid_request` | 请求参数错误（如 `messages` 为空、最后一条不是 `user`、`n` 不为 1、路径参数缺失、会话类接口缺少或非法的 `user`、`PATCH /sess/{sid}` 的 `title` 为空/超过 100 个字符、`/audio/speech` 的 `input` 为空/超过 4096 个字符或缺少 `voice`、`response_format` 非法；附件数量超限、附件缺少文件名或内容、内容片段或附件的 Base64 解码失败；未匹配的路径与方法） |
| 400 | `invalid_request_error` | `model_not_found` | `model` 指定的模型不存在或已禁用，或未配置对应类型的默认模型（对话 / ASR / 视觉 / TTS） |
| 400 | `invalid_request_error` | `unsupported_file_type` | `file` 内容片段不是可解码的文本类文件 |
| 400 | `invalid_request_error` | `unsupported_type` | 不支持的类型：`/audio/transcriptions` 的音频扩展名、`/image/understanding` 的附件类型或图片类型、对话请求中不支持的内容片段类型、附件的 `type` 字段无效、附件扩展名不在允许的白名单内 |
| 400 | `invalid_request_error` | `unknown_agent` | `agent_name`（或请求头 `X-Agent-Name`）指定的 Agent 未加载 |
| 401 | `authentication_error` | `invalid_api_key` | API Key 缺失、签名错误、过期或已吊销（不区分具体原因） |
| 403 | `permission_error` | `insufficient_permissions` | API Key 缺少所需权限点 |
| 403 | `permission_error` | `tenant_not_bound` | API Key 未绑定租户，无法确定会话归属 |
| 404 | `invalid_request_error` | `session_not_found` | 会话不存在或不属于当前（租户，用户） |
| 404 | `invalid_request_error` | `task_not_found` | 对话记录不存在或不属于该会话 |
| 409 | `invalid_request_error` | `chat_limit_exceeded` | 同一会话已有对话正在执行 |
| 409 | `invalid_request_error` | `chat_still_running` | 会话仍在执行，暂不能删除或改名；`POST /chat/{sid}/{cid}/stop` 的对话未在本节点执行且无法广播时也返回此码 |
| 413 | `invalid_request_error` | `file_too_large` | 上传内容超过单文件或单次合计上限（转录音频、图片附件、对话附件、`/image/understanding`、`/plugins/{name}` 的 50MB 上限），或请求体超过 200MB 硬上限 |
| 429 | `rate_limit_error` | `rate_limit_exceeded` | 触发限流（QPS 或并发超限），稍后重试 |
| 499 | `invalid_request_error` | `client_closed_request` | 调用方在拿到响应前放弃请求（连接中断、超时取消） |
| 500 | `api_error` | `internal_error` | 服务端内部错误 |
| 502 | `api_error` | `upstream_error` | 上游模型服务或 Python 插件返回错误（连接失败、鉴权失败、模型拒绝、上游读写失败），`message` 透传上游原文 |
| 503 | `api_error` | `plugin_unavailable` | Python 插件未就绪 / 重启中 / 已放弃重启，或该插件加载失败（`/plugins/{name}`） |
| 504 | `api_error` | `upstream_error` | 等待上游响应头超时（`request_timeout`，默认 120 秒；`/plugins/{name}` 及其他调用上游模型的接口） |

### E. 迭代说明：统一 Agent 机制

本节说明统一 Agent 机制与上一版的差异，以及从旧目录布局手工搬移的步骤。功能本身的说明见 [5.3 多 Agent](#53-多-agent)。

#### E.1 与上一版差异

**目录与定义**

- 移除：`{GROOT_HOME}/GROOT.md`，以及工作目录根下的 `skills/`、`mcp/`、`subagents/`。
- 新增：`agents/` 统一目录。默认 Agent `groot` 由「`GROOT.md` + 根目录资源」调整为 `agents/groot/` 下的一份普通定义，其他 Agent 由 `subagents/<name>/` 调整为 `agents/<name>/`。
- 新增：`agent.md` 的 `agents` 字段，声明可委派范围。
- 调整：`groot` 的定义由每次请求读盘（`GROOT.md`）调整为与其他 Agent 一样在启动时加载，修改后重启服务生效；运行期间生效的内容只有 `skills/`。
- 调整：`groot init` 生成 `agents/groot/`（含空的 `agent.md`、`mcp/`、`skills/`），不再生成 `GROOT.md`、`skills/`、`mcp/`、`subagents/`。

**委派**

- 新增：多层委派。此前只有主 Agent 持有 `call_agent`，且只能委派一层；现在任何有可委派对象的 Agent 都持有 `call_agent`。
- 新增：调用链去重与委派层数上限 `delegation.max_depth`（默认 3）。
- 调整：可委派名单由「全部已注册的被委派 Agent」调整为按发起方的 `agents` 字段与调用链计算。
- 调整：被委派 Agent 的系统提示词由仅 `agent.md` 正文，调整为与顶层相同的拼接规则（持有 `call_agent` 时追加委派说明）。
- 调整：并发名额在嵌套委派时让出与重取，等待下游委派的执行不占名额。
- 调整：`call_agent` 的拒绝文案由「未知的被委派 Agent」调整为固定格式，并新增委派步骤的错误码（`delegation_*`）。
- 行为变化提示：未写 `agents` 字段的 Agent 默认可委派给所有其他 Agent。需要保持「纯执行者」行为的 Agent 应写 `agents: []`。

**模型**

- 调整：顶层执行的优先级为「请求显式指定 > `agent.md` 的 `model` > 系统默认模型」。此前直接对话某个 Agent 时，`agent.md` 的 `model` 覆盖请求指定的模型；`groot` 没有定义级模型。
- 被委派执行的优先级与上一版相同：`agent.md` 的 `model` > 发起方的模型。
- 调整：Web 对话面板的模型下拉框新增「跟随 Agent」选项并设为默认。此前未选择时自动回落到默认模型，并始终随请求发送模型名。

**记录与接口**

- 新增：`memory_chats.root_chat_id` 列与索引，由建表语句建出。已有数据库需删除后重启重建。
- 调整：被委派执行的记录由 `call_agent` 返回时写入，调整为顶层执行结束后与整棵委派树一起写入；每次执行的 token 用量与步骤记在自己的记录上（此前被委派执行的 token 累加到顶层记录）。
- 调整：顶层记录的 `result` 与非流式响应的 `content` 由「混入被委派 Agent 的正文」调整为只含顶层执行者的输出。
- 新增：被委派执行的流式事件在 `delta` 中带 `chat_id`、`parent_chat_id`（此前只有 `agent_name`）。
- 调整：流内执行出错且已消耗 token 时，error 事件与 `[DONE]` 之间下发一条 usage 事件（此前出错时不下发 usage）。
- 新增：`GET /chat/{sid}/{cid}/executions`。
- 新增：Agent 列表接口响应的 `agents` 字段。
- 调整：执行者未加载时，记录的错误码由 `delegation_unavailable` 调整为 `agent_unavailable`。

**Web 工作台与同步**

- 调整：文件面板对非 `groot` 的 Agent 目录由「仅空目录可删」调整为确认后整体递归删除；`groot` 的目录与定义文件不可删除、不可改名。
- 调整：创建向导、文件面板保护规则与文件同步白名单中的路径随目录布局调整，同步白名单的根为 `agents`。
- 调整：拉取后「需要重启」的判定按资源类型区分：Agent 目录的新增或删除、`mcp/` 下的变更、`agent.md` 的任何变更需要重启，`skills/` 下的变更不需要。此前 `subagents/` 下的任何变更都提示重启。
- 新增：设置面板「委派」分组的「委派层数上限」。

#### E.2 从旧目录布局手工搬移

旧布局下的文件不会自动迁移：服务不读取 `GROOT.md` 与根目录下的 `skills/`、`mcp/`、`subagents/`，`groot init` 也不改动它们。升级后按以下步骤手工搬移（以默认工作目录 `~/.groot` 为例，操作前先停止服务并备份工作目录）：

1. 生成新布局。已存在的文件不会被覆盖：

   ```bash
   groot init
   ```

2. 把 `GROOT.md` 的内容搬到默认 Agent 的定义文件。`groot` 的 `agent.md` 可以没有 frontmatter，整个文件即系统提示词：

   ```bash
   mv ~/.groot/GROOT.md ~/.groot/agents/groot/agent.md
   ```

3. 把根目录的 `skills/`、`mcp/` 下的内容搬到 `agents/groot/` 下：

   ```bash
   mv ~/.groot/skills/* ~/.groot/agents/groot/skills/
   mv ~/.groot/mcp/*    ~/.groot/agents/groot/mcp/
   ```

4. 把每个 `subagents/<name>` 搬到 `agents/<name>`：

   ```bash
   mv ~/.groot/subagents/db-agent ~/.groot/agents/db-agent
   ```

5. 需要保持「纯执行者」的 Agent，在其 `agent.md` 的 frontmatter 中加上 `agents: []`。不加时该 Agent 可委派给所有其他 Agent：

   ```markdown
   ---
   description: 数据库查询专家，擅长 SQL 编写与解读
   agents: []
   ---
   ```

6. 确认旧目录已搬空后删除 `~/.groot/skills`、`~/.groot/mcp`、`~/.groot/subagents`，然后启动服务。在 **设置 → Agents** 中确认各 Agent 已加载、可委派名单符合预期。

MySQL/PostgreSQL 模式下，数据库镜像中旧路径（`skills/`、`mcp/`、`subagents/`、`GROOT.md`）的资源不在同步白名单内；搬移完成后在 Web 工作空间面板中把 `agents/` 推送到数据库，其他节点再拉取。

### F. 迭代说明：chat_id 统一格式

本节说明 `chat_id` 统一格式与上一版的差异。格式本身的说明见[附录 C](#c-id-格式说明)。

**格式**

- 调整：顶层对话的 `chat_id` 由 17 位纯数字时间戳调整为 `{YYYYMMDDHHMMSSmmm}_{后缀}`，固定 22 个字符。响应体的 `id`、流式 chunk 的 `id` 与接口路径中的 `{cid}` 随之变化。
- 调整：被委派执行的 `chat_id` 由 `{发起方 chat_id}_{HHMMSSmmm}_{random4}_{agent_name}` 调整为统一格式，不再包含发起方 ID 与 Agent 名，也不再有超长时的紧凑前缀（`p` + 16 位十六进制摘要）。依赖 `chat_id` 前缀或后缀判断父子关系、执行者的客户端，改为读取 `parent_chat_id`、`root_chat_id` 与 `agent_name` 字段。
- 调整：Agent 名最多 31 个字符的上限此前由 `chat_id` 的长度推导而来，现在是独立的命名规则，数值不变。

**表结构**

- 调整：`memory_chats` 的主键由 `chat_id` 单列调整为 `(session_id, chat_id)`，`chat_id` 的唯一范围由全表调整为所属会话；索引 `idx_mc_root` 由 `(root_chat_id)` 调整为 `(session_id, root_chat_id)`。
- 主键变化不提供升级路径。已有数据库需删除后重启重建，做法见 [4.7 数据库配置](#47-数据库配置bootstrapyaml)的注意事项。

### G. 联系与支持

- GitHub: https://github.com/zfd81/groot
- 问题反馈: GitHub Issues


# 移除仓库内 Python 插件源码设计文档

## 一、功能设计

### 1.1 功能概述

Groot 仓库承载 Python 插件托管能力，不承载具体插件的业务源码。插件源码、插件业务依赖与插件单元测试由独立的插件工程维护；Groot 从 `{GROOT_HOME}/plugins/` 加载部署后的插件，并对外提供 `/plugins/{name}` 访问入口。

插件开发文档 `docs/plugin-development.md` 留在本仓库，面向插件作者描述宿主契约与开发方式，内容自包含，不依赖本仓库内的插件源码。

### 1.2 能力清单

- 插件托管：`groot plugins init`、`groot plugins create`、`groot plugins` 交互 shell、进程启动/停止/健康检查、`/plugins/{name}` 代理、权限点、Web 工作空间的新建/上传/同步
- Python SDK：`internal/plugin/sdk`（`groot_plugin_sdk`）随二进制嵌入，并在运行时解压到 `{GROOT_HOME}/plugins/.sdk/<版本>/`
- 插件开发手册：插件包结构、入口契约、请求与响应、身份与权限、错误信封、流式响应、调试、单元测试、客户端调用、配置与故障排查
- 插件测试：插件工程自带虚拟环境、`conftest.py` 与测试用例；SDK 自身的单元测试位于本仓库 `tests/plugins/sdk/`
- 用户手册：描述插件的创建、依赖安装、部署、权限配置与调用方式，示例使用通用插件名

### 1.3 仓库形态

```
groot/
├── internal/plugin/          # 插件托管实现（manager、CLI、代理、模板内嵌）
│   ├── sdk/                  # Python SDK（groot_plugin_sdk）
│   └── template/             # plugins init / create 的内嵌模板
├── tests/
│   ├── plugins/sdk/          # SDK 单元测试（pytest）
│   └── python/               # 插件托管系统测试
└── docs/plugin-development.md  # 插件开发手册
```

仓库不含 `plugins/` 目录；该目录由使用者在 `{GROOT_HOME}` 下通过 `groot plugins init` 创建。

### 1.4 文档契约

| 文档 | 职责 | 与插件源码的关系 |
|---|---|---|
| `README.md` | 用户使用手册：托管能力、初始化、创建、部署、依赖安装、权限与调用 | 只用通用插件名举例 |
| `docs/plugin-development.md` | 插件开发手册：宿主契约、SDK 用法、测试方法 | 自包含；说明插件工程的目录、虚拟环境与测试组织 |
| `CLAUDE.md` | 本仓库目录与测试规范 | 只列本仓库实际存在的目录 |
| `tests/TEST_CASES.md` | 本仓库测试用例汇总 | 只列本仓库实际存在的测试 |

### 1.5 保留边界

- `internal/plugin/**`（含 `sdk/`、`template/`）全部保留，行为不变
- `tests/plugins/sdk/**` 与 `tests/plugins/sdk/fixtures/**` 保留
- `tests/python/test_python_plugins.py` 保留，继续覆盖 `plugins init` 布局、健康检查、路由注册与鉴权
- `docs/superpowers/plans/` 与 `docs/superpowers/specs/` 中的历史文档保留原样，作为当时的决策记录
- Go 单元测试中以 `asr-router` 作为夹具名的字符串保留，它们只表示任意插件名，不读取仓库文件

### 1.6 方案选择

**方案 A：文档解耦、自包含（采用）**
删除插件源码与对应测试，同步改写用户手册、插件开发手册、工程规范与测试用例汇总；开发手册第十一章改为描述插件工程自身的目录与测试组织，SDK 路径取自 `{GROOT_HOME}/plugins/.sdk/<版本>/` 或 Groot 源码树。
优点：文档与仓库现状一致，插件作者可直接照做；缺点：改动面覆盖 4 份文档。

**方案 B：只删源码与死链（未采用）**
保留手册中「插件源码放 `plugins/<名>/`、测试放 `tests/plugins/<名>/`」的叙述，仅删除 4 个失效链接。
缺点：手册继续描述仓库中不存在的目录与插件，第十一章的测试约定无法执行，违背文档契约。

## 二、迭代说明

### 2.1 与上一版差异

**移除的文件**

| 路径 | 内容 |
|---|---|
| `plugins/asr-router/` | 插件实现 `app/{main,audio,lid,labels}.py`、`README.md`、`requirements.txt`、`models/.gitkeep` |
| `plugins/` | 移除后的空目录本身也从仓库删除 |
| `tests/plugins/asr-router/` | `test_main.py`、`test_audio.py`、`test_lid.py`、`test_labels.py` |

**调整的文件**

| 文件 | 调整 |
|---|---|
| `.gitignore` | 删除末尾 asr-router 模型权重的 3 行忽略规则 |
| `tests/plugins/conftest.py` | 只注入 `internal/plugin/sdk`，删除插件路径与对应说明 |
| `tests/plugins/requirements.txt` | 删除仅插件测试使用的 `numpy`、`scipy`、`soundfile` |
| `tests/TEST_CASES.md` | 第三节导语删除 asr-router 与插件路径描述；删除 3.2 节整节 |
| `tests/python/test_python_plugins.py` | 临时插件名由 `asr-router` 改为 `demo-plugin`，用例描述同步 |
| `README.md` | 见下表 |
| `docs/plugin-development.md` | 见下表 |
| `CLAUDE.md` | 目录树、插件规则、测试规范与测试目录树同步为「插件源码不在本仓库；`tests/plugins/` 只放 SDK 单元测试」 |

**README.md 具体改动**

- 依赖安装示例改用通用插件名：`asr-router` → `my-plugin`
- 接口总览的 `/plugins/{name}` 行删除「如 asr-router 语种识别」举例
- 7.8 节删除「`groot plugins init` 不会创建 `plugins/asr-router`……`cp -r plugins/asr-router`」段落，改为指向 `groot plugins create`、Web 新建/上传与插件开发手册
- 依赖安装命令、`plugin.yaml` 权限示例与说明改用 `my-plugin` / `word-count`
- 删除「#### asr-router 语种识别」整节（模型下载、curl、响应示例、MLX 平台限制）
- `{GROOT_HOME}/plugins/` 布局、托管运行模型、SDK 解压、健康检查等内容原样保留

**docs/plugin-development.md 具体改动**

- 2.2 节将「asr-router 的 MLX 依赖要求 3.10+」改为对平台相关依赖的通用说明
- 6.2 节删除「`asr-router` 官方映射为 `chat`」一句，保留权限点列表
- 8 节将「真实项目可参考仓库自带的 asr-router」改为不依赖链接的正面说明
- 第十一章改写为插件工程视角：插件工程自有目录、虚拟环境与 `conftest.py`；SDK 通过 `{GROOT_HOME}/plugins/.sdk/<版本>/` 或 Groot 源码树 `internal/plugin/sdk` 引入；删除宿主仓库 `tests/plugins` 布局、共享 venv 与 asr-router 测试链接；保留 `word-count` 测试示例
- 12.3 文件调用示例改用通用插件名 `demo-upload`，与 5.6 节示例一致
- 13 节配置示例删除 `asr-router: chat`，保留 `word-count: chat`
- 发布前检查清单将「单元测试位于 `tests/plugins/<插件名>/`」改为「单元测试位于插件工程内」
- 文末删除两条 asr-router 链接，保留用户手册与托管设计文档链接

### 2.2 验证方式

- `grep -rn "asr-router" --exclude-dir=.git .`：仅命中 Go 测试夹具字符串与 `docs/superpowers/` 历史文档
- `go test ./internal/plugin/... ./internal/cmd/...` 通过
- `tests/plugins/.venv/bin/pytest tests/plugins -v` 仅运行 SDK 测试并通过
- `grep -rn "../plugins/asr-router" docs README.md` 无结果

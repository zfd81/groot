# Python 插件统一日志设计文档

## 一、功能设计

### 1.1 功能概述

Python 插件运行在宿主托管的共享 Python 进程中，插件需要一套统一的方式输出日志：级别可控、格式一致、能区分是哪个插件、能带结构化字段，并且与宿主日志落在同一处，方便用 `groot tail` 与日志文件统一查看。

本功能在 `groot_plugin_sdk` 中提供日志 API，插件通过它输出日志；SDK 把每条日志编码成带固定前缀的结构化行写入 stdout，宿主的日志监督协程识别这些行，按真实级别与字段并入宿主日志流。日志级别在 `plugins/plugin.yaml` 一处配置，支持全局默认级别与按插件覆盖。

### 1.2 能力清单

- SDK 提供 `get_logger`，插件用它获取带插件归属的日志对象
- 日志级别：`debug`、`info`、`warn`、`error`，输出端保留 `warning`、`critical` 的精确级别
- 全局默认级别与单插件级别覆盖，统一配置在 `plugins/plugin.yaml` 的 `logging` 节
- 未配置级别时继承宿主的 `bootstrap.yaml → logging.level`
- 日志进入宿主日志流：宿主日志级别、`groot tail` 的级别过滤与日志文件轮转全部沿用
- 每条插件日志携带插件名、插件内 logger 名与结构化字段
- 插件日志的转发不受宿主 `logging.level` 二次过滤，单插件开到 `debug` 时无需放宽宿主级别
- 开发模式（`launcher --dev`）输出可读文本，宿主模式输出结构化行
- 插件代码中任何经由 Python 标准 `logging` 的记录（含第三方库）都由同一处理器输出，格式统一
- 结构化日志行解析失败时按原文转发，不丢日志

### 1.3 日志 API

SDK 新增模块 `internal/plugin/sdk/groot_plugin_sdk/log.py`，并从包根导出 `get_logger`：

```python
from groot_plugin_sdk import get_logger

log = get_logger(__name__)

async def handle(file: UploadFile = File(...)) -> dict:
    log.info("开始处理", extra={"file_name": file.filename})
    try:
        result = await process(file)
    except Exception:
        log.exception("处理失败")
        raise
    log.debug("处理完成", extra={"bytes": result.size})
    return {"ok": True}
```

- `get_logger(name)` 返回标准 `logging.Logger`，接口与 Python 日志习惯一致，`debug`、`info`、`warning`、`error`、`exception` 等方法直接可用
- 结构化字段使用标准库约定的 `extra={...}` 传入
- `get_logger` 对能解析到插件的 logger 把级别设为该插件生效的级别，供 `isEnabled` 快速短路；无法解析到插件的名字保持 `NOTSET`，继承根级别，由 SDK 处理器做最终过滤，避免在拿到插件归属之前提前丢弃低于默认级别的记录
- 未经过 SDK 配置时（插件自身单元测试直接 import），`get_logger` 只按环境变量或缺省 `info` 设置级别，不安装处理器，记录交给测试框架已有的日志处理
- 插件归属从 logger 名解析：加载器把插件注册为 `groot_plugins.<模块名>`，解析器据此映射回插件目录名；`get_logger("word-count")` 这类直接传插件目录名的写法也识别

### 1.4 日志行格式与宿主转发

宿主模式下，SDK 处理器把每条记录编码为一行，固定前缀加 JSON：

```
GROOT_PLUGIN_LOG {"level":"info","plugin":"word-count","logger":"app.main","message":"开始处理","fields":{"file_name":"a.txt"}}
```

字段定义：

| 字段 | 说明 |
|------|------|
| `level` | `debug`/`info`/`warning`/`error`/`critical`，取 Python 记录级别的小写形式 |
| `plugin` | 插件目录名；无法归属时省略 |
| `logger` | logger 名去掉 `groot_plugins.<模块名>.` 前缀后的部分，如 `app.main` |
| `message` | 格式化后的消息；有异常时按标准库格式附加 traceback |
| `fields` | `extra` 中除标准 `LogRecord` 属性外的字段；为空时省略；不可 JSON 序列化的值转为字符串 |

前缀 `GROOT_PLUGIN_LOG ` 与就绪行前缀 `GROOT_PLUGIN_READY ` 互不重叠。消息中的换行由 JSON 转义，一条记录始终对应宿主日志的一行。

宿主侧 `internal/plugin/supervisor.go` 的 stdout 扫描协程识别该前缀并解析，映射为宿主日志级别（`warning`→`warn`，`critical`→`error`），以以下字段写入宿主日志：

| 字段 | 说明 |
|------|------|
| `plugin` | 插件目录名（有值时） |
| `plugin_logger` | 插件内 logger 名（有值时；`logger` 是宿主日志编码器保留的键，不复用） |
| `plugin_fields` | 插件的结构化字段（有值时，整体作为一个嵌套对象） |
| `plugin_pid` | 插件进程 pid（沿用现有字段） |

不带前缀的行（`print`、第三方直接写 stdout）按现有行为原样以宿主 INFO 级别转发；stderr 行保持现有 WARN 级别转发。前缀存在但 JSON 解析失败时同样按原文转发。

### 1.5 级别配置

统一配置位于 `~/.groot/plugins/plugin.yaml`，与超时、权限点同文件：

```yaml
logging:
  level: info          # 所有插件的默认级别
  plugins:             # 单插件覆盖，键为插件目录名
    word-count: debug
    asr-router: warn
```

- `logging.level`：所有插件的默认级别。省略或留空时继承宿主 `bootstrap.yaml` 的 `logging.level`，宿主也未配置时取 `info`
- `logging.plugins`：按插件目录名覆盖默认级别，键与 `permission` 一致使用插件目录名，大小写敏感
- 级别取值：`debug`、`info`、`warn`、`error`，不区分大小写；`warning` 作为 `warn` 的别名接受
- `logging.plugins` 中出现当前不存在的插件名不报错，配置保留，插件加入后生效
- 修改配置在重启服务后生效，与 `plugin.yaml` 其它字段一致

`plugin.yaml` 模板（`groot plugins init` 写出、`internal/plugin/template/plugin.yaml`）补充上述配置的注释示例。

### 1.6 级别解析与过滤

生效级别的计算顺序：

1. `logging.plugins` 中该插件名对应的级别
2. `logging.level`
3. 宿主 `logging.level`
4. `info`

过滤在 SDK 处理器中进行：

- 处理器根据记录归属的插件取生效级别，级别低于该值的记录不输出
- 无法归属插件的记录（加载器自身、uvicorn、请求上下文外的第三方库）按默认级别过滤
- 根 logger 的级别设为所有生效级别中的最低值，保证需要输出的记录能到达处理器；处理器按插件逐一判断，不依赖根 logger 过滤
- 插件侧已完成级别过滤，宿主转发插件日志时不再套用宿主 `logging.level` 的级别门槛；单插件开 `debug` 时，宿主自身仍是 `info`，该插件的 debug 日志照常出现在日志流中

宿主日志包 `internal/logger` 为此新增 `LogPlugin(level zapcore.Level, msg string, fields ...zap.Field)`：内部持有一个按 `debug` 级别构建、与主 logger 使用相同输出与格式的旁路 logger。该方法只供插件日志转发使用，其余宿主日志继续走现有方法。

### 1.7 插件归属

解析顺序：

1. **模块名映射**：加载器已知插件清单，构建 `groot_plugins.<模块名>`（`-` 换 `_`）到插件目录名的映射，按最长前缀匹配记录名。插件内任意层级模块的 logger（如 `groot_plugins.word_count.app.storage`）都归到 `word-count`
2. **上下文变量**：SDK 提供 `current_plugin`（`ContextVar`）。加载器在每个请求的 `_ready_gate` 依赖中、以及每个插件的 `startup`/`shutdown` 调用期间设置当前插件名，因此插件调用第三方库（其 logger 名不在插件命名空间内）产生的日志也归到正在执行的插件
3. 都无法归属时省略 `plugin` 字段

`get_logger("word-count")` 这类以插件目录名直接命名的 logger 由模块名映射的精确匹配识别。

归属的覆盖范围：

- **导入期**：加载器执行每个插件模块的导入前后设置并复位 `current_plugin`，插件导入阶段第三方库产生的日志同样归到该插件
- **后台线程**：Python 线程不继承 `ContextVar`。插件用 `get_logger(__name__)` 取得的 logger 名仍可经模块名映射归属，线程内插件自身日志的归属与单插件级别覆盖照常生效；线程内的第三方库日志没有上下文可归属，按默认级别过滤。这是有意的取舍：不做线程创建拦截与上下文注入，保持 SDK 对插件运行时零侵入

### 1.8 运行模式

**宿主模式**（由 Groot 拉起）：

- 宿主通过环境变量传入配置：`GROOT_PLUGIN_LOG_LEVEL`（默认级别）、`GROOT_PLUGIN_LOG_LEVELS`（JSON 对象，插件名到级别的覆盖）、`GROOT_PLUGIN_LOG_FORMAT=json`
- 处理器输出 `GROOT_PLUGIN_LOG ` 前缀的结构化行到 stdout（固定 UTF-8、逐条 flush）

**开发模式**（`python -m groot_plugin_sdk.launcher --dev`）：

- 环境变量缺省时默认级别 `info`、格式 `text`
- 级别与单插件覆盖从 `GROOT_PLUGIN_LOG_LEVEL`、`GROOT_PLUGIN_LOG_LEVELS` 读取；SDK 不引入 YAML 依赖，开发模式不解析 `plugin.yaml`，宿主模式下由宿主解析后写入环境变量
- 输出可读文本：`2026-12-15 10:00:00,123 INFO [word-count] app.main: 开始处理 file_name=a.txt`
- 插件清单取扫描结果，模块名映射照常建立，归属规则与宿主模式一致

启动器 `main()` 的顺序为：固定 stdout 编码 → 读取握手与插件清单 → 调用 `configure(names)` 安装处理器 → 加载插件并构建应用。插件模块导入期的日志也经过统一处理器。

### 1.9 配置校验与生效时机

`internal/plugin/config.go` 的 `GlobalConfig` 新增：

```go
type LoggingConfig struct {
    Level   string            `yaml:"level"`
    Plugins map[string]string `yaml:"plugins"`
}

type GlobalConfig struct {
    StartupTimeout time.Duration
    RequestTimeout time.Duration
    StopTimeout    time.Duration
    Permission     map[string]string
    Logging        LoggingConfig `yaml:"logging"`
}
```

- `DefaultGlobalConfig()` 中 `Logging.Plugins` 初始化为空 map，`Level` 为空串表示继承宿主
- `LoadGlobalConfig()` 沿用 `KnownFields(true)`，`logging` 节的未知键报错；级别值不在允许集合内时报错，按现有约定返回默认配置与错误，由 Manager 记录错误并继续使用默认值
- 显式写 `plugins:` 且无值时解码为 nil，恢复为空 map，与 `permission` 一致
- Manager 在 `Start` 时把解析后的生效默认级别与覆盖映射传给 supervisor，supervisor 通过 `childEnv` 写入子进程环境；配置在进程启动时读取，改动重启后生效

### 1.10 数据结构与传递链路

Go 侧：

```
plugin.yaml (logging.level / logging.plugins)
  → LoadGlobalConfig()：校验、默认值
  → Manager.Start()：默认级别 = 配置值，空则取 Options.LogLevel（宿主 logging.level），再空取 info
  → supervisorConfig.LogLevel / LogLevels
  → launchSpec.LogLevel / LogLevels
  → childEnv()：GROOT_PLUGIN_LOG_LEVEL、GROOT_PLUGIN_LOG_LEVELS、GROOT_PLUGIN_LOG_FORMAT=json
```

Python 侧：

```
launcher.main()
  → log.configure(names)：读取环境变量、建立模块名映射、安装处理器、设置根级别
  → load_plugin()：导入插件模块
  → get_logger(__name__)：返回 logger 并设置生效级别
  → PluginLogHandler.emit()：归属插件、级别过滤、编码一行写 stdout
```

宿主就绪握手继续校验 SDK 版本：`internal/plugin/assets.go` 的 `SDKVersion` 与 `groot_plugin_sdk.SDK_VERSION` 同步升为 `1.1.0`。

### 1.11 边界与错误处理

- 插件日志行 JSON 解析失败：按原文转发为宿主 INFO，附加 `plugin_pid`
- 结构化字段不可 JSON 序列化：用 `str()` 转换后输出，日志不丢失
- 单行超过宿主扫描上限：沿用现有截断策略（值保留上限 1 MiB，管道继续读取）
- 插件进程未就绪、崩溃、重启期间：日志照常转发
- 加载器自身日志（插件加载失败、启动失败）：经同一处理器输出，无 `plugin` 字段或按当前启动的插件归属
- 插件作者直接 `print` 或自行向 stdout 写内容：不被拦截，按现有规则原样转发，不带级别与插件字段
- 插件自行调用 `logging.basicConfig` 或修改根处理器：不属于支持用法，开发手册明确禁止；SDK 处理器不因此改变对记录的级别判断

### 1.12 非目标

- 不做按插件分文件的独立日志文件：所有插件日志并入宿主日志流
- 不纳入 Web 会话日志面板：该面板按 `session_id` 从日志文件筛选聊天会话日志，插件日志没有会话归属；插件日志通过日志文件与 `groot tail` 查看，不改动 Web 会话日志读取逻辑与前端
- 不做运行时动态调整级别：改 `plugin.yaml` 后重启生效
- 不做日志采样、脱敏、限流
- 不拦截 `print`、`sys.stdout.write` 等绕过标准 `logging` 的输出
- 不改动 Web 会话日志读取逻辑（按 `session_id` 过滤的日志条目与插件日志相互独立）

### 1.13 测试与文档

单元测试：

- Python：`tests/plugins/sdk/test_log.py`，覆盖默认级别与单插件覆盖、JSON 行格式与前缀、插件名解析（模块名映射、上下文变量、导入期归属）、`extra` 字段、异常 traceback、文本模式、级别别名、无法解析到插件的名字保持 `NOTSET`、未配置时的行为
- Go：`internal/plugin/config_test.go`（`logging` 节解析、默认值、非法级别）、`internal/plugin/supervisor_test.go`（结构化行按级别与字段转发、解析失败回退原文）、`internal/plugin/supervisor_test.go` 的 `childEnv` 断言、`internal/logger/logger_test.go`（`LogPlugin` 不受宿主级别过滤）

文档与模板：

- `internal/plugin/template/_template/app/main.py`：改用 `get_logger`
- `internal/plugin/template/plugin.yaml`：补充 `logging` 配置注释
- `README.md`：插件章节补充日志 API 用法、`logging` 配置说明与日志字段说明；目录树中 `plugin.yaml` 的说明补充日志级别
- `docs/plugin-development.md`：更新全部示例为 `get_logger`，新增日志章节，发布前检查清单补充“业务日志使用 SDK logger、不自行配置根 logger”

## 二、迭代说明

### 2.1 与上一版差异

- 新增：`groot_plugin_sdk.log` 模块与包级导出 `get_logger`
- 新增：`GROOT_PLUGIN_LOG ` 结构化日志行、宿主解析与按级别转发
- 新增：`plugins/plugin.yaml` 的 `logging.level` 与 `logging.plugins` 配置
- 新增：`internal/logger` 的 `LogPlugin` 旁路转发方法
- 新增：SDK 上下文变量 `current_plugin` 与请求、启动、停止期间的插件归属
- 新增：子进程环境变量 `GROOT_PLUGIN_LOG_LEVEL`、`GROOT_PLUGIN_LOG_LEVELS`、`GROOT_PLUGIN_LOG_FORMAT`
- 调整：插件日志从“stdout 原文按宿主 INFO 转发、无插件字段”改为“按真实级别、插件归属与结构化字段转发”
- 调整：插件日志级别不再只能是宿主 `logging.level`，改为插件配置独立控制，未配置时继承宿主
- 调整：`GROOT_LOG_LEVEL` 环境变量被上述插件日志环境变量取代
- 调整：插件模板与开发手册的日志用法统一为 `get_logger`
- 调整：SDK 版本升至 `1.1.0`（Go 常量与 Python 常量同步）

### 2.2 存量插件改造

现存插件按新规范改造：`app/main.py` 中的标准库 logger 改为 `from groot_plugin_sdk import get_logger; log = get_logger(__name__)`。未改造的插件仍能加载，其经标准 `logging` 输出的日志同样被统一处理器接管并按插件归属，不出现两种格式；改造范围由插件工程自行完成。

## 三、方案选型

### 3.1 方案 A（采用）：SDK 输出结构化行，宿主解析并入日志流

SDK 处理器输出带前缀的 JSON 行，宿主解析后以真实级别、插件名与字段写入宿主日志流。

- 插件日志与宿主日志是一条流，`groot tail`、日志文件轮转、级别过滤全部直接复用
- 结构化字段与精确级别可保留
- 单插件级别只需在宿主转发时旁路宿主级别门槛，不引入新的运行时机制
- 代价：SDK 与宿主之间存在一行 JSON 的编码/解析约定，需要两侧同步演进；SDK 与宿主随二进制一起发布，版本握手已有，代价可控

### 3.2 方案 B（未采用）：文本行约定，宿主解析前缀

每行形如 `[info][word-count] message`，宿主按约定拆分级别与插件名。

- 实现更薄，无需 JSON 编码
- 消息含换行、方括号或插件名样式内容时解析易错，无法携带结构化字段，后续加字段需要改约定；而结构化字段是插件排障的主要需求之一

### 3.3 方案 C（未采用）：插件自写日志文件

SDK 内置文件 handler 与轮转，各插件写各自的日志文件。

- 插件侧自治，宿主无需解析
- 日志脱离宿主日志流：`groot tail`、日志文件轮转、统一保留策略都不可用，排查一次请求需要跨多处，与“统一日志”的目标相反

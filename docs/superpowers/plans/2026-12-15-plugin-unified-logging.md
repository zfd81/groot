# Python 插件统一日志 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 Python 插件提供统一日志：SDK 的 `get_logger` 输出结构化日志行，宿主按真实级别、插件归属与结构化字段并入宿主日志流；级别在 `plugins/plugin.yaml` 一处配置，支持单插件覆盖。

**Architecture:** SDK 新增 `groot_plugin_sdk.log`，用安装在根 logger 上的处理器把记录编码为 `GROOT_PLUGIN_LOG {json}` 单行写入 stdout，启动器在请求、startup/shutdown 与插件导入期间维护 `current_plugin` 上下文。宿主的 supervisor 扫描协程识别该前缀，用 `logger.LogPlugin`（按 debug 级别构建的旁路 logger）转发，避免宿主级别门槛吞掉单插件 debug。`plugin.yaml` 的 `logging.level`/`logging.plugins` 由 Go 侧解析后经环境变量传入共享 Python 进程。

**Tech Stack:** Go 1.26 + go.uber.org/zap；Python 3.9+ 标准库 logging、FastAPI/uvicorn；pytest。

**Spec:** `docs/superpowers/specs/2026-12-15-plugin-unified-logging-design.md`

## Global Constraints

- 所有开发直接在 `master` 工作区进行；禁止创建分支或 worktree。
- 禁止 git 提交：每个任务末尾的“快照”步骤用悬空对象记录工作区状态，不触碰 HEAD、索引与分支：
  ```bash
  tmp_index=$(mktemp) && rm -f "$tmp_index"
  GIT_INDEX_FILE="$tmp_index" git read-tree HEAD
  GIT_INDEX_FILE="$tmp_index" git add -A
  tree=$(GIT_INDEX_FILE="$tmp_index" git write-tree)
  git commit-tree "$tree" -p HEAD -m "snapshot: <任务名>"
  rm -f "$tmp_index"
  ```
- 版本号：`internal/plugin/assets.go` 的 `SDKVersion` 与 `groot_plugin_sdk.SDK_VERSION` 必须同为 `1.1.0`。
- 精确常量：日志行前缀 `GROOT_PLUGIN_LOG `（含末尾空格）；环境变量 `GROOT_PLUGIN_LOG_LEVEL`、`GROOT_PLUGIN_LOG_LEVELS`、`GROOT_PLUGIN_LOG_FORMAT`；宿主日志字段 `plugin`、`plugin_logger`、`plugin_fields`、`plugin_pid`；配置键 `logging.level`、`logging.plugins`。
- 级别：配置值只接受 `debug`/`info`/`warn`/`error`，`warning` 是 `warn` 的别名，大小写不敏感；日志行的 `level` 保留 Python 的 `debug`/`info`/`warning`/`error`/`critical`。
- Python SDK 保持 Python 3.9 兼容：新模块必须有 `from __future__ import annotations`，避免运行时求值的 PEP 604 注解；不引入新依赖。
- Go 代码 `gofmt`；注释与文档用中文，沿用仓库现有风格。
- 不改 Web/API/前端；插件日志只进日志文件与 `groot tail`。
- `internal/` 改动必须有同目录 Go 单测；Python SDK 测试放 `tests/plugins/sdk/`。
- 运行 Python 测试：`tests/plugins/.venv/bin/pytest tests/plugins/sdk -v`；虚拟环境缺失时先执行
  `python3 -m venv tests/plugins/.venv && tests/plugins/.venv/bin/pip install -r tests/plugins/requirements.txt`。

## Review Focus

- 消息含换行、`%` 格式化参数或不可 JSON 序列化的 `extra` 值：日志仍是一条合法单行 JSON，字段完整（任务 1）。
- 结构化行被截断或 JSON 非法：宿主按原文转发、不丢行、不阻塞管道，就绪握手不受影响（任务 6）。
- 单插件配置 `debug` 而宿主 `logging.level` 为 `info`：该插件 debug 仍出现在宿主日志（任务 3 旁路 + 任务 5 传递）。
- 插件目录名带连字符（`word-count` ↔ 模块名 `word_count`）以及请求上下文中的第三方 logger：归属仍正确（任务 1、2）。
- `warning`/`critical` 的级别映射，以及阈值 `error` 时 `warning` 被丢弃（任务 1、6）。

---

### Task 1: SDK 日志模块

**Files:**
- Create: `internal/plugin/sdk/groot_plugin_sdk/log.py`
- Modify: `internal/plugin/sdk/groot_plugin_sdk/__init__.py`
- Test: `tests/plugins/sdk/test_log.py`

**Interfaces:**
- Produces（`groot_plugin_sdk.log` 内）：
  - `LOG_PREFIX = "GROOT_PLUGIN_LOG "`
  - `ENV_LEVEL = "GROOT_PLUGIN_LOG_LEVEL"`、`ENV_LEVELS = "GROOT_PLUGIN_LOG_LEVELS"`、`ENV_FORMAT = "GROOT_PLUGIN_LOG_FORMAT"`
  - `current_plugin: ContextVar[Optional[str]]`，默认 `None`
  - `configure(names: list[str]) -> None`：读环境变量、建立模块名映射、安装处理器、设置根级别；可重复调用
  - `get_logger(name: str) -> logging.Logger`
  - `_reset() -> None`：仅测试使用，撤销 `configure` 的处理器与根级别
- Produces（包根）：`from .log import get_logger`，并加入 `__all__`
- 处理器类 `PluginLogHandler(logging.Handler)`，模块级单例由 `configure` 安装。

- [ ] **Step 1: 写失败测试**

创建 `tests/plugins/sdk/test_log.py`：

```python
"""SDK 统一日志测试：行格式、级别、插件归属与字段。"""

import json
import logging
from pathlib import Path

import pytest

from groot_plugin_sdk import get_logger
from groot_plugin_sdk import log as sdk_log

PREFIX = "GROOT_PLUGIN_LOG "


@pytest.fixture(autouse=True)
def _clean_state():
    sdk_log._reset()
    yield
    sdk_log._reset()


def _lines(capsys):
    return [ln for ln in capsys.readouterr().out.splitlines() if ln.startswith(PREFIX)]


def _payload(line):
    return json.loads(line[len(PREFIX):])


def test_json_line_has_plugin_logger_message_and_fields(monkeypatch, capsys):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_FORMAT", "json")
    monkeypatch.setenv("GROOT_PLUGIN_LOG_LEVEL", "info")
    sdk_log.configure(["word-count"])

    get_logger("groot_plugins.word_count.app.main").info(
        "处理完成", extra={"words": 128, "path": Path("/tmp/a")}
    )

    payload = _payload(_lines(capsys)[0])
    assert payload == {
        "level": "info",
        "plugin": "word-count",
        "logger": "app.main",
        "message": "处理完成",
        "fields": {"words": 128, "path": "/tmp/a"},
    }


def test_default_level_filters_lower_records(monkeypatch, capsys):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_FORMAT", "json")
    monkeypatch.setenv("GROOT_PLUGIN_LOG_LEVEL", "error")
    sdk_log.configure(["word-count"])

    log = get_logger("groot_plugins.word_count.app.main")
    log.debug("不可见")
    log.warning("不可见警告")
    log.error("可见")

    assert [p["message"] for p in map(_payload, _lines(capsys))] == ["可见"]


def test_formatting_and_newlines_stay_single_json_line(monkeypatch, capsys):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_FORMAT", "json")
    sdk_log.configure(["word-count"])

    get_logger("groot_plugins.word_count.app.main").info("第一行 %s\n第二行", "参数")

    lines = _lines(capsys)
    assert len(lines) == 1
    assert _payload(lines[0])["message"] == "第一行 参数\n第二行"


def test_plugin_override_allows_debug(monkeypatch, capsys):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_FORMAT", "json")
    monkeypatch.setenv("GROOT_PLUGIN_LOG_LEVEL", "info")
    monkeypatch.setenv("GROOT_PLUGIN_LOG_LEVELS", '{"word-count": "debug"}')
    sdk_log.configure(["word-count", "asr-router"])

    get_logger("groot_plugins.word_count.app.main").debug("插件调试")
    get_logger("groot_plugins.asr_router.app.main").debug("别的插件调试")

    assert [p["message"] for p in map(_payload, _lines(capsys))] == ["插件调试"]


def test_contextvar_attributes_third_party_logger(monkeypatch, capsys):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_FORMAT", "json")
    monkeypatch.setenv("GROOT_PLUGIN_LOG_LEVELS", '{"word-count": "debug"}')
    sdk_log.configure(["word-count"])

    token = sdk_log.current_plugin.set("word-count")
    try:
        get_logger("httpx").debug("请求上下文里的第三方日志")
    finally:
        sdk_log.current_plugin.reset(token)

    payload = _payload(_lines(capsys)[0])
    assert payload["plugin"] == "word-count"
    assert payload["logger"] == "httpx"


def test_unresolved_logger_stays_notset(monkeypatch):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_LEVEL", "info")
    sdk_log.configure(["word-count"])

    assert get_logger("some_lib").level == logging.NOTSET


def test_exception_appends_traceback_and_keeps_single_line(monkeypatch, capsys):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_FORMAT", "json")
    sdk_log.configure(["word-count"])
    log = get_logger("groot_plugins.word_count.app.main")

    try:
        raise ValueError("坏输入")
    except ValueError:
        log.exception("处理失败")

    lines = _lines(capsys)
    assert len(lines) == 1
    payload = _payload(lines[0])
    assert payload["message"].startswith("处理失败")
    assert "ValueError: 坏输入" in payload["message"]


def test_text_format(monkeypatch, capsys):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_FORMAT", "text")
    sdk_log.configure(["word-count"])

    get_logger("groot_plugins.word_count.app.main").info("文本模式", extra={"k": "v"})

    out = capsys.readouterr().out
    assert PREFIX not in out
    assert "INFO [word-count] app.main: 文本模式 k=v" in out


def test_level_aliases(monkeypatch, capsys):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_FORMAT", "json")
    monkeypatch.setenv("GROOT_PLUGIN_LOG_LEVEL", "WARNING")
    sdk_log.configure(["word-count"])

    log = get_logger("groot_plugins.word_count.app.main")
    log.info("被过滤")
    log.warning("保留")

    assert [p["level"] for p in map(_payload, _lines(capsys))] == ["warning"]


def test_configure_is_repeatable(monkeypatch, capsys):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_FORMAT", "json")
    sdk_log.configure(["word-count"])
    sdk_log.configure(["word-count"])

    get_logger("groot_plugins.word_count.app.main").info("只输出一次")

    assert len(_lines(capsys)) == 1


def test_get_logger_without_configure_uses_env_level(monkeypatch):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_LEVEL", "debug")

    log = get_logger("groot_plugins.word_count.app.main")

    assert log.level == logging.DEBUG
    assert not any(isinstance(h, sdk_log.PluginLogHandler) for h in logging.getLogger().handlers)
```

- [ ] **Step 2: 运行测试确认失败**

Run: `tests/plugins/.venv/bin/pytest tests/plugins/sdk/test_log.py -v`
Expected: FAIL，`groot_plugin_sdk` 无法导入 `log` / `get_logger`。

- [ ] **Step 3: 实现 `log.py` 并导出 `get_logger`**

`internal/plugin/sdk/groot_plugin_sdk/log.py` 的要求：

- 模块开头 `from __future__ import annotations`，只依赖标准库（`contextvars`、`json`、`logging`、`os`、`sys`、`typing`）。
- 级别表 `{"debug": DEBUG, "info": INFO, "warn": WARNING, "warning": WARNING, "error": ERROR, "critical": CRITICAL}`；配置级别（`GROOT_PLUGIN_LOG_LEVEL`、覆盖表）只接受 debug/info/warn/warning/error，非法值忽略并回退默认（级别）或跳过该项（覆盖）。
- `configure(names)`：
  - `_module_plugin`：对每个插件名 `n` 建键 `"groot_plugins." + n.replace("-", "_")` → `n`。
  - `_plugin_levels`：覆盖表中的插件名 → 级别数字。
  - 默认级别取 `ENV_LEVEL`，缺失取 `INFO`；格式取 `ENV_FORMAT`，仅 `json` 触发结构化，其余为文本。
  - 首次配置时保存根 logger 原级别；移除根上已有处理器，安装单个 `PluginLogHandler`；根级别设为「默认级别与所有覆盖级别中的最小值」。
  - 可重复调用：先移除本模块安装的旧处理器再安装新的。
- `PluginLogHandler.emit(record)`：
  - 归属 `_resolve_plugin(record.name)`：先精确匹配插件名；再按 `_module_plugin` 最长前缀（等于或后接 `.`）匹配；否则取 `current_plugin.get()`。
  - 级别：无归属用默认级别，有归属用覆盖或默认；`record.levelno` 低于阈值直接返回。
  - `message = record.getMessage()`；`record.exc_info` 存在时追加 `"\n" + logging.Formatter().formatException(record.exc_info)`。
  - `logger` 字段：命中模块前缀时去掉 `"<前缀>."`；否则为 `record.name`。
  - `fields`：`record.__dict__` 中不属于 `logging.makeLogRecord({}).__dict__`、也不是 `message`/`asctime`、且不以 `_` 开头的键；为空时省略。
  - json 模式写 `LOG_PREFIX + json.dumps(payload, ensure_ascii=False, default=str) + "\n"`；文本模式写 `f"{self.formatTime(record, '%Y-%m-%d %H:%M:%S')},{int(record.msecs):03d} {record.levelname} [{plugin or '-'}] {record.name}: {message}"`，`fields` 按 ` k=v` 追加。写后 flush；`emit` 内异常交给 `self.handleError(record)`，不向调用方抛出。
- `get_logger(name)`：
  - `logger = logging.getLogger(name)`。
  - 已 `configure` 且能解析到插件：`logger.setLevel(该插件生效级别)`；解析不到时保持 `NOTSET`。
  - 未 `configure`：`logger.setLevel(ENV_LEVEL 对应级别，默认 INFO)`，不安装处理器。
- `_reset()`：移除本模块处理器、还原保存的根级别、清空映射、`_configured = False`。

`__init__.py` 增加 `from .log import get_logger`，`__all__` 加入 `"get_logger"`。

- [ ] **Step 4: 运行测试确认通过**

Run: `tests/plugins/.venv/bin/pytest tests/plugins/sdk/test_log.py -v`
Expected: 11 passed。

- [ ] **Step 5: 快照**

按 Global Constraints 的快照命令执行，消息为 `snapshot: SDK 日志模块`。

---

### Task 2: 启动器接入与 SDK 版本

**Files:**
- Modify: `internal/plugin/sdk/groot_plugin_sdk/launcher.py`
- Modify: `internal/plugin/sdk/groot_plugin_sdk/__init__.py`（`SDK_VERSION = "1.1.0"`）
- Modify: `internal/plugin/assets.go:13`（`SDKVersion = "1.1.0"`）
- Modify: `internal/plugin/manager_test.go:23-24`、`internal/plugin/supervisor_test.go:21,548`（就绪行里的 `"1.0.0"` 改为 `"1.1.0"`）
- Modify: `tests/plugins/sdk/test_launcher.py:167`（`GROOT_LOG_LEVEL` → `GROOT_PLUGIN_LOG_LEVEL`）
- Create: `tests/plugins/sdk/fixtures/plugin_log/app/__init__.py`、`app/main.py`、`requirements.txt`
- Test: `tests/plugins/sdk/test_log.py`（追加集成测试）

**Interfaces:**
- Consumes：任务 1 的 `configure(names)`、`get_logger(name)`、`current_plugin`。
- Produces：启动器在 `main()` 中于 `read_handshake` 之后、`build_app` 之前调用 `configure(names)`；`load_plugin`、`_ready_gate`、lifespan 的 startup/shutdown 期间设置 `current_plugin`。

- [ ] **Step 1: 写失败测试与 fixture**

`tests/plugins/sdk/fixtures/plugin_log/requirements.txt`：`# 测试 fixture：无额外业务依赖。`
`tests/plugins/sdk/fixtures/plugin_log/app/__init__.py`：`"""plugin_log 插件包。"""`
`tests/plugins/sdk/fixtures/plugin_log/app/main.py`：

```python
"""测试插件 plugin_log：输出带插件归属的日志。"""

from groot_plugin_sdk import get_logger

log = get_logger(__name__)
helper_log = get_logger("plugin_helper")

METHODS = ["POST"]
log.info("模块导入")


async def startup() -> None:
    helper_log.info("插件启动")


async def shutdown() -> None:
    log.info("插件停止")


async def handle() -> dict:
    log.debug("调试消息", extra={"n": 1})
    helper_log.info("辅助日志")
    return {"ok": True}
```

在 `tests/plugins/sdk/test_log.py` 追加（文件顶部补充 `from fastapi.testclient import TestClient`、`from groot_plugin_sdk.launcher import build_app`，并定义 `FIXTURES = Path(__file__).parent / "fixtures"`、`TOKEN_HEADERS = {"X-Groot-Internal-Token": "test-token"}`）：

```python
def test_launcher_attributes_request_and_startup_logs(monkeypatch, capsys):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_FORMAT", "json")
    monkeypatch.setenv("GROOT_PLUGIN_LOG_LEVELS", '{"plugin_log": "debug"}')
    sdk_log.configure(["plugin_log"])

    app, results = build_app(FIXTURES, ["plugin_log"], "test-token")
    with TestClient(app, headers=TOKEN_HEADERS) as client:
        assert client.post("/plugin_log").status_code == 200

    payloads = [_payload(line) for line in _lines(capsys)]
    by_message = {p["message"]: p for p in payloads}
    assert results["plugin_log"] == "ok"
    assert by_message["模块导入"]["plugin"] == "plugin_log"      # 导入期归属
    assert by_message["插件启动"]["plugin"] == "plugin_log"      # startup 上下文
    assert by_message["辅助日志"]["plugin"] == "plugin_log"      # 请求上下文 + 非命名空间 logger
    assert by_message["调试消息"]["level"] == "debug"            # 单插件覆盖
```

- [ ] **Step 2: 运行测试确认失败**

Run: `tests/plugins/.venv/bin/pytest tests/plugins/sdk/test_log.py::test_launcher_attributes_request_and_startup_logs -v`
Expected: FAIL（`configure` 未接入或日志无插件字段）。

- [ ] **Step 3: 接入启动器并升版本**

`launcher.py`：
- 删除 `_configure_logging()`，改为 `from .log import configure, current_plugin`。
- `main()`：`_configure_stdout()` 之后先 `token, names = read_handshake(...)`，再 `configure(names)`，最后 `build_app(...)`。
- `load_plugin()`：包住 `spec.loader.exec_module(app_module)` 与 `importlib.import_module(f"{app_name}.main")` 的整个过程，前后 `token = current_plugin.set(name)` / `finally: current_plugin.reset(token)`。
- `_ready_gate(plugin)` 的 `require_ready`：进入时执行 `current_plugin.set(plugin.name)`（请求任务内生效即可，无需复位）。
- `_make_lifespan`：每个插件 startup 与 shutdown 调用前后 `set` / `reset`（异常路径也要 reset）。
- 文件顶部原 `log = logging.getLogger(__name__)` 保留。

版本：`SDK_VERSION = "1.1.0"`；`assets.go` 的 `SDKVersion = "1.1.0"`；更新 `manager_test.go`、`supervisor_test.go` 中就绪行的 sdk 字段；`test_launcher.py` 的 `_child_env()` 改设 `GROOT_PLUGIN_LOG_LEVEL`。

- [ ] **Step 4: 运行测试确认通过**

Run: `tests/plugins/.venv/bin/pytest tests/plugins/sdk -v`
Expected: 全部通过。
Run: `go test ./internal/plugin/... -count=1`
Expected: 通过（版本号已同步）。

- [ ] **Step 5: 快照**

按 Global Constraints 的命令执行，消息为 `snapshot: 启动器接入与 SDK 版本`。

---

### Task 3: 宿主日志包 `LogPlugin` 旁路

**Files:**
- Modify: `internal/logger/logger.go`
- Test: `internal/logger/logger_test.go`

**Interfaces:**
- Produces：`func (l *Logger) LogPlugin(level zapcore.Level, msg string, fields ...zap.Field)`，使用与主 logger 相同输出/格式、但按 `DebugLevel` 构建的 `raw` logger；`Logger` 增加未导出字段 `raw *zap.Logger`。
- Consumes：现有 `config.LoggingConfig`。

- [ ] **Step 1: 写失败测试**

在 `logger_test.go` 增加（补充导入 `io`、`os`、`strings`、`go.uber.org/zap`；`zapcore` 与 `config` 已导入）：

```go
func TestLogger_LogPluginBypassesHostLevel(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("创建管道失败: %v", err)
	}
	old := os.Stdout
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = old })

	l := New(config.LoggingConfig{Level: "error", Format: "json", Output: []string{"stdout"}})
	l.Info("宿主 info 应被过滤")
	l.LogPlugin(zapcore.DebugLevel, "插件 debug 保留", zap.String("plugin", "word-count"))
	if err := l.Sync(); err != nil {
		t.Fatalf("Sync 失败: %v", err)
	}
	w.Close()

	data, _ := io.ReadAll(r)
	out := string(data)
	if strings.Contains(out, "宿主 info 应被过滤") {
		t.Errorf("宿主级别应过滤 info，输出: %s", out)
	}
	if !strings.Contains(out, "插件 debug 保留") || !strings.Contains(out, `"level":"debug"`) {
		t.Errorf("插件 debug 未被旁路写出，输出: %s", out)
	}
	if !strings.Contains(out, `"plugin":"word-count"`) {
		t.Errorf("插件字段丢失，输出: %s", out)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/logger/ -run TestLogger_LogPluginBypassesHostLevel -v`
Expected: FAIL，`l.LogPlugin undefined`。

- [ ] **Step 3: 实现旁路 logger**

`logger.go`：
- 抽出 `func buildZap(cfg config.LoggingConfig, min zapcore.Level) *zap.Logger`，内容即现有 `New` 中的 encoder/cores/Tee/`zap.New(combined, zap.AddCaller(), zap.AddCallerSkip(1))`，各 core 使用 `min` 而非 `getLevel(cfg.Level)`。
- `New` 返回 `&Logger{zap: buildZap(cfg, getLevel(cfg.Level)), raw: buildZap(cfg, zapcore.DebugLevel), config: cfg}`。
- `NewNop`：`&Logger{zap: zap.NewNop(), raw: zap.NewNop()}`。
- `With`：同时派生 `zap` 与 `raw`（`raw` 为 nil 时以 `zap.NewNop()` 兜底）。
- `NewObserved`：`z` 同时赋给 `zap` 与 `raw`。
- `LogPlugin` 实现：`if l.raw == nil { return }; l.raw.Log(level, msg, fields...)`。方法注释说明它只用于插件日志转发，不受宿主日志级别限制。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/logger/ -count=1 -v`
Expected: 全部通过。

- [ ] **Step 5: 快照**

消息 `snapshot: 插件日志旁路`。

---

### Task 4: `plugin.yaml` 日志配置解析与校验

**Files:**
- Modify: `internal/plugin/config.go`
- Test: `internal/plugin/config_test.go`

**Interfaces:**
- Produces：
  - `type LoggingConfig struct { Level string; Plugins map[string]string }`
  - `GlobalConfig.Logging LoggingConfig `yaml:"logging"``
  - `func normalizeLogLevel(value string) (string, bool)`：debug/info/warn/warning/error（大小写不敏感）→ 规范名 `debug/info/warn/error`；空串与未知值返回 `("", false)`
- `DefaultGlobalConfig()` 返回 `Logging: LoggingConfig{Plugins: map[string]string{}}`。

- [ ] **Step 1: 写失败测试**

在 `config_test.go` 增加：

```go
func TestLoadGlobalConfig_Logging(t *testing.T) {
	path := writeConfig(t, "logging:\n  level: DEBUG\n  plugins:\n    word-count: warning\n")
	cfg, err := LoadGlobalConfig(path)
	if err != nil {
		t.Fatalf("合法配置不应报错: %v", err)
	}
	if cfg.Logging.Level != "debug" {
		t.Errorf("Logging.Level = %q, want debug", cfg.Logging.Level)
	}
	if cfg.Logging.Plugins["word-count"] != "warn" {
		t.Errorf("Logging.Plugins[word-count] = %q, want warn", cfg.Logging.Plugins["word-count"])
	}
}

func TestLoadGlobalConfig_LoggingInvalidLevel(t *testing.T) {
	path := writeConfig(t, "logging:\n  level: verbose\n")
	cfg, err := LoadGlobalConfig(path)
	if err == nil {
		t.Fatal("非法级别应报错")
	}
	if !reflect.DeepEqual(cfg, DefaultGlobalConfig()) {
		t.Errorf("非法配置应返回默认值, got %+v", cfg)
	}
}

func TestLoadGlobalConfig_LoggingInvalidPluginLevel(t *testing.T) {
	path := writeConfig(t, "logging:\n  plugins:\n    word-count: silent\n")
	if _, err := LoadGlobalConfig(path); err == nil {
		t.Fatal("非法单插件级别应报错")
	}
}

func TestLoadGlobalConfig_LoggingDefaults(t *testing.T) {
	cfg, err := LoadGlobalConfig(filepath.Join(t.TempDir(), "missing.yaml"))
	if err != nil {
		t.Fatalf("缺省配置不应报错: %v", err)
	}
	if cfg.Logging.Level != "" {
		t.Errorf("Logging.Level = %q, want 空（继承宿主）", cfg.Logging.Level)
	}
	if cfg.Logging.Plugins == nil || len(cfg.Logging.Plugins) != 0 {
		t.Errorf("Logging.Plugins = %#v, want 非 nil 空 map", cfg.Logging.Plugins)
	}
}

func TestLoadGlobalConfig_LoggingNilPluginsMap(t *testing.T) {
	cfg, err := LoadGlobalConfig(writeConfig(t, "logging:\n  plugins:\n"))
	if err != nil {
		t.Fatalf("显式空 plugins 不应报错: %v", err)
	}
	if cfg.Logging.Plugins == nil {
		t.Error("Logging.Plugins 应为非 nil 空 map")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/plugin/ -run TestLoadGlobalConfig_Logging -v`
Expected: FAIL，`cfg.Logging` 不存在 / 编译失败。

- [ ] **Step 3: 实现配置结构与校验**

`config.go`：按 Interfaces 增加结构、默认值与校验。`LoadGlobalConfig` 解码后：
- `cfg.Logging.Plugins == nil` → 置空 map。
- `cfg.Logging.Level != ""` 时规范化，失败返回默认配置与 `fmt.Errorf("全局配置 %s 无效: logging.level ...", path)`。
- 逐项规范化 `cfg.Logging.Plugins`（空值与未知值都算非法），失败返回错误，报错信息带键名。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/plugin/ -run 'TestLoadGlobalConfig|TestDefaultGlobalConfig' -count=1 -v`
Expected: 通过，含既有配置测试。

- [ ] **Step 5: 快照**

消息 `snapshot: plugin.yaml 日志配置`。

---

### Task 5: 生效级别传入子进程

**Files:**
- Modify: `internal/plugin/manager.go:176-206`
- Modify: `internal/plugin/supervisor.go`（`supervisorConfig`、`launchSpec`、`runOnce`、`childEnv`）
- Test: `internal/plugin/manager_test.go`、`internal/plugin/supervisor_test.go`

**Interfaces:**
- Produces：
  - `supervisorConfig.LogLevels map[string]string`
  - `launchSpec.LogLevels map[string]string`
  - `func childEnv(sdkPath, logLevel string, logLevels map[string]string) []string`（替换现有两参签名）
  - Manager 解析默认级别：`plugin.yaml logging.level` → `Options.LogLevel` → `"info"`。
- 子进程环境固定包含 `GROOT_PLUGIN_LOG_LEVEL`、`GROOT_PLUGIN_LOG_LEVELS`（JSON，空为 `{}`）、`GROOT_PLUGIN_LOG_FORMAT=json`，并丢弃从父进程继承的同名变量与 `GROOT_LOG_LEVEL`。

- [ ] **Step 1: 写失败测试**

`supervisor_test.go` 增加：

```go
func TestChildEnv_PluginLogging(t *testing.T) {
	t.Setenv("GROOT_PLUGIN_LOG_LEVEL", "inherited")
	env := childEnv("/sdk", "debug", map[string]string{"word-count": "warn"})

	counts := map[string]int{}
	values := map[string]string{}
	for _, kv := range env {
		key, value, _ := strings.Cut(kv, "=")
		counts[key]++
		values[key] = value
	}
	if counts["GROOT_PLUGIN_LOG_LEVEL"] != 1 {
		t.Errorf("GROOT_PLUGIN_LOG_LEVEL 出现 %d 次, want 1", counts["GROOT_PLUGIN_LOG_LEVEL"])
	}
	if values["GROOT_PLUGIN_LOG_LEVEL"] != "debug" {
		t.Errorf("GROOT_PLUGIN_LOG_LEVEL = %q, want debug", values["GROOT_PLUGIN_LOG_LEVEL"])
	}
	if values["GROOT_PLUGIN_LOG_LEVELS"] != `{"word-count":"warn"}` {
		t.Errorf("GROOT_PLUGIN_LOG_LEVELS = %q", values["GROOT_PLUGIN_LOG_LEVELS"])
	}
	if values["GROOT_PLUGIN_LOG_FORMAT"] != "json" {
		t.Errorf("GROOT_PLUGIN_LOG_FORMAT = %q, want json", values["GROOT_PLUGIN_LOG_FORMAT"])
	}
	if got := childEnv("/sdk", "info", nil); !slices.Contains(got, "GROOT_PLUGIN_LOG_LEVELS={}") {
		t.Error("nil 覆盖映射应序列化为 {}", got)
	}
}

func TestManager_PluginLogLevelPropagation(t *testing.T) {
	home, pluginsDir := newTestHome(t, map[string][]string{"asr-router": validPluginFiles})
	writeFakeInterpreter(t, pluginsDir)
	writePluginYAML(t, pluginsDir, "logging:\n  level: debug\n  plugins:\n    asr-router: warn\n")

	proc := readyHoldingProcess(205, managerReadySingle)
	runner := &fakeRunner{spawn: func(int) (childProcess, error) { return proc, nil }}
	m := newManagerWithRunner(managerOptions(home), runner)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	defer m.Stop(ctx)

	waitFor(t, 2*time.Second, "进程进入 running", func() bool {
		return m.Status().Process.Status == "running"
	})
	if m.sup.cfg.LogLevel != "debug" {
		t.Errorf("supervisor LogLevel = %q, want debug", m.sup.cfg.LogLevel)
	}
	if m.sup.cfg.LogLevels["asr-router"] != "warn" {
		t.Errorf("supervisor LogLevels = %#v, want asr-router=warn", m.sup.cfg.LogLevels)
	}
}
```

`TestManager_PluginLogLevelPropagation` 放在 `manager_test.go`。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/plugin/ -run 'TestChildEnv_PluginLogging|TestManager_PluginLogLevelPropagation' -v`
Expected: FAIL（签名不匹配 / 字段不存在）。

- [ ] **Step 3: 实现传递**

- `Manager.Start` 在创建 supervisor 前计算默认级别（配置 → `Options.LogLevel` → `"info"`），传 `LogLevel` 与 `LogLevels: m.cfg.Logging.Plugins`。
- `supervisorConfig`/`launchSpec` 增加 `LogLevels`；`runOnce` 透传；`childEnv` 改为三参，按 Interfaces 生成环境：映射为空或 nil 时 `GROOT_PLUGIN_LOG_LEVELS` 写 `{}`，否则 `json.Marshal` 后写入；父进程同名变量在循环中跳过，并同时跳过 `GROOT_LOG_LEVEL`。
- 更新 `childEnv` 的唯一调用点。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/plugin/ -count=1`
Expected: 全部通过。

- [ ] **Step 5: 快照**

消息 `snapshot: 插件日志级别传递`。

---

### Task 6: 宿主解析并转发结构化日志行

**Files:**
- Modify: `internal/plugin/supervisor.go`（`pumpStdout` 及新增解析函数）
- Test: `internal/plugin/supervisor_test.go`

**Interfaces:**
- Consumes：任务 3 的 `(*logger.Logger).LogPlugin(level zapcore.Level, msg string, fields ...zap.Field)`。
- Produces：
  - `const pluginLogPrefix = "GROOT_PLUGIN_LOG "`
  - `type pluginLogMessage struct { Level string; Plugin string; Logger string; Message string; Fields map[string]any }`（JSON 标签 `level`/`plugin`/`logger`/`message`/`fields`）
  - `func parsePluginLog(line string) (pluginLogMessage, bool)`
  - `func pluginLogLevel(level string) zapcore.Level`：debug→Debug、warn/warning→Warn、error/critical→Error、其余→Info
  - `func pluginLogFields(msg pluginLogMessage, pid int) []zap.Field`：非空 `plugin`→`zap.String("plugin", ...)`、非空 `logger`→`zap.String("plugin_logger", ...)`、非空 `fields`→`zap.Any("plugin_fields", ...)`，末尾 `zap.Int("plugin_pid", pid)`。

- [ ] **Step 1: 写失败测试**

在 `supervisor_test.go` 增加（补充导入 `go.uber.org/zap/zaptest/observer`；`zapcore`、`strings`、`io`、`time`、`context` 已导入）：

```go
// linesThenReadyProcess 先写若干行 stdout，再写就绪行，随后保持运行。
func linesThenReadyProcess(pid int, lines []string, ready string) *fakeProcess {
	p := newFakeProcess(pid)
	go func() {
		for _, line := range lines {
			_, _ = io.WriteString(p.stdoutW, line+"\n")
		}
		_, _ = io.WriteString(p.stdoutW, ready+"\n")
		select {
		case <-p.killCh:
		case <-p.stdinClosed:
		}
		p.finish(nil)
	}()
	return p
}

func TestSupervisor_ForwardsPluginLog(t *testing.T) {
	appLog, observed := logger.NewObserved()
	runner := &fakeRunner{spawn: func(int) (childProcess, error) {
		return linesThenReadyProcess(300, []string{
			`GROOT_PLUGIN_LOG {"level":"debug","plugin":"word-count","logger":"app.main","message":"调试","fields":{"k":"v"}}`,
			`GROOT_PLUGIN_LOG {"level":"warning","plugin":"word-count","message":"警告"}`,
			`GROOT_PLUGIN_LOG {"level":"critical","plugin":"word-count","message":"严重"}`,
			`GROOT_PLUGIN_LOG 不是 JSON`,
			`plain stdout line`,
		}, readyLine), nil
	}}
	cfg := testSupervisorConfig(t, runner)
	cfg.Log = appLog
	s := newSupervisor(cfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.run(ctx)
	t.Cleanup(func() { s.stop() })

	waitFor(t, 2*time.Second, "日志全部转发", func() bool { return observed.Len() >= 5 })
	waitFor(t, 2*time.Second, "就绪行仍被解析", func() bool {
		return s.snapshot().Status == "running"
	})

	find := func(msg string) observer.LoggedEntry {
		for _, e := range observed.All() {
			if e.Message == msg {
				return e
			}
		}
		t.Fatalf("未找到日志 %q: %+v", msg, observed.All())
		return observer.LoggedEntry{}
	}

	debug := find("调试")
	if debug.Level != zapcore.DebugLevel {
		t.Errorf("调试 level = %v, want debug", debug.Level)
	}
	ctxMap := debug.ContextMap()
	if ctxMap["plugin"] != "word-count" || ctxMap["plugin_logger"] != "app.main" {
		t.Errorf("插件字段 = %#v", ctxMap)
	}
	if fields, ok := ctxMap["plugin_fields"].(map[string]any); !ok || fields["k"] != "v" {
		t.Errorf("plugin_fields = %#v", ctxMap["plugin_fields"])
	}
	if _, ok := ctxMap["plugin_pid"]; !ok {
		t.Error("缺少 plugin_pid")
	}
	if got := find("警告").Level; got != zapcore.WarnLevel {
		t.Errorf("warning level = %v, want warn", got)
	}
	if got := find("严重").Level; got != zapcore.ErrorLevel {
		t.Errorf("critical level = %v, want error", got)
	}
	if got := find("GROOT_PLUGIN_LOG 不是 JSON").Level; got != zapcore.InfoLevel {
		t.Errorf("非法 JSON 应按原文 info 转发, got %v", got)
	}
	if got := find("plain stdout line").Level; got != zapcore.InfoLevel {
		t.Errorf("普通 stdout 行应 info 转发, got %v", got)
	}
}
```

再增加超长结构化行测试：

```go
func TestSupervisor_OversizedPluginLogFallsBackToRaw(t *testing.T) {
	appLog, observed := logger.NewObserved()
	line := "GROOT_PLUGIN_LOG " + strings.Repeat("x", 2<<20)
	runner := &fakeRunner{spawn: func(int) (childProcess, error) {
		return linesThenReadyProcess(301, []string{line}, readyLine), nil
	}}
	cfg := testSupervisorConfig(t, runner)
	cfg.Log = appLog
	s := newSupervisor(cfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.run(ctx)
	t.Cleanup(func() { s.stop() })

	waitFor(t, 2*time.Second, "超长行被转发", func() bool { return observed.Len() >= 1 })
	waitFor(t, 2*time.Second, "进程仍就绪", func() bool { return s.snapshot().Status == "running" })
	if got := observed.All()[0].Level; got != zapcore.InfoLevel {
		t.Errorf("超长结构化行应按原文 info 转发, got %v", got)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/plugin/ -run 'TestSupervisor_ForwardsPluginLog|TestSupervisor_OversizedPluginLog' -v`
Expected: FAIL（结构化行目前按 info 原文转发，级别/字段断言失败）。

- [ ] **Step 3: 实现解析与转发**

`supervisor.go`：
- 增加 `pluginLogPrefix`、`pluginLogMessage`、`parsePluginLog`、`pluginLogLevel`、`pluginLogFields`（按 Interfaces）。
- `pumpStdout` 回调：就绪行判断后，若 `strings.HasPrefix(line, pluginLogPrefix)` 且 `parsePluginLog` 成功，调用
  `s.log.LogPlugin(pluginLogLevel(msg.Level), msg.Message, pluginLogFields(msg, child.Pid())...)` 并返回；解析失败与无前缀行走现有 `s.log.Info(line, zap.Int("plugin_pid", child.Pid()))`。
- 引入 `go.uber.org/zap/zapcore` 导入。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/plugin/ -count=1`
Expected: 全部通过。

- [ ] **Step 5: 快照**

消息 `snapshot: 宿主转发插件日志`。

---

### Task 7: 模板与文档

**Files:**
- Modify: `internal/plugin/template/_template/app/main.py`
- Modify: `internal/plugin/template/plugin.yaml`
- Modify: `internal/plugin/assets_test.go`（精确期望字符串与模板断言）
- Modify: `README.md`（7.8 插件章节）
- Modify: `docs/plugin-development.md`（日志章节与全部示例）

**Interfaces:**
- Consumes：`from groot_plugin_sdk import get_logger`。

- [ ] **Step 1: 先改测试期望（失败）**

`assets_test.go`：
- `TestTemplateMain` 的 `want` 列表加入 `"from groot_plugin_sdk import get_logger"` 与 `"get_logger(__name__)"`。
- `TestEnsureLayout`（内含 `wantYAML`）的期望字符串追加（与模板逐字一致）：
  ```
  "# logging:\n" +
  "#   level: info          # 所有插件默认日志级别：debug/info/warn/error；缺省跟随 bootstrap.yaml 的 logging.level\n" +
  "#   plugins:             # 单插件覆盖，键为插件目录名\n" +
  "#     asr-router: debug\n"
  ```

Run: `go test ./internal/plugin/ -run 'TestTemplateMain|TestEnsureLayout' -v`
Expected: FAIL。

- [ ] **Step 2: 更新模板**

`_template/app/main.py`：用 `from groot_plugin_sdk import get_logger` 与 `log = get_logger(__name__)` 替换 `import logging` / `logging.getLogger(__name__)`，保留 `METHODS`、`startup`、`shutdown`、`handle` 结构。

`template/plugin.yaml`：在 `permission` 注释后追加：

```yaml
# logging:
#   level: info            # 所有插件默认日志级别：debug/info/warn/error；缺省跟随 bootstrap.yaml 的 logging.level
#   plugins:               # 单插件覆盖，键为插件目录名
#     asr-router: debug
```

- [ ] **Step 3: 运行测试确认通过**

Run: `go test ./internal/plugin/ -run 'TestTemplateMain|TestEnsureLayout|TestTemplate' -v`
Expected: 通过。

- [ ] **Step 4: 更新 README 与开发手册**

`README.md` 7.8 插件章节：
- 目录树中 `plugin.yaml` 注释补“日志级别”。
- 在「配置插件权限」之后新增「配置插件日志」：`logging.level`/`logging.plugins` 的 YAML 示例、级别取值与继承规则、重启生效；SDK 用法示例（`get_logger(__name__)`、`extra`、`log.exception`）；说明日志进入宿主日志文件与 `groot tail`，字段为 `plugin`/`plugin_logger`/`plugin_fields`，Web 会话日志面板不包含插件日志。

`docs/plugin-development.md`：
- 所有示例的 `import logging; log = logging.getLogger(__name__)` 改为 `from groot_plugin_sdk import get_logger; log = get_logger(__name__)`（已知位置：约 224、485、867 行及附近）。
- 新增「日志」小节：API、级别、`extra`、异常、`GROOT_PLUGIN_LOG_*` 环境变量的开发模式用法（开发模式不解析 `plugin.yaml`）、插件归属规则（模块名映射与上下文变量）、后台线程第三方库日志的归属限制。
- 发布前检查清单把日志条目改为“业务日志使用 `get_logger`，不自行配置根 logger 或 `basicConfig`”。

完成后运行 `grep -rn "logging.getLogger" docs/plugin-development.md internal/plugin/template`，期望只剩启动器自身的记录器或无输出。

- [ ] **Step 5: 复跑相关测试**

Run: `go test ./internal/plugin/ -count=1 && tests/plugins/.venv/bin/pytest tests/plugins/sdk -q`
Expected: 通过。

- [ ] **Step 6: 快照**

消息 `snapshot: 模板与文档`。

---

### Task 8: 完成前验证

**Files:** 无新增改动（只验证；发现问题回到对应任务修复后重跑）。

- [ ] **Step 1: 格式与构建**

Run: `gofmt -l internal/plugin internal/logger`
Expected: 无输出。
Run: `go build -o dist/groot ./cmd/groot`
Expected: 成功。

- [ ] **Step 2: Go 单测**

Run: `go test ./internal/plugin/... ./internal/logger/... -count=1`
Expected: 全部通过。

- [ ] **Step 3: Python SDK 单测**

Run: `tests/plugins/.venv/bin/pytest tests/plugins/sdk -v`
Expected: 全部通过。

- [ ] **Step 4: 常量一致性检查**

Run:
```bash
grep -rn '"1\.0\.0"' internal/plugin --include='*.go'
grep -rn 'GROOT_LOG_LEVEL\b' internal tests --include='*.go' --include='*.py'
```
Expected: 第一条无输出；第二条只允许出现在与迁移无关的历史文档中，代码与测试无输出。

- [ ] **Step 5: 最终快照**

消息 `snapshot: 插件统一日志完成`。

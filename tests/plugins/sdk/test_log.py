"""SDK 统一日志测试：行格式、级别、插件归属与字段。"""

import json
import logging
from pathlib import Path

import pytest
from fastapi.testclient import TestClient

from groot_plugin_sdk import get_logger
from groot_plugin_sdk import log as sdk_log
from groot_plugin_sdk.launcher import build_app

PREFIX = "GROOT_PLUGIN_LOG "
FIXTURES = Path(__file__).parent / "fixtures"
TOKEN_HEADERS = {"X-Groot-Internal-Token": "test-token"}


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


def test_unattributed_record_omits_plugin_field(monkeypatch, capsys):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_FORMAT", "json")
    monkeypatch.setenv("GROOT_PLUGIN_LOG_LEVEL", "debug")
    sdk_log.configure(["word-count"])

    get_logger("some_lib").debug("未归属日志")

    payload = _payload(_lines(capsys)[0])
    assert "plugin" not in payload
    assert payload["logger"] == "some_lib"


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


def test_root_level_is_minimum_of_default_and_overrides(monkeypatch):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_LEVEL", "warning")
    monkeypatch.setenv("GROOT_PLUGIN_LOG_LEVELS", '{"word-count": "debug", "asr-router": "error"}')
    sdk_log.configure(["word-count", "asr-router"])

    # 根级别必须低到能放行所有插件中最宽松的级别，最终过滤由各插件生效级别完成。
    assert logging.getLogger().level == logging.DEBUG


def test_critical_maps_to_critical_json_level(monkeypatch, capsys):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_FORMAT", "json")
    monkeypatch.setenv("GROOT_PLUGIN_LOG_LEVEL", "debug")
    sdk_log.configure(["word-count"])

    get_logger("groot_plugins.word_count.app.main").critical("严重故障")

    assert _payload(_lines(capsys)[0])["level"] == "critical"


def test_fields_omitted_without_extra(monkeypatch, capsys):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_FORMAT", "json")
    sdk_log.configure(["word-count"])

    get_logger("groot_plugins.word_count.app.main").info("无附加字段")

    assert "fields" not in _payload(_lines(capsys)[0])


def test_invalid_level_values_fall_back(monkeypatch, capsys):
    monkeypatch.setenv("GROOT_PLUGIN_LOG_FORMAT", "json")
    monkeypatch.setenv("GROOT_PLUGIN_LOG_LEVEL", "verbose")
    monkeypatch.setenv("GROOT_PLUGIN_LOG_LEVELS", '{"word-count": "loud", "asr-router": "debug"}')
    sdk_log.configure(["word-count", "asr-router"])

    word = get_logger("groot_plugins.word_count.app.main")
    word.debug("按 info 过滤")
    word.info("可见")
    # 非法覆盖项被跳过，不影响其余合法覆盖。
    get_logger("groot_plugins.asr_router.app.main").debug("合法覆盖生效")

    assert [p["message"] for p in map(_payload, _lines(capsys))] == ["可见", "合法覆盖生效"]
    assert word.level == logging.INFO

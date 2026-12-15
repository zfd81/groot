"""SDK 统一日志：插件日志结构化输出到 stdout，由宿主转发。

约定：结构化行以 ``GROOT_PLUGIN_LOG `` 前缀开头，后接单行 JSON；
文本行不带前缀。插件通过 ``get_logger`` 获取 logger，插件名映射到
``groot_plugins.<插件名下划线形式>`` 命名空间。
"""

from __future__ import annotations

import contextvars
import json
import logging
import os
import sys
from typing import Any, Dict, List, Optional

# 结构化行前缀，宿主据此识别并转发。
LOG_PREFIX = "GROOT_PLUGIN_LOG "

# 环境变量：默认级别、按插件覆盖级别（JSON）、输出格式。
ENV_LEVEL = "GROOT_PLUGIN_LOG_LEVEL"
ENV_LEVELS = "GROOT_PLUGIN_LOG_LEVELS"
ENV_FORMAT = "GROOT_PLUGIN_LOG_FORMAT"

# 当前请求上下文所属插件；第三方日志据此归属。
current_plugin: contextvars.ContextVar[Optional[str]] = contextvars.ContextVar(
    "groot_plugin_current_plugin", default=None
)

# 级别名到数字的映射。
_LEVELS: Dict[str, int] = {
    "debug": logging.DEBUG,
    "info": logging.INFO,
    "warn": logging.WARNING,
    "warning": logging.WARNING,
    "error": logging.ERROR,
    "critical": logging.CRITICAL,
}

# 配置值允许的级别（不含 critical）。
_CONFIG_LEVELS = {"debug", "info", "warn", "warning", "error"}

# 模块名映射：logger 前缀 -> 插件名；覆盖表：插件名 -> 级别数字。
_module_plugin: Dict[str, str] = {}
_plugin_levels: Dict[str, int] = {}
_default_level: int = logging.INFO
_json_format: bool = False
_configured: bool = False
_saved_root_level: Optional[int] = None
# 首次 configure 时被移除的根处理器，_reset 时还原。
_saved_root_handlers: Optional[List[logging.Handler]] = None

# logging 内置字段，用于识别用户附加字段。
_BASELINE_KEYS = set(logging.makeLogRecord({}).__dict__)

# 文本时间与异常格式化。
_FORMATTER = logging.Formatter()


def _parse_config_level(value: Any) -> Optional[int]:
    """把配置中的级别名解析为数字；非法值返回 None。"""
    if not isinstance(value, str):
        return None
    key = value.strip().lower()
    if key in _CONFIG_LEVELS:
        return _LEVELS[key]
    return None


def _env_default_level() -> int:
    """从环境变量读取默认级别，缺失或非法时回退 INFO。"""
    return _parse_config_level(os.environ.get(ENV_LEVEL, "")) or logging.INFO


def _resolve_plugin(name: str) -> Optional[str]:
    """解析 logger 名称归属的插件：精确名、最长模块前缀、上下文插件。"""
    for plugin in _module_plugin.values():
        if name == plugin:
            return plugin
    best_prefix: Optional[str] = None
    best_plugin: Optional[str] = None
    for prefix, plugin in _module_plugin.items():
        if name == prefix or name.startswith(prefix + "."):
            if best_prefix is None or len(prefix) > len(best_prefix):
                best_prefix = prefix
                best_plugin = plugin
    if best_plugin is not None:
        return best_plugin
    return current_plugin.get()


def _display_logger(name: str) -> str:
    """去掉命中模块前缀后的 logger 名；否则原样返回。"""
    best_prefix: Optional[str] = None
    for prefix in _module_plugin:
        if name.startswith(prefix + "."):
            if best_prefix is None or len(prefix) > len(best_prefix):
                best_prefix = prefix
    if best_prefix is not None:
        return name[len(best_prefix) + 1:]
    return name


def _effective_level(plugin: Optional[str]) -> int:
    """插件生效级别：有覆盖用覆盖，否则用默认。"""
    if plugin is not None:
        return _plugin_levels.get(plugin, _default_level)
    return _default_level


def _extract_fields(record: logging.LogRecord) -> Dict[str, Any]:
    """提取用户通过 extra 附加的字段，排除内置字段与下划线开头键。"""
    fields: Dict[str, Any] = {}
    for key, value in record.__dict__.items():
        if key in _BASELINE_KEYS or key in ("message", "asctime") or key.startswith("_"):
            continue
        fields[key] = value
    return fields


class PluginLogHandler(logging.Handler):
    """把日志写成单行结构化（json）或文本行，输出到 stdout。"""

    def emit(self, record: logging.LogRecord) -> None:
        try:
            plugin = _resolve_plugin(record.name)
            if record.levelno < _effective_level(plugin):
                return
            message = record.getMessage()
            if record.exc_info:
                message = message + "\n" + _FORMATTER.formatException(record.exc_info)
            fields = _extract_fields(record)
            logger_name = _display_logger(record.name)

            if _json_format:
                payload: Dict[str, Any] = {
                    "level": record.levelname.lower(),
                    "logger": logger_name,
                    "message": message,
                }
                if plugin is not None:
                    payload["plugin"] = plugin
                if fields:
                    payload["fields"] = fields
                line = LOG_PREFIX + json.dumps(payload, ensure_ascii=False, default=str) + "\n"
            else:
                timestamp = _FORMATTER.formatTime(record, "%Y-%m-%d %H:%M:%S")
                line = (
                    f"{timestamp},{int(record.msecs):03d} {record.levelname} "
                    f"[{plugin or '-'}] {logger_name}: {message}"
                )
                for key, value in fields.items():
                    line += f" {key}={value}"
                line += "\n"

            sys.stdout.write(line)
            sys.stdout.flush()
        except Exception:  # noqa: BLE001 - 日志失败不得影响业务
            self.handleError(record)


def configure(names: List[str]) -> None:
    """按插件列表与环境变量安装统一日志处理器；可重复调用。"""
    global _default_level, _json_format, _configured, _saved_root_level, _saved_root_handlers

    _module_plugin.clear()
    for name in names:
        _module_plugin["groot_plugins." + name.replace("-", "_")] = name

    _plugin_levels.clear()
    raw_levels = os.environ.get(ENV_LEVELS, "")
    if raw_levels:
        try:
            parsed_levels = json.loads(raw_levels)
        except ValueError:
            parsed_levels = {}
        if isinstance(parsed_levels, dict):
            for plugin_name, level_value in parsed_levels.items():
                level = _parse_config_level(level_value)
                if level is not None:
                    _plugin_levels[str(plugin_name)] = level

    _default_level = _env_default_level()
    _json_format = os.environ.get(ENV_FORMAT, "").strip().lower() == "json"

    root = logging.getLogger()
    if not _configured:
        # 首次配置：保存根级别与已有处理器，清空处理器。
        _saved_root_level = root.level
        _saved_root_handlers = list(root.handlers)
        for handler in list(root.handlers):
            root.removeHandler(handler)
    else:
        # 重复配置：只移除本模块安装的旧处理器。
        for handler in list(root.handlers):
            if isinstance(handler, PluginLogHandler):
                root.removeHandler(handler)

    root.addHandler(PluginLogHandler())
    root.setLevel(min([_default_level] + list(_plugin_levels.values())))
    _configured = True


def get_logger(name: str) -> logging.Logger:
    """获取 logger；已配置且能解析插件时套用该插件生效级别。"""
    logger = logging.getLogger(name)
    if _configured:
        plugin = _resolve_plugin(name)
        if plugin is not None:
            logger.setLevel(_effective_level(plugin))
    else:
        logger.setLevel(_env_default_level())
    return logger


def _reset() -> None:
    """仅测试使用：撤销 configure 的处理器与根级别，清空映射。"""
    global _configured, _saved_root_level, _saved_root_handlers

    root = logging.getLogger()
    for handler in list(root.handlers):
        if isinstance(handler, PluginLogHandler):
            root.removeHandler(handler)
    if _configured and _saved_root_level is not None:
        root.setLevel(_saved_root_level)
    if _configured and _saved_root_handlers is not None:
        # 还原首次 configure 时移除的根处理器，已存在的处理器不重复添加。
        for handler in _saved_root_handlers:
            if handler not in root.handlers:
                root.addHandler(handler)
    _module_plugin.clear()
    _plugin_levels.clear()
    _saved_root_level = None
    _saved_root_handlers = None
    _configured = False

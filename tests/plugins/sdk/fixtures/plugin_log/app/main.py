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

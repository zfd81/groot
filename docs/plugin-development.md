# Groot Python 插件开发手册

面向插件开发者。本文介绍如何创建一个由 Groot 托管的 Python 插件：准备开发环境、编写处理函数、安装依赖、调试、测试和发布。

这是面向插件开发的设计与操作参考，不是新用户手册；用户使用入口仍统一维护在仓库根目录 `README.md`。

插件使用者需要的安装说明和接口调用方式见 [README 第 7.8 节](../README.md#78-python-插件---插件托管与-pluginsname)。

> 本文描述当前版本的插件能力：一个插件对应一个精确 HTTP 路径。流式响应可以使用 SSE 等方式；目前不支持 WebSocket。

## 目录

- [一、插件是什么](#一插件是什么)
- [二、开发环境与目录契约](#二开发环境与目录契约)
- [三、创建第一个插件](#三创建第一个插件)
- [四、插件入口契约](#四插件入口契约)
- [五、请求参数与响应](#五请求参数与响应)
- [六、身份、权限与错误](#六身份权限与错误)
- [七、完整示例：word-count](#七完整示例word-count)
- [八、模型与其他重资源](#八模型与其他重资源)
- [九、流式响应（SSE）](#九流式响应sse)
- [十、调试与状态检查](#十调试与状态检查)
- [十一、插件单元测试](#十一插件单元测试)
- [十二、客户端调用](#十二客户端调用)
- [十三、配置参考](#十三配置参考)
- [十四、常见故障排查](#十四常见故障排查)
- [十五、发布前检查清单](#十五发布前检查清单)

## 一、插件是什么

一个插件是位于 `{GROOT_HOME}/plugins/<插件名>/` 的 Python 包，对外暴露一个 HTTP 端点。插件适合托管依赖 Python 生态的能力，例如语音、视觉、文本模型推理和复杂数据处理。

Groot 与插件进程的职责如下：

| 组件 | 职责 |
|---|---|
| Groot 宿主 | 发现插件、拉起和监督进程、鉴权、限流、权限点校验、反向代理、故障重启、状态展示 |
| `groot_plugin_sdk` | 启动 uvicorn、加载插件、校验内部令牌、注册 FastAPI 路由、转换错误信封、提供 `/healthz` |
| 插件 | 加载业务资源、处理请求、返回响应或抛出业务错误 |
| 调用方 | 使用 Groot 地址和 API Key（或 Web 会话）访问 `/plugins/<插件名>` |

调用链如下：

```text
客户端
  │ POST /plugins/word-count?max_items=20
  │ Authorization: Bearer <API Key>
  ▼
Groot：API Key / Web 会话 → 权限点 → 限流
  │ POST /word-count?max_items=20
  │ X-Groot-Internal-Token、X-Groot-Caller 等内部头
  ▼
共享 Python 进程 → groot_plugins.word_count.app.main.handle
```

每个 Groot 实例拥有独立的 Python 插件进程。所有插件共享这一个进程和一个 `.venv`，插件之间不是进程隔离的。Python 端口只监听 `127.0.0.1`，只对 Groot 开放；客户端不得、也不需要直接连接它。

## 二、开发环境与目录契约

### 2.1 准备 GROOT_HOME

本手册假设：

- 已安装 Groot，`groot` 命令可用；源码开发时可将 `groot` 替换为 `./dist/groot`。
- 以下示例假设 Groot 监听 `http://localhost:8080`；请按实际服务地址修改。
- 已在 Groot Web 界面创建 API Key。

以下命令适用于 Linux/macOS 的 bash/zsh，均从 Groot 仓库根目录执行。`GROOT_HOME` 未设置时默认是 `~/.groot`；如果 Groot 使用了其他 home 参数，这里也必须使用同一路径：

```bash
export GROOT_HOME="${GROOT_HOME:-$HOME/.groot}"
export PLUGINS_DIR="${GROOT_HOME}/plugins"
export GROOT_BASE_URL="http://localhost:8080"
# 推荐下面的 read 交互方式；如使用 export，请替换为你的 API Key，勿提交到仓库
# export GROOT_API_KEY="替换为 Web 界面创建的 API Key"
```

这些仅仅是 shell 变量。`GROOT_API_KEY` 保存在 shell 环境中，不要写入插件代码或提交到仓库；推荐使用下面的 `read`，避免 Key 出现在 shell 历史中：

```bash
read -rsp "Groot API Key: " GROOT_API_KEY
export GROOT_API_KEY
printf '\n'
```

Windows 下将 `bin/python`、`bin/pip` 分别替换为 `Scripts\python.exe`、`Scripts\pip.exe`。PowerShell 中使用 `$env:GROOT_HOME\plugins`；也可安装 Git Bash/WSL 后直接执行本文命令。

### 2.2 初始化环境

只需执行一次：

```bash
groot plugins init
```

需要指定解释器时：

```bash
groot plugins init --py /usr/local/bin/python3.12
```

解释器要求 Python 3.9+；具体业务依赖可能要求更高版本，例如 `asr-router` 的 MLX 依赖要求 3.10+。`groot plugins init` 自动生成目录与全注释配置模板，现有内容不覆盖。基础依赖安装失败也应以命令输出为准补装，不要认为返回成功就一定完成了全部依赖安装：

```bash
"$PLUGINS_DIR/.venv/bin/python" -m pip install -r "$PLUGINS_DIR/requirements.txt"
"$PLUGINS_DIR/.venv/bin/python" --version
```

验证基础依赖确实可导入：

```bash
"$PLUGINS_DIR/.venv/bin/python" -c 'import fastapi, uvicorn, multipart; print(fastapi.__version__, uvicorn.__version__)'
```

初始化后目录为：

```text
$GROOT_HOME/plugins/
├── plugin.yaml               # 启动超时、首字节超时、插件权限点
├── requirements.txt           # 共享的基础依赖
├── .venv/                     # 所有插件共用的 Python 环境
├── .sdk/                      # Groot 启动时解压的 SDK 版本目录
├── _template/                 # 新插件模板
│   ├── requirements.txt
│   └── app/
│       ├── __init__.py
│       └── main.py
└── <插件名>/
    ├── requirements.txt       # 只列该插件的业务依赖
    ├── app/
    │   ├── __init__.py
    │   ├── main.py            # 必需入口
    │   └── ...                # 可选内部模块
    └── models/                # 可选模型权重；不进入仓库
```

## 三、创建第一个插件

复制模板（模板中已有最小可运行的 `handle`）：

```bash
cp -R "$PLUGINS_DIR/_template" "$PLUGINS_DIR/word-count"
find "$PLUGINS_DIR/word-count" -maxdepth 3 -type f -print
```

插件目录名必须匹配 `[a-z0-9][a-z0-9_-]*`。目录必须是 `plugins` 的直接子目录，并同时包含以下三个文件：

```text
app/__init__.py
app/main.py
requirements.txt
```

`__init__.py` 可以为空。显式创建一个空文件：

```bash
: > "$PLUGINS_DIR/word-count/app/__init__.py"
```

macOS、Linux 上也可使用 `touch`；PowerShell 创建空文件可使用 `New-Item -ItemType File -Path "$env:PLUGINS_DIR\word-count\app\__init__.py"`，目录命名和模块契约保持一致。

必须遵守的命名与访问规则：

- `healthz` 保留给 SDK 健康端点，同名目录记为无效插件，不会成为业务插件。
- 插件只有 `/plugins/<插件名>` 一个精确路径；`/<插件名>/subpath` 不会被注册。
- HTTP 方法与业务参数由插件自己决定；不能写 `@app.get`、`@router.post` 或下级路径。
- 多个独立操作应分成多个插件；相关操作也可通过同一个请求体中的操作字段区分。
- 不要在插件目录创建 `.venv`，宿主只使用全局 `plugins/.venv`。
- `-` 与 `_` 换算后相同的名称会冲突；不要同时建立 `my-plugin` 和 `my_plugin`。

## 四、插件入口契约

`app/main.py` 支持四个顶层成员：`handle`、`METHODS`、`startup`、`shutdown`。

### 4.1 `handle`（必需）

`handle` 必须可调用，可以是同步函数或 `async def`。参数与返回值按 FastAPI 规则处理，不要包装成一个 FastAPI 应用。

```python
async def handle() -> dict:
    return {"ok": True}
```

也可使用同步函数：

```python
def handle() -> dict:
    return {"ok": True}
```

FastAPI 会把函数签名用于请求校验与响应序列化。因此建议显式声明参数类型，错误参数会在进入插件业务代码前返回标准 400 信封。

### 4.2 `METHODS`（可选）

缺省为 `["POST"]`。声明方法后，宿主层接受客户端请求，SDK 根据 `METHODS` 注册真实方法：

```python
METHODS = ["POST"]
```

只读查询可以使用：

```python
METHODS = ["GET"]


def handle(keyword: str = "") -> dict:
    return {"keyword": keyword}
```

不要声明 `OPTIONS`、`HEAD` 等只为了尝试让 WS 工作；当前插件框架不注册 WebSocket 路由。

### 4.3 `startup` 与 `shutdown`（可选）

二者的参数均为空，可以是同步函数或协程：

```python
import logging

log = logging.getLogger(__name__)
_resource = None


async def startup() -> None:
    global _resource
    _resource = {"status": "ready"}
    log.info("word-count 插件启动")


async def shutdown() -> None:
    global _resource
    _resource = None
    log.info("word-count 插件停止")
```

`startup` 在进程启动的 lifespan 阶段按插件名顺序执行；所有插件的启动总时间受 `startup_timeout` 约束。某插件抛出异常只将该插件标记为失败，不会阻止其余插件启动。

`shutdown` 按启动成功插件的逆序执行，应主动关闭文件、线程池、网络会话和模型后端。`shutdown` 抛错只记录日志。

## 五、请求参数与响应

### 5.1 查询参数和请求头

基本类型（`str`、`int`、`float`、`bool`）默认作为查询参数：

```python
from fastapi import Query


async def handle(
    keyword: str = Query(..., min_length=1),
    limit: int = Query(10, ge=1, le=100),
) -> dict:
    return {"keyword": keyword, "limit": limit}
```

需要自定义请求头，例如读取客户端业务头：

```python
from fastapi import Header


async def handle(request_tag: str = Header(default="")) -> dict:
    return {"request_tag": request_tag}
```

不要依赖客户端传入 `X-Groot-*`；宿主会剔除客户端提供的同名头，再注入自己的真实值。

### 5.2 JSON 请求体

使用 Pydantic 模型，而不是手工 `json.loads`：

```python
from typing import Optional

from pydantic import BaseModel, Field


class ProcessRequest(BaseModel):
    text: str = Field(min_length=1)
    uppercase: bool = False
    note: Optional[str] = None


async def handle(request: ProcessRequest) -> dict:
    return {
        "result": request.text.upper() if request.uppercase else request.text,
        "characters": len(request.text),
    }
```

请求体是 `application/json`；字段名沿用同一个 Go/JSON/Python 命名体系，不随意更换同义字段名称。

### 5.3 文件上传

创建一个只用于学习上传的插件：

```bash
test ! -e "$PLUGINS_DIR/debug-upload"
cp -R "$PLUGINS_DIR/_template" "$PLUGINS_DIR/debug-upload"
```

将 `$PLUGINS_DIR/debug-upload/app/main.py` 完整替换为：

```python
"""debug-upload：上传文件并返回文件元数据，不长期保存内容。"""

from __future__ import annotations

import logging

from fastapi import File, UploadFile

log = logging.getLogger(__name__)

METHODS = ["POST"]


async def startup() -> None:
    log.info("debug-upload 插件启动")


async def shutdown() -> None:
    log.info("debug-upload 插件停止")


async def handle(file: UploadFile = File(...)) -> dict:
    content = await file.read()
    return {
        "filename": file.filename,
        "content_type": file.content_type,
        "size": len(content),
    }
```

然后按第十节以 `--only debug-upload` 启动 dev 服务。在服务端实际输出的端口上调用：

```bash
printf 'Groot plugin\n' > tests/temp/upload-demo.txt
curl -sS -X POST "http://127.0.0.1:54321/debug-upload" \
  -F "file=@tests/temp/upload-demo.txt;type=text/plain"
```

`54321` 是示例端口，不要照抄成固定配置；dev 服务会自行选择端口并打印。文件路径必须是存在的本地文件。通过 Groot 调用时改为 `/plugins/debug-upload` 并携带 API Key。

通过 Groot 调用时，受统一 200 MiB 请求体上限约束。大文件不要无边界地 `await file.read()`；应校验 `file.size`（如果客户端声明）并限制实际读取大小。模型解码需要完整内容时，仍需要控制业务上的最大长度。

### 5.4 响应

| 返回形式 | 结果 |
|---|---|
| `dict` / 列表 | FastAPI JSON 响应，通常为 `application/json` |
| Pydantic 模型 | 按 JSON 响应序列化 |
| `str` / 标量 | 按 FastAPI 普通返回规则序列化；建议业务接口统一 dict |
| `Response` | 直接控制状态码、内容类型和响应体 |
| `StreamingResponse` | 以流方式发送迭代器或异步生成器的数据 |
| 抛出 `APIError` | SDK 生成与 Groot 一致的错误信封 |

纯文本示例：

```python
from fastapi import Response


def handle() -> Response:
    return Response(content="ready\n", media_type="text/plain")
```

下载文件示例：

```python
from fastapi import Response


def handle() -> Response:
    return Response(
        content=b"hello\n",
        media_type="application/octet-stream",
        headers={"Content-Disposition": 'attachment; filename="hello.txt"'},
    )
```

## 六、身份、权限与错误

### 6.1 获取调用方身份

只有需要身份时导入 SDK：

```python
from fastapi import Depends
from groot_plugin_sdk import GrootIdentity, groot_identity


async def handle(identity: GrootIdentity = Depends(groot_identity)) -> dict:
    return {
        "caller": identity.caller,
        "tenant_id": identity.tenant_id,
        "user_id": identity.user_id,
        "request_id": identity.request_id,
        "plugin": identity.plugin,
    }
```

`GrootIdentity` 字段为：

| 字段 | 来源 |
|---|---|
| `caller` | API Key 名称，Web 会话调用为 `web` |
| `tenant_id` | API Key 所属租户 |
| `user_id` | 外部调用方在 `user` 请求头中提供的合法标识，或 Web 用户 ID |
| `request_id` | Groot 每次请求生成的请求 ID |
| `plugin` | 当前插件名 |

dev 模式下没有宿主注入，因此这些值可能为空；不能用 dev 模式判断完整鉴权是否正确。

### 6.2 权限点

`plugin.yaml` 中未声明插件权限时使用 `all`。例如将 `word-count` 归入 `chat` 权限：

```yaml
permission:
  word-count: chat
```

`asr-router` 官方映射为 `chat`。可用权限点为：`chat`、`status`、`detail`、`history`、`delete`、`session`、`schedule`、`all`。

插件不应自行验签或查询 API Key。需要区分调用来源时使用 `identity.caller`。配置改动重启后生效。

### 6.3 业务错误

使用 SDK 的 `APIError`，不要混入另一套错误 JSON：

```python
from groot_plugin_sdk import APIError


async def handle(text: str) -> dict:
    if not text.strip():
        raise APIError(
            400,
            "text 不能全是空白字符",
            type="invalid_request_error",
            param="text",
            code="invalid_request",
        )
    return {"length": len(text)}
```

实际返回：

```json
{
  "error": {
    "message": "text 不能全是空白字符",
    "type": "invalid_request_error",
    "param": "text",
    "code": "invalid_request"
  }
}
```

常用错误语义：

- `400 invalid_request_error`：业务参数不合法。
- `404 invalid_request_error`：业务资源不存在，不要与插件路径不存在的 404 混淆。
- `409 invalid_request_error`：资源状态不允许当前操作。
- `503 api_error`，`code=plugin_unavailable`：插件需要的外部资源暂时不可用。
- 未捕获异常由 SDK 转为 `500 internal_error` 并记录堆栈，不应作为业务校验的正常返回方式。

## 七、完整示例：word-count

下面是一个不依赖模型、没有第三方业务依赖的插件。它演示 JSON 参数、调用方身份、启动资源和错误处理；每个文件均可直接保存使用。流式响应由下一节的独立 `word-stream` 示例演示。

### 7.1 创建文件

如果前面还没有复制模板：

```bash
cp -R "$PLUGINS_DIR/_template" "$PLUGINS_DIR/word-count"
```

将以下内容保存为 `$PLUGINS_DIR/word-count/app/main.py`。这段代码保持正式插件应有的写法，不在业务模块中修改 `sys.path` 或查找 SDK。第十节启动 dev 服务时会由命令行提供 SDK 路径，Groot 托管时宿主也会自动提供：

```python
"""word-count：统计英文单词并返回规范化结果。

本示例没有模型与业务第三方依赖，供学习和本地联调使用。
"""

from __future__ import annotations

import logging
import re
from collections import Counter

from fastapi import Depends
from pydantic import BaseModel, Field

from groot_plugin_sdk import APIError, GrootIdentity, groot_identity

log = logging.getLogger(__name__)

METHODS = ["POST"]
_WORD_RE = re.compile(r"[A-Za-z0-9]+(?:['-][A-Za-z0-9]+)*")
_started = False


class WordCountRequest(BaseModel):
    """客户端提交的文本与统计选项。"""

    text: str = Field(min_length=1, max_length=100_000)
    ignore_case: bool = True
    limit: int = Field(default=10, ge=1, le=100)


async def startup() -> None:
    global _started
    _started = True
    log.info("word-count 插件已启动")


async def shutdown() -> None:
    global _started
    _started = False
    log.info("word-count 插件已停止")


async def handle(
    request: WordCountRequest,
    identity: GrootIdentity = Depends(groot_identity),
) -> dict:
    """返回去重词数、总词数与按频率排序的前若干词。"""
    if not _started:
        raise APIError(503, "插件未就绪", type="api_error", code="plugin_unavailable")
    if not request.text.strip():
        raise APIError(
            400,
            "text 不能全是空白字符",
            type="invalid_request_error",
            param="text",
            code="invalid_request",
        )

    words = _WORD_RE.findall(request.text)
    if request.ignore_case:
        words = [word.lower() for word in words]
    counts = Counter(words)
    top = sorted(counts.items(), key=lambda item: (-item[1], item[0]))[: request.limit]
    return {
        "total_words": len(words),
        "unique_words": len(counts),
        "top_words": [{"word": word, "count": count} for word, count in top],
        "requested_by": identity.user_id,
    }
```

将 `requirements.txt` 写成：
```text
# word-count 不需要业务第三方依赖。
# fastapi、uvicorn、python-multipart 由上级 requirements.txt 提供。
```

当前示例不要求安装业务依赖；只要共享环境可用，就不需要在 `requirements.txt` 重复声明 FastAPI/Pydantic。

### 7.2 通过 Groot 启动

将上节示例保存后重启 Groot。随后调用：

```bash
curl -sS -X POST "$GROOT_BASE_URL/plugins/word-count" \
  -H "Authorization: Bearer $GROOT_API_KEY" \
  -H 'Content-Type: application/json' \
  --data '{"text":"Hello Groot, hello plugin!","limit":2}'
```

响应中的字段应包含：

```json
{
  "total_words": 4,
  "unique_words": 3,
  "top_words": [
    {"word": "hello", "count": 2},
    {"word": "groot", "count": 1}
  ],
  "requested_by": ""
}
```

`requested_by` 为空是因为未传 `user` 头；若插件有用户隔离需求，增加 `-H "user: demo-user"` 并按需校验空值。

## 八、模型与其他重资源

在模块导入阶段导入重库、加载模型会拖慢所有插件加载，并且会掩盖具体失败原因。资源集中在 `startup` 中加载和校验，业务逻辑在 `handle` 中只使用已加载对象。

可运行示例（纯 Python 模拟资源加载）：

```python
import threading
from pathlib import Path

from fastapi import Depends
from groot_plugin_sdk import APIError, GrootIdentity, groot_identity

_resource_lock = threading.Lock()
_resource = None


class DictionaryResource:
    """只在 startup 中创建一次；模型后端可以遵循同样接口。"""

    def __init__(self, resource_dir: Path) -> None:
        self.resource_dir = resource_dir
        if not resource_dir.is_dir():
            raise RuntimeError(f"资源目录不存在: {resource_dir}")

    def close(self) -> None:
        pass


def resources_dir() -> Path:
    return Path(__file__).resolve().parent.parent / "models"


async def startup() -> None:
    global _resource
    with _resource_lock:
        _resource = DictionaryResource(resources_dir())


async def shutdown() -> None:
    global _resource
    with _resource_lock:
        resource = _resource
        _resource = None
    if resource is not None:
        resource.close()


async def handle(identity: GrootIdentity = Depends(groot_identity)) -> dict:
    resource = _resource
    if resource is None:
        raise APIError(503, "模型资源未就绪", type="api_error", code="plugin_unavailable")
    return {"resource_dir": str(resource.resource_dir), "caller": identity.caller}
```

真实项目可参考仓库自带的 [`asr-router`](../plugins/asr-router/app/main.py)：模型后端在 `startup` 中加载，文件格式在读取前检查，CPU 密集推理使用 `asyncio.to_thread` 避免阻塞事件循环：

```python
import asyncio

# pcm 为已经完成解码与长度校验的输入。
results = await asyncio.to_thread(backend.detect, pcm)
```

必须注意：

- `asyncio.to_thread` 适合有界 CPU 工作，不等于任务可被立即取消；客户端断开后已进入线程的推理仍可能执行到结束。
- 同一进程所有插件共享 Python GIL 和 CPU，线程池也不能无限扩大。不要在每次请求中启动无上限线程或子进程。
- 模型版本与下载校验值写入插件文档；下载权重、安装业务依赖不能在每次请求中执行。
- 插件应通过 `__file__` 定位自身 `models/`，不要依赖进程 cwd。

## 九、流式响应（SSE）

### 9.1 当前能做什么

`handle` 可以直接返回 `StreamingResponse`。Groot 代理以流方式回写上游响应，不额外缓冲业务响应体。HTTP 响应采用 SSE、NDJSON 或分块二进制时，均使用同一个插件路径，不需要增加路由。

下面单独创建 `word-stream`，避免覆盖 word-count。0.1 秒间隔是为了便于观察逐条到达，实际业务不需要人为 sleep。

```bash
test ! -e "$PLUGINS_DIR/word-stream"
cp -R "$PLUGINS_DIR/_template" "$PLUGINS_DIR/word-stream"
```

将 `$PLUGINS_DIR/word-stream/app/main.py` 保存为：

```python
"""word-stream：逐词返回 text/event-stream 事件。"""

import asyncio
import json
from collections.abc import AsyncIterator

from fastapi import Query
from fastapi.responses import StreamingResponse

METHODS = ["GET"]


def _sse(event: str, data: dict) -> bytes:
    payload = json.dumps(data, ensure_ascii=False, separators=(",", ":"))
    return f"event: {event}\ndata: {payload}\n\n".encode("utf-8")


async def _events(words: list[str]) -> AsyncIterator[bytes]:
    for index, word in enumerate(words, start=1):
        yield _sse("word", {"index": index, "text": word})
        # 用于演示客户端可逐条收到事件；实际推理中替换为真实计算。
        await asyncio.sleep(0.1)
    yield _sse("done", {"count": len(words)})


async def handle(text: str = Query(..., min_length=1)) -> StreamingResponse:
    """将空格分隔的文本逐词推送，而不等待所有结果凑齐后返回。"""
    words = [word for word in text.split() if word]
    return StreamingResponse(
        _events(words),
        media_type="text/event-stream",
        headers={
            "Cache-Control": "no-cache",
            # 避免兼容反向代理额外缓冲 SSE；Groot 自身原本也不缓冲响应体。
            "X-Accel-Buffering": "no",
        },
    )
```

先按第十节启动 dev 服务，将 `--only word-count` 换成 `--only word-stream`。输出采用 `-N` 禁缓存和逐行查看，端口换成启动时实际打印的端口：

```bash
curl -N --get 'http://127.0.0.1:54321/word-stream' --data-urlencode 'text=one two three'
```

通过 Groot 调用：

```bash
curl -N --get "$GROOT_BASE_URL/plugins/word-stream" \
  -H "Authorization: Bearer $GROOT_API_KEY" \
  --data-urlencode 'text=one two three'
```

示例输出：

```text
event: word
data: {"index":1,"text":"one"}

event: word
data: {"index":2,"text":"two"}

event: word
data: {"index":3,"text":"three"}

event: done
data: {"count":3}
```

SSE 事件是 UTF-8 文本，二进制音频或大型分块应使用专用媒体类型及明确边界，不要把二进制强塞进 JSON。

### 9.2 长连接注意事项

- `request_timeout` 只限制收到上游响应头的等待时间；首个响应头到达之后，不因这个配置自动截断响应流。
- 插件要主动结束生成器，写完成事件或结束标记；不要让无意义的后台任务一直占用连接。
- 使用异步生成器时避免在事件循环中执行长时间同步推理。
- 客户端断开后的清理应依赖生成器取消和 `finally` 释放会话资源；若已把重计算放入线程，仍要认识到线程不能硬取消。
- SSE 是客户端连接到服务端的单向推送。它不能满足实时语音识别这类「持续上行音频，同时持续下行结果」的双向通信。
- 当前 SDK 没有 `handle_ws` 或 WebSocket 路由，宿主代理也不透传 Upgrade。不要通过 `headers={"Upgrade": "websocket"}`、`StreamingResponse` 或 POST 轮询尝试伪装 WebSocket。

## 十、调试与状态检查

### 10.1 用 Groot 完整联调（推荐）

这是验证明确生效配置、鉴权、权限、真实路径和宿主代理行为的唯一完整方式：

```bash
# 启动或重启已有 Groot 服务；不是在插件目录中另起一个 groot。
groot status
curl -sS "$GROOT_BASE_URL/web/health"
```

插件不是热加载的：新增、改名、修改代码或修改 `plugin.yaml` 后均应重启 Groot，再观察插件状态。 `/web/health` 是免登录端点，`checks.plugins` 包含进程和每个插件的状态。

```bash
curl -sS "$GROOT_BASE_URL/web/health" \
  | "$PLUGINS_DIR/.venv/bin/python" -m json.tool
```

没有有效插件或解释器缺失时 Python 进程可以不拉起，但 Groot 其他接口仍可使用；这不等于你的插件已经可用。

### 10.2 只用 SDK 调试插件

SDK 支持 dev 模式：扫描当前 plugins 根目录、只加载目标插件、跳过内部令牌校验。该模式**不覆盖 API Key、权限点、真实 `/plugins/<名>` 路径和 Groot 反向代理**。

在已经初始化并至少被 Groot 启动一次的布局中，SDK 位于 `.sdk/<版本>`。以下命令显式设置 `PYTHONPATH`，不依赖业务代码导入 SDK 的技巧；不要假定直接激活 `.venv` 就能导入 `groot_plugin_sdk`：

```bash
export SDK_DIR="$PLUGINS_DIR/.sdk/1.0.0"
test -f "$SDK_DIR/groot_plugin_sdk/launcher.py"
cd "$PLUGINS_DIR"
PYTHONPATH="$SDK_DIR" .venv/bin/python -m groot_plugin_sdk.launcher --dev --only word-count
```

若当前发布 SDK 版本不是 `1.0.0`，先确认 Groot 至少完成过一次插件进程启动，让 `.sdk` 中存在版本目录，然后使用实际目录名。以下命令假定只使用一个版本目录：

```bash
export SDK_DIR="$(find "$PLUGINS_DIR/.sdk" -mindepth 1 -maxdepth 1 -type d -print | sort | tail -1)"
test -f "$SDK_DIR/groot_plugin_sdk/launcher.py"
```

监听的临时端口会打印到 stderr，例如 `127.0.0.1:54321`。使用实际端口调用：

```bash
curl -sS -X POST 'http://127.0.0.1:54321/word-count' \
  -H 'Content-Type: application/json' \
  --data '{"text":"hello hello groot","limit":2}'
```

健康端点缺少 API Key 也可访问（仅限本地 debug 进程）：

```bash
curl -sS 'http://127.0.0.1:54321/healthz'
```

若尚未启动过 Groot、`.sdk` 下没有版本目录，可在 Groot 源码仓库中使用源码 SDK，模板必须已经复制到指定插件根目录：

```bash
cd "$PLUGINS_DIR"
PYTHONPATH="/absolute/path/to/groot/internal/plugin/sdk" \
  .venv/bin/python -m groot_plugin_sdk.launcher --dev --only word-count
```

不能把 dev 进程当作对外服务：它跳过内部令牌，且循环地址不对远程用户提供访问。

## 十一、插件单元测试

仓库内的插件源码放 `plugins/<插件名>/`，测试放 `tests/plugins/<插件名>/`；禁止把测试放进插件目录。运行命令统一为：

```bash
tests/plugins/.venv/bin/pytest tests/plugins -v
```

如果该环境尚未创建：

```bash
python3 -m venv tests/plugins/.venv
tests/plugins/.venv/bin/pip install -r tests/plugins/requirements.txt
```

测试的 `conftest.py` 自动注入 SDK 和仓库插件路径，无须设置 `PYTHONPATH`。单测应替换真正的模型后端，不下载模型、不依赖 GPU。

仓库开发时，把测试放在 `tests/plugins/word-count/test_main.py`。下面的完整示例使用仓库根目录定位测试插件和现有 SDK，不手动修改 `sys.path`：

目录示意：

```text
groot/
├── internal/plugin/sdk/groot_plugin_sdk/
├── plugins/word-count/              # 正式插件源码位于 plugins/
│   ├── app/__init__.py
│   ├── app/main.py
│   └── requirements.txt
└── tests/plugins/word-count/test_main.py
```

如果只测试已有的 `plugins/word-count/`，保留 `_PLUGIN_DIR = _REPO_ROOT / "plugins" / "word-count"` 即可。测试目标通过 `build_app` 注册，不需要启动真实 Groot 或 uvicorn。

```python
"""word-count 的最小单测示例；不启动真实 uvicorn。"""

from pathlib import Path

import pytest
from fastapi.testclient import TestClient

from groot_plugin_sdk.launcher import build_app

_REPO_ROOT = Path(__file__).resolve().parents[3]
_PLUGIN_DIR = _REPO_ROOT / "plugins" / "word-count"
TOKEN = "test-token"


@pytest.fixture
def client(tmp_path: Path):
    """使用临时插件根目录，只加载 word-count。"""
    plugins_root = tmp_path / "plugins"
    plugins_root.mkdir()
    (plugins_root / "word-count").symlink_to(_PLUGIN_DIR)
    app, _results = build_app(plugins_root, ["word-count"], TOKEN)
    with TestClient(app) as test_client:
        yield test_client


def test_handle_counts_words(client):
    response = client.post(
        "/word-count",
        headers={"X-Groot-Internal-Token": TOKEN},
        json={"text": "hello hello groot", "limit": 2},
    )
    assert response.status_code == 200
    body = response.json()
    assert body["total_words"] == 3
    assert body["top_words"][0] == {"word": "hello", "count": 2}


def test_internal_token_required(client):
    response = client.post("/word-count", json={"text": "hello"})
    assert response.status_code == 401
    assert response.json()["error"]["code"] == "invalid_api_key"


def test_blank_text_error_envelope(client):
    response = client.post(
        "/word-count",
        headers={"X-Groot-Internal-Token": TOKEN},
        json={"text": "   "},
    )
    assert response.status_code == 400
    body = response.json()
    assert body["error"]["param"] == "text"
    assert body["error"]["code"] == "invalid_request"


def test_empty_text_fails_fastapi_validation(client):
    response = client.post(
        "/word-count",
        headers={"X-Groot-Internal-Token": TOKEN},
        json={"text": ""},
    )
    assert response.status_code == 400
    assert response.json()["error"]["code"] == "invalid_request"
```

运行该文件：

```bash
tests/plugins/.venv/bin/pytest tests/plugins/word-count/test_main.py -v
```

如果新增的测试目录不在现有 `tests/plugins/conftest.py` 的插件导入配置覆盖范围内，应更新那一个共享 conftest 来添加插件路径，SDK 的现有条目保留，禁止改成另一套测试模式。共享 pytest 环境已经声明 fastapi、uvicorn、httpx 等基础测试依赖。

这是仓库内的正式测试位置，不是把测试放进 `{GROOT_HOME}/plugins`。仓库开发请遵循现有 `tests/plugins/conftest.py` 的导入规则，仿照 [`tests/plugins/asr-router/test_main.py`](../tests/plugins/asr-router/test_main.py)。

## 十二、客户端调用

以下客户端适用于宿主对外 HTTP 接口。SDK dev 进程只需要删除授权头、改成最下方的本地端口与直接插件地址。

### 12.1 Python JSON 调用

保存为可运行的 `call_word_count.py`，不要把 Key 硬编码：

```python
"""调用 word-count 插件；环境变量从当前 shell 读取。"""

import json
import os
from urllib.request import Request, urlopen

base_url = os.environ.get("GROOT_BASE_URL", "http://localhost:8080").rstrip("/")
api_key = os.environ["GROOT_API_KEY"]
payload = json.dumps({"text": "hello hello groot", "limit": 2}).encode("utf-8")
request = Request(
    f"{base_url}/plugins/word-count",
    data=payload,
    method="POST",
    headers={
        "Authorization": f"Bearer {api_key}",
        "Content-Type": "application/json",
    },
)
with urlopen(request, timeout=30) as response:
    print(json.load(response))
```

运行：

```bash
"$PLUGINS_DIR/.venv/bin/python" call_word_count.py
```

不需要第三方 HTTP 库。如果需要文件上传，可使用 curl 的 `-F`，避免自己拼装 multipart boundary。

### 12.2 Python SSE 调用

```python
"""消费 word-stream 的 SSE 事件。"""

import json
import os
from urllib.parse import urlencode
from urllib.request import Request, urlopen

base_url = os.environ.get("GROOT_BASE_URL", "http://localhost:8080").rstrip("/")
api_key = os.environ["GROOT_API_KEY"]
url = f"{base_url}/plugins/word-stream?{urlencode({'text': 'one two three'})}"
request = Request(url, headers={"Authorization": f"Bearer {api_key}"})
with urlopen(request, timeout=30) as response:
    if response.headers.get_content_type() != "text/event-stream":
        raise RuntimeError(f"预期 SSE，实际为 {response.headers.get('Content-Type')}")
    event = ""
    data_lines = []
    for raw_line in response:
        # 迭代原始响应会在读到一行后返回，避免 read() 等待整个流结束。
        line = raw_line.decode("utf-8").rstrip("\r\n")
        if not line:
            if data_lines:
                payload = json.loads("\n".join(data_lines))
                print(event or "message", payload, flush=True)
                if event == "done":
                    break
            event = ""
            data_lines = []
        elif line.startswith("event:"):
            event = line[len("event:") :].strip()
        elif line.startswith("data:"):
            data_lines.append(line[len("data:") :].lstrip())
```

收到 `done` 事件后结束读取，其他事件按业务协议处理。SSE 的多行 `data:` 应使用换行拼接；`event:` 与 `data:` 字段之间的空行表示一次完整事件结束。


### 12.3 文件调用

以 `asr-router` 为例（需要额外安装模型、依赖，并满足 Apple Silicon macOS 等平台约束）：

```bash
curl -sS -X POST "$GROOT_BASE_URL/plugins/asr-router" \
  -H "Authorization: Bearer $GROOT_API_KEY" \
  -F "file=@sample.wav"
```

将 `sample.wav` 换为实际存在的文件路径。如果音频为 `mp3`、`m4a` 或 `webm`，还要准备系统 `ffmpeg` 可执行程序。

## 十三、配置参考

`{GROOT_HOME}/plugins/plugin.yaml` 为所有插件共享的全局配置：

```yaml
startup_timeout: 180s
request_timeout: 120s
permission:
  asr-router: chat
  word-count: chat
```

| 字段 | 默认 | 含义 |
|---|---|---|
| `startup_timeout` | `180s` | 等待整个 Python 插件进程就绪的时间，覆盖全部插件 startup |
| `request_timeout` | `120s` | 宿主等待插件进程返回响应头的上限；收到头之后不再是整体传输时长上限 |
| `permission` | `{}` | 插件名 → 权限点，未声明为 `all` |

修改后重启生效。该配置不是插件私有配置文件；插件业务配置应放在插件自己的文件/资源中，并明确由插件读取。

关键错误映射：

| 场景 | 响应 |
|---|---|
| 插件不存在、无效、路径含下级段 | 404 `invalid_request` 信封 |
| 插件进程未就绪/重启中，或插件加载失败 | 503 `plugin_unavailable` |
| 连接上游失败 | 502 `upstream_error` |
| 等待上游响应头超时 | 504 `upstream_error` |
| 插件自身返回错误或方法不允许 | 状态与响应原样代理 |
| 请求体超过 Groot 上限 | 413 `file_too_large` |
| API Key 无效 | 401 `invalid_api_key` |
| 权限不足 | 403 `insufficient_permissions` |

## 十四、常见故障排查

按顺序检查，不要只看插件目录存在就认为插件已注册。

### 14.1 `/plugins/<名>` 返回 404

1. 是否拼错插件目录名或添加了子路径？正确是 `/plugins/word-count`，不是 `/plugins/word-count/run`。
2. 是否有 `app/__init__.py`、`app/main.py`、`requirements.txt`？
3. 插件名是否为小写、符合 `[a-z0-9][a-z0-9_-]*`，且没有 `healthz` 或名称重名问题？
4. 新增插件后是否重启了 Groot？
5. 查看 `/web/health` 的 `checks.plugins` 与 Groot 日志，确认是否标为 `invalid` 或 `failed`。

### 14.2 503 插件未就绪

- 先看 `/web/health`：`process` 是否正常，`plugins` 项是否含 `error`。
- 缺少 `.venv` 或基础依赖时，执行 `groot plugins init` 与共享 requirements 安装。
- 查看具体插件 `startup` 异常；单个插件加载失败不会阻止其他插件启动。
- 重资源加载过多可能影响全局 `startup_timeout`；不要盲目加大超时来掩盖模型路径错误。
- 模型目录必须由 `__file__` 相对定位，确保部署后仍存在。

### 14.3 SDK 导入失败

在 `groot plugins` shell 中，只有 `.venv` 激活，并不自动设置 `.sdk/<版本>` 的 `PYTHONPATH`。手动调试必须按第十节设置 `PYTHONPATH="$SDK_DIR"`。Groot 正式拉起进程时会自行设置，不要在插件中依赖 shell 的环境变量残留。

### 14.4 插件内部模块导入失败

使用相对导入：

```python
from .audio import decode_to_pcm
from .models import BusinessError
```

不要使用 `import app.audio` 或依赖将插件根目录加入 `PYTHONPATH`。真实包名是 `groot_plugins.<模块名>.app`，`main` 文件只是其中的一部分。

### 14.5 405 方法不允许

`METHODS` 要与实际调用一致。例如 `METHODS = ["GET"]` 的插件必须在 URL 中携带查询参数，`POST` JSON 请求不能期待 FastAPI 自动将它转换为允许的方法。

### 14.6 参数校验 400

签名中的 `...` 表示必填，`min_length`、`ge` 等限制由 FastAPI 校验。查看返回 `error.param` 和 `message`。对于 JSON 请求确认客户端发送了 `Content-Type: application/json`。

### 14.7 请求或响应看起来被卡住

- 命令行 SSE 用 `curl -N`，不要用会等完整响应的显示方式观察逐事件到达。
- 普通 Python 读取不要先 `response.read()`，SSE 可按行迭代。
- 认证必须在首次 HTTP 请求时已通过；如果是外部反向代理，检查代理的缓冲、超时和压缩配置。
- `asyncio.to_thread` 只能让事件循环继续运行，不能无限扩容推理并发。

### 14.8 不能建立 WebSocket

当前插件体系是 HTTP 请求-响应模型：SDK 只用 FastAPI HTTP API 路由暴露 `handle`，宿主代理剥离 Upgrade 相关逐跳头且不做 WS 隧道。若需求只是连续输出，改用 SSE；若要求持续双向消息，需要另行设计宿主、SDK、鉴权和连接生命周期支持，不是修改 `METHODS` 或返回流即可实现。

## 十五、发布前检查清单

- [ ] 目录和插件名符合约定，三个必需文件存在。
- [ ] `handle` 参数类型、必填项、限制与返回模型明确。
- [ ] `METHODS` 与实际接口一致。
- [ ] 重资源仅在 `startup` 创建，`shutdown` 释放；没有阻塞事件循环的无界任务。
- [ ] 内部模块使用相对导入，资源通过 `__file__` 定位。
- [ ] 业务错误使用 `APIError`；正常路径和失败路径都有测试。
- [ ] 需要身份时使用 `groot_identity`，没有自行验签或信任客户端内部头。
- [ ] 没有绑定端口、启动 uvicorn、操作 stdin 或实现 `/healthz`。
- [ ] 没有修改进程级环境、根 logger、信号处理器或共享目录。
- [ ] 业务依赖写进本插件 requirements，可与其他共享 `.venv` 插件共存。
- [ ] `plugin.yaml` 权限点与超时按需配置，没有不必要的 `all` 放宽。
- [ ] dev 模式验证后，又通过真实 Groot 验证了鉴权、代理与客户端行为。
- [ ] 流式接口验证了逐条读取、结束事件和异常清理；没有把 SSE 错当 WebSocket。
- [ ] 单元测试位于 `tests/plugins/<插件名>/` 并运行通过。
- [ ] 插件安装、模型准备、限制与调用示例写入插件 README 或相关用户手册章节。

---

相关实现与扩展阅读：

- [Groot 用户手册：Python 插件](../README.md#78-python-插件---插件托管与-pluginsname)
- [插件托管设计文档](./superpowers/specs/2026-11-23-python-plugin-hosting-design.md)
- [asr-router 插件](../plugins/asr-router/app/main.py)
- [asr-router 安装说明](../plugins/asr-router/README.md)

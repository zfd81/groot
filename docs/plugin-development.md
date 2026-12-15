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

解释器要求 Python 3.9+；具体业务依赖可能要求更高版本（例如 MLX 依赖要求 3.10+），以插件自己的 `requirements.txt` 为准。`groot plugins init` 自动生成目录与全注释配置模板，现有内容不覆盖。基础依赖安装失败也应以命令输出为准补装，不要认为返回成功就一定完成了全部依赖安装：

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
├── _template/                 # 手工复制用的模板副本；groot plugins create 使用内嵌模板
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

创建插件（生成的骨架中已有最小可运行的 `handle`）：

```bash
groot plugins create word-count
find "$PLUGINS_DIR/word-count" -maxdepth 3 -type f -print
```

`groot plugins create` 从二进制内嵌模板生成三个文件，创建前会校验名称，同名插件已存在时拒绝。手工复制 `_template/` 是备选方式，不要与 `groot plugins create` 同时执行（避免 `cp -R` 产生嵌套目录）。`_template/` 在首次由 `groot plugins init` 写入时与内嵌模板一致，升级后以 `create` 生成结果为准：

```bash
cp -R "$PLUGINS_DIR/_template" "$PLUGINS_DIR/word-count"
```

插件目录名必须匹配 `[a-z0-9][a-z0-9_-]*`。目录必须是 `plugins` 的直接子目录，并同时包含以下三个文件：

```text
app/__init__.py
app/main.py
requirements.txt
```

`create` 与模板都会生成 `__init__.py`，内容可以为空。自行手工搭建目录时，创建一个空文件即可：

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
from groot_plugin_sdk import get_logger

log = get_logger(__name__)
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

### 4.4 日志

插件日志统一通过 SDK 的 `get_logger` 获取记录器：

```python
from groot_plugin_sdk import get_logger

log = get_logger(__name__)
```

`get_logger` 返回标准库 `logging.Logger`，可正常使用 `debug`、`info`、`warning`/`warn`、`error`、`exception` 等方法。SDK 在进程启动时安装统一处理器：按生效级别过滤后，把每条日志写成单行结构化数据输出到 stdout，由宿主转发到 Groot 日志。

- 不要自行 `logging.getLogger(...)`、配置根 logger、调用 `logging.basicConfig` 或添加 handler：SDK 已安装处理器，重复配置会导致重复输出或丢失插件归属。
- 不要把业务日志直接 `print` 到 stdout；stdout 由 SDK 用于结构化日志与启动握手。
- 级别取值为 `debug`、`info`、`warn`、`error`（`warning` 为 `warn` 的别名）。托管时由 `plugin.yaml` 的 `logging.level`（缺省跟随宿主 `logging.level`，最终回退 `info`）与 `logging.plugins.<插件目录名>` 覆盖决定生效级别；低于生效级别的日志在插件进程内丢弃，不会写入宿主日志。修改配置后重启生效。
一个完整可运行的 `handle` 示例，含附加字段、`debug` 与异常日志：

```python
from fastapi import File, UploadFile

from groot_plugin_sdk import get_logger

log = get_logger(__name__)  # 模块级创建一次，日志自动归属本插件


async def handle(file: UploadFile = File(...)) -> dict:
    content = await file.read()
    # extra 中的字段随日志转发到宿主的 plugin_fields
    log.info("收到文件", extra={"file_name": file.filename, "size": len(content)})
    try:
        text = content.decode("utf-8")
    except UnicodeDecodeError:
        # exception 会把当前异常堆栈追加到消息，作为一条日志转发
        log.exception("文件不是 UTF-8 文本")
        raise
    lines = text.count("\n") + 1 if text else 0
    log.debug("解码完成", extra={"lines": lines})
    return {"file_name": file.filename, "bytes": len(content), "lines": lines}
```

`logging.LogRecord` 的任何属性都是保留名，`extra` 的键不能与它们冲突，否则标准库在写记录之前就抛出 `KeyError`（`Attempt to overwrite ... in LogRecord`）。常见保留名包括 `filename`、`module`、`name`、`levelname`、`args`、`message`、`asctime` 等；需要表达同样含义时换一个名字，例如用 `file_name` 代替 `filename`。以下划线开头的键会被忽略。

- 已知取舍：`plugin_fields` 中的数字经 JSON 往返后为浮点，超过 2^53 的整数会损失精度；需要精确大整数时请以字符串形式传入。

宿主日志条目带有 `plugin`（插件名）、`plugin_logger`（去掉 `groot_plugins.<模块>` 前缀后的记录器名，如 `app.main`）、`plugin_fields` 与 `plugin_pid`，可用 `groot tail` 查看。Web 会话日志面板按 `session_id` 过滤，插件日志不进入该面板。

插件归属规则：

- SDK 把 logger 名前缀 `groot_plugins.<插件目录名的下划线形式>` 映射到插件名，插件包内模块（如 `groot_plugins.word_count.app.main`）的日志自动归属该插件。
- 请求处理与 `startup`/`shutdown` 期间 SDK 会设置当前插件上下文，第三方库直接通过 `logging.getLogger` 输出的日志也归属当前插件。
- 新线程不会继承该上下文：请求结束后仍在运行的后台线程中，第三方库日志没有 `plugin` 字段，且只能按默认级别过滤。排查问题时应优先在请求链路内记录日志。

开发模式（`launcher --dev`）不解析 `plugin.yaml`，级别与输出格式由环境变量决定：

```bash
GROOT_PLUGIN_LOG_LEVEL=debug \
GROOT_PLUGIN_LOG_LEVELS='{"word-count":"debug"}' \
GROOT_PLUGIN_LOG_FORMAT=json \
PYTHONPATH="$SDK_DIR" .venv/bin/python -m groot_plugin_sdk.launcher --dev --only word-count
```

| 环境变量 | 说明 |
|---|---|
| `GROOT_PLUGIN_LOG_LEVEL` | 默认级别，缺省 `info` |
| `GROOT_PLUGIN_LOG_LEVELS` | JSON 对象，插件名 → 级别，覆盖默认级别 |
| `GROOT_PLUGIN_LOG_FORMAT` | 取值为 `json` 时输出 `GROOT_PLUGIN_LOG {...}` 结构化行；缺省为带时间戳的文本行 |

Groot 托管时由宿主写入这三个变量（格式固定为 `json`），父进程残留的同名变量会被丢弃。dev 模式的设置只影响当前 dev 进程，不代表托管环境的配置。

## 五、请求参数与响应

插件只有 `/plugins/<插件名>` 一个固定路径，没有 `{id}` 这类路径占位符，因此 `handle` 不会收到 path 参数。其余参数由 FastAPI 按函数签名从请求的不同**作用域**读取；响应也可以分别写进响应体、状态码、响应头和 Cookie。

### 5.1 参数从哪里来

HTTP 请求的参数分布在几个互不重叠的位置，这些位置就是参数的「作用域」。同一个名字出现在不同作用域时互不影响：查询串里可以有 `text`，JSON body 里也可以有 `text`，`handle` 按参数声明决定读哪一个。

| 作用域 | `handle` 中的声明 | 客户端传法 | 典型用途 |
|---|---|---|---|
| 查询串 query | `keyword: str`、`limit: int = 10` | `?keyword=...&limit=...` | 过滤条件、分页、开关 |
| 请求头 header | `tag: str = Header("")` | `-H "tag: ..."` | 链路标识、业务自定义头 |
| Cookie | `session_id: str = Cookie("")` | `-b "session_id=..."` | 浏览器会话、粘性标记 |
| JSON 请求体 body | `request: MyRequest`（Pydantic 模型） | `--data '{"...": ...}'` | 结构化业务数据 |
| 表单字段 form | `text: str = Form(...)` | `-F "text=..."` | urlencoded 或 multipart 表单 |
| 上传文件 file | `file: UploadFile = File(...)` | `-F "file=@a.wav"` | 音频、图片、文档 |
| 路径 path | 无 | — | 插件路径固定，没有路径参数 |
| 依赖注入 | `identity = Depends(groot_identity)` | 宿主自动注入 | 调用方身份等上下文 |
| 注入对象 | `response: Response`、`request: Request` | — | 设置响应、读取原始请求 |

判断规则：

- **Pydantic 模型 → JSON body**；模型之外的 `str`、`int`、`float`、`bool` → 查询参数。
- 没有默认值，或显式写 `Query(...)`、`Form(...)`、`File(...)`，就是必填；有默认值就是可选。
- 校验失败时请求不会进入 `handle`，SDK 直接返回 400 信封，`error.param` 指出出错的字段。

各作用域可以自由组合在同一个 `handle` 中，见 5.9。

### 5.2 查询参数（query）

基本类型直接声明；没有默认值的必填：

```python
from typing import List

from fastapi import Query


async def handle(
    keyword: str,                         # 必填，?keyword=...
    limit: int = 10,                      # 可选，默认 10
    threshold: float = 0.5,               # 浮点参数
    verbose: bool = False,                # ?verbose=true / 1 / on
    tags: List[str] = Query(default=[]),  # ?tags=a&tags=b
) -> dict:
    return {
        "keyword": keyword,
        "limit": limit,
        "threshold": threshold,
        "verbose": verbose,
        "tags": tags,
    }
```

调用（假设插件目录名为 `demo-query`）：

```bash
curl -sS -X POST "$GROOT_BASE_URL/plugins/demo-query?keyword=groot&limit=2&threshold=0.3&verbose=true&tags=a&tags=b" \
  -H "Authorization: Bearer $GROOT_API_KEY"
```

返回：

```json
{"keyword":"groot","limit":2,"threshold":0.3,"verbose":true,"tags":["a","b"]}
```

需要长度、范围等约束时用 `Query`；`...` 表示必填：

```python
from fastapi import Query


async def handle(
    keyword: str = Query(..., min_length=1, max_length=100),
    limit: int = Query(10, ge=1, le=100),
) -> dict:
    return {"keyword": keyword, "limit": limit}
```

`?limit=0`、`?keyword=` 或缺少 `keyword` 都会在进入函数前返回 400。参数名与线上字段不一致时用 `alias`：

```python
from fastapi import Query


async def handle(q: str = Query(..., alias="keyword")) -> dict:
    return {"keyword": q}
```

客户端传 `?keyword=hi`，函数里拿到的是 `q`。

### 5.3 请求头（header）

```python
from typing import Optional

from fastapi import Header


async def handle(
    request_tag: str = Header(default=""),                              # 读取 request-tag 头
    trace_id: Optional[str] = Header(default=None, alias="X-Trace-Id"),
) -> dict:
    return {"request_tag": request_tag, "trace_id": trace_id}
```

参数名中的 `_` 会映射为 `-`，所以 `request_tag` 读的是 `request-tag`；名字完全不同时用 `alias`。请求头值都是字符串，声明为 `int`、`bool` 时 FastAPI 会做转换。

**不要**把 `X-Groot-*` 声明成业务参数：客户端提供的同名头会被宿主剔除，再由宿主写入真实值。需要身份时用 `Depends(groot_identity)`，见 6.1。

### 5.4 Cookie（cookie）

```python
from fastapi import Cookie


async def handle(session_id: str = Cookie(default="")) -> dict:
    return {"session_id": session_id}
```

客户端通过 `Cookie` 头传入，例如 `curl -b "session_id=s-1"`。Groot 不会替插件注入业务 Cookie，也不会把 API Key 或 Web 会话转成 Cookie；鉴权仍以 API Key 或 Web 会话为准，不要把敏感凭据放在自定义 Cookie 里。

### 5.5 JSON 请求体（body）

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

请求体是 `application/json`；字段名沿用同一个 Go/JSON/Python 命名体系，不随意更换同义字段名称。格式错误或字段校验失败都会在进入 `handle` 前返回 400。

单个模型参数时，请求体就是模型本身。需要多一层字段名时用 `Body(embed=True)`：

```python
from fastapi import Body


async def handle(text: str = Body(..., embed=True)) -> dict:
    return {"characters": len(text)}
```

请求体为 `{"text": "abcd"}`。

多个模型参数时，FastAPI 按参数名拆分请求体：

```python
from pydantic import BaseModel, Field


class ProcessRequest(BaseModel):
    text: str = Field(min_length=1)


class ProcessOptions(BaseModel):
    uppercase: bool = False


async def handle(request: ProcessRequest, options: ProcessOptions) -> dict:
    result = request.text.upper() if options.uppercase else request.text
    return {"result": result}
```

请求体为 `{"request": {"text": "abc"}, "options": {"uppercase": true}}`。

body 也可以是列表，元素为模型：

```python
from typing import List

from pydantic import BaseModel


class Item(BaseModel):
    name: str
    count: int = 1


async def handle(items: List[Item]) -> dict:
    return {"total": sum(item.count for item in items)}
```

请求体为 `[{"name": "a"}, {"name": "b", "count": 3}]`。Pydantic 模型内部还可以嵌套模型、`dict` 和列表，不需要额外解析。

### 5.6 表单与文件（form / file）

表单字段用 `Form`，适用于 `application/x-www-form-urlencoded` 和 `multipart/form-data`：

```python
from fastapi import Form


async def handle(
    text: str = Form(...),
    uppercase: bool = Form(default=False),
) -> dict:
    return {"result": text.upper() if uppercase else text}
```

调用（假设插件目录名为 `demo-form`）：

```bash
curl -sS -X POST "$GROOT_BASE_URL/plugins/demo-form" \
  -H "Authorization: Bearer $GROOT_API_KEY" \
  -F "text=hello" \
  -F "uppercase=true"
```

返回 `{"result":"HELLO"}`。

文件上传创建一个只用于学习上传的插件：

```bash
groot plugins create debug-upload
```

将 `$PLUGINS_DIR/debug-upload/app/main.py` 完整替换为：

```python
"""debug-upload：上传文件并返回文件元数据，不长期保存内容。"""

from __future__ import annotations

from fastapi import File, UploadFile

from groot_plugin_sdk import get_logger

log = get_logger(__name__)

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

多个文件用 `List[UploadFile]`，同名字段重复传。把 debug-upload 的 `handle` 换成下面这个，再准备两个文件调用：

```python
from typing import List

from fastapi import File, UploadFile


async def handle(files: List[UploadFile] = File(...)) -> dict:
    total = 0
    for file in files:
        total += len(await file.read())
    return {"count": len(files), "total_bytes": total}
```

```bash
printf 'one\n' > tests/temp/a.txt
printf 'two\n' > tests/temp/b.txt
curl -sS -X POST "$GROOT_BASE_URL/plugins/debug-upload" \
  -H "Authorization: Bearer $GROOT_API_KEY" \
  -F "files=@tests/temp/a.txt" \
  -F "files=@tests/temp/b.txt"
```

表单、文件和查询参数可以同时使用：文件走 `-F`，查询条件仍放在 URL 上。

通过 Groot 调用时，受统一 200 MiB 请求体上限约束。大文件不要无边界地 `await file.read()`；应校验 `file.size`（如果客户端声明）并限制实际读取大小。模型解码需要完整内容时，仍需要控制业务上的最大长度。

### 5.7 返回响应体

响应由状态码、响应头和响应体三部分组成；本节只讲响应体，另外两部分见 5.8。

| 返回形式 | 结果 |
|---|---|
| `dict` / 列表 | FastAPI JSON 响应，通常为 `application/json` |
| Pydantic 模型 | 按 JSON 响应序列化 |
| `str` / 标量 | 按 FastAPI 普通返回规则序列化；建议业务接口统一 dict |
| `Response` | 直接控制状态码、内容类型和响应体 |
| `StreamingResponse` | 以流方式发送迭代器或异步生成器的数据 |
| 抛出 `APIError` | SDK 生成与 Groot 一致的错误信封，见 6.3 |

Pydantic 模型作为返回值：

```python
from pydantic import BaseModel, Field


class ProcessRequest(BaseModel):
    text: str = Field(min_length=1)


class ProcessResult(BaseModel):
    result: str
    characters: int


async def handle(request: ProcessRequest) -> ProcessResult:
    return ProcessResult(result=request.text, characters=len(request.text))
```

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

流式响应（SSE 等）使用 `StreamingResponse` 或生成器，见第九节。

### 5.8 状态码、响应头与 Cookie

Groot 会把插件返回的状态码和响应头原样转发给客户端：只重新计算 `Content-Length`，并去掉 `Connection`、`Transfer-Encoding` 等逐跳头。因此响应可以写在以下位置：

| 响应位置 | 设置方式 | 典型用途 |
|---|---|---|
| 状态码 | `response.status_code = 201` 或返回 `Response(status_code=...)` | 创建成功、无内容 |
| 响应头 | `response.headers["X-..."] = "..."` 或 `Response(headers={...})` | 计数、版本、分页、缓存标记 |
| 响应体 | `return` dict / 模型 / `Response(content=...)` | 业务数据 |
| Cookie | `response.set_cookie(...)` | 浏览器会话、粘性标记 |

方式一：注入 `Response`，body 照常 `return`：

```python
from fastapi import Response
from pydantic import BaseModel, Field


class ProcessRequest(BaseModel):
    text: str = Field(min_length=1)


async def handle(request: ProcessRequest, response: Response) -> dict:
    characters = len(request.text)
    response.status_code = 201
    response.headers["X-Characters"] = str(characters)
    response.set_cookie(
        "last_text_length", str(characters), httponly=True, samesite="lax"
    )
    return {"characters": characters}
```

客户端会收到 `201`、`X-Characters: 3`、`Set-Cookie: last_text_length=3; ...` 和 JSON body。

方式二：直接返回 `JSONResponse`：

```python
from fastapi.responses import JSONResponse
from pydantic import BaseModel, Field


class ProcessRequest(BaseModel):
    text: str = Field(min_length=1)


async def handle(request: ProcessRequest) -> JSONResponse:
    characters = len(request.text)
    return JSONResponse(
        content={"characters": characters},
        status_code=201,
        headers={"X-Characters": str(characters)},
    )
```

方式三：只返回状态码和响应头，不带 body：

```python
from fastapi import Response


async def handle() -> Response:
    return Response(status_code=204, headers={"X-Plugin-Ready": "1"})
```

注意：

- `204`、`304` 不能带响应体，用 `Response(status_code=204)`，不要同时 `return` dict。
- 响应头的值必须是 ASCII 字符串；结构化数据、多语言文本放 body。
- 自定义响应头不要使用 `X-Groot-*` 前缀，避免与宿主注入的内部头混淆。
- 不要手动设置 `Content-Length`；Groot 按实际转发的 body 重新计算。

### 5.9 组合示例：一次请求用到所有作用域

下面这个插件（假设目录名为 `demo-params`）同时接收 JSON body、查询参数、请求头、Cookie 和宿主注入的身份，并把结果分别写回响应体、状态码、响应头和 Cookie。

```python
"""demo-params：演示参数来源与响应作用域。"""

from typing import List, Optional

from fastapi import Cookie, Depends, Header, Query, Response
from pydantic import BaseModel, Field

from groot_plugin_sdk import GrootIdentity, groot_identity

METHODS = ["POST"]


class Payload(BaseModel):
    text: str = Field(min_length=1)
    limit: int = Field(default=10, ge=1, le=100)


async def handle(
    payload: Payload,                                   # JSON body
    response: Response,                                 # 注入的响应对象
    keyword: str = Query(..., min_length=1),            # ?keyword=...
    tags: List[str] = Query(default=[]),                # ?tags=a&tags=b
    trace_id: Optional[str] = Header(default=None, alias="X-Trace-Id"),
    session_id: str = Cookie(default=""),               # Cookie: session_id=...
    identity: GrootIdentity = Depends(groot_identity),  # 宿主注入的身份
) -> dict:
    words = payload.text.split()[: payload.limit]
    response.status_code = 201
    response.headers["X-Word-Count"] = str(len(words))
    if trace_id:
        response.headers["X-Echo-Trace-Id"] = trace_id
    response.set_cookie("plugin_seen", "1", httponly=True, samesite="lax")
    return {
        "keyword": keyword,
        "tags": tags,
        "words": words,
        "session_id": session_id,
        "user_id": identity.user_id,
    }
```

通过 Groot 调用（`user` 头会写入 `identity.user_id`）：

```bash
curl -i -X POST "$GROOT_BASE_URL/plugins/demo-params?keyword=hi&tags=a&tags=b" \
  -H "Authorization: Bearer $GROOT_API_KEY" \
  -H "user: demo-user" \
  -H "X-Trace-Id: trace-123" \
  -b "session_id=s-1" \
  -H "Content-Type: application/json" \
  --data '{"text": "hello groot plugin", "limit": 2}'
```

响应头中的关键行：

```text
HTTP/1.1 201 Created
X-Word-Count: 2
X-Echo-Trace-Id: trace-123
Set-Cookie: plugin_seen=1; HttpOnly; Path=/; SameSite=lax
Content-Type: application/json
```

响应体：

```json
{
  "keyword": "hi",
  "tags": ["a", "b"],
  "words": ["hello", "groot"],
  "session_id": "s-1",
  "user_id": "demo-user"
}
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

可用权限点为：`chat`、`status`、`detail`、`history`、`delete`、`session`、`all`。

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

如果前面还没有创建 word-count：

```bash
groot plugins create word-count
```

将以下内容保存为 `$PLUGINS_DIR/word-count/app/main.py`。这段代码保持正式插件应有的写法，不在业务模块中修改 `sys.path` 或查找 SDK。第十节启动 dev 服务时会由命令行提供 SDK 路径，Groot 托管时宿主也会自动提供：

```python
"""word-count：统计英文单词并返回规范化结果。

本示例没有模型与业务第三方依赖，供学习和本地联调使用。
"""

from __future__ import annotations

import re
from collections import Counter

from fastapi import Depends
from pydantic import BaseModel, Field

from groot_plugin_sdk import APIError, GrootIdentity, get_logger, groot_identity

log = get_logger(__name__)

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

资源类插件的常见做法是：模型后端在 `startup` 中加载，文件格式在读取前检查，CPU 密集推理使用 `asyncio.to_thread` 避免阻塞事件循环：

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
groot plugins create word-stream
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

若尚未启动过 Groot、`.sdk` 下没有版本目录，可在 Groot 源码仓库中使用源码 SDK，指定插件必须已经创建在插件根目录（`groot plugins create word-count`，或手工复制模板）：

```bash
cd "$PLUGINS_DIR"
PYTHONPATH="/absolute/path/to/groot/internal/plugin/sdk" \
  .venv/bin/python -m groot_plugin_sdk.launcher --dev --only word-count
```

不能把 dev 进程当作对外服务：它跳过内部令牌，且循环地址不对远程用户提供访问。

## 十一、插件单元测试

测试与插件包 `app/` 平级，放在插件工程内，不放进插件包目录。典型布局：

```text
my-plugin/                         # 独立插件工程
├── app/
│   ├── __init__.py
│   └── main.py
├── tests/
│   └── test_main.py
├── conftest.py                    # 把 SDK 与工程根目录加入 sys.path
├── requirements.txt
└── requirements-dev.txt           # 测试依赖（pytest、httpx、fastapi 等）
```

工程目录名可任意；插件名由 `{GROOT_HOME}/plugins/` 下的目录名决定，示例中为 `word-count`。

测试依赖不写进插件的 `requirements.txt`（那份只列运行时业务依赖），放在工程的开发依赖文件里，例如 `requirements-dev.txt`：

```text
pytest
httpx
fastapi
uvicorn[standard]
python-multipart
```

环境准备与运行：

在插件工程根目录执行：

```bash
python3 -m venv .venv
.venv/bin/pip install -r requirements.txt -r requirements-dev.txt
.venv/bin/pytest tests -v
```

SDK 来源二选一：Groot 至少启动过一次插件进程后，SDK 解压在 `{GROOT_HOME}/plugins/.sdk/<版本>/`；或在 Groot 源码树中直接使用 `internal/plugin/sdk`。工程的 `conftest.py` 把 SDK 目录与工程根目录加入 `sys.path`：

```python
"""把 SDK 与插件包加入 sys.path。"""

from __future__ import annotations

import sys
from pathlib import Path

_PROJECT_ROOT = Path(__file__).resolve().parent
# 也可指向 Groot 源码树的 internal/plugin/sdk
_SDK_DIR = Path("/absolute/path/to/plugins/.sdk/1.0.0")

for _path in (_SDK_DIR, _PROJECT_ROOT):
    _value = str(_path)
    if _value not in sys.path:
        sys.path.insert(0, _value)
```

下面的最小单测通过 `build_app` 注册 `word-count`，不启动真实 Groot 或 uvicorn。插件目录以符号链接放进临时 plugins 根目录，测试之间互不污染：

```python
"""word-count 的最小单测示例；不启动真实 uvicorn。"""

from pathlib import Path

import pytest
from fastapi.testclient import TestClient

from groot_plugin_sdk.launcher import build_app

_PROJECT_ROOT = Path(__file__).resolve().parents[1]
_PLUGIN_DIR = _PROJECT_ROOT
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
```

其余测试函数：

```python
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
.venv/bin/pytest tests/test_main.py -v
```

单测应替换真正的模型后端，不下载模型、不依赖 GPU。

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

以 5.6 节的文件上传插件 `debug-upload` 为例：

```bash
curl -sS -X POST "$GROOT_BASE_URL/plugins/debug-upload" \
  -H "Authorization: Bearer $GROOT_API_KEY" \
  -F "files=@a.txt" \
  -F "files=@b.txt"
```

将 `a.txt`、`b.txt` 换为实际存在的文件路径。

## 十三、配置参考

`{GROOT_HOME}/plugins/plugin.yaml` 为所有插件共享的全局配置：

```yaml
startup_timeout: 180s
request_timeout: 120s
permission:
  word-count: chat
logging:
  level: info
  plugins:
    word-count: debug
```

| 字段 | 默认 | 含义 |
|---|---|---|
| `startup_timeout` | `180s` | 等待整个 Python 插件进程就绪的时间，覆盖全部插件 startup |
| `request_timeout` | `120s` | 宿主等待插件进程返回响应头的上限；收到头之后不再是整体传输时长上限 |
| `permission` | `{}` | 插件名 → 权限点，未声明为 `all` |
| `logging.level` | 跟随宿主 `logging.level`，最终回退 `info` | 所有插件的默认日志级别：`debug`/`info`/`warn`/`error` |
| `logging.plugins` | `{}` | 插件目录名 → 级别，覆盖默认级别 |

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
- [ ] 业务日志使用 `get_logger`，不自行配置根 logger 或 `basicConfig`；没有修改进程级环境、信号处理器或共享目录。
- [ ] 业务依赖写进本插件 requirements，可与其他共享 `.venv` 插件共存。
- [ ] `plugin.yaml` 权限点与超时按需配置，没有不必要的 `all` 放宽。
- [ ] dev 模式验证后，又通过真实 Groot 验证了鉴权、代理与客户端行为。
- [ ] 流式接口验证了逐条读取、结束事件和异常清理；没有把 SSE 错当 WebSocket。
- [ ] 单元测试位于插件工程内、不放进插件包目录，并运行通过。
- [ ] 插件安装、模型准备、限制与调用示例写入插件 README 或相关用户手册章节。

---

相关实现与扩展阅读：

- [Groot 用户手册：Python 插件](../README.md#78-python-插件---插件托管与-pluginsname)
- [插件托管设计文档](./superpowers/specs/2026-11-23-python-plugin-hosting-design.md)

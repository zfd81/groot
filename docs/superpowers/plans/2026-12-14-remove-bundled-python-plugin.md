# 移除仓库内 Python 插件实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 删除本仓库中的 asr-router 插件源码与测试，并把用户手册、插件开发手册、工程规范、测试用例汇总改为「仓库只承载插件托管能力与 SDK」的形态。

**Architecture:** 分四块独立改动：测试侧清理、用户手册改写、插件开发手册改写、工程规范同步，最后做一次全量验证。开发手册保留在本仓库，第十一章从「宿主仓库内的插件测试」改写为「独立插件工程的测试组织」。

**Tech Stack:** Markdown 文档、Go（仅验证，无代码改动）、Python pytest（仅验证，无新增测试）

**Spec:** `docs/superpowers/specs/2026-12-14-remove-bundled-python-plugin-design.md`

## Global Constraints

- 全程直接在 `master` 工作区操作：禁止创建分支、worktree 或切换分支。
- 禁止 `git commit`、`git add` 到真实索引、`git checkout`、`git reset`。每个任务结束按「快照步骤」用临时索引生成悬空提交，供评审生成精确 diff。
- 插件源码与插件测试删除后，本仓库不存在 `plugins/` 目录；`tests/plugins/` 只保留 `sdk/`、`conftest.py`、`requirements.txt`。
- 文档中的示例插件名统一用 `my-plugin`（用户手册）或 `word-count` / `demo-form` / `demo-upload`（开发手册）；不得再出现 `asr-router`。
- `internal/**` 的 Go 测试里以 `asr-router` 作为夹具名的字符串**保持原样**，不修改。
- `docs/superpowers/plans/` 与 `docs/superpowers/specs/` 下的历史文档（含本次设计文档与计划本身）保持原样，不修改其中的 `asr-router` 叙述。
- 进度账本写在 `.superpowers/sdd/remove-bundled-python-plugin/progress.md`，全部任务与整体评审通过后删除该目录。

## Review Focus

- 文档残留相对链接 `../plugins/asr-router/...`：读者打开 404。由 Task 3 的链接 grep 覆盖。
- 用户手册仍声称仓库自带 asr-router 或给出 `cp -r plugins/asr-router`：用户照做失败。由 Task 2 的 grep 覆盖。
- 开发手册第十一章仍规定宿主仓库的 `plugins/<名>` / `tests/plugins/<名>` 布局：独立插件工程无法照做。由 Task 3 的 `tests/plugins` grep 覆盖。
- `tests/plugins/conftest.py` 残留指向已删除目录的路径：pytest 注入不存在的路径，SDK 测试仍能跑但配置误导后续维护。由 Task 1 的内容检查和 Task 5 的 pytest 覆盖。
- 测试依赖残留 `numpy`/`scipy`/`soundfile`：插件测试环境无故变重、安装更容易失败。由 Task 1 的 grep 与 Task 5 的安装覆盖。
- `CLAUDE.md` 仍要求 `plugins/` 源码目录：后续开发会按规范往已删除的目录放文件。由 Task 4 的 grep 覆盖。

---

### Task 1: 删除插件源码与插件测试，清理测试侧引用

**Files:**
- Delete: `plugins/asr-router/`（8 个跟踪文件）、`plugins/`（删除后为空）
- Delete: `tests/plugins/asr-router/`（`test_audio.py`、`test_labels.py`、`test_lid.py`、`test_main.py`）
- Modify: `.gitignore:107-109`（文件末尾 asr-router 模型权重块）
- Modify: `tests/plugins/conftest.py`（整体替换）
- Modify: `tests/plugins/requirements.txt`（删除第 7-9 行）
- Modify: `tests/TEST_CASES.md:1723,1725,1737-1746`
- Modify: `tests/python/test_python_plugins.py:19,129,132,146,167`

**Interfaces:**
- Consumes: 无
- Produces: 仓库不再含 `plugins/`；`tests/plugins/conftest.py` 只注入 `internal/plugin/sdk`；后续任务不再需要处理测试目录。

- [ ] **Step 1: 删除目录**

```bash
cd /Volumes/ZFD/workspace/groot
rm -rf plugins tests/plugins/asr-router
test ! -e plugins && test ! -e tests/plugins/asr-router && echo OK
```

Expected: 输出 `OK`。

- [ ] **Step 2: 删除 .gitignore 末尾规则**

删除文件最后三行（含空行前的注释行）：

```gitignore
# asr-router 模型权重（仅保留占位）
plugins/asr-router/models/*
!plugins/asr-router/models/.gitkeep
```

- [ ] **Step 3: 替换 tests/plugins/conftest.py**

整体替换为：

```python
"""tests/plugins 的共享导入路径。

让 ``pytest tests/plugins`` 无需手动设置 ``PYTHONPATH`` 即可导入
``groot_plugin_sdk``：SDK 源码来自 ``internal/plugin/sdk``（随 Groot 嵌入）。
"""

from __future__ import annotations

import sys
from pathlib import Path

_REPO_ROOT = Path(__file__).resolve().parents[2]
_SDK_DIR = _REPO_ROOT / "internal" / "plugin" / "sdk"

_value = str(_SDK_DIR)
if _value not in sys.path:
    sys.path.insert(0, _value)
```

- [ ] **Step 4: 精简 tests/plugins/requirements.txt**

删除 `numpy`、`scipy`、`soundfile` 三行，最终内容为：

```text
pytest
httpx
python-multipart
fastapi
uvicorn[standard]
```

- [ ] **Step 5: 修改 tests/TEST_CASES.md**

1. 第 1723 行标题 `## 三、Python 插件与 SDK 单元测试（pytest）` 改为 `## 三、Python SDK 单元测试（pytest）`。
2. 第 1725 行 `tests/plugins/conftest.py` 自动把 `internal/plugin/sdk` 与 `plugins/asr-router` 注入 `sys.path`，无需手动设置 `PYTHONPATH`。 改为：
   `tests/plugins/conftest.py` 自动把 `internal/plugin/sdk` 注入 `sys.path`，无需手动设置 `PYTHONPATH`。
3. 删除 `### 3.2 asr-router 测试（tests/plugins/asr-router）` 整个小节（从该标题到 `## 四、手工验证（Web 界面）` 之前的 `---` 分隔线为止，保留 `---` 和第四节）。

- [ ] **Step 6: 修改 tests/python/test_python_plugins.py**

- 第 19 行注释：`TC-PY-104 已注册的 /plugins/asr-router 缺 Key 返回 401 invalid_api_key（鉴权先于 503）` → `TC-PY-104 已注册的 /plugins/demo-plugin 缺 Key 返回 401 invalid_api_key（鉴权先于 503）`
- 函数名 `test_asr_router_requires_auth` → `test_registered_plugin_requires_auth`
- 第 132 行文档：`init 后创建最小 asr-router 插件` → `init 后创建最小 demo-plugin 插件`
- 第 146 行：`plugin_dir = os.path.join(home, "plugins", "asr-router")` → `plugin_dir = os.path.join(home, "plugins", "demo-plugin")`
- 第 167 行：`f"http://127.0.0.1:{port}/plugins/asr-router"` → `f"http://127.0.0.1:{port}/plugins/demo-plugin"`

- [ ] **Step 7: 验证测试侧清理**

```bash
cd /Volumes/ZFD/workspace/groot
grep -rn "asr-router" .gitignore tests/plugins tests/TEST_CASES.md tests/python && exit 1 || true
grep -rn "numpy\|scipy\|soundfile" tests/plugins/requirements.txt && exit 1 || true
grep -n "plugins/asr-router" tests/plugins/conftest.py && exit 1 || true
git status --short | grep -E "^ ?D" | wc -l
```

Expected: 前三条 grep 无输出；最后一条输出 12（8 个插件文件 + 4 个测试文件）。若文件数不同，人工核对删除清单。

- [ ] **Step 8: 生成任务快照（不提交）**

```bash
cd /Volumes/ZFD/workspace/groot
SNAP_INDEX=$(mktemp); rm -f "$SNAP_INDEX"
GIT_INDEX_FILE="$SNAP_INDEX" git read-tree HEAD
GIT_INDEX_FILE="$SNAP_INDEX" git add -A
TREE=$(GIT_INDEX_FILE="$SNAP_INDEX" git write-tree)
SNAP=$(git commit-tree "$TREE" -p HEAD -m "snapshot: task 1 - remove bundled plugin source")
rm -f "$SNAP_INDEX"
echo "$SNAP"
```

Expected: 输出 40 位提交哈希；`git status` 中改动仍在工作区，HEAD 未移动。

---

### Task 2: 改写用户手册 README.md

**Files:**
- Modify: `README.md:1530`、`1626`、`2474-2478`、`2499-2513`、`2527`、`2535`、`2538-2575`

**Interfaces:**
- Consumes: Task 1 已删除插件源码
- Produces: README 不再引用 asr-router；插件示例统一为 `my-plugin`；运行时 `{GROOT_HOME}/plugins/` 的说明保持不变。

- [ ] **Step 1: 改依赖安装示例（1530 行）**

`pip install -r asr-router/requirements.txt` → `pip install -r my-plugin/requirements.txt`

- [ ] **Step 2: 改接口总览行（1626 行）**

整行改为：

```markdown
| `/plugins/{name}` | 任意（由插件 `METHODS` 决定） | 插件声明（默认 `all`） | 代理到 Python 插件，见 7.8 |
```

- [ ] **Step 3: 删除 7.8 节仓库自带插件段落（2474-2478 行）**

删除下面整段（含 `cp` 代码块，保留其后「新建自定义插件执行……」段落）：

````markdown
`groot plugins init` **不会**创建 `plugins/asr-router`。仓库自带的语种识别插件需要从源码树或发布包
（`plugins/asr-router/`）复制到 `{GROOT_HOME}/plugins/` 后再安装依赖与模型：

```bash
cp -r plugins/asr-router "$GROOT_HOME/plugins/"
```
````

- [ ] **Step 4: 改依赖安装说明与命令（2499-2513 行）**

- `再安装插件业务依赖，例如 asr-router：` → `再安装插件业务依赖，例如 my-plugin：`
- `pip install -r asr-router/requirements.txt` → `pip install -r my-plugin/requirements.txt`
- `"$GROOT_HOME/plugins/.venv/bin/pip" install -r "$GROOT_HOME/plugins/asr-router/requirements.txt"` → `"$GROOT_HOME/plugins/.venv/bin/pip" install -r "$GROOT_HOME/plugins/my-plugin/requirements.txt"`

- [ ] **Step 5: 改权限示例（2527、2535 行）**

- YAML 注释行 `#   asr-router: chat` → `#   my-plugin: chat`
- 正文「取消 `permission` 两行注释即把 `asr-router` 归入 `chat` 权限点」中的 `asr-router` → `my-plugin`

- [ ] **Step 6: 删除 asr-router 语种识别小节（2538-2575 行）**

删除从 `#### asr-router 语种识别` 到 `> 如需在这些平台使用语种识别，需为插件另加 PyTorch 后端。` 的整节内容，保留其后的 `---` 与 `### 7.9`。

- [ ] **Step 7: 验证 README**

```bash
cd /Volumes/ZFD/workspace/groot
grep -n "asr-router" README.md && exit 1 || true
grep -n "plugins/asr-router" README.md && exit 1 || true
grep -n "my-plugin" README.md
```

Expected: 前两条无输出；第三条列出 Step 1/4/5 写入的 `my-plugin` 行。

- [ ] **Step 8: 生成任务快照**

```bash
cd /Volumes/ZFD/workspace/groot
SNAP_INDEX=$(mktemp); rm -f "$SNAP_INDEX"
GIT_INDEX_FILE="$SNAP_INDEX" git read-tree HEAD
GIT_INDEX_FILE="$SNAP_INDEX" git add -A
TREE=$(GIT_INDEX_FILE="$SNAP_INDEX" git write-tree)
SNAP=$(git commit-tree "$TREE" -p HEAD -m "snapshot: task 2 - update README")
rm -f "$SNAP_INDEX"
echo "$SNAP"
```

---

### Task 3: 改写插件开发手册 docs/plugin-development.md

**Files:**
- Modify: `docs/plugin-development.md:102`、`800`、`1022`、`1198-1305`（第十一章整体替换）、`1387-1396`、`1404-1408`、`1499`、`1508-1509`

**Interfaces:**
- Consumes: Task 1 已删除插件源码与测试；Task 2 的 README 章节号不变（7.8 保留）
- Produces: 手册自包含，不引用本仓库插件源码；第十一章面向独立插件工程。

- [ ] **Step 1: 泛化解释器版本说明（102 行）**

`解释器要求 Python 3.9+；具体业务依赖可能要求更高版本，例如 \`asr-router\` 的 MLX 依赖要求 3.10+。` → `解释器要求 Python 3.9+；具体业务依赖可能要求更高版本（例如 MLX 依赖要求 3.10+），以插件自己的 \`requirements.txt\` 为准。`

- [ ] **Step 2: 删除权限映射特例（800 行）**

删除独立句子 `` `asr-router` 官方映射为 `chat`。 ``，保留同段 `可用权限点为：……` 一句。

- [ ] **Step 3: 改写重资源实践说明（1022 行）**

```markdown
真实项目可参考仓库自带的 [`asr-router`](../plugins/asr-router/app/main.py)：模型后端在 `startup` 中加载，文件格式在读取前检查，CPU 密集推理使用 `asyncio.to_thread` 避免阻塞事件循环：
```

改为：

```markdown
资源类插件的常见做法是：模型后端在 `startup` 中加载，文件格式在读取前检查，CPU 密集推理使用 `asyncio.to_thread` 避免阻塞事件循环：
```

- [ ] **Step 4: 整体替换第十一章（1198-1305 行）**

把从 `## 十一、插件单元测试` 到 `## 十二、客户端调用` 之前的内容替换为：

````markdown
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
└── requirements.txt
```

测试依赖不写进插件的 `requirements.txt`（那份只列运行时业务依赖），放在工程的开发依赖文件里，例如 `requirements-dev.txt`：

```text
pytest
httpx
fastapi
uvicorn[standard]
python-multipart
```

环境准备与运行：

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
````

- [ ] **Step 5: 改文件调用示例（1387-1396 行）**

````markdown
以 `asr-router` 为例（需要额外安装模型、依赖，并满足 Apple Silicon macOS 等平台约束）：

```bash
curl -sS -X POST "$GROOT_BASE_URL/plugins/asr-router" \
  -H "Authorization: Bearer $GROOT_API_KEY" \
  -F "file=@sample.wav"
```

将 `sample.wav` 换为实际存在的文件路径。如果音频为 `mp3`、`m4a` 或 `webm`，还要准备系统 `ffmpeg` 可执行程序。
````

改为：

````markdown
以 5.6 节的文件上传插件 `debug-upload` 为例：

```bash
curl -sS -X POST "$GROOT_BASE_URL/plugins/debug-upload" \
  -H "Authorization: Bearer $GROOT_API_KEY" \
  -F "files=@a.txt" \
  -F "files=@b.txt"
```

将 `a.txt`、`b.txt` 换为实际存在的文件路径。
````

- [ ] **Step 6: 改配置示例（1404-1408 行）**

YAML 中删除 `  asr-router: chat` 一行，保留：

```yaml
startup_timeout: 180s
request_timeout: 120s
permission:
  word-count: chat
```

- [ ] **Step 7: 改发布检查清单（1499 行）**

`- [ ] 单元测试位于 \`tests/plugins/<插件名>/\` 并运行通过。` → `- [ ] 单元测试位于插件工程内、不放进插件包目录，并运行通过。`

- [ ] **Step 8: 删除文末失效链接（1508-1509 行）**

删除：

```markdown
- [asr-router 插件](../plugins/asr-router/app/main.py)
- [asr-router 安装说明](../plugins/asr-router/README.md)
```

保留 `- [Groot 用户手册：Python 插件](../README.md#78-python-插件---插件托管与-pluginsname)` 与 `- [插件托管设计文档](./superpowers/specs/2026-11-23-python-plugin-hosting-design.md)`。

- [ ] **Step 9: 验证开发手册**

```bash
cd /Volumes/ZFD/workspace/groot
grep -n "asr-router" docs/plugin-development.md && exit 1 || true
grep -n "tests/plugins" docs/plugin-development.md && exit 1 || true
grep -n "\.\./plugins/" docs/plugin-development.md && exit 1 || true
grep -n "十一、插件单元测试" docs/plugin-development.md
```

Expected: 前三条无输出；第四条命中目录与正文标题各一处。

- [ ] **Step 10: 生成任务快照**

```bash
cd /Volumes/ZFD/workspace/groot
SNAP_INDEX=$(mktemp); rm -f "$SNAP_INDEX"
GIT_INDEX_FILE="$SNAP_INDEX" git read-tree HEAD
GIT_INDEX_FILE="$SNAP_INDEX" git add -A
TREE=$(GIT_INDEX_FILE="$SNAP_INDEX" git write-tree)
SNAP=$(git commit-tree "$TREE" -p HEAD -m "snapshot: task 3 - update plugin development guide")
rm -f "$SNAP_INDEX"
echo "$SNAP"
```

---

### Task 4: 同步工程规范 CLAUDE.md

**Files:**
- Modify: `CLAUDE.md:18`、`21`、`39`、`42`、`53`、`188-192`、`200`

**Interfaces:**
- Consumes: Task 1 已删除 `plugins/`；Task 3 已把开发手册改为独立插件工程视角
- Produces: 工程规范与本仓库实际目录一致；插件源码规则指向独立工程。

- [ ] **Step 1: 改目录树**

- 删除 `├── plugins/                # Python 插件源码（由 Groot 托管，如 asr-router）` 一行。
- `│   ├── plugins/            # Python 插件与 SDK 的单元测试（pytest）` → `│   ├── plugins/            # Python SDK 单元测试（pytest；sdk/）`

- [ ] **Step 2: 改规则第 5 条**

```markdown
5. **Python 插件**: `plugins/` - 由 Groot 托管的 Python 插件源码（如 `plugins/asr-router`）；运行时生成的 `.venv/`、模型权重与 `.sdk/` 不进入仓库
```

改为：

```markdown
5. **Python 插件**: 插件源码由独立的插件工程维护，本仓库不包含 `plugins/` 目录；运行时插件由 `groot plugins init` 创建在 `{GROOT_HOME}/plugins/`
```

- [ ] **Step 3: 改规则第 6 条的子条目**

```markdown
   - Python 插件与 SDK 的单元测试放在 `tests/plugins/<插件>/` 或 `tests/plugins/sdk/`（pytest），**不允许放在 `plugins/` 目录下**
```

改为：

```markdown
   - Python SDK 的单元测试放在 `tests/plugins/sdk/`（pytest）；插件工程的测试放在该工程内，不允许放进插件包目录
```

- [ ] **Step 4: 改禁止行为**

```markdown
- ❌ 不要在 `plugins/<插件>/` 目录下创建测试文件 - 测试一律放 `tests/plugins/<插件>/`
```

改为：

```markdown
- ❌ 不要在本仓库创建 `plugins/` 目录或插件源码 - 插件源码由独立工程维护
```

- [ ] **Step 5: 改测试规范小节**

- 标题 `### Python 插件与 SDK 单元测试（pytest）` → `### Python SDK 单元测试（pytest）`
- 测试对象行：`internal/plugin/sdk`（`groot_plugin_sdk`）与 `plugins/<插件>` 的 Python 单元测试 → 只保留 `internal/plugin/sdk`（`groot_plugin_sdk`）
- 目录位置行：`tests/plugins/`（`sdk/`、`asr-router/`） → `tests/plugins/sdk/`
- 运行命令行括号说明：`tests/plugins/conftest.py` 自动注入 SDK 与插件路径 → 自动注入 SDK 路径
- 测试目录树行注释：`# Python 插件与 SDK 单元测试（pytest；asr-router/、sdk/）` → `# Python SDK 单元测试（pytest；sdk/）`

- [ ] **Step 6: 验证工程规范**

```bash
cd /Volumes/ZFD/workspace/groot
grep -n "asr-router" CLAUDE.md && exit 1 || true
grep -n "plugins/<插件>" CLAUDE.md && exit 1 || true
grep -n "plugins/" CLAUDE.md
```

Expected: 前两条无输出；第三条只剩运行时路径（`{GROOT_HOME}/plugins/`）与 `tests/plugins`。

- [ ] **Step 7: 生成任务快照**

```bash
cd /Volumes/ZFD/workspace/groot
SNAP_INDEX=$(mktemp); rm -f "$SNAP_INDEX"
GIT_INDEX_FILE="$SNAP_INDEX" git read-tree HEAD
GIT_INDEX_FILE="$SNAP_INDEX" git add -A
TREE=$(GIT_INDEX_FILE="$SNAP_INDEX" git write-tree)
SNAP=$(git commit-tree "$TREE" -p HEAD -m "snapshot: task 4 - update CLAUDE.md")
rm -f "$SNAP_INDEX"
echo "$SNAP"
```

---

### Task 5: 全量验证

**Files:**
- Verify only: 不修改任何文件（若验证失败，回到对应任务修正）

**Interfaces:**
- Consumes: Task 1-4 的全部改动
- Produces: 仓库级验证证据，供整体评审使用。

- [ ] **Step 1: 仓库级 grep**

```bash
cd /Volumes/ZFD/workspace/groot
grep -rn "asr-router" --exclude-dir=.git --exclude-dir=node_modules --exclude-dir=dist \
  --exclude-dir=.superpowers . \
  | grep -v "^./internal/.*_test.go" \
  | grep -v "^./internal/plugin/template/plugin.yaml" \
  | grep -v "^./docs/superpowers/"
```

Expected: 无输出。允许保留的命中：`internal/**/*_test.go` 的夹具字符串、`internal/plugin/template/plugin.yaml` 的注释示例（内嵌模板，行为不变）、`docs/superpowers/` 历史文档与本次设计/计划。

- [ ] **Step 2: 失效链接检查**

```bash
cd /Volumes/ZFD/workspace/groot
grep -rn "](\.\./plugins/\|](plugins/\|tests/plugins/asr-router" README.md docs/plugin-development.md
```

Expected: 无输出。

- [ ] **Step 3: Go 单元测试**

```bash
cd /Volumes/ZFD/workspace/groot
go test ./internal/plugin/... ./internal/cmd/... 2>&1 | tail -20
```

Expected: 所有包 `ok`，无 `FAIL`。

- [ ] **Step 4: 编译验证**

```bash
cd /Volumes/ZFD/workspace/groot
go build -o dist/groot ./cmd/groot && echo BUILD_OK
```

Expected: 输出 `BUILD_OK`。

- [ ] **Step 5: SDK pytest**

```bash
cd /Volumes/ZFD/workspace/groot
python3 -m venv tests/plugins/.venv
tests/plugins/.venv/bin/pip install -r tests/plugins/requirements.txt
tests/plugins/.venv/bin/pytest tests/plugins -v 2>&1 | tail -30
```

Expected: 只收集 `tests/plugins/sdk/` 下的测试，全部 `PASSED`，无 `FAILED`/`ERROR`。若依赖安装受网络限制失败，记录失败原因并跳过本步，不得声称通过。

- [ ] **Step 6: 文档抽查**

人工打开 `README.md` 的 7.8 节与 `docs/plugin-development.md` 的第十一章，确认：

- README 7.8 不再出现「仓库自带插件」与 `cp -r`，创建路径只剩 `groot plugins create`、Web 新建/上传与开发手册链接。
- 开发手册第十一章的目录示意、`conftest.py`、测试示例三者路径自洽：工程根目录含 `app/` 与 `tests/`，`conftest.py` 的 `_PROJECT_ROOT` 指向工程根，测试的 `parents[1]` 同样指向工程根。

- [ ] **Step 7: 生成整体快照**

```bash
cd /Volumes/ZFD/workspace/groot
SNAP_INDEX=$(mktemp); rm -f "$SNAP_INDEX"
GIT_INDEX_FILE="$SNAP_INDEX" git read-tree HEAD
GIT_INDEX_FILE="$SNAP_INDEX" git add -A
TREE=$(GIT_INDEX_FILE="$SNAP_INDEX" git write-tree)
SNAP=$(git commit-tree "$TREE" -p HEAD -m "snapshot: task 5 - full verification")
rm -f "$SNAP_INDEX"
echo "$SNAP"
```

Expected: 输出 40 位提交哈希；工作区改动保持未提交。

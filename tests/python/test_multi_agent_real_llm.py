"""
多 Agent 端到端系统测试（需要真实 LLM 服务）

设计：docs/superpowers/specs/2026-12-03-unified-agent-design.md
用例点清单：tests/TEST_CASES.md 2.21 节

本文件覆盖**需要真实 LLM 推理**的部分：
- 指定执行者：请求体 agent_name 指定 echo-agent，验证其系统提示词生效，
  顶层记录的 agent_name 持久化
- 委派：groot 的工具列表含 call_agent；指令引导其委派 echo-agent；被委派执行的
  事件在 delta 中带 agent_name / chat_id / parent_chat_id，顶层事件不带；
  记录的 parent_chat_id / root_chat_id 关系；GET /chat/{sid}/{cid}/executions
- /chat/status 的 progress.delegated_agents 反映正在运行的被委派 Agent

运行前置：与 test_real_llm.py 一致，需要 conftest.py 中配置的 LLM 服务可用。
若 LLM 不可达本文件全部 skip 而非 fail（参考其它 real_llm 文件做法）。

每个测试自带独立 GROOT_HOME 与端口，原因：Agent 的集合只在启动期扫描一次，
必须先准备好 agents/echo-agent/ 再启动；conftest 的 session 级 server 不允许
中途重启。
"""

# 兼容 Python 3.9 venv：让 `X | None` 注解惰性求值
from __future__ import annotations

import json
import os
import shutil
import signal
import socket
import subprocess
import tempfile
import time

import pytest
import requests
import yaml

from conftest import (
    GROOT_BIN,
    TEST_USER_ID,
    SSEClient,
    _web_login,
    assert_chat_id_format,
    bootstrap_api_key,
)


# 真实 LLM 端点；与 test_real_llm.py / conftest.py 中默认值保持一致
LLM_BASE_URL = os.environ.get("GROOT_TEST_LLM_BASE_URL", "https://coding.dashscope.aliyuncs.com/v1")
LLM_MODEL = os.environ.get("GROOT_TEST_LLM_MODEL", "kimi-k2.5")
LLM_API_KEY = os.environ.get("GROOT_TEST_LLM_API_KEY", "sk-sp-8d17ece1cc9940d2aa63e7dcb5659e3e")


def _llm_available() -> bool:
    """探测 LLM 可达性。

    远程 HTTPS 端点（如 dashscope）在测试沙箱中可能拒绝直接探测，
    但 groot 子进程的出站请求是合法的——所以默认放行，让用例自己跑动后再失败。
    本地 LLM（127.0.0.1）才做存活检测，避免占满超时。
    """
    if not LLM_BASE_URL.startswith(("http://127.", "http://localhost")):
        return True  # 远程端点直接放行
    try:
        host = LLM_BASE_URL.rstrip("/").rstrip("/v1")
        r = requests.get(f"{host}/v1/models", timeout=3)
        return r.status_code in (200, 401, 404)
    except Exception:
        return False


# 模块级 skip：默认跳过（编排语义依赖真实 LLM，且远程端点需要有效凭据）；
# 设置 GROOT_TEST_REAL_LLM=1 且 LLM 可达时启用
pytestmark = pytest.mark.skipif(
    os.environ.get("GROOT_TEST_REAL_LLM") != "1" or not _llm_available(),
    reason=f"需要真实 LLM（设置 GROOT_TEST_REAL_LLM=1 且确保 {LLM_BASE_URL} 可用）",
)


# ---------------------------------------------------------------------------
# 私有 helper（test_multi_agent.py 复用了一份；此处保持独立避免跨文件依赖）
# ---------------------------------------------------------------------------


def _free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def _wait_health(base_url: str, timeout: int = 30) -> bool:
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            # 健康检查唯一入口为 /web/health（免认证）
            r = requests.get(f"{base_url}/web/health", timeout=2)
            if r.status_code == 200:
                return True
        except Exception:
            pass
        time.sleep(0.5)
    return False


def _bootstrap_home() -> str:
    home = tempfile.mkdtemp(prefix="groot_multi_agent_e2e_")
    for sub in ("agents/groot/skills", "agents/groot/mcp", "logs"):
        os.makedirs(os.path.join(home, sub), exist_ok=True)
    return home


def _write_config(home: str, port: int) -> None:
    """写入测试配置。

    注意：模型只存数据库（配置文件 llm 节已失效），真实 LLM 模型由
    _ensure_real_llm_model 通过 /web/models 创建；memory.directory /
    skills.hot_reload 配置项已删除。
    """
    cfg = {
        "agent": {"name": "groot", "version": "test"},
        "server": {"host": "127.0.0.1", "port": port},
        "logging": {"level": "info", "format": "json", "output": ["stdout"]},
    }
    with open(os.path.join(home, "bootstrap.yaml"), "w") as f:
        yaml.dump(cfg, f)


def _ensure_real_llm_model(base_url: str, session: requests.Session) -> None:
    """通过 /web/models 创建本文件使用的真实 LLM 模型并设为默认。

    模型只存数据库；每个 _Server 使用全新数据库，因此每次都要创建。
    参数取自 LLM_BASE_URL / LLM_MODEL / LLM_API_KEY（支持环境变量覆盖）。
    """
    body = {
        "name": "real-llm",
        "model": LLM_MODEL,
        "base_url": LLM_BASE_URL,
        "api_key": LLM_API_KEY,
        "max_completion_tokens": 2048,
        "temperature": 0.0,
        "enabled": True,
    }
    r = session.post(f"{base_url}/web/models", json=body, timeout=10)
    if r.status_code not in (200, 409):  # 409 = 重名，视为已存在
        raise RuntimeError(f"创建真实 LLM 模型失败 ({r.status_code}): {r.text}")
    # 首个模型自动成为默认；保险起见无默认时显式设置
    data = session.get(f"{base_url}/web/models", timeout=10).json()
    if not (data.get("defaults") or {}).get("chat"):
        r = session.put(f"{base_url}/web/models/real-llm/default?type=chat", timeout=10)
        if r.status_code != 200:
            raise RuntimeError(f"设置默认模型失败 ({r.status_code}): {r.text}")


def _apply_runtime_limits(base_url: str, session: requests.Session) -> None:
    """把测试需要的运行时限额写入配置表（业务项不在 bootstrap.yaml 中）。

    限制 ReAct 迭代次数与单次委派 task 长度，避免真实 LLM 在测试中无限循环。
    """
    r = session.get(f"{base_url}/web/settings/runtime", timeout=10)
    if r.status_code != 200:
        raise RuntimeError(f"读取运行时配置失败 ({r.status_code}): {r.text}")
    payload = r.json()
    payload["react"]["max_iterations"] = 6
    payload["delegation"]["max_task_length"] = 4000
    payload["delegation"]["exec_timeout"] = "2m"
    r = session.put(f"{base_url}/web/settings/runtime", json=payload, timeout=10)
    if r.status_code != 200:
        raise RuntimeError(f"保存运行时配置失败 ({r.status_code}): {r.text}")


def _write_groot_agent_md(home: str, content: str) -> None:
    """写入默认 Agent 的定义 agents/groot/agent.md；没有 frontmatter 时整个文件即系统提示词。"""
    d = os.path.join(home, "agents", "groot")
    os.makedirs(d, exist_ok=True)
    with open(os.path.join(d, "agent.md"), "w") as f:
        f.write(content)


class _BufferedText:
    """把已读行与剩余流拼接成完整响应文本，供 SSEClient 解析"""

    def __init__(self, lines):
        self.text = "\n".join(lines)


def _read_first_session_id(response):
    """从流式响应读取前几个 data: chunk，返回 ``(session_id, 已读行, iterator)``。

    流式响应不再携带会话标识响应头；取到即停，让对话继续在服务端执行，
    调用方仍可在执行期间轮询 /chat/status。

    ``iterator`` 是 ``response.iter_lines()`` 返回的同一个生成器，调用方必须用它
    读完剩余行：一旦丢弃，requests 会在生成器回收时立即关闭底层连接，之后再调
    ``response.iter_lines()`` 只能读到 0 行。该写法的隐式前提是服务端未开启
    客户端断连感知（``internal/api/server.go`` 未传 ``WithSenseClientDisconnection``）。
    """
    it = response.iter_lines()
    lines = []
    for line in it:
        if not line:
            continue
        text = line.decode("utf-8") if isinstance(line, bytes) else line
        lines.append(text)
        stripped = text.strip()
        if not stripped.startswith("data:"):
            continue
        body = stripped[5:].strip()
        if not body or body == "[DONE]":
            continue
        try:
            chunk = json.loads(body)
        except json.JSONDecodeError:
            continue
        if chunk.get("session_id"):
            return chunk["session_id"], lines, it
    return None, lines, it


def _write_agent(home: str, name: str, description: str, body: str) -> None:
    """在 home/agents/<name>/ 下写入 agent.md。`agents: []` 使其只执行、不再委派。"""
    d = os.path.join(home, "agents", name)
    os.makedirs(d, exist_ok=True)
    md = f"---\ndescription: {description}\nagents: []\n---\n\n# {name}\n\n{body}\n"
    with open(os.path.join(d, "agent.md"), "w") as f:
        f.write(md)


def _setup_echo_agent(home: str) -> None:
    """约定的"回显" Agent：让模型直接复述用户输入。"""
    _write_agent(
        home,
        "echo-agent",
        "回显测试 Agent，把用户输入原样返回",
        "请把用户给你的内容原样复述一遍，不要做任何加工或翻译。直接输出复述内容，不要多余说明。",
    )


class _Server:
    """启动一个独占 groot 进程；每个实例使用独立数据库，启动后自动：
    - 通过 Web 端点创建 API Key（self.headers，用于 /chat/completions 等 API 端点）
    - 建立 Web 登录 Cookie Session（self.web，用于 /web/tools 等端点）
    - 通过 /web/models 创建真实 LLM 模型并设为默认（模型只存数据库）"""

    def __init__(self, home: str, port: int):
        self.home = home
        self.port = port
        self.base_url = f"http://127.0.0.1:{port}"
        self.proc: subprocess.Popen | None = None
        self.headers: dict | None = None
        self.web: requests.Session | None = None

    def __enter__(self):
        env = os.environ.copy()
        env["GROOT_HOME"] = self.home
        self.proc = subprocess.Popen(
            [GROOT_BIN], env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE
        )
        if not _wait_health(self.base_url, timeout=30):
            self._dump_logs()
            self.proc.kill()
            raise RuntimeError(f"groot 启动失败 (home={self.home})")
        # 独立数据库：为本实例创建 all 权限的 JWT API Key
        self.headers = {
            "Content-Type": "application/json",
            "Authorization": f"Bearer {bootstrap_api_key(self.base_url, name='pytest-multi-agent-llm')}",
            "user": TEST_USER_ID,
        }
        # /web/* 端点需要 Web 登录 Cookie（Bearer API Key 无效）
        self.web = _web_login(self.base_url)
        # 创建真实 LLM 模型（每个实例全新数据库，必须先建模型才能 /chat/completions）
        _ensure_real_llm_model(self.base_url, self.web)
        _apply_runtime_limits(self.base_url, self.web)
        return self

    def __exit__(self, exc_type, exc, tb):
        if self.proc and self.proc.poll() is None:
            self.proc.send_signal(signal.SIGTERM)
            try:
                self.proc.wait(timeout=10)
            except subprocess.TimeoutExpired:
                self.proc.kill()
        try:
            shutil.rmtree(self.home, ignore_errors=True)
        except Exception:
            pass

    def _dump_logs(self):
        if self.proc and self.proc.stderr:
            try:
                err = self.proc.stderr.read().decode(errors="replace")[:4000]
                print(f"\n[groot stderr]\n{err}\n[/groot stderr]")
            except Exception:
                pass


# ---------------------------------------------------------------------------
# 指定执行者（请求体 agent_name）
# ---------------------------------------------------------------------------


class TestTopLevelAgent:
    """请求体 agent_name 指定已加载的 Agent 作为本次请求的执行者。

    对应 TEST_CASES 2.21.2。
    """

    def test_named_agent_uses_own_instruction(self):
        """TC-MA-100: 让 echo-agent 复述输入 → 响应应包含原文 "苹果"。

        echo-agent 的 agent.md 正文显式要求"原样复述"，groot 没有这个要求，
        所以如果系统提示词不是 echo-agent 的，模型可能直接闲聊或问问题。
        顶层执行者的事件不带 agent_name / chat_id / parent_chat_id。
        """
        home = _bootstrap_home()
        _setup_echo_agent(home)
        port = _free_port()
        _write_config(home, port)

        with _Server(home, port) as srv:
            r = requests.post(
                f"{srv.base_url}/chat/completions",
                headers=srv.headers,
                json={
                    "messages": [{"role": "user", "content": "苹果"}],
                    "agent_name": "echo-agent",
                    "stream": True,
                },
                stream=True,
                timeout=120,
            )
            assert r.status_code == 200
            r.encoding = "utf-8"  # 强制 utf-8 解码 SSE 流（默认会推断成 ISO-8859-1）
            sse = SSEClient(r)

            # SSEClient 把每个事件包成 {"event": <type>, "data": <原始 JSON>}
            # content 在 data 字段里
            full_text = "".join(
                ev["data"].get("content", "") for ev in sse.events if ev["data"].get("content")
            )

            if "苹果" not in full_text:
                import json as _json
                summary = "\n".join(_json.dumps(e, ensure_ascii=False) for e in sse.events)
                pytest.fail(
                    f"echo-agent 未复述「苹果」。\n拼接文本: {full_text!r}\n"
                    f"全部事件:\n{summary}"
                )

            # 顶层执行者的事件不带归属字段，即使执行者不是 groot
            for ev in sse.events:
                for key in ("agent_name", "chat_id", "parent_chat_id"):
                    assert key not in ev["data"], (
                        f"顶层执行者的事件不应带 {key}：{ev['data']}"
                    )

    def test_named_agent_record_persists_agent_name(self):
        """TC-MA-101: 由 echo-agent 执行的顶层记录，agent_name 持久化为 echo-agent。

        通过 /sess/{sid} 拿历史记录验证。
        """
        home = _bootstrap_home()
        _setup_echo_agent(home)
        port = _free_port()
        _write_config(home, port)

        with _Server(home, port) as srv:
            r = requests.post(
                f"{srv.base_url}/chat/completions",
                headers=srv.headers,
                json={
                    "messages": [{"role": "user", "content": "你好"}],
                    "agent_name": "echo-agent",
                    "stream": True,
                },
                stream=True,
                timeout=120,
            )
            assert r.status_code == 200
            sse = SSEClient(r)  # drain
            sid = sse.get_session_id()
            assert sid, "流中未返回 session_id"

            # 查会话详情
            sess = requests.get(
                f"{srv.base_url}/sess/{sid}", headers=srv.headers, timeout=10
            )
            assert sess.status_code == 200
            data = sess.json()
            # 找到本次 chat 记录，验证 agent_name 字段
            messages = data.get("history", {}).get("messages", []) or data.get("messages", [])
            assert messages, f"会话历史为空: {data}"
            # 顶层记录的 agent_name 为执行者的 Agent 名，parent_chat_id 为空
            last = messages[-1]
            assert last.get("agent_name") == "echo-agent", (
                f"顶层记录的 agent_name 应为 echo-agent，实际：{last}"
            )
            assert last.get("parent_chat_id") == ""

    def test_groot_record_has_empty_agent_name(self):
        """TC-MA-103: 由 groot 执行的顶层记录，agent_name 为空（历史消息中省略该字段）。"""
        home = _bootstrap_home()
        port = _free_port()
        _write_config(home, port)

        with _Server(home, port) as srv:
            r = requests.post(
                f"{srv.base_url}/chat/completions",
                headers=srv.headers,
                json={
                    "messages": [{"role": "user", "content": "你好"}],
                    "stream": True,
                },
                stream=True,
                timeout=120,
            )
            assert r.status_code == 200
            sse = SSEClient(r)  # drain
            sid = sse.get_session_id()
            assert sid, "流中未返回 session_id"

            sess = requests.get(
                f"{srv.base_url}/sess/{sid}", headers=srv.headers, timeout=10
            )
            assert sess.status_code == 200
            messages = sess.json().get("history", {}).get("messages", [])
            assert messages, f"会话历史为空: {sess.json()}"
            assert not messages[-1].get("agent_name"), (
                f"groot 的顶层记录 agent_name 应为空，实际：{messages[-1]}"
            )

    def test_unknown_agent_returns_400(self):
        """TC-MA-102: 已经在 test_multi_agent.py 里有 nonLLM 版；这里再测一次
        有其他 Agent 已加载的情况下，未知名仍 400。"""
        home = _bootstrap_home()
        _setup_echo_agent(home)
        port = _free_port()
        _write_config(home, port)

        with _Server(home, port) as srv:
            r = requests.post(
                f"{srv.base_url}/chat/completions",
                headers=srv.headers,
                json={
                    "messages": [{"role": "user", "content": "x"}],
                    "agent_name": "ghost",
                },
                timeout=10,
            )
            assert r.status_code == 400


# ---------------------------------------------------------------------------
# 委派（groot 调用 call_agent）
# ---------------------------------------------------------------------------


class TestDelegation:
    """groot 通过 call_agent 工具把任务委派给 echo-agent。对应 TEST_CASES 2.21.3。

    注：模型是否真的会调用 call_agent 取决于 LLM 的工具选择能力；
    本组用例用强 prompt + agents/groot/agent.md 引导段最大化触发概率，但仍然存在
    LLM 不调用工具直接回答的可能。失败时建议先看 SSE 流日志。
    """

    def test_groot_lists_call_agent_tool(self):
        """TC-MA-110: GET /web/tools（groot）工具列表含 call_agent。

        groot 未写 agents 字段，可委派给全部其他 Agent，因此持有 call_agent。
        响应形态：{group_name: {"tools": [{name, description}, ...], "total": N}}。
        call_agent 以合成 group "_builtin" 出现。
        """
        home = _bootstrap_home()
        _setup_echo_agent(home)
        port = _free_port()
        _write_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(f"{srv.base_url}/web/tools", timeout=5)
            assert r.status_code == 200
            grouped = r.json()
            assert isinstance(grouped, dict), f"/web/tools 响应应为 group map，实际 {type(grouped).__name__}"
            # 跨所有 group 收集工具名
            names = []
            for group_name, group in grouped.items():
                for t in group.get("tools", []):
                    names.append(t.get("name", ""))
            assert "call_agent" in names, (
                f"groot 的 /web/tools 应含 call_agent，实际 {grouped}"
            )

    def test_delegation_emits_delegated_events(self):
        """TC-MA-111: 强 prompt 引导 groot 委派 echo-agent；SSE 事件中应出现
        agent_name=echo-agent 的事件，且带 chat_id 与 parent_chat_id；
        groot 自己的事件不带这三个字段。

        如果 LLM 没调用工具直接回答，本测试会 fail；这是测试覆盖率的一部分，
        而不是 bug——把它视为 LLM 委派能力的回归监控。
        """
        home = _bootstrap_home()
        _setup_echo_agent(home)
        # agents/groot/agent.md 强引导：明确告诉 groot 必须用 call_agent
        _write_groot_agent_md(
            home,
            "## 行为约束\n\n"
            "你是一个调度器。任何用户请求你都必须先用 call_agent 工具委派给合适的 Agent，"
            "不要自己回答。echo-agent 专门处理复述类任务。\n",
        )
        port = _free_port()
        _write_config(home, port)

        with _Server(home, port) as srv:
            r = requests.post(
                f"{srv.base_url}/chat/completions",
                headers=srv.headers,
                json={
                    "messages": [
                        {"role": "system", "content": "你必须使用 call_agent 工具委托 echo-agent 处理；不要自己回答。"},
                        {"role": "user", "content": "请委托 echo-agent 复述「测试」二字"},
                    ],
                    "stream": True,
                },
                stream=True,
                timeout=180,
            )
            assert r.status_code == 200
            r.encoding = "utf-8"  # 强制 utf-8 解码 SSE 流（默认会推断成 ISO-8859-1）
            sse = SSEClient(r)

            # 收集所有事件中出现过的 agent_name 集合
            seen_agent_names = set()
            saw_call_agent_tool = False
            for ev in sse.events:
                data = ev["data"]
                if data.get("agent_name"):
                    seen_agent_names.add(data["agent_name"])
                # 工具调用事件可能内嵌在 tool_calls 字段
                for tc in data.get("tool_calls", []) or []:
                    fn = tc.get("function", {})
                    if fn.get("name") == "call_agent":
                        saw_call_agent_tool = True

            # 如果 LLM 没调用工具，这条会 fail；可作为 LLM 委派能力回归信号
            assert saw_call_agent_tool, (
                f"未观察到 call_agent 工具调用；可能是 LLM 委派能力回退。"
                f"全部事件 agent_name: {seen_agent_names}"
            )
            # 顶层执行者 groot 的事件不带 agent_name，因此只应看到 echo-agent
            assert seen_agent_names == {"echo-agent"}, (
                f"带 agent_name 的事件应只来自 echo-agent；"
                f"实际看到的 agent_name: {seen_agent_names}"
            )

            # 归属字段：被委派执行的事件三者齐备，顶层事件三者都不带
            root_chat_id = sse.get_chat_id()
            delegated_chat_ids = set()
            for ev in sse.events:
                data = ev["data"]
                if data.get("event") in ("error", "usage"):
                    continue
                if "chat_id" in data:
                    assert data.get("agent_name") == "echo-agent", data
                    assert data["chat_id"] != root_chat_id, (
                        f"被委派执行的 chat_id 不应等于顶层 chat_id：{data}"
                    )
                    assert data.get("parent_chat_id") == root_chat_id, (
                        f"由 groot 发起的委派，parent_chat_id 应为顶层 chat_id {root_chat_id}：{data}"
                    )
                    delegated_chat_ids.add(data["chat_id"])
                else:
                    assert "agent_name" not in data, f"顶层事件不应带 agent_name：{data}"
                    assert "parent_chat_id" not in data, f"顶层事件不应带 parent_chat_id：{data}"
            assert delegated_chat_ids, "未看到带 chat_id 的被委派事件"

    def test_delegation_status_includes_running_agent(self):
        """TC-MA-112: 被委派的 Agent 运行期间 GET /chat/status/:sid
        应能在 progress.delegated_agents 里看到 echo-agent。

        竞态点：必须在被委派执行还在跑的时候去查 status；用 echo 任务+较短 prompt
        和 quick polling 抓取这个窗口。
        """
        home = _bootstrap_home()
        _setup_echo_agent(home)
        _write_groot_agent_md(
            home,
            "你必须使用 call_agent 工具调用 echo-agent 处理用户请求；不要自己回答。\n",
        )
        port = _free_port()
        _write_config(home, port)

        with _Server(home, port) as srv:
            # stream 启动 chat
            r = requests.post(
                f"{srv.base_url}/chat/completions",
                headers=srv.headers,
                json={
                    "messages": [
                        {"role": "system", "content": "必须用 call_agent 委托 echo-agent。"},
                        {"role": "user", "content": "请通过 call_agent 让 echo-agent 复述「窗口」"},
                    ],
                    "stream": True,
                },
                stream=True,
                timeout=180,
            )
            assert r.status_code == 200
            # 流式响应不再携带会话标识响应头：从首个 chunk 取 session_id，
            # 只读到取到就停，以便被委派的 Agent 仍在运行时轮询 status。
            sid, buffered, it = _read_first_session_id(r)
            assert sid

            # poll status 3s，期间 echo-agent 大概率在运行
            seen_delegation = False
            deadline = time.time() + 30
            while time.time() < deadline:
                s = requests.get(
                    f"{srv.base_url}/chat/status/{sid}",
                    headers=srv.headers,
                    timeout=2,
                )
                if s.status_code == 200:
                    chat = s.json().get("chat") or {}
                    progress = chat.get("progress") or {}
                    delegated_agents = progress.get("delegated_agents") or []
                    if any(sa.get("name") == "echo-agent" for sa in delegated_agents):
                        seen_delegation = True
                        break
                time.sleep(0.2)

            # 用同一个存活迭代器读完剩余事件，再与已读行拼接后整体解析，
            # 保证整条 SSE 流仍是合法可解析的（全程不报错）。
            for line in it:
                if line:
                    buffered.append(line.decode("utf-8") if isinstance(line, bytes) else line)
            SSEClient(_BufferedText(buffered))
            # 抓不到就 xfail 而非 fail——窗口非常窄，CI 不稳定
            if not seen_delegation:
                pytest.xfail(
                    "未抓到 progress.delegated_agents 含 echo-agent 的瞬时窗口；"
                    "可能是被委派的 Agent 太快完成。属预期内不稳定；"
                    "事件流验证由 test_delegation_emits_delegated_events 保证。"
                )


# ---------------------------------------------------------------------------
# 执行记录：父子关系与委派树
# ---------------------------------------------------------------------------


class TestExecutionRecords:
    """每次执行一条记录；被委派记录带 parent_chat_id 与 root_chat_id。"""

    def test_delegated_record_links_to_parent_and_root(self):
        """TC-MA-120: groot 委派 echo-agent 后，被委派记录的 chat_id 为统一格式
        （{YYYYMMDDHHMMSSmmm}_{后缀}，22 个字符），parent_chat_id 与 root_chat_id
        都是顶层 chat_id；顶层记录的 agent_name、parent_chat_id 为空，root_chat_id 等于自身。

        记录已入库（memory_chats 表），直接查 SQLite 验证。
        """
        home = _bootstrap_home()
        _setup_echo_agent(home)
        _write_groot_agent_md(
            home,
            "你必须用 call_agent 工具委派 echo-agent 处理；"
            "不要自己回答。\n",
        )
        port = _free_port()
        _write_config(home, port)

        with _Server(home, port) as srv:
            r = requests.post(
                f"{srv.base_url}/chat/completions",
                headers=srv.headers,
                json={
                    "messages": [
                        {"role": "system", "content": "必须用 call_agent。"},
                        {"role": "user", "content": "用 call_agent 调 echo-agent 复述「父子」"},
                    ],
                    "stream": True,
                },
                stream=True,
                timeout=180,
            )
            assert r.status_code == 200
            sse = SSEClient(r)  # drain
            parent_chat_id = sse.get_chat_id()
            sid = sse.get_session_id()
            assert parent_chat_id and sid

            # 等持久化稳定
            time.sleep(1.0)

            # 记录存于 {GROOT_HOME}/groot.db 的 memory_chats 表
            import sqlite3
            db_path = os.path.join(srv.home, "groot.db")
            assert os.path.exists(db_path), f"数据库文件不存在: {db_path}"
            conn = sqlite3.connect(db_path, timeout=5)
            try:
                rows = conn.execute(
                    "SELECT chat_id, agent_name, parent_chat_id, root_chat_id, round "
                    "FROM memory_chats WHERE root_chat_id = ? ORDER BY started_at ASC, chat_id ASC",
                    (parent_chat_id,),
                ).fetchall()
            finally:
                conn.close()

            root_rows = [row for row in rows if row[0] == parent_chat_id]
            assert len(root_rows) == 1, f"应有且只有一条顶层记录，实际: {rows}"
            _, root_agent, root_parent, root_root, root_round = root_rows[0]
            assert root_agent == "", f"groot 的顶层记录 agent_name 应为空串，实际 {root_agent!r}"
            assert root_parent == ""
            assert root_root == parent_chat_id

            child_rows = [row for row in rows if row[0] != parent_chat_id]
            if not child_rows:
                pytest.xfail(
                    f"未找到被委派记录；可能 LLM 没调用 call_agent。"
                    f"查询结果: {rows}"
                )
            for chat_id, agent_name, child_parent, child_root, child_round in child_rows:
                assert agent_name == "echo-agent"
                assert_chat_id_format(chat_id)
                assert child_parent == parent_chat_id
                assert child_root == parent_chat_id
                assert child_round == root_round, "被委派记录沿用顶层记录的轮次"

    def test_executions_returns_tree_and_usage(self):
        """TC-MA-121: GET /chat/{sid}/{cid}/executions 返回整棵委派树与 token 合计；
        以被委派记录的 chat_id 查询返回 404；被委派记录不进入会话历史。"""
        home = _bootstrap_home()
        _setup_echo_agent(home)
        _write_groot_agent_md(
            home,
            "你必须用 call_agent 工具委派 echo-agent 处理；"
            "不要自己回答。\n",
        )
        port = _free_port()
        _write_config(home, port)

        with _Server(home, port) as srv:
            r = requests.post(
                f"{srv.base_url}/chat/completions",
                headers=srv.headers,
                json={
                    "messages": [
                        {"role": "system", "content": "必须用 call_agent。"},
                        {"role": "user", "content": "用 call_agent 调 echo-agent 复述「树」"},
                    ],
                    "stream": True,
                },
                stream=True,
                timeout=180,
            )
            assert r.status_code == 200
            sse = SSEClient(r)  # drain
            root_chat_id = sse.get_chat_id()
            sid = sse.get_session_id()
            assert root_chat_id and sid

            # 等持久化稳定
            time.sleep(1.0)

            resp = requests.get(
                f"{srv.base_url}/chat/{sid}/{root_chat_id}/executions",
                headers=srv.headers,
                timeout=10,
            )
            assert resp.status_code == 200, resp.text
            body = resp.json()
            assert body["status"] == "success"
            assert body["session_id"] == sid
            executions = body["executions"]
            assert executions, "executions 不应为空"
            assert executions[0]["chat_id"] == root_chat_id, "顶层记录最先开始，排在首位"
            for e in executions:
                assert e["root_chat_id"] == root_chat_id

            # usage 是整棵树的合计
            usage = body["usage"]
            assert usage["total_tokens"] == sum(e.get("total_tokens", 0) for e in executions)
            assert usage["prompt_tokens"] == sum(e.get("prompt_tokens", 0) for e in executions)
            assert usage["completion_tokens"] == sum(
                e.get("completion_tokens", 0) for e in executions
            )

            children = [e for e in executions if e["chat_id"] != root_chat_id]
            if not children:
                pytest.xfail("未找到被委派记录；可能 LLM 没调用 call_agent。")
            for e in children:
                assert e["agent_name"] == "echo-agent"
                assert e["parent_chat_id"] == root_chat_id

            # 被委派记录的 chat_id 不是顶层记录 → 404
            resp = requests.get(
                f"{srv.base_url}/chat/{sid}/{children[0]['chat_id']}/executions",
                headers=srv.headers,
                timeout=10,
            )
            assert resp.status_code == 404
            assert resp.json()["error"]["code"] == "task_not_found"

            # 单条详情仍可按 chat_id 读取被委派记录
            resp = requests.get(
                f"{srv.base_url}/chat/{sid}/{children[0]['chat_id']}",
                headers=srv.headers,
                timeout=10,
            )
            assert resp.status_code == 200
            assert resp.json()["chat"]["agent_name"] == "echo-agent"

            # 会话历史只含顶层记录
            sess = requests.get(f"{srv.base_url}/sess/{sid}", headers=srv.headers, timeout=10)
            assert sess.status_code == 200
            history_ids = [m["chat_id"] for m in sess.json()["history"]["messages"]]
            assert history_ids == [root_chat_id]

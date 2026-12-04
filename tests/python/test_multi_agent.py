"""
多 Agent 系统测试（统一 Agent 机制）

设计：docs/superpowers/specs/2026-12-03-unified-agent-design.md
用例点清单：tests/TEST_CASES.md 2.21 节

本文件覆盖**无需真实 LLM**的部分：
- Agent 启动期加载行为（agents/ 目录扫描、groot 自动补建）
- /web/agents 列表接口（含 agents 可委派名单，Web 登录 Cookie）
- /web/skills /web/tools + X-Agent-Name 路由（Web 登录 Cookie）
- /chat/completions 的 agent_name 请求体字段校验（unknown_agent → 400）
- /chat/status 响应结构
- groot init 生成的 agents/groot/ 布局

涉及真实 LLM 的端到端用例（指定执行者实际执行 / call_agent 委派）
单独放在 test_multi_agent_real_llm.py，避免 mock LLM 也无法验证 prompt 拼接细节。

每个测试自带独立 GROOT_HOME 与端口，不复用 conftest 的 session 级 server fixture，
原因：Agent 的集合只在启动期扫描一次，必须先写好 agents/ 再启动。
"""

# 兼容 Python 3.9 venv：让 `X | None` 注解惰性求值
from __future__ import annotations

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

from conftest import GROOT_BIN, TEST_AUTH_SECRET, TEST_USER_ID, _web_login, bootstrap_api_key, ensure_default_model


def _free_port() -> int:
    """挑一个空闲端口给独占 server 用，避免与默认 8080 / 已运行的 conftest server 冲突。"""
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


def _write_minimal_config(home: str, port: int) -> None:
    """写入测试用最小配置。

    注意：模型只存数据库（配置文件 llm 节已失效），模型由 ensure_default_model
    通过 /web/models 创建；memory.directory / skills.hot_reload 配置项已删除。
    """
    cfg = {
        "agent": {"name": "groot", "version": "test"},
        "server": {"host": "127.0.0.1", "port": port},
        # 认证始终开启：只需 JWT 签名密钥；API Key 通过 Web 端点创建
        "security": {
            "auth": {
                "secret": TEST_AUTH_SECRET,
            }
        },
        "memory": {"history_window": 20},
        "schedule": {"enabled": False, "max_concurrent_tasks": 1, "sync_interval": "30s"},
        "logging": {"level": "info", "format": "json", "output": ["stdout"]},
        "subagent": {
            "max_concurrency": 5,
            "max_task_length": 4000,
            "max_result_length": 8000,
            "exec_timeout": "5m",
        },
    }
    with open(os.path.join(home, "config.yaml"), "w") as f:
        yaml.dump(cfg, f)


def _write_agent(
    home: str,
    name: str,
    description: str,
    body: str = "测试 Agent 正文",
    agents: list[str] | None = None,
) -> str:
    """在 home/agents/<name>/ 下写入合法 agent.md，返回该目录路径。

    agents 为 None 时不写 agents 字段（可委派给所有其他 Agent）；
    传列表时写入该名单，空列表即 `agents: []`（不委派）。
    """
    d = os.path.join(home, "agents", name)
    os.makedirs(d, exist_ok=True)
    front = f"description: {description}\n"
    if agents is not None:
        front += f"agents: [{', '.join(agents)}]\n"
    md = f"---\n{front}---\n\n# {name}\n\n{body}\n"
    with open(os.path.join(d, "agent.md"), "w") as f:
        f.write(md)
    return d


def _bootstrap_home(extra_dirs: list[str] | None = None) -> str:
    """创建 TempDir 作为独立 GROOT_HOME，预创建必备子目录。
    extra_dirs 用来插入额外目录（例如某些 fixture 测试要预置不合法的 Agent 目录）。
    """
    home = tempfile.mkdtemp(prefix="groot_multi_agent_")
    for sub in ("agents/groot/skills", "agents/groot/mcp", "logs"):
        os.makedirs(os.path.join(home, sub), exist_ok=True)
    for sub in extra_dirs or []:
        os.makedirs(os.path.join(home, sub), exist_ok=True)
    return home


class _Server:
    """启动一个独占 groot 进程，按指定 home + port 跑；上下文管理器自动清理。

    每个实例使用独立数据库，启动后自动：
    - 通过 Web 端点创建 API Key（self.headers，用于 /chat/completions 等 API 端点）
    - 建立 Web 登录 Cookie Session（self.web，用于 /web/agents|skills|tools）
    - 确保模型库中有默认模型（TC-MA-020 等依赖：模型解析先于 agent 校验，
      空模型库时打不存在的 agent 会返回 model_not_found 而非 unknown_agent）
    """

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
        # 不依赖 -p 参数；config.yaml 里 server.port 已设置
        self.proc = subprocess.Popen(
            [GROOT_BIN],
            env=env,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
        )
        if not _wait_health(self.base_url, timeout=30):
            self._dump_logs()
            self.proc.kill()
            raise RuntimeError(f"groot 启动失败 (home={self.home}, port={self.port})")
        # 独立数据库：为本实例创建 all 权限的 JWT API Key
        self.headers = {
            "Content-Type": "application/json",
            "Authorization": f"Bearer {bootstrap_api_key(self.base_url, name='pytest-multi-agent')}",
            "user": TEST_USER_ID,
        }
        # /web/* 端点需要 Web 登录 Cookie（Bearer API Key 无效）
        self.web = _web_login(self.base_url)
        # 模型只存数据库：确保空库中有默认模型
        ensure_default_model(self.base_url)
        return self

    def __exit__(self, exc_type, exc, tb):
        if self.proc and self.proc.poll() is None:
            self.proc.send_signal(signal.SIGTERM)
            try:
                self.proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                self.proc.kill()
        # 保留 home 目录方便排查；CI 上由 tmpdir 机制清理
        try:
            shutil.rmtree(self.home, ignore_errors=True)
        except Exception:
            pass

    def _dump_logs(self):
        """启动失败时把进程 stderr 打印出来，方便 CI 排查。"""
        if self.proc and self.proc.stderr:
            try:
                err = self.proc.stderr.read().decode(errors="replace")[:4000]
                print(f"\n[groot stderr]\n{err}\n[/groot stderr]")
            except Exception:
                pass


# ---------------------------------------------------------------------------
# 12.2.1 Agent 启动期加载（4 用例）
# ---------------------------------------------------------------------------


class TestAgentRegistration:
    """启动期扫描 agents/ 的容错与正确性。对应 TEST_CASES 2.21.1。"""

    def test_no_agents_dir_creates_groot(self):
        """TC-MA-001: agents/ 目录不存在 → 启动时补建 agents/groot/，/web/agents 仅返回 groot。"""
        home = tempfile.mkdtemp(prefix="groot_no_agents_")
        # 故意只建 logs，不建 agents
        os.makedirs(os.path.join(home, "logs"), exist_ok=True)
        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(f"{srv.base_url}/web/agents", timeout=5)
            assert r.status_code == 200
            data = r.json()
            names = [a["name"] for a in data["agents"]]
            assert names == ["groot"], f"应只返回 groot，实际 {names}"
            # groot 的目录、空 agent.md、mcp/、skills/ 由启动补建
            groot_dir = os.path.join(home, "agents", "groot")
            assert os.path.isfile(os.path.join(groot_dir, "agent.md"))
            assert os.path.isdir(os.path.join(groot_dir, "mcp"))
            assert os.path.isdir(os.path.join(groot_dir, "skills"))

    def test_missing_description_skipped(self):
        """TC-MA-002: agent.md 缺 description → 启动跳过该目录，其它正常加载。"""
        home = _bootstrap_home()
        # 合法 Agent
        _write_agent(home, "good-agent", "合法 Agent")
        # 非法：缺 description
        bad_dir = os.path.join(home, "agents", "no-desc")
        os.makedirs(bad_dir, exist_ok=True)
        with open(os.path.join(bad_dir, "agent.md"), "w") as f:
            f.write("---\nmodel: gpt-4\n---\n\n正文\n")

        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(f"{srv.base_url}/web/agents", timeout=5)
            assert r.status_code == 200
            names = [a["name"] for a in r.json()["agents"]]
            assert "good-agent" in names
            assert "no-desc" not in names

    def test_missing_agent_md_skipped(self):
        """TC-MA-003: agent.md 缺失 → 启动跳过该目录。"""
        home = _bootstrap_home()
        _write_agent(home, "good-agent", "合法 Agent")
        # 非法：建目录但不放 agent.md
        os.makedirs(os.path.join(home, "agents", "empty-dir"), exist_ok=True)

        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(f"{srv.base_url}/web/agents", timeout=5)
            names = [a["name"] for a in r.json()["agents"]]
            assert "good-agent" in names
            assert "empty-dir" not in names

    def test_groot_definition_without_frontmatter(self):
        """TC-MA-004: agents/groot/agent.md 没有 frontmatter → groot 正常加载，
        只出现一次，description 为固定文案「默认 Agent」。"""
        home = _bootstrap_home()
        _write_agent(home, "real-agent", "正常的 Agent")
        # groot 的定义只有正文，没有 frontmatter
        with open(os.path.join(home, "agents", "groot", "agent.md"), "w") as f:
            f.write("# 项目规范\n\n- 使用中文回答\n")

        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(f"{srv.base_url}/web/agents", timeout=5)
            data = r.json()
            groot_entries = [a for a in data["agents"] if a["name"] == "groot"]
            assert len(groot_entries) == 1, f"groot 应只出现一次，实际 {groot_entries}"
            assert groot_entries[0]["description"] == "默认 Agent"

    def test_groot_definition_with_description(self):
        """TC-MA-005: agents/groot/agent.md 的 frontmatter 写了 description →
        /web/agents 返回该 description。"""
        home = _bootstrap_home()
        _write_agent(home, "groot", "总调度")

        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(f"{srv.base_url}/web/agents", timeout=5)
            groot_entries = [a for a in r.json()["agents"] if a["name"] == "groot"]
            assert len(groot_entries) == 1
            assert groot_entries[0]["description"] == "总调度"


# ---------------------------------------------------------------------------
# 12.2.2 /agents API（2 用例）
# ---------------------------------------------------------------------------


class TestAgentsAPI:
    """GET /agents 接口。对应 TEST_CASES 2.21.4。"""

    def test_groot_first_then_others_alphabetical(self):
        """TC-MA-010: groot 首位 + 其余 Agent 按字典序。"""
        home = _bootstrap_home()
        # 故意按非字典序写入；返回应自动排序
        _write_agent(home, "zeta-agent", "Z 开头")
        _write_agent(home, "alpha-agent", "A 开头")
        _write_agent(home, "mid-agent", "M 开头")

        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(f"{srv.base_url}/web/agents", timeout=5)
            assert r.status_code == 200
            names = [a["name"] for a in r.json()["agents"]]
            assert names[0] == "groot"
            # 字典序验证
            others = names[1:]
            assert others == sorted(others), f"其余 Agent 应按字典序，实际 {others}"

    def test_each_entry_has_required_fields(self):
        """TC-MA-011: 每条 Agent 含 name / description / skills / agents 字段。"""
        home = _bootstrap_home()
        _write_agent(home, "db-agent", "数据库专家")
        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(f"{srv.base_url}/web/agents", timeout=5)
            data = r.json()
            for a in data["agents"]:
                assert "name" in a
                assert "description" in a
                assert "skills" in a
                assert isinstance(a["skills"], list)
                assert "agents" in a
                assert isinstance(a["agents"], list)

    def test_agents_field_three_states(self):
        """TC-MA-012: agents 字段是解析后的可委派名单。

        - 省略 agents：所有其他 Agent（不含自身、不含 groot）
        - agents: [a, b]：仅列表内的 Agent
        - agents: []：空数组
        - groot 未写 agents：全部其他 Agent
        """
        home = _bootstrap_home()
        _write_agent(home, "open-agent", "未写 agents 字段")
        _write_agent(home, "narrow-agent", "只委派给 leaf-agent", agents=["leaf-agent"])
        _write_agent(home, "leaf-agent", "纯执行者", agents=[])
        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(f"{srv.base_url}/web/agents", timeout=5)
            assert r.status_code == 200
            by_name = {a["name"]: a["agents"] for a in r.json()["agents"]}
            assert by_name["groot"] == ["leaf-agent", "narrow-agent", "open-agent"]
            assert by_name["open-agent"] == ["leaf-agent", "narrow-agent"]
            assert by_name["narrow-agent"] == ["leaf-agent"]
            assert by_name["leaf-agent"] == []

    def test_agents_field_ignores_invalid_items(self):
        """TC-MA-013: agents 列表中的自身、groot 与未加载的名字被忽略，其余项生效。"""
        home = _bootstrap_home()
        _write_agent(
            home, "picky-agent", "列表含无效项",
            agents=["picky-agent", "groot", "ghost-agent", "leaf-agent"],
        )
        _write_agent(home, "leaf-agent", "纯执行者", agents=[])
        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(f"{srv.base_url}/web/agents", timeout=5)
            by_name = {a["name"]: a["agents"] for a in r.json()["agents"]}
            assert by_name["picky-agent"] == ["leaf-agent"]

    def test_definition_endpoint_reads_agent_md(self):
        """TC-MA-014: GET /web/agents/<name>/definition 返回 agent.md 原文，file 恒为 agent.md；
        groot 同样读 agents/groot/agent.md；未加载的名字 404。"""
        home = _bootstrap_home()
        _write_agent(home, "db-agent", "数据库专家")
        with open(os.path.join(home, "agents", "groot", "agent.md"), "w") as f:
            f.write("默认 Agent 的提示词\n")
        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(f"{srv.base_url}/web/agents/db-agent/definition", timeout=5)
            assert r.status_code == 200
            body = r.json()
            assert body["file"] == "agent.md"
            assert "数据库专家" in body["content"]

            r = srv.web.get(f"{srv.base_url}/web/agents/groot/definition", timeout=5)
            assert r.status_code == 200
            assert r.json()["file"] == "agent.md"
            assert r.json()["content"] == "默认 Agent 的提示词\n"

            r = srv.web.get(f"{srv.base_url}/web/agents/ghost-agent/definition", timeout=5)
            assert r.status_code == 404


# ---------------------------------------------------------------------------
# 12.2.3 X-Agent-Name 输入校验（3 用例）
# ---------------------------------------------------------------------------


class TestXAgentNameValidation:
    """/chat/completions 的 agent_name 字段，与 /web/skills /web/tools 的 X-Agent-Name 头校验。

    /chat/completions 是 OpenAI 兼容端点，agent 名改由请求体顶层 agent_name 承载；
    /web/skills /web/tools 不是 OpenAI 兼容端点，仍用 X-Agent-Name 请求头。
    本组用例**只验证错误路径**（unknown_agent → 400 / groot 等价于省略），
    不真实触发 LLM 推理。对应 TEST_CASES 2.21.2 / 2.21.4。
    """

    def test_chat_unknown_agent_returns_400(self):
        """TC-MA-020: POST /chat/completions + agent_name=ghost → 400 unknown_agent。

        执行者校验先于模型解析，未加载的 agent_name 直接得到 unknown_agent。
        """
        home = _bootstrap_home()
        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = requests.post(
                f"{srv.base_url}/chat/completions",
                headers=srv.headers,
                json={
                    "messages": [{"role": "user", "content": "x"}],
                    "agent_name": "ghost-agent",
                },
                timeout=5,
            )
            assert r.status_code == 400
            error = r.json()["error"]
            assert error["code"] == "unknown_agent"
            assert error["param"] == "agent_name"

    def test_skills_unknown_agent_returns_400(self):
        """TC-MA-021: GET /web/skills + X-Agent-Name=ghost → 400 unknown_agent。"""
        home = _bootstrap_home()
        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(
                f"{srv.base_url}/web/skills",
                headers={"X-Agent-Name": "ghost-agent"},
                timeout=5,
            )
            assert r.status_code == 400

    def test_tools_unknown_agent_returns_400(self):
        """TC-MA-022: GET /web/tools + X-Agent-Name=ghost → 400 unknown_agent。"""
        home = _bootstrap_home()
        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(
                f"{srv.base_url}/web/tools",
                headers={"X-Agent-Name": "ghost-agent"},
                timeout=5,
            )
            assert r.status_code == 400


# ---------------------------------------------------------------------------
# 12.2.4 groot 等价于省略（2 用例）
# ---------------------------------------------------------------------------


class TestMainAgentEquivalence:
    """X-Agent-Name=groot 等价于不传 header。"""

    def test_skills_groot_header_equals_omit(self):
        """TC-MA-030: /web/skills + X-Agent-Name=groot vs 不传 → 响应相同。"""
        home = _bootstrap_home()
        _write_agent(home, "db-agent", "数据库专家")
        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r1 = srv.web.get(f"{srv.base_url}/web/skills", timeout=5)
            r2 = srv.web.get(
                f"{srv.base_url}/web/skills",
                headers={"X-Agent-Name": "groot"},
                timeout=5,
            )
            assert r1.status_code == 200 and r2.status_code == 200
            # skills 列表语义上相同；忽略字段顺序
            assert r1.json() == r2.json()

    def test_tools_groot_header_equals_omit(self):
        """TC-MA-031: /web/tools + X-Agent-Name=groot vs 不传 → 响应相同。"""
        home = _bootstrap_home()
        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r1 = srv.web.get(f"{srv.base_url}/web/tools", timeout=5)
            r2 = srv.web.get(
                f"{srv.base_url}/web/tools",
                headers={"X-Agent-Name": "groot"},
                timeout=5,
            )
            assert r1.status_code == 200 and r2.status_code == 200
            assert r1.json() == r2.json()


# ---------------------------------------------------------------------------
# 12.2.5 按 Agent 路由（4 用例）
# ---------------------------------------------------------------------------


class TestAgentRouting:
    """X-Agent-Name=<已加载 Agent> 时 /web/skills /web/tools 返回该 Agent 自己的资源。"""

    def test_skills_agent_returns_own_skills(self):
        """TC-MA-040: 写一个 SKILL.md 进 agents/db-agent/skills/，
        然后 GET /web/skills + X-Agent-Name=db-agent 应能返回它；
        不带 header（groot）看不到它。
        """
        home = _bootstrap_home()
        _write_agent(home, "db-agent", "数据库专家")
        agent_skills_dir = os.path.join(home, "agents", "db-agent", "skills", "sql-review")
        os.makedirs(agent_skills_dir, exist_ok=True)
        with open(os.path.join(agent_skills_dir, "SKILL.md"), "w") as f:
            f.write(
                "---\n"
                "name: sql-review\n"
                'description: "审查 SQL 是否高效"\n'
                "---\n\n# sql-review\n"
            )
        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(
                f"{srv.base_url}/web/skills",
                headers={"X-Agent-Name": "db-agent"},
                timeout=5,
            )
            assert r.status_code == 200
            skills = r.json().get("skills", [])
            names = [s.get("name") for s in skills]
            assert "sql-review" in names, f"未找到 sql-review，实际 {names}"

            # groot 的 skills 位于 agents/groot/skills/，与 db-agent 互不可见
            r = srv.web.get(f"{srv.base_url}/web/skills", timeout=5)
            assert r.status_code == 200
            groot_names = [s.get("name") for s in r.json().get("skills", [])]
            assert "sql-review" not in groot_names

    def test_skills_default_reads_groot_skills(self):
        """TC-MA-043: 不带 header 时 /web/skills 返回 agents/groot/skills/ 下的 skill。"""
        home = _bootstrap_home()
        skill_dir = os.path.join(home, "agents", "groot", "skills", "groot-only")
        os.makedirs(skill_dir, exist_ok=True)
        with open(os.path.join(skill_dir, "SKILL.md"), "w") as f:
            f.write(
                "---\n"
                "name: groot-only\n"
                'description: "默认 Agent 的 skill"\n'
                "---\n\n# groot-only\n"
            )
        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(f"{srv.base_url}/web/skills", timeout=5)
            assert r.status_code == 200
            names = [s.get("name") for s in r.json().get("skills", [])]
            assert "groot-only" in names, f"未找到 groot-only，实际 {names}"

    def test_tools_builtin_group_follows_delegates(self):
        """TC-MA-042: 有可委派对象的 Agent，/web/tools 含 _builtin 分组（call_agent）；
        工具描述只列出它的可委派名单。"""
        home = _bootstrap_home()
        _write_agent(home, "planner", "出行规划", agents=["weather"])
        _write_agent(home, "weather", "查询天气", agents=[])
        _write_agent(home, "booking", "预订", agents=[])
        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(
                f"{srv.base_url}/web/tools",
                headers={"X-Agent-Name": "planner"},
                timeout=5,
            )
            assert r.status_code == 200
            grouped = r.json()
            assert "_builtin" in grouped, f"planner 应有 _builtin 分组，实际 {grouped}"
            tools = grouped["_builtin"]["tools"]
            assert [t["name"] for t in tools] == ["call_agent"]
            assert "weather" in tools[0]["description"]
            assert "booking" not in tools[0]["description"]

            # groot 未写 agents：可委派给全部其他 Agent，同样有 _builtin 分组
            r = srv.web.get(f"{srv.base_url}/web/tools", timeout=5)
            assert r.status_code == 200
            assert "_builtin" in r.json()

    def test_tools_agent_without_delegates_has_no_call_agent(self):
        """TC-MA-041: Agent 写了 `agents: []` 且 mcp/ 为空时，/web/tools 返回的分组里
        不含 call_agent（不是 500）。"""
        home = _bootstrap_home()
        _write_agent(home, "other-agent", "另一个 Agent")
        _write_agent(home, "minimal-agent", "最小化 Agent，无 mcp，不委派", agents=[])
        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = srv.web.get(
                f"{srv.base_url}/web/tools",
                headers={"X-Agent-Name": "minimal-agent"},
                timeout=5,
            )
            assert r.status_code == 200
            grouped = r.json()
            # 形态：{group: {tools: [...]}}；无 MCP 且不委派 → 不含 _builtin 与 call_agent
            assert isinstance(grouped, dict)
            assert "_builtin" not in grouped
            for _, g in grouped.items():
                names = [t.get("name", "") for t in g.get("tools", [])]
                assert "call_agent" not in names, (
                    f"不委派的 Agent 的 /tools 不应含 call_agent，实际 {grouped}"
                )


# ---------------------------------------------------------------------------
# 12.2.6 /chat/status 响应结构（1 用例 - 不需 LLM）
# ---------------------------------------------------------------------------


class TestStatusSubAgents:
    """/chat/status 响应字段验证。真实 LLM 下的 progress.sub_agents 在 real_llm 文件。"""

    def test_status_idle_session_has_chat_null(self):
        """TC-MA-050: 不存在的 session → status=idle, chat=null。"""
        home = _bootstrap_home()
        port = _free_port()
        _write_minimal_config(home, port)

        with _Server(home, port) as srv:
            r = requests.get(
                f"{srv.base_url}/chat/status/never-existed",
                headers=srv.headers,
                timeout=5,
            )
            assert r.status_code == 200
            data = r.json()
            assert data["status"] == "idle"
            assert data["chat"] is None


# ---------------------------------------------------------------------------
# 12.2.7 groot init（3 用例 - 不启 server）
# ---------------------------------------------------------------------------


class TestInit:
    """groot init 子命令行为，对应 TEST_CASES 2.21.6。直接跑 CLI，不启 server。"""

    def test_init_creates_unified_layout(self):
        """TC-MA-060: 全新目录 init 后包含 agents/groot/（agent.md、mcp/、skills/）、logs/、
        bootstrap.yaml，不生成 GROOT.md 与根目录的 skills/、mcp/、subagents/。"""
        home = tempfile.mkdtemp(prefix="groot_init_")
        try:
            r = subprocess.run(
                [GROOT_BIN, "init"],
                env={**os.environ, "GROOT_HOME": home, "HOME": home},
                capture_output=True,
                timeout=10,
            )
            assert r.returncode == 0, f"init 失败: {r.stderr.decode()}"
            groot_dir = os.path.join(home, "agents", "groot")
            assert os.path.isfile(os.path.join(groot_dir, "agent.md"))
            assert os.path.isdir(os.path.join(groot_dir, "mcp"))
            assert os.path.isdir(os.path.join(groot_dir, "skills"))
            assert os.path.isdir(os.path.join(home, "logs"))
            assert os.path.isfile(os.path.join(home, "bootstrap.yaml"))
            for legacy in ("GROOT.md", "skills", "mcp", "subagents"):
                assert not os.path.exists(os.path.join(home, legacy)), f"不应生成 {legacy}"
        finally:
            shutil.rmtree(home, ignore_errors=True)

    def test_init_writes_empty_groot_agent_md(self):
        """TC-MA-061: 全新目录 init 后 agents/groot/agent.md 为空文件；
        「下一步」提示指向 agents/groot/agent.md。"""
        home = tempfile.mkdtemp(prefix="groot_init_")
        try:
            r = subprocess.run(
                [GROOT_BIN, "init"],
                env={**os.environ, "GROOT_HOME": home, "HOME": home},
                capture_output=True,
                timeout=10,
            )
            md_path = os.path.join(home, "agents", "groot", "agent.md")
            assert os.path.exists(md_path)
            assert open(md_path).read() == ""
            assert "agents/groot/agent.md" in r.stdout.decode()
        finally:
            shutil.rmtree(home, ignore_errors=True)

    def test_init_preserves_existing_groot_agent_md(self):
        """TC-MA-062: 已有 agents/groot/agent.md → init 跳过不覆盖。"""
        home = tempfile.mkdtemp(prefix="groot_init_")
        try:
            os.makedirs(os.path.join(home, "agents", "groot"), exist_ok=True)
            custom = "# 我自己的系统提示词\n请别覆盖我。\n"
            md_path = os.path.join(home, "agents", "groot", "agent.md")
            with open(md_path, "w") as f:
                f.write(custom)

            subprocess.run(
                [GROOT_BIN, "init"],
                env={**os.environ, "GROOT_HOME": home, "HOME": home},
                capture_output=True,
                timeout=10,
            )
            assert open(md_path).read() == custom
        finally:
            shutil.rmtree(home, ignore_errors=True)

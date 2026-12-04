"""CLI 命令系统测试（groot init / user reset / status / --help）。

所有会写配置或删用户的用例均使用独立临时 GROOT_HOME（tempfile.mkdtemp），
不碰共享 TEST_HOME：user reset 会清空用户表、init 会写配置文件。

源码依据：
- init（internal/cmd/init.go）：创建 agents/groot/（含 mcp/、skills/）与 logs 目录，
  生成 bootstrap.yaml（权限 0600，全注释模板 → SQLite 本地模式，不含密钥——
  JWT 签名密钥由服务首次启动生成并存入数据库配置表）、空的 agents/groot/agent.md；
  不生成 config.yaml/env.yaml；已存在的文件一律跳过不覆盖。
- user reset（internal/cmd/user.go）：删除用户表全部数据，-y 跳过确认；
  直接读写数据库（SQLite WAL 支持多进程），无需停服，/web/me 的 needs_setup
  实时反映用户表计数。
- status（internal/cmd/status.go）：GET /web/health；服务未运行时打印
  「未检测到运行中的 Groot 实例」并以退出码 0 结束。

用例点：
- TC-CLI-101 groot init 生成 bootstrap.yaml（0600、全注释、不含密钥）/agents/groot/agent.md/子目录，
  不生成 config.yaml/env.yaml
- TC-CLI-102 重复 init 跳过已有文件，bootstrap.yaml 内容不被覆盖
- TC-CLI-103 groot --help 含 init/status/tail/user，不含已移除的 chat/schedule/push/pull/diff 子命令
- TC-CLI-104 groot status 未运行实例：提示未检测到，退出码 0
- TC-CLI-105 groot status 运行中实例（共享服务）：输出健康信息
- TC-CLI-107 user reset 空表：提示「用户表为空」，退出码 0
- TC-CLI-108 独立实例全流程：空库 setup 弱密码 400 → setup 成功 →
  schedule 未启用时 /schedule 返回 503 schedule_unavailable →
  user reset -y 后 /web/me needs_setup 回到 true（无需重启服务）
"""
import os
import shutil
import socket
import stat
import subprocess
import tempfile
import time

import pytest
import requests
import yaml

from conftest import BASE_URL, GROOT_BIN, TEST_HOME, TEST_PORT

pytestmark = pytest.mark.skipif(
    not os.path.exists(GROOT_BIN),
    reason=f"groot 二进制不存在: {GROOT_BIN}（先执行 go build -o dist/groot ./cmd）",
)


def _run_groot(args, home, timeout=30):
    """以指定 GROOT_HOME 运行 groot 子命令，返回 CompletedProcess"""
    env = os.environ.copy()
    env["GROOT_HOME"] = home
    return subprocess.run(
        [GROOT_BIN] + args,
        env=env, capture_output=True, text=True, timeout=timeout,
    )


def _free_port() -> int:
    """向内核申请一个空闲端口（bind 后立即释放）"""
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def _wait_health(port: int, timeout: int = 30) -> bool:
    """等待指定端口的 /web/health 就绪"""
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            if requests.get(f"http://127.0.0.1:{port}/web/health", timeout=2).status_code == 200:
                return True
        except requests.RequestException:
            pass
        time.sleep(0.5)
    return False


@pytest.fixture
def temp_home():
    """独立临时 GROOT_HOME，用后整体删除"""
    home = tempfile.mkdtemp(prefix="groot_cli_test_")
    yield home
    shutil.rmtree(home, ignore_errors=True)


class TestGrootInit:
    """groot init 初始化工作目录"""

    def test_init_creates_files(self, temp_home):
        """TC-CLI-101: 生成 bootstrap.yaml（0600、全注释、不含密钥）、agents/groot/agent.md、子目录，
        不生成 config.yaml/env.yaml"""
        result = _run_groot(["init"], temp_home)
        assert result.returncode == 0, result.stderr
        assert "初始化完成" in result.stdout

        # 子目录（运行时数据已入库，仅保留默认 Agent 的定义目录与日志目录）
        for d in ("agents/groot", "agents/groot/skills", "agents/groot/mcp", "logs"):
            assert os.path.isdir(os.path.join(temp_home, d)), f"缺少目录 {d}"
        # home 根下不生成 GROOT.md 与 skills/、mcp/、subagents/
        for legacy in ("GROOT.md", "skills", "mcp", "subagents"):
            assert not os.path.exists(os.path.join(temp_home, legacy)), \
                f"init 不应在 home 根下生成 {legacy}"

        # bootstrap.yaml：存在、权限 0600
        bootstrap_path = os.path.join(temp_home, "bootstrap.yaml")
        assert os.path.isfile(bootstrap_path)
        mode = stat.S_IMODE(os.stat(bootstrap_path).st_mode)
        assert mode == 0o600, f"bootstrap.yaml 权限应为 0600，实际: {oct(mode)}"

        # 全注释模板：yaml 解析结果为空（无未注释的配置项），
        # 尤其不含未注释的 database 节；且不含密钥（JWT 密钥由服务首次启动写入数据库）
        with open(bootstrap_path) as f:
            content = f.read()
        assert yaml.safe_load(content) is None, "模板应全注释，不含未注释的配置项"
        for line in content.splitlines():
            stripped = line.strip()
            if not stripped or stripped.startswith("#"):
                continue
            assert not stripped.startswith("database:"), "模板不应含未注释的 database: 行"
        assert "secret" not in content, "bootstrap.yaml 不应包含密钥"

        # 默认 Agent 的定义文件存在且为空；不生成 config.yaml / env.yaml
        agent_md = os.path.join(temp_home, "agents", "groot", "agent.md")
        assert os.path.isfile(agent_md)
        assert os.path.getsize(agent_md) == 0, "agents/groot/agent.md 应为空文件"
        assert not os.path.exists(os.path.join(temp_home, "config.yaml")), \
            "init 不应生成 config.yaml"
        assert not os.path.exists(os.path.join(temp_home, "env.yaml")), \
            "init 不应生成 env.yaml"

    def test_init_idempotent_keeps_bootstrap(self, temp_home):
        """TC-CLI-102: 重复 init 跳过已有文件，不覆盖已有的 bootstrap.yaml 内容"""
        assert _run_groot(["init"], temp_home).returncode == 0
        bootstrap_path = os.path.join(temp_home, "bootstrap.yaml")

        # 修改文件内容后重复 init，内容应保持不变（跳过创建、不覆盖）
        marker = "# user-customized-marker\n"
        with open(bootstrap_path, "a") as f:
            f.write(marker)
        with open(bootstrap_path) as f:
            content_before = f.read()

        result = _run_groot(["init"], temp_home)
        assert result.returncode == 0, result.stderr
        assert "已存在，跳过创建" in result.stdout

        with open(bootstrap_path) as f:
            content_after = f.read()
        assert content_after == content_before, "重复 init 不应改变已有 bootstrap.yaml"

    def test_init_unknown_flag(self, temp_home):
        """init 传未知 flag 报错退出（退出码 1）"""
        result = _run_groot(["init", "--bogus"], temp_home)
        assert result.returncode == 1
        assert "unknown flag" in result.stderr


class TestGrootHelp:
    """groot --help 子命令清单"""

    def test_help_lists_subcommands(self, temp_home):
        """TC-CLI-103: 帮助含全部子命令，不含已移除的 chat/schedule/push/pull/diff"""
        result = _run_groot(["--help"], temp_home)
        assert result.returncode == 0
        out = result.stdout
        for sub in ("init", "status", "tail", "user"):
            assert sub in out, f"帮助应包含子命令 {sub}"
        # Chat TUI、调度 CLI 与配置同步 CLI（同步已移至 Web 工作空间）均已移除
        for sub in ("chat", "schedule", "push", "pull", "diff"):
            assert sub not in out, f"帮助不应包含已移除的 {sub} 子命令"


class TestGrootStatus:
    """groot status 实例状态"""

    def test_status_not_running(self, temp_home):
        """TC-CLI-104: 目标端口无实例时打印未检测到提示，退出码 0"""
        port = _free_port()  # 申请后立即释放，该端口上无服务
        result = _run_groot(["status", "-p", str(port)], temp_home)
        assert result.returncode == 0, result.stderr
        assert "未检测到运行中的 Groot 实例" in result.stdout

    def test_status_running_shared(self, server, temp_home):
        """TC-CLI-105: 对共享测试服务输出健康信息（GROOT_HOME=TEST_HOME 读配置端口）"""
        result = _run_groot(["status"], TEST_HOME)
        assert result.returncode == 0, result.stderr
        assert "Groot 实例状态" in result.stdout
        assert "状态:" in result.stdout
        assert f"端口:      {TEST_PORT}" in result.stdout


class TestGrootUserReset:
    """groot user reset 重置 Web 用户"""

    def test_user_reset_empty_table(self, temp_home):
        """TC-CLI-107: 用户表为空时提示无需重置，退出码 0"""
        assert _run_groot(["init"], temp_home).returncode == 0
        result = _run_groot(["user", "reset", "-y"], temp_home)
        assert result.returncode == 0, result.stderr
        assert "用户表为空" in result.stdout

    def test_user_reset_full_flow(self, temp_home):
        """TC-CLI-108: 独立实例：弱密码 setup 400 → setup 成功 → schedule 未启用 503 →
        user reset -y → needs_setup 回到 true（reset 直接写库，无需重启服务）"""
        assert _run_groot(["init"], temp_home).returncode == 0

        port = _free_port()
        base = f"http://127.0.0.1:{port}"
        env = os.environ.copy()
        env["GROOT_HOME"] = temp_home
        proc = subprocess.Popen(
            [GROOT_BIN, "-p", str(port)],
            env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        try:
            assert _wait_health(port), "独立实例启动失败"

            # 空库：needs_setup 为 true
            assert requests.get(f"{base}/web/me", timeout=5).json()["needs_setup"] is True

            # 弱密码（<8 位）setup 400——该场景只在空库时可达（有用户先返回 409）
            r = requests.post(f"{base}/web/setup",
                              json={"username": "admin", "password": "short"}, timeout=5)
            assert r.status_code == 400, r.text

            # 正常 setup 成功，needs_setup 变 false
            r = requests.post(f"{base}/web/setup",
                              json={"username": "admin", "password": "cli-test-pass-1"},
                              timeout=5)
            assert r.status_code == 200, r.text
            assert requests.get(f"{base}/web/me", timeout=5).json()["needs_setup"] is False

            # init 模板 schedule 默认关闭 → scheduleMgr 未注册 → 503 schedule_unavailable
            # （共享测试服务 schedule.enabled=true 且单实例即 Leader，测不到此分支）
            s = requests.Session()
            r = s.post(f"{base}/web/login",
                       json={"username": "admin", "password": "cli-test-pass-1"}, timeout=5)
            assert r.status_code == 200, r.text
            r = s.get(f"{base}/schedule", timeout=5)
            assert r.status_code == 503, r.text
            assert r.json()["error"]["code"] == "schedule_unavailable"

            # user reset -y：直接删库中用户表，无需停服
            result = _run_groot(["user", "reset", "-y"], temp_home)
            assert result.returncode == 0, result.stderr
            assert "已删除" in result.stdout

            # needs_setup 实时回到 true（Count 每次读库）
            assert requests.get(f"{base}/web/me", timeout=5).json()["needs_setup"] is True
        finally:
            proc.terminate()
            try:
                proc.wait(timeout=10)
            except subprocess.TimeoutExpired:
                proc.kill()

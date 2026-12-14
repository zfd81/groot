# tests/python/test_files_api.py
"""
文件面板 API（/web/files/*）系统测试

覆盖：认证要求、路径安全、隐藏/只读规则、scaffold 与文件的增改名删、上传许可、
四类资源导入（POST /web/files/import）、插件隐藏目录与插件同步范围。

已注册的路由（internal/api/router.go）：GET list、GET/PUT content、POST rename、
POST upload、POST upload/prepare、GET download、POST scaffold、POST import、
DELETE /web/files。面板没有「新建空文件」的接口：新文件经 scaffold（skill / mcp /
agent / plugin 模板）、upload 或 import 产生。

上传许可（internal/webfiles/resolver.go CanUploadFile / CanUploadDir）：
- 单文件：agents/<name>/mcp、agents/<name>/skills/<skill> 及其子目录、
  plugins/<name> 及其子目录、logs 等非系统一级目录；
- 目录上传（upload/prepare + 带 relpath 的逐文件上传）：仅 plugins/<name> 及其子目录；
- home 根、agents、任一 agents/<name>、agents/<name>/skills、plugins 不接受上传。

删除：含 SKILL.md 的技能目录（agents/<agent>/skills/<skill>）一次递归删除，
普通目录仍须为空，agents/<agent>/skills 根目录不可删除。

导入使用 multipart：普通字段 kind、agent?（仅 skill / mcp），每个文件的字段名为
urllib.parse.quote(relpath, safe='')。四类资源分别落到 agents/<agent>/skills/<名称>/、
agents/<agent>/mcp/<名称>.json、agents/<名称>/、plugins/<名称>/。

运行方式（用户执行）：cd tests/python && pytest test_files_api.py -v

注意：scaffoldNameRe 要求名称以 ASCII 字母开头（validName 允许字母/数字开头）
（internal/webfiles/scaffold.go、service.go），因此测试沙箱名称
不能以下划线开头，统一使用 pytest- 前缀。
"""

import os
import urllib.parse

import requests
import pytest

from conftest import BASE_URL, TEST_WEB_USER, TEST_WEB_PASS

WEB_USER = os.environ.get("GROOT_WEB_USER", TEST_WEB_USER)
WEB_PASS = os.environ.get("GROOT_WEB_PASS", TEST_WEB_PASS)

FILES = f"{BASE_URL}/web/files"


@pytest.fixture(scope="module")
def web(server):
    """已登录的 Web 会话（Cookie 认证）；登录失败时跳过整个模块"""
    s = requests.Session()
    try:
        resp = s.post(f"{BASE_URL}/web/login", json={
            "username": WEB_USER,
            "password": WEB_PASS,
        }, timeout=10)
    except requests.RequestException as e:
        pytest.skip(f"groot 服务不可达: {e}")
    if resp.status_code != 200:
        pytest.skip(f"Web 登录失败 ({resp.status_code}): {resp.text}")
    yield s


class TestFilesAuth:
    """未登录访问一律 401"""

    def test_list_without_cookie(self, server):
        r = requests.get(f"{FILES}/list", params={"path": ""}, timeout=10)
        assert r.status_code == 401

    def test_save_without_cookie(self, server):
        r = requests.put(f"{FILES}/content",
                         json={"path": "agents/groot/agent.md", "content": "x"}, timeout=10)
        assert r.status_code == 401


class TestFilesSecurity:
    """路径安全与可见性规则"""

    def test_list_root(self, web):
        r = web.get(f"{FILES}/list", params={"path": ""}, timeout=10)
        assert r.status_code == 200
        body = r.json()
        assert body["status"] == "success"
        assert body["home"]

    def test_groot_db_hidden_in_list(self, web):
        r = web.get(f"{FILES}/list", params={"path": ""}, timeout=10)
        names = [e["name"] for e in r.json()["entries"]]
        assert not any(n.startswith("groot.db") for n in names)
        assert ".DS_Store" not in names

    def test_groot_db_direct_access_404(self, web):
        for path in ["groot.db", "groot.db-wal", "groot.db-shm"]:
            r = web.get(f"{FILES}/content", params={"path": path}, timeout=10)
            assert r.status_code == 404, f"{path} 应 404, got {r.status_code}"

    def test_traversal_normalized(self, web):
        # "../" 被锚定归一化到根，不产生越界（归一化为 etc/，通常不存在 → 404）
        r = web.get(f"{FILES}/list", params={"path": "../../etc"}, timeout=10)
        assert r.status_code in (200, 404)

    def test_config_readonly(self, web):
        r = web.get(f"{FILES}/content", params={"path": "bootstrap.yaml"}, timeout=10)
        assert r.status_code == 200
        assert r.json()["readonly"] is True
        r = web.put(f"{FILES}/content",
                    json={"path": "bootstrap.yaml", "content": "x"}, timeout=10)
        assert r.status_code == 403
        r = web.delete(f"{FILES}", params={"path": "bootstrap.yaml"}, timeout=10)
        assert r.status_code == 403


class TestFilesCrud:
    """创建/编辑/改名/删除全流程（agents/groot/skills/pytest-sandbox-skill 沙箱）"""

    SKILL = "pytest-sandbox-skill"

    def test_full_lifecycle(self, web):
        # 0. 清理可能的上次残留（忽略结果）
        for p in [f"agents/groot/skills/{self.SKILL}/note2.md", f"agents/groot/skills/{self.SKILL}/note.md",
                  f"agents/groot/skills/{self.SKILL}/SKILL.md", f"agents/groot/skills/{self.SKILL}"]:
            web.delete(f"{FILES}", params={"path": p}, timeout=10)

        # 1. scaffold 创建 skill（agent 省略时创建到默认 Agent groot 下）
        r = web.post(f"{FILES}/scaffold",
                     json={"kind": "skill", "name": self.SKILL}, timeout=10)
        assert r.status_code == 200, r.text
        skill_md = r.json()["path"]
        assert skill_md == f"agents/groot/skills/{self.SKILL}/SKILL.md"

        # 2. 重名 scaffold → 409
        r = web.post(f"{FILES}/scaffold",
                     json={"kind": "skill", "name": self.SKILL}, timeout=10)
        assert r.status_code == 409

        # 3. skill 目录内新建文件（经 upload）+ 读取 + 保存内容
        skill_dir = f"agents/groot/skills/{self.SKILL}"
        note = f"{skill_dir}/note.md"
        r = web.post(f"{FILES}/upload",
                     data={"path": skill_dir},
                     files={"file": ("note.md", b"draft\n")},
                     timeout=10)
        assert r.status_code == 200, r.text
        r = web.get(f"{FILES}/content", params={"path": note}, timeout=10)
        assert r.status_code == 200, r.text
        assert r.json()["content"] == "draft\n"
        r = web.put(f"{FILES}/content",
                    json={"path": note, "content": "# note\n"}, timeout=10)
        assert r.status_code == 200, r.text
        r = web.get(f"{FILES}/content", params={"path": note}, timeout=10)
        assert r.json()["content"] == "# note\n"

        # 4. 同名文件再次上传 → 409；保存不存在的文件 → 404（保存只接受已存在的文件）
        r = web.post(f"{FILES}/upload",
                     data={"path": skill_dir},
                     files={"file": ("note.md", b"again\n")},
                     timeout=10)
        assert r.status_code == 409
        r = web.put(f"{FILES}/content",
                    json={"path": f"{skill_dir}/missing.md", "content": "x"}, timeout=10)
        assert r.status_code == 404

        # 5. 改名
        note2 = f"agents/groot/skills/{self.SKILL}/note2.md"
        r = web.post(f"{FILES}/rename", json={"from": note, "to": note2}, timeout=10)
        assert r.status_code == 200, r.text

        # 6. 含 SKILL.md 的技能目录一次递归删除 → 200，目录及内容一并消失
        #    （删除前的二次确认由文件树弹出，接口层单次请求完成删除）
        r = web.delete(f"{FILES}", params={"path": skill_dir}, timeout=10)
        assert r.status_code == 200, r.text
        r = web.get(f"{FILES}/list", params={"path": "agents/groot/skills"}, timeout=10)
        assert r.status_code == 200, r.text
        assert self.SKILL not in [e["name"] for e in r.json()["entries"]]
        r = web.get(f"{FILES}/content", params={"path": skill_md}, timeout=10)
        assert r.status_code == 404

    def test_upload_to_mcp(self, web):
        # 清理残留
        web.delete(f"{FILES}", params={"path": "agents/groot/mcp/pytest-upload.json"}, timeout=10)
        r = web.post(f"{FILES}/upload",
                     data={"path": "agents/groot/mcp"},
                     files={"file": ("pytest-upload.json", b'{"name":"t"}')},
                     timeout=10)
        assert r.status_code == 200, r.text
        # 清理
        r = web.delete(f"{FILES}", params={"path": "agents/groot/mcp/pytest-upload.json"}, timeout=10)
        assert r.status_code == 200

    def test_upload_to_logs_allowed(self, web):
        """单文件上传允许 logs 等非系统一级目录"""
        # 清理残留
        web.delete(f"{FILES}", params={"path": "logs/pytest-upload.txt"}, timeout=10)
        r = web.post(f"{FILES}/upload",
                     data={"path": "logs"},
                     files={"file": ("pytest-upload.txt", b"data")},
                     timeout=10)
        assert r.status_code == 200, r.text
        # 清理
        r = web.delete(f"{FILES}", params={"path": "logs/pytest-upload.txt"}, timeout=10)
        assert r.status_code == 200

    def test_upload_to_home_root_forbidden(self, web):
        """home 根不接受上传：根下的一级条目面板删不掉也改不了名"""
        r = web.post(f"{FILES}/upload",
                     data={"path": ""},
                     files={"file": ("pytest-root-upload.txt", b"data")},
                     timeout=10)
        assert r.status_code == 403
        r = web.get(f"{FILES}/list", params={"path": ""}, timeout=10)
        names = [e["name"] for e in r.json()["entries"]]
        assert "pytest-root-upload.txt" not in names


class TestFilesImport:
    """四类资源导入（POST /web/files/import）的端到端用例"""

    SKILL = "pytest-import-skill"
    AGENT = "pytest-import-agent"
    MCP = "pytest-import-mcp"
    PLUGIN = "pytest-import-plugin"

    SKILL_DIR = f"agents/groot/skills/{SKILL}"
    AGENT_DIR = f"agents/{AGENT}"
    MCP_FILE = f"agents/groot/mcp/{MCP}.json"
    PLUGIN_DIR = f"plugins/{PLUGIN}"

    def _delete(self, web, path):
        """清理残留；忽略结果（路径本来就不存在时返回 404）"""
        web.delete(f"{FILES}", params={"path": path}, timeout=10)

    def _cleanup_skill(self, web):
        for path in [f"{self.SKILL_DIR}/SKILL.md", f"{self.SKILL_DIR}/scripts/a.py",
                     self.SKILL_DIR]:
            self._delete(web, path)

    def _cleanup_agent(self, web):
        # 整体递归删除；不要单独删除 agent.md（服务端禁止）
        self._delete(web, self.AGENT_DIR)

    def _cleanup_mcp(self, web):
        self._delete(web, self.MCP_FILE)

    def _cleanup_plugin(self, web):
        self._delete(web, self.PLUGIN_DIR)

    def _import(self, web, kind, files, agent=None):
        """files 为 {相对路径: 内容}；字段名为 url quote 后的相对路径"""
        data = {"kind": kind}
        if agent is not None:
            data["agent"] = agent
        multipart = {
            urllib.parse.quote(relpath, safe=""): (os.path.basename(relpath), content)
            for relpath, content in files.items()
        }
        return web.post(f"{FILES}/import", data=data, files=multipart, timeout=10)

    def test_import_skill(self, web):
        self._cleanup_skill(web)
        content = ("---\nname: pytest-import-skill\ndescription: d\n---\n\nbody\n")
        r = self._import(web, "skill", {
            f"{self.SKILL}/SKILL.md": content,
        }, agent="groot")
        assert r.status_code == 200, r.text
        assert r.json()["path"] == self.SKILL_DIR

        r = web.get(f"{FILES}/content",
                    params={"path": f"{self.SKILL_DIR}/SKILL.md"}, timeout=10)
        assert r.status_code == 200, r.text
        assert "name: pytest-import-skill" in r.json()["content"]

        self._cleanup_skill(web)

    def test_import_agent(self, web):
        self._cleanup_agent(web)
        content = "---\ndescription: d\n---\n\nagent body\n"
        r = self._import(web, "agent", {
            f"{self.AGENT}/agent.md": content,
        })
        assert r.status_code == 200, r.text
        assert r.json()["path"] == self.AGENT_DIR

        r = web.get(f"{FILES}/content",
                    params={"path": f"{self.AGENT_DIR}/agent.md"}, timeout=10)
        assert r.status_code == 200, r.text
        assert "description: d" in r.json()["content"]

        # 导入后在目标目录内补齐空的 mcp/、skills/
        r = web.get(f"{FILES}/list", params={"path": self.AGENT_DIR}, timeout=10)
        assert r.status_code == 200, r.text
        names = {e["name"] for e in r.json()["entries"]}
        assert {"agent.md", "mcp", "skills"} <= names

        self._cleanup_agent(web)

    def test_import_mcp(self, web):
        self._cleanup_mcp(web)
        content = ('{"name":"pytest-import-mcp","type":"stdio","isActive":false}')
        r = self._import(web, "mcp", {
            f"{self.MCP}.json": content,
        }, agent="groot")
        assert r.status_code == 200, r.text
        assert r.json()["path"] == self.MCP_FILE

        r = web.get(f"{FILES}/content", params={"path": self.MCP_FILE}, timeout=10)
        assert r.status_code == 200, r.text
        assert "pytest-import-mcp" in r.json()["content"]

        self._cleanup_mcp(web)

    def test_import_plugin(self, web):
        r = web.get(f"{FILES}/list", params={"path": "plugins"}, timeout=10)
        if r.status_code == 404:
            pytest.skip("plugins 目录不存在（未运行 groot plugins init）")
        assert r.status_code == 200, r.text

        self._cleanup_plugin(web)
        r = self._import(web, "plugin", {
            f"{self.PLUGIN}/app/__init__.py": "",
            f"{self.PLUGIN}/app/main.py": "async def handle(request):\n    return {}\n",
            f"{self.PLUGIN}/requirements.txt": "",
        })
        assert r.status_code == 200, r.text
        assert r.json()["path"] == self.PLUGIN_DIR

        r = web.get(f"{FILES}/content",
                    params={"path": f"{self.PLUGIN_DIR}/app/main.py"}, timeout=10)
        assert r.status_code == 200, r.text
        assert "async def handle" in r.json()["content"]

        self._cleanup_plugin(web)

    def test_import_skill_conflict(self, web):
        self._cleanup_skill(web)
        content = "---\nname: pytest-import-skill\ndescription: d\n---\n"
        files = {f"{self.SKILL}/SKILL.md": content}
        r = self._import(web, "skill", files, agent="groot")
        assert r.status_code == 200, r.text

        # 重复导入同一 Skill → 409，不覆盖
        r = self._import(web, "skill", files, agent="groot")
        assert r.status_code == 409, r.text

        self._cleanup_skill(web)

    def test_import_missing_required_file(self, web):
        self._cleanup_skill(web)
        # 只传 scripts/a.py，缺少根下 SKILL.md → 400，原因包含 SKILL.md
        r = self._import(web, "skill", {
            f"{self.SKILL}/scripts/a.py": "print('x')\n",
        }, agent="groot")
        assert r.status_code == 400, r.text
        assert "SKILL.md" in r.json()["error"]["message"]

        self._cleanup_skill(web)

    def test_plugin_infrastructure_hidden(self, web):
        r = web.get(f"{FILES}/list", params={"path": "plugins"}, timeout=10)
        if r.status_code == 404:
            pytest.skip("plugins 目录不存在（未运行 groot plugins init）")
        assert r.status_code == 200, r.text
        names = {e["name"] for e in r.json()["entries"]}
        assert not ({".sdk", ".venv", "_template"} & names)

        # 基础设施目录直接访问返回 404
        for path in ["plugins/.venv/bin/python", "plugins/.sdk", "plugins/_template"]:
            r = web.get(f"{FILES}/content", params={"path": path}, timeout=10)
            assert r.status_code == 404, f"{path} 应 404, got {r.status_code}"


class TestSyncPluginsScope:
    """配置同步的 plugins 范围：local 模式 409 sync_disabled，数据库模式 200"""

    def test_sync_diff_plugins_scope(self, web):
        r = web.post(f"{BASE_URL}/web/sync/diff",
                     json={"paths": ["plugins"]}, timeout=10)
        if r.status_code == 409:
            body = r.json()
            assert body.get("error", {}).get("code") == "sync_disabled", body
        else:
            assert r.status_code == 200, r.text
            assert r.json()["status"] == "success"

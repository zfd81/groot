"""
默认 Agent 定义文件（agents/groot/agent.md）运行期间改动测试
测试服务运行期间写入、修改、删除 agents/groot/agent.md 后，对话请求照常可用

注意: agent.md 只在服务启动时读取并解析一次，运行期间不读取；本文件使用 session 级
server，这里对文件的任何改动都不会进入正在运行的服务的系统提示词（重启后才生效），
groot 始终按启动时加载的定义执行。因此各用例只断言对话返回 200 并能读完 SSE 流。
启动时的加载与解析规则由 Go 单元测试（internal/agent/agent_registry_test.go）与
test_multi_agent.py（先写定义再启动服务）覆盖。agents/groot/ 目录由服务启动时创建。
"""

import pytest
import requests
import os
import time
from conftest import BASE_URL, TEST_HOME


GROOT_AGENT_DIR = f"{TEST_HOME}/agents/groot"
GROOT_AGENT_MD = f"{GROOT_AGENT_DIR}/agent.md"


def _write_agent_md(content: str) -> None:
    """写入默认 Agent 的定义文件。"""
    os.makedirs(GROOT_AGENT_DIR, exist_ok=True)
    with open(GROOT_AGENT_MD, "w") as f:
        f.write(content)


def _remove_agent_md() -> None:
    """删除默认 Agent 的定义文件（不存在时忽略）。"""
    if os.path.exists(GROOT_AGENT_MD):
        os.remove(GROOT_AGENT_MD)


def _reset_agent_md() -> None:
    """恢复为空的定义文件（与 groot init 及启动补建的初始状态一致）。"""
    _write_agent_md("")


def _chat_ok(api_headers, text: str) -> None:
    """发送一次流式对话并消费完整 SSE 流，断言 HTTP 200。"""
    response = requests.post(
        f"{BASE_URL}/chat/completions",
        headers=api_headers,
        json={"messages": [{"role": "user", "content": text}], "stream": True},
        stream=True
    )

    assert response.status_code == 200
    # SSE 响应需要消费完整内容
    for line in response.iter_lines():
        if line:
            pass  # 消费 SSE 流


class TestGrootMdRuntimeEdits:
    """运行期间改动 agents/groot/agent.md 不影响对话可用"""

    def test_create_groot_md_keeps_service_available(self, server, api_headers):
        """TC-GROOTMD-001: 运行期间写入 agents/groot/agent.md 后对话照常可用"""
        # 确保定义文件不存在
        _remove_agent_md()

        # 写入定义文件
        _write_agent_md("""# 测试规范

- 使用中文回答
- 代码使用 Go 语言风格
""")

        # 等待文件落盘
        time.sleep(1)

        # 发送 chat 请求验证服务可用（写入的内容重启后才生效）
        _chat_ok(api_headers, "你好，请用一句话介绍自己")

        # 清理
        _reset_agent_md()

    def test_modify_groot_md_keeps_service_available(self, server, api_headers):
        """TC-GROOTMD-002: 运行期间修改 agents/groot/agent.md 后对话照常可用"""
        # 写入初始内容
        _write_agent_md("""# 规范V1

- 版本1的规范
""")

        time.sleep(1)

        # 修改内容
        _write_agent_md("""# 规范V2

- 版本2的规范
- 这是更新后的内容
""")

        # 等待文件落盘
        time.sleep(1)

        # 发送请求验证服务可用
        _chat_ok(api_headers, "测试")

        # 清理
        _reset_agent_md()

    def test_delete_groot_md_keeps_service_available(self, server, api_headers):
        """TC-GROOTMD-003: 运行期间删除 agents/groot/agent.md 后 groot 仍按启动时加载的定义执行"""
        _write_agent_md("""# 测试规范

- 特定规范内容
""")

        time.sleep(1)

        # 删除前对话可用
        _chat_ok(api_headers, "你好")

        # 删除定义文件
        _remove_agent_md()

        time.sleep(1)

        # 验证删除后仍可正常工作（groot 不会因文件缺失而不可用）
        _chat_ok(api_headers, "你好")

        # 清理：恢复空的定义文件
        _reset_agent_md()

    def test_groot_md_not_exists_works_normal(self, server, api_headers):
        """TC-GROOTMD-004: 运行期间 agents/groot/agent.md 不存在时正常工作"""
        # 确保定义文件不存在
        _remove_agent_md()

        time.sleep(1)

        # 发送请求，验证服务正常
        _chat_ok(api_headers, "你好，请介绍自己")

        # 清理：恢复空的定义文件
        _reset_agent_md()

    def test_groot_md_emptied_keeps_service_available(self, server, api_headers):
        """TC-GROOTMD-005: 运行期间把 agents/groot/agent.md 清空后对话照常可用"""
        # 先写入有内容的文件
        _write_agent_md("""# 规范

- 测试内容
""")

        time.sleep(1)

        # 清空文件（写入空内容）
        _write_agent_md("")

        time.sleep(1)

        # 验证服务正常
        _chat_ok(api_headers, "测试")

    def test_groot_md_large_content(self, server, api_headers):
        """TC-GROOTMD-006: 运行期间写入大内容的 agents/groot/agent.md 后对话照常可用"""
        _write_agent_md("""# 项目规范

## 代码规范

1. 使用 Go 语言
2. 遵循标准格式化
3. 添加必要的注释

## 响应规范

1. 使用中文回答
2. 结构清晰
3. 包含代码示例

## 错误处理

1. 记录错误日志
2. 返回友好提示
3. 提供解决方案

## 安全规范

1. 验证输入参数
2. 处理边界情况
3. 防止注入攻击
""")

        time.sleep(1)

        # 验证服务可用
        _chat_ok(api_headers, "你好")

        # 清理
        _reset_agent_md()


class TestGrootMdPosition:
    """带请求内容的对话在定义文件被改写后照常可用"""

    def test_groot_md_with_marker_keeps_service_available(self, server, api_headers):
        """TC-GROOTMD-007: 运行期间写入含特征标记的 agent.md 后，带请求内容的对话照常可用

        正文与请求 prompt 的先后顺序由 Go 单元测试 TestBuild_SystemPromptOrder 覆盖。
        """
        # 写入具有明显特征的正文（重启后才进入系统提示词）
        _write_agent_md("""# 测试

IMPORTANT_START_MARKER
""")

        time.sleep(1)

        # 发送请求
        _chat_ok(api_headers, "测试 prompt 内容")

        # 清理
        _reset_agent_md()


class TestGrootMdMultipleChanges:
    """agents/groot/agent.md 多次修改测试"""

    def test_rapid_modifications(self, server, api_headers):
        """TC-GROOTMD-008: 快速多次修改"""
        # 快速多次修改（运行期间不读取该文件，服务不受影响）
        for i in range(5):
            _write_agent_md(f"""# 版本{i}

- 规范版本{i}
""")
            time.sleep(0.5)  # 500ms 间隔

        # 等待最后一次落盘
        time.sleep(1)

        # 验证
        _chat_ok(api_headers, "测试")

        # 清理
        _reset_agent_md()


class TestGrootMdSpecialCases:
    """agents/groot/agent.md 特殊情况测试"""

    def test_groot_md_with_yaml_frontmatter(self, server, api_headers):
        """TC-GROOTMD-009: 运行期间写入带 YAML frontmatter 的 agents/groot/agent.md 后对话照常可用"""
        _write_agent_md("""---
project: groot
version: 1.0
---

# 项目规范

- 使用中文
""")

        time.sleep(1)

        # 验证服务可用
        _chat_ok(api_headers, "你好")

        # 清理
        _reset_agent_md()

    def test_groot_md_with_code_blocks(self, server, api_headers):
        """TC-GROOTMD-010: 运行期间写入含代码块的 agents/groot/agent.md 后对话照常可用"""
        _write_agent_md("""# 代码规范

示例代码：

```go
func main() {
    fmt.Println("Hello")
}
```

- 使用 Go 语言
""")

        time.sleep(1)

        # 验证服务可用
        _chat_ok(api_headers, "测试代码")

        # 清理
        _reset_agent_md()

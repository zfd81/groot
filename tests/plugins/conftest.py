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

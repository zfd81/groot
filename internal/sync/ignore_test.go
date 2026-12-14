package sync

import "testing"

// TestIsIgnoredPath 覆盖被忽略与不被忽略两类路径。
// 重点是「文件名恰好包含但不等于被忽略名」的情况(如 my.DS_Store.md)
// 不应被误伤,以及多层目录下的判断与顶层一致。
func TestIsIgnoredPath(t *testing.T) {
	ignored := []string{
		"agents/.DS_Store",
		"agents/weather/skills/.DS_Store",
		".DS_Store",
		"agents/groot/skills/Thumbs.db",
		"agents/groot/skills/weather/._SKILL.md",
		"agents/groot/skills/weather/SKILL.md.tmp",
		"probe.tmp",
	}
	for _, p := range ignored {
		if !IsIgnoredPath(p) {
			t.Errorf("IsIgnoredPath(%q) = false, want true", p)
		}
	}

	kept := []string{
		"config.yaml",
		"agents/groot/agent.md",
		"agents/groot/skills/weather/SKILL.md",
		"agents/weather/agent.md",
		"agents/groot/skills/my.DS_Store.md",      // 含被忽略名但不等于它
		"agents/groot/skills/DS_Store",            // 无前导点
		"agents/groot/skills/weather/tmp/note.md", // 目录叫 tmp,文件本身不是 .tmp
		"agents/groot/skills/_private.md",         // 单下划线,不是 AppleDouble 的 "._"
	}
	for _, p := range kept {
		if IsIgnoredPath(p) {
			t.Errorf("IsIgnoredPath(%q) = true, want false", p)
		}
	}
}

// TestIsIgnoredPath_ImportStagingAnyLevel 验证任意层级的 .groot-import-*
// 导入暂存目录及其内容都不参与同步，与 webfiles.Resolver.Hidden 的判定一致。
func TestIsIgnoredPath_ImportStagingAnyLevel(t *testing.T) {
	ignored := []string{
		"agents/.groot-import-x/a",
		"agents/groot/skills/.groot-import-abc/SKILL.md",
		"agents/groot/mcp/.groot-import-q/x.json",
		"plugins/p/.groot-import-z/a",
	}
	for _, p := range ignored {
		if !IsIgnoredPath(p) {
			t.Errorf("IsIgnoredPath(%q) = false, want true", p)
		}
	}

	kept := []string{
		"agents/groot/skills/s/SKILL.md",
		"plugins/plugin.yaml",
	}
	for _, p := range kept {
		if IsIgnoredPath(p) {
			t.Errorf("IsIgnoredPath(%q) = true, want false", p)
		}
	}
}

// TestIsIgnoredPath_PluginExclusions 验证 plugins 下的基础设施与运行资产不参与同步:
// SDK、虚拟环境、模板、导入暂存目录、插件根 models 目录、__pycache__ 段与 *.pyc。
// 这些规则只对 plugins 下路径生效,插件源码与 plugin.yaml 不受影响。
func TestIsIgnoredPath_PluginExclusions(t *testing.T) {
	ignored := []string{
		"plugins/.sdk/x.py",
		"plugins/.venv/bin/python",
		"plugins/_template/app/main.py",
		"plugins/web_search/models/weights.bin",
		"plugins/web_search/app/__pycache__/main.pyc",
		"plugins/web_search/app/main.pyc",
		"plugins/.groot-import-x/a.py",
	}
	for _, p := range ignored {
		if !IsIgnoredPath(p) {
			t.Errorf("IsIgnoredPath(%q) = false, want true", p)
		}
	}

	kept := []string{
		"plugins/web_search/app/main.py",
		"plugins/web_search/requirements.txt",
		"plugins/plugin.yaml",
	}
	for _, p := range kept {
		if IsIgnoredPath(p) {
			t.Errorf("IsIgnoredPath(%q) = true, want false", p)
		}
	}
}

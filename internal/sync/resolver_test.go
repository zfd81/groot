package sync

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

// TestResolveLocalPaths_ExpandsAgents 验证类别目录 agents 展开为 agents/<name>。
func TestResolveLocalPaths_ExpandsAgents(t *testing.T) {
	homeDir := t.TempDir()
	os.MkdirAll(filepath.Join(homeDir, "agents", "groot", "skills", "weather"), 0755)
	os.MkdirAll(filepath.Join(homeDir, "agents", "db-agent", "mcp"), 0755)

	paths, err := ResolveLocalPaths(homeDir, []string{"agents"})
	if err != nil {
		t.Fatalf("ResolveLocalPaths: %v", err)
	}
	sort.Strings(paths)
	want := []string{"agents/db-agent", "agents/groot"}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("paths = %v, want %v", paths, want)
	}
}

func TestResolveLocalPaths_SpecificSkill(t *testing.T) {
	homeDir := t.TempDir()
	os.MkdirAll(filepath.Join(homeDir, "agents", "groot", "skills", "weather"), 0755)

	paths, err := ResolveLocalPaths(homeDir, []string{"agents/groot/skills/weather"})
	if err != nil {
		t.Fatalf("ResolveLocalPaths: %v", err)
	}
	if len(paths) != 1 || paths[0] != "agents/groot/skills/weather" {
		t.Errorf("expected [agents/groot/skills/weather], got %v", paths)
	}
}

// TestResolveLocalPaths_AgentSubdirsNotExpanded 验证只有 agents 是类别目录：
// Agent 目录内的 skills / mcp 作为整体返回，不再展开一级子项。
func TestResolveLocalPaths_AgentSubdirsNotExpanded(t *testing.T) {
	homeDir := t.TempDir()
	os.MkdirAll(filepath.Join(homeDir, "agents", "groot", "skills", "weather"), 0755)
	os.MkdirAll(filepath.Join(homeDir, "agents", "groot", "mcp"), 0755)
	os.WriteFile(filepath.Join(homeDir, "agents", "groot", "mcp", "db.json"), []byte("{}"), 0644)

	for _, p := range []string{"agents/groot/skills", "agents/groot/mcp"} {
		paths, err := ResolveLocalPaths(homeDir, []string{p})
		if err != nil {
			t.Fatalf("ResolveLocalPaths(%s): %v", p, err)
		}
		if len(paths) != 1 || paths[0] != p {
			t.Errorf("expected [%s], got %v", p, paths)
		}
	}
}

func TestResolveLocalPaths_FileResource(t *testing.T) {
	homeDir := t.TempDir()
	os.MkdirAll(filepath.Join(homeDir, "agents", "groot"), 0755)
	os.WriteFile(filepath.Join(homeDir, "agents", "groot", "agent.md"), []byte("# groot\n"), 0644)

	paths, err := ResolveLocalPaths(homeDir, []string{"agents/groot/agent.md"})
	if err != nil {
		t.Fatalf("ResolveLocalPaths: %v", err)
	}
	if len(paths) != 1 || paths[0] != "agents/groot/agent.md" {
		t.Errorf("expected [agents/groot/agent.md], got %v", paths)
	}
}

// TestResolveLocalPaths_DefaultAll 验证不指定路径时只展开 agents 下的 Agent 目录：
// home 根下白名单之外的条目（哪怕名字是 skills / mcp）不进入结果。
func TestResolveLocalPaths_DefaultAll(t *testing.T) {
	homeDir := t.TempDir()
	os.MkdirAll(filepath.Join(homeDir, "agents", "groot"), 0755)
	os.MkdirAll(filepath.Join(homeDir, "skills", "w"), 0755)
	os.MkdirAll(filepath.Join(homeDir, "mcp"), 0755)
	os.WriteFile(filepath.Join(homeDir, "bootstrap.yaml"), []byte(""), 0644)

	paths, err := ResolveLocalPaths(homeDir, nil) // nil = all
	if err != nil {
		t.Fatalf("ResolveLocalPaths: %v", err)
	}
	want := []string{"agents/groot"}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("paths = %v, want %v", paths, want)
	}
}

// TestResolveLocalPaths_DefaultAllWithoutAgentsDir 验证 agents 目录不存在时结果为空。
func TestResolveLocalPaths_DefaultAllWithoutAgentsDir(t *testing.T) {
	paths, err := ResolveLocalPaths(t.TempDir(), nil)
	if err != nil {
		t.Fatalf("ResolveLocalPaths: %v", err)
	}
	if len(paths) != 0 {
		t.Errorf("paths = %v, want empty", paths)
	}
}

func TestResolveLocalPaths_InvalidPath(t *testing.T) {
	homeDir := t.TempDir()
	_, err := ResolveLocalPaths(homeDir, []string{"env.yaml"})
	if err == nil {
		t.Error("expected error for env.yaml, got nil")
	}
}

func TestResolveLocalPaths_SkillFileDirect(t *testing.T) {
	homeDir := t.TempDir()
	_, err := ResolveLocalPaths(homeDir, []string{"agents/groot/skills/weather/SKILL.md"})
	if err == nil {
		t.Error("expected error for direct skill file path")
	}
}

// TestResolveLocalPaths_ImportStagingSkipped 验证类别目录展开时跳过
// .groot-import-* 导入暂存目录，不把它当成资源对象。
func TestResolveLocalPaths_ImportStagingSkipped(t *testing.T) {
	homeDir := t.TempDir()
	os.MkdirAll(filepath.Join(homeDir, "agents", ".groot-import-x"), 0755)
	os.MkdirAll(filepath.Join(homeDir, "agents", "bot"), 0755)

	paths, err := ResolveLocalPaths(homeDir, []string{"agents"})
	if err != nil {
		t.Fatalf("ResolveLocalPaths: %v", err)
	}
	want := []string{"agents/bot"}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("paths = %v, want %v", paths, want)
	}
}

// TestResolveLocalPaths_PluginsCategory 验证 plugins 像 agents 一样按一级子项展开，
// 跳过插件基础设施目录（.sdk），保留插件全局配置 plugin.yaml。
func TestResolveLocalPaths_PluginsCategory(t *testing.T) {
	homeDir := t.TempDir()
	os.MkdirAll(filepath.Join(homeDir, "plugins", "web_search"), 0755)
	os.MkdirAll(filepath.Join(homeDir, "plugins", ".sdk"), 0755)
	os.WriteFile(filepath.Join(homeDir, "plugins", "plugin.yaml"), []byte("permission: {}\n"), 0644)

	paths, err := ResolveLocalPaths(homeDir, []string{"plugins"})
	if err != nil {
		t.Fatalf("ResolveLocalPaths: %v", err)
	}
	sort.Strings(paths)
	want := []string{"plugins/plugin.yaml", "plugins/web_search"}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("paths = %v, want %v", paths, want)
	}
}

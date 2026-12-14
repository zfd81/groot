package sync

import (
	"errors"
	"strings"
	"testing"
)

// TestValidateSyncPath_AgentsRootOnly 锁定 agents 白名单根的边界：
// 根级 skills / mcp / subagents、根级定义文件与节点本地配置都不在同步范围内。
// （plugins 根见 TestValidateSyncPath_Plugins。）
func TestValidateSyncPath_AgentsRootOnly(t *testing.T) {
	accepted := []string{
		"agents",
		"agents/a",
		"agents/a/agent.md",
		"agents/a/mcp/x.json",
		"agents/a/skills",
	}
	for _, p := range accepted {
		if err := ValidateSyncPath(p); err != nil {
			t.Errorf("ValidateSyncPath(%q) = %v, want nil", p, err)
		}
	}

	rejected := []string{
		"skills/x",
		"mcp/x.json",
		"subagents/a",
		"GROOT.md",
		"bootstrap.yaml",
		"config.yaml",
		"agentsfoo/a",
		"agents/../bootstrap.yaml",
		"../etc/passwd",
	}
	for _, p := range rejected {
		if err := ValidateSyncPath(p); err == nil || !errors.Is(err, ErrInvalidPath) {
			t.Errorf("ValidateSyncPath(%q) = %v, want ErrInvalidPath", p, err)
		}
	}
}

func TestValidateSyncPath_Rejected(t *testing.T) {
	cases := []string{"env.yaml", "logs", "memory", "cluster", "../etc/passwd", ""}
	for _, p := range cases {
		if err := ValidateSyncPath(p); err == nil {
			t.Errorf("expected error for %q, got nil", p)
		}
	}
}

// TestValidateSyncPath_SkillFileInsideAgentRejected 锁定 skill 必须整目录操作：
// skill 目录内的任何路径被拒绝，错误文本指向应当操作的 skill 目录。
func TestValidateSyncPath_SkillFileInsideAgentRejected(t *testing.T) {
	for _, p := range []string{
		"agents/a/skills/s/SKILL.md",
		"agents/a/skills/s/scripts/run.sh",
	} {
		err := ValidateSyncPath(p)
		if err == nil {
			t.Errorf("ValidateSyncPath(%q) = nil, want error", p)
			continue
		}
		if !strings.Contains(err.Error(), `"agents/a/skills/s"`) {
			t.Errorf("error for %q should point at \"agents/a/skills/s\", got: %v", p, err)
		}
	}

	if err := ValidateSyncPath("agents/a/skills/s"); err != nil {
		t.Errorf("ValidateSyncPath(skill dir) = %v, want nil", err)
	}
}

// TestValidateSyncPath_SentinelErr 锁定哨兵契约：所有校验错误都能被
// errors.Is(err, ErrInvalidPath) 识别（HTTP handler 依赖它映射 400），
// 且用户可见文本不含哨兵消息（CLI 直接打印 err.Error()）。
func TestValidateSyncPath_SentinelErr(t *testing.T) {
	cases := []string{"", "../etc/passwd", "env.yaml", "agents/a/skills/s/SKILL.md"}
	for _, p := range cases {
		err := ValidateSyncPath(p)
		if err == nil {
			t.Fatalf("expected error for %q, got nil", p)
		}
		if !errors.Is(err, ErrInvalidPath) {
			t.Errorf("errors.Is(err, ErrInvalidPath) = false for %q: %v", p, err)
		}
		if got := err.Error(); got == ErrInvalidPath.Error() {
			t.Errorf("error for %q lost its detail message: %q", p, got)
		}
	}
}

// TestValidateSyncPath_ImportStagingRejected 验证任意层级的 .groot-import-*
// 导入暂存目录都不可作为同步路径操作（不限于 plugins 下）。
func TestValidateSyncPath_ImportStagingRejected(t *testing.T) {
	for _, p := range []string{
		"agents/.groot-import-x",
		"agents/groot/skills/.groot-import-abc",
	} {
		err := ValidateSyncPath(p)
		if err == nil || !errors.Is(err, ErrInvalidPath) {
			t.Errorf("ValidateSyncPath(%q) = %v, want ErrInvalidPath", p, err)
		}
	}
}

// TestValidateSyncPath_Plugins 锁定 plugins 根与插件资源可同步，
// 插件基础设施目录（.sdk、.venv、_template、.groot-import-*）不可同步。
func TestValidateSyncPath_Plugins(t *testing.T) {
	accepted := []string{
		"plugins",
		"plugins/web_search",
		"plugins/web_search/app/main.py",
	}
	for _, p := range accepted {
		if err := ValidateSyncPath(p); err != nil {
			t.Errorf("ValidateSyncPath(%q) = %v, want nil", p, err)
		}
	}

	rejected := []string{
		"plugins/.sdk/x",
		"plugins/.venv/bin/python",
		"plugins/_template/app/main.py",
		"plugins/.groot-import-x/a",
	}
	for _, p := range rejected {
		err := ValidateSyncPath(p)
		if err == nil || !errors.Is(err, ErrInvalidPath) {
			t.Errorf("ValidateSyncPath(%q) = %v, want ErrInvalidPath", p, err)
		}
	}
}

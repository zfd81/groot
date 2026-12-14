package sync

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestBuildWebDiff_SortsAndLabelsEntries(t *testing.T) {
	d := DiffResult{
		Added:    []string{"agents/a/skills/weather/SKILL.md"},
		Modified: []string{"agents/groot/agent.md"},
		Removed:  []string{"agents/a/mcp/db.json"},
		Same:     []string{"agents/a/skills/translator/SKILL.md"},
		Remote: map[string]RemoteMeta{
			"agents/a/skills/weather/SKILL.md": {Deleted: true, UpdatedAt: time.UnixMilli(1757734800000)},
			"agents/groot/agent.md":            {Deleted: false, UpdatedAt: time.UnixMilli(1757734900000)},
			"agents/a/mcp/db.json":             {Deleted: false, UpdatedAt: time.UnixMilli(1757735000000)},
		},
	}

	view := BuildWebDiff(d)

	if view.InSync {
		t.Fatal("InSync = true, want false")
	}
	if len(view.Entries) != 3 {
		t.Fatalf("len(Entries) = %d, want 3 (Same excluded)", len(view.Entries))
	}
	// 按路径升序
	wantPaths := []string{"agents/a/mcp/db.json", "agents/a/skills/weather/SKILL.md", "agents/groot/agent.md"}
	for i, want := range wantPaths {
		if view.Entries[i].Path != want {
			t.Fatalf("Entries[%d].Path = %q, want %q", i, view.Entries[i].Path, want)
		}
	}
	if view.Entries[0].Status != "D" {
		t.Fatalf("agents/a/mcp/db.json status = %q, want D", view.Entries[0].Status)
	}
	if view.Entries[1].Status != "A" {
		t.Fatalf("agents/a/skills/... status = %q, want A", view.Entries[1].Status)
	}
	if view.Entries[2].Status != "M" {
		t.Fatalf("agents/groot/agent.md status = %q, want M", view.Entries[2].Status)
	}
	if !view.Entries[1].RemoteDeleted {
		t.Fatal("tombstoned path should have RemoteDeleted = true")
	}
	if view.Entries[2].RemoteDeleted {
		t.Fatal("agents/groot/agent.md should have RemoteDeleted = false")
	}
}

// TestBuildWebDiff_NeedsRestartFlags 验证每个条目各自判定是否需要重启：
// agent.md 的新增、修改、移除与 mcp 变更需要，skill 变更不需要。
func TestBuildWebDiff_NeedsRestartFlags(t *testing.T) {
	d := DiffResult{
		Added: []string{"agents/new/agent.md", "agents/x/skills/added/SKILL.md"},
		Modified: []string{
			"agents/groot/agent.md",
			"agents/x/agent.md",
			"agents/x/mcp/db.json",
			"agents/x/skills/w/SKILL.md",
		},
		Removed: []string{"agents/old/agent.md"},
		Remote:  map[string]RemoteMeta{},
	}

	view := BuildWebDiff(d)

	byPath := map[string]bool{}
	for _, e := range view.Entries {
		byPath[e.Path] = e.NeedsRestart
	}
	for _, p := range []string{
		"agents/new/agent.md",
		"agents/old/agent.md",
		"agents/groot/agent.md",
		"agents/x/agent.md",
		"agents/x/mcp/db.json",
	} {
		if !byPath[p] {
			t.Errorf("%s NeedsRestart = false, want true", p)
		}
	}
	for _, p := range []string{
		"agents/x/skills/w/SKILL.md",
		"agents/x/skills/added/SKILL.md",
	} {
		if byPath[p] {
			t.Errorf("%s NeedsRestart = true, want false", p)
		}
	}
	if !view.NeedsRestart {
		t.Error("view.NeedsRestart = false, want true")
	}
}

// TestBuildWebDiff_ModifiedAgentDefinitionNeedsRestart 验证差异中只有 agent.md 的
// 内容修改需要重启时，整体提示重启，同批的 skill 变更不标记。
func TestBuildWebDiff_ModifiedAgentDefinitionNeedsRestart(t *testing.T) {
	view := BuildWebDiff(DiffResult{
		Added:    []string{"agents/x/skills/added/SKILL.md"},
		Modified: []string{"agents/groot/agent.md", "agents/x/agent.md"},
		Remote:   map[string]RemoteMeta{},
	})

	if !view.NeedsRestart {
		t.Error("view.NeedsRestart = false, want true")
	}
	want := map[string]bool{
		"agents/groot/agent.md":          true,
		"agents/x/agent.md":              true,
		"agents/x/skills/added/SKILL.md": false,
	}
	for _, e := range view.Entries {
		if e.NeedsRestart != want[e.Path] {
			t.Errorf("%s NeedsRestart = %v, want %v", e.Path, e.NeedsRestart, want[e.Path])
		}
	}
}

// TestBuildWebDiff_SkillOnlyChangesNeedNoRestart 验证差异只有 skill 变更时整体不提示重启。
func TestBuildWebDiff_SkillOnlyChangesNeedNoRestart(t *testing.T) {
	view := BuildWebDiff(DiffResult{
		Added:    []string{"agents/x/skills/added/SKILL.md"},
		Modified: []string{"agents/groot/skills/w/SKILL.md"},
		Removed:  []string{"agents/x/skills/old/SKILL.md"},
		Remote:   map[string]RemoteMeta{},
	})

	if view.NeedsRestart {
		t.Error("view.NeedsRestart = true, want false")
	}
	for _, e := range view.Entries {
		if e.NeedsRestart {
			t.Errorf("%s NeedsRestart = true, want false", e.Path)
		}
	}
}

// TestBuildWebDiff_JSONShape 断言 marshal 后的字符串,而不是 Go 结构体字段——
// 后者会绕开 json tag,tag 拼错时 Go 侧仍然全绿而前端拿不到数据。
// 这个测试同时锁定三件事:tag 拼写、entries 是 [] 而非 null、
// 以及远端无记录时 remoteUpdatedAt 整个 key 不出现(零值 time.Time 守卫)。
func TestBuildWebDiff_JSONShape(t *testing.T) {
	emptyJSON, err := json.Marshal(BuildWebDiff(DiffResult{Same: []string{"agents/groot/agent.md"}}))
	if err != nil {
		t.Fatalf("marshal empty diff: %v", err)
	}
	wantEmpty := `{"inSync":true,"needsRestart":false,"entries":[]}`
	if string(emptyJSON) != wantEmpty {
		t.Errorf("empty diff JSON =\n  %s\nwant\n  %s", emptyJSON, wantEmpty)
	}

	d := DiffResult{
		Added:    []string{"agents/a/skills/new/SKILL.md"}, // 远端无记录 → 无 remoteUpdatedAt
		Modified: []string{"agents/a/mcp/db.json"},         // 远端有记录 → 有 remoteUpdatedAt
		Remote: map[string]RemoteMeta{
			"agents/a/mcp/db.json": {Deleted: true, UpdatedAt: time.UnixMilli(1757734900000)},
		},
	}
	fullJSON, err := json.Marshal(BuildWebDiff(d))
	if err != nil {
		t.Fatalf("marshal full diff: %v", err)
	}
	wantFull := `{"inSync":false,"needsRestart":true,"entries":[` +
		`{"path":"agents/a/mcp/db.json","status":"M","remoteDeleted":true,"needsRestart":true,"remoteUpdatedAt":1757734900000},` +
		`{"path":"agents/a/skills/new/SKILL.md","status":"A","remoteDeleted":false,"needsRestart":false}]}`
	if string(fullJSON) != wantFull {
		t.Errorf("full diff JSON =\n  %s\nwant\n  %s", fullJSON, wantFull)
	}

	// 远端无记录的条目不得输出零值时间(会是负数毫秒)。
	if strings.Count(string(fullJSON), "remoteUpdatedAt") != 1 {
		t.Errorf("remoteUpdatedAt should appear exactly once (only for the entry with a remote record):\n%s", fullJSON)
	}
	if strings.Contains(string(fullJSON), `"remoteUpdatedAt":-`) {
		t.Errorf("zero-value time leaked as negative millis:\n%s", fullJSON)
	}
}

func TestBuildWebDiff_EmptyDiffIsInSync(t *testing.T) {
	view := BuildWebDiff(DiffResult{Same: []string{"agents/groot/agent.md"}, Remote: map[string]RemoteMeta{}})

	if !view.InSync {
		t.Fatal("InSync = false, want true")
	}
	if len(view.Entries) != 0 {
		t.Fatalf("len(Entries) = %d, want 0", len(view.Entries))
	}
	if view.NeedsRestart {
		t.Fatal("NeedsRestart = true, want false for empty diff")
	}
}

// TestNeedsRestart_Plugins 验证 plugins 下的任何差异都标记为重启生效,
// 同时 Agent 的 Skill 路径仍然不需要重启。
func TestNeedsRestart_Plugins(t *testing.T) {
	if !needsRestart("plugins/web_search/app/main.py", "M") {
		t.Error("plugin path should need restart")
	}
	if needsRestart("agents/groot/skills/s/SKILL.md", "M") {
		t.Error("skill path should not need restart")
	}
}

// TestNeedsRestart 覆盖重启判定的每条规则及其边界。
func TestNeedsRestart(t *testing.T) {
	tests := []struct {
		path   string
		status string
		want   bool
	}{
		// Agent 的 mcp 目录及其下任何路径
		{"agents/a/mcp/x.json", "M", true},
		{"agents/a/mcp/x.json", "A", true},
		{"agents/a/mcp/x.json", "D", true},
		{"agents/a/mcp/sub/x.json", "M", true},
		{"agents/a/mcp", "M", true},

		// agent.md：任何变更都需要重启
		{"agents/a/agent.md", "M", true},
		{"agents/a/agent.md", "A", true},
		{"agents/a/agent.md", "D", true},
		{"agents/groot/agent.md", "M", true},

		// 整个 Agent 目录作为一条记录
		{"agents/a", "A", true},
		{"agents/a", "M", true},
		{"agents/a", "D", true},

		// 其余
		{"agents/a/skills/s", "M", false},
		{"agents/a/skills/s/SKILL.md", "A", false},
		{"agents/a/skills", "D", false},
		{"agents/a/notes.md", "A", false},
		{"agents/a/mcpfoo/x.json", "M", false},
		{"agents/a/skills/mcp/SKILL.md", "M", false},
		{"agents/a/skills/s/agent.md", "A", false},
		{"agents", "M", false},
		{"agentsfoo/a", "A", false},

		// 白名单之外的路径不触发重启提示
		{"mcp/db/config.json", "M", false},
		{"subagents/x/agent.md", "A", false},
		{"config.yaml", "M", false},
	}

	for _, tt := range tests {
		if got := needsRestart(tt.path, tt.status); got != tt.want {
			t.Errorf("needsRestart(%q, %q) = %v, want %v", tt.path, tt.status, got, tt.want)
		}
	}
}

package webfiles

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// importFileSpec 描述一个待导入文件：相对路径、内容与可选的大小覆盖。
// size 为 0 时取 len(data)，便于构造超限用例而不必真的分配大块内存。
type importFileSpec struct {
	rel  string
	data string
	size int64
}

// buildImportFiles 把文件描述转换成 planImport 接收的 ImportFile 集合。
func buildImportFiles(specs []importFileSpec) []ImportFile {
	files := make([]ImportFile, len(specs))
	for i, sp := range specs {
		data := []byte(sp.data)
		size := sp.size
		if size == 0 {
			size = int64(len(data))
		}
		files[i] = ImportFile{
			RelPath: sp.rel,
			Size:    size,
			Open: func() (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(data)), nil
			},
		}
	}
	return files
}

// newImportHome 构造导入测试用的 home：默认 Agent 的 skills/mcp 与 plugins 均已存在。
func newImportHome(t *testing.T) (*Service, string) {
	t.Helper()
	home := t.TempDir()
	for _, dir := range []string{
		"agents/groot/skills",
		"agents/groot/mcp",
		"plugins",
	} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "plugins/plugin.yaml"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(home)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return svc, home
}

// mustWriteHome 在 home 下写入文件，自动创建父目录。
func mustWriteHome(t *testing.T, home, rel, content string) {
	t.Helper()
	abs := filepath.Join(home, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// requireImportStatus 断言 err 是 *ImportError 且状态码符合预期。
func requireImportStatus(t *testing.T, err error, want int) {
	t.Helper()
	var ie *ImportError
	if !errors.As(err, &ie) {
		t.Fatalf("错误类型 = %T（%v），期望 *ImportError", err, err)
	}
	if ie.Status != want {
		t.Fatalf("Status = %d（code=%q reason=%q），期望 %d", ie.Status, ie.Code, ie.Reason, want)
	}
}

// TestPlanImport_Valid 覆盖四类资源的成功计划与 Skill 的 models 例外。
func TestPlanImport_Valid(t *testing.T) {
	cases := []struct {
		name         string
		kind         string
		agent        string
		files        []importFileSpec
		wantName     string
		wantAgent    string
		wantParent   string
		wantTarget   string
		wantManifest string
		wantFiles    []string
		wantMCPFile  bool
	}{
		{
			name: "skill",
			kind: "skill",
			files: []importFileSpec{
				{rel: "s/SKILL.md", data: "---\nname: s\n---\n"},
				{rel: "s/scripts/a.py", data: "print('a')\n"},
			},
			wantName:     "s",
			wantAgent:    "groot",
			wantParent:   "agents/groot/skills",
			wantTarget:   "agents/groot/skills/s",
			wantManifest: "SKILL.md",
			wantFiles:    []string{"SKILL.md", "scripts/a.py"},
		},
		{
			name:        "mcp",
			kind:        "mcp",
			files:       []importFileSpec{{rel: "server.json", data: `{"name":"server"}`}},
			wantName:    "server",
			wantAgent:   "groot",
			wantParent:  "agents/groot/mcp",
			wantTarget:  "agents/groot/mcp/server.json",
			wantMCPFile: true,
		},
		{
			name: "agent",
			kind: "agent",
			files: []importFileSpec{
				{rel: "bot/agent.md", data: "---\ndescription: hi\n---\n"},
				{rel: "bot/mcp/x.json", data: `{"name":"x"}`},
			},
			wantName:     "bot",
			wantParent:   "agents",
			wantTarget:   "agents/bot",
			wantManifest: "agent.md",
			wantFiles:    []string{"agent.md", "mcp/x.json"},
		},
		{
			name: "plugin",
			kind: "plugin",
			files: []importFileSpec{
				{rel: "web_search/app/main.py", data: "def main():\n    pass\n"},
				{rel: "web_search/app/__init__.py", data: ""},
				{rel: "web_search/requirements.txt", data: ""},
			},
			wantName:     "web_search",
			wantParent:   "plugins",
			wantTarget:   "plugins/web_search",
			wantManifest: "app/main.py",
			wantFiles:    []string{"app/main.py", "app/__init__.py", "requirements.txt"},
		},
		{
			name: "skill models 目录允许",
			kind: "skill",
			files: []importFileSpec{
				{rel: "s/SKILL.md", data: "---\nname: s\n---\n"},
				{rel: "s/models/w.bin", data: "weights"},
			},
			wantName:     "s",
			wantAgent:    "groot",
			wantParent:   "agents/groot/skills",
			wantTarget:   "agents/groot/skills/s",
			wantManifest: "SKILL.md",
			wantFiles:    []string{"SKILL.md", "models/w.bin"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := newImportHome(t)
			plan, err := svc.planImport(tc.kind, tc.agent, buildImportFiles(tc.files))
			if err != nil {
				t.Fatalf("planImport: %v", err)
			}
			if plan.kind != tc.kind || plan.name != tc.wantName || plan.agent != tc.wantAgent {
				t.Errorf("kind/name/agent = %q/%q/%q，期望 %q/%q/%q",
					plan.kind, plan.name, plan.agent, tc.kind, tc.wantName, tc.wantAgent)
			}
			if plan.parentRel != tc.wantParent || plan.targetRel != tc.wantTarget {
				t.Errorf("parent/target = %q/%q，期望 %q/%q",
					plan.parentRel, plan.targetRel, tc.wantParent, tc.wantTarget)
			}
			if plan.manifest != tc.wantManifest {
				t.Errorf("manifest = %q，期望 %q", plan.manifest, tc.wantManifest)
			}
			gotFiles := make([]string, len(plan.files))
			for i, f := range plan.files {
				gotFiles[i] = f.RelPath
			}
			if strings.Join(gotFiles, ",") != strings.Join(tc.wantFiles, ",") {
				t.Errorf("files = %v，期望 %v", gotFiles, tc.wantFiles)
			}
			if (plan.mcpFile != nil) != tc.wantMCPFile {
				t.Errorf("mcpFile 非空 = %v，期望 %v", plan.mcpFile != nil, tc.wantMCPFile)
			}
		})
	}
}

// TestPlanImport_Errors 覆盖导入计划的全部校验失败分支。
func TestPlanImport_Errors(t *testing.T) {
	skillFiles := []importFileSpec{{rel: "s/SKILL.md", data: "---\nname: s\n---\n"}}
	agentFiles := []importFileSpec{{rel: "bot/agent.md", data: "---\ndescription: hi\n---\n"}}
	pluginFiles := []importFileSpec{
		{rel: "p/app/main.py", data: ""},
		{rel: "p/app/__init__.py", data: ""},
		{rel: "p/requirements.txt", data: ""},
	}
	longAgentName := strings.Repeat("a", 32)
	manyFiles := make([]importFileSpec, 0, MaxImportFiles+1)
	for i := 0; i <= MaxImportFiles; i++ {
		manyFiles = append(manyFiles, importFileSpec{rel: "s/f" + itoa(i)})
	}

	cases := []struct {
		name       string
		kind       string
		agent      string
		files      []importFileSpec
		setup      func(t *testing.T, home string)
		wantStatus int
		wantErr    error
	}{
		{
			name:       "未知 kind",
			kind:       "folder",
			files:      skillFiles,
			wantStatus: 400,
		},
		{
			name:       "文件数为 0",
			kind:       "skill",
			wantStatus: 400,
		},
		{
			name:       "文件数超过上限",
			kind:       "skill",
			files:      manyFiles,
			wantStatus: 400,
		},
		{
			name: "目录类首段不一致",
			kind: "skill",
			files: []importFileSpec{
				{rel: "s/SKILL.md", data: "---\nname: s\n---\n"},
				{rel: "t/a.py", data: ""},
			},
			wantStatus: 400,
		},
		{
			name:       "文件直接位于资源根",
			kind:       "skill",
			files:      []importFileSpec{{rel: "s", data: ""}},
			wantStatus: 400,
		},
		{
			name: "重复 RelPath",
			kind: "skill",
			files: []importFileSpec{
				{rel: "s/SKILL.md", data: "---\nname: s\n---\n"},
				{rel: "s/SKILL.md", data: "---\nname: s\n---\n"},
			},
			wantStatus: 400,
		},
		{
			name:       "Skill 名称以数字开头",
			kind:       "skill",
			files:      []importFileSpec{{rel: "1s/SKILL.md", data: "---\nname: 1s\n---\n"}},
			wantStatus: 400,
		},
		{
			name:       "Agent 名称为默认 Agent",
			kind:       "agent",
			files:      []importFileSpec{{rel: "groot/agent.md", data: "---\ndescription: hi\n---\n"}},
			wantStatus: 400,
		},
		{
			name:       "Agent 名称超过 31 字符",
			kind:       "agent",
			files:      []importFileSpec{{rel: longAgentName + "/agent.md", data: "---\ndescription: hi\n---\n"}},
			wantStatus: 400,
		},
		{
			name: "Plugin 名称大写",
			kind: "plugin",
			files: []importFileSpec{
				{rel: "Web/app/main.py", data: ""},
				{rel: "Web/app/__init__.py", data: ""},
				{rel: "Web/requirements.txt", data: ""},
			},
			wantStatus: 400,
		},
		{
			name: "Plugin 名称是保留名",
			kind: "plugin",
			files: []importFileSpec{
				{rel: "healthz/app/main.py", data: ""},
				{rel: "healthz/app/__init__.py", data: ""},
				{rel: "healthz/requirements.txt", data: ""},
			},
			wantStatus: 400,
		},
		{
			name:       "Skill 缺少 SKILL.md",
			kind:       "skill",
			files:      []importFileSpec{{rel: "s/a.py", data: ""}},
			wantStatus: 400,
		},
		{
			name:       "Agent 缺少 agent.md",
			kind:       "agent",
			files:      []importFileSpec{{rel: "bot/x", data: ""}},
			wantStatus: 400,
		},
		{
			name: "Plugin 缺少 app/main.py",
			kind: "plugin",
			files: []importFileSpec{
				{rel: "p/app/__init__.py", data: ""},
				{rel: "p/requirements.txt", data: ""},
			},
			wantStatus: 400,
		},
		{
			name: "Plugin 缺少 app/__init__.py",
			kind: "plugin",
			files: []importFileSpec{
				{rel: "p/app/main.py", data: ""},
				{rel: "p/requirements.txt", data: ""},
			},
			wantStatus: 400,
		},
		{
			name: "Plugin 缺少 requirements.txt",
			kind: "plugin",
			files: []importFileSpec{
				{rel: "p/app/main.py", data: ""},
				{rel: "p/app/__init__.py", data: ""},
			},
			wantStatus: 400,
		},
		{
			name:       "MCP 非 json",
			kind:       "mcp",
			files:      []importFileSpec{{rel: "server.txt", data: `{"name":"server"}`}},
			wantStatus: 400,
		},
		{
			name: "MCP 多个文件",
			kind: "mcp",
			files: []importFileSpec{
				{rel: "a.json", data: `{"name":"a"}`},
				{rel: "b.json", data: `{"name":"b"}`},
			},
			wantStatus: 400,
		},
		{
			name:       "Agent 不接受 agent 参数",
			kind:       "agent",
			agent:      "groot",
			files:      agentFiles,
			wantStatus: 400,
		},
		{
			name:       "Plugin 不接受 agent 参数",
			kind:       "plugin",
			agent:      "groot",
			files:      pluginFiles,
			wantStatus: 400,
		},
		{
			name:       "单文件超过 20MB",
			kind:       "skill",
			files:      []importFileSpec{{rel: "s/SKILL.md", data: "---\nname: s\n---\n", size: MaxUploadSize + 1}},
			wantStatus: 413,
		},
		{
			name: "合计超过 64MB",
			kind: "skill",
			files: []importFileSpec{
				{rel: "s/SKILL.md", data: "---\nname: s\n---\n"},
				{rel: "s/f1", data: "", size: 17 << 20},
				{rel: "s/f2", data: "", size: 17 << 20},
				{rel: "s/f3", data: "", size: 17 << 20},
				{rel: "s/f4", data: "", size: 17 << 20},
			},
			wantStatus: 413,
		},
		{
			name: "Skill 包含 __pycache__",
			kind: "skill",
			files: []importFileSpec{
				{rel: "s/SKILL.md", data: "---\nname: s\n---\n"},
				{rel: "s/__pycache__/x.pyc", data: ""},
			},
			wantStatus: 400,
		},
		{
			name: "Skill 包含 pyc",
			kind: "skill",
			files: []importFileSpec{
				{rel: "s/SKILL.md", data: "---\nname: s\n---\n"},
				{rel: "s/a.pyc", data: ""},
			},
			wantStatus: 400,
		},
		{
			name: "Plugin 根下 models 被排除",
			kind: "plugin",
			files: []importFileSpec{
				{rel: "p/app/main.py", data: ""},
				{rel: "p/app/__init__.py", data: ""},
				{rel: "p/requirements.txt", data: ""},
				{rel: "p/models/w.bin", data: ""},
			},
			wantStatus: 400,
		},
		{
			name:  "目标已存在",
			kind:  "skill",
			files: skillFiles,
			setup: func(t *testing.T, home string) {
				if err := os.MkdirAll(filepath.Join(home, "agents/groot/skills/s"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: ErrExists,
		},
		{
			name:  "plugins 目录不存在",
			kind:  "plugin",
			files: pluginFiles,
			setup: func(t *testing.T, home string) {
				if err := os.RemoveAll(filepath.Join(home, "plugins")); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: ErrPluginsNotInitialized,
		},
		{
			name:  "agents 目录不存在",
			kind:  "agent",
			files: agentFiles,
			setup: func(t *testing.T, home string) {
				if err := os.RemoveAll(filepath.Join(home, "agents")); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: ErrNotFound,
		},
		{
			name:    "所属 Agent 不存在",
			kind:    "skill",
			agent:   "missing",
			files:   skillFiles,
			wantErr: ErrNotFound,
		},
		{
			name: "Skill 运行时标识冲突",
			kind: "skill",
			files: []importFileSpec{
				{rel: "s/SKILL.md", data: "---\nname: s\n---\n"},
			},
			setup: func(t *testing.T, home string) {
				mustWriteHome(t, home, "agents/groot/skills/other/SKILL.md", "---\nname: s\n---\n")
			},
			wantStatus: 409,
		},
		{
			name:       "MCP 运行时标识冲突",
			kind:       "mcp",
			files:      []importFileSpec{{rel: "x.json", data: `{"name":"x"}`}},
			setup:      func(t *testing.T, home string) { mustWriteHome(t, home, "agents/groot/mcp/other.json", `{"name":"x"}`) },
			wantStatus: 409,
		},
		{
			name:  "Skill 内容标识冲突",
			kind:  "skill",
			files: []importFileSpec{{rel: "y/SKILL.md", data: "---\nname: x\n---\n"}},
			setup: func(t *testing.T, home string) {
				mustWriteHome(t, home, "agents/groot/skills/other/SKILL.md", "---\nname: x\n---\n")
			},
			wantStatus: 409,
		},
		{
			name:       "MCP 内容标识冲突",
			kind:       "mcp",
			files:      []importFileSpec{{rel: "y.json", data: `{"name":"x"}`}},
			setup:      func(t *testing.T, home string) { mustWriteHome(t, home, "agents/groot/mcp/other.json", `{"name":"x"}`) },
			wantStatus: 409,
		},
		{
			name:       "MCP JSON 非法",
			kind:       "mcp",
			files:      []importFileSpec{{rel: "bad.json", data: `{oops`}},
			wantStatus: 400,
		},
		{
			name:       "MCP 缺少 name",
			kind:       "mcp",
			files:      []importFileSpec{{rel: "empty.json", data: `{"name":""}`}},
			wantStatus: 400,
		},
		{
			name:       "Skill frontmatter 非法",
			kind:       "skill",
			files:      []importFileSpec{{rel: "s/SKILL.md", data: "not frontmatter\n"}},
			wantStatus: 400,
		},
		{
			name:       "绝对路径",
			kind:       "skill",
			files:      []importFileSpec{{rel: "/s/SKILL.md", data: "---\nname: s\n---\n"}},
			wantStatus: 400,
		},
		{
			name:       "路径穿越 ..",
			kind:       "skill",
			files:      []importFileSpec{{rel: "../s/SKILL.md", data: "---\nname: s\n---\n"}},
			wantStatus: 400,
		},
		{
			name:       "中间路径穿越",
			kind:       "skill",
			files:      []importFileSpec{{rel: "s/../x", data: ""}},
			wantStatus: 400,
		},
		{
			name:       "隐藏段",
			kind:       "skill",
			files:      []importFileSpec{{rel: "s/.hidden/x", data: ""}},
			wantStatus: 400,
		},
		{
			name:       "空段",
			kind:       "skill",
			files:      []importFileSpec{{rel: "s//x", data: ""}},
			wantStatus: 400,
		},
		{
			name:       "反斜杠",
			kind:       "skill",
			files:      []importFileSpec{{rel: `s/a\b.py`, data: ""}},
			wantStatus: 400,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.wantStatus == 0 && tc.wantErr == nil {
				t.Fatal("测试用例未声明期望结果")
			}
			svc, home := newImportHome(t)
			if tc.setup != nil {
				tc.setup(t, home)
			}
			_, err := svc.planImport(tc.kind, tc.agent, buildImportFiles(tc.files))
			if err == nil {
				t.Fatal("planImport 返回 nil，期望错误")
			}
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("错误 = %v，期望 errors.Is(%v)", err, tc.wantErr)
				}
				return
			}
			requireImportStatus(t, err, tc.wantStatus)
		})
	}
}

// TestPlanImport_PluginNameNormalizedConflict 验证 - 与 _ 换算后的插件重名。
func TestPlanImport_PluginNameNormalizedConflict(t *testing.T) {
	svc, home := newImportHome(t)
	if err := os.MkdirAll(filepath.Join(home, "plugins/foo-bar"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := buildImportFiles([]importFileSpec{
		{rel: "foo_bar/app/main.py", data: ""},
		{rel: "foo_bar/app/__init__.py", data: ""},
		{rel: "foo_bar/requirements.txt", data: ""},
	})
	_, err := svc.planImport("plugin", "", files)
	requireImportStatus(t, err, 409)
}

// TestPlanImport_RuntimeIdentifierFromContent 验证唯一性使用内容声明的 name，
// 而不是落盘使用的资源名：资源名与内容 name 不同但无冲突时应成功。
func TestPlanImport_RuntimeIdentifierFromContent(t *testing.T) {
	t.Run("skill 内容 name 与目录名不同", func(t *testing.T) {
		svc, home := newImportHome(t)
		mustWriteHome(t, home, "agents/groot/skills/other/SKILL.md", "---\nname: s\n---\n")
		plan, err := svc.planImport("skill", "", buildImportFiles([]importFileSpec{
			{rel: "s/SKILL.md", data: "---\nname: other\n---\n"},
		}))
		if err != nil {
			t.Fatalf("planImport: %v", err)
		}
		if plan.targetRel != "agents/groot/skills/s" {
			t.Errorf("targetRel = %q，期望 agents/groot/skills/s", plan.targetRel)
		}
	})

	t.Run("mcp 内容 name 与文件名不同", func(t *testing.T) {
		svc, home := newImportHome(t)
		mustWriteHome(t, home, "agents/groot/mcp/other.json", `{"name":"s"}`)
		plan, err := svc.planImport("mcp", "", buildImportFiles([]importFileSpec{
			{rel: "s.json", data: `{"name":"other"}`},
		}))
		if err != nil {
			t.Fatalf("planImport: %v", err)
		}
		if plan.targetRel != "agents/groot/mcp/s.json" {
			t.Errorf("targetRel = %q，期望 agents/groot/mcp/s.json", plan.targetRel)
		}
	})
}

// TestPlanImport_InvalidExistingIdentifiersIgnored 验证已有文件中解析失败的项
// 不参与运行时标识比较。
func TestPlanImport_InvalidExistingIdentifiersIgnored(t *testing.T) {
	svc, home := newImportHome(t)
	mustWriteHome(t, home, "agents/groot/skills/broken/SKILL.md", "not a frontmatter\n")
	mustWriteHome(t, home, "agents/groot/mcp/broken.json", "{not json")

	skillPlan, err := svc.planImport("skill", "", buildImportFiles([]importFileSpec{
		{rel: "s/SKILL.md", data: "---\nname: s\n---\n"},
	}))
	if err != nil {
		t.Fatalf("skill planImport: %v", err)
	}
	if skillPlan.targetRel != "agents/groot/skills/s" {
		t.Errorf("targetRel = %q", skillPlan.targetRel)
	}
	if _, err := svc.planImport("mcp", "", buildImportFiles([]importFileSpec{
		{rel: "x.json", data: `{"name":"x"}`},
	})); err != nil {
		t.Fatalf("mcp planImport: %v", err)
	}
}

// TestPlanImport_ReadFailure 验证待导入内容读取失败或缺少 Open 时返回 400，
// 而不是让裸错误冒泡成 500。
func TestPlanImport_ReadFailure(t *testing.T) {
	openErr := func() (io.ReadCloser, error) { return nil, errors.New("boom") }
	cases := []struct {
		name string
		kind string
		rel  string
		open func() (io.ReadCloser, error)
	}{
		{name: "skill Open 失败", kind: "skill", rel: "s/SKILL.md", open: openErr},
		{name: "skill Open 为空", kind: "skill", rel: "s/SKILL.md", open: nil},
		{name: "mcp Open 失败", kind: "mcp", rel: "x.json", open: openErr},
		{name: "mcp Open 为空", kind: "mcp", rel: "x.json", open: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := newImportHome(t)
			_, err := svc.planImport(tc.kind, "", []ImportFile{{
				RelPath: tc.rel,
				Size:    16,
				Open:    tc.open,
			}})
			requireImportStatus(t, err, 400)
		})
	}
}

// TestParseSkillFrontmatter 覆盖 frontmatter 解析的成功与失败形态。
func TestParseSkillFrontmatter(t *testing.T) {
	cases := []struct {
		name    string
		data    string
		want    string
		wantErr bool
	}{
		{
			name: "正常",
			data: "---\nname: pdf-tools\ndescription: x\n---\n# body\n",
			want: "pdf-tools",
		},
		{
			name: "前后空白",
			data: "\n\n---\nname: s\n---\n",
			want: "s",
		},
		{
			name:    "缺少开头",
			data:    "name: s\n---\n",
			wantErr: true,
		},
		{
			name:    "未闭合",
			data:    "---\nname: s\n",
			wantErr: true,
		},
		{
			name:    "name 为空",
			data:    "---\nname: \"\"\n---\n",
			wantErr: true,
		},
		{
			name:    "YAML 非法",
			data:    "---\nname: [unclosed\n---\n",
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseSkillFrontmatter([]byte(tc.data))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseSkillFrontmatter = %q, nil，期望错误", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseSkillFrontmatter: %v", err)
			}
			if got != tc.want {
				t.Errorf("name = %q，期望 %q", got, tc.want)
			}
		})
	}
}

// itoa 是测试内的小工具，避免为生成唯一路径引入额外依赖。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// requireHomeFile 断言 home 下 rel 的内容等于 want。
func requireHomeFile(t *testing.T, home, rel, want string) {
	t.Helper()
	abs := filepath.Join(home, filepath.FromSlash(rel))
	data, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("读取 %s: %v", rel, err)
	}
	if string(data) != want {
		t.Errorf("%s 内容 = %q，期望 %q", rel, string(data), want)
	}
}

// requireHomeDir 断言 home 下 rel 存在且是目录。
func requireHomeDir(t *testing.T, home, rel string) {
	t.Helper()
	info, err := os.Stat(filepath.Join(home, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("Stat %s: %v", rel, err)
	}
	if !info.IsDir() {
		t.Fatalf("%s 不是目录", rel)
	}
}

// requireNoImportStaging 断言 dir 下没有 .groot-import-* 残留。
func requireNoImportStaging(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir %s: %v", dir, err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".groot-import-") {
			t.Errorf("父目录下残留暂存目录 %s", entry.Name())
		}
	}
}

// TestImport_Skill 验证 Skill 目录导入的落点、内容、返回路径与暂存清理。
func TestImport_Skill(t *testing.T) {
	svc, home := newImportHome(t)
	files := buildImportFiles([]importFileSpec{
		{rel: "imported-skill/SKILL.md", data: "---\nname: imported-skill\n---\n# body\n"},
		{rel: "imported-skill/scripts/a.py", data: "print('a')\n"},
	})
	got, err := svc.Import("skill", "", files)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if got != "agents/groot/skills/imported-skill" {
		t.Errorf("返回路径 = %q，期望 agents/groot/skills/imported-skill", got)
	}
	requireHomeFile(t, home, "agents/groot/skills/imported-skill/SKILL.md", "---\nname: imported-skill\n---\n# body\n")
	requireHomeFile(t, home, "agents/groot/skills/imported-skill/scripts/a.py", "print('a')\n")
	requireNoImportStaging(t, filepath.Join(home, "agents/groot/skills"))
}

// TestImport_MCP 验证 MCP 单文件导入落到 agents/<agent>/mcp/。
func TestImport_MCP(t *testing.T) {
	svc, home := newImportHome(t)
	data := `{"name":"server","type":"stdio","isActive":false}`
	got, err := svc.Import("mcp", "", buildImportFiles([]importFileSpec{{rel: "server.json", data: data}}))
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if got != "agents/groot/mcp/server.json" {
		t.Errorf("返回路径 = %q，期望 agents/groot/mcp/server.json", got)
	}
	requireHomeFile(t, home, "agents/groot/mcp/server.json", data)
	requireNoImportStaging(t, filepath.Join(home, "agents/groot/mcp"))
}

// TestImport_Plugin 验证插件目录导入，以及运行资产不参与导入。
func TestImport_Plugin(t *testing.T) {
	t.Run("成功", func(t *testing.T) {
		svc, home := newImportHome(t)
		files := buildImportFiles([]importFileSpec{
			{rel: "imported-plugin/app/main.py", data: "def main():\n    pass\n"},
			{rel: "imported-plugin/app/__init__.py", data: ""},
			{rel: "imported-plugin/requirements.txt", data: "requests\n"},
		})
		got, err := svc.Import("plugin", "", files)
		if err != nil {
			t.Fatalf("Import: %v", err)
		}
		if got != "plugins/imported-plugin" {
			t.Errorf("返回路径 = %q，期望 plugins/imported-plugin", got)
		}
		requireHomeFile(t, home, "plugins/imported-plugin/app/main.py", "def main():\n    pass\n")
		requireHomeFile(t, home, "plugins/imported-plugin/app/__init__.py", "")
		requireHomeFile(t, home, "plugins/imported-plugin/requirements.txt", "requests\n")
		for _, excluded := range []string{"plugins/imported-plugin/models", "plugins/imported-plugin/__pycache__"} {
			if _, err := os.Stat(filepath.Join(home, filepath.FromSlash(excluded))); !os.IsNotExist(err) {
				t.Errorf("运行资产 %s 不应被导入", excluded)
			}
		}
		requireNoImportStaging(t, filepath.Join(home, "plugins"))
	})

	t.Run("运行资产被拒绝", func(t *testing.T) {
		cases := []importFileSpec{
			{rel: "p/models/w.bin", data: ""},
			{rel: "p/__pycache__/x.pyc", data: ""},
		}
		for _, excluded := range cases {
			t.Run(excluded.rel, func(t *testing.T) {
				svc, home := newImportHome(t)
				files := buildImportFiles([]importFileSpec{
					{rel: "p/app/main.py", data: ""},
					{rel: "p/app/__init__.py", data: ""},
					{rel: "p/requirements.txt", data: ""},
					excluded,
				})
				_, err := svc.Import("plugin", "", files)
				requireImportStatus(t, err, 400)
				if _, err := os.Stat(filepath.Join(home, "plugins/p")); !os.IsNotExist(err) {
					t.Errorf("被拒绝的导入不应创建目标")
				}
				requireNoImportStaging(t, filepath.Join(home, "plugins"))
			})
		}
	})
}

// TestImport_Agent 验证 Agent 目录导入，以及发布后补齐 mcp/ 与 skills/。
func TestImport_Agent(t *testing.T) {
	svc, home := newImportHome(t)
	files := buildImportFiles([]importFileSpec{
		{rel: "bot/agent.md", data: "---\ndescription: d\n---\n# body\n"},
		{rel: "bot/notes.txt", data: "notes\n"},
	})
	got, err := svc.Import("agent", "", files)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if got != "agents/bot" {
		t.Errorf("返回路径 = %q，期望 agents/bot", got)
	}
	requireHomeFile(t, home, "agents/bot/agent.md", "---\ndescription: d\n---\n# body\n")
	requireHomeFile(t, home, "agents/bot/notes.txt", "notes\n")
	requireHomeDir(t, home, "agents/bot/mcp")
	requireHomeDir(t, home, "agents/bot/skills")
	requireNoImportStaging(t, filepath.Join(home, "agents"))
}

// TestImport_ExistingTargetConflicts 验证目标已存在时返回 ErrExists，且不改动已有资源。
func TestImport_ExistingTargetConflicts(t *testing.T) {
	svc, home := newServiceForTest(t)
	files := buildImportFiles([]importFileSpec{
		{rel: "my-skill/SKILL.md", data: "---\nname: other\n---\n"},
	})
	_, err := svc.Import("skill", "", files)
	if !errors.Is(err, ErrExists) {
		t.Fatalf("错误 = %v，期望 ErrExists", err)
	}
	requireHomeFile(t, home, "agents/groot/skills/my-skill/SKILL.md", "---\nname: my-skill\n---\n")
	requireNoImportStaging(t, filepath.Join(home, "agents/groot/skills"))
}

// TestImport_SecondCallConflicts 验证连续两次导入同名资源：第二次 ErrExists，
// 第一次的内容保持不变。
func TestImport_SecondCallConflicts(t *testing.T) {
	svc, home := newImportHome(t)
	first := []importFileSpec{{rel: "imported-skill/SKILL.md", data: "---\nname: imported-skill\n---\n# v1\n"}}
	if _, err := svc.Import("skill", "", buildImportFiles(first)); err != nil {
		t.Fatalf("第一次 Import: %v", err)
	}
	second := []importFileSpec{{rel: "imported-skill/SKILL.md", data: "---\nname: imported-skill\n---\n# v2\n"}}
	_, err := svc.Import("skill", "", buildImportFiles(second))
	if !errors.Is(err, ErrExists) {
		t.Fatalf("第二次错误 = %v，期望 ErrExists", err)
	}
	requireHomeFile(t, home, "agents/groot/skills/imported-skill/SKILL.md", "---\nname: imported-skill\n---\n# v1\n")
	requireNoImportStaging(t, filepath.Join(home, "agents/groot/skills"))
}

// TestImport_FailureLeavesNoTargetOrStaging 验证内容校验失败后目标与暂存目录都不存在。
func TestImport_FailureLeavesNoTargetOrStaging(t *testing.T) {
	cases := []struct {
		name   string
		kind   string
		files  []importFileSpec
		parent string
		target string
	}{
		{
			name:   "Skill 缺 frontmatter",
			kind:   "skill",
			files:  []importFileSpec{{rel: "bad-skill/SKILL.md", data: "not frontmatter\n"}},
			parent: "agents/groot/skills",
			target: "agents/groot/skills/bad-skill",
		},
		{
			name:   "MCP name 为空",
			kind:   "mcp",
			files:  []importFileSpec{{rel: "bad.json", data: `{"name":""}`}},
			parent: "agents/groot/mcp",
			target: "agents/groot/mcp/bad.json",
		},
		{
			name:   "Agent description 为空",
			kind:   "agent",
			files:  []importFileSpec{{rel: "badbot/agent.md", data: "---\ndescription: \"\"\n---\n"}},
			parent: "agents",
			target: "agents/badbot",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, home := newImportHome(t)
			_, err := svc.Import(tc.kind, "", buildImportFiles(tc.files))
			requireImportStatus(t, err, 400)
			if _, err := os.Stat(filepath.Join(home, filepath.FromSlash(tc.target))); !os.IsNotExist(err) {
				t.Errorf("目标 %s 不应存在", tc.target)
			}
			requireNoImportStaging(t, filepath.Join(home, filepath.FromSlash(tc.parent)))
		})
	}
}

// TestImport_PathIsBothFileAndDir 验证同一批文件里一个路径既是文件又是另一路径的
// 目录前缀时，计划阶段返回 400，且目标不存在、不产生暂存目录。
func TestImport_PathIsBothFileAndDir(t *testing.T) {
	svc, home := newImportHome(t)
	_, err := svc.Import("skill", "", buildImportFiles([]importFileSpec{
		{rel: "s/SKILL.md", data: "---\nname: s\n---\n"},
		{rel: "s/a", data: "file"},
		{rel: "s/a/b", data: "nested"},
	}))
	requireImportStatus(t, err, 400)
	if _, statErr := os.Stat(filepath.Join(home, "agents/groot/skills/s")); !os.IsNotExist(statErr) {
		t.Errorf("目标不应存在: %v", statErr)
	}
	requireNoImportStaging(t, filepath.Join(home, "agents/groot/skills"))
}

// TestImport_StaleStagingCleaned 验证超过 24 小时的暂存目录在下次导入时被清理。
func TestImport_StaleStagingCleaned(t *testing.T) {
	svc, home := newImportHome(t)
	parent := filepath.Join(home, "agents/groot/skills")
	stale := filepath.Join(parent, ".groot-import-old")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, "leftover"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}

	files := buildImportFiles([]importFileSpec{
		{rel: "imported-skill/SKILL.md", data: "---\nname: imported-skill\n---\n"},
	})
	if _, err := svc.Import("skill", "", files); err != nil {
		t.Fatalf("Import: %v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("过期暂存目录 %s 应被清理", stale)
	}
	requireHomeDir(t, home, "agents/groot/skills/imported-skill")
	requireNoImportStaging(t, parent)
}

// TestImport_SkillFrontmatter 验证 Skill frontmatter 的各种非法形态返回 400。
func TestImport_SkillFrontmatter(t *testing.T) {
	cases := []struct {
		name string
		data string
	}{
		{name: "无 frontmatter", data: "not frontmatter\n"},
		{name: "未闭合", data: "---\nname: s\n"},
		{name: "YAML 非法", data: "---\nname: [unclosed\n---\n"},
		{name: "name 为空", data: "---\nname: \"\"\n---\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, home := newImportHome(t)
			_, err := svc.Import("skill", "", buildImportFiles([]importFileSpec{
				{rel: "s/SKILL.md", data: tc.data},
			}))
			requireImportStatus(t, err, 400)
			if _, err := os.Stat(filepath.Join(home, "agents/groot/skills/s")); !os.IsNotExist(err) {
				t.Errorf("目标不应存在")
			}
			requireNoImportStaging(t, filepath.Join(home, "agents/groot/skills"))
		})
	}
}

// TestImport_MCPValidation 验证 MCP 配置的类型、活动字段与校验规则。
func TestImport_MCPValidation(t *testing.T) {
	cases := []struct {
		name    string
		data    string
		wantErr bool
	}{
		{name: "type 非法", data: `{"name":"s","type":"websocket","isActive":false}`, wantErr: true},
		{name: "活动 stdio 缺 command", data: `{"name":"s","type":"stdio","isActive":true}`, wantErr: true},
		{name: "活动 sse 缺 baseUrl", data: `{"name":"s","type":"sse","isActive":true}`, wantErr: true},
		{name: "非活动允许空 command", data: `{"name":"s","type":"stdio","isActive":false,"command":""}`, wantErr: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, home := newImportHome(t)
			_, err := svc.Import("mcp", "", buildImportFiles([]importFileSpec{{rel: "s.json", data: tc.data}}))
			if tc.wantErr {
				requireImportStatus(t, err, 400)
				if _, statErr := os.Stat(filepath.Join(home, "agents/groot/mcp/s.json")); !os.IsNotExist(statErr) {
					t.Errorf("目标不应存在")
				}
				requireNoImportStaging(t, filepath.Join(home, "agents/groot/mcp"))
				return
			}
			if err != nil {
				t.Fatalf("Import: %v", err)
			}
			requireHomeFile(t, home, "agents/groot/mcp/s.json", tc.data)
		})
	}
}

// TestImport_CreatesMCPParent 验证 agents/<agent>/mcp 缺失时导入自动创建父目录。
func TestImport_CreatesMCPParent(t *testing.T) {
	svc, home := newImportHome(t)
	if err := os.RemoveAll(filepath.Join(home, "agents/groot/mcp")); err != nil {
		t.Fatal(err)
	}
	data := `{"name":"server","type":"stdio","isActive":false}`
	if _, err := svc.Import("mcp", "", buildImportFiles([]importFileSpec{{rel: "server.json", data: data}})); err != nil {
		t.Fatalf("Import: %v", err)
	}
	requireHomeDir(t, home, "agents/groot/mcp")
	requireHomeFile(t, home, "agents/groot/mcp/server.json", data)
}

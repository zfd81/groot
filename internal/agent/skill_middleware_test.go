package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudwego/eino/adk"
	einoskill "github.com/cloudwego/eino/adk/middlewares/skill"
	"github.com/cloudwego/eino/components/tool"
)

type fakeSkillBackend struct{ skills []einoskill.Skill }

func (f *fakeSkillBackend) List(context.Context) ([]einoskill.FrontMatter, error) {
	out := make([]einoskill.FrontMatter, 0, len(f.skills))
	for _, s := range f.skills {
		out = append(out, s.FrontMatter)
	}
	return out, nil
}

func (f *fakeSkillBackend) Get(_ context.Context, name string) (einoskill.Skill, error) {
	for _, s := range f.skills {
		if s.Name == name {
			return s, nil
		}
	}
	return einoskill.Skill{}, fmt.Errorf("skill not found: %s", name)
}

func skillToolOf(t *testing.T, mw adk.ChatModelAgentMiddleware) tool.InvokableTool {
	t.Helper()
	_, runCtx, err := mw.BeforeAgent(context.Background(), &adk.ChatModelAgentContext{})
	if err != nil {
		t.Fatal(err)
	}
	if len(runCtx.Tools) != 1 {
		t.Fatalf("want 1 skill tool, got %d", len(runCtx.Tools))
	}
	it, ok := runCtx.Tools[0].(tool.InvokableTool)
	if !ok {
		t.Fatalf("skill tool is not InvokableTool: %T", runCtx.Tools[0])
	}
	return it
}

func toolText(t *testing.T, it tool.InvokableTool) string {
	t.Helper()
	info, err := it.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	text := info.Desc
	if info.ParamsOneOf != nil {
		js, err := info.ParamsOneOf.ToJSONSchema()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(js)
		if err != nil {
			t.Fatal(err)
		}
		text += "\n" + string(raw)
	}
	return text
}

func TestBuildSkillMiddleware_NilBackend(t *testing.T) {
	mw, err := BuildSkillMiddleware(context.Background(), nil)
	if err != nil || mw != nil {
		t.Fatalf("nil backend must return (nil, nil), got (%v, %v)", mw, err)
	}
}

func TestBuildSkillMiddleware_EmptySkills(t *testing.T) {
	mw, err := BuildSkillMiddleware(context.Background(), &fakeSkillBackend{})
	if err != nil || mw == nil {
		t.Fatalf("empty backend must still build a middleware: %v", err)
	}
	it := skillToolOf(t, mw)
	text := toolText(t, it)
	if strings.Contains(text, "pdf") || strings.Contains(text, "xlsx") {
		t.Errorf("empty backend must not advertise pdf/xlsx: %s", text)
	}
	if !strings.Contains(text, "没有可用") {
		t.Errorf("empty backend description should say no skills: %s", text)
	}
	out, err := it.InvokableRun(context.Background(), `{"skill":"pdf"}`)
	if err != nil {
		t.Fatalf("unknown skill must be a tool result, got error: %v", err)
	}
	if !strings.Contains(out, "不存在") || !strings.Contains(out, "没有可用") {
		t.Errorf("unknown skill result should explain: %q", out)
	}
}

func TestBuildSkillMiddleware_ListsSkills(t *testing.T) {
	be := &fakeSkillBackend{skills: []einoskill.Skill{
		{FrontMatter: einoskill.FrontMatter{Name: "alpha", Description: "阿尔法技能"}, Content: "alpha content"},
		{FrontMatter: einoskill.FrontMatter{Name: "beta", Description: "贝塔技能"}, Content: "beta content"},
	}}
	mw, err := BuildSkillMiddleware(context.Background(), be)
	if err != nil || mw == nil {
		t.Fatalf("build middleware: %v", err)
	}
	it := skillToolOf(t, mw)
	text := toolText(t, it)
	for _, want := range []string{"alpha", "阿尔法技能", "beta", "贝塔技能", "Base directory"} {
		if !strings.Contains(text, want) {
			t.Errorf("description missing %q: %s", want, text)
		}
	}
	if strings.Contains(text, "pdf") || strings.Contains(text, "xlsx") {
		t.Errorf("description must not advertise pdf/xlsx: %s", text)
	}
	if !strings.Contains(text, `"enum":["alpha","beta"]`) {
		t.Errorf("skill param should carry enum [alpha beta]: %s", text)
	}
	out, err := it.InvokableRun(context.Background(), `{"skill":"pdf"}`)
	if err != nil {
		t.Fatalf("unknown skill must be a tool result, got error: %v", err)
	}
	for _, want := range []string{"pdf", "alpha", "beta"} {
		if !strings.Contains(out, want) {
			t.Errorf("unknown skill result missing %q: %q", want, out)
		}
	}
	out, err = it.InvokableRun(context.Background(), `{"skill":"alpha"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "alpha content") {
		t.Errorf("known skill should return its content: %q", out)
	}
}

// 便携化规则：家目录写作 ~，Groot 工作目录写作 $GROOT_HOME，归不进去的绝对路径返回空串。
func TestPortableSkillDir(t *testing.T) {
	const (
		home  = "/home/tester"
		groot = "/opt/groot-home"
	)
	tests := []struct {
		name string
		dir  string
		user string
		gh   string
		want string
	}{
		{"空目录", "", home, groot, ""},
		{"相对路径原样保留", "agents/a/skills/s", home, groot, "agents/a/skills/s"},
		{"家目录下", filepath.Join(home, ".groot/agents/a/skills/s"), home, groot, "~/.groot/agents/a/skills/s"},
		{"恰好是家目录", home, home, groot, "~"},
		{"同前缀的兄弟目录不算家目录下", "/home/testerx/skills/s", home, groot, ""},
		{"家目录的父目录不算家目录下", "/home", home, groot, ""},
		{"Groot 工作目录下", filepath.Join(groot, "agents/a/skills/s"), home, groot, "$GROOT_HOME/agents/a/skills/s"},
		{"归不进去的绝对路径", "/var/lib/other/skill", home, groot, ""},
		{"家目录未知时不误判", filepath.Join(home, "x"), "", groot, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := portableSkillDir(tt.dir, tt.user, tt.gh); got != tt.want {
				t.Errorf("portableSkillDir(%q) = %q, want %q", tt.dir, got, tt.want)
			}
		})
	}
}

// 已知 Skill：Base directory 以 ~ 开头，结果中不出现宿主机绝对路径。
func TestSkillToolContent_KnownSkill(t *testing.T) {
	t.Setenv("HOME", "/home/tester")
	t.Setenv("GROOT_HOME", "")
	skill := einoskill.Skill{
		FrontMatter:   einoskill.FrontMatter{Name: "web-research"},
		Content:       "# 联网调研流程\n\n正文",
		BaseDirectory: filepath.Join("/home/tester", ".groot/agents/researcher/skills/web-research"),
	}
	got := skillToolContent(skill)
	want := "Launching skill: web-research\nBase directory for this skill: ~/.groot/agents/researcher/skills/web-research\n\n# 联网调研流程\n\n正文"
	if got != want {
		t.Errorf("skillToolContent = %q, want %q", got, want)
	}
	if strings.Contains(got, "/home/tester") {
		t.Errorf("工具结果泄露了宿主机绝对路径: %q", got)
	}
}

// 目录为空或无法便携化时省略 Base directory 行，正文仍完整返回。
func TestSkillToolContent_OmitsBaseDir(t *testing.T) {
	t.Setenv("HOME", "/home/tester")
	t.Setenv("GROOT_HOME", "")
	tests := []struct {
		name  string
		skill einoskill.Skill
	}{
		{"未知 Skill 没有目录", einoskill.Skill{
			FrontMatter: einoskill.FrontMatter{Name: "pdf"},
			Content:     `Skill "pdf" 不存在。`,
		}},
		{"无法便携化的绝对目录", einoskill.Skill{
			FrontMatter:   einoskill.FrontMatter{Name: "demo"},
			Content:       "demo body",
			BaseDirectory: "/var/lib/other/skill",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := skillToolContent(tt.skill)
			if strings.Contains(got, "Base directory") {
				t.Errorf("不应输出 Base directory 行: %q", got)
			}
			if !strings.Contains(got, tt.skill.Content) {
				t.Errorf("正文缺失: %q", got)
			}
			if tt.skill.BaseDirectory != "" && strings.Contains(got, tt.skill.BaseDirectory) {
				t.Errorf("不应输出宿主机绝对路径: %q", got)
			}
		})
	}
}

// 中间件端到端：调用已知 Skill 的工具结果不包含宿主机绝对路径。
func TestBuildSkillMiddleware_BaseDirectoryIsPortable(t *testing.T) {
	t.Setenv("HOME", "/home/tester")
	t.Setenv("GROOT_HOME", "")
	dir := filepath.Join("/home/tester", ".groot/agents/researcher/skills/demo")
	be := &fakeSkillBackend{skills: []einoskill.Skill{{
		FrontMatter:   einoskill.FrontMatter{Name: "demo", Description: "演示技能"},
		Content:       "demo body",
		BaseDirectory: dir,
	}}}
	mw, err := BuildSkillMiddleware(context.Background(), be)
	if err != nil || mw == nil {
		t.Fatalf("build middleware: %v", err)
	}
	out, err := skillToolOf(t, mw).InvokableRun(context.Background(), `{"skill":"demo"}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "/home/tester") {
		t.Errorf("工具结果泄露了宿主机绝对路径: %q", out)
	}
	want := "Base directory for this skill: ~/.groot/agents/researcher/skills/demo"
	if !strings.Contains(out, want) {
		t.Errorf("工具结果缺少便携目录 %q: %q", want, out)
	}
}

// 工具描述说明 Base directory 的便携前缀，模型才能正确展开。
func TestBuildSkillMiddleware_DescriptionMentionsPortableRoots(t *testing.T) {
	mw, err := BuildSkillMiddleware(context.Background(), &fakeSkillBackend{skills: []einoskill.Skill{
		{FrontMatter: einoskill.FrontMatter{Name: "alpha", Description: "阿尔法技能"}, Content: "alpha content"},
	}})
	if err != nil || mw == nil {
		t.Fatalf("build middleware: %v", err)
	}
	text := toolText(t, skillToolOf(t, mw))
	for _, want := range []string{"~", "$GROOT_HOME"} {
		if !strings.Contains(text, want) {
			t.Errorf("工具描述缺少便携前缀说明 %q: %s", want, text)
		}
	}
}

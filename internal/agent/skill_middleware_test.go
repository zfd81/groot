package agent

import (
	"context"
	"encoding/json"
	"fmt"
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

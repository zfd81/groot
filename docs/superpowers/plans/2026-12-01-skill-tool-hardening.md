# Skill 工具加固实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 skill 工具只暴露真实 Skill、参数带枚举，并把未知 Skill 变成可纠正的工具结果，避免小模型臆造 `pdf` 导致整轮终止。

**Architecture:** 新增 `internal/agent/skill_middleware.go`（`BuildSkillMiddleware` + `gracefulSkillBackend`），替换 main.go、子 Agent 解析、Solo 模式三处直接构建 skill 中间件的代码；补单元测试与 README 说明。

**Tech Stack:** Go 1.x、cloudwego/eino v0.9.23。

**Spec:** `docs/superpowers/specs/2026-12-01-skill-tool-hardening-design.md`

## Global Constraints

- Go 测试与源码同包；不新增测试工具或目录。
- 所有改动留在工作区，**不执行 git commit / push**；用悬空快照记录工作区。
- 已知 Skill 的加载与 fork/inline 语义不变。
- Go 代码 gofmt。
- 不删除既有测试。

## Review Focus

- 零 Skill：工具描述不含 `pdf`/`xlsx` 示例，调用任意名称返回工具结果且无 error。
- 有 Skill：描述列真实名称/描述，参数 Enum 与名单一致，未知名称返回可用名单。
- 主 Agent、子 Agent、Solo 三处都使用 `BuildSkillMiddleware`，不再出现 eino 默认描述。

---

### Task 1: skill 中间件统一构建与未知名称回灌

**Files:**
- Create: `internal/agent/skill_middleware.go`
- Create: `internal/agent/skill_middleware_test.go`
- Modify: `cmd/groot/main.go`（替换中间件构建）
- Modify: `internal/agent/subagent_registry.go`（子 Agent 构建）
- Modify: `internal/agent/executor.go`（Solo 复用）
- Modify: `README.md`（Skill 行为说明）

**Interfaces:**
- Produces: `func BuildSkillMiddleware(ctx context.Context, backend einoskill.Backend) (adk.ChatModelAgentMiddleware, error)`
- Consumes: `einoskill.Backend`（`List`/`Get`）

- [ ] **Step 1: 写失败测试**

`internal/agent/skill_middleware_test.go`：

```go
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
	for _, want := range []string{"alpha", "阿尔法技能", "beta", "贝塔技能"} {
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
```

- [ ] **Step 2: 运行并确认失败**
Run: `go test ./internal/agent/ -run 'TestBuildSkillMiddleware' -v`
Expected: 编译失败（`BuildSkillMiddleware` 未定义）。

- [ ] **Step 3: 实现 `BuildSkillMiddleware`**

`internal/agent/skill_middleware.go`：

```go
package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/adk"
	einoskill "github.com/cloudwego/eino/adk/middlewares/skill"
	"github.com/cloudwego/eino/schema"
)

// BuildSkillMiddleware 构建主 Agent 与子 Agent 共用的 skill 中间件。
// 工具描述只列真实 Skill；参数带枚举；未知名称返回可纠正的工具结果而不是 error。
// 即使当前没有 Skill 也返回中间件：Skill 目录是动态扫描的，后续新增的 Skill
// 在下一次模型调用时即可见。
func BuildSkillMiddleware(ctx context.Context, backend einoskill.Backend) (adk.ChatModelAgentMiddleware, error) {
	if backend == nil {
		return nil, nil
	}
	graceful := &gracefulSkillBackend{inner: backend}
	return einoskill.NewMiddleware(ctx, &einoskill.Config{
		Backend: graceful,
		CustomSystemPrompt: func(ctx context.Context, toolName string) string {
			return skillSystemPrompt(ctx, backend, toolName)
		},
		CustomToolDescription: func(ctx context.Context, skills []einoskill.FrontMatter) string {
			return skillToolDescription(skills)
		},
		CustomToolParams: func(ctx context.Context, defaults map[string]*schema.ParameterInfo) (map[string]*schema.ParameterInfo, error) {
			matters, err := backend.List(ctx)
			if err != nil {
				return nil, fmt.Errorf("list skills: %w", err)
			}
			if p := defaults["skill"]; p != nil {
				if len(matters) == 0 {
					p.Desc = "当前没有可用的 Skill，不要调用此工具"
				} else {
					names := make([]string, 0, len(matters))
					for _, m := range matters {
						names = append(names, m.Name)
					}
					p.Enum = names
					p.Desc = "Skill 名称，只能取下面枚举中的值"
				}
			}
			return defaults, nil
		},
	})
}

// gracefulSkillBackend 把未知 Skill 变成带纠正提示的合成 Skill，
// 让模型拿到工具结果而不是让 eino 把错误升级为 NodeRunError。
type gracefulSkillBackend struct{ inner einoskill.Backend }

func (b *gracefulSkillBackend) List(ctx context.Context) ([]einoskill.FrontMatter, error) {
	return b.inner.List(ctx)
}

func (b *gracefulSkillBackend) Get(ctx context.Context, name string) (einoskill.Skill, error) {
	matters, err := b.inner.List(ctx)
	if err != nil {
		return einoskill.Skill{}, err
	}
	for _, m := range matters {
		if m.Name == name {
			return b.inner.Get(ctx, name)
		}
	}
	return einoskill.Skill{
		FrontMatter: einoskill.FrontMatter{Name: name},
		Content:     unavailableSkillContent(name, matters),
	}, nil
}

func unavailableSkillContent(name string, matters []einoskill.FrontMatter) string {
	if len(matters) == 0 {
		return fmt.Sprintf("Skill %q 不存在。当前没有可用的 Skill，请直接回答，不要再次调用此工具。", name)
	}
	names := make([]string, 0, len(matters))
	for _, m := range matters {
		names = append(names, m.Name)
	}
	return fmt.Sprintf("Skill %q 不存在。可用 Skill：%s。请从列表中选择；若都不匹配，请直接回答。",
		name, strings.Join(names, "、"))
}

func skillToolDescription(skills []einoskill.FrontMatter) string {
	if len(skills) == 0 {
		return "当前没有可用的 Skill。不要调用此工具，直接用你的知识回答用户。"
	}
	var sb strings.Builder
	sb.WriteString("加载并执行指定的 Skill。只能使用以下名称，禁止编造：\n")
	for _, s := range skills {
		fmt.Fprintf(&sb, "- %s: %s\n", s.Name, s.Description)
	}
	return sb.String()
}

func skillSystemPrompt(ctx context.Context, backend einoskill.Backend, toolName string) string {
	matters, err := backend.List(ctx)
	if err != nil || len(matters) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## 可用 Skill\n\n")
	b.WriteString("以下 Skill 提供专业能力和结构化工作流程。")
	b.WriteString("当用户请求与某个 Skill 描述匹配时，必须使用 `" + toolName + "` 工具加载完整指令后执行。\n\n")
	b.WriteString("| Skill | 描述 |\n")
	b.WriteString("|-------|------|\n")
	for _, m := range matters {
		b.WriteString("| **" + m.Name + "** | " + m.Description + " |\n")
	}
	b.WriteString("\n")
	b.WriteString("**重要**：以上仅为概要，完整操作指令需通过 `" + toolName + "(\"<名称>\")` 工具获取。")
	b.WriteString("匹配到 Skill 时必须先加载再执行，不要跳过。\n")
	return b.String()
}
```

- [ ] **Step 4: 接入三处构建点**

`cmd/groot/main.go`：把 `skillMiddleware, err := einoskill.NewMiddleware(... CustomSystemPrompt ...)` 整块替换为：

```go
skillMiddleware, err := agent.BuildSkillMiddleware(context.Background(), skillBackend)
if err != nil {
	log.Error("无法创建Skill中间件", zap.Error(err))
}
```

保留 `skillBackend` 的创建。若 `strings` 在 main.go 中已无其它用途，删除 import。

`internal/agent/subagent_registry.go`：

```go
skillMW, err := BuildSkillMiddleware(ctx, skillBK)
```

`internal/agent/executor.go` Solo 分支：

```go
if entry.SkillMW != nil {
	middlewares = []adk.ChatModelAgentMiddleware{entry.SkillMW}
} else if entry.SkillBK != nil {
	mw, err := BuildSkillMiddleware(parentCtx, entry.SkillBK)
	if err == nil && mw != nil {
		middlewares = []adk.ChatModelAgentMiddleware{mw}
	} else if err != nil {
		sessionLog.Error("子 Agent skill 中间件创建失败",
			zap.String("agent", task.AgentName),
			zap.Error(err))
		middlewares = nil
	}
} else {
	middlewares = nil
}
```

- [ ] **Step 5: 运行并通过**

Run: `go test ./internal/agent/ -run 'TestBuildSkillMiddleware' -v`
Run: `go test ./internal/agent/ ./internal/api/handler/`
Expected: PASS

- [ ] **Step 6: README**

在 Skill 章节补一句：没有可用 Skill 时 `skill` 工具会说明并返回提示；调用不存在的名称会得到可用名单，不会终止对话。

- [ ] **Step 7: 悬空快照**

```bash
TMP_INDEX=$(mktemp -u); GIT_INDEX_FILE=$TMP_INDEX git add -A; TREE=$(GIT_INDEX_FILE=$TMP_INDEX git write-tree); SNAP=$(git commit-tree "$TREE" -m "snapshot: skill tool hardening"); rm -f "$TMP_INDEX"; echo "snap=$SNAP"
```

---

## 完成前验证

- [ ] `gofmt -l internal/agent cmd/groot` 输出为空
- [ ] `go test ./...` 通过
- [ ] `go build ./...` 通过
- [ ] 未执行任何 commit / push

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudwego/eino/adk/middlewares/skill"
	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"github.com/zfd81/groot/internal/agent"
	"github.com/zfd81/groot/internal/api/errbody"
	"github.com/zfd81/groot/internal/api/types"
	"github.com/zfd81/groot/internal/logger"
)

// 注：fakeSkillBackend 已在 agents_test.go 中声明（同 package），此处直接复用，
// 避免重复声明导致编译失败。

// TestSkillsHandler_UnknownAgent 验证 X-Agent-Name 指向未注册 Agent 时返 400。
func TestSkillsHandler_UnknownAgent(t *testing.T) {
	reg := newTestRegistry(t, 1, nil)
	h := NewSkillsHandler(reg, logger.NewNop())
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	rc.Request.Header.Set("X-Agent-Name", "nope")
	h.Serve(context.Background(), rc)
	assertEnvelopeError(t, rc, 400, errbody.TypeInvalidRequest, errbody.CodeUnknownAgent)
	if !strings.Contains(string(rc.Response.Body()), "Unknown agent") {
		t.Errorf("body should contain 'Unknown agent', got %s", rc.Response.Body())
	}
}

// TestSkillsHandler_NilRegistryReturns400 验证 registry 为 nil 时同样返 400。
// 这是配置异常，但用户视角仍为 unknown_agent；运维通过日志区分。
func TestSkillsHandler_NilRegistryReturns400(t *testing.T) {
	h := NewSkillsHandler(nil, logger.NewNop())
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	rc.Request.Header.Set("X-Agent-Name", "any")
	h.Serve(context.Background(), rc)
	assertEnvelopeError(t, rc, 400, errbody.TypeInvalidRequest, errbody.CodeUnknownAgent)
}

// TestSkillsHandler_MainAgentDelegatesToBackend 验证不传 header 与 X-Agent-Name=groot
// 两条路径等价，都走主 Agent backend。
func TestSkillsHandler_MainAgentDelegatesToBackend(t *testing.T) {
	matters := []skill.FrontMatter{
		{Name: "echo", Description: "回显"},
	}
	reg := newTestRegistry(t, 1, nil)
	setSkillBackend(t, reg, agent.MainAgentName, &fakeSkillBackend{matters: matters})
	h := NewSkillsHandler(reg, logger.NewNop())

	cases := []struct{ name, header string }{
		{"omit", ""},
		{"groot", agent.MainAgentName},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rc := app.NewContext(0)
			rc.Request.Header.SetMethod(consts.MethodGet)
			if c.header != "" {
				rc.Request.Header.Set("X-Agent-Name", c.header)
			}
			h.Serve(context.Background(), rc)
			if rc.Response.StatusCode() != 200 {
				t.Fatalf("expected 200, got %d body=%s", rc.Response.StatusCode(), rc.Response.Body())
			}
			var resp types.SkillsResponse
			if err := json.Unmarshal(rc.Response.Body(), &resp); err != nil {
				t.Fatal(err)
			}
			if len(resp.Skills) != 1 || resp.Skills[0].Name != "echo" {
				t.Fatalf("unexpected resp: %+v", resp)
			}
		})
	}
}

// TestSkillsHandler_DelegationBackend 验证被委派 Agent 的路径正确从 entry.SkillBK 取数据，
// 且不污染到主 Agent backend。
func TestSkillsHandler_DelegationBackend(t *testing.T) {
	reg := newTestRegistry(t, 1, map[string]string{"db-agent": "数据库专家"})
	setSkillBackend(t, reg, "db-agent", &fakeSkillBackend{matters: []skill.FrontMatter{{Name: "sub-skill", Description: "子"}}})

	// groot 的 backend 给一个不同的值，确认不会被错误返回
	setSkillBackend(t, reg, agent.MainAgentName, &fakeSkillBackend{matters: []skill.FrontMatter{{Name: "main-skill", Description: "主"}}})
	h := NewSkillsHandler(reg, logger.NewNop())

	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	rc.Request.Header.Set("X-Agent-Name", "db-agent")
	h.Serve(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("expected 200, got %d", rc.Response.StatusCode())
	}
	var resp types.SkillsResponse
	if err := json.Unmarshal(rc.Response.Body(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Skills) != 1 || resp.Skills[0].Name != "sub-skill" {
		t.Fatalf("expected sub-skill from sub agent, got %+v", resp.Skills)
	}
}

// TestSkillsHandler_BackendListErrorDegrades 验证 backend.List 失败时降级为 200 + 空数组。
// 与 SkillsResponse 的 200 + 空数组形态保持一致；故障细节通过日志暴露。
func TestSkillsHandler_BackendListErrorDegrades(t *testing.T) {
	reg := newTestRegistry(t, 1, nil)
	setSkillBackend(t, reg, agent.MainAgentName, &fakeSkillBackend{err: errors.New("boom")})
	h := NewSkillsHandler(reg, logger.NewNop())
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	h.Serve(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("expected 200 (degraded), got %d", rc.Response.StatusCode())
	}
	var resp types.SkillsResponse
	if err := json.Unmarshal(rc.Response.Body(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Skills) != 0 {
		t.Fatalf("expected empty skills, got %+v", resp.Skills)
	}
}

// TestSkills_DefaultsToGroot 验证 X-Agent-Name 省略时取 groot：数据来自注册表中
// groot 条目的 skill 后端，与显式传 groot 的结果相同。
func TestSkills_DefaultsToGroot(t *testing.T) {
	reg := newTestRegistry(t, 1, map[string]string{"db-agent": "数据库专家"})
	setSkillBackend(t, reg, agent.MainAgentName, &fakeSkillBackend{matters: []skill.FrontMatter{{Name: "groot-skill", Description: "默认"}}})
	setSkillBackend(t, reg, "db-agent", &fakeSkillBackend{matters: []skill.FrontMatter{{Name: "sub-skill", Description: "子"}}})
	h := NewSkillsHandler(reg, logger.NewNop())

	for _, header := range []string{"", agent.MainAgentName} {
		rc := app.NewContext(0)
		rc.Request.Header.SetMethod(consts.MethodGet)
		if header != "" {
			rc.Request.Header.Set("X-Agent-Name", header)
		}
		h.Serve(context.Background(), rc)
		if got := rc.Response.StatusCode(); got != 200 {
			t.Fatalf("header=%q: expected 200, got %d body=%s", header, got, rc.Response.Body())
		}
		var resp types.SkillsResponse
		if err := json.Unmarshal(rc.Response.Body(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Total != 1 || len(resp.Skills) != 1 || resp.Skills[0].Name != "groot-skill" {
			t.Errorf("header=%q: 期望 groot 的 skill，实际 %+v", header, resp)
		}
	}
}

// TestSkillsHandler_MissingSkillsDirReturnsEmptyList 验证 Agent 的 skills/ 目录不存在时
// skills 列表接口返回 200 与空数组，走的是注册表构建出的真实 skill 后端。
func TestSkillsHandler_MissingSkillsDirReturnsEmptyList(t *testing.T) {
	reg := newTestRegistry(t, 1, map[string]string{"db-agent": "数据库专家"})
	h := NewSkillsHandler(reg, logger.NewNop())

	for _, name := range []string{agent.MainAgentName, "db-agent"} {
		entry, _, ok := reg.Get(name)
		if !ok {
			t.Fatalf("agent %q is not registered", name)
		}
		if err := os.Remove(filepath.Join(entry.Dir, "skills")); err != nil {
			t.Fatalf("remove %s/skills: %v", name, err)
		}
		if _, err := entry.SkillBK.List(context.Background()); err != nil {
			t.Errorf("%s: SkillBK.List with skills/ absent: error = %v, want nil", name, err)
		}

		rc := app.NewContext(0)
		rc.Request.Header.SetMethod(consts.MethodGet)
		rc.Request.Header.Set("X-Agent-Name", name)
		h.Serve(context.Background(), rc)
		if got := rc.Response.StatusCode(); got != 200 {
			t.Fatalf("%s: status = %d, want 200, body=%s", name, got, rc.Response.Body())
		}
		var resp types.SkillsResponse
		if err := json.Unmarshal(rc.Response.Body(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Total != 0 || resp.Skills == nil || len(resp.Skills) != 0 {
			t.Errorf("%s: response = %+v, want an empty list", name, resp)
		}
	}
}

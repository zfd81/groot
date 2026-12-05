package handler

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"github.com/zfd81/groot/internal/agent"
	"github.com/zfd81/groot/internal/api/errbody"
	"github.com/zfd81/groot/internal/api/types"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/mcp"
)

// TestToolsHandler_UnknownAgent 验证 X-Agent-Name 指向未注册 Agent 时返 400。
func TestToolsHandler_UnknownAgent(t *testing.T) {
	reg := newTestRegistry(t, 1, nil)
	h := NewToolsHandler(reg, logger.NewNop())
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	rc.Request.Header.Set("X-Agent-Name", "nope")
	h.Serve(context.Background(), rc)
	assertEnvelopeError(t, rc, 400, errbody.TypeInvalidRequest, errbody.CodeUnknownAgent)
	if !strings.Contains(string(rc.Response.Body()), "Unknown agent") {
		t.Errorf("body should contain 'Unknown agent', got %s", rc.Response.Body())
	}
}

// TestToolsHandler_NilRegistryReturns400 验证 registry == nil 时同样 400。
// 这是配置异常，但用户视角仍为 unknown_agent；运维通过日志区分。
func TestToolsHandler_NilRegistryReturns400(t *testing.T) {
	h := NewToolsHandler(nil, logger.NewNop())
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	rc.Request.Header.Set("X-Agent-Name", "any")
	h.Serve(context.Background(), rc)
	assertEnvelopeError(t, rc, 400, errbody.TypeInvalidRequest, errbody.CodeUnknownAgent)
}

// TestToolsHandler_MainAgentExposesCallAgent 验证主 Agent 路径下，
// /tools 响应包含合成 group "_builtin"，其内含 call_agent 工具——
// 与 groot 作为顶层执行者时挂载该工具的条件一致。
//
// 即使主 Agent 没声明 MCP，call_agent 也应可见。
func TestToolsHandler_MainAgentExposesCallAgent(t *testing.T) {
	reg := newTestRegistry(t, 1, map[string]string{"weather": "天气查询"})
	h := NewToolsHandler(reg, logger.NewNop())
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	h.Serve(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("expected 200, got %d", rc.Response.StatusCode())
	}
	var grouped map[string]types.ToolsGroup
	if err := json.Unmarshal(rc.Response.Body(), &grouped); err != nil {
		t.Fatalf("响应应是 group map JSON，解析失败：%v body=%s", err, rc.Response.Body())
	}
	builtin, ok := grouped["_builtin"]
	if !ok {
		t.Fatalf("主 Agent 响应应含 _builtin group，实际 %+v", grouped)
	}
	if len(builtin.Tools) != 1 || builtin.Tools[0].Name != "call_agent" {
		t.Errorf("_builtin group 应只含 call_agent，实际 %+v", builtin.Tools)
	}
}

// TestToolsHandler_GrootHeaderEquivalentToOmit 验证 X-Agent-Name=groot 与不传 header 等价。
// 主 Agent 路径下 call_agent 同样可见。
func TestToolsHandler_GrootHeaderEquivalentToOmit(t *testing.T) {
	reg := newTestRegistry(t, 1, map[string]string{"weather": "天气查询"})
	h := NewToolsHandler(reg, logger.NewNop())
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	rc.Request.Header.Set("X-Agent-Name", agent.MainAgentName)
	h.Serve(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("expected 200, got %d", rc.Response.StatusCode())
	}
	var grouped map[string]types.ToolsGroup
	if err := json.Unmarshal(rc.Response.Body(), &grouped); err != nil {
		t.Fatalf("解析失败：%v body=%s", err, rc.Response.Body())
	}
	if _, ok := grouped["_builtin"]; !ok {
		t.Errorf("X-Agent-Name=groot 应等价于不传，响应应含 _builtin group，实际 %+v", grouped)
	}
}

// TestToolsHandler_DelegationDoesNotExposeCallAgent 验证 X-Agent-Name 指向已注册、
// 未声明任何 MCP 的 Agent 时：返回 200，且响应不含合成分组 _builtin。
func TestToolsHandler_DelegationDoesNotExposeCallAgent(t *testing.T) {
	reg := newTestRegistry(t, 1, map[string]string{"llm-only-agent": "只用 LLM"}) // 未声明任何 MCP
	h := NewToolsHandler(reg, logger.NewNop())

	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	rc.Request.Header.Set("X-Agent-Name", "llm-only-agent")
	h.Serve(context.Background(), rc)

	if got := rc.Response.StatusCode(); got != 200 {
		t.Fatalf("expected 200, got %d body=%s", got, rc.Response.Body())
	}
	var grouped map[string]types.ToolsGroup
	if err := json.Unmarshal(rc.Response.Body(), &grouped); err != nil {
		t.Fatalf("解析失败：%v body=%s", err, rc.Response.Body())
	}
	if _, ok := grouped["_builtin"]; ok {
		t.Errorf("指定 Agent 的 /tools 不应含 _builtin (call_agent)，实际 %+v", grouped)
	}
}

// TestToolsHandler_GroupCarriesMCPTypeAndDescription 验证响应分组回填 MCP 定义中的
// type 与 description（前端在分组标题处展示类型标签与描述）；合成分组 _builtin 二者为空。
func TestToolsHandler_GroupCarriesMCPTypeAndDescription(t *testing.T) {
	reg := newTestRegistry(t, 1, map[string]string{"weather": "天气查询"})
	reg.Main().MCPManager.Register(
		&mcp.MCPConfig{Name: "api-proxy", Type: mcp.MCPTypeSSE, Description: "HTTP API 代理", IsActive: true},
		[]mcp.ToolDefinition{{Name: "call_api", Description: "Call predefined HTTP APIs"}},
		"",
	)
	h := NewToolsHandler(reg, logger.NewNop())

	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	h.Serve(context.Background(), rc)

	if got := rc.Response.StatusCode(); got != 200 {
		t.Fatalf("expected 200, got %d body=%s", got, rc.Response.Body())
	}
	var grouped map[string]types.ToolsGroup
	if err := json.Unmarshal(rc.Response.Body(), &grouped); err != nil {
		t.Fatalf("解析失败：%v body=%s", err, rc.Response.Body())
	}

	g, ok := grouped["api-proxy"]
	if !ok {
		t.Fatalf("响应应含 api-proxy group，实际 %+v", grouped)
	}
	if g.Type != "sse" {
		t.Errorf("api-proxy group Type 应为 sse，实际 %q", g.Type)
	}
	if g.Description != "HTTP API 代理" {
		t.Errorf("api-proxy group Description 应为 MCP 定义中的描述，实际 %q", g.Description)
	}
	if g.Total != 1 || len(g.Tools) != 1 || g.Tools[0].Name != "call_api" {
		t.Errorf("api-proxy group 工具列表不符，实际 %+v", g)
	}

	builtin, ok := grouped["_builtin"]
	if !ok {
		t.Fatalf("主 Agent 响应应含 _builtin group，实际 %+v", grouped)
	}
	if builtin.Type != "" || builtin.Description != "" {
		t.Errorf("_builtin 合成分组不应携带 type/description，实际 type=%q desc=%q", builtin.Type, builtin.Description)
	}
}

// TestToolsHandler_EmptyRegistryHidesCallAgent 验证没有任何可委派 Agent 时，
// 主 Agent 不暴露 call_agent：没有可委派对象时该工具不挂载。
func TestToolsHandler_EmptyRegistryHidesCallAgent(t *testing.T) {
	h := NewToolsHandler(newTestRegistry(t, 1, nil), logger.NewNop())
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	h.Serve(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("expected 200, got %d", rc.Response.StatusCode())
	}
	var grouped map[string]types.ToolsGroup
	if err := json.Unmarshal(rc.Response.Body(), &grouped); err != nil {
		t.Fatalf("解析失败：%v body=%s", err, rc.Response.Body())
	}
	if _, ok := grouped["_builtin"]; ok {
		t.Fatalf("空注册表不应含 _builtin (call_agent)，实际 %+v", grouped)
	}
}

// TestTools_BuiltinGroupFollowsDelegates 验证 _builtin 分组只取决于所请求 Agent 当前
// 有没有可委派对象，对 groot 与其他 Agent 同样成立。
func TestTools_BuiltinGroupFollowsDelegates(t *testing.T) {
	withDelegates := map[string]string{
		"coder":  "---\ndescription: 写代码\nagents: [tester]\n---\n",
		"tester": "---\ndescription: 跑测试\nagents: []\n---\n",
	}
	grootWithout := map[string]string{
		agent.MainAgentName: "---\nagents: []\n---\n",
		"coder":             "---\ndescription: 写代码\n---\n",
	}
	cases := []struct {
		name   string
		files  map[string]string
		header string // 空表示不带 X-Agent-Name
		want   bool
	}{
		{"groot 有可委派对象", withDelegates, "", true},
		{"groot 的 agents 为空列表", grootWithout, "", false},
		{"其他 Agent 有可委派对象", withDelegates, "coder", true},
		{"其他 Agent 的 agents 为空列表", withDelegates, "tester", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := NewToolsHandler(newTestRegistryFromFiles(t, 1, c.files), logger.NewNop())
			rc := app.NewContext(0)
			rc.Request.Header.SetMethod(consts.MethodGet)
			if c.header != "" {
				rc.Request.Header.Set("X-Agent-Name", c.header)
			}
			h.Serve(context.Background(), rc)
			if got := rc.Response.StatusCode(); got != 200 {
				t.Fatalf("expected 200, got %d body=%s", got, rc.Response.Body())
			}
			var grouped map[string]types.ToolsGroup
			if err := json.Unmarshal(rc.Response.Body(), &grouped); err != nil {
				t.Fatalf("解析失败：%v body=%s", err, rc.Response.Body())
			}
			builtin, ok := grouped["_builtin"]
			if ok != c.want {
				t.Fatalf("_builtin 出现 = %v, 期望 %v；响应 %+v", ok, c.want, grouped)
			}
			if !c.want {
				return
			}
			if builtin.Total != 1 || len(builtin.Tools) != 1 || builtin.Tools[0].Name != "call_agent" {
				t.Errorf("_builtin 应只含 call_agent，实际 %+v", builtin)
			}
		})
	}
}

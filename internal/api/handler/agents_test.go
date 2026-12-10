package handler

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/cloudwego/eino/adk/middlewares/skill"
	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/cloudwego/hertz/pkg/route/param"

	"github.com/zfd81/groot/internal/agent"
	"github.com/zfd81/groot/internal/api/errbody"
	"github.com/zfd81/groot/internal/api/types"
	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/logger"
)

// fakeSkillBackend 是 skill.Backend 的最小实现，覆盖 List 成功/失败两条路径。
//
// skill.Backend 接口只有 List 与 Get 两个方法（见 eino skill.go）；
// listAgentSkills 仅消费 List，Get 在这里给出未实现桩——若有调用立刻失败暴露问题。
type fakeSkillBackend struct {
	matters []skill.FrontMatter
	err     error
}

func (f *fakeSkillBackend) List(ctx context.Context) ([]skill.FrontMatter, error) {
	return f.matters, f.err
}

func (f *fakeSkillBackend) Get(ctx context.Context, name string) (skill.Skill, error) {
	return skill.Skill{}, errors.New("not implemented")
}

// newTestRegistry 在 t.TempDir() 下按 defs（Agent 名 → description）建 agents 目录并构建注册表。
// groot 的条目始终存在；defs 为空时注册表里只有 groot。
func newTestRegistry(t *testing.T, maxConcurrency int, defs map[string]string) *agent.AgentRegistry {
	t.Helper()
	files := make(map[string]string, len(defs))
	for name, description := range defs {
		files[name] = testAgentMD(description)
	}
	return newTestRegistryFromFiles(t, maxConcurrency, files)
}

// newTestRegistryFromFiles 按 files（Agent 名 → agent.md 原文）建 agents 目录并构建注册表。
// 键为 groot 时写的是默认 Agent 的定义。
func newTestRegistryFromFiles(t *testing.T, maxConcurrency int, files map[string]string) *agent.AgentRegistry {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "agents")
	for name, content := range files {
		agentDir := filepath.Join(dir, name)
		if err := os.MkdirAll(agentDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(agentDir, "agent.md"), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	reg := agent.BuildAgentRegistry(context.Background(), dir, config.DelegationConfig{MaxConcurrency: maxConcurrency}, nil, logger.NewNop())
	t.Cleanup(func() { reg.Close() })
	return reg
}

// testAgentMD 生成只带 description 的 agent.md。
func testAgentMD(description string) string {
	return "---\ndescription: " + description + "\n---\n\n# 指令\n"
}

// setSkillBackend 把已注册 Agent 的 skill 后端换成替身。
func setSkillBackend(t *testing.T, reg *agent.AgentRegistry, name string, be skill.Backend) {
	t.Helper()
	entry, _, ok := reg.Get(name)
	if !ok {
		t.Fatalf("agent %q is not registered", name)
	}
	entry.SkillBK = be
}

// TestAgentsHandler_ListsGrootFirst 验证 /agents 响应：
//   - 主 Agent groot 永远是 Agents[0]
//   - 其他 Agent 按 Names() 字典序
//   - skills 字段总是非 nil（即使为空 []）
func TestAgentsHandler_ListsGrootFirst(t *testing.T) {
	reg := newTestRegistry(t, 1, map[string]string{"db-agent": "数据库专家", "weather-agent": "天气查询"})

	h := NewAgentsHandler(reg, logger.NewNop())

	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	h.Serve(context.Background(), rc)

	if got := rc.Response.StatusCode(); got != 200 {
		t.Fatalf("expected 200, got %d body=%s", got, rc.Response.Body())
	}

	var resp types.AgentsResponse
	if err := json.Unmarshal(rc.Response.Body(), &resp); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, rc.Response.Body())
	}
	if len(resp.Agents) != 3 {
		t.Fatalf("expected 3 agents, got %d: %+v", len(resp.Agents), resp.Agents)
	}
	if resp.Agents[0].Name != agent.MainAgentName {
		t.Errorf("Agents[0] = %s, want %s (groot first)", resp.Agents[0].Name, agent.MainAgentName)
	}
	// 字典序：db-agent 在前，weather-agent 在后
	if resp.Agents[1].Name != "db-agent" || resp.Agents[2].Name != "weather-agent" {
		t.Errorf("其他 Agent 排序错误: %s, %s", resp.Agents[1].Name, resp.Agents[2].Name)
	}
	if resp.Agents[1].Description != "数据库专家" || resp.Agents[2].Description != "天气查询" {
		t.Errorf("description 应取自各自的 agent.md: %+v", resp.Agents)
	}
	// skills 字段非 nil
	for i, a := range resp.Agents {
		if a.Skills == nil {
			t.Errorf("Agents[%d] (%s).Skills is nil, want empty slice", i, a.Name)
		}
	}
}

// TestAgentsHandler_NilRegistryReturnsEmptyList 验证注册表缺失时返回空列表（[] 而不是 null）。
func TestAgentsHandler_NilRegistryReturnsEmptyList(t *testing.T) {
	h := NewAgentsHandler(nil, logger.NewNop())
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	h.Serve(context.Background(), rc)

	if got := rc.Response.StatusCode(); got != 200 {
		t.Fatalf("expected 200, got %d", got)
	}
	if got := string(rc.Response.Body()); got != `{"agents":[]}` {
		t.Fatalf("body = %s, want {\"agents\":[]}", got)
	}
}

// TestAgentsHandler_BackendListError 验证 backend.List 返回 err 时降级为空 slice，
// 整体仍 200，listAgentSkills 不会让 handler 抛 5xx。
//
// 这是修复后的契约：失败已被显式 Info 出来（通过 logger.NewNop() 吞掉日志），
// 但响应结构保持稳定——空数组而非 nil，前端可解析。
func TestAgentsHandler_BackendListError(t *testing.T) {
	reg := newTestRegistry(t, 1, map[string]string{"flaky-agent": "skill backend 不稳"})
	setSkillBackend(t, reg, "flaky-agent", &fakeSkillBackend{err: errors.New("boom")})
	h := NewAgentsHandler(reg, logger.NewNop())

	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	h.Serve(context.Background(), rc)

	if got := rc.Response.StatusCode(); got != 200 {
		t.Fatalf("expected 200 (degraded), got %d body=%s", got, rc.Response.Body())
	}
	var resp types.AgentsResponse
	if err := json.Unmarshal(rc.Response.Body(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Agents) != 2 {
		t.Fatalf("expected 2 agents (groot + flaky-agent), got %d", len(resp.Agents))
	}
	flaky := resp.Agents[1]
	if flaky.Name != "flaky-agent" {
		t.Fatalf("unexpected order: %+v", resp.Agents)
	}
	if flaky.Skills == nil {
		t.Fatalf("Skills should be empty slice, not nil")
	}
	if len(flaky.Skills) != 0 {
		t.Fatalf("expected 0 skills due to backend error, got %+v", flaky.Skills)
	}
}

// TestAgentsHandler_BackendListSuccess 验证 backend.List 返回 frontMatter 时被正确转换为 SkillInfo。
//
// 覆盖正常路径：FrontMatter.Name/Description 字段映射到 SkillInfo 同名字段，
// 顺序保持与 backend 给出的顺序一致。
func TestAgentsHandler_BackendListSuccess(t *testing.T) {
	matters := []skill.FrontMatter{
		{Name: "echo", Description: "回显工具"},
		{Name: "sql", Description: "查 SQL"},
	}
	reg := newTestRegistry(t, 1, map[string]string{"data-agent": "数据查询"})
	setSkillBackend(t, reg, "data-agent", &fakeSkillBackend{matters: matters})
	h := NewAgentsHandler(reg, logger.NewNop())

	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	h.Serve(context.Background(), rc)

	if got := rc.Response.StatusCode(); got != 200 {
		t.Fatalf("expected 200, got %d", got)
	}
	var resp types.AgentsResponse
	if err := json.Unmarshal(rc.Response.Body(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	data := resp.Agents[1]
	if len(data.Skills) != 2 {
		t.Fatalf("expected 2 skills, got %+v", data.Skills)
	}
	if data.Skills[0].Name != "echo" || data.Skills[0].Description != "回显工具" {
		t.Errorf("Skills[0] mismatch: %+v", data.Skills[0])
	}
	if data.Skills[1].Name != "sql" || data.Skills[1].Description != "查 SQL" {
		t.Errorf("Skills[1] mismatch: %+v", data.Skills[1])
	}
}

// defRequest 构造带 :name 路由参数的请求上下文并调用 Definition。
func defRequest(h *AgentsHandler, name string) *app.RequestContext {
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	rc.Params = append(rc.Params, param.Param{Key: "name", Value: name})
	h.Definition(context.Background(), rc)
	return rc
}

// TestAgentsHandler_DefinitionFileMissing 验证定义查看接口实时读盘：已注册 Agent 的定义文件
// 被删除后返回 404，不泄漏磁盘路径细节（message 为固定文案）。
func TestAgentsHandler_DefinitionFileMissing(t *testing.T) {
	reg := newTestRegistry(t, 1, map[string]string{"ghost-agent": "文件已被删"})
	entry, _, ok := reg.Get("ghost-agent")
	if !ok {
		t.Fatal("ghost-agent is not registered")
	}
	if err := os.Remove(filepath.Join(entry.Dir, "agent.md")); err != nil {
		t.Fatal(err)
	}
	h := NewAgentsHandler(reg, logger.NewNop())

	rc := defRequest(h, "ghost-agent")
	assertEnvelopeError(t, rc, 404, errbody.TypeInvalidRequest, errbody.CodeInvalidRequest)

	// groot 的 agent.md 缺失同样 404
	if err := os.Remove(filepath.Join(reg.Main().Dir, "agent.md")); err != nil {
		t.Fatal(err)
	}
	rc2 := defRequest(h, agent.MainAgentName)
	assertEnvelopeError(t, rc2, 404, errbody.TypeInvalidRequest, errbody.CodeInvalidRequest)
}

// TestAgentsHandler_ListUsesLoadedDefinitions 验证 /agents 取注册表启动时加载的定义：
// 启动后改写、删除 agent.md 或删除整个 Agent 目录，列表内容不变。
func TestAgentsHandler_ListUsesLoadedDefinitions(t *testing.T) {
	reg := newTestRegistryFromFiles(t, 1, map[string]string{
		"a": "---\ndescription: 启动时的 A\nagents: [b]\n---\n正文\n",
		"b": testAgentMD("启动时的 B"),
		"c": testAgentMD("启动时的 C"),
	})
	h := NewAgentsHandler(reg, logger.NewNop())
	before := serveAgentsList(t, h)

	agentsDir := filepath.Dir(reg.Main().Dir)
	if err := os.WriteFile(filepath.Join(agentsDir, "a", "agent.md"),
		[]byte("---\ndescription: 改写后的 A\nagents: [c]\n---\n正文\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(agentsDir, "b", "agent.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(agentsDir, "c")); err != nil {
		t.Fatal(err)
	}

	after := serveAgentsList(t, h)
	if !reflect.DeepEqual(after, before) {
		t.Errorf("list changed after agent.md was edited or removed:\n before: %+v\n after:  %+v", before, after)
	}
	if len(after.Agents) != 4 {
		t.Fatalf("expected groot, a, b and c, got %+v", after.Agents)
	}
	a := after.Agents[1]
	if a.Name != "a" || a.Description != "启动时的 A" || string(a.Agents) != `["b"]` {
		t.Errorf("a = %s / %s / %s, want the startup description and agents [b]", a.Name, a.Description, a.Agents)
	}
}

// agentsListBody 是 GET /web/agents 响应的原始形态：agents 字段保留原始 JSON，
// 以便区分 [] 与 null。
type agentsListBody struct {
	Agents []struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Model       json.RawMessage `json:"model"`
		Skills      json.RawMessage `json:"skills"`
		Agents      json.RawMessage `json:"agents"`
	} `json:"agents"`
}

func serveAgentsList(t *testing.T, h *AgentsHandler) agentsListBody {
	t.Helper()
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	h.Serve(context.Background(), rc)
	if got := rc.Response.StatusCode(); got != 200 {
		t.Fatalf("expected 200, got %d body=%s", got, rc.Response.Body())
	}
	var body agentsListBody
	if err := json.Unmarshal(rc.Response.Body(), &body); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, rc.Response.Body())
	}
	return body
}

// TestAgents_ListsGrootFirstWithDelegates 验证 /agents：groot 在首位、其余按名称升序；
// groot 未写 description 时返回固定文案，写了则原样返回；每项的 agents 是解析后的可委派名单。
func TestAgents_ListsGrootFirstWithDelegates(t *testing.T) {
	reg := newTestRegistryFromFiles(t, 1, map[string]string{
		"coder":  "---\ndescription: 写代码\nagents: [tester]\n---\n",
		"tester": "---\ndescription: 跑测试\nagents: []\n---\n",
	})
	body := serveAgentsList(t, NewAgentsHandler(reg, logger.NewNop()))

	if len(body.Agents) != 3 {
		t.Fatalf("expected 3 agents, got %+v", body.Agents)
	}
	want := []struct{ name, description, agents string }{
		{agent.MainAgentName, "默认 Agent", `["coder","tester"]`},
		{"coder", "写代码", `["tester"]`},
		{"tester", "跑测试", `[]`},
	}
	for i, w := range want {
		got := body.Agents[i]
		if got.Name != w.name || got.Description != w.description || string(got.Agents) != w.agents {
			t.Errorf("Agents[%d] = {%s %s %s}, want {%s %s %s}", i,
				got.Name, got.Description, got.Agents, w.name, w.description, w.agents)
		}
	}

	// groot 写了 description 时原样返回
	reg2 := newTestRegistryFromFiles(t, 1, map[string]string{
		agent.MainAgentName: "---\ndescription: 总管\n---\n",
	})
	body2 := serveAgentsList(t, NewAgentsHandler(reg2, logger.NewNop()))
	if len(body2.Agents) != 1 || body2.Agents[0].Description != "总管" {
		t.Errorf("groot 的 description 应取自 agent.md，实际 %+v", body2.Agents)
	}
}

// TestAgents_EmptyDelegatesIsEmptyArray 验证没有可委派对象时 agents 序列化为 [] 而不是 null。
func TestAgents_EmptyDelegatesIsEmptyArray(t *testing.T) {
	body := serveAgentsList(t, NewAgentsHandler(newTestRegistry(t, 1, nil), logger.NewNop()))
	if len(body.Agents) != 1 {
		t.Fatalf("expected only groot, got %+v", body.Agents)
	}
	if got := string(body.Agents[0].Agents); got != "[]" {
		t.Errorf("agents = %s, want []", got)
	}
}

// TestAgentsDefinition_ReadsAgentMd 验证定义接口对 groot 与其他 Agent 一样读取
// 各自目录下的 agent.md，file 恒为 agent.md。
func TestAgentsDefinition_ReadsAgentMd(t *testing.T) {
	files := map[string]string{
		agent.MainAgentName: "---\ndescription: 总管\n---\n\n默认 Agent 的指令\n",
		"db-agent":          testAgentMD("数据库专家"),
	}
	h := NewAgentsHandler(newTestRegistryFromFiles(t, 1, files), logger.NewNop())

	for name, want := range files {
		rc := defRequest(h, name)
		if got := rc.Response.StatusCode(); got != 200 {
			t.Fatalf("%s: expected 200, got %d body=%s", name, got, rc.Response.Body())
		}
		var resp types.AgentDefinitionResponse
		if err := json.Unmarshal(rc.Response.Body(), &resp); err != nil {
			t.Fatalf("%s: unmarshal: %v", name, err)
		}
		if resp.Name != name || resp.File != "agent.md" || resp.Content != want {
			t.Errorf("%s: unexpected resp: %+v", name, resp)
		}
	}
}

// TestAgentsDefinition_UnknownReturns404 验证未注册的名称（含路径穿越写法）一律 404，
// 注册表缺失时同样 404。
func TestAgentsDefinition_UnknownReturns404(t *testing.T) {
	h := NewAgentsHandler(newTestRegistry(t, 1, nil), logger.NewNop())
	for _, name := range []string{"nonexistent", "../../etc", "../groot"} {
		rc := defRequest(h, name)
		assertEnvelopeError(t, rc, 404, errbody.TypeInvalidRequest, errbody.CodeInvalidRequest)
	}

	rc := defRequest(NewAgentsHandler(nil, logger.NewNop()), "any-agent")
	assertEnvelopeError(t, rc, 404, errbody.TypeInvalidRequest, errbody.CodeInvalidRequest)
}

// TestAgents_ReturnsConfiguredModel 验证 /agents 返回的每个 AgentInfo 携带该 Agent
// 自己定义的 model 字段；未配置 model 的 Agent 返回空字符串，字段始终存在（零值不省略）。
func TestAgents_ReturnsConfiguredModel(t *testing.T) {
	reg := newTestRegistryFromFiles(t, 1, map[string]string{
		"groot":       "---\ndescription: 主 Agent\n---\n",
		"interpreter": "---\ndescription: 翻译\nmodel: translator-model\n---\n",
	})
	body := serveAgentsList(t, NewAgentsHandler(reg, logger.NewNop()))

	got := make(map[string]json.RawMessage, len(body.Agents))
	for _, a := range body.Agents {
		got[a.Name] = a.Model
	}
	// 比较原始 JSON，而非反序列化后的 string：未配置的 Agent 也必须保留 model 键，
	// 防止以后误加 omitempty 时此测试仍然通过。
	if v := string(got["groot"]); v != `""` {
		t.Errorf("groot model = %s, want explicit empty JSON string", v)
	}
	if v := string(got["interpreter"]); v != `"translator-model"` {
		t.Errorf("interpreter model = %s, want %q", v, "translator-model")
	}
}

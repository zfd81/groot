package webfiles

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestScaffold_SkillAndMcpDefaultToGroot 验证 agent 参数为空时 skill / mcp 归默认 Agent：
// agents/groot/skills/<名>/SKILL.md 与 agents/groot/mcp/<名>.json。
func TestScaffold_SkillAndMcpDefaultToGroot(t *testing.T) {
	svc, home := newServiceForTest(t)

	rel, err := svc.Scaffold("skill", "code-review", "")
	if err != nil {
		t.Fatalf("Scaffold(skill): %v", err)
	}
	if rel != "agents/groot/skills/code-review/SKILL.md" {
		t.Errorf("skill rel = %q", rel)
	}
	data, err := os.ReadFile(filepath.Join(home, "agents/groot/skills/code-review/SKILL.md"))
	if err != nil {
		t.Fatalf("模板文件未生成: %v", err)
	}
	if !strings.Contains(string(data), `name: "code-review"`) {
		t.Errorf("frontmatter 缺名称: %s", data)
	}

	rel, err = svc.Scaffold("mcp", "my-proxy", "")
	if err != nil {
		t.Fatalf("Scaffold(mcp): %v", err)
	}
	if rel != "agents/groot/mcp/my-proxy.json" {
		t.Errorf("mcp rel = %q", rel)
	}
	data, _ = os.ReadFile(filepath.Join(home, "agents/groot/mcp/my-proxy.json"))
	for _, want := range []string{`"name": "my-proxy"`, `"type": "stdio"`, `"isActive": false`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("模板缺少 %s: %s", want, data)
		}
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("模板不是合法 JSON: %v", err)
	}
	if doc["name"] != "my-proxy" {
		t.Errorf("JSON name 字段 = %v", doc["name"])
	}

	// home 根下不产生资源目录
	for _, p := range []string{"skills", "mcp"} {
		if _, err := os.Lstat(filepath.Join(home, p)); !os.IsNotExist(err) {
			t.Errorf("home 根下不应出现 %s, err=%v", p, err)
		}
	}
}

// TestScaffold_AgentUnderAgentsDir 验证生成 agents/<名>/{agent.md, mcp/, skills/}。
func TestScaffold_AgentUnderAgentsDir(t *testing.T) {
	svc, home := newServiceForTest(t)
	rel, err := svc.Scaffold("agent", "helper", "")
	if err != nil {
		t.Fatalf("Scaffold: %v", err)
	}
	if rel != "agents/helper/agent.md" {
		t.Errorf("rel = %q", rel)
	}
	for _, p := range []string{"agents/helper/mcp", "agents/helper/skills"} {
		if info, err := os.Stat(filepath.Join(home, p)); err != nil || !info.IsDir() {
			t.Errorf("%s 应是目录: %v", p, err)
		}
	}
	data, err := os.ReadFile(filepath.Join(home, "agents/helper/agent.md"))
	if err != nil {
		t.Fatalf("agent.md 未生成: %v", err)
	}
	if !strings.HasPrefix(string(data), "---\ndescription: \"\"\n---\n") {
		t.Errorf("agent.md 应以 description 为空的 frontmatter 开头: %q", data)
	}
}

// TestScaffold_AgentDefinitionHasNoTemplateComment 验证模板正文不写入说明性注释。
// agent.md 的正文是 Agent 的系统提示词，模板里的引导文字会成为模型输入。
func TestScaffold_AgentDefinitionHasNoTemplateComment(t *testing.T) {
	svc, home := newServiceForTest(t)
	if _, err := svc.Scaffold("agent", "helper", ""); err != nil {
		t.Fatalf("Scaffold: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(home, "agents/helper/agent.md"))
	if err != nil {
		t.Fatalf("agent.md 未生成: %v", err)
	}
	if got, want := string(data), "---\ndescription: \"\"\n---\n"; got != want {
		t.Errorf("agent.md = %q, want %q", got, want)
	}
}

// TestScaffold_AgentNameGrootCaseVariantInvalid 验证不能新建名为 groot（含大小写变体）的 Agent。
func TestScaffold_AgentNameGrootCaseVariantInvalid(t *testing.T) {
	// 默认 Agent 目录缺失的 home：拒绝必须来自名称规则，而不是"目录已存在"。
	home := t.TempDir()
	svc, err := NewService(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"groot", "Groot", "GROOT"} {
		if _, err := svc.Scaffold("agent", name, ""); !errors.Is(err, ErrInvalid) {
			t.Errorf("Scaffold(agent, %q) 应 ErrInvalid, got %v", name, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(home, "agents")); !os.IsNotExist(err) {
		t.Errorf("被拒绝的创建不应留下 agents/, err=%v", err)
	}
	// skill / mcp 的名称不受此限制
	svc2, _ := newServiceForTest(t)
	if _, err := svc2.Scaffold("skill", "groot", ""); err != nil {
		t.Errorf("名为 groot 的 skill 应可创建, got %v", err)
	}
}

// TestScaffold_AgentNameTooLongInvalid 验证 Agent 名称 31 字符上限；
// skill / mcp 仍是 64 字符上限。
func TestScaffold_AgentNameTooLongInvalid(t *testing.T) {
	svc, home := newServiceForTest(t)
	if _, err := svc.Scaffold("agent", strings.Repeat("a", 31), ""); err != nil {
		t.Errorf("31 字符的 agent 名称应成功: %v", err)
	}
	tooLong := strings.Repeat("b", 32)
	if _, err := svc.Scaffold("agent", tooLong, ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("32 字符的 agent 名称应 ErrInvalid, got %v", err)
	}
	if _, err := os.Lstat(filepath.Join(home, "agents", tooLong)); !os.IsNotExist(err) {
		t.Errorf("被拒绝的创建不应留下目录, err=%v", err)
	}
	if _, err := svc.Scaffold("skill", tooLong, ""); err != nil {
		t.Errorf("32 字符的 skill 名称应成功: %v", err)
	}
}

// TestScaffold_Invalid 验证重名、非法名称、未知类型。
func TestScaffold_Invalid(t *testing.T) {
	svc, _ := newServiceForTest(t)
	if _, err := svc.Scaffold("skill", "my-skill", ""); !errors.Is(err, ErrExists) {
		t.Errorf("重名 skill 应 ErrExists, got %v", err)
	}
	for _, bad := range []string{"", "a/b", "..", "a b", ".hidden"} {
		if _, err := svc.Scaffold("skill", bad, ""); !errors.Is(err, ErrInvalid) {
			t.Errorf("Scaffold(skill, %q) 应 ErrInvalid, got %v", bad, err)
		}
	}
	if _, err := svc.Scaffold("widget", "x", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("未知类型应 ErrInvalid, got %v", err)
	}
	if _, err := svc.Scaffold("widget", "x", "ghost"); !errors.Is(err, ErrInvalid) {
		t.Errorf("未知类型（带 agent）应 ErrInvalid, got %v", err)
	}
}

// TestScaffold_ExistsMcpAgent 验证 mcp / agent 的重名返回 ErrExists。
func TestScaffold_ExistsMcpAgent(t *testing.T) {
	svc, _ := newServiceForTest(t)
	for _, kind := range []string{"mcp", "agent"} {
		if _, err := svc.Scaffold(kind, "dup", ""); err != nil {
			t.Fatalf("首次 Scaffold(%s): %v", kind, err)
		}
		if _, err := svc.Scaffold(kind, "dup", ""); !errors.Is(err, ErrExists) {
			t.Errorf("重名 %s 应 ErrExists, got %v", kind, err)
		}
	}
}

// TestScaffold_NameLimits 验证名称规则：ASCII 字母开头、长度上限 64；
// 数字/下划线/连字符开头与非 ASCII 字母一律拒绝。
func TestScaffold_NameLimits(t *testing.T) {
	svc, _ := newServiceForTest(t)
	for _, bad := range []string{"中文技能", "1skill", "9", "_lead", "-lead"} {
		if _, err := svc.Scaffold("skill", bad, ""); !errors.Is(err, ErrInvalid) {
			t.Errorf("Scaffold(skill, %q) 应 ErrInvalid, got %v", bad, err)
		}
	}
	for _, good := range []string{"a", "A1", "my_skill-2"} {
		if _, err := svc.Scaffold("skill", good, ""); err != nil {
			t.Errorf("Scaffold(skill, %q) 应成功, got %v", good, err)
		}
	}
	if _, err := svc.Scaffold("skill", strings.Repeat("a", 64), ""); err != nil {
		t.Errorf("64 字符名称应成功: %v", err)
	}
	if _, err := svc.Scaffold("skill", strings.Repeat("a", 65), ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("65 字符名称应 ErrInvalid, got %v", err)
	}
}

// TestScaffold_SkillForNamedAgent 验证指定 agent 时 skill / mcp 落到 agents/<agent>/ 下，
// 且与默认 Agent 下的同名资源互不冲突。
func TestScaffold_SkillForNamedAgent(t *testing.T) {
	svc, home := newServiceForTest(t)
	if _, err := svc.Scaffold("agent", "helper", ""); err != nil {
		t.Fatalf("Scaffold(agent): %v", err)
	}

	rel, err := svc.Scaffold("skill", "review", "helper")
	if err != nil {
		t.Fatalf("Scaffold(skill, helper): %v", err)
	}
	if rel != "agents/helper/skills/review/SKILL.md" {
		t.Errorf("skill rel = %q", rel)
	}
	data, err := os.ReadFile(filepath.Join(home, "agents/helper/skills/review/SKILL.md"))
	if err != nil {
		t.Fatalf("skill 模板未生成: %v", err)
	}
	if !strings.Contains(string(data), `name: "review"`) {
		t.Errorf("frontmatter 缺名称: %s", data)
	}

	rel, err = svc.Scaffold("mcp", "proxy", "helper")
	if err != nil {
		t.Fatalf("Scaffold(mcp, helper): %v", err)
	}
	if rel != "agents/helper/mcp/proxy.json" {
		t.Errorf("mcp rel = %q", rel)
	}
	data, _ = os.ReadFile(filepath.Join(home, "agents/helper/mcp/proxy.json"))
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil || doc["name"] != "proxy" {
		t.Errorf("mcp 模板不合法: %v %s", err, data)
	}

	// 同一 Agent 内重名 → ErrExists
	if _, err := svc.Scaffold("skill", "review", "helper"); !errors.Is(err, ErrExists) {
		t.Errorf("同一 Agent 内重名应 ErrExists, got %v", err)
	}
	// 默认 Agent 下的同名 skill 不受影响；显式写 groot 与省略等价
	if _, err := svc.Scaffold("skill", "review", ""); err != nil {
		t.Errorf("默认 Agent 下同名 skill 应可创建, got %v", err)
	}
	if _, err := svc.Scaffold("skill", "review", "groot"); !errors.Is(err, ErrExists) {
		t.Errorf("agent=groot 应与省略等价（重名 ErrExists）, got %v", err)
	}
	// 默认 Agent 的 mcp/ 不应出现其他 Agent 的资源
	if _, err := os.Stat(filepath.Join(home, "agents/groot/mcp/proxy.json")); !os.IsNotExist(err) {
		t.Errorf("helper 的 mcp 不应落到默认 Agent 目录, err=%v", err)
	}
}

// TestScaffold_UnknownAgentNotFound 验证 agent 参数的错误路径：
// Agent 目录不存在 / 不是目录 → ErrNotFound；kind=agent 携带 agent、agent 名非法 → ErrInvalid。
func TestScaffold_UnknownAgentNotFound(t *testing.T) {
	svc, home := newServiceForTest(t)

	if _, err := svc.Scaffold("skill", "x", "ghost"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Agent 不存在应 ErrNotFound, got %v", err)
	}
	if _, err := svc.Scaffold("mcp", "x", "ghost"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Agent 不存在应 ErrNotFound(mcp), got %v", err)
	}
	if _, err := os.Lstat(filepath.Join(home, "agents/ghost")); !os.IsNotExist(err) {
		t.Errorf("不存在的 Agent 目录不应被创建, err=%v", err)
	}

	if err := os.WriteFile(filepath.Join(home, "agents/plain"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Scaffold("skill", "x", "plain"); !errors.Is(err, ErrNotFound) {
		t.Errorf("agents/<agent> 是文件时应 ErrNotFound, got %v", err)
	}

	// 默认 Agent 目录缺失时，省略 agent 同样是 ErrNotFound，且不补建目录
	bare := t.TempDir()
	bareSvc, err := NewService(bare)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"skill", "mcp"} {
		if _, err := bareSvc.Scaffold(kind, "x", ""); !errors.Is(err, ErrNotFound) {
			t.Errorf("默认 Agent 目录缺失时 Scaffold(%s) 应 ErrNotFound, got %v", kind, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(bare, "agents")); !os.IsNotExist(err) {
		t.Errorf("不应补建 agents/, err=%v", err)
	}

	if _, err := svc.Scaffold("agent", "helper", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Scaffold("agent", "nested", "helper"); !errors.Is(err, ErrInvalid) {
		t.Errorf("kind=agent 携带 agent 应 ErrInvalid, got %v", err)
	}
	if _, err := os.Lstat(filepath.Join(home, "agents/nested")); !os.IsNotExist(err) {
		t.Errorf("被拒绝的创建不应留下目录, err=%v", err)
	}
	for _, bad := range []string{"../x", "a/b", ".hidden", "-lead", "with space"} {
		if _, err := svc.Scaffold("skill", "x", bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("agent=%q 应 ErrInvalid, got %v", bad, err)
		}
	}
	// 错误路径不应留下任何产物
	if _, err := os.Stat(filepath.Join(home, "agents/helper/skills/x")); !os.IsNotExist(err) {
		t.Errorf("错误路径不应创建资源, err=%v", err)
	}
}

// TestScaffold_Plugin 验证新建 Plugin 生成三个模板文件、重名、非法名与携带 agent。
func TestScaffold_Plugin(t *testing.T) {
	svc, home := newServiceForTest(t) // fixture 已有 plugins/
	rel, err := svc.Scaffold("plugin", "word-count", "")
	if err != nil {
		t.Fatalf("Scaffold plugin: %v", err)
	}
	if rel != "plugins/word-count/app/main.py" {
		t.Fatalf("path = %q", rel)
	}
	for _, f := range []string{"app/__init__.py", "app/main.py", "requirements.txt"} {
		if _, err := os.Stat(filepath.Join(home, "plugins/word-count", filepath.FromSlash(f))); err != nil {
			t.Errorf("%s 未生成: %v", f, err)
		}
	}
	if _, err := svc.Scaffold("plugin", "word-count", ""); !errors.Is(err, ErrExists) {
		t.Errorf("重名应 ErrExists, got %v", err)
	}
	if _, err := svc.Scaffold("plugin", "Bad", ""); err == nil {
		t.Error("非法名应报错")
	} else {
		var ie *ImportError
		if !errors.As(err, &ie) || ie.Status != 400 {
			t.Errorf("非法名应 ImportError/400, got %v", err)
		}
	}
	if _, err := svc.Scaffold("plugin", "x", "groot"); !errors.Is(err, ErrInvalid) {
		t.Errorf("plugin 携带 agent 应 ErrInvalid, got %v", err)
	}
}

// TestScaffold_PluginRequiresInit 验证 plugins/ 目录不存在时提示先初始化。
func TestScaffold_PluginRequiresInit(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, "agents/groot"), 0o755)
	svc, _ := NewService(home)
	if _, err := svc.Scaffold("plugin", "web-search", ""); !errors.Is(err, ErrPluginsNotInitialized) {
		t.Errorf("got %v", err)
	}
}

// TestScaffold_AgentParamGrootCaseVariant 验证 agent 参数写成 groot 的大小写变体时
// 资源归默认 Agent，返回路径使用规范名 agents/groot/。
func TestScaffold_AgentParamGrootCaseVariant(t *testing.T) {
	svc, home := newServiceForTest(t)
	rel, err := svc.Scaffold("mcp", "px", "GROOT")
	if err != nil {
		t.Fatalf("Scaffold(mcp, GROOT): %v", err)
	}
	if rel != "agents/groot/mcp/px.json" {
		t.Errorf("rel = %q, want agents/groot/mcp/px.json", rel)
	}
	if _, err := os.Stat(filepath.Join(home, "agents/groot/mcp/px.json")); err != nil {
		t.Errorf("资源应落在默认 Agent 目录: %v", err)
	}
}

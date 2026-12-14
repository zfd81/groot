package agent

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/db"
	"github.com/zfd81/groot/internal/llm"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/repo"
	"github.com/zfd81/groot/internal/repo/modeldb"
)

// writeAgentDef 在 agentsDir/name/ 下写 agent.md（目录不存在时创建）。
func writeAgentDef(t *testing.T, agentsDir, name, content string) {
	t.Helper()
	mustMkdir(t, filepath.Join(agentsDir, name))
	mustWrite(t, filepath.Join(agentsDir, name, "agent.md"), content)
}

// agentDefWith 生成只含 description 与可选 agents 行的 agent.md。
func agentDefWith(description, agentsLine string) string {
	s := "---\ndescription: " + description + "\n"
	if agentsLine != "" {
		s += agentsLine + "\n"
	}
	return s + "---\n" + description + " 的提示词\n"
}

// buildRegistryAt 在 agentsDir 上构建注册表，返回注册表与日志观测器。
func buildRegistryAt(t *testing.T, agentsDir string, maxConc int) (*AgentRegistry, *observer.ObservedLogs) {
	t.Helper()
	log, logs := logger.NewObserved()
	reg := BuildAgentRegistry(context.Background(), agentsDir, config.DelegationConfig{MaxConcurrency: maxConc}, nil, log)
	t.Cleanup(func() { reg.Close() })
	return reg, logs
}

func errorLogs(logs *observer.ObservedLogs) *observer.ObservedLogs {
	return logs.FilterLevelExact(zapcore.ErrorLevel)
}

func delegateNames(ds []DelegateInfo) []string {
	names := make([]string, 0, len(ds))
	for _, d := range ds {
		names = append(names, d.Name)
	}
	return names
}

// slotAvailable 报告此刻能否取得一个名额；取得后立即归还。
func slotAvailable(t *testing.T, reg *AgentRegistry) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	s, err := reg.Acquire(ctx)
	if err != nil {
		return false
	}
	s.Release()
	return true
}

func mustAcquire(t *testing.T, reg *AgentRegistry) *Slot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s, err := reg.Acquire(ctx)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	return s
}

func TestBuildAgentRegistry_CreatesGrootWhenMissing(t *testing.T) {
	agentsDir := filepath.Join(t.TempDir(), "agents")
	reg, _ := buildRegistryAt(t, agentsDir, 0)

	st, err := os.Stat(filepath.Join(agentsDir, "groot", "agent.md"))
	if err != nil || st.IsDir() {
		t.Fatalf("agents/groot/agent.md 应被创建为文件: %v", err)
	}
	if st.Size() != 0 {
		t.Errorf("补建的 agent.md 应为空, size=%d", st.Size())
	}
	for _, sub := range []string{"mcp", "skills"} {
		if st, err := os.Stat(filepath.Join(agentsDir, "groot", sub)); err != nil || !st.IsDir() {
			t.Errorf("agents/groot/%s 应被创建为目录: %v", sub, err)
		}
	}
	main := reg.Main()
	if main == nil {
		t.Fatal("Main() 不应为 nil")
	}
	if main.Name != "groot" || main.Dir != filepath.Join(agentsDir, "groot") || main.MCPManager == nil {
		t.Errorf("groot 条目不符: name=%q dir=%q mcp=%v", main.Name, main.Dir, main.MCPManager)
	}
}

func TestBuildAgentRegistry_KeepsExistingGrootDefinition(t *testing.T) {
	agentsDir := t.TempDir()
	writeAgentDef(t, agentsDir, "groot", "你是 Groot\n")
	reg, _ := buildRegistryAt(t, agentsDir, 0)

	if def := reg.Main().Definition(); def.Instruction != "你是 Groot\n" {
		t.Errorf("已有的 groot 定义不应被覆盖: def=%+v", def)
	}
}

func TestBuildAgentRegistry_GrootResourceFailureLoadsEmpty(t *testing.T) {
	agentsDir := t.TempDir()
	writeAgentDef(t, agentsDir, "groot", "你是 Groot\n")
	// skills 是普通文件：skill 资源无法构建
	mustWrite(t, filepath.Join(agentsDir, "groot", "skills"), "not a dir")
	reg, logs := buildRegistryAt(t, agentsDir, 0)

	main := reg.Main()
	if main == nil {
		t.Fatal("groot 资源构建失败时仍应加载")
	}
	if main.MCPManager == nil {
		t.Error("MCPManager 应为非 nil 的空管理器")
	} else if n := len(main.MCPManager.GetTools()); n != 0 {
		t.Errorf("应以空工具集加载, got %d", n)
	}
	if main.SkillMW != nil {
		t.Error("SkillMW 应为 nil")
	}
	if errorLogs(logs).Len() == 0 {
		t.Error("应记 ERROR 日志")
	}
	if def := main.Definition(); def.Instruction != "你是 Groot\n" {
		t.Errorf("定义仍应加载: def=%+v", def)
	}
}

func TestBuildAgentRegistry_GrootBrokenFrontmatterLogsError(t *testing.T) {
	agentsDir := t.TempDir()
	const raw = "---\nmodel: gpt-x\n没有闭合\n"
	writeAgentDef(t, agentsDir, "groot", raw)
	reg, logs := buildRegistryAt(t, agentsDir, 0)

	if def := reg.Main().Definition(); def.Instruction != raw || def.Model != "" {
		t.Errorf("应把整个文件作为正文: def=%+v", def)
	}
	reg.Get("")
	reg.Delegates("groot", nil)
	if n := errorLogs(logs).Len(); n != 1 {
		t.Errorf("坏 frontmatter 应在启动时记一次 ERROR, got %d", n)
	}
}

// groot 的 agent.md 读不出来（这里是一个目录）时以空定义加载并记 ERROR，条目仍然存在。
func TestBuildAgentRegistry_GrootUnreadableDefinitionLoadsEmpty(t *testing.T) {
	agentsDir := t.TempDir()
	mustMkdir(t, filepath.Join(agentsDir, "groot", "agent.md"))
	reg, logs := buildRegistryAt(t, agentsDir, 0)

	_, def, ok := reg.Get("")
	if !ok || !reflect.DeepEqual(def, AgentDefinition{}) {
		t.Errorf("应以空定义加载: ok=%v def=%+v", ok, def)
	}
	if n := errorLogs(logs).Len(); n != 1 {
		t.Errorf("应记一条 ERROR, got %d: %v", n, errorLogs(logs).All())
	}
}

func TestScan_SkipsInvalidDirs(t *testing.T) {
	agentsDir := t.TempDir()
	name31 := strings.Repeat("好", 31)
	name32 := strings.Repeat("好", 32)
	writeAgentDef(t, agentsDir, name31, agentDefWith("ok31", ""))
	writeAgentDef(t, agentsDir, name32, agentDefWith("too long", ""))
	writeAgentDef(t, agentsDir, "nodesc", "---\nmodel: gpt-x\n---\nbody\n")
	writeAgentDef(t, agentsDir, "nofm", "只有正文\n")
	mustMkdir(t, filepath.Join(agentsDir, "nomd"))
	mustWrite(t, filepath.Join(agentsDir, "plainfile"), "不是目录")
	writeAgentDef(t, agentsDir, "good", agentDefWith("good", ""))

	reg, logs := buildRegistryAt(t, agentsDir, 0)

	want := []string{"groot", "good", name31}
	if got := reg.Names(); !reflect.DeepEqual(got, want) {
		t.Errorf("Names() = %v, want %v", got, want)
	}
	// 四个非法目录各记一条 ERROR；普通文件不是候选目录，不记
	if n := errorLogs(logs).Len(); n != 4 {
		t.Errorf("ERROR 日志条数 = %d, want 4: %v", n, errorLogs(logs).All())
	}
}

func TestScan_SkipsAgentWithBrokenResources(t *testing.T) {
	agentsDir := t.TempDir()
	writeAgentDef(t, agentsDir, "broken", agentDefWith("broken", ""))
	mustWrite(t, filepath.Join(agentsDir, "broken", "skills"), "not a dir")
	reg, logs := buildRegistryAt(t, agentsDir, 0)

	if got := reg.Names(); !reflect.DeepEqual(got, []string{"groot"}) {
		t.Errorf("资源构建失败的 Agent 应被跳过, Names() = %v", got)
	}
	if errorLogs(logs).Len() != 1 {
		t.Errorf("应记一条 ERROR, got %d", errorLogs(logs).Len())
	}
}

func TestScan_SkipsGrootCaseVariant(t *testing.T) {
	agentsDir := t.TempDir()
	writeAgentDef(t, agentsDir, "Groot", agentDefWith("冒名", ""))
	if _, err := os.Stat(filepath.Join(agentsDir, "groot")); err == nil {
		t.Skip("文件系统不区分大小写，Groot 与 groot 无法并存")
	}
	reg, logs := buildRegistryAt(t, agentsDir, 0)

	if got := reg.Names(); !reflect.DeepEqual(got, []string{"groot"}) {
		t.Errorf("Names() = %v, want [groot]", got)
	}
	if _, _, ok := reg.Get("Groot"); ok {
		t.Error("Groot 不应被注册")
	}
	if errorLogs(logs).Len() != 1 {
		t.Errorf("应记一条 ERROR, got %d", errorLogs(logs).Len())
	}
}

func TestScan_SymlinkedDirIsRegistered(t *testing.T) {
	root := t.TempDir()
	agentsDir := filepath.Join(root, "agents")
	mustMkdir(t, agentsDir)
	writeAgentDef(t, filepath.Join(root, "shared"), "weather", agentDefWith("查天气", ""))
	if err := os.Symlink(filepath.Join(root, "shared", "weather"), filepath.Join(agentsDir, "linked")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	reg, _ := buildRegistryAt(t, agentsDir, 0)

	entry, def, ok := reg.Get("linked")
	if !ok {
		t.Fatal("指向目录的符号链接应被注册")
	}
	if entry.Name != "linked" || def.Description != "查天气" {
		t.Errorf("条目不符: name=%q def=%+v", entry.Name, def)
	}
}

func TestListAgentDirs_IgnoresDotDirs(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"groot", "bot", ".groot-import-x"} {
		os.MkdirAll(filepath.Join(dir, name), 0o755)
	}
	got := listAgentDirs(dir, logger.NewNop())
	if len(got) != 2 {
		t.Fatalf("listAgentDirs = %v, want groot/bot", got)
	}
}

func TestGet_EmptyAndGrootReturnMain(t *testing.T) {
	agentsDir := t.TempDir()
	writeAgentDef(t, agentsDir, "groot", "---\nmodel: gpt-x\n---\n你是 Groot\n")
	writeAgentDef(t, agentsDir, "a", agentDefWith("A", ""))
	reg, _ := buildRegistryAt(t, agentsDir, 0)

	for _, name := range []string{"", "groot"} {
		entry, def, ok := reg.Get(name)
		if !ok || entry != reg.Main() {
			t.Errorf("Get(%q) 应返回 groot 条目: ok=%v", name, ok)
		}
		if def.Model != "gpt-x" || def.Instruction != "你是 Groot\n" {
			t.Errorf("Get(%q) 定义不符: %+v", name, def)
		}
	}
	entry, def, ok := reg.Get("a")
	if !ok || entry.Name != "a" || def.Description != "A" {
		t.Errorf("Get(a) 不符: ok=%v def=%+v", ok, def)
	}
	for _, name := range []string{"ghost", "GROOT", "A"} {
		if _, _, ok := reg.Get(name); ok {
			t.Errorf("Get(%q) 应返回 ok=false", name)
		}
	}
}

func TestNames_GrootFirstThenSorted(t *testing.T) {
	agentsDir := t.TempDir()
	for _, n := range []string{"zeta", "alpha", "mid"} {
		writeAgentDef(t, agentsDir, n, agentDefWith(n, ""))
	}
	reg, _ := buildRegistryAt(t, agentsDir, 0)

	want := []string{"groot", "alpha", "mid", "zeta"}
	if got := reg.Names(); !reflect.DeepEqual(got, want) {
		t.Errorf("Names() = %v, want %v", got, want)
	}
}

// 启动后改写 agent.md 不影响已加载的定义：Get、可委派范围与委派清单中的 description
// 都取启动时的内容。
func TestDefinition_EditAfterStartupIsNotPickedUp(t *testing.T) {
	agentsDir := t.TempDir()
	writeAgentDef(t, agentsDir, "groot", "---\nmodel: m-old\nagents: [a]\n---\n启动时的 groot 正文\n")
	writeAgentDef(t, agentsDir, "a", "---\ndescription: 启动时的 A\nmodel: m1\nagents: [b]\n---\n启动时的正文\n")
	writeAgentDef(t, agentsDir, "b", agentDefWith("启动时的 B", ""))
	writeAgentDef(t, agentsDir, "c", agentDefWith("启动时的 C", ""))
	reg, logs := buildRegistryAt(t, agentsDir, 0)
	logsAtStartup := logs.Len()

	writeAgentDef(t, agentsDir, "groot", "---\nmodel: m-new\nagents: [c]\n---\n改写后的 groot 正文\n")
	writeAgentDef(t, agentsDir, "a", "---\ndescription: 改写后的 A\nmodel: m2\nagents: [c]\n---\n改写后的正文\n")
	writeAgentDef(t, agentsDir, "b", agentDefWith("改写后的 B", ""))

	_, def, ok := reg.Get("a")
	if !ok {
		t.Fatal("Get(a) 应返回 ok=true")
	}
	if def.Description != "启动时的 A" || def.Model != "m1" || def.Instruction != "启动时的正文\n" ||
		def.Agents == nil || !reflect.DeepEqual(*def.Agents, []string{"b"}) {
		t.Errorf("Get(a) 应返回启动时加载的定义, got %+v", def)
	}
	_, def, ok = reg.Get("")
	if !ok || def.Model != "m-old" || def.Instruction != "启动时的 groot 正文\n" {
		t.Errorf("Get(\"\") 应返回启动时加载的 groot 定义: ok=%v def=%+v", ok, def)
	}
	want := []DelegateInfo{{Name: "b", Description: "启动时的 B"}}
	if got := reg.Delegates("a", nil); !reflect.DeepEqual(got, want) {
		t.Errorf("Delegates(a) = %v, want %v", got, want)
	}
	want = []DelegateInfo{{Name: "a", Description: "启动时的 A"}}
	if got := reg.Delegates("groot", nil); !reflect.DeepEqual(got, want) {
		t.Errorf("Delegates(groot) = %v, want %v", got, want)
	}
	if n := logs.Len() - logsAtStartup; n != 0 {
		t.Errorf("启动后不应再产生日志, got %d 条: %v", n, logs.All()[logsAtStartup:])
	}
}

// 启动后删除 agent.md 或整个目录：该 Agent 仍在名单中、可被委派，定义取启动时的内容。
func TestDefinition_DeletedAfterStartupStaysAvailable(t *testing.T) {
	agentsDir := t.TempDir()
	writeAgentDef(t, agentsDir, "groot", "---\nmodel: gpt-x\n---\n你是 Groot\n")
	writeAgentDef(t, agentsDir, "a", agentDefWith("A", "agents: [b]"))
	writeAgentDef(t, agentsDir, "b", agentDefWith("B", ""))
	reg, logs := buildRegistryAt(t, agentsDir, 0)
	logsAtStartup := logs.Len()

	if err := os.Remove(filepath.Join(agentsDir, "a", "agent.md")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"b", "groot"} {
		if err := os.RemoveAll(filepath.Join(agentsDir, name)); err != nil {
			t.Fatal(err)
		}
	}

	if got := reg.Names(); !reflect.DeepEqual(got, []string{"groot", "a", "b"}) {
		t.Errorf("Names() = %v, want [groot a b]", got)
	}
	for name, wantDescription := range map[string]string{"a": "A", "b": "B"} {
		entry, def, ok := reg.Get(name)
		if !ok || entry.Name != name || def.Description != wantDescription {
			t.Errorf("Get(%q) 应返回启动时加载的定义: ok=%v def=%+v", name, ok, def)
		}
	}
	if _, def, ok := reg.Get(""); !ok || def.Model != "gpt-x" || def.Instruction != "你是 Groot\n" {
		t.Errorf("Get(\"\") 应返回启动时加载的 groot 定义: ok=%v def=%+v", ok, def)
	}
	want := []DelegateInfo{{Name: "a", Description: "A"}, {Name: "b", Description: "B"}}
	if got := reg.Delegates("groot", nil); !reflect.DeepEqual(got, want) {
		t.Errorf("Delegates(groot) = %v, want %v", got, want)
	}
	want = []DelegateInfo{{Name: "b", Description: "B"}}
	if got := reg.Delegates("a", nil); !reflect.DeepEqual(got, want) {
		t.Errorf("Delegates(a) = %v, want %v", got, want)
	}
	want = []DelegateInfo{{Name: "a", Description: "A"}}
	if got := reg.Delegates("b", nil); !reflect.DeepEqual(got, want) {
		t.Errorf("Delegates(b) = %v, want %v", got, want)
	}
	if n := logs.Len() - logsAtStartup; n != 0 {
		t.Errorf("启动后不应再产生日志, got %d 条: %v", n, logs.All()[logsAtStartup:])
	}
}

// 启动后把 agent.md 改成无法解析的内容：定义不变，也不记任何日志。
func TestDefinition_BrokenEditAfterStartupLogsNothing(t *testing.T) {
	agentsDir := t.TempDir()
	writeAgentDef(t, agentsDir, "groot", "---\nmodel: gpt-x\n---\n你是 Groot\n")
	writeAgentDef(t, agentsDir, "a", "---\ndescription: 好\n---\n正文\n")
	reg, logs := buildRegistryAt(t, agentsDir, 0)
	logsAtStartup := logs.Len()

	for _, bad := range []string{"没有 frontmatter\n", "---\nmodel: x\n---\n缺 description\n", "---\nmodel: x\n没有闭合\n"} {
		writeAgentDef(t, agentsDir, "a", bad)
		writeAgentDef(t, agentsDir, "groot", bad)
		for i := 0; i < 3; i++ {
			_, def, ok := reg.Get("a")
			if !ok || def.Description != "好" || def.Instruction != "正文\n" {
				t.Errorf("%q: Get(a) 应返回启动时加载的定义: ok=%v def=%+v", bad, ok, def)
			}
			_, def, ok = reg.Get("groot")
			if !ok || def.Model != "gpt-x" || def.Instruction != "你是 Groot\n" {
				t.Errorf("%q: Get(groot) 应返回启动时加载的定义: ok=%v def=%+v", bad, ok, def)
			}
			if got := delegateNames(reg.Delegates("groot", nil)); !reflect.DeepEqual(got, []string{"a"}) {
				t.Errorf("%q: Delegates(groot) = %v, want [a]", bad, got)
			}
		}
	}
	if n := logs.Len() - logsAtStartup; n != 0 {
		t.Errorf("启动后不应再产生日志, got %d 条: %v", n, logs.All()[logsAtStartup:])
	}
}

func TestDelegates_OmittedMeansAllButSelfAndGroot(t *testing.T) {
	agentsDir := t.TempDir()
	writeAgentDef(t, agentsDir, "a", agentDefWith("A 的用途", ""))
	writeAgentDef(t, agentsDir, "b", agentDefWith("B 的用途", ""))
	writeAgentDef(t, agentsDir, "c", agentDefWith("C 的用途", ""))
	reg, logs := buildRegistryAt(t, agentsDir, 0)

	want := []DelegateInfo{{Name: "b", Description: "B 的用途"}, {Name: "c", Description: "C 的用途"}}
	if got := reg.Delegates("a", []string{"a"}); !reflect.DeepEqual(got, want) {
		t.Errorf("Delegates(a) = %v, want %v", got, want)
	}
	if errorLogs(logs).Len() != 0 {
		t.Errorf("省略 agents 不应产生 ERROR: %v", errorLogs(logs).All())
	}
}

func TestDelegates_ListAndEmptyList(t *testing.T) {
	agentsDir := t.TempDir()
	writeAgentDef(t, agentsDir, "a", agentDefWith("A", "agents: [c, b]"))
	writeAgentDef(t, agentsDir, "b", agentDefWith("B", "agents: []"))
	writeAgentDef(t, agentsDir, "c", agentDefWith("C", ""))
	writeAgentDef(t, agentsDir, "d", agentDefWith("D", ""))
	reg, _ := buildRegistryAt(t, agentsDir, 0)

	want := []DelegateInfo{{Name: "b", Description: "B"}, {Name: "c", Description: "C"}}
	if got := reg.Delegates("a", nil); !reflect.DeepEqual(got, want) {
		t.Errorf("Delegates(a) = %v, want %v", got, want)
	}
	if got := reg.Delegates("b", nil); len(got) != 0 {
		t.Errorf("agents: [] 不应有可委派对象, got %v", got)
	}
	if got := reg.Delegates("ghost", nil); len(got) != 0 {
		t.Errorf("未注册的 Agent 不应有可委派对象, got %v", got)
	}
}

// agents 中的自身、groot 与未注册的名字在启动时各记一次 ERROR，之后取用可委派名单不再记。
func TestDelegates_InvalidItemsLoggedOnceAtStartup(t *testing.T) {
	agentsDir := t.TempDir()
	writeAgentDef(t, agentsDir, "self", agentDefWith("S", "agents: [b, b, self, groot, ghost]"))
	writeAgentDef(t, agentsDir, "b", agentDefWith("B", ""))
	reg, logs := buildRegistryAt(t, agentsDir, 0)

	assertLogged := func(when string) {
		t.Helper()
		for _, item := range []string{"self", "groot", "ghost"} {
			if n := errorLogs(logs).FilterField(zap.String("item", item)).Len(); n != 1 {
				t.Errorf("%s: 非法项 %q 的 ERROR 条数 = %d, want 1", when, item, n)
			}
		}
		if n := errorLogs(logs).Len(); n != 3 {
			t.Errorf("%s: ERROR 日志总数 = %d, want 3（重复项不记）", when, n)
		}
	}
	assertLogged("启动后")

	for i := 0; i < 3; i++ {
		if got := delegateNames(reg.Delegates("self", nil)); !reflect.DeepEqual(got, []string{"b"}) {
			t.Fatalf("Delegates(self) = %v, want [b]", got)
		}
	}
	assertLogged("多次取用后")
}

func TestDelegates_ExcludesChain(t *testing.T) {
	agentsDir := t.TempDir()
	for _, n := range []string{"a", "b", "c", "d"} {
		writeAgentDef(t, agentsDir, n, agentDefWith(strings.ToUpper(n), ""))
	}
	writeAgentDef(t, agentsDir, "e", agentDefWith("E", "agents: [a, b, c, d]"))
	reg, _ := buildRegistryAt(t, agentsDir, 0)

	if got := delegateNames(reg.Delegates("c", []string{"groot", "a", "c"})); !reflect.DeepEqual(got, []string{"b", "d", "e"}) {
		t.Errorf("省略 agents 时应去掉调用链: got %v, want [b d e]", got)
	}
	if got := delegateNames(reg.Delegates("e", []string{"groot", "b", "e"})); !reflect.DeepEqual(got, []string{"a", "c", "d"}) {
		t.Errorf("显式列表时应去掉调用链: got %v, want [a c d]", got)
	}
}

func TestDelegates_GrootOmittedGetsAllOthers(t *testing.T) {
	agentsDir := t.TempDir()
	writeAgentDef(t, agentsDir, "a", agentDefWith("A", ""))
	writeAgentDef(t, agentsDir, "b", agentDefWith("B", ""))
	reg, _ := buildRegistryAt(t, agentsDir, 0)

	want := []DelegateInfo{{Name: "a", Description: "A"}, {Name: "b", Description: "B"}}
	for _, name := range []string{"groot", ""} {
		if got := reg.Delegates(name, []string{"groot"}); !reflect.DeepEqual(got, want) {
			t.Errorf("Delegates(%q) = %v, want %v", name, got, want)
		}
	}
	// 没有任何 Agent 把 groot 作为可委派对象
	for _, d := range reg.Delegates("a", nil) {
		if d.Name == "groot" {
			t.Error("groot 不接受委派")
		}
	}
}

func TestSlot_YieldResumeRefCount(t *testing.T) {
	reg, _ := buildRegistryAt(t, t.TempDir(), 1)
	ctx := context.Background()

	s := mustAcquire(t, reg)
	if slotAvailable(t, reg) {
		t.Fatal("容量 1 且已占用时不应再有名额")
	}

	s.Yield()
	s.Yield()
	other := mustAcquire(t, reg) // 让出后另一方能取得名额

	// 第一次 Resume：还有一个未完成的委派，不阻塞也不占名额
	done := make(chan error, 1)
	go func() { done <- s.Resume(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("第一次 Resume: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("第一次 Resume 不应阻塞")
	}

	// 第二次 Resume：需要重新取得名额，在另一方释放前阻塞
	go func() { done <- s.Resume(ctx) }()
	select {
	case err := <-done:
		t.Fatalf("另一方未释放时第二次 Resume 不应返回: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	other.Release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("第二次 Resume: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("另一方释放后第二次 Resume 应成功")
	}
	if slotAvailable(t, reg) {
		t.Error("第二次 Resume 后应占回名额")
	}

	s.Release()
	s.Release() // 幂等
	if !slotAvailable(t, reg) {
		t.Fatal("Release 后名额应可用")
	}
	// 两次 Release 只归还一个名额：容量仍为 1
	hold := mustAcquire(t, reg)
	defer hold.Release()
	if slotAvailable(t, reg) {
		t.Error("重复 Release 不应使可用名额超过容量")
	}
}

func TestSlot_ResumeCancelledThenReleaseIsNoop(t *testing.T) {
	reg, _ := buildRegistryAt(t, t.TempDir(), 1)

	s := mustAcquire(t, reg)
	s.Yield()
	other := mustAcquire(t, reg)
	defer other.Release()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Resume(ctx); err == nil {
		t.Fatal("ctx 已取消时 Resume 应返回错误")
	}
	s.Release()
	if slotAvailable(t, reg) {
		t.Error("Resume 失败后的 Release 不应归还名额（可用名额超过了容量）")
	}
}

func TestSlot_ReleaseWhileYieldedDoesNotReturnTwice(t *testing.T) {
	reg, _ := buildRegistryAt(t, t.TempDir(), 1)

	s := mustAcquire(t, reg)
	s.Yield()
	s.Release() // 名额已在 Yield 时归还
	if err := s.Resume(context.Background()); err != nil {
		t.Fatalf("Release 之后的 Resume 应为空操作: %v", err)
	}
	hold := mustAcquire(t, reg)
	defer hold.Release()
	if slotAvailable(t, reg) {
		t.Error("可用名额超过了容量")
	}
}

func TestAcquire_CancelledContextReturnsError(t *testing.T) {
	reg, _ := buildRegistryAt(t, t.TempDir(), 1)
	hold := mustAcquire(t, reg)
	defer hold.Release()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if s, err := reg.Acquire(ctx); err == nil {
		s.Release()
		t.Fatal("名额占满且 ctx 已取消时 Acquire 应返回错误")
	}
}

func TestSetMaxConcurrency_ReleaseGoesToOriginalSemaphore(t *testing.T) {
	reg, _ := buildRegistryAt(t, t.TempDir(), 1)
	if got := reg.MaxConcurrency(); got != 1 {
		t.Fatalf("MaxConcurrency() = %d, want 1", got)
	}

	old := mustAcquire(t, reg) // 挂在旧信号量上
	reg.SetMaxConcurrency(2)
	if got := reg.MaxConcurrency(); got != 2 {
		t.Fatalf("MaxConcurrency() = %d, want 2", got)
	}
	n1 := mustAcquire(t, reg)
	n2 := mustAcquire(t, reg)
	defer n1.Release()
	defer n2.Release()

	old.Release()
	if slotAvailable(t, reg) {
		t.Error("旧名额被归还到了新信号量上，并发上限失效")
	}

	reg.SetMaxConcurrency(0) // 非正数不改动
	if got := reg.MaxConcurrency(); got != 2 {
		t.Errorf("非正数不应改动上限, got %d", got)
	}
}

func TestBuildAgentRegistry_NonPositiveConcurrencyDefaultsToFive(t *testing.T) {
	reg, _ := buildRegistryAt(t, t.TempDir(), 0)
	slots := make([]*Slot, 0, 5)
	for i := 0; i < 5; i++ {
		slots = append(slots, mustAcquire(t, reg))
	}
	if slotAvailable(t, reg) {
		t.Error("默认容量应为 5，第 6 个名额不应可用")
	}
	for _, s := range slots {
		s.Release()
	}
}

func TestResolveModel_EmptyNameUsesDefaultChatModel(t *testing.T) {
	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { sqlxDB.Close() })
	models := llm.NewModelService(modeldb.New(sqlxDB, dialect))
	ctx := context.Background()
	for _, name := range []string{"first", "second"} {
		if err := models.Create(ctx, &repo.Model{
			Name: name, BaseURL: "https://example.invalid/v1", APIKey: "sk-test-1234abcd",
			Model: "gpt-4o", Temperature: 0.7, TopP: 1.0, Enabled: true,
		}); err != nil {
			t.Fatalf("Create %s: %v", name, err)
		}
	}
	reg := BuildAgentRegistry(ctx, t.TempDir(), config.DelegationConfig{}, models, logger.NewNop())
	t.Cleanup(func() { reg.Close() })

	m, name, err := reg.ResolveModel(ctx, "", time.Second)
	if err != nil || m == nil || name != "first" {
		t.Errorf("空名称应解析为默认对话模型 first: model=%v name=%q err=%v", m, name, err)
	}
	m, name, err = reg.ResolveModel(ctx, "second", time.Second)
	if err != nil || m == nil || name != "second" {
		t.Errorf("按名称解析: model=%v name=%q err=%v", m, name, err)
	}
	if _, _, err := reg.ResolveModel(ctx, "ghost", time.Second); err == nil {
		t.Error("未知模型名应返回错误")
	}
}

func TestSetModelResolverForTest_ReplacesResolver(t *testing.T) {
	reg, _ := buildRegistryAt(t, t.TempDir(), 0)
	if _, _, err := reg.ResolveModel(context.Background(), "", 0); err == nil {
		t.Error("没有 ModelService 时应返回错误")
	}

	fake := newScriptedModel(nil)
	var gotName string
	var gotTimeout time.Duration
	reg.SetModelResolverForTest(func(ctx context.Context, name string, stepTimeout time.Duration) (model.BaseChatModel, string, error) {
		gotName, gotTimeout = name, stepTimeout
		return fake, "resolved-" + name, nil
	})
	m, name, err := reg.ResolveModel(context.Background(), "x", 3*time.Second)
	if err != nil || m != model.BaseChatModel(fake) || name != "resolved-x" {
		t.Errorf("应使用注入的解析器: model=%v name=%q err=%v", m, name, err)
	}
	if gotName != "x" || gotTimeout != 3*time.Second {
		t.Errorf("参数应原样传入: name=%q timeout=%v", gotName, gotTimeout)
	}
}

func TestClose_ReleasesEntries(t *testing.T) {
	agentsDir := t.TempDir()
	writeAgentDef(t, agentsDir, "a", agentDefWith("A", ""))
	reg, _ := buildRegistryAt(t, agentsDir, 0)

	if err := reg.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, _, ok := reg.Get("a"); ok {
		t.Error("Close 后不应再返回已关闭资源的条目")
	}
	if err := reg.Close(); err != nil {
		t.Errorf("重复 Close: %v", err)
	}
}

// 大小写变体的拒绝只看名称，不依赖文件系统是否区分大小写。
func TestScan_GrootCaseVariantRejectedByName(t *testing.T) {
	for _, name := range []string{"Groot", "GROOT"} {
		agentsDir := t.TempDir()
		writeAgentDef(t, agentsDir, name, agentDefWith("冒名", ""))
		entry, err := buildAgentEntry(context.Background(), agentsDir, name, logger.NewNop())
		if err == nil {
			entry.MCPManager.Close()
			t.Errorf("%q 应被拒绝", name)
		}
	}
}

// agents 中的空字符串不是任何 Agent 的名字，尤其不能被解析成 groot。
// YAML 空元素（裸的 "-" 或 ~）被 yaml.v3 在解码 []string 时丢弃，不会成为列表项。
func TestDelegates_IgnoresEmptyItem(t *testing.T) {
	cases := []struct {
		label, agentsYAML string
		wantErrors        int
	}{
		{"空字符串", "agents: [b, \"\"]", 1},
		{"YAML 空元素", "agents:\n  - b\n  -", 0},
		{"YAML null", "agents: [b, ~]", 0},
	}
	for _, c := range cases {
		agentsDir := t.TempDir()
		writeAgentDef(t, agentsDir, "groot", "---\ndescription: 默认入口\n---\n你是 Groot\n")
		writeAgentDef(t, agentsDir, "a", agentDefWith("A", c.agentsYAML))
		writeAgentDef(t, agentsDir, "b", agentDefWith("B", ""))
		reg, logs := buildRegistryAt(t, agentsDir, 0)

		want := []DelegateInfo{{Name: "b", Description: "B"}}
		for i := 0; i < 2; i++ {
			if got := reg.Delegates("a", nil); !reflect.DeepEqual(got, want) {
				t.Errorf("%s: Delegates(a) = %v, want %v", c.label, got, want)
			}
		}
		if n := errorLogs(logs).FilterField(zap.String("item", "")).Len(); n != c.wantErrors {
			t.Errorf("%s: 空项的 ERROR 条数 = %d, want %d", c.label, n, c.wantErrors)
		}
		if n := errorLogs(logs).Len(); n != c.wantErrors {
			t.Errorf("%s: ERROR 总数 = %d, want %d", c.label, n, c.wantErrors)
		}
	}
}

// resumeAsync 在后台调用 Resume，结果写入返回的 channel。
func resumeAsync(ctx context.Context, s *Slot) <-chan error {
	done := make(chan error, 1)
	go func() { done <- s.Resume(ctx) }()
	return done
}

// 一次 Resume 正在等名额时，又发生一组 Yield/Resume：整个执行只需要一个名额，
// 两次 Resume 都应在名额空出后返回，且最终只占一个名额。
func TestSlot_OverlappingResumesWaitForOneSlot(t *testing.T) {
	reg, _ := buildRegistryAt(t, t.TempDir(), 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	s := mustAcquire(t, reg)
	s.Yield()
	other := mustAcquire(t, reg)

	first := resumeAsync(ctx, s)
	time.Sleep(50 * time.Millisecond) // 让第一次 Resume 进入等待
	s.Yield()
	second := resumeAsync(ctx, s)
	time.Sleep(50 * time.Millisecond)

	other.Release()
	for name, done := range map[string]<-chan error{"第一次": first, "第二次": second} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("%s Resume: %v", name, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s Resume 没有返回：两次 Resume 各自在等一个名额", name)
		}
	}
	if slotAvailable(t, reg) {
		t.Error("两次 Resume 之后应占着一个名额")
	}
	s.Release()
	hold := mustAcquire(t, reg)
	defer hold.Release()
	if slotAvailable(t, reg) {
		t.Error("可用名额超过了容量")
	}
}

// Resume 正在等名额时句柄被 Release：等待立即结束，不再占用名额。
func TestSlot_ReleaseWhileResumeWaiting(t *testing.T) {
	reg, _ := buildRegistryAt(t, t.TempDir(), 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	s := mustAcquire(t, reg)
	s.Yield()
	other := mustAcquire(t, reg)

	done := resumeAsync(ctx, s)
	time.Sleep(50 * time.Millisecond)
	s.Release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Release 后等待中的 Resume 应返回 nil: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Release 后等待中的 Resume 应立即返回")
	}

	other.Release()
	hold := mustAcquire(t, reg)
	defer hold.Release()
	if slotAvailable(t, reg) {
		t.Error("可用名额超过了容量")
	}
}

// 等名额的 Resume 取到名额时又有新的委派未返回：名额立即让出，
// 待最后一个委派返回时再占回。
func TestSlot_YieldDuringWaitingResume(t *testing.T) {
	reg, _ := buildRegistryAt(t, t.TempDir(), 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	s := mustAcquire(t, reg)
	s.Yield()
	other := mustAcquire(t, reg)

	first := resumeAsync(ctx, s)
	time.Sleep(50 * time.Millisecond)
	s.Yield()
	other.Release()
	select {
	case err := <-first:
		if err != nil {
			t.Fatalf("第一次 Resume: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("第一次 Resume 没有返回")
	}
	if !slotAvailable(t, reg) {
		t.Error("仍有未返回的委派时不应占着名额")
	}
	if err := s.Resume(ctx); err != nil {
		t.Fatalf("第二次 Resume: %v", err)
	}
	if slotAvailable(t, reg) {
		t.Error("最后一个委派返回后应占回名额")
	}
	s.Release()
}

// 等名额的 Resume 因 ctx 取消而失败时，跟在它后面等待的 Resume 自己去取名额。
func TestSlot_WaitingResumeTakesOverAfterFirstCancelled(t *testing.T) {
	reg, _ := buildRegistryAt(t, t.TempDir(), 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	s := mustAcquire(t, reg)
	s.Yield()
	other := mustAcquire(t, reg)

	firstCtx, cancelFirst := context.WithCancel(ctx)
	first := resumeAsync(firstCtx, s)
	time.Sleep(50 * time.Millisecond)
	s.Yield()
	second := resumeAsync(ctx, s)
	time.Sleep(50 * time.Millisecond)

	cancelFirst()
	select {
	case err := <-first:
		if err == nil {
			t.Fatal("ctx 取消时第一次 Resume 应返回错误")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("第一次 Resume 没有返回")
	}
	other.Release()
	select {
	case err := <-second:
		if err != nil {
			t.Fatalf("第二次 Resume: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("第二次 Resume 没有返回")
	}
	if slotAvailable(t, reg) {
		t.Error("第二次 Resume 之后应占着一个名额")
	}
	s.Release()
	if !slotAvailable(t, reg) {
		t.Error("Release 后名额应可用")
	}
}

// mustMkdir 测试 helper：创建目录，失败立即 t.Fatal。
func mustMkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0755); err != nil {
		t.Fatal(err)
	}
}

// mustWrite 测试 helper：写文件，失败立即 t.Fatal。
func mustWrite(t *testing.T, p, content string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

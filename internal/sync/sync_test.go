package sync

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/zfd81/groot/internal/repo/resourcelocal"
)

// newTestManager 创建测试用 SyncManager:homeDir 使用 tmpdir,远端使用另一个 tmpdir 的 resourcelocal。
func newTestManager(t *testing.T) (*localSyncManager, string, string) {
	t.Helper()
	homeDir := t.TempDir()
	remoteDir := t.TempDir()
	r := resourcelocal.New(remoteDir)
	mgr := NewSyncManager(homeDir, r).(*localSyncManager)
	return mgr, homeDir, remoteDir
}

func TestSyncManager_Diff_NoFiles(t *testing.T) {
	mgr, _, _ := newTestManager(t)
	result, err := mgr.Diff(nil)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !result.IsEmpty() {
		t.Errorf("expected empty diff, got %+v", result)
	}
}

func TestSyncManager_Push_SingleFile(t *testing.T) {
	mgr, homeDir, remoteDir := newTestManager(t)

	makeFile(t, homeDir, "agents/groot/agent.md", "# GROOT\n")

	if err := mgr.Push([]string{"agents/groot/agent.md"}); err != nil {
		t.Fatalf("Push: %v", err)
	}

	remote := filepath.Join(remoteDir, "agents", "groot", "agent.md")
	data, err := os.ReadFile(remote)
	if err != nil {
		t.Fatalf("remote file not found after push: %v", err)
	}
	if string(data) != "# GROOT\n" {
		t.Errorf("remote content mismatch: %q", data)
	}
}

func TestSyncManager_Push_MirrorDelete(t *testing.T) {
	mgr, homeDir, remoteDir := newTestManager(t)

	// 远端有文件,本地没有 → push 应该删除远端
	os.MkdirAll(filepath.Join(remoteDir, "agents", "groot", "mcp"), 0755)
	os.WriteFile(filepath.Join(remoteDir, "agents", "groot", "mcp", "old.json"), []byte("{}"), 0644)

	if err := mgr.Push([]string{"agents/groot/mcp"}); err != nil {
		t.Fatalf("Push: %v", err)
	}

	_, err := os.Stat(filepath.Join(remoteDir, "agents", "groot", "mcp", "old.json"))
	if !os.IsNotExist(err) {
		t.Error("expected remote file to be deleted after push mirror")
	}
	_ = homeDir
}

func TestSyncManager_Pull_SingleFile(t *testing.T) {
	mgr, homeDir, remoteDir := newTestManager(t)

	makeFile(t, remoteDir, "agents/groot/agent.md", "# GROOT\n")

	if err := mgr.Pull([]string{"agents/groot/agent.md"}); err != nil {
		t.Fatalf("Pull: %v", err)
	}

	local := filepath.Join(homeDir, "agents", "groot", "agent.md")
	data, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("local file not found after pull: %v", err)
	}
	if string(data) != "# GROOT\n" {
		t.Errorf("local content mismatch: %q", data)
	}
}

func TestSyncManager_Pull_PhaseABeforePhaseB(t *testing.T) {
	mgr, homeDir, remoteDir := newTestManager(t)

	// 远端有 new.md,本地有 old.md → pull 应先写 new.md 再删 old.md
	os.MkdirAll(filepath.Join(remoteDir, "agents", "groot", "mcp"), 0755)
	os.WriteFile(filepath.Join(remoteDir, "agents", "groot", "mcp", "new.json"), []byte(`{"new":true}`), 0644)
	os.MkdirAll(filepath.Join(homeDir, "agents", "groot", "mcp"), 0755)
	os.WriteFile(filepath.Join(homeDir, "agents", "groot", "mcp", "old.json"), []byte(`{"old":true}`), 0644)

	if err := mgr.Pull([]string{"agents/groot/mcp"}); err != nil {
		t.Fatalf("Pull: %v", err)
	}

	// new.json 应存在
	if _, err := os.Stat(filepath.Join(homeDir, "agents", "groot", "mcp", "new.json")); err != nil {
		t.Error("expected new.json after pull")
	}
	// old.json 应被删除
	if _, err := os.Stat(filepath.Join(homeDir, "agents", "groot", "mcp", "old.json")); !os.IsNotExist(err) {
		t.Error("expected old.json to be removed after pull mirror")
	}
}

func TestSyncManager_Pull_CleanTmpFiles(t *testing.T) {
	mgr, homeDir, remoteDir := newTestManager(t)

	// 模拟上次 pull 崩溃留下 .tmp 残留
	os.MkdirAll(filepath.Join(homeDir, "agents", "groot", "skills", "weather"), 0755)
	os.WriteFile(filepath.Join(homeDir, "agents", "groot", "skills", "weather", "SKILL.md.tmp"), []byte("stale"), 0644)

	// 远端有 agents/groot/skills/weather/SKILL.md
	os.MkdirAll(filepath.Join(remoteDir, "agents", "groot", "skills", "weather"), 0755)
	os.WriteFile(filepath.Join(remoteDir, "agents", "groot", "skills", "weather", "SKILL.md"), []byte("fresh"), 0644)

	if err := mgr.Pull([]string{"agents/groot/skills"}); err != nil {
		t.Fatalf("Pull: %v", err)
	}

	// .tmp 文件应被清理
	tmpPath := filepath.Join(homeDir, "agents", "groot", "skills", "weather", "SKILL.md.tmp")
	if _, err := os.Stat(tmpPath); !os.IsNotExist(err) {
		t.Error("expected .tmp file to be cleaned before pull")
	}
	_ = remoteDir
}

// TestCleanTmpFiles_DeletesTmpAndSkipsExcludedDirs 验证 .tmp 清理仍然生效,
// 同时插件排除目录(models 等)不被遍历:其中的 .tmp 原样保留。
func TestCleanTmpFiles_DeletesTmpAndSkipsExcludedDirs(t *testing.T) {
	home := t.TempDir()
	makeFile(t, home, "agents/a/x.tmp", "stale")
	makeFile(t, home, "plugins/web_search/app/y.tmp", "stale")
	makeFile(t, home, "plugins/web_search/models/z.tmp", "keep")

	if err := cleanTmpFiles(home, []string{"agents", "plugins"}); err != nil {
		t.Fatalf("cleanTmpFiles: %v", err)
	}

	assertGone(t, home, "agents/a/x.tmp")
	assertGone(t, home, "plugins/web_search/app/y.tmp")
	if _, err := os.Stat(filepath.Join(home, "plugins", "web_search", "models", "z.tmp")); err != nil {
		t.Errorf("models/z.tmp must be kept (excluded dir not traversed): %v", err)
	}
}

func TestNewSyncManager_LocalMode_Disabled(t *testing.T) {
	// r 为 nil 时返回 disabled 实现
	mgr := NewSyncManager("", nil)
	if _, err := mgr.Diff(nil); err == nil {
		t.Error("expected ErrSyncDisabled in local mode")
	}
	if err := mgr.Push(nil); err == nil {
		t.Error("expected ErrSyncDisabled in local mode")
	}
	if err := mgr.Pull(nil); err == nil {
		t.Error("expected ErrSyncDisabled in local mode")
	}
}

// TestSyncManager_Push_IdempotentAfterPush 验证 push 完成后立刻再 diff,
// 内容相同(size+hash 一致)时应当 IsEmpty。
func TestSyncManager_Push_IdempotentAfterPush(t *testing.T) {
	mgr, homeDir, _ := newTestManager(t)

	makeFile(t, homeDir, "agents/groot/agent.md", "# v1\n")

	if err := mgr.Push([]string{"agents/groot/agent.md"}); err != nil {
		t.Fatalf("Push: %v", err)
	}

	// push 完立即 diff,应当 IsEmpty
	d, err := mgr.Diff([]string{"agents/groot/agent.md"})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !d.IsEmpty() {
		t.Errorf("expected IsEmpty after push (content-hash based), got %+v", d)
	}
}

// TestPull_RemovesEmptyParentDirsButKeepsWhitelistRoot 验证 pull 镜像删除本地文件后,
// 变空的中间目录被一并清理(否则工作空间面板会显示空壳目录),
// 清理止于 Agent 的固定目录:默认 Agent 的 skills/ 由运行时按固定名称读取,必须保留;
// 白名单根目录本身同样保留。
func TestPull_RemovesEmptyParentDirsButKeepsWhitelistRoot(t *testing.T) {
	home := t.TempDir()
	r := newDiffTestRepo(t)

	// 本地独有 → pull 时应删除;删完后 weather/ 变空也应清理
	makeFile(t, home, "agents/groot/skills/weather/SKILL.md", "local only")

	m := NewSyncManager(home, r)
	if err := m.Pull(nil); err != nil {
		t.Fatalf("Pull: %v", err)
	}

	if _, err := os.Stat(filepath.Join(home, "agents", "groot", "skills", "weather", "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("file should be deleted, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "agents", "groot", "skills", "weather")); !os.IsNotExist(err) {
		t.Fatalf("empty dir agents/groot/skills/weather should be cleaned, stat err = %v", err)
	}
	// 向上清理止于默认 Agent 的 skills/
	if _, err := os.Stat(filepath.Join(home, "agents", "groot", "skills")); err != nil {
		t.Fatalf("agents/groot/skills must be kept: %v", err)
	}
	// 白名单根目录必须保留
	if _, err := os.Stat(filepath.Join(home, "agents")); err != nil {
		t.Fatalf("whitelist root agents/ must be kept: %v", err)
	}
}

// assertDirKept 断言 home 下的相对路径仍是目录。
func assertDirKept(t *testing.T, home, rel string) {
	t.Helper()
	info, err := os.Stat(filepath.Join(home, filepath.FromSlash(rel)))
	if err != nil {
		t.Errorf("%s must be kept: %v", rel, err)
		return
	}
	if !info.IsDir() {
		t.Errorf("%s must remain a directory", rel)
	}
}

// assertGone 断言 home 下的相对路径已不存在。
func assertGone(t *testing.T, home, rel string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(home, filepath.FromSlash(rel))); !os.IsNotExist(err) {
		t.Errorf("%s should be removed, stat err = %v", rel, err)
	}
}

// TestPull_KeepsAgentDirsWhenLastSkillDeleted 验证 Agent 仍然存在(agent.md 在)时,
// pull 删掉它的最后一个 skill 与最后一个 MCP 配置后,skills/ 与 mcp/ 目录保留:
// 运行时按固定名称读取这两个目录。skill 自己的目录照常清理。
func TestPull_KeepsAgentDirsWhenLastSkillDeleted(t *testing.T) {
	mgr, home, _ := newTestManager(t)

	makeFile(t, home, "agents/db-agent/agent.md", "# db\n")
	if err := mgr.Push([]string{"agents/db-agent/agent.md"}); err != nil {
		t.Fatalf("Push: %v", err)
	}
	// 本地独有 → pull 时镜像删除
	makeFile(t, home, "agents/db-agent/skills/sql/SKILL.md", "local only")
	makeFile(t, home, "agents/db-agent/mcp/pg.json", "{}")

	if err := mgr.Pull(nil); err != nil {
		t.Fatalf("Pull: %v", err)
	}

	assertGone(t, home, "agents/db-agent/skills/sql")
	assertGone(t, home, "agents/db-agent/mcp/pg.json")
	assertDirKept(t, home, "agents/db-agent/skills")
	assertDirKept(t, home, "agents/db-agent/mcp")
	if _, err := os.Stat(filepath.Join(home, "agents", "db-agent", "agent.md")); err != nil {
		t.Errorf("agent.md must be kept: %v", err)
	}
}

// TestPull_RemovesWholeDeletedAgentDir 验证远端整体删除一个非默认 Agent 后,
// pull 把它的目录连同空的 mcp/、skills/ 一并清理。两种删除顺序都要成立:
// agent.md 先于或后于资源文件被删除。
func TestPull_RemovesWholeDeletedAgentDir(t *testing.T) {
	home := t.TempDir()
	r := newDiffTestRepo(t)

	makeFile(t, home, "agents/db-agent/agent.md", "local only")
	makeFile(t, home, "agents/db-agent/mcp/pg.json", "{}")
	makeFile(t, home, "agents/db-agent/skills/sql/SKILL.md", "local only")
	// agent.md 排在 mcp/、skills/ 之前;zz-agent 的 a-first 让资源文件排在 agent.md 之前
	makeFile(t, home, "agents/zz-agent/a-first/x.md", "local only")
	makeFile(t, home, "agents/zz-agent/agent.md", "local only")
	makeFile(t, home, "agents/zz-agent/skills/sql/SKILL.md", "local only")
	if err := os.MkdirAll(filepath.Join(home, "agents", "zz-agent", "mcp"), 0755); err != nil {
		t.Fatal(err)
	}

	m := NewSyncManager(home, r)
	if err := m.Pull(nil); err != nil {
		t.Fatalf("Pull: %v", err)
	}

	assertGone(t, home, "agents/db-agent")
	assertGone(t, home, "agents/zz-agent")
	assertDirKept(t, home, "agents")
}

// TestPull_KeepsGrootDirsWhenEmptied 验证默认 Agent 的目录及其 mcp/、skills/
// 在被 pull 掏空后仍然保留,即使 agent.md 也被删除。
func TestPull_KeepsGrootDirsWhenEmptied(t *testing.T) {
	home := t.TempDir()
	r := newDiffTestRepo(t)

	makeFile(t, home, "agents/groot/agent.md", "local only")
	makeFile(t, home, "agents/groot/mcp/pg.json", "{}")
	makeFile(t, home, "agents/groot/skills/weather/SKILL.md", "local only")

	m := NewSyncManager(home, r)
	if err := m.Pull(nil); err != nil {
		t.Fatalf("Pull: %v", err)
	}

	assertGone(t, home, "agents/groot/agent.md")
	assertGone(t, home, "agents/groot/mcp/pg.json")
	assertGone(t, home, "agents/groot/skills/weather")
	assertDirKept(t, home, "agents/groot")
	assertDirKept(t, home, "agents/groot/mcp")
	assertDirKept(t, home, "agents/groot/skills")
}

// TestPull_KeepsNonEmptyParentDir 验证目录内还有同步范围外的文件时不清理该目录。
//
// 用 Agent 目录下的 agent.md 而非 skill 目录内的文件:ValidateSyncPath 禁止直接指定
// skill 目录内的单个文件(必须整目录操作),所以 agents/db-agent/skills/sql/SKILL.md
// 作为 Pull 参数会直接被校验拦下,测不到清理逻辑。
func TestPull_KeepsNonEmptyParentDir(t *testing.T) {
	home := t.TempDir()
	r := newDiffTestRepo(t)

	makeFile(t, home, "agents/db-agent/agent.md", "local only")
	makeFile(t, home, "agents/db-agent/keep.md", "sibling")

	// 只拉取被删的那个文件,兄弟文件不在同步范围内时目录应保留
	m := NewSyncManager(home, r)
	if err := m.Pull([]string{"agents/db-agent/agent.md"}); err != nil {
		t.Fatalf("Pull: %v", err)
	}

	if _, err := os.Stat(filepath.Join(home, "agents", "db-agent", "agent.md")); !os.IsNotExist(err) {
		t.Fatalf("file should be deleted, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "agents", "db-agent")); err != nil {
		t.Fatalf("dir with remaining sibling must be kept: %v", err)
	}
}

// TestPull_NeverRemovesHomeDir 是最坏情况的防线:镜像删除掏空整个同步范围后,
// 白名单根与 HOME 目录自身绝不能被清理掉(清理逻辑写错会删掉整个 ~/.groot)。
func TestPull_NeverRemovesHomeDir(t *testing.T) {
	home := t.TempDir()
	r := newDiffTestRepo(t)

	// HOME 下只有这一个文件,删除后 agents/ 之下全部变空
	makeFile(t, home, "agents/db-agent/agent.md", "local only")

	m := NewSyncManager(home, r)
	if err := m.Pull(nil); err != nil {
		t.Fatalf("Pull: %v", err)
	}

	if _, err := os.Stat(filepath.Join(home, "agents", "db-agent", "agent.md")); !os.IsNotExist(err) {
		t.Fatalf("file should be deleted, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "agents")); err != nil {
		t.Fatalf("whitelist root agents/ must be kept: %v", err)
	}

	// 从白名单根、HOME 自身起清理都必须是空操作,哪怕目录是空的。
	pruneEmptyDirs(home, filepath.Join(home, "agents"))
	if err := os.Remove(filepath.Join(home, "agents")); err != nil {
		t.Fatalf("whitelist root agents/ must survive pruning: %v", err)
	}
	pruneEmptyDirs(home, home)
	info, err := os.Stat(home)
	if err != nil {
		t.Fatalf("HOME dir must never be removed: %v", err)
	}
	if !info.IsDir() {
		t.Fatal("HOME must remain a directory")
	}
}

// TestPull_RemovesNestedEmptyDirsUpToWhitelistRoot 验证清理是逐级向上进行的,
// 而不是只删一层:agents/db-agent/skills/sql/ 下的文件被镜像删除后,
// sql/、skills/、db-agent/ 三级空目录都应清理,白名单根 agents/ 保留。
//
// 这条路径同时是「清理到 HOME 边界」的场景,所以末尾也断言 HOME 仍存在:
// 逐级向上时 HOME 是靠白名单根判据保住的,与 TestPull_NeverRemovesHomeDir
// 覆盖的「首轮即到 HOME」短路径不是同一条防线。
func TestPull_RemovesNestedEmptyDirsUpToWhitelistRoot(t *testing.T) {
	home := t.TempDir()
	r := newDiffTestRepo(t)

	makeFile(t, home, "agents/db-agent/skills/sql/SKILL.md", "local only")

	// Pull(nil) 走全白名单,绕过显式路径校验
	m := NewSyncManager(home, r)
	if err := m.Pull(nil); err != nil {
		t.Fatalf("Pull: %v", err)
	}

	for _, rel := range []string{
		"agents/db-agent/skills/sql/SKILL.md",
		"agents/db-agent/skills/sql",
		"agents/db-agent/skills",
		"agents/db-agent",
	} {
		p := filepath.Join(home, filepath.FromSlash(rel))
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s should be cleaned, stat err = %v", rel, err)
		}
	}
	// 白名单根目录必须保留
	if _, err := os.Stat(filepath.Join(home, "agents")); err != nil {
		t.Fatalf("whitelist root agents/ must be kept: %v", err)
	}
	// HOME 永不删除
	info, err := os.Stat(home)
	if err != nil {
		t.Fatalf("HOME dir must never be removed: %v", err)
	}
	if !info.IsDir() {
		t.Fatal("HOME must remain a directory")
	}
}

// TestSyncManager_Pull_IdempotentAfterPull 验证 pull 后 diff 也 IsEmpty。
func TestSyncManager_Pull_IdempotentAfterPull(t *testing.T) {
	mgr, homeDir, remoteDir := newTestManager(t)

	// 远端有文件,本地没有
	makeFile(t, remoteDir, "agents/groot/agent.md", "# v1\n")

	if err := mgr.Pull([]string{"agents/groot/agent.md"}); err != nil {
		t.Fatalf("Pull: %v", err)
	}

	// pull 完立即 diff,应当 IsEmpty
	d, err := mgr.Diff([]string{"agents/groot/agent.md"})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !d.IsEmpty() {
		t.Errorf("expected IsEmpty after pull (content-hash based), got %+v", d)
	}
	_ = homeDir
}

// TestResolveSyncPaths_FullSyncSkipsPluginsWhenMissing 验证全量同步时本机没有
// plugins 目录（未运行 groot plugins init）就跳过它，agents 始终包含。
func TestResolveSyncPaths_FullSyncSkipsPluginsWhenMissing(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "agents"), 0755); err != nil {
		t.Fatal(err)
	}

	paths, err := resolveSyncPaths(home, nil)
	if err != nil {
		t.Fatalf("resolveSyncPaths: %v", err)
	}
	if slices.Contains(paths, "plugins") {
		t.Errorf("paths = %v, should not contain plugins when plugins dir is missing", paths)
	}
	if !slices.Contains(paths, "agents") {
		t.Errorf("paths = %v, should always contain agents", paths)
	}
}

// TestResolveSyncPaths_ExplicitPluginsMissing 验证显式指定 plugins 而本机目录
// 不存在时返回 ErrInvalidPath，提示先运行 groot plugins init。
func TestResolveSyncPaths_ExplicitPluginsMissing(t *testing.T) {
	_, err := resolveSyncPaths(t.TempDir(), []string{"plugins"})
	if err == nil || !errors.Is(err, ErrInvalidPath) {
		t.Errorf("resolveSyncPaths(plugins) = %v, want ErrInvalidPath", err)
	}
}

// TestPush_FullSyncWithoutPluginsKeepsRemoteRecords 验证本机没有 plugins 目录时，
// 全量 Push 不会把远端已有的插件记录当作「本地已删除」而清理掉。
func TestPush_FullSyncWithoutPluginsKeepsRemoteRecords(t *testing.T) {
	home := t.TempDir()
	remoteDir := t.TempDir()
	r := resourcelocal.New(remoteDir)
	makeFile(t, remoteDir, "plugins/x/app/main.py", "print('x')\n")

	m := NewSyncManager(home, r)
	if err := m.Push(nil); err != nil {
		t.Fatalf("Push: %v", err)
	}

	if _, err := os.Stat(filepath.Join(remoteDir, "plugins", "x", "app", "main.py")); err != nil {
		t.Errorf("remote plugin record should remain after full sync without local plugins: %v", err)
	}
}

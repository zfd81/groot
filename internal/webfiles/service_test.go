package webfiles

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newServiceForTest 构造带典型 home 结构的 Service。
func newServiceForTest(t *testing.T) (*Service, string) {
	t.Helper()
	home := t.TempDir()
	mustMkdir := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(home, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite := func(p, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(home, p), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustMkdir("agents/groot/skills/my-skill")
	mustMkdir("agents/groot/mcp")
	mustMkdir("logs")
	mustMkdir("plugins/web_search/app")
	mustMkdir("plugins/.venv/bin")
	mustMkdir("plugins/_template/app")
	mustWrite("plugins/plugin.yaml", "")
	mustWrite("agents/groot/agent.md", "# memo\n")
	mustWrite("bootstrap.yaml", "server:\n")
	mustWrite("config.yaml", "server:\n  port: 8080\n")
	mustWrite("env.yaml", "database:\n")
	mustWrite("groot.db", "SQLite format 3\x00")
	mustWrite("groot.db-wal", "\x00")
	mustWrite(".DS_Store", "junk")
	mustWrite("agents/groot/skills/my-skill/SKILL.md", "---\nname: my-skill\n---\n")
	svc, err := NewService(home)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return svc, home
}

// entryNames 提取条目名列表。
func entryNames(entries []Entry) []string {
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name
	}
	return names
}

// TestService_List_Root 验证根目录列表：过滤隐藏项、目录在前、只读标记。
func TestService_List_Root(t *testing.T) {
	svc, _ := newServiceForTest(t)
	entries, err := svc.List("")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	names := entryNames(entries)
	for _, banned := range []string{"groot.db", "groot.db-wal", ".DS_Store"} {
		for _, n := range names {
			if n == banned {
				t.Errorf("列表不应包含 %s", banned)
			}
		}
	}
	// 目录在前且按名排序：agents, logs 之后才是文件
	if len(names) < 5 {
		t.Fatalf("条目数不足: %v", names)
	}
	if names[0] != "agents" || names[1] != "logs" {
		t.Errorf("目录排序不对: %v", names)
	}
	for _, e := range entries {
		wantRO := e.Name == "bootstrap.yaml" || e.Name == "config.yaml" || e.Name == "env.yaml"
		if e.Readonly != wantRO {
			t.Errorf("%s readonly = %v, want %v", e.Name, e.Readonly, wantRO)
		}
	}
}

// TestService_List_HidesPluginInfrastructure 验证插件目录列表不暴露 SDK、虚拟环境、
// 模板与导入临时目录，只保留插件本体。
func TestService_List_HidesPluginInfrastructure(t *testing.T) {
	svc, _ := newServiceForTest(t)
	entries, err := svc.List("plugins")
	if err != nil {
		t.Fatalf("List(plugins): %v", err)
	}
	names := entryNames(entries)
	want := []string{"web_search", "plugin.yaml"}
	if len(names) != len(want) {
		t.Fatalf("List(plugins) = %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Errorf("List(plugins) = %v, want %v", names, want)
		}
	}
}

// TestService_List_NotFound 验证不存在的目录返回 ErrNotFound。
func TestService_List_NotFound(t *testing.T) {
	svc, _ := newServiceForTest(t)
	if _, err := svc.List("no-such-dir"); !errors.Is(err, ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}
}

// TestService_List_File 验证 List 作用于文件路径返回 ErrInvalid。
func TestService_List_File(t *testing.T) {
	svc, _ := newServiceForTest(t)
	if _, err := svc.List("agents/groot/agent.md"); !errors.Is(err, ErrInvalid) {
		t.Errorf("List 文件应 ErrInvalid, got %v", err)
	}
}

// TestService_Read 验证文本读取、只读标记、二进制与超限。
func TestService_Read(t *testing.T) {
	svc, home := newServiceForTest(t)

	fc, err := svc.Read("agents/groot/agent.md")
	if err != nil || fc.Content != "# memo\n" || fc.Readonly || fc.Binary {
		t.Errorf("Read(agents/groot/agent.md) = %+v, %v", fc, err)
	}

	fc, err = svc.Read("config.yaml")
	if err != nil || !fc.Readonly {
		t.Errorf("config.yaml 应可读且 readonly=true, got %+v, %v", fc, err)
	}

	if _, err = svc.Read("groot.db"); !errors.Is(err, ErrNotFound) {
		t.Errorf("读隐藏文件应 ErrNotFound, got %v", err)
	}

	// 二进制探测：含 NUL 字节
	if err := os.WriteFile(filepath.Join(home, "bin.dat"), []byte("ab\x00cd"), 0o644); err != nil {
		t.Fatal(err)
	}
	fc, err = svc.Read("bin.dat")
	if err != nil || !fc.Binary || fc.Content != "" {
		t.Errorf("二进制文件应 Binary=true 且不返回内容, got %+v, %v", fc, err)
	}

	// 超限
	big := strings.Repeat("x", MaxTextSize+1)
	if err := os.WriteFile(filepath.Join(home, "big.txt"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Read("big.txt"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("超限读取应 ErrTooLarge, got %v", err)
	}

	// 读目录
	if _, err = svc.Read("agents/groot/skills"); !errors.Is(err, ErrInvalid) {
		t.Errorf("读目录应 ErrInvalid, got %v", err)
	}
}

// TestService_DownloadPath 验证下载路径解析。
func TestService_DownloadPath(t *testing.T) {
	svc, _ := newServiceForTest(t)
	abs, name, err := svc.DownloadPath("agents/groot/skills/my-skill/SKILL.md")
	if err != nil || name != "SKILL.md" || abs == "" {
		t.Errorf("DownloadPath = %q, %q, %v", abs, name, err)
	}
	if _, _, err = svc.DownloadPath("groot.db"); !errors.Is(err, ErrNotFound) {
		t.Errorf("下载隐藏文件应 ErrNotFound, got %v", err)
	}
	if _, _, err = svc.DownloadPath("agents/groot/skills"); !errors.Is(err, ErrNotFound) {
		t.Errorf("下载目录应 ErrNotFound, got %v", err)
	}
}

// TestService_Write 验证保存：正常写入、只读拒绝、不存在拒绝、超限拒绝。
func TestService_Write(t *testing.T) {
	svc, home := newServiceForTest(t)

	if err := svc.Write("agents/groot/agent.md", "updated\n"); err != nil {
		t.Fatalf("Write: %v", err)
	}
	data, _ := os.ReadFile(filepath.Join(home, "agents/groot/agent.md"))
	if string(data) != "updated\n" {
		t.Errorf("内容未写入: %q", data)
	}

	if err := svc.Write("config.yaml", "hack"); !errors.Is(err, ErrReadOnly) {
		t.Errorf("写只读文件应 ErrReadOnly, got %v", err)
	}
	if err := svc.Write("env.yaml", "hack"); !errors.Is(err, ErrReadOnly) {
		t.Errorf("写只读文件应 ErrReadOnly, got %v", err)
	}
	if err := svc.Write("bootstrap.yaml", "hack"); !errors.Is(err, ErrReadOnly) {
		t.Errorf("写只读文件应 ErrReadOnly, got %v", err)
	}
	if err := svc.Write("not-exist.md", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("写不存在文件应 ErrNotFound, got %v", err)
	}
	if err := svc.Write("agents/groot/agent.md", strings.Repeat("x", MaxTextSize+1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("超限保存应 ErrTooLarge, got %v", err)
	}
	if err := svc.Write("agents/groot/skills", "x"); !errors.Is(err, ErrInvalid) {
		t.Errorf("写目录应 ErrInvalid, got %v", err)
	}
}

// TestService_Rename 验证同目录改名、只读保护、结构性条目保护、重名保护。
func TestService_Rename(t *testing.T) {
	svc, home := newServiceForTest(t)

	// 普通文件（非一级结构性条目）可正常改名
	if err := os.WriteFile(filepath.Join(home, "note.md"), []byte("n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := svc.Rename("note.md", "note2.md"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "note2.md")); err != nil {
		t.Errorf("改名未生效: %v", err)
	}
	// 一级目录禁止改名
	if err := svc.Rename("logs", "logs2"); !errors.Is(err, ErrForbidden) {
		t.Errorf("改名一级目录应 ErrForbidden, got %v", err)
	}
	// skill 目录可以改名
	if err := svc.Rename("agents/groot/skills/my-skill", "agents/groot/skills/my-skill2"); err != nil {
		t.Errorf("改名 skill 目录应成功, got %v", err)
	}
	if err := svc.Rename("config.yaml", "c2.yaml"); !errors.Is(err, ErrReadOnly) {
		t.Errorf("改名只读文件应 ErrReadOnly, got %v", err)
	}
	if err := svc.Rename("bootstrap.yaml", "b2.yaml"); !errors.Is(err, ErrReadOnly) {
		t.Errorf("改名只读文件应 ErrReadOnly, got %v", err)
	}
	if err := svc.Rename("note2.md", "env.yaml"); !errors.Is(err, ErrReadOnly) {
		t.Errorf("改名为只读文件名应 ErrReadOnly, got %v", err)
	}
	// 新名字按"文件系统合法名称"校验：下划线开头合法，隐藏名仍拒绝
	if err := svc.Rename("note2.md", "_note.md"); err != nil {
		t.Errorf("改名为下划线开头应成功, got %v", err)
	}
	if err := svc.Rename("_note.md", "note2.md"); err != nil {
		t.Errorf("改回 note2.md: %v", err)
	}
	if err := svc.Rename("note2.md", ".hidden"); !errors.Is(err, ErrInvalid) {
		t.Errorf("改名为隐藏名应 ErrInvalid, got %v", err)
	}
	if err := svc.Rename("note2.md", "logs/note2.md"); !errors.Is(err, ErrInvalid) {
		t.Errorf("跨目录改名应 ErrInvalid, got %v", err)
	}
	if err := svc.Rename("no.md", "yes.md"); !errors.Is(err, ErrNotFound) {
		t.Errorf("改名不存在文件应 ErrNotFound, got %v", err)
	}
	if err := svc.Rename("", "x"); !errors.Is(err, ErrInvalid) {
		t.Errorf("改名 home 根应 ErrInvalid, got %v", err)
	}
}

// TestService_Delete 验证删除文件、空子目录、一级目录拒绝、技能目录递归删除、只读拒绝。
func TestService_Delete(t *testing.T) {
	svc, home := newServiceForTest(t)

	// 普通一级文件可删除
	if err := os.WriteFile(filepath.Join(home, "note.md"), []byte("n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete("note.md"); err != nil {
		t.Fatalf("Delete file: %v", err)
	}
	// 一级目录即使为空也不允许删除
	if err := svc.Delete("logs"); !errors.Is(err, ErrForbidden) {
		t.Errorf("删一级目录应 ErrForbidden, got %v", err)
	}
	// 空的 skill 子目录可以删除
	if err := os.Mkdir(filepath.Join(home, "agents/groot/skills/my-skill/tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete("agents/groot/skills/my-skill/tmp"); err != nil {
		t.Fatalf("Delete empty subdir: %v", err)
	}
	// 含 SKILL.md 的 skill 目录整体递归删除
	if err := svc.Delete("agents/groot/skills/my-skill"); err != nil {
		t.Fatalf("Delete skill dir: %v", err)
	}
	mustNotExist(t, home, "agents/groot/skills/my-skill")
	if err := svc.Delete("config.yaml"); !errors.Is(err, ErrReadOnly) {
		t.Errorf("删只读文件应 ErrReadOnly, got %v", err)
	}
	if err := svc.Delete("bootstrap.yaml"); !errors.Is(err, ErrReadOnly) {
		t.Errorf("删只读文件应 ErrReadOnly, got %v", err)
	}
	if err := svc.Delete(""); !errors.Is(err, ErrInvalid) {
		t.Errorf("删 home 根应 ErrInvalid, got %v", err)
	}
	if err := svc.Delete("groot.db"); !errors.Is(err, ErrNotFound) {
		t.Errorf("删隐藏文件应 ErrNotFound, got %v", err)
	}
}

// TestService_UploadTarget 验证任意目录可上传及各项限制。
func TestService_UploadTarget(t *testing.T) {
	svc, _ := newServiceForTest(t)

	// home 根不在列表里：根目录不接受上传（见 TestService_UploadRootForbidden）。
	for _, dir := range []string{"agents/groot/mcp", "agents/groot/skills/my-skill", "plugins/web_search", "logs"} {
		if _, err := svc.UploadTarget(dir, "server.json", 100); err != nil {
			t.Errorf("目录 %q 上传应允许, got %v", dir, err)
		}
	}
	// agents 下的结构性目录与 plugins 根不接受文件上传。
	for _, dir := range []string{"agents", "agents/groot", "agents/groot/skills", "plugins"} {
		if _, err := svc.UploadTarget(dir, "server.json", 100); !errors.Is(err, ErrForbidden) {
			t.Errorf("结构性目录 %q 上传应 ErrForbidden, got %v", dir, err)
		}
	}
	if _, err := svc.UploadTarget("nope", "x.txt", 100); !errors.Is(err, ErrNotFound) {
		t.Errorf("目录不存在应 ErrNotFound, got %v", err)
	}
	if _, err := svc.UploadTarget("agents/groot/mcp", "big.bin", MaxUploadSize+1); !errors.Is(err, ErrTooLarge) {
		t.Errorf("超限上传应 ErrTooLarge, got %v", err)
	}
	if _, err := svc.UploadTarget("agents/groot/mcp", "../evil.sh", 100); !errors.Is(err, ErrInvalid) {
		t.Errorf("带路径的文件名应 ErrInvalid, got %v", err)
	}
	if _, err := svc.UploadTarget("agents/groot/skills/my-skill", "SKILL.md", 100); !errors.Is(err, ErrExists) {
		t.Errorf("上传重名应 ErrExists, got %v", err)
	}
	if _, err := svc.UploadTarget("agents/groot/skills/nope", "a.md", 100); !errors.Is(err, ErrNotFound) {
		t.Errorf("目标目录不存在应 ErrNotFound, got %v", err)
	}
	if _, err := svc.UploadTarget("agents/groot/mcp", "file.", 100); !errors.Is(err, ErrInvalid) {
		t.Errorf("尾点文件名应 ErrInvalid, got %v", err)
	}
}

// TestService_SymlinkAlias 验证 home 内符号链接别名不能绕过只读/隐藏规则，
// 同时合法内部链接仍可正常读取与删除（删链接不删目标）。
func TestService_SymlinkAlias(t *testing.T) {
	svc, home := newServiceForTest(t)

	// 只读文件的别名不可写
	if err := os.Symlink(filepath.Join(home, "config.yaml"), filepath.Join(home, "cfglink.md")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	if err := svc.Write("cfglink.md", "hack"); !errors.Is(err, ErrReadOnly) {
		t.Errorf("写只读文件的别名应 ErrReadOnly, got %v", err)
	}
	fc, err := svc.Read("cfglink.md")
	if err != nil || !fc.Readonly {
		t.Errorf("读只读文件的别名应 readonly=true, got %+v, %v", fc, err)
	}

	// 隐藏文件的别名不可见
	if err := os.Symlink(filepath.Join(home, "groot.db"), filepath.Join(home, "dblink.md")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	if _, err := svc.Read("dblink.md"); !errors.Is(err, ErrNotFound) {
		t.Errorf("读隐藏文件的别名应 ErrNotFound, got %v", err)
	}

	// 合法内部链接仍可读
	if err := os.Symlink(filepath.Join(home, "agents/groot/agent.md"), filepath.Join(home, "ok.md")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	fc, err = svc.Read("ok.md")
	if err != nil || fc.Content != "# memo\n" {
		t.Errorf("读合法内部链接应返回目标内容, got %+v, %v", fc, err)
	}

	// 删除链接本身，目标保留
	if err := svc.Delete("ok.md"); err != nil {
		t.Fatalf("Delete symlink: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(home, "ok.md")); !os.IsNotExist(err) {
		t.Errorf("链接应已删除, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "agents/groot/agent.md")); err != nil {
		t.Errorf("链接目标不应被删除: %v", err)
	}
}

// TestService_Mkdir 验证单层建目录：成功、重名、父目录缺失、非法名与只读名。
func TestService_Mkdir(t *testing.T) {
	svc, home := newServiceForTest(t)

	if err := svc.Mkdir("plugins/web_search", "bundle"); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	info, err := os.Stat(filepath.Join(home, "plugins", "web_search", "bundle"))
	if err != nil || !info.IsDir() {
		t.Fatalf("plugins/web_search/bundle 应是目录, got %+v, %v", info, err)
	}

	if err := svc.Mkdir("plugins/web_search", "bundle"); !errors.Is(err, ErrExists) {
		t.Errorf("重复建目录应 ErrExists, got %v", err)
	}
	if err := svc.Mkdir("agents/groot/mcp", "bundle"); !errors.Is(err, ErrForbidden) {
		t.Errorf("agents 下不允许目录上传, 应 ErrForbidden, got %v", err)
	}
	if err := svc.Mkdir("nope", "bundle"); !errors.Is(err, ErrNotFound) {
		t.Errorf("父目录不存在应 ErrNotFound, got %v", err)
	}
	for _, name := range []string{"../evil", ".hidden", "", "a/b", "a:b", strings.Repeat("a", 256)} {
		if err := svc.Mkdir("plugins/web_search", name); !errors.Is(err, ErrInvalid) {
			t.Errorf("非法名 %q 应 ErrInvalid, got %v", name, err)
		}
	}
	// 下划线开头（Python 包目录、__pycache__ 等）是合法目录名
	if err := svc.Mkdir("plugins/web_search", "_bundle"); err != nil {
		t.Errorf("Mkdir _bundle: %v", err)
	}
}

// TestService_UploadTarget_FileName 验证上传路径段按"文件系统合法名称"校验，
// 而不是创建 skill/mcp/agent 的标识符规则：下划线开头（__init__.py、__pycache__）、
// 数字开头、Unicode 与常见代码文件名都必须放行。
// 回归：目录上传 web_search 时在 app/__init__.py 处返回 400「参数非法」而中断。
func TestService_UploadTarget_FileName(t *testing.T) {
	svc, _ := newServiceForTest(t)

	valid := []string{
		"web_search/app/__init__.py",
		"web_search/app/__pycache__/main.cpython-315.pyc",
		"web_search/_private.py",
		"web_search/2026-notes.md",
		"web_search/说明文档.md",
		"web_search/foo+bar@2x.png",
		"web_search/x" + strings.Repeat("a", 200) + ".py",
	}
	for _, relpath := range valid {
		if _, err := svc.UploadTarget("plugins/web_search", relpath, 1); err != nil {
			t.Errorf("合法文件名 %q 应允许, got %v", relpath, err)
		}
	}

	invalid := []string{
		"web_search/.hidden.py", // 以 "." 开头
		"web_search/a/../b.py",  // ".." 段
		"web_search/a/./b.py",   // "." 段
		`web_search/a\b.py`,     // 反斜杠会被 Normalize 当作分隔符，必须先拒绝
		"web_search/a:b.py",     // NTFS ADS
		"web_search/a?.py",      // Windows 保留字符
		"web_search/a|b.py",
		"web_search/" + strings.Repeat("a", 256), // 超过单段字节上限
	}
	for _, relpath := range invalid {
		if _, err := svc.UploadTarget("plugins/web_search", relpath, 1); !errors.Is(err, ErrInvalid) {
			t.Errorf("非法文件名 %q 应 ErrInvalid, got %v", relpath, err)
		}
	}
}

// TestService_UploadRootForbidden 验证工作空间根目录不接受任何上传：
// 根下的一级目录是结构性目录，面板删不掉也改不了名。
func TestService_UploadRootForbidden(t *testing.T) {
	svc, home := newServiceForTest(t)

	if err := svc.Mkdir("", "anything"); !errors.Is(err, ErrForbidden) {
		t.Errorf("根目录建目录应 ErrForbidden, got %v", err)
	}
	if _, err := svc.UploadTarget("", "x.md", 1); !errors.Is(err, ErrForbidden) {
		t.Errorf("根目录上传文件应 ErrForbidden, got %v", err)
	}
	for _, name := range []string{"anything", "x.md"} {
		if _, err := os.Lstat(filepath.Join(home, name)); !os.IsNotExist(err) {
			t.Errorf("根目录不应残留 %q, got %v", name, err)
		}
	}
}

// TestService_UploadTarget_RelPath 验证上传路径可含多段：中间目录按需创建，
// 但基准目录不存在时不得被顺带造出。
func TestService_UploadTarget_RelPath(t *testing.T) {
	svc, _ := newServiceForTest(t)
	home := svc.Home() // 已解析符号链接，与 UploadTarget 返回的绝对路径同源

	got, err := svc.UploadTarget("agents/groot/mcp", "note.md", 1)
	if err != nil || got != filepath.Join(home, "agents", "groot", "mcp", "note.md") {
		t.Fatalf("单段上传 = %q, %v", got, err)
	}

	// 多段 relpath 只在 plugins/<name> 下允许（目录上传）。
	got, err = svc.UploadTarget("plugins/web_search", "A/sub/note.md", 1)
	if err != nil || got != filepath.Join(home, "plugins", "web_search", "A", "sub", "note.md") {
		t.Fatalf("多段上传 = %q, %v", got, err)
	}
	if info, err := os.Stat(filepath.Join(home, "plugins", "web_search", "A", "sub")); err != nil || !info.IsDir() {
		t.Errorf("中间目录 plugins/web_search/A/sub 应已创建, got %+v, %v", info, err)
	}
	if _, err := svc.UploadTarget("agents/groot/mcp", "A/sub/note.md", 1); !errors.Is(err, ErrForbidden) {
		t.Errorf("多段上传到 agents 下应 ErrForbidden, got %v", err)
	}

	for _, rel := range []string{"A/../x.md", "A/.hidden/x.md", "../x.md", ""} {
		if _, err := svc.UploadTarget("plugins/web_search", rel, 1); !errors.Is(err, ErrInvalid) {
			t.Errorf("非法 relpath %q 应 ErrInvalid, got %v", rel, err)
		}
	}

	if _, err := svc.UploadTarget("nope", "A/x.md", 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("基准目录不存在应 ErrNotFound, got %v", err)
	}
	if _, err := os.Lstat(filepath.Join(home, "nope")); !os.IsNotExist(err) {
		t.Errorf("不存在的基准目录不应被创建, got %v", err)
	}

	if _, err := svc.UploadTarget("agents/groot/skills/my-skill", "SKILL.md", 1); !errors.Is(err, ErrExists) {
		t.Errorf("目标已存在应 ErrExists, got %v", err)
	}
	if _, err := svc.UploadTarget("plugins/web_search", "A/big.bin", MaxUploadSize+1); !errors.Is(err, ErrTooLarge) {
		t.Errorf("超限应 ErrTooLarge, got %v", err)
	}

	// 中间段命中已存在的普通文件：Resolve 的 fail-closed 逻辑先拦下（EvalSymlinks
	// 报 ENOTDIR 而非 NotExist），返回 ErrNotFound —— 语义上"该目录不存在"，
	// 且不会走到 MkdirAll。
	if err := os.WriteFile(filepath.Join(home, "plugins", "web_search", "afile.md"), []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := svc.UploadTarget("plugins/web_search", "afile.md/x.md", 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("中间段是文件应 ErrNotFound, got %v", err)
	}
}

// mustAgent 在 home 下建出一个完整的 Agent 目录：
// agents/<name>/{agent.md, mcp/x.json, skills/s/SKILL.md}。
func mustAgent(t *testing.T, home, name string) {
	t.Helper()
	base := filepath.Join(home, "agents", name)
	for _, f := range []string{"agent.md", "mcp/x.json", "skills/s/SKILL.md"} {
		p := filepath.Join(base, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// mustExist 断言 home 下的相对路径仍然存在。
func mustExist(t *testing.T, home, rel string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(home, filepath.FromSlash(rel))); err != nil {
		t.Errorf("%s 应仍然存在: %v", rel, err)
	}
}

// mustNotExist 断言 home 下的相对路径已不存在。
func mustNotExist(t *testing.T, home, rel string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(home, filepath.FromSlash(rel))); !os.IsNotExist(err) {
		t.Errorf("%s 应已不存在, got %v", rel, err)
	}
}

// mustWriteFile 在 home 下写入一个文件，自动创建其父目录。
func mustWriteFile(t *testing.T, home, rel, content string) {
	t.Helper()
	p := filepath.Join(home, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// mustMkdirAll 在 home 下创建目录（含父目录）。
func mustMkdirAll(t *testing.T, home, rel string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, filepath.FromSlash(rel)), 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestDelete_AgentDirRecursive 验证非 groot 的 Agent 目录被整体递归删除。
func TestDelete_AgentDirRecursive(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	mustAgent(t, home, "b")

	if err := svc.Delete("agents/a"); err != nil {
		t.Fatalf("Delete(agents/a): %v", err)
	}
	mustNotExist(t, home, "agents/a")
	// 相邻的 Agent 与 groot 不受影响
	mustExist(t, home, "agents/b/skills/s/SKILL.md")
	mustExist(t, home, "agents/groot/agent.md")
	mustExist(t, home, "agents/groot/skills/my-skill/SKILL.md")
}

// TestDelete_GrootForbidden 验证默认 Agent 的目录不可删除。
func TestDelete_GrootForbidden(t *testing.T) {
	svc, home := newServiceForTest(t)
	if err := svc.Delete("agents/groot"); !errors.Is(err, ErrForbidden) {
		t.Errorf("删 agents/groot 应 ErrForbidden, got %v", err)
	}
	mustExist(t, home, "agents/groot/agent.md")
	mustExist(t, home, "agents/groot/skills/my-skill/SKILL.md")
}

// TestDelete_GrootCaseVariantForbidden 验证 groot 的大小写变体同样受保护：
// 大小写不敏感的文件系统上它们就是 agents/groot 本身。
func TestDelete_GrootCaseVariantForbidden(t *testing.T) {
	svc, home := newServiceForTest(t)
	// 大小写敏感的文件系统上建出独立的变体目录；不敏感的文件系统上
	// 这些路径落在 agents/groot 内，MkdirAll / WriteFile 直接复用已有条目。
	if err := os.MkdirAll(filepath.Join(home, "agents", "Groot"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "agents", "GROOT"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "agents", "GROOT", "agent.md"), []byte("# memo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{"agents/Groot", "agents/GROOT", "agents/GROOT/agent.md", "agents/gRoOt/AGENT.md"} {
		if err := svc.Delete(p); !errors.Is(err, ErrForbidden) {
			t.Errorf("删 %s 应 ErrForbidden, got %v", p, err)
		}
	}
	mustExist(t, home, "agents/groot/agent.md")
	mustExist(t, home, "agents/Groot")
	mustExist(t, home, "agents/GROOT/agent.md")
}

// TestDelete_GrootAgentMdForbidden 验证默认 Agent 的定义文件不可删除，内容仍可编辑。
func TestDelete_GrootAgentMdForbidden(t *testing.T) {
	svc, home := newServiceForTest(t)
	if err := svc.Delete("agents/groot/agent.md"); !errors.Is(err, ErrForbidden) {
		t.Errorf("删 agents/groot/agent.md 应 ErrForbidden, got %v", err)
	}
	mustExist(t, home, "agents/groot/agent.md")
	if err := svc.Write("agents/groot/agent.md", "edited\n"); err != nil {
		t.Errorf("agents/groot/agent.md 的内容应可编辑, got %v", err)
	}
}

// TestDelete_AgentsRootForbidden 验证 agents/ 与其他一级目录不可删除（即使为空）。
func TestDelete_AgentsRootForbidden(t *testing.T) {
	svc, home := newServiceForTest(t)
	if err := os.Mkdir(filepath.Join(home, "empty-top"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"agents", "logs", "empty-top"} {
		if err := svc.Delete(p); !errors.Is(err, ErrForbidden) {
			t.Errorf("删一级目录 %s 应 ErrForbidden, got %v", p, err)
		}
		mustExist(t, home, p)
	}
	mustExist(t, home, "agents/groot/agent.md")
}

// TestDelete_AgentMcpAndSkillsDirForbidden 验证任一 Agent 的 mcp/ 与 skills/ 不可删除（即使为空）。
func TestDelete_AgentMcpAndSkillsDirForbidden(t *testing.T) {
	svc, home := newServiceForTest(t)
	for _, d := range []string{"agents/a/mcp", "agents/a/skills"} {
		if err := os.MkdirAll(filepath.Join(home, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"agents/groot/mcp", "agents/groot/skills", "agents/a/mcp", "agents/a/skills"} {
		if err := svc.Delete(p); !errors.Is(err, ErrForbidden) {
			t.Errorf("删 %s 应 ErrForbidden, got %v", p, err)
		}
		mustExist(t, home, p)
	}
}

// TestDelete_AnyAgentDefinitionForbidden 验证任一 Agent 的定义文件都不可删除，
// 不只是默认 Agent 的 agent.md。
func TestDelete_AnyAgentDefinitionForbidden(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	if err := svc.Delete("agents/a/agent.md"); !errors.Is(err, ErrForbidden) {
		t.Errorf("非默认 Agent 的 agent.md 删除应 ErrForbidden, got %v", err)
	}
	mustExist(t, home, "agents/a/agent.md")
}

// TestDelete_PluginDirRecursive 验证插件目录可整体递归删除，而 plugins 根仍不可删。
func TestDelete_PluginDirRecursive(t *testing.T) {
	svc, home := newServiceForTest(t)
	if err := os.MkdirAll(filepath.Join(home, "plugins/web_search/app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "plugins/web_search/app/main.py"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete("plugins/web_search"); err != nil {
		t.Fatalf("Delete plugin: %v", err)
	}
	mustNotExist(t, home, "plugins/web_search")
	if err := svc.Delete("plugins"); !errors.Is(err, ErrForbidden) {
		t.Errorf("plugins 根删除应 ErrForbidden, got %v", err)
	}
}

// TestRename_Plugin 验证插件目录改名：新名字须符合插件名规则，
// 已有插件名（含 -/_ 归一化后相同）视为冲突，源插件自身不计入冲突。
func TestRename_Plugin(t *testing.T) {
	svc, home := newServiceForTest(t)
	os.MkdirAll(filepath.Join(home, "plugins/foo-bar"), 0o755)
	if err := svc.Rename("plugins/foo-bar", "plugins/Foo"); !errors.Is(err, ErrInvalid) {
		t.Errorf("非法插件名应 ErrInvalid, got %v", err)
	}
	if err := svc.Rename("plugins/foo-bar", "plugins/foo_bar"); err != nil {
		t.Errorf("仅 -/_ 互换的改名应允许, got %v", err)
	}
	if err := svc.Rename("plugins/foo_bar", "plugins/web_search"); !errors.Is(err, ErrExists) {
		t.Errorf("与已有插件重名应 ErrExists, got %v", err)
	}
}

// TestDelete_OtherNonEmptyDirStillRejected 验证递归删除只对 agents/<name>、
// plugins/<name> 与含 SKILL.md 的 skills/<name> 开放：其余非空目录一律 ErrNotEmpty，
// 内容原样保留。
func TestDelete_OtherNonEmptyDirStillRejected(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	// 把 mustAgent 建出的 skills/s 变成无 SKILL.md 的普通非空目录。
	if err := os.Remove(filepath.Join(home, "agents", "a", "skills", "s", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "agents", "a", "skills", "s", "notes.md"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 两段但首段不是 agents/plugins 的目录；首段仅大小写不同的目录
	// （大小写不敏感的文件系统上后者落在 agents/x 内）。
	for _, f := range []string{"Agents/x/agent.md", "agents/a/notes/deep/n.md"} {
		p := filepath.Join(home, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, p := range []string{
		"agents/a/skills/s",
		"agents/a/notes",
		"agents/a/notes/deep",
		"Agents/x",
	} {
		if err := svc.Delete(p); !errors.Is(err, ErrNotEmpty) {
			t.Errorf("删非空目录 %s 应 ErrNotEmpty, got %v", p, err)
		}
	}
	for _, f := range []string{
		"agents/a/skills/s/notes.md",
		"agents/a/notes/deep/n.md",
		"Agents/x/agent.md",
	} {
		mustExist(t, home, f)
	}

	// 空目录照旧可删
	if err := os.Remove(filepath.Join(home, "agents/a/notes/deep/n.md")); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete("agents/a/notes/deep"); err != nil {
		t.Errorf("删空目录应成功, got %v", err)
	}
}

// TestDelete_AgentSymlinkRemovesLinkOnly 验证 agents/<name> 是符号链接时只移除链接本身，
// 不进入链接目标。
func TestDelete_AgentSymlinkRemovesLinkOnly(t *testing.T) {
	svc, home := newServiceForTest(t)
	target := filepath.Join(home, "shared", "real-agent")
	if err := os.MkdirAll(filepath.Join(target, "skills", "s"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"agent.md", "skills/s/SKILL.md"} {
		if err := os.WriteFile(filepath.Join(target, filepath.FromSlash(f)), []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(target, filepath.Join(home, "agents", "link")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	// 指向默认 Agent 目录的链接：删除它同样不得触碰 agents/groot
	if err := os.Symlink(filepath.Join(home, "agents", "groot"), filepath.Join(home, "agents", "alias")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}

	for _, link := range []string{"agents/link", "agents/alias"} {
		if err := svc.Delete(link); err != nil {
			t.Fatalf("Delete(%s): %v", link, err)
		}
		mustNotExist(t, home, link)
	}
	for _, f := range []string{
		"shared/real-agent/agent.md",
		"shared/real-agent/skills/s/SKILL.md",
		"agents/groot/agent.md",
		"agents/groot/skills/my-skill/SKILL.md",
	} {
		mustExist(t, home, f)
	}
}

// TestRename_GrootForbidden 验证默认 Agent 的目录（含大小写变体写法）不可改名。
func TestRename_GrootForbidden(t *testing.T) {
	svc, home := newServiceForTest(t)
	for _, from := range []string{"agents/groot", "agents/Groot", "agents/GROOT"} {
		if err := svc.Rename(from, "agents/other"); !errors.Is(err, ErrForbidden) {
			t.Errorf("改名 %s 应 ErrForbidden, got %v", from, err)
		}
	}
	mustExist(t, home, "agents/groot/agent.md")
	mustNotExist(t, home, "agents/other")
}

// TestRename_AgentMdForbidden 验证任一 Agent 的定义文件不可改名。
func TestRename_AgentMdForbidden(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	for _, agent := range []string{"groot", "a"} {
		from := "agents/" + agent + "/agent.md"
		if err := svc.Rename(from, "agents/"+agent+"/agent2.md"); !errors.Is(err, ErrForbidden) {
			t.Errorf("改名 %s 应 ErrForbidden, got %v", from, err)
		}
		mustExist(t, home, from)
		mustNotExist(t, home, "agents/"+agent+"/agent2.md")
	}
}

// TestRename_AgentMcpAndSkillsDirForbidden 验证任一 Agent 的 mcp/ 与 skills/ 不可改名，
// 同层的普通目录与 skill 目录本身可以改名。
func TestRename_AgentMcpAndSkillsDirForbidden(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	if err := os.Mkdir(filepath.Join(home, "agents", "a", "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"groot", "a"} {
		for _, d := range []string{"mcp", "skills"} {
			from := "agents/" + agent + "/" + d
			if err := svc.Rename(from, from+"2"); !errors.Is(err, ErrForbidden) {
				t.Errorf("改名 %s 应 ErrForbidden, got %v", from, err)
			}
			mustExist(t, home, from)
		}
	}
	if err := svc.Rename("agents/a/notes", "agents/a/notes2"); err != nil {
		t.Errorf("改名 Agent 内普通目录应成功, got %v", err)
	}
	if err := svc.Rename("agents/a/skills/s", "agents/a/skills/s2"); err != nil {
		t.Errorf("改名 skill 目录应成功, got %v", err)
	}
	mustExist(t, home, "agents/a/skills/s2/SKILL.md")
}

// TestRename_AgentsRootForbidden 验证 agents/ 与其他一级目录不可改名。
func TestRename_AgentsRootForbidden(t *testing.T) {
	svc, home := newServiceForTest(t)
	for _, p := range []string{"agents", "logs"} {
		if err := svc.Rename(p, p+"2"); !errors.Is(err, ErrForbidden) {
			t.Errorf("改名一级目录 %s 应 ErrForbidden, got %v", p, err)
		}
		mustExist(t, home, p)
	}
}

// TestRename_NonGrootAgentAllowed 验证非 groot 的 Agent 目录可以改名，内容随之移动。
func TestRename_NonGrootAgentAllowed(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	if err := svc.Rename("agents/a", "agents/b"); err != nil {
		t.Fatalf("Rename(agents/a → agents/b): %v", err)
	}
	mustNotExist(t, home, "agents/a")
	for _, f := range []string{"agents/b/agent.md", "agents/b/mcp/x.json", "agents/b/skills/s/SKILL.md"} {
		mustExist(t, home, f)
	}
	// 31 字符的名字是允许的上限
	longest := strings.Repeat("n", 31)
	if err := svc.Rename("agents/b", "agents/"+longest); err != nil {
		t.Errorf("改名为 31 字符的名字应成功, got %v", err)
	}
	mustExist(t, home, "agents/"+longest+"/agent.md")
}

// TestRename_AgentToGrootCaseVariantInvalid 验证 Agent 不能改名为 groot 或其大小写变体。
func TestRename_AgentToGrootCaseVariantInvalid(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	for _, to := range []string{"groot", "Groot", "GROOT"} {
		if err := svc.Rename("agents/a", "agents/"+to); !errors.Is(err, ErrInvalid) {
			t.Errorf("改名为 %s 应 ErrInvalid, got %v", to, err)
		}
	}
	mustExist(t, home, "agents/a/agent.md")

	// 默认 Agent 目录缺失时也不能把别的 Agent 改成它
	bare := t.TempDir()
	mustAgent(t, bare, "a")
	svc2, err := NewService(bare)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc2.Rename("agents/a", "agents/Groot"); !errors.Is(err, ErrInvalid) {
		t.Errorf("groot 缺失时改名为 Groot 应 ErrInvalid, got %v", err)
	}
	mustExist(t, bare, "agents/a/agent.md")
	mustNotExist(t, bare, "agents/Groot")
}

// TestRename_AgentNameTooLongInvalid 验证 Agent 的新名字受 31 字符上限与标识符规则约束。
func TestRename_AgentNameTooLongInvalid(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	for _, to := range []string{strings.Repeat("n", 32), "1abc", "a b", "名字"} {
		if err := svc.Rename("agents/a", "agents/"+to); !errors.Is(err, ErrInvalid) {
			t.Errorf("改名为 %q 应 ErrInvalid, got %v", to, err)
		}
		mustNotExist(t, home, "agents/"+to)
	}
	mustExist(t, home, "agents/a/agent.md")
}

// TestDelete_AgentsRootSymlinkForbidden 验证 agents 是指向目录的符号链接时同样受保护：
// 移除这个链接会让全部 Agent 一次消失。
func TestDelete_AgentsRootSymlinkForbidden(t *testing.T) {
	home := t.TempDir()
	mustAgent(t, home, "groot")
	if err := os.Rename(filepath.Join(home, "agents"), filepath.Join(home, "real-agents")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "real-agents"), filepath.Join(home, "agents")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	svc, err := NewService(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete("agents"); !errors.Is(err, ErrForbidden) {
		t.Errorf("删 agents 链接应 ErrForbidden, got %v", err)
	}
	if err := svc.Rename("agents", "agents2"); !errors.Is(err, ErrForbidden) {
		t.Errorf("改名 agents 链接应 ErrForbidden, got %v", err)
	}
	mustExist(t, home, "agents")
	mustExist(t, home, "real-agents/groot/agent.md")
}

// TestDelete_ProtectedViaDirSymlinkAliasForbidden 验证经目录符号链接别名访问受保护条目时
// 规则照样生效：home/alias → home/agents 时，alias/groot/agent.md 就是默认 Agent 的定义文件。
func TestDelete_ProtectedViaDirSymlinkAliasForbidden(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	if err := os.Mkdir(filepath.Join(home, "agents", "groot", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "agents"), filepath.Join(home, "alias")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}

	for _, p := range []string{"alias/groot", "alias/groot/agent.md", "alias/groot/mcp", "alias/a/skills"} {
		if err := svc.Delete(p); !errors.Is(err, ErrForbidden) {
			t.Errorf("删 %s 应 ErrForbidden, got %v", p, err)
		}
	}
	for _, c := range [][2]string{
		{"alias/groot", "alias/groot2"},
		{"alias/groot/agent.md", "alias/groot/agent2.md"},
		{"alias/a/agent.md", "alias/a/agent2.md"},
		{"alias/a/mcp", "alias/a/mcp2"},
	} {
		if err := svc.Rename(c[0], c[1]); !errors.Is(err, ErrForbidden) {
			t.Errorf("改名 %s 应 ErrForbidden, got %v", c[0], err)
		}
	}
	if err := svc.Rename("alias/a", "alias/Groot"); !errors.Is(err, ErrInvalid) {
		t.Errorf("经别名把 Agent 改名为 Groot 应 ErrInvalid, got %v", err)
	}
	// 递归删除只认字面路径 agents/<name>：经别名删除非空的 Agent 目录仍是 ErrNotEmpty
	if err := svc.Delete("alias/a"); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("经别名删非空 Agent 目录应 ErrNotEmpty, got %v", err)
	}
	for _, f := range []string{
		"agents/groot/agent.md", "agents/groot/mcp", "agents/groot/skills/my-skill/SKILL.md",
		"agents/a/agent.md", "agents/a/mcp/x.json", "agents/a/skills/s/SKILL.md",
	} {
		mustExist(t, home, f)
	}
	// 别名下不受保护的条目照常可删
	if err := svc.Delete("alias/groot/empty"); err != nil {
		t.Errorf("经别名删普通空目录应成功, got %v", err)
	}
}

// mustFile 在 home 下写入一个文件（按需创建父目录）。
func mustFile(t *testing.T, home, rel string) {
	t.Helper()
	p := filepath.Join(home, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestDelete_AgentsSymlinkToHomeDoesNotDeleteTopLevelDirs 验证 agents 是指向 home 自身的
// 符号链接时，agents/<一级目录> 的真实位置是一级目录，删除被拒绝且内容原样保留。
func TestDelete_AgentsSymlinkToHomeDoesNotDeleteTopLevelDirs(t *testing.T) {
	home := t.TempDir()
	mustFile(t, home, "logs/app.log")
	mustFile(t, home, "plugins/p/main.py")
	if err := os.Mkdir(filepath.Join(home, "emptytop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home, filepath.Join(home, "agents")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	svc, err := NewService(home)
	if err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{"agents/logs", "agents/plugins", "agents/emptytop"} {
		if err := svc.Delete(p); !errors.Is(err, ErrForbidden) {
			t.Errorf("删 %s（真实位置是一级目录）应 ErrForbidden, got %v", p, err)
		}
	}
	if err := svc.Rename("agents/logs", "agents/logs2"); !errors.Is(err, ErrForbidden) {
		t.Errorf("改名 agents/logs（真实位置是一级目录）应 ErrForbidden, got %v", err)
	}
	for _, f := range []string{"logs/app.log", "plugins/p/main.py", "emptytop"} {
		mustExist(t, home, f)
	}
	mustNotExist(t, home, "logs2")
}

// TestDelete_AgentsSymlinkToOtherDirNotRecursive 验证 agents 是指向另一个一级目录的
// 符号链接时，agents/<name> 的真实位置不是 agents/<name>，不做递归删除。
func TestDelete_AgentsSymlinkToOtherDirNotRecursive(t *testing.T) {
	home := t.TempDir()
	mustFile(t, home, "plugins/p/main.py")
	mustFile(t, home, "plugins/p/sub/deep.py")
	if err := os.Mkdir(filepath.Join(home, "plugins", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "plugins"), filepath.Join(home, "agents")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	svc, err := NewService(home)
	if err != nil {
		t.Fatal(err)
	}

	if err := svc.Delete("agents/p"); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("删 agents/p（真实位置 plugins/p，非空）应 ErrNotEmpty, got %v", err)
	}
	mustExist(t, home, "plugins/p/main.py")
	mustExist(t, home, "plugins/p/sub/deep.py")
	// 空目录仍按"仅空目录可删"处理
	if err := svc.Delete("agents/empty"); err != nil {
		t.Errorf("删空目录应成功, got %v", err)
	}
	mustNotExist(t, home, "plugins/empty")
}

// TestDelete_TopLevelDirViaHomeAliasForbidden 验证经指向 home 的别名访问一级目录时，
// 删除与改名同样被拒绝。
func TestDelete_TopLevelDirViaHomeAliasForbidden(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustFile(t, home, "logs/app.log")
	if err := os.Mkdir(filepath.Join(home, "emptytop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home, filepath.Join(home, "alias")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}

	if err := svc.Rename("alias/logs", "alias/logs2"); !errors.Is(err, ErrForbidden) {
		t.Errorf("经别名改名一级目录应 ErrForbidden, got %v", err)
	}
	if err := svc.Rename("alias/agents", "alias/agents2"); !errors.Is(err, ErrForbidden) {
		t.Errorf("经别名改名 agents 应 ErrForbidden, got %v", err)
	}
	for _, p := range []string{"alias/emptytop", "alias/logs", "alias/agents"} {
		if err := svc.Delete(p); !errors.Is(err, ErrForbidden) {
			t.Errorf("经别名删一级目录 %s 应 ErrForbidden, got %v", p, err)
		}
	}
	for _, f := range []string{"logs/app.log", "emptytop", "agents/groot/agent.md"} {
		mustExist(t, home, f)
	}
	mustNotExist(t, home, "logs2")
	mustNotExist(t, home, "agents2")
	// 别名下的普通一级文件不是目录，照常可删
	mustFile(t, home, "note.md")
	if err := svc.Delete("alias/note.md"); err != nil {
		t.Errorf("经别名删一级普通文件应成功, got %v", err)
	}
}

// TestDelete_AgentViaAliasNotRecursiveButDirectIs 验证同一布局下：经别名 alias → agents
// 删除非空 Agent 目录不递归（内容保留），用字面路径 agents/<name> 删除才递归。
func TestDelete_AgentViaAliasNotRecursiveButDirectIs(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	if err := os.Symlink(filepath.Join(home, "agents"), filepath.Join(home, "alias")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}

	if err := svc.Delete("alias/a"); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("经别名删非空 Agent 目录应 ErrNotEmpty, got %v", err)
	}
	for _, f := range []string{"agents/a/agent.md", "agents/a/mcp/x.json", "agents/a/skills/s/SKILL.md"} {
		mustExist(t, home, f)
	}

	if err := svc.Delete("agents/a"); err != nil {
		t.Fatalf("Delete(agents/a): %v", err)
	}
	mustNotExist(t, home, "agents/a")
	mustExist(t, home, "agents/groot/agent.md")
}

// mustHomeAlias 在 home 下建符号链接 alias -> home 自身；无法建链接时跳过测试。
func mustHomeAlias(t *testing.T, home string) {
	t.Helper()
	if err := os.Symlink(home, filepath.Join(home, "alias")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
}

// TestDelete_ReadOnlyViaHomeAliasRejected 验证经指向 home 的别名删除只读文件被拒绝，
// 与直接删除的结果相同。
func TestDelete_ReadOnlyViaHomeAliasRejected(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustHomeAlias(t, home)

	if err := svc.Delete("bootstrap.yaml"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("Delete(bootstrap.yaml) = %v, want ErrReadOnly", err)
	}
	if err := svc.Delete("alias/bootstrap.yaml"); !errors.Is(err, ErrReadOnly) {
		t.Errorf("Delete(alias/bootstrap.yaml) = %v, want ErrReadOnly", err)
	}
	mustExist(t, home, "bootstrap.yaml")
}

// TestRename_ReadOnlySourceViaHomeAliasRejected 验证经别名把只读文件改名被拒绝。
func TestRename_ReadOnlySourceViaHomeAliasRejected(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustHomeAlias(t, home)

	if err := svc.Rename("bootstrap.yaml", "moved.yaml"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("Rename(bootstrap.yaml) = %v, want ErrReadOnly", err)
	}
	if err := svc.Rename("alias/bootstrap.yaml", "alias/moved.yaml"); !errors.Is(err, ErrReadOnly) {
		t.Errorf("Rename(alias/bootstrap.yaml) = %v, want ErrReadOnly", err)
	}
	mustExist(t, home, "bootstrap.yaml")
	mustNotExist(t, home, "moved.yaml")
}

// TestRename_ReadOnlyTargetViaHomeAliasRejected 验证经别名把普通文件改名成只读文件名被拒绝。
// 目标不存在，才能证明拒绝来自只读规则而不是重名。
func TestRename_ReadOnlyTargetViaHomeAliasRejected(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustHomeAlias(t, home)
	mustFile(t, home, "note.md")
	if err := os.Remove(filepath.Join(home, "config.yaml")); err != nil {
		t.Fatal(err)
	}

	if err := svc.Rename("note.md", "config.yaml"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("Rename(note.md, config.yaml) = %v, want ErrReadOnly", err)
	}
	if err := svc.Rename("alias/note.md", "alias/config.yaml"); !errors.Is(err, ErrReadOnly) {
		t.Errorf("Rename(alias/note.md, alias/config.yaml) = %v, want ErrReadOnly", err)
	}
	mustExist(t, home, "note.md")
	mustNotExist(t, home, "config.yaml")
}

// TestDeleteRename_OrdinaryFileStillWorks 验证普通文件的改名与删除不受只读规则影响，
// 直接访问与经别名访问都成立。
func TestDeleteRename_OrdinaryFileStillWorks(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustHomeAlias(t, home)
	mustFile(t, home, "logs/a.log")
	mustFile(t, home, "logs/b.log")

	if err := svc.Rename("logs/a.log", "logs/a2.log"); err != nil {
		t.Fatalf("Rename(logs/a.log): %v", err)
	}
	mustNotExist(t, home, "logs/a.log")
	mustExist(t, home, "logs/a2.log")
	if err := svc.Delete("logs/a2.log"); err != nil {
		t.Fatalf("Delete(logs/a2.log): %v", err)
	}
	mustNotExist(t, home, "logs/a2.log")

	if err := svc.Rename("alias/logs/b.log", "alias/logs/b2.log"); err != nil {
		t.Fatalf("Rename(alias/logs/b.log): %v", err)
	}
	mustExist(t, home, "logs/b2.log")
	if err := svc.Delete("alias/logs/b2.log"); err != nil {
		t.Fatalf("Delete(alias/logs/b2.log): %v", err)
	}
	mustNotExist(t, home, "logs/b2.log")
}

// TestDelete_SkillDirRecursive 验证含 SKILL.md 的技能目录可整体递归删除。
func TestDelete_SkillDirRecursive(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustWriteFile(t, home, "agents/groot/skills/groot-skill/SKILL.md", "---\nname: groot-skill\n---\n")
	mustWriteFile(t, home, "agents/groot/skills/groot-skill/scripts/a.py", "x")
	mustAgent(t, home, "a")
	mustWriteFile(t, home, "agents/a/skills/s/SKILL.md", "---\nname: s\n---\n")
	mustWriteFile(t, home, "agents/a/skills/s/scripts/a.py", "x")
	for _, p := range []string{"agents/groot/skills/groot-skill", "agents/a/skills/s"} {
		if err := svc.Delete(p); err != nil {
			t.Fatalf("Delete(%s): %v", p, err)
		}
		mustNotExist(t, home, p)
	}
}

// TestDelete_SkillWithoutManifestNotRecursive 验证无 SKILL.md 的非空技能目录仍被拒绝。
func TestDelete_SkillWithoutManifestNotRecursive(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	mustWriteFile(t, home, "agents/a/skills/plain/notes.md", "x")
	if err := svc.Delete("agents/a/skills/plain"); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("无 SKILL.md 的非空目录应 ErrNotEmpty, got %v", err)
	}
	mustExist(t, home, "agents/a/skills/plain/notes.md")
}

// TestDelete_SkillManifestDirNotRecursive 验证 SKILL.md 为目录时不算技能清单，仍拒绝非空目录。
func TestDelete_SkillManifestDirNotRecursive(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	// mustAgent 已建出同名文件，先移除，再用同名目录占位。
	if err := os.Remove(filepath.Join(home, "agents", "a", "skills", "s", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	mustMkdirAll(t, home, "agents/a/skills/s/SKILL.md")
	mustWriteFile(t, home, "agents/a/skills/s/notes.md", "x")
	if err := svc.Delete("agents/a/skills/s"); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("SKILL.md 为目录时应 ErrNotEmpty, got %v", err)
	}
	mustExist(t, home, "agents/a/skills/s/notes.md")
	mustExist(t, home, "agents/a/skills/s/SKILL.md")
}

// TestDelete_SkillManifestSymlinkNotRecursive 验证 SKILL.md 是指向常规文件的符号链接时
// 不算技能清单：非空技能目录返回 ErrNotEmpty，目录与链接都保留。
func TestDelete_SkillManifestSymlinkNotRecursive(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	manifest := filepath.Join(home, "agents", "a", "skills", "s", "SKILL.md")
	if err := os.Remove(manifest); err != nil {
		t.Fatal(err)
	}
	mustWriteFile(t, home, "manifest-target.md", "---\nname: s\n---\n")
	mustWriteFile(t, home, "agents/a/skills/s/notes.md", "x")
	if err := os.Symlink(filepath.Join(home, "manifest-target.md"), manifest); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	if err := svc.Delete("agents/a/skills/s"); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("SKILL.md 为符号链接时应 ErrNotEmpty, got %v", err)
	}
	mustExist(t, home, "agents/a/skills/s/SKILL.md")
	mustExist(t, home, "agents/a/skills/s/notes.md")
}

// TestDelete_SkillViaAliasNotRecursive 验证经目录别名访问技能目录时不递归删除：
// alias → agents 时，alias/a/skills/s 只按普通目录判定，真实技能内容保留。
func TestDelete_SkillViaAliasNotRecursive(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	if err := os.Symlink(filepath.Join(home, "agents"), filepath.Join(home, "alias")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	if err := svc.Delete("alias/a/skills/s"); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("经别名删技能目录应 ErrNotEmpty, got %v", err)
	}
	mustExist(t, home, "agents/a/skills/s/SKILL.md")
}

// TestDelete_NestedSkillManifestNotRecursive 验证只有 agents/<agent>/skills/<skill>
// 这一层获得递归删除；更深一层即使含 SKILL.md，非空时仍返回 ErrNotEmpty。
func TestDelete_NestedSkillManifestNotRecursive(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	mustWriteFile(t, home, "agents/a/skills/s/sub/SKILL.md", "---\nname: sub\n---\n")
	if err := svc.Delete("agents/a/skills/s/sub"); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("五段路径应 ErrNotEmpty, got %v", err)
	}
	mustExist(t, home, "agents/a/skills/s/sub/SKILL.md")
}

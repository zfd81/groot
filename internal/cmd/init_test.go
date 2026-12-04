package cmd

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zfd81/groot/internal/config"
)

func TestParseInitFlags(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		wantError bool
		errMsg    string
	}{
		{
			name:      "default values",
			args:      []string{},
			wantError: false,
		},
		{
			name:      "unknown flag",
			args:      []string{"--invalid"},
			wantError: true,
			errMsg:    "unknown flag: --invalid",
		},
		{
			name:      "unexpected argument",
			args:      []string{"unexpected"},
			wantError: true,
			errMsg:    "unexpected argument: unexpected",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseInitFlags(tt.args)

			if tt.wantError {
				if err == nil {
					t.Errorf("expected error but got nil")
				} else if err.Error() != tt.errMsg {
					t.Errorf("expected error '%s' but got '%s'", tt.errMsg, err.Error())
				}
				return
			}

			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
		})
	}
}

func TestGetDefaultHome(t *testing.T) {
	// Test that GROOT_HOME env var is used as default
	os.Setenv("GROOT_HOME", "/custom/groot")
	defer os.Unsetenv("GROOT_HOME")

	homeDir := GetDefaultHome()

	if homeDir != "/custom/groot" {
		t.Errorf("expected HomeDir '/custom/groot' but got '%s'", homeDir)
	}
}

// 旧布局的条目名。拆开拼接，避免仓库检索旧名时命中测试代码。
const (
	legacyGuideFile = "GROOT" + ".md"
	legacyAgentsDir = "sub" + "agents"
)

func TestRunInit(t *testing.T) {
	// 创建临时测试目录
	tmpDir := t.TempDir()
	homeDir := filepath.Join(tmpDir, "test_groot")

	err := RunInit(homeDir)
	if err != nil {
		t.Fatalf("RunInit failed: %v", err)
	}

	// 检查配置文件创建：init 只产出 bootstrap.yaml
	bootstrapPath := filepath.Join(homeDir, config.BootstrapFileName)
	stat, err := os.Stat(bootstrapPath)
	if err != nil {
		t.Fatalf("stat bootstrap.yaml: %v", err)
	}
	// bootstrap.yaml 可能承载数据库凭据，权限要求 0600（仅当前用户可读写）
	if perm := stat.Mode().Perm(); perm != 0o600 {
		t.Errorf("bootstrap.yaml 权限 = %o, want 0600（可能承载数据库凭据应私密）", perm)
	}

	// 模板应可被 LoadBootstrap 加载，且全注释模板等价于缺省配置
	b, err := config.LoadBootstrap(homeDir)
	if err != nil {
		t.Fatalf("LoadBootstrap: %v", err)
	}
	if b.Server.Port != 8080 {
		t.Errorf("Server.Port = %d, want 8080（全注释模板应得到缺省值）", b.Server.Port)
	}
}

// TestRunInit_CreatesUnifiedLayout 验证 init 产出统一布局：
// agents/groot/{agent.md, mcp/, skills/}、logs/ 与 bootstrap.yaml，
// 且不产出旧布局的根指导文件与根资源目录。
func TestRunInit_CreatesUnifiedLayout(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	if err := RunInit(home); err != nil {
		t.Fatalf("RunInit: %v", err)
	}

	for _, dir := range []string{"agents/groot", "agents/groot/mcp", "agents/groot/skills", "logs"} {
		info, err := os.Stat(filepath.Join(home, dir))
		if err != nil || !info.IsDir() {
			t.Errorf("目录 %s 应已创建, err=%v", dir, err)
		}
	}
	info, err := os.Stat(filepath.Join(home, "agents/groot/agent.md"))
	if err != nil {
		t.Fatalf("agents/groot/agent.md 未创建: %v", err)
	}
	if !info.Mode().IsRegular() || info.Size() != 0 {
		t.Errorf("agents/groot/agent.md 应为空的普通文件, mode=%v size=%d", info.Mode(), info.Size())
	}
	if _, err := os.Stat(filepath.Join(home, config.BootstrapFileName)); err != nil {
		t.Errorf("bootstrap.yaml 未创建: %v", err)
	}

	for _, legacy := range []string{legacyGuideFile, "skills", "mcp", legacyAgentsDir} {
		if _, err := os.Lstat(filepath.Join(home, legacy)); !os.IsNotExist(err) {
			t.Errorf("init 不应创建旧布局条目 %s, err=%v", legacy, err)
		}
	}
}

// TestRunInit_DoesNotOverwriteExistingAgentMd 验证已有的 agents/groot/agent.md 不被覆盖。
func TestRunInit_DoesNotOverwriteExistingAgentMd(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "agents", "groot"), 0755); err != nil {
		t.Fatal(err)
	}
	custom := "---\ndescription: mine\n---\n请别覆盖我。\n"
	mdPath := filepath.Join(home, "agents", "groot", "agent.md")
	if err := os.WriteFile(mdPath, []byte(custom), 0644); err != nil {
		t.Fatal(err)
	}

	if err := RunInit(home); err != nil {
		t.Fatalf("RunInit failed: %v", err)
	}

	data, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != custom {
		t.Errorf("已有的 agent.md 被覆盖\n期望:\n%s\n实际:\n%s", custom, string(data))
	}
	// 其余缺失的条目照常补齐
	for _, dir := range []string{"agents/groot/mcp", "agents/groot/skills", "logs"} {
		if info, err := os.Stat(filepath.Join(home, dir)); err != nil || !info.IsDir() {
			t.Errorf("目录 %s 应已补建, err=%v", dir, err)
		}
	}
}

// TestRunInit_LeavesLegacyLayoutUntouched 验证 init 不做迁移：
// 旧布局的根指导文件与根资源目录原样保留，内容不被读取进新布局。
func TestRunInit_LeavesLegacyLayoutUntouched(t *testing.T) {
	home := t.TempDir()
	legacyContent := "old rules\n"
	if err := os.WriteFile(filepath.Join(home, legacyGuideFile), []byte(legacyContent), 0644); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"skills/s/SKILL.md", "mcp/x.json", legacyAgentsDir + "/a/agent.md"} {
		p := filepath.Join(home, f)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("keep"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	if err := RunInit(home); err != nil {
		t.Fatalf("RunInit: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(home, legacyGuideFile))
	if err != nil || string(data) != legacyContent {
		t.Errorf("旧指导文件应原样保留, got %q, %v", data, err)
	}
	for _, f := range []string{"skills/s/SKILL.md", "mcp/x.json", legacyAgentsDir + "/a/agent.md"} {
		data, err := os.ReadFile(filepath.Join(home, f))
		if err != nil || string(data) != "keep" {
			t.Errorf("旧布局文件 %s 应原样保留, got %q, %v", f, data, err)
		}
	}
	info, err := os.Stat(filepath.Join(home, "agents/groot/agent.md"))
	if err != nil || info.Size() != 0 {
		t.Errorf("新建的 agent.md 应为空文件（不迁移旧内容）, err=%v", err)
	}
	if _, err := os.Lstat(filepath.Join(home, "agents", "a")); !os.IsNotExist(err) {
		t.Errorf("旧布局的 Agent 不应被迁移到 agents/, err=%v", err)
	}
}

func TestRunInitExistingDirectory(t *testing.T) {
	tmpDir := t.TempDir()
	homeDir := filepath.Join(tmpDir, "existing_groot")

	// 预创建目录
	os.MkdirAll(filepath.Join(homeDir, "agents", "groot", "skills"), 0755)
	os.MkdirAll(filepath.Join(homeDir, "logs"), 0755)

	err := RunInit(homeDir)
	if err != nil {
		t.Fatalf("RunInit failed: %v", err)
	}

	// 检查所有目录仍存在
	expectedDirs := []string{"agents/groot", "agents/groot/mcp", "agents/groot/skills", "logs"}
	for _, dir := range expectedDirs {
		path := filepath.Join(homeDir, dir)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Errorf("目录 %s 不存在", dir)
		}
	}
}

// TestRunInit_PreservesExistingBootstrap 已存在的 bootstrap.yaml 不被覆盖
func TestRunInit_PreservesExistingBootstrap(t *testing.T) {
	home := t.TempDir()
	custom := "server:\n  port: 9999\n"
	p := filepath.Join(home, config.BootstrapFileName)
	if err := os.WriteFile(p, []byte(custom), 0600); err != nil {
		t.Fatalf("预置文件: %v", err)
	}
	if err := RunInit(home); err != nil {
		t.Fatalf("RunInit: %v", err)
	}
	data, _ := os.ReadFile(p)
	if string(data) != custom {
		t.Errorf("用户自定义 bootstrap.yaml 被覆盖:\n%s", data)
	}
}

// TestRunInit_NoLegacyFiles init 不再产出老配置文件
func TestRunInit_NoLegacyFiles(t *testing.T) {
	home := t.TempDir()
	if err := RunInit(home); err != nil {
		t.Fatalf("RunInit: %v", err)
	}
	for _, legacy := range []string{"config.yaml", "env.yaml"} {
		if _, err := os.Stat(filepath.Join(home, legacy)); !os.IsNotExist(err) {
			t.Errorf("init 不应生成 %s", legacy)
		}
	}
}

// TestRunInit_NoPluginsLayout 验证 groot init 不再创建 plugins/ 布局，
// Python 插件布局改由 `groot plugins init` 负责。
func TestRunInit_NoPluginsLayout(t *testing.T) {
	home := t.TempDir()

	if err := RunInit(home); err != nil {
		t.Fatalf("RunInit() error = %v", err)
	}

	pluginsDir := filepath.Join(home, "plugins")
	if _, err := os.Stat(pluginsDir); err == nil {
		t.Errorf("init 不应创建 plugins 目录，但该目录已存在: %s", pluginsDir)
	} else if !os.IsNotExist(err) {
		t.Errorf("检查 plugins 目录失败（既非存在也非不存在）: %v", err)
	}
}

// TestRunInit_NextStepsPointToGrootAgentMd 验证"下一步"提示指向默认 Agent 的定义文件，
// 并说明新增 Agent 的方式。
func TestRunInit_NextStepsPointToGrootAgentMd(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	// 提示里的路径会把 $HOME 前缀缩写成 ~；把 HOME 指到别处，让期望值可以写死。
	t.Setenv("HOME", filepath.Join(t.TempDir(), "userhome"))

	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string)
	go func() {
		data, _ := io.ReadAll(r)
		done <- string(data)
	}()
	runErr := RunInit(home)
	w.Close()
	os.Stdout = orig
	out := <-done
	if runErr != nil {
		t.Fatalf("RunInit: %v", runErr)
	}

	for _, want := range []string{
		"  4. （可选）编辑 agents/groot/agent.md，填写默认 Agent 的系统提示词；在 agents/ 下新建目录并写入 agent.md 即可新增 Agent\n",
		"     vim " + home + "/agents/groot/agent.md\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("输出缺少 %q，实际输出:\n%s", want, out)
		}
	}
}

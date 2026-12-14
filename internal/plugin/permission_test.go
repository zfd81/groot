package plugin

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestMigratePermission_RenamesKeyAndKeepsComments(t *testing.T) {
	dir := t.TempDir()
	cfg := "# 全局配置\nstartup_timeout: 1m\npermission:\n  old_plugin: chat  # 旧插件\n  other: status\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MigratePermission(dir, "old_plugin", "new_plugin"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "plugin.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`new_plugin: chat +# 旧插件`).Match(got) {
		t.Errorf("权限键未迁移或注释丢失: %s", got)
	}
	if strings.Contains(string(got), "old_plugin:") {
		t.Errorf("旧键仍存在: %s", got)
	}
	if !strings.Contains(string(got), "# 全局配置") || !strings.Contains(string(got), "startup_timeout: 1m") {
		t.Errorf("无关内容或注释丢失: %s", got)
	}
	if !strings.Contains(string(got), "other: status") {
		t.Errorf("无关权限键丢失: %s", got)
	}
}

func TestMigratePermission_MalformedConfig(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("permission: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MigratePermission(dir, "a", "b"); err == nil {
		t.Error("损坏的 YAML 应返回错误")
	}
}

func TestMigratePermission_MissingFileOrKey(t *testing.T) {
	dir := t.TempDir()

	if err := MigratePermission(dir, "a", "b"); err != nil {
		t.Errorf("plugin.yaml 不存在时应返回 nil, got %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("startup_timeout: 1m\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MigratePermission(dir, "a", "b"); err != nil {
		t.Errorf("没有 permission 键时应返回 nil, got %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("permission:\n  other: chat\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MigratePermission(dir, "absent", "b"); err != nil {
		t.Errorf("permission 中没有旧键时应返回 nil, got %v", err)
	}
}

func TestMigratePermission_ExistingNewKeyWins(t *testing.T) {
	dir := t.TempDir()
	cfg := "permission:\n  old: chat\n  new: status\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MigratePermission(dir, "old", "new"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "plugin.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "old:") {
		t.Errorf("旧键应被删除: %s", got)
	}
	if !strings.Contains(string(got), "new: status") {
		t.Errorf("已存在的新键应保留原值: %s", got)
	}
}

func TestMigratePermission_SameNameKeepsKey(t *testing.T) {
	dir := t.TempDir()
	cfg := "permission:\n  same: chat\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MigratePermission(dir, "same", "same"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "plugin.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "same: chat") {
		t.Errorf("同名迁移不应删除权限键: %s", got)
	}
}

func TestRemovePermission(t *testing.T) {
	dir := t.TempDir()
	cfg := "# 全局配置\npermission:\n  doomed: chat  # 将被删除\n  keep: status\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := RemovePermission(dir, "doomed"); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(dir, "plugin.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "doomed:") {
		t.Errorf("权限键未被删除: %s", got)
	}
	if !strings.Contains(string(got), "keep: status") {
		t.Errorf("无关权限键丢失: %s", got)
	}
	if !strings.Contains(string(got), "# 全局配置") {
		t.Errorf("顶部注释丢失: %s", got)
	}
}

func TestRemovePermission_MissingFile(t *testing.T) {
	if err := RemovePermission(t.TempDir(), "absent"); err != nil {
		t.Errorf("plugin.yaml 不存在时应返回 nil, got %v", err)
	}
}

func TestPluginNameConflicts_ExceptSource(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "foo-bar"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !PluginNameConflicts(dir, "foo-bar", "") {
		t.Error("同名应冲突")
	}
	if PluginNameConflicts(dir, "foo-bar", "foo-bar") {
		t.Error("排除源自身后不应冲突")
	}
	if !PluginNameConflicts(dir, "foo_bar", "") {
		t.Error("-/_ 归一化重名应冲突")
	}
}

func TestPluginNameConflicts_MissingDir(t *testing.T) {
	if PluginNameConflicts(filepath.Join(t.TempDir(), "missing"), "foo", "") {
		t.Error("目录不存在时不应冲突")
	}
}

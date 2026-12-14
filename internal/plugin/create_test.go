package plugin

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidPluginName(t *testing.T) {
	valid := []string{"web-search", "a1", "word_count", "9-lives"}
	for _, name := range valid {
		if !ValidPluginName(name) {
			t.Errorf("ValidPluginName(%q) = false, want true", name)
		}
	}
	invalid := []string{"Web", "_x", ".x", "healthz", "a/b", "", "-word", "word count", "插件"}
	for _, name := range invalid {
		if ValidPluginName(name) {
			t.Errorf("ValidPluginName(%q) = true, want false", name)
		}
	}
}

func TestValidateNewPluginName(t *testing.T) {
	root := t.TempDir()
	mkFiles(t, root, "asr-router", "app/__init__.py", "app/main.py", "requirements.txt")
	mkFiles(t, root, "asr_router2", "app/__init__.py", "app/main.py", "requirements.txt")
	if err := os.MkdirAll(filepath.Join(root, "broken"), 0o755); err != nil { // 无效插件目录也占用名称
		t.Fatal(err)
	}

	tests := []struct{ name, in, want string }{
		{"valid", "word-count", ""},
		{"valid underscore", "word_count", ""},
		{"empty", "", "插件名不能为空"},
		{"uppercase", "WordCount", "不符合命名规则"},
		{"leading dash", "-word", "不符合命名规则"},
		{"leading underscore", "_word", "不符合命名规则"},
		{"dot", "word.count", "不符合命名规则"},
		{"space", "word count", "不符合命名规则"},
		{"slash", "a/b", "不符合命名规则"},
		{"chinese", "插件", "不符合命名规则"},
		{"reserved", "healthz", "保留名称"},
		{"exact collision", "asr-router", "与已有插件"},
		{"normalized collision", "asr-router2", "换算后相同"},
		{"invalid dir collision", "broken", "与已有插件"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateNewPluginName(root, tt.in)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("ValidateNewPluginName(%q) = %v, want nil", tt.in, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateNewPluginName(%q) = nil, want 含 %q", tt.in, tt.want)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("ValidateNewPluginName(%q) = %q, want 含 %q", tt.in, err.Error(), tt.want)
			}
		})
	}
}

func TestValidateNewPluginName_TargetExists(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "taken"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateNewPluginName(root, "taken"); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatalf("err = %v, want 已存在", err)
	}
}

func TestCreatePlugin_WritesEmbeddedTemplate(t *testing.T) {
	root := t.TempDir()
	// 磁盘上的 _template 被改动也不影响生成内容
	tampered := filepath.Join(root, "_template", "app")
	if err := os.MkdirAll(tampered, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tampered, "main.py"), []byte("# tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	paths, err := CreatePlugin(root, "word-count")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, rel := range []string{"app/__init__.py", "app/main.py", "requirements.txt"} {
		got, err := os.ReadFile(filepath.Join(root, "word-count", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		want, err := assets.ReadFile("template/_template/" + rel)
		if err != nil {
			t.Fatalf("read embedded %s: %v", rel, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s 内容与内嵌模板不一致", rel)
		}
	}
	if len(paths) != 3 {
		t.Errorf("paths = %v, want 3 项", paths)
	}
	if !filepath.IsAbs(paths[0]) {
		t.Errorf("paths[0] = %q, want 绝对路径", paths[0])
	}

	plugins := Discover(root, DefaultGlobalConfig())
	if p := findPlugin(t, plugins, "word-count"); p.Invalid != "" {
		t.Errorf("Invalid = %q, want 空", p.Invalid)
	}
	assertNoTempDirs(t, root)
}

func TestCreatePlugin_ExistingTarget(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "word-count"), nil, 0o644); err != nil {
		t.Fatal(err)
	} // 普通文件占名：Discover 忽略，Validate 报「已存在」
	if _, err := CreatePlugin(root, "word-count"); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatalf("err = %v, want 已存在", err)
	}
	assertNoTempDirs(t, root)
}

// assertNoTempDirs 断言 root 下没有遗留以 . 开头的临时条目。
func assertNoTempDirs(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("读取目录 %s 失败: %v", root, err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Fatalf("遗留临时条目: %s", e.Name())
		}
	}
}

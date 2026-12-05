package cmd

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zfd81/groot/internal/plugin"
)

// failOnRead 是一读就报错的 reader，用于验证参数模式不会读取标准输入。
type failOnRead struct{ t *testing.T }

func (r failOnRead) Read([]byte) (int, error) {
	r.t.Fatal("参数模式不应读取输入")
	return 0, io.EOF
}

func TestRunPluginsCreate_InteractiveReprompts(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(plugin.PluginsDir(home), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := RunPluginsCreate(home, &PluginsCreateFlags{}, PluginsCreateOptions{
		In: strings.NewReader("BadName\nword-count\n"), Out: &out,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out.String(), "插件名无效") {
		t.Errorf("输出缺少重新提示: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(plugin.PluginsDir(home), "word-count", "app", "main.py")); err != nil {
		t.Errorf("插件骨架未创建: %v", err)
	}
	if !strings.Contains(out.String(), "共享虚拟环境 .venv 缺失") {
		t.Errorf("缺少 .venv 提示: %s", out.String())
	}
}

func TestRunPluginsCreate_CancelsOnEmptyInput(t *testing.T) {
	home := t.TempDir()
	pluginsDir := plugin.PluginsDir(home)
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := RunPluginsCreate(home, &PluginsCreateFlags{}, PluginsCreateOptions{
		In: strings.NewReader("\n"), Out: &out,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out.String(), "已取消") {
		t.Errorf("输出缺少取消提示: %s", out.String())
	}
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("取消后不应创建任何目录，实际: %v", entries)
	}
}

func TestRunPluginsCreate_CancelsOnEOF(t *testing.T) {
	home := t.TempDir()
	pluginsDir := plugin.PluginsDir(home)
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := RunPluginsCreate(home, &PluginsCreateFlags{}, PluginsCreateOptions{
		In: strings.NewReader(""), Out: &out,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out.String(), "已取消") {
		t.Errorf("输出缺少取消提示: %s", out.String())
	}
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("取消后不应创建任何目录，实际: %v", entries)
	}
}

func TestRunPluginsCreate_CancelsOnWhitespaceInput(t *testing.T) {
	home := t.TempDir()
	pluginsDir := plugin.PluginsDir(home)
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := RunPluginsCreate(home, &PluginsCreateFlags{}, PluginsCreateOptions{
		In: strings.NewReader("   \n"), Out: &out,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out.String(), "已取消") {
		t.Errorf("输出缺少取消提示: %s", out.String())
	}
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("取消后不应创建任何目录，实际: %v", entries)
	}
}

func TestRunPluginsCreate_PluginsPathIsFile(t *testing.T) {
	home := t.TempDir()
	pluginsDir := plugin.PluginsDir(home)
	if err := os.MkdirAll(filepath.Dir(pluginsDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pluginsDir, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	err := RunPluginsCreate(home, &PluginsCreateFlags{Name: "word-count"}, PluginsCreateOptions{
		Out: io.Discard,
	})
	if err == nil {
		t.Fatal("期望返回错误，实际为 nil")
	}
	if !strings.Contains(err.Error(), "不是目录") {
		t.Errorf("错误信息缺少不是目录提示: %v", err)
	}
}

func TestRunPluginsCreate_LongLineReturnsReadError(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(plugin.PluginsDir(home), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := RunPluginsCreate(home, &PluginsCreateFlags{}, PluginsCreateOptions{
		In: strings.NewReader(strings.Repeat("a", 70000) + "\n"), Out: &out,
	})
	if err == nil {
		t.Fatal("超长行应返回读取错误，实际为 nil")
	}
	if !strings.Contains(err.Error(), "读取插件名失败") {
		t.Errorf("错误信息缺少读取失败说明: %v", err)
	}
	if strings.Contains(out.String(), "已取消") {
		t.Errorf("读取错误不应当作取消: %s", out.String())
	}
}

func TestRunPluginsCreate_ArgsModeSkipsPrompt(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(plugin.PluginsDir(home), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := RunPluginsCreate(home, &PluginsCreateFlags{Name: "word-count"}, PluginsCreateOptions{
		In: failOnRead{t: t}, Out: &out,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(out.String(), "插件名: ") {
		t.Errorf("参数模式不应输出交互提示: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(plugin.PluginsDir(home), "word-count", "app", "main.py")); err != nil {
		t.Errorf("插件骨架未创建: %v", err)
	}
}

func TestRunPluginsCreate_InvalidArgReturnsError(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(plugin.PluginsDir(home), 0o755); err != nil {
		t.Fatal(err)
	}
	err := RunPluginsCreate(home, &PluginsCreateFlags{Name: "BadName"}, PluginsCreateOptions{
		Out: io.Discard,
	})
	if err == nil {
		t.Fatal("期望返回错误，实际为 nil")
	}
	if !strings.Contains(err.Error(), "不符合命名规则") {
		t.Errorf("错误信息缺少命名规则说明: %v", err)
	}
}

func TestRunPluginsCreate_MissingPluginsDir(t *testing.T) {
	home := t.TempDir()
	err := RunPluginsCreate(home, &PluginsCreateFlags{Name: "word-count"}, PluginsCreateOptions{
		Out: io.Discard,
	})
	if err == nil {
		t.Fatal("期望返回错误，实际为 nil")
	}
	if !strings.Contains(err.Error(), "groot plugins init") {
		t.Errorf("错误信息缺少 init 提示: %v", err)
	}
	if _, statErr := os.Stat(plugin.PluginsDir(home)); !os.IsNotExist(statErr) {
		t.Errorf("不应创建 plugins 目录: %v", statErr)
	}
}

func TestRunPluginsCreate_VenvPresentNoWarning(t *testing.T) {
	home := t.TempDir()
	pluginsDir := plugin.PluginsDir(home)
	interpreter := plugin.InterpreterPath(pluginsDir)
	if err := os.MkdirAll(filepath.Dir(interpreter), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(interpreter, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := RunPluginsCreate(home, &PluginsCreateFlags{Name: "word-count"}, PluginsCreateOptions{
		In: failOnRead{t: t}, Out: &out,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(out.String(), "共享虚拟环境 .venv 缺失") {
		t.Errorf("虚拟环境存在时不应告警: %s", out.String())
	}
}

func TestParsePluginsCreateFlags_Name(t *testing.T) {
	flags, err := ParsePluginsCreateFlags([]string{"word-count"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if flags.Name != "word-count" {
		t.Errorf("Name = %q, 期望 word-count", flags.Name)
	}
}

func TestParsePluginsCreateFlags_UnknownFlag(t *testing.T) {
	if _, err := ParsePluginsCreateFlags([]string{"--nope"}); err == nil {
		t.Fatal("期望未知 flag 报错，实际为 nil")
	}
}

func TestParsePluginsCreateFlags_EmptyName(t *testing.T) {
	if _, err := ParsePluginsCreateFlags([]string{""}); err == nil {
		t.Fatal("空字符串位置参数应报错，实际为 nil")
	} else if !strings.Contains(err.Error(), "插件名不能为空") {
		t.Errorf("错误信息缺少空名提示: %v", err)
	}
}

func TestParsePluginsCreateFlags_TooManyArgs(t *testing.T) {
	if _, err := ParsePluginsCreateFlags([]string{"a", "b"}); err == nil {
		t.Fatal("期望多余参数报错，实际为 nil")
	}
}

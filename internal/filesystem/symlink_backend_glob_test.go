package filesystem

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	einofs "github.com/cloudwego/eino/adk/filesystem"
)

// TestSymlinkBackend_GlobInfo_MissingDirIsEmpty 验证被扫描的目录不存在时返回空结果而不是错误：
// 目录不存在即其中没有任何条目。
func TestSymlinkBackend_GlobInfo_MissingDirIsEmpty(t *testing.T) {
	b := NewSymlinkBackend(nil)
	missing := filepath.Join(t.TempDir(), "skills")

	files, err := b.GlobInfo(context.Background(), &einofs.GlobInfoRequest{Pattern: "*/SKILL.md", Path: missing})
	if err != nil {
		t.Fatalf("GlobInfo on a missing dir: error = %v, want nil", err)
	}
	if len(files) != 0 {
		t.Errorf("GlobInfo on a missing dir returned %d entries, want 0", len(files))
	}
}

// TestSymlinkBackend_GlobInfo_NotADirStillFails 验证"不存在"以外的错误照常返回：
// 被扫描的路径是普通文件时 GlobInfo 报错。
func TestSymlinkBackend_GlobInfo_NotADirStillFails(t *testing.T) {
	b := NewSymlinkBackend(nil)
	file := filepath.Join(t.TempDir(), "skills")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := b.GlobInfo(context.Background(), &einofs.GlobInfoRequest{Pattern: "*/SKILL.md", Path: file}); err == nil {
		t.Error("GlobInfo on a regular file: error = nil, want an error")
	}
}

// TestSymlinkBackend_GlobInfo_ListsExistingDir 验证目录存在时照常列出匹配的条目。
func TestSymlinkBackend_GlobInfo_ListsExistingDir(t *testing.T) {
	b := NewSymlinkBackend(nil)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "weather"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "weather", "SKILL.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	files, err := b.GlobInfo(context.Background(), &einofs.GlobInfoRequest{Pattern: "*/SKILL.md", Path: dir})
	if err != nil {
		t.Fatalf("GlobInfo: %v", err)
	}
	if len(files) != 1 || files[0].Path != "weather/SKILL.md" {
		t.Errorf("GlobInfo = %+v, want [weather/SKILL.md]", files)
	}
}

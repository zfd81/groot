package handler

import (
	"os"
	"strconv"
	"testing"

	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/mcp"
)

func TestDatabaseType(t *testing.T) {
	cases := []struct {
		name string
		cfg  *config.DatabaseConfig
		want string
	}{
		{"nil 配置默认 sqlite", nil, "sqlite"},
		{"空 driver 默认 sqlite", &config.DatabaseConfig{}, "sqlite"},
		{"sqlite", &config.DatabaseConfig{Driver: "sqlite"}, "sqlite"},
		{"mysql", &config.DatabaseConfig{Driver: "mysql"}, "mysql"},
		{"postgres", &config.DatabaseConfig{Driver: "postgres"}, "postgres"},
		{"未知 driver 回落 sqlite", &config.DatabaseConfig{Driver: "oracle"}, "sqlite"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := databaseType(c.cfg); got != c.want {
				t.Errorf("databaseType(%+v) = %q, want %q", c.cfg, got, c.want)
			}
		})
	}
}

func TestEnvironmentInfo(t *testing.T) {
	h := &HealthHandler{
		config:      config.Config{Logging: config.LoggingConfig{File: config.LogFileConfig{Directory: "/var/log/groot"}}},
		homeDir:     "/home/x/.groot",
		processMode: "supervised",
	}
	info := h.environmentInfo()
	if info["home_dir"] != "/home/x/.groot" {
		t.Errorf("home_dir = %q", info["home_dir"])
	}
	if info["log_dir"] != "/var/log/groot" {
		t.Errorf("log_dir = %q", info["log_dir"])
	}
	if info["database"] != "sqlite" {
		t.Errorf("database = %q, want sqlite（配置缺省）", info["database"])
	}
	if info["process_mode"] != "supervised" {
		t.Errorf("process_mode = %q", info["process_mode"])
	}
	if info["pid"] != strconv.Itoa(os.Getpid()) {
		t.Errorf("pid = %q, want %d", info["pid"], os.Getpid())
	}
}

func TestMCPHealthInfos(t *testing.T) {
	infos := []mcp.MCPInfo{
		{Name: "fs", Type: mcp.MCPTypeStdio, Description: "文件操作", IsActive: true, ToolCount: 2,
			MissingTools: []string{"write_filee"}},
		{Name: "ok", Type: mcp.MCPTypeSSE, IsActive: true, ToolCount: 3},
		{Name: "broken", Type: mcp.MCPTypeStdio, IsActive: true, Error: "connection refused"},
	}
	got := mcpHealthInfos(infos, logger.NewNop())
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}

	if v, ok := got[0]["missing_tools"]; !ok {
		t.Fatal("fs: missing_tools absent")
	} else if list, ok := v.([]string); !ok || len(list) != 1 || list[0] != "write_filee" {
		t.Fatalf("fs: missing_tools = %#v", v)
	}
	if got[0]["tools_count"] != 2 {
		t.Errorf("fs: tools_count = %v, want 2", got[0]["tools_count"])
	}

	if _, ok := got[1]["missing_tools"]; ok {
		t.Error("ok: missing_tools should be omitted when empty")
	}
	if _, ok := got[2]["missing_tools"]; ok {
		t.Error("broken: missing_tools should be omitted when discovery failed")
	}
	if got[2]["error"] != "connection refused" {
		t.Errorf("broken: error = %v", got[2]["error"])
	}
}

package mcp

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/zfd81/groot/internal/logger"
)

// fakeStdioEnv 标记当前进程是测试用的假 MCP Server。设置后 TestMain 不跑测试，
// 直接在 stdio 上提供工具，供其它用例通过子进程连接。
const fakeStdioEnv = "GROOT_MCP_FAKE_STDIO"

// fakeStdioTools 是假 Server 报告的工具清单。
var fakeStdioTools = []string{"read_file", "write_file", "delete_file", "list_dir"}

func TestMain(m *testing.M) {
	if os.Getenv(fakeStdioEnv) == "1" {
		if err := server.ServeStdio(newFakeEchoServer("groot-fake-stdio", fakeStdioTools...)); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// newFakeEchoServer 创建一个对每个工具都返回 "called <name>" 的 MCP Server。
func newFakeEchoServer(name string, tools ...string) *server.MCPServer {
	srv := server.NewMCPServer(name, "1.0.0")
	for _, toolName := range tools {
		srv.AddTool(mcp.NewTool(toolName), func(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return mcp.NewToolResultText("called " + toolName), nil
		})
	}
	return srv
}

// testBinary 返回当前测试二进制的绝对路径。
func testBinary(t *testing.T) string {
	t.Helper()
	self, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatalf("resolve test binary: %v", err)
	}
	return self
}

// writeStdioConfig 写入一份指向当前测试二进制（以假 Server 模式启动）的配置。
// extra 是追加到 JSON 对象末尾的字段片段，例如 `,"tools":[{"name":"read_file"}]`。
// active=false 时仍保留 args/env，使守卫回归时子进程只运行假 Server、不会递归执行测试。
func writeStdioConfig(t *testing.T, active bool, extra string) string {
	t.Helper()
	body := fmt.Sprintf(
		`{"name":"fake","type":"stdio","description":"fake","isActive":%t,"command":%q,"args":["-test.run=^$"],"env":{%q:"1"}%s}`,
		active, testBinary(t), fakeStdioEnv, extra,
	)
	path := filepath.Join(t.TempDir(), "fake.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func loadManager(t *testing.T, path string) *Manager {
	t.Helper()
	m := NewManager(logger.NewNop())
	t.Cleanup(m.Close)
	if err := m.Load(path); err != nil {
		t.Fatalf("Load(%s): %v", path, err)
	}
	return m
}

func registeredToolNames(m *Manager) []string {
	names := make([]string, 0, m.ToolCount())
	for _, info := range m.ListTools() {
		names = append(names, info.Name)
	}
	sort.Strings(names)
	return names
}

func invokableTool(t *testing.T, m *Manager, name string) tool.InvokableTool {
	t.Helper()
	for _, bt := range m.GetTools() {
		info, err := bt.Info(context.Background())
		if err != nil || info == nil || info.Name != name {
			continue
		}
		invokable, ok := bt.(tool.InvokableTool)
		if !ok {
			t.Fatalf("%s 未实现 tool.InvokableTool", name)
		}
		return invokable
	}
	return nil
}

func assertNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

// TestManager_Load_StdioAllowlistAndMissing 覆盖 stdio 连接下白名单的三种取值、
// 精确匹配、去重，以及缺失工具的记录与真实调用能力。
func TestManager_Load_StdioAllowlistAndMissing(t *testing.T) {
	cases := []struct {
		name        string
		extra       string
		wantTools   []string
		wantMissing []string
		forbidden   []string
	}{
		{"不配置放行全部", ``, []string{"delete_file", "list_dir", "read_file", "write_file"}, nil, nil},
		{"白名单子集", `,"tools":[{"name":"read_file"}]`, []string{"read_file"}, nil, []string{"delete_file", "write_file", "list_dir"}},
		{"空数组放行全部", `,"tools":[]`, []string{"delete_file", "list_dir", "read_file", "write_file"}, nil, nil},
		{"拼错大小写与重复项", `,"tools":[{"name":"read_file"},{"name":"write_filee"},{"name":"READ_FILE"},{"name":"write_filee"}]`, []string{"read_file"}, []string{"write_filee", "READ_FILE"}, []string{"delete_file", "write_file", "list_dir"}},
		{"全部缺失", `,"tools":[{"name":"nope1"},{"name":"nope2"}]`, nil, []string{"nope1", "nope2"}, []string{"read_file", "write_file", "delete_file", "list_dir"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := loadManager(t, writeStdioConfig(t, true, c.extra))

			assertNames(t, "注册的工具", registeredToolNames(m), c.wantTools)
			infos := m.ListWithToolCount()
			if len(infos) != 1 {
				t.Fatalf("MCP 条目数 = %d, want 1", len(infos))
			}
			assertNames(t, "missing_tools", infos[0].MissingTools, c.wantMissing)
			if infos[0].ToolCount != len(c.wantTools) {
				t.Fatalf("tools_count = %d, want %d", infos[0].ToolCount, len(c.wantTools))
			}
			if len(m.GetTools()) != len(c.wantTools) {
				t.Fatalf("eino 工具数 = %d, want %d", len(m.GetTools()), len(c.wantTools))
			}

			if len(c.wantTools) > 0 {
				invokable := invokableTool(t, m, c.wantTools[0])
				if invokable == nil {
					t.Fatalf("放行的工具 %s 不在工具集中", c.wantTools[0])
				}
				out, err := invokable.InvokableRun(context.Background(), "{}")
				if err != nil || out == "" {
					t.Fatalf("调用 %s: out=%q err=%v", c.wantTools[0], out, err)
				}
			}
			for _, name := range c.forbidden {
				if invokableTool(t, m, name) != nil {
					t.Fatalf("未放行的工具 %s 不应被注册", name)
				}
			}
		})
	}
}

// TestManager_Load_InactiveAndDiscoveryFailure 验证未激活的 MCP 完全不注册，
// 以及发现失败时只记录 error、不误报缺失工具。
func TestManager_Load_InactiveAndDiscoveryFailure(t *testing.T) {
	t.Run("未激活", func(t *testing.T) {
		m := loadManager(t, writeStdioConfig(t, false, ""))
		if m.Count() != 0 || m.ToolCount() != 0 || len(m.ListWithToolCount()) != 0 || len(m.GetTools()) != 0 {
			t.Fatalf("未激活的 MCP 不应注册：mcp=%d tools=%d", m.Count(), m.ToolCount())
		}
	})

	t.Run("发现失败", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "bad.json")
		body := `{"name":"bad","type":"stdio","isActive":true,"command":"/nonexistent/groot-test-binary","tools":[{"name":"read_file"},{"name":"typo"}]}`
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		m := loadManager(t, path)
		infos := m.ListWithToolCount()
		if len(infos) != 1 {
			t.Fatalf("MCP 条目数 = %d, want 1", len(infos))
		}
		if infos[0].Error == "" {
			t.Fatal("发现失败应记录 error")
		}
		if infos[0].ToolCount != 0 || len(infos[0].MissingTools) != 0 {
			t.Fatalf("发现失败不应误报缺失工具：%+v", infos[0])
		}
		if len(m.GetTools()) != 0 {
			t.Fatalf("发现失败不应注册工具：%d", len(m.GetTools()))
		}
	})
}

// TestManager_LoadAll_DuplicateToolNamesLaterWins 验证同名工具只保留后加载者，
// 未冲突的工具仍保留。
func TestManager_LoadAll_DuplicateToolNamesLaterWins(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(logger.NewNop())
	t.Cleanup(m.Close)
	for file, body := range map[string]string{
		"a.json": fmt.Sprintf(`{"name":"first","type":"stdio","isActive":true,"command":%q,"args":["-test.run=^$"],"env":{%q:"1"},"tools":[{"name":"read_file"},{"name":"delete_file"}]}`, testBinary(t), fakeStdioEnv),
		"b.json": fmt.Sprintf(`{"name":"second","type":"stdio","isActive":true,"command":%q,"args":["-test.run=^$"],"env":{%q:"1"},"tools":[{"name":"read_file"}]}`, testBinary(t), fakeStdioEnv),
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.LoadAll(dir); err != nil {
		t.Fatal(err)
	}
	info, ok := m.GetTool("read_file")
	if !ok {
		t.Fatal("read_file 未注册")
	}
	if info.MCP != "second" {
		t.Fatalf("read_file 归属 = %s, want second", info.MCP)
	}
	assertNames(t, "注册的工具", registeredToolNames(m), []string{"delete_file", "read_file"})
	if len(m.GetTools()) != 2 {
		t.Fatalf("eino 工具数 = %d, want 2", len(m.GetTools()))
	}
}

// TestManager_Unregister_ReleasesResources 验证注销后工具、客户端与缺失记录全部清除。
func TestManager_Unregister_ReleasesResources(t *testing.T) {
	m := loadManager(t, writeStdioConfig(t, true, `,"tools":[{"name":"read_file"},{"name":"typo"}]`))
	if m.Count() != 1 || len(m.GetTools()) != 1 {
		t.Fatalf("注销前：mcp=%d eino=%d", m.Count(), len(m.GetTools()))
	}

	m.Unregister("fake")

	if m.Count() != 0 || m.ToolCount() != 0 || len(m.GetTools()) != 0 || len(m.ListWithToolCount()) != 0 {
		t.Fatalf("注销后仍有残留：mcp=%d tools=%d eino=%d", m.Count(), m.ToolCount(), len(m.GetTools()))
	}
	if _, ok := m.missingTools["fake"]; ok {
		t.Fatal("注销后 missingTools 未清除")
	}
	if len(m.clients) != 0 {
		t.Fatalf("注销后客户端未移除：%d", len(m.clients))
	}
}

// TestManager_Load_RemoteTransportsAllowlist 验证 sse 与 streamable_http 两种
// 远程传输同样受白名单约束，并记录缺失工具。
func TestManager_Load_RemoteTransportsAllowlist(t *testing.T) {
	cases := []struct {
		name   string
		tp     MCPType
		urlSfx string
		newSrv func(*server.MCPServer) *httptest.Server
	}{
		{"sse", MCPTypeSSE, "/sse", func(s *server.MCPServer) *httptest.Server { return httptest.NewServer(server.NewSSEServer(s)) }},
		{"streamable_http", MCPTypeStreamableHTTP, "/mcp", func(s *server.MCPServer) *httptest.Server {
			return httptest.NewServer(server.NewStreamableHTTPServer(s))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ts := c.newSrv(newFakeEchoServer("groot-fake-"+c.name, fakeStdioTools...))
			defer ts.Close()

			// Manager 必须先于 httptest.Server 关闭：SSE 客户端持有长连接，
			// 先关 Server 会让 Close 等待该连接。defer 顺序在此保证先后关系。
			m := NewManager(logger.NewNop())
			defer m.Close()

			body := fmt.Sprintf(
				`{"name":%q,"type":%q,"isActive":true,"baseUrl":%q,"tools":[{"name":"read_file"},{"name":"delete_filee"}]}`,
				c.name, c.tp, ts.URL+c.urlSfx,
			)
			path := filepath.Join(t.TempDir(), "remote.json")
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := m.Load(path); err != nil {
				t.Fatal(err)
			}
			if msg := m.GetError(c.name); msg != "" {
				t.Fatalf("发现失败：%s", msg)
			}
			assertNames(t, "注册的工具", registeredToolNames(m), []string{"read_file"})
			infos := m.ListWithToolCount()
			if len(infos) != 1 {
				t.Fatalf("MCP 条目数 = %d, want 1", len(infos))
			}
			assertNames(t, "missing_tools", infos[0].MissingTools, []string{"delete_filee"})

			invokable := invokableTool(t, m, "read_file")
			if invokable == nil {
				t.Fatal("read_file 不在工具集中")
			}
			if out, err := invokable.InvokableRun(context.Background(), "{}"); err != nil || out == "" {
				t.Fatalf("调用 read_file: out=%q err=%v", out, err)
			}
			if invokableTool(t, m, "write_file") != nil {
				t.Fatal("未放行的 write_file 不应被注册")
			}
		})
	}
}

// TestManager_Load_StdioInvokeThroughOwnAdapter 验证自建适配器与真实 MCP Server
// 互通：加载 stdio echo Server 后，取到的工具可以成功调用并返回非空结果。
func TestManager_Load_StdioInvokeThroughOwnAdapter(t *testing.T) {
	m := loadManager(t, writeStdioConfig(t, true, `,"tools":[{"name":"read_file"}]`))

	invokable := invokableTool(t, m, "read_file")
	if invokable == nil {
		t.Fatal("read_file 不在工具集中")
	}
	out, err := invokable.InvokableRun(context.Background(), "{}")
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if out == "" {
		t.Fatal("InvokableRun 返回空结果")
	}
	if !strings.Contains(out, "called read_file") {
		t.Fatalf("结果 = %q, want 包含 called read_file", out)
	}
}

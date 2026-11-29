package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// TestManager_LoadStreamableHTTP_SendsHeadersOnToolCall 验证 streamable_http
// 类型的 MCP 在工具调用时会携带配置里的自定义请求头。
func TestManager_LoadStreamableHTTP_SendsHeadersOnToolCall(t *testing.T) {
	srv := newHeaderTestServer()
	ts := httptest.NewServer(server.NewStreamableHTTPServer(srv))
	defer ts.Close()

	assertHeaderForwardedOnToolCall(t, MCPConfig{
		Name:     "header-streamable",
		Type:     MCPTypeStreamableHTTP,
		IsActive: true,
		BaseURL:  ts.URL + "/mcp",
		Headers:  map[string]string{"X-Groot-Test": "smoke"},
	})
}

// TestManager_LoadSSE_SendsHeadersOnToolCall 验证 sse 类型的 MCP 在工具调用时
// 会携带配置里的自定义请求头。
func TestManager_LoadSSE_SendsHeadersOnToolCall(t *testing.T) {
	srv := newHeaderTestServer()
	ts := httptest.NewServer(server.NewSSEServer(srv))
	defer ts.Close()

	assertHeaderForwardedOnToolCall(t, MCPConfig{
		Name:     "header-sse",
		Type:     MCPTypeSSE,
		IsActive: true,
		BaseURL:  ts.URL + "/sse",
		Headers:  map[string]string{"X-Groot-Test": "smoke"},
	})
}

// newHeaderTestServer 建一个暴露 whoami 工具的 MCP 服务端，whoami 把请求头
// X-Groot-Test 的值当作结果文本返回，便于测试断言请求头是否到达服务端。
func newHeaderTestServer() *server.MCPServer {
	srv := server.NewMCPServer("header-test", "1.0.0")
	srv.AddTool(mcp.NewTool("whoami"), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText(req.Header.Get("X-Groot-Test")), nil
	})
	return srv
}

// assertHeaderForwardedOnToolCall 加载配置并调用 whoami 工具，断言返回文本
// 含有 smoke。
func assertHeaderForwardedOnToolCall(t *testing.T, cfg MCPConfig) {
	t.Helper()

	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	configPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(configPath, data, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	mgr := newTestManager()
	defer mgr.Close()

	if err := mgr.Load(configPath); err != nil {
		t.Fatalf("load config: %v", err)
	}
	if msg := mgr.GetError(cfg.Name); msg != "" {
		t.Fatalf("discovery error: %s", msg)
	}

	var target tool.InvokableTool
	for _, bt := range mgr.GetTools() {
		info, err := bt.Info(context.Background())
		if err != nil {
			t.Fatalf("get tool info: %v", err)
		}
		if info == nil || info.Name != "whoami" {
			continue
		}
		invokable, ok := bt.(tool.InvokableTool)
		if !ok {
			t.Fatalf("tool whoami does not implement tool.InvokableTool")
		}
		target = invokable
		break
	}
	if target == nil {
		t.Fatalf("tool whoami not found among loaded tools")
	}

	out, err := target.InvokableRun(context.Background(), "{}")
	if err != nil {
		t.Fatalf("invoke whoami: %v", err)
	}
	if !strings.Contains(out, "smoke") {
		t.Fatalf("expected tool result to contain %q, got %q", "smoke", out)
	}
}

// TestStartSSEClient_TimesOutWithoutHeaders 验证服务端接受 TCP 连接后不发送
// 响应头时，startSSEClient 会在超时后返回错误并关闭客户端，而不是无限等待。
// 传输层 endpointTimeout 只在收到响应头之后才生效，初始连接与响应头等待
// 需要由 startSSEClient 的计时器兜底。
func TestStartSSEClient_TimesOutWithoutHeaders(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 接受连接但不写响应头，直到客户端关闭请求。
		<-r.Context().Done()
	}))
	defer ts.Close()

	cli, err := client.NewSSEMCPClient(ts.URL + "/sse")
	if err != nil {
		t.Fatalf("create SSE client: %v", err)
	}

	mgr := newTestManager()
	start := time.Now()
	err = mgr.startSSEClient(context.Background(), cli, 200*time.Millisecond)
	elapsed := time.Since(start)

	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error containing %q, got %v", "timed out", err)
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("expected start to time out quickly, took %s", elapsed)
	}
}

package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/eino-contrib/jsonschema"
	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"
	"go.uber.org/zap"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/zfd81/groot/internal/logger"
)

// Manager manages all MCP configurations and tool registry
type Manager struct {
	mcps         map[string]*MCPConfig
	clients      map[string]client.MCPClient // mcp-go clients per MCP
	einoTools    map[string]tool.BaseTool    // eino tools from MCP servers
	toolInfos    map[string]*ToolInfo        // tool metadata (for API)
	errors       map[string]string           // MCP discovery errors
	missingTools map[string][]string         // 配置了但 Server 未报告的工具名 (MCP name → 名称)
	logger       *logger.Logger
	mu           sync.RWMutex
}

// NewManager creates a new MCP manager
func NewManager(log *logger.Logger) *Manager {
	return &Manager{
		mcps:         make(map[string]*MCPConfig),
		clients:      make(map[string]client.MCPClient),
		einoTools:    make(map[string]tool.BaseTool),
		toolInfos:    make(map[string]*ToolInfo),
		errors:       make(map[string]string),
		missingTools: make(map[string][]string),
		logger:       log,
	}
}

// GetTools returns all eino tools from external MCP servers for engine usage.
func (m *Manager) GetTools() []tool.BaseTool {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]tool.BaseTool, 0, len(m.einoTools))
	for _, t := range m.einoTools {
		result = append(result, t)
	}
	return result
}

// registerLocked stores MCP config and tool metadata (caller must hold m.mu.Lock)
func (m *Manager) registerLocked(config *MCPConfig, tools []ToolDefinition, discoveryError string) {
	m.mcps[config.Name] = config

	if discoveryError != "" {
		m.errors[config.Name] = discoveryError
	} else {
		delete(m.errors, config.Name)
	}

	for _, td := range tools {
		m.toolInfos[td.Name] = &ToolInfo{
			Name:        td.Name,
			Description: td.Description,
			InputSchema: td.InputSchema,
			MCP:         config.Name,
		}
	}

	if discoveryError == "" {
		if missing := missingConfiguredTools(config.Tools, tools); len(missing) > 0 {
			m.missingTools[config.Name] = missing
			m.logger.Warn("MCP 配置的工具在 Server 上不存在",
				zap.String("name", config.Name), zap.Strings("missing", missing))
		} else {
			delete(m.missingTools, config.Name)
		}
	} else {
		delete(m.missingTools, config.Name)
	}
}

// missingConfiguredTools 返回配置的 tools 中未出现在 discovered 里的名称，
// 按配置顺序去重；discovered 为空表示 Server 未报告任何工具。
func missingConfiguredTools(configured, discovered []ToolDefinition) []string {
	if len(configured) == 0 {
		return nil
	}
	have := make(map[string]struct{}, len(discovered))
	for _, t := range discovered {
		have[t.Name] = struct{}{}
	}
	seen := make(map[string]struct{}, len(configured))
	var missing []string
	for _, t := range configured {
		if _, ok := have[t.Name]; ok {
			continue
		}
		if _, dup := seen[t.Name]; dup {
			continue
		}
		seen[t.Name] = struct{}{}
		missing = append(missing, t.Name)
	}
	return missing
}

// Register adds an MCP configuration with tools
func (m *Manager) Register(config *MCPConfig, tools []ToolDefinition, discoveryError string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.registerLocked(config, tools, discoveryError)
	m.logger.Info("Registered MCP tools", zap.String("name", config.Name), zap.Int("tools", len(tools)))
}

// Unregister removes an MCP configuration
func (m *Manager) Unregister(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.mcps[name]; ok {
		// Remove tools belonging to this MCP
		for toolName, info := range m.toolInfos {
			if info.MCP == name {
				delete(m.einoTools, toolName)
				delete(m.toolInfos, toolName)
			}
		}
		// Close client
		if cli, ok := m.clients[name]; ok {
			cli.Close()
			delete(m.clients, name)
		}
		delete(m.mcps, name)
		delete(m.missingTools, name)
		m.logger.Info("Unregistered MCP", zap.String("name", name))
	}
}

// Get retrieves an MCP by name
func (m *Manager) Get(name string) (*MCPConfig, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	config, ok := m.mcps[name]
	return config, ok
}

// GetTool retrieves a tool by name.
func (m *Manager) GetTool(name string) (*ToolInfo, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	tool, ok := m.toolInfos[name]
	return tool, ok
}

// List returns all registered MCPs
func (m *Manager) List() []*MCPConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]*MCPConfig, 0, len(m.mcps))
	for _, config := range m.mcps {
		result = append(result, config)
	}
	return result
}

// ListTools returns all registered tools metadata.
func (m *Manager) ListTools() []*ToolInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]*ToolInfo, 0, len(m.toolInfos))
	for _, tool := range m.toolInfos {
		result = append(result, tool)
	}
	return result
}

// MCPInfo represents MCP status with tool count
type MCPInfo struct {
	Name         string
	Type         MCPType
	Description  string
	IsActive     bool
	ToolCount    int
	Error        string
	MissingTools []string
}

// ListWithToolCount returns all MCPs with their tool counts
func (m *Manager) ListWithToolCount() []MCPInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]MCPInfo, 0, len(m.mcps))
	for _, config := range m.mcps {
		toolCount := 0
		for _, tool := range m.toolInfos {
			if tool.MCP == config.Name {
				toolCount++
			}
		}
		result = append(result, MCPInfo{
			Name:         config.Name,
			Type:         config.Type,
			Description:  config.Description,
			IsActive:     config.IsActive,
			ToolCount:    toolCount,
			Error:        m.errors[config.Name],
			MissingTools: m.missingTools[config.Name],
		})
	}
	return result
}

// GetError returns the discovery error for an MCP
func (m *Manager) GetError(name string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.errors[name]
}

// Count returns the number of registered MCPs
func (m *Manager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.mcps)
}

// ToolCount returns the number of registered tools.
func (m *Manager) ToolCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.toolInfos)
}

// LoadAll loads all MCP configs from directory
func (m *Manager) LoadAll(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	for _, entry := range entries {
		if !entry.IsDir() && filepath.Ext(entry.Name()) == ".json" {
			path := filepath.Join(dir, entry.Name())
			if err := m.Load(path); err != nil {
				m.logger.Error("Failed to load MCP config", zap.String("path", path), zap.Error(err))
			}
		}
	}

	return nil
}

// Load parses a single MCP config file, creates client, and discovers tools
// through the own adapter. Any failure is isolated to this MCP: it is recorded
// through Register and exposed by the health check, Load itself returns nil.
func (m *Manager) Load(path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	var config MCPConfig
	if err := json.Unmarshal(content, &config); err != nil {
		return fmt.Errorf("failed to parse MCP config: %w", err)
	}

	if config.Name == "" {
		return fmt.Errorf("missing required field: name")
	}

	if err := config.Validate(); err != nil {
		m.Register(&config, nil, err.Error())
		return nil
	}

	if !config.IsActive {
		m.logger.Info("Skipping inactive MCP", zap.String("name", config.Name))
		return nil
	}

	// Create client and initialize (same for both auto-discovery and name-filtered modes)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cli, err := m.createAndInitClient(ctx, &config)
	if err != nil {
		m.Register(&config, nil, err.Error())
		return nil
	}

	headers := http.Header{}
	for k, v := range expandHeaders(config.Headers) {
		headers.Set(k, v)
	}

	einoTools, toolDefs, err := m.listTools(ctx, cli, &config, headers)
	if err != nil {
		// 发现失败时客户端不会存进 m.clients，Manager.Close 无从关闭它。
		// 直接关掉，避免（尤其 SSE）留下永不释放的连接与 goroutine。
		if cerr := cli.Close(); cerr != nil {
			m.logger.Warn("Failed to close MCP client after tool discovery error",
				zap.String("name", config.Name), zap.Error(cerr))
		}
		m.Register(&config, nil, err.Error())
		return nil
	}

	// Store everything: common via registerLocked, then clients+einoTools
	m.mu.Lock()
	m.registerLocked(&config, toolDefs, "")
	m.clients[config.Name] = cli
	for i, t := range einoTools {
		m.einoTools[toolDefs[i].Name] = t
	}
	m.mu.Unlock()

	m.logger.Info("MCP loaded", zap.String("name", config.Name), zap.Int("tools", len(einoTools)))
	return nil
}

// listTools 列出 MCP Server 提供的工具，并按配置白名单过滤。
// 返回的 eino 工具与 ToolDefinition 一一对应、下标相同；
// 每个工具携带放行清单过滤后的可调用工具名，供「工具不存在」错误提示使用。
func (m *Manager) listTools(ctx context.Context, cli client.MCPClient, cfg *MCPConfig, headers http.Header) ([]tool.BaseTool, []ToolDefinition, error) {
	result, err := cli.ListTools(ctx, mcp.ListToolsRequest{Header: headers})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list MCP tools: %w", err)
	}

	var allow map[string]struct{}
	if len(cfg.Tools) > 0 {
		allow = make(map[string]struct{}, len(cfg.Tools))
		for _, t := range cfg.Tools {
			allow[t.Name] = struct{}{}
		}
	}

	tools := make([]tool.BaseTool, 0, len(result.Tools))
	defs := make([]ToolDefinition, 0, len(result.Tools))
	// 可用工具清单只包含放行的工具：tool_not_found 的提示不得泄露被配置排除的工具。
	available := make([]string, 0, len(result.Tools))
	for _, t := range result.Tools {
		if allow != nil {
			if _, ok := allow[t.Name]; !ok {
				continue
			}
		}
		available = append(available, t.Name)

		schemaJSON, err := json.Marshal(t.InputSchema)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to marshal input schema of tool %s: %w", t.Name, err)
		}
		inputSchema := &jsonschema.Schema{}
		if err := json.Unmarshal(schemaJSON, inputSchema); err != nil {
			return nil, nil, fmt.Errorf("failed to parse input schema of tool %s: %w", t.Name, err)
		}

		info := &schema.ToolInfo{
			Name:        t.Name,
			Desc:        t.Description,
			ParamsOneOf: schema.NewParamsOneOfByJSONSchema(inputSchema),
		}

		var defSchema map[string]interface{}
		if err := json.Unmarshal(schemaJSON, &defSchema); err != nil {
			return nil, nil, fmt.Errorf("failed to convert input schema of tool %s: %w", t.Name, err)
		}

		tools = append(tools, newMCPTool(t.Name, cli, cfg, info, headers, available, m.logger))
		defs = append(defs, ToolDefinition{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: defSchema,
		})
	}
	sort.Strings(available)

	return tools, defs, nil
}

// createAndInitClient creates a mcp-go client and performs initialization handshake
func (m *Manager) createAndInitClient(ctx context.Context, config *MCPConfig) (client.MCPClient, error) {
	var cli *client.Client
	var err error

	switch config.Type {
	case MCPTypeStdio:
		cli, err = m.createStdioClient(config)
	case MCPTypeSSE:
		cli, err = m.createSSEClient(ctx, config)
	case MCPTypeStreamableHTTP:
		cli, err = m.createStreamableHTTPClient(ctx, config)
	default:
		return nil, fmt.Errorf("unsupported MCP type: %s", config.Type)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to create MCP client: %w", err)
	}

	// Initialize handshake
	initReq := mcp.InitializeRequest{}
	initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	initReq.Params.ClientInfo = mcp.Implementation{
		Name:    "groot",
		Version: "1.0.0",
	}

	_, err = cli.Initialize(ctx, initReq)
	if err != nil {
		cli.Close()
		return nil, fmt.Errorf("failed to initialize MCP client: %w", err)
	}

	return cli, nil
}

// createStdioClient creates a stdio-based MCP client
func (m *Manager) createStdioClient(config *MCPConfig) (*client.Client, error) {
	expandedArgs := expandArgs(config.Args)
	env := buildEnv(config.Env)
	return client.NewStdioMCPClient(config.Command, env, expandedArgs...)
}

// createSSEClient creates an SSE-based MCP client
func (m *Manager) createSSEClient(ctx context.Context, config *MCPConfig) (*client.Client, error) {
	headers := expandHeaders(config.Headers)
	var opts []transport.ClientOption
	if len(headers) > 0 {
		opts = []transport.ClientOption{client.WithHeaders(headers)}
	}
	cli, err := client.NewSSEMCPClient(config.BaseURL, opts...)
	if err != nil {
		return nil, err
	}
	// SSE 的 Start 会建立长连接并以传入 ctx 作为流的生命周期。Load 传入的 ctx
	// 在 Load 返回时即取消，若直接用它会立刻断开 SSE 流，服务端随之删除会话，
	// 后续工具调用全部报 Invalid session ID。startSSEClient 内部使用
	// context.WithoutCancel 让连接存活到 Close，并以 sseStartTimeout 限定握手，
	// 超时或启动失败时由它负责关闭客户端。
	if err := m.startSSEClient(ctx, cli, sseStartTimeout); err != nil {
		return nil, fmt.Errorf("failed to start SSE client: %w", err)
	}
	return cli, nil
}

// sseStartTimeout 约束 SSE 客户端 Start 的握手时间。
//
// mcp-go 的 SSE 传输把 Start 的上下文当作数据流生命周期，因此启动时用
// context.WithoutCancel 去掉 Load 的取消信号与 30 秒截止时间；而传输层的
// endpointTimeout（默认 30 秒）只在收到响应头之后等待 endpoint 事件时生效，
// 初始 TCP 连接与响应头等待本身没有上限。本超时从外部兜住这段等待。
const sseStartTimeout = 30 * time.Second

// startSSEClient 在 timeout 内完成 SSE 客户端的 Start。
//
// Start 放在独立 goroutine 中执行，用计时器限时；超时或启动失败时关闭客户端：
// Close 会取消 Start 的流上下文，中断仍在进行的 HTTP 请求，因此不会遗留连接
// 或 goroutine。成功时返回 nil，由调用方保留客户端直到 Close。
func (m *Manager) startSSEClient(ctx context.Context, cli *client.Client, timeout time.Duration) error {
	streamCtx := context.WithoutCancel(ctx)
	startErr := make(chan error, 1)
	go func() {
		startErr <- cli.Start(streamCtx)
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case err := <-startErr:
		if err != nil {
			cli.Close()
			return err
		}
		return nil
	case <-timer.C:
		// Close 取消流上下文，使阻塞在 HTTP 请求中的 Start 返回。
		cli.Close()
		return fmt.Errorf("SSE client start timed out after %s", timeout)
	}
}

// createStreamableHTTPClient creates a streamable HTTP MCP client
func (m *Manager) createStreamableHTTPClient(ctx context.Context, config *MCPConfig) (*client.Client, error) {
	headers := expandHeaders(config.Headers)
	var opts []transport.StreamableHTTPCOption
	if len(headers) > 0 {
		opts = []transport.StreamableHTTPCOption{transport.WithHTTPHeaders(headers)}
	}
	cli, err := client.NewStreamableHttpClient(config.BaseURL, opts...)
	if err != nil {
		return nil, err
	}
	if err := cli.Start(ctx); err != nil {
		// 启动失败的客户端不会登记到 Manager，这里直接关闭，保持所有权一致。
		cli.Close()
		return nil, fmt.Errorf("failed to start streamable HTTP client: %w", err)
	}
	return cli, nil
}

// Close closes all MCP clients
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()

	for name, cli := range m.clients {
		if err := cli.Close(); err != nil {
			m.logger.Error("Failed to close MCP client", zap.String("name", name), zap.Error(err))
		}
	}
	m.clients = make(map[string]client.MCPClient)
}

// expandHeaders expands environment variables in header values
func expandHeaders(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return headers
	}
	result := make(map[string]string, len(headers))
	for k, v := range headers {
		result[k] = os.ExpandEnv(v)
	}
	return result
}

// expandArgs expands environment variables and home dir in args
func expandArgs(args []string) []string {
	expanded := make([]string, len(args))
	for i, arg := range args {
		s := os.ExpandEnv(arg)
		if strings.HasPrefix(s, "~") {
			homeDir, _ := os.UserHomeDir()
			s = homeDir + s[1:]
		}
		expanded[i] = s
	}
	return expanded
}

// buildEnv converts env map to []string format (merged with OS env)
func buildEnv(envMap map[string]string) []string {
	if len(envMap) == 0 {
		return nil
	}
	result := os.Environ()
	keys := make([]string, 0, len(envMap))
	for k := range envMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		result = append(result, k+"="+os.ExpandEnv(envMap[k]))
	}
	return result
}

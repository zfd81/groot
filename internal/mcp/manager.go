package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"
	"go.uber.org/zap"

	mcpp "github.com/cloudwego/eino-ext/components/tool/mcp"
	"github.com/cloudwego/eino/components/tool"

	"github.com/zfd81/groot/internal/logger"
)

// BuiltinGroupSchedule 是内置调度工具的组名：RegisterBuiltinTools 写入
// ToolInfo.MCP 的值与 SetBuiltinGate 的键都用它。
const BuiltinGroupSchedule = "schedule"

// Manager manages all MCP configurations and tool registry
type Manager struct {
	mcps         map[string]*MCPConfig
	clients      map[string]client.MCPClient // mcp-go clients per MCP
	einoTools    map[string]tool.BaseTool    // eino tools from MCP servers
	builtinTools map[string]tool.BaseTool    // built-in tools (e.g., schedule)
	toolInfos    map[string]*ToolInfo        // tool metadata (for API)
	builtinGates map[string]func() bool      // 内置工具组的可见性门控，每次取用时求值
	errors       map[string]string           // MCP discovery errors
	logger       *logger.Logger
	mu           sync.RWMutex
}

// NewManager creates a new MCP manager
func NewManager(log *logger.Logger) *Manager {
	return &Manager{
		mcps:         make(map[string]*MCPConfig),
		clients:      make(map[string]client.MCPClient),
		einoTools:    make(map[string]tool.BaseTool),
		builtinTools: make(map[string]tool.BaseTool),
		toolInfos:    make(map[string]*ToolInfo),
		builtinGates: make(map[string]func() bool),
		errors:       make(map[string]string),
		logger:       log,
	}
}

// SetBuiltinGate 给一组内置工具挂上可见性门控。group 与 RegisterBuiltinTools
// 写入 ToolInfo.MCP 的值一致（调度工具为 BuiltinGroupSchedule）。
//
// 传函数而非布尔值，是为了把「是否可用」的求值推迟到每次取工具时：
// 布尔值在挂载那一刻就被定死，改配置要重启才生效；函数则每次读到当前值，
// 于是配置表一改，下一次对话就按新值走。
//
// 未挂门控的组一律可见，因此既有内置工具不受影响。
func (m *Manager) SetBuiltinGate(group string, allow func() bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.builtinGates[group] = allow
}

// hiddenGroups 把各门控各求值一次，返回当前被挡住的组名集合。
// 求值放在锁外：门控可能读配置表，不能让 I/O 占着 Manager 的锁；
// 求值与过滤之间门控翻转属良性竞争，下一次调用即按新值走。
//
// 没有内置工具时不求值门控：Leader 降级后 UnregisterBuiltinTools 清空了
// builtinTools 但门控仍挂着，此时求值只是白读一次配置表。
func (m *Manager) hiddenGroups() map[string]struct{} {
	m.mu.RLock()
	if len(m.builtinTools) == 0 {
		m.mu.RUnlock()
		return nil
	}
	gates := make(map[string]func() bool, len(m.builtinGates))
	for g, f := range m.builtinGates {
		gates[g] = f
	}
	m.mu.RUnlock()

	hidden := make(map[string]struct{}, len(gates))
	for g, f := range gates {
		if !f() {
			hidden[g] = struct{}{}
		}
	}
	return hidden
}

// builtinHidden 判断名为 name 的内置工具是否被挡住。调用方需持有读锁。
// 只对 builtinTools 里的工具生效：MCP 工具不受门控影响，即便 MCP 名恰好与组名相同。
func (m *Manager) builtinHidden(name string, hidden map[string]struct{}) bool {
	if _, isBuiltin := m.builtinTools[name]; !isBuiltin {
		return false
	}
	info, ok := m.toolInfos[name]
	if !ok {
		return false
	}
	_, h := hidden[info.MCP]
	return h
}

// GetTools returns all eino tools (MCP + builtin) for engine usage.
// 被门控挡住的内置工具不返回给模型。
func (m *Manager) GetTools() []tool.BaseTool {
	hidden := m.hiddenGroups()

	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]tool.BaseTool, 0, len(m.einoTools)+len(m.builtinTools))
	for _, t := range m.einoTools {
		result = append(result, t)
	}
	for name, t := range m.builtinTools {
		if m.builtinHidden(name, hidden) {
			continue
		}
		result = append(result, t)
	}
	return result
}

// RegisterBuiltinTools registers built-in tools (e.g., schedule tools)
func (m *Manager) RegisterBuiltinTools(tools map[string]tool.BaseTool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for name, t := range tools {
		m.builtinTools[name] = t
		info, err := t.Info(context.Background())
		if err != nil || info == nil {
			continue
		}
		m.toolInfos[name] = &ToolInfo{
			Name:        info.Name,
			Description: info.Desc,
			MCP:         BuiltinGroupSchedule,
		}
	}

	m.logger.Info("注册内置工具", zap.Int("count", len(tools)))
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
}

// Register adds an MCP configuration with tools
func (m *Manager) Register(config *MCPConfig, tools []ToolDefinition, discoveryError string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.registerLocked(config, tools, discoveryError)
	m.logger.Info("Registered MCP tools", zap.String("name", config.Name), zap.Int("tools", len(tools)))
}

// UnregisterBuiltinTools removes all built-in tools (e.g., schedule tools)
func (m *Manager) UnregisterBuiltinTools() {
	m.mu.Lock()
	defer m.mu.Unlock()

	for name := range m.builtinTools {
		delete(m.toolInfos, name)
	}
	m.builtinTools = make(map[string]tool.BaseTool)
	m.logger.Info("已注销内置工具")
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
// 被门控挡住的内置工具按「不存在」返回，与 ListTools 口径一致。
func (m *Manager) GetTool(name string) (*ToolInfo, bool) {
	hidden := m.hiddenGroups()

	m.mu.RLock()
	defer m.mu.RUnlock()
	tool, ok := m.toolInfos[name]
	if !ok || m.builtinHidden(name, hidden) {
		return nil, false
	}
	return tool, true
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
// 被门控挡住的内置工具不出现在结果里：清单是给使用者看的，
// 列出一个模型拿不到的工具只会造成误解。
func (m *Manager) ListTools() []*ToolInfo {
	hidden := m.hiddenGroups()

	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]*ToolInfo, 0, len(m.toolInfos))
	for name, tool := range m.toolInfos {
		if m.builtinHidden(name, hidden) {
			continue
		}
		result = append(result, tool)
	}
	return result
}

// MCPInfo represents MCP status with tool count
type MCPInfo struct {
	Name        string
	Type        MCPType
	Description string
	IsActive    bool
	ToolCount   int
	Error       string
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
			Name:        config.Name,
			Type:        config.Type,
			Description: config.Description,
			IsActive:    config.IsActive,
			ToolCount:   toolCount,
			Error:       m.errors[config.Name],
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

// ToolCount 返回当前可见的工具数量，与 ListTools 同口径：
// 被门控挡住的内置工具不计入。
func (m *Manager) ToolCount() int {
	hidden := m.hiddenGroups()

	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 0
	for name := range m.toolInfos {
		if !m.builtinHidden(name, hidden) {
			n++
		}
	}
	return n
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

// Load parses a single MCP config file, creates client, and discovers tools via eino-ext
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

	// Build mcpp.Config; if tools are pre-defined, use ToolNameList to filter
	mcppConf := &mcpp.Config{
		Cli:           cli,
		CustomHeaders: expandHeaders(config.Headers),
	}
	if len(config.Tools) > 0 {
		toolNames := make([]string, len(config.Tools))
		for i, t := range config.Tools {
			toolNames[i] = t.Name
		}
		mcppConf.ToolNameList = toolNames
	}

	// Discover tools via eino-ext GetTools
	einoTools, err := mcpp.GetTools(ctx, mcppConf)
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

	// Extract tool metadata from eino tools
	toolDefs := make([]ToolDefinition, 0, len(einoTools))
	for _, t := range einoTools {
		info, _ := t.Info(ctx)
		if info != nil {
			td := ToolDefinition{
				Name:        info.Name,
				Description: info.Desc,
			}
			if info.ParamsOneOf != nil {
				if js, e := info.ParamsOneOf.ToJSONSchema(); e == nil && js != nil {
					data, _ := json.Marshal(js)
					var schema map[string]interface{}
					json.Unmarshal(data, &schema)
					td.InputSchema = schema
				}
			}
			toolDefs = append(toolDefs, td)
		}
	}

	// Store everything: common via registerLocked, then clients+einoTools
	m.mu.Lock()
	m.registerLocked(&config, toolDefs, "")
	m.clients[config.Name] = cli
	for i, t := range einoTools {
		m.einoTools[toolDefs[i].Name] = t
	}
	m.mu.Unlock()

	m.logger.Info("MCP loaded via eino-ext", zap.String("name", config.Name), zap.Int("tools", len(einoTools)))
	return nil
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

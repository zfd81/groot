// Package agent 子 Agent 注册表与并发控制。
package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/cloudwego/eino-ext/adk/backend/local"
	"github.com/cloudwego/eino/adk"
	einoskill "github.com/cloudwego/eino/adk/middlewares/skill"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"go.uber.org/zap"
	"golang.org/x/sync/semaphore"

	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/filesystem"
	"github.com/zfd81/groot/internal/llm"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/mcp"
	"github.com/zfd81/groot/internal/memory"
)

// reactRuntime 是从 config.ReactConfig 派生出的、可直接喂给 adk 的推理参数。
type reactRuntime struct {
	maxIterations int                   // 已应用默认值（>=1）
	retryConfig   *adk.ModelRetryConfig // ErrorRetry 为 0 时为 nil
	stepTimeout   time.Duration         // 单步 LLM 调用超时
}

// deriveReactRuntime 把配置值换算成 adk 需要的形式。
//
// 每次 call_agent 调用现场执行，与 BuildAgentTool 跟随父 Agent model 的做法
// 一致：设置面板改动推理参数后，下一次子 Agent 调用即用新值，不必重启。
// Solo 模式（直接以某个子 Agent 身份对话）走 Executor 的 rt.React，
// 两条路径改动后取值一致。
func deriveReactRuntime(cfg config.ReactConfig) reactRuntime {
	maxIter := cfg.MaxIterations
	if maxIter <= 0 {
		maxIter = 20
	}
	var retryCfg *adk.ModelRetryConfig
	if cfg.ErrorRetry > 0 {
		retryCfg = &adk.ModelRetryConfig{MaxRetries: cfg.ErrorRetry}
	}
	return reactRuntime{
		maxIterations: maxIter,
		retryConfig:   retryCfg,
		stepTimeout:   time.Duration(cfg.StepTimeout) * time.Second,
	}
}

// SubAgentEntry 单个子 Agent 的运行时数据（启动期一次性构建，运行时只读）。
//
// v3.8 架构变更：不再预构建 ChatModel/ChatModelAgent/AgentTool。原因——
// 启动期构建的 ChatModel 在运行时无法跟随父 Agent 当前 model 切换，导致
// 主 Agent 切到新 model 时子 Agent 仍然连旧的（默认）端点。改为每次
// call_agent 调用时由 BuildAgentTool 按实际 modelName 现场组装 ChatModel
// + ChatModelAgent + AgentTool。
//
// model 选择优先级（在 BuildAgentTool 内实现）：
//  1. AgentMdModel —— agent.md 显式声明（钉死特定模型，覆盖一切）
//  2. parent modelName —— 父任务运行时 model（编排模式默认行为）
//  3. ModelService 解析默认模型兜底
type SubAgentEntry struct {
	Name        string
	Description string
	Instruction string            // agent.md 正文，Solo 模式 + BuildAgentTool 都使用
	MCPManager  *mcp.Manager      // 持有 MCP 连接生命周期
	SkillBK     einoskill.Backend // 供 /agents、/skills 查询；Watcher 热更新入口

	// 构建子 ChatModelAgent 所需的纯配置；BuildAgentTool 每次现场用这些拼装。
	// 推理循环参数（迭代/重试/超时）不在此列：它们随每次调用从运行时配置派生，
	// 见 deriveReactRuntime。
	AgentMdModel string                       // agent.md 中显式声明的 model；空字符串表示跟随父 Agent
	SkillMW      adk.ChatModelAgentMiddleware // 已构建的 skill middleware；可空
	Models       *llm.ModelService            // 模型配置读取入口

	// testTool 仅供 _test.go 注入预制 InvokableTool 跳过 BuildAgentTool 的真实
	// LLM dial。生产路径绝不写入；BuildAgentTool 在非 nil 时直接返回它。
	testTool tool.InvokableTool
}

// SubAgentRegistry 全局单例：所有子 Agent 的注册表 + 并发控制。
//
// sem 可在运行中被 SetMaxConcurrency 整体替换，故读写都须持 mu。
type SubAgentRegistry struct {
	entries map[string]*SubAgentEntry
	sem     *semaphore.Weighted
	maxConc int // sem 的当前容量，供 SetMaxConcurrency 判断是否需要替换
	log     *logger.Logger
	mu      sync.RWMutex
}

// NewRegistryForTest 仅供 _test.go 文件使用，跳过启动期扫描。
func NewRegistryForTest(maxConc int) *SubAgentRegistry {
	if maxConc <= 0 {
		maxConc = 1
	}
	return &SubAgentRegistry{
		entries: make(map[string]*SubAgentEntry),
		sem:     semaphore.NewWeighted(int64(maxConc)),
		maxConc: maxConc,
	}
}

// SetEntryForTest 仅供测试代码注入预构建 SubAgentEntry，跳过启动期扫描与
// MCP/Skill 后端构建。生产路径绝不调用，命名以 ForTest 结尾警示越权。
func (r *SubAgentRegistry) SetEntryForTest(name string, e *SubAgentEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries[name] = e
}

// SetToolForTest 仅供测试：把预制的 InvokableTool 注入到 SubAgentEntry，
// 让 BuildAgentTool 直接返回它而不去 dial 真实 LLM。
// 生产路径绝不调用，命名以 ForTest 结尾警示越权。
func (e *SubAgentEntry) SetToolForTest(t tool.InvokableTool) {
	e.testTool = t
}

// Get 查找子 Agent。
func (r *SubAgentRegistry) Get(name string) (*SubAgentEntry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.entries[name]
	return e, ok
}

// HasEntries 报告注册表是否有可调度的子 Agent。
// 空注册表不挂载 call_agent：eino 不会把工具错误回灌给模型，没有目标时
// 暴露该工具只会诱导模型编造名称并终止整轮对话。
func (r *SubAgentRegistry) HasEntries() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.entries) > 0
}

// Acquire 占用一个并发名额，返回释放该名额的函数；ctx 取消时立即返回错误
// （此时返回的释放函数为空操作，调用方无需区分）。
//
// 释放函数捕获获取时的那个 semaphore，而不是每次去读 r.sem。
// SetMaxConcurrency 会整体替换 r.sem，若释放时才读字段，改动前取到名额的
// 任务会把名额还到新 semaphore 上，凭空多出容量，并发上限失效。
func (r *SubAgentRegistry) Acquire(ctx context.Context) (func(), error) {
	r.mu.RLock()
	sem := r.sem
	r.mu.RUnlock()

	if err := sem.Acquire(ctx, 1); err != nil {
		return func() {}, err
	}
	var once sync.Once
	return func() { once.Do(func() { sem.Release(1) }) }, nil
}

// SetMaxConcurrency 调整并发上限，对随后获取名额的任务生效。
//
// 正在执行与正在排队的任务都挂在旧 semaphore 上，各自按旧上限走完：
// 已经开始的任务无论如何都要等它执行完，中途改变它们的名额归属只会让
// 计数错乱。因此这里只换掉 r.sem，不等待既有任务排空。
//
// 由此带来两点既定行为：调低上限时，旧任务仍在跑而新任务已按新上限放行，
// 瞬时并发可超过新上限，待旧任务结束后自然收敛；调高上限不会立刻疏通已在
// 排队的任务，它们仍等旧任务释放。
//
// n 非正数时不做改动。
func (r *SubAgentRegistry) SetMaxConcurrency(n int) {
	if n <= 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if n == r.maxConc {
		return
	}
	r.sem = semaphore.NewWeighted(int64(n))
	r.maxConc = n
	if r.log != nil {
		r.log.Info("子 Agent 并发上限已调整，对随后的调用生效",
			zap.Int("max_concurrency", n))
	}
}

// MaxConcurrency 返回当前并发上限。
func (r *SubAgentRegistry) MaxConcurrency() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.maxConc
}

// BuildDescription 拼接 call_agent 工具描述（启动期或测试期调用，运行时不再变化）。
func (r *SubAgentRegistry) BuildDescription() string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var sb strings.Builder
	sb.WriteString("调用指定的子 Agent 执行任务。可用的子 Agent：\n\n")
	if len(r.entries) == 0 {
		sb.WriteString("（无可用子 Agent）\n")
	} else {
		names := make([]string, 0, len(r.entries))
		for n := range r.entries {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			fmt.Fprintf(&sb, "- %s: %s\n", n, r.entries[n].Description)
		}
	}
	sb.WriteString("\n参数:\n  - agent_name: 子 Agent 名称（必填）\n  - task: 任务描述（必填）。子 Agent 看不到主对话历史，task 必须自带完成任务所需的完整上下文\n")
	return sb.String()
}

// BuildInstruction 生成挂载 call_agent 时追加到系统提示词的子 Agent 调度说明。
// 空注册表返回空串：没有可调度目标时不产生提示段。
func (r *SubAgentRegistry) BuildInstruction() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.entries) == 0 {
		return ""
	}
	names := make([]string, 0, len(r.entries))
	for n := range r.entries {
		names = append(names, n)
	}
	sort.Strings(names)
	var sb strings.Builder
	sb.WriteString("# 子 Agent 调度\n\n可以通过 call_agent 工具把独立任务委派给以下子 Agent：\n\n")
	for _, n := range names {
		fmt.Fprintf(&sb, "- %s: %s\n", n, r.entries[n].Description)
	}
	sb.WriteString("\n使用时机：任务与某个子 Agent 的描述匹配，且可以独立完成。\n")
	sb.WriteString("不要使用：任务简单、只需直接回答，或没有合适的子 Agent。\n")
	sb.WriteString("调用时 task 必须自带完成任务所需的完整上下文，子 Agent 看不到主对话历史。\n")
	return sb.String()
}

// Names 返回所有已注册子 Agent 名（按字典序）。
func (r *SubAgentRegistry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.entries))
	for n := range r.entries {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Close 关闭所有子 Agent 的 MCP 连接（main.go shutdown hook 调用）。
//
// 并发安全策略（修复 Task 6 reviewer 的 Important 反馈）：
//  1. 在锁内 detach：拿到 entries snapshot，并把字段重置为新空 map
//  2. 释放锁后才串行调用 MCPManager.Close()，避免持锁阻塞 reader
//
// 这样 shutdown 期间的 Get/Names/BuildDescription 立即看到「空注册表」，
// 不会再返回指向已关闭资源的 entry，消除 use-after-close 风险。
func (r *SubAgentRegistry) Close() error {
	r.mu.Lock()
	snapshot := r.entries
	r.entries = make(map[string]*SubAgentEntry)
	r.mu.Unlock()

	for _, e := range snapshot {
		if e.MCPManager != nil {
			e.MCPManager.Close()
		}
	}
	return nil
}

// parsedSubAgent 是 scanSubAgentDirs 的中间产物：
// 仅包含文件系统层面的解析结果，不涉及 LLM/MCP/Skill 等运行时资源。
// 把扫描层与构建层分离，使扫描层可独立测试。
type parsedSubAgent struct {
	name string   // 子 Agent 名（= 目录名，已校验非主 Agent 同名）
	dir  string   // 子 Agent 目录绝对路径
	md   *AgentMd // 已解析的 agent.md（description 必非空）
}

// scanSubAgentDirs 遍历 dir 下的一级子目录，对每个候选目录解析其中的 agent.md。
//
// 跳过规则（任一命中即跳过该目录，并记录 error 日志）：
//  1. 与主 Agent 同名（MainAgentName="groot"）
//  2. 目录名超过 MaxChildAgentNameLen（字符数），无法拼进 VARCHAR(64) 的子 chat_id
//  3. 不是目录（含「指向目录的符号链接被解析失败」）
//  4. 缺失 agent.md 文件
//  5. parseAgentMd 失败（缺 description 等）
//
// 关于符号链接：os.DirEntry.IsDir() 对「指向目录的符号链接」返回 false，
// 因此通过 os.Stat 解析后再判定，使 `ln -s` 共享子 Agent 模板的常见用法生效。
//
// 错误处理原则：dir 不存在时静默返回 nil（与 mcp.LoadAll 一致），
// 这是合法状态——用户尚未创建任何子 Agent。
func scanSubAgentDirs(dir string, log *logger.Logger) []parsedSubAgent {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		log.Error("read subagents dir failed", zap.String("dir", dir), zap.Error(err))
		return nil
	}

	var result []parsedSubAgent
	for _, entry := range entries {
		name := entry.Name()
		subDir := filepath.Join(dir, name)
		// 用 os.Stat 而非 entry.IsDir()，让指向目录的符号链接也能被识别
		info, statErr := os.Stat(subDir)
		if statErr != nil || !info.IsDir() {
			continue
		}
		// 与主 Agent 同名的子目录直接跳过（防止冒名顶替）
		if name == MainAgentName {
			log.Error("subagent dir name conflicts with main agent, skip", zap.String("name", name))
			continue
		}
		if n := utf8.RuneCountInString(name); n > memory.MaxChildAgentNameLen {
			log.Error("subagent name too long for child chat id, skip",
				zap.String("name", name),
				zap.Int("chars", n),
				zap.Int("max_chars", memory.MaxChildAgentNameLen))
			continue
		}
		mdPath := filepath.Join(subDir, "agent.md")
		// 必须存在 agent.md
		if st, statErr := os.Stat(mdPath); statErr != nil || st.IsDir() {
			log.Error("subagent missing agent.md, skip", zap.String("name", name))
			continue
		}
		md, parseErr := parseAgentMd(mdPath)
		if parseErr != nil {
			log.Error("parse agent.md failed, skip", zap.String("name", name), zap.Error(parseErr))
			continue
		}
		result = append(result, parsedSubAgent{
			name: name,
			dir:  subDir,
			md:   md,
		})
	}
	return result
}

// resolveMaxConcurrency 决定 semaphore 的初始容量。
//
// 合法区间由 setting.MinSubAgentMaxConcurrency..MaxSubAgentMaxConcurrency（1..100）
// 定义，校验层已把关，此处只兜住「配置缺失」这一种情况：零值或负数回落到默认 5。
// 不对区间内的值做任何抬升——用户在 UI 里设的 2 必须在重启后仍是 2，否则界面
// 显示与实际行为分叉。
func resolveMaxConcurrency(n int) int {
	if n <= 0 {
		return 5
	}
	return n
}

// BuildSubAgentRegistry 启动期一次性构建子 Agent 注册表。
//
// dir 通常是 {GROOT_HOME}/subagents。流程：
//  1. scanSubAgentDirs 文件系统遍历 + agent.md 解析
//  2. 对每个 parsedSubAgent 调 buildSubAgentEntry 装配 MCP/Skill/ChatModel/AgentTool
//  3. 任意子 Agent 构建失败仅跳过该项 + log.Error，不影响其他子 Agent
//
// 设计原则：所有错误（含目录不存在、单个子 Agent 构建失败）在内部消化，
// 总是返回非 nil 的 *SubAgentRegistry（即使 entries 为空），供 main.go 注册到 Executor。
// 因此不返回 error——避免调用方写出永远为死代码的 if err != nil。
func BuildSubAgentRegistry(
	ctx context.Context,
	dir string,
	subCfg config.SubAgentConfig,
	models *llm.ModelService,
	log *logger.Logger,
) *SubAgentRegistry {
	maxConc := resolveMaxConcurrency(subCfg.MaxConcurrency)
	reg := &SubAgentRegistry{
		entries: make(map[string]*SubAgentEntry),
		sem:     semaphore.NewWeighted(int64(maxConc)),
		maxConc: maxConc,
		log:     log,
	}

	for _, p := range scanSubAgentDirs(dir, log) {
		entry, err := buildSubAgentEntry(ctx, p, models, log)
		if err != nil {
			log.Error("build subagent failed, skip", zap.String("name", p.name), zap.Error(err))
			continue
		}
		reg.entries[p.name] = entry
	}
	return reg
}

// buildSubAgentEntry 装配单个子 Agent 的运行时材料。任何步骤失败都返回错误，
// 由调用方 BuildSubAgentRegistry 负责跳过；本函数自身保证：
//   - 出错时已分配的 MCPManager 会被 Close（防资源泄漏）
//
// v3.8 架构：不再启动期构建 ChatModel/ChatModelAgent/AgentTool。这些资源
// 由 BuildAgentTool 在每次 call_agent 调用时按运行时 modelName 现场组装，
// 以让子 Agent 在编排模式下自动跟随父 Agent 当前选定的 model。
//
// Skill/MCP 子目录均「专属」于该子 Agent；目录不存在视为合法状态：
//   - mcp.LoadAll 对不存在目录返回 nil（无需预创建）
//   - skillsDir 用 os.MkdirAll 兜底创建，避免 einoskill 扫描报错
func buildSubAgentEntry(
	ctx context.Context,
	p parsedSubAgent,
	models *llm.ModelService,
	log *logger.Logger,
) (*SubAgentEntry, error) {
	// 1. MCP Manager（专属，可空）
	mcpMgr := mcp.NewManager(log)
	mcpDir := filepath.Join(p.dir, "mcp")
	if err := mcpMgr.LoadAll(mcpDir); err != nil {
		return nil, fmt.Errorf("load mcp: %w", err)
	}

	// 2. Skill Backend（专属，可空）
	skillsDir := filepath.Join(p.dir, "skills")
	if err := os.MkdirAll(skillsDir, 0755); err != nil {
		mcpMgr.Close()
		return nil, fmt.Errorf("create skills dir: %w", err)
	}
	localBE, err := local.NewBackend(ctx, &local.Config{})
	if err != nil {
		mcpMgr.Close()
		return nil, fmt.Errorf("local backend: %w", err)
	}
	symBE := filesystem.NewSymlinkBackend(localBE)
	skillBK, err := einoskill.NewBackendFromFilesystem(ctx, &einoskill.BackendFromFilesystemConfig{
		Backend: symBE,
		BaseDir: skillsDir,
	})
	if err != nil {
		mcpMgr.Close()
		return nil, fmt.Errorf("skill backend: %w", err)
	}
	skillMW, err := einoskill.NewMiddleware(ctx, &einoskill.Config{Backend: skillBK})
	if err != nil {
		mcpMgr.Close()
		return nil, fmt.Errorf("skill middleware: %w", err)
	}

	// 3. ChatModelAgent 装配材料（不立即构建——见 SubAgentEntry 注释）。
	// 推理循环参数不在此固化，每次 BuildAgentTool 现场从运行时配置派生。
	return &SubAgentEntry{
		Name:         p.name,
		Description:  p.md.Description,
		Instruction:  p.md.Content,
		MCPManager:   mcpMgr,
		SkillBK:      skillBK,
		AgentMdModel: p.md.Model,
		SkillMW:      skillMW,
		Models:       models,
	}, nil
}

// BuildAgentTool 按运行时 parentModelName 为子 Agent 现场组装一次 ChatModel +
// ChatModelAgent + AgentTool。每次 call_agent 调用都重新构造，以保证子 Agent
// 跟随主 Agent 当前选定的 model（除非 agent.md 显式声明 model）。
//
// model 选择优先级：
//  1. e.AgentMdModel  — agent.md 显式声明（钉死特定模型）
//  2. parentModelName — 父任务运行时 model（编排模式默认）
//  3. ModelService 解析默认模型兜底
//
// react 是本次调用的推理循环参数（迭代/重试/超时），来自调用方当次读取的
// 运行时配置，因此设置面板改动后下一次 call_agent 即生效。
//
// 返回 (InvokableTool, resolvedModel, error)。resolvedModel 反映本次调用实际选用的
// model 名（即传给 NewChatModel 的模型配置名），调用方可写入 ChatRecord.Model。
func (e *SubAgentEntry) BuildAgentTool(ctx context.Context, parentModelName string, react config.ReactConfig, extraTools ...tool.BaseTool) (tool.InvokableTool, string, error) {
	modelName := e.AgentMdModel
	if modelName == "" {
		modelName = parentModelName
	}
	// modelName 仍为空时由 ModelService 解析默认模型

	// 单测注入路径：跳过真实 LLM 构造，返回当前算出的 modelName 以便测试断言。
	if e.testTool != nil {
		return e.testTool, modelName, nil
	}

	rr := deriveReactRuntime(react)

	mdl, err := e.Models.GetByName(ctx, modelName)
	if err != nil {
		return nil, modelName, fmt.Errorf("模型配置不可用: %w", err)
	}

	chatModel, err := llm.NewChatModel(ctx, mdl, rr.stepTimeout)
	if err != nil {
		return nil, mdl.Name, fmt.Errorf("chat model: %w", err)
	}

	// 子 Agent 工具集 = MCP 工具 + 调用方透传的额外工具（可空）。
	tools := append([]tool.BaseTool{}, extraTools...)
	tools = append(tools, e.MCPManager.GetTools()...)

	agentCfg := &adk.ChatModelAgentConfig{
		Name:          e.Name,
		Description:   e.Description,
		Instruction:   e.Instruction,
		Model:         chatModel,
		MaxIterations: rr.maxIterations,
		ToolsConfig: adk.ToolsConfig{
			ToolsNodeConfig: compose.ToolsNodeConfig{Tools: tools},
			// 叶子节点（子 Agent）不需要 EmitInternalEvents，由父 Agent 透出
		},
	}
	if e.SkillMW != nil {
		agentCfg.Handlers = []adk.ChatModelAgentMiddleware{e.SkillMW}
	}
	if rr.retryConfig != nil {
		agentCfg.ModelRetryConfig = rr.retryConfig
	}
	cmAgent, err := adk.NewChatModelAgent(ctx, agentCfg)
	if err != nil {
		return nil, mdl.Name, fmt.Errorf("chat model agent: %w", err)
	}

	agentTool := adk.NewAgentTool(ctx, cmAgent)
	invokableTool, ok := agentTool.(tool.InvokableTool)
	if !ok {
		return nil, mdl.Name, fmt.Errorf("agent tool does not implement InvokableTool")
	}
	return invokableTool, mdl.Name, nil
}

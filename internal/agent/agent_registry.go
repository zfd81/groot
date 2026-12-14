package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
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
	"github.com/cloudwego/eino/components/model"
	"go.uber.org/zap"
	"golang.org/x/sync/semaphore"

	"github.com/zfd81/groot/internal/agentdir"
	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/filesystem"
	"github.com/zfd81/groot/internal/llm"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/mcp"
	"github.com/zfd81/groot/internal/memory"
)

// defaultDelegationConcurrency 是配置值非正时的委派并发上限。
const defaultDelegationConcurrency = 5

// DelegateInfo 是一个可委派对象的名字与用途说明。
type DelegateInfo struct{ Name, Description string }

// ModelResolver 把模型配置名解析为可用的模型实例与实际模型名；name 为空取默认对话模型。
type ModelResolver func(ctx context.Context, name string, stepTimeout time.Duration) (model.BaseChatModel, string, error)

// AgentEntry 是注册表中的一个 Agent：定义与资源都在启动时确定。
type AgentEntry struct {
	Name       string
	Dir        string
	MCPManager *mcp.Manager                 // 非 nil
	SkillBK    einoskill.Backend            // 可为 nil
	SkillMW    adk.ChatModelAgentMiddleware // 可为 nil

	def AgentDefinition // 启动时从 Dir/agent.md 加载，此后不变
}

// Definition 返回启动时加载的定义。
func (e *AgentEntry) Definition() AgentDefinition { return e.def }

// AgentRegistry 持有全部 Agent（含 groot）与委派并发名额，
// 是取得 Agent 信息的唯一入口。
//
// Agent 的集合在启动时确定；sem 可被 SetMaxConcurrency 整体替换，读写都须持 mu。
type AgentRegistry struct {
	main *AgentEntry
	log  *logger.Logger

	mu       sync.RWMutex
	entries  map[string]*AgentEntry // groot 以外的 Agent
	sem      *semaphore.Weighted
	maxConc  int
	resolver ModelResolver
}

// BuildAgentRegistry 启动时扫描 agentsDir（通常是 {GROOT_HOME}/agents）构建注册表。
//
// 单个 Agent 的任何问题都只跳过该 Agent 并记 ERROR，不阻断启动；groot 的条目始终存在。
func BuildAgentRegistry(ctx context.Context, agentsDir string, subCfg config.DelegationConfig, models *llm.ModelService, log *logger.Logger) *AgentRegistry {
	if log == nil {
		log = logger.NewNop()
	}
	maxConc := subCfg.MaxConcurrency
	if maxConc <= 0 {
		maxConc = defaultDelegationConcurrency
	}
	reg := &AgentRegistry{
		log:      log,
		entries:  make(map[string]*AgentEntry),
		sem:      semaphore.NewWeighted(int64(maxConc)),
		maxConc:  maxConc,
		resolver: newModelResolver(models),
	}
	reg.main = buildMainAgentEntry(ctx, agentsDir, log)

	for _, name := range listAgentDirs(agentsDir, log) {
		if name == MainAgentName {
			continue
		}
		entry, err := buildAgentEntry(ctx, agentsDir, name, log)
		if err != nil {
			log.Error("Agent 加载失败，已跳过", zap.String("agent", name), zap.Error(err))
			continue
		}
		reg.entries[name] = entry
	}
	reg.logInvalidDelegates()
	return reg
}

// logInvalidDelegates 在全部条目加载后，为每个定义的 agents 列表中的无效项各记一条 ERROR。
func (r *AgentRegistry) logInvalidDelegates() {
	entries := []*AgentEntry{r.main}
	for _, name := range r.otherNames() {
		entries = append(entries, r.registered(name))
	}
	for _, e := range entries {
		if e.def.Agents == nil {
			continue
		}
		seen := make(map[string]struct{}, len(*e.def.Agents))
		for _, item := range *e.def.Agents {
			if _, dup := seen[item]; dup {
				continue
			}
			seen[item] = struct{}{}
			if reason := r.invalidDelegate(e.Name, item); reason != "" {
				r.log.Error("agent.md 的 agents 中有无效项，已忽略",
					zap.String("agent", e.Name), zap.String("item", item), zap.String("reason", reason))
			}
		}
	}
}

// newModelResolver 返回生产用的模型解析：按名称（空为默认对话模型）取模型配置并构建实例。
func newModelResolver(models *llm.ModelService) ModelResolver {
	return func(ctx context.Context, name string, stepTimeout time.Duration) (model.BaseChatModel, string, error) {
		if models == nil {
			return nil, "", errors.New("模型服务未配置")
		}
		mdl, err := models.GetByName(ctx, name)
		if err != nil {
			return nil, "", fmt.Errorf("模型配置不可用: %w", err)
		}
		chatModel, err := llm.NewChatModel(ctx, mdl, stepTimeout)
		if err != nil {
			return nil, "", fmt.Errorf("chat model: %w", err)
		}
		return chatModel, mdl.Name, nil
	}
}

// listAgentDirs 返回 agentsDir 下的一级目录名（指向目录的符号链接视为目录）。
// agentsDir 不存在是合法状态，返回空。
func listAgentDirs(agentsDir string, log *logger.Logger) []string {
	dirEntries, err := os.ReadDir(agentsDir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Error("读取 agents 目录失败", zap.String("dir", agentsDir), zap.Error(err))
		}
		return nil
	}
	var names []string
	for _, de := range dirEntries {
		// `.` 开头的目录名是导入暂存等内部目录，不视为 Agent
		if strings.HasPrefix(de.Name(), ".") {
			continue
		}
		// os.Stat 跟随符号链接；DirEntry.IsDir 对指向目录的链接返回 false
		info, err := os.Stat(filepath.Join(agentsDir, de.Name()))
		if err != nil || !info.IsDir() {
			continue
		}
		names = append(names, de.Name())
	}
	return names
}

// buildAgentEntry 加载一个非 groot 的 Agent：校验名称、严格解析定义、构建资源。
func buildAgentEntry(ctx context.Context, agentsDir, name string, log *logger.Logger) (*AgentEntry, error) {
	if strings.EqualFold(name, MainAgentName) {
		return nil, fmt.Errorf("名称与默认 Agent %q 仅大小写不同", MainAgentName)
	}
	if n := utf8.RuneCountInString(name); n > memory.MaxAgentNameLen {
		return nil, fmt.Errorf("名称长度 %d 字符，超过上限 %d", n, memory.MaxAgentNameLen)
	}
	dir := filepath.Join(agentsDir, name)
	raw, err := os.ReadFile(filepath.Join(dir, agentdir.DefinitionFile))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errors.New("缺少 agent.md")
		}
		return nil, fmt.Errorf("读取 agent.md: %w", err)
	}
	def, err := parseAgentDefinition(raw)
	if err != nil {
		return nil, fmt.Errorf("解析 agent.md: %w", err)
	}
	mcpMgr, skillBK, skillMW, err := buildAgentResources(ctx, dir, log)
	if err != nil {
		return nil, err
	}
	return &AgentEntry{
		Name:       name,
		Dir:        dir,
		MCPManager: mcpMgr,
		SkillBK:    skillBK,
		SkillMW:    skillMW,
		def:        def,
	}, nil
}

// buildMainAgentEntry 加载 groot：缺失的目录与文件先补建；定义宽松解析；
// 资源构建失败时以空工具集加载。总是返回条目。
func buildMainAgentEntry(ctx context.Context, agentsDir string, log *logger.Logger) *AgentEntry {
	dir := filepath.Join(agentsDir, MainAgentName)
	if err := ensureMainAgentDir(dir); err != nil {
		log.Error("补建默认 Agent 目录失败", zap.String("dir", dir), zap.Error(err))
	}
	mcpMgr, skillBK, skillMW, err := buildAgentResources(ctx, dir, log)
	if err != nil {
		log.Error("默认 Agent 的 MCP 或 skill 构建失败，以空工具集加载",
			zap.String("agent", MainAgentName), zap.Error(err))
		mcpMgr, skillBK, skillMW = mcp.NewManager(log), nil, nil
	}
	return &AgentEntry{
		Name:       MainAgentName,
		Dir:        dir,
		MCPManager: mcpMgr,
		SkillBK:    skillBK,
		SkillMW:    skillMW,
		def:        loadMainAgentDefinition(dir, log),
	}
}

// loadMainAgentDefinition 读取并宽松解析 groot 的 agent.md。
// 文件读不到时返回空定义；frontmatter 有问题时整个文件作为正文。两种情况都记 ERROR。
func loadMainAgentDefinition(dir string, log *logger.Logger) AgentDefinition {
	path := filepath.Join(dir, agentdir.DefinitionFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		log.Error("默认 Agent 的 agent.md 读取失败，以空定义加载",
			zap.String("agent", MainAgentName), zap.String("file", path), zap.Error(err))
		return AgentDefinition{}
	}
	def, err := parseMainAgentDefinition(raw)
	if err != nil {
		log.Error("agent.md 解析失败",
			zap.String("agent", MainAgentName), zap.String("file", path), zap.Error(err))
	}
	return def
}

// ensureMainAgentDir 创建 groot 的目录、空 agent.md、mcp/ 与 skills/；已存在的不改动。
func ensureMainAgentDir(dir string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, agentdir.DefinitionFile), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err == nil {
		err = f.Close()
	}
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	for _, sub := range []string{agentdir.MCPDir, agentdir.SkillsDir} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0755); err != nil {
			return err
		}
	}
	return nil
}

// buildAgentResources 从 dir/mcp 与 dir/skills 构建一个 Agent 专属的 MCP Manager、
// skill backend 与 skill 中间件。出错时已建立的 MCP 连接会被关闭。
func buildAgentResources(ctx context.Context, dir string, log *logger.Logger) (*mcp.Manager, einoskill.Backend, adk.ChatModelAgentMiddleware, error) {
	mcpMgr := mcp.NewManager(log)
	if err := mcpMgr.LoadAll(filepath.Join(dir, agentdir.MCPDir)); err != nil {
		mcpMgr.Close()
		return nil, nil, nil, fmt.Errorf("load mcp: %w", err)
	}
	skillBK, skillMW, err := buildAgentSkills(ctx, filepath.Join(dir, agentdir.SkillsDir))
	if err != nil {
		mcpMgr.Close()
		return nil, nil, nil, err
	}
	return mcpMgr, skillBK, skillMW, nil
}

func buildAgentSkills(ctx context.Context, skillsDir string) (einoskill.Backend, adk.ChatModelAgentMiddleware, error) {
	// skill backend 扫描的目录必须存在
	if err := os.MkdirAll(skillsDir, 0755); err != nil {
		return nil, nil, fmt.Errorf("create skills dir: %w", err)
	}
	localBE, err := local.NewBackend(ctx, &local.Config{})
	if err != nil {
		return nil, nil, fmt.Errorf("local backend: %w", err)
	}
	skillBK, err := einoskill.NewBackendFromFilesystem(ctx, &einoskill.BackendFromFilesystemConfig{
		Backend: filesystem.NewSymlinkBackend(localBE),
		BaseDir: skillsDir,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("skill backend: %w", err)
	}
	skillMW, err := BuildSkillMiddleware(ctx, skillBK)
	if err != nil {
		return nil, nil, fmt.Errorf("skill middleware: %w", err)
	}
	return skillBK, skillMW, nil
}

// SetModelResolverForTest 仅供测试替换模型解析，避免连接真实模型服务。
func (r *AgentRegistry) SetModelResolverForTest(fn ModelResolver) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resolver = fn
}

// ResolveModel 把模型配置名解析为模型实例与实际模型名；name 为空取默认对话模型。
func (r *AgentRegistry) ResolveModel(ctx context.Context, name string, stepTimeout time.Duration) (model.BaseChatModel, string, error) {
	r.mu.RLock()
	resolve := r.resolver
	r.mu.RUnlock()
	return resolve(ctx, name, stepTimeout)
}

// Main 返回 groot 的条目，始终非 nil。
func (r *AgentRegistry) Main() *AgentEntry { return r.main }

// lookup 按名称取条目。name 为空或 "groot" 返回 groot。
func (r *AgentRegistry) lookup(name string) *AgentEntry {
	if name == "" || name == MainAgentName {
		return r.main
	}
	return r.registered(name)
}

// Get 返回 Agent 的条目与定义。name 为空或 "groot" 返回 groot。
// 未注册返回 ok=false。
func (r *AgentRegistry) Get(name string) (entry *AgentEntry, def AgentDefinition, ok bool) {
	entry = r.lookup(name)
	if entry == nil {
		return nil, AgentDefinition{}, false
	}
	return entry, entry.def, true
}

// otherNames 返回 groot 以外已注册的 Agent 名，升序。
func (r *AgentRegistry) otherNames() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.entries))
	for n := range r.entries {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Names 返回全部 Agent 的名字：groot 在首位，其余按名称升序。
func (r *AgentRegistry) Names() []string {
	return append([]string{MainAgentName}, r.otherNames()...)
}

// Delegates 返回 name 本次可委派的对象：按定义的 agents 字段解析，去掉自身、groot、
// 未注册、重复项和 chain 上已出现的 Agent，按名称升序，附各自的 description。
func (r *AgentRegistry) Delegates(name string, chain []string) []DelegateInfo {
	self := r.lookup(name)
	if self == nil {
		return nil
	}

	var candidates []string
	if self.def.Agents == nil {
		for _, n := range r.otherNames() {
			if n != self.Name {
				candidates = append(candidates, n)
			}
		}
	} else {
		seen := make(map[string]struct{}, len(*self.def.Agents))
		for _, item := range *self.def.Agents {
			if _, dup := seen[item]; dup {
				continue
			}
			seen[item] = struct{}{}
			if r.invalidDelegate(self.Name, item) == "" {
				candidates = append(candidates, item)
			}
		}
		sort.Strings(candidates)
	}

	onChain := make(map[string]struct{}, len(chain))
	for _, n := range chain {
		onChain[n] = struct{}{}
	}
	var result []DelegateInfo
	for _, n := range candidates {
		if _, hit := onChain[n]; hit {
			continue
		}
		// 候选只按注册表中的确切名字解析，不经过"空名取 groot"的请求默认
		if target := r.registered(n); target != nil {
			result = append(result, DelegateInfo{Name: n, Description: target.def.Description})
		}
	}
	return result
}

// invalidDelegate 说明 item 为什么不能出现在 self 的 agents 列表中；合法时返回空串。
func (r *AgentRegistry) invalidDelegate(self, item string) string {
	switch {
	case item == self:
		return "不能委派给自身"
	case item == MainAgentName:
		return "默认 Agent 不接受委派"
	case r.registered(item) == nil:
		return "该 Agent 未注册"
	}
	return ""
}

// registered 按确切名字返回 groot 以外的已注册条目；空名与 groot 都返回 nil。
// 委派对象一律用它解析：lookup 的"空名取 groot"只适用于请求的执行者。
func (r *AgentRegistry) registered(name string) *AgentEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.entries[name]
}

// Acquire 取得一个委派并发名额；ctx 取消时返回错误。
func (r *AgentRegistry) Acquire(ctx context.Context) (*Slot, error) {
	r.mu.RLock()
	sem := r.sem
	r.mu.RUnlock()

	if err := sem.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	return &Slot{sem: sem, held: true}, nil
}

// SetMaxConcurrency 调整并发上限，对随后取得名额的执行生效。
//
// 已取得与正在排队的执行都挂在旧信号量上，各自按旧上限走完；这里只替换信号量。
// 调低时瞬时并发可超过新上限，待旧执行结束后收敛。n 非正数时不做改动。
func (r *AgentRegistry) SetMaxConcurrency(n int) {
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
	r.log.Info("委派并发上限已调整，对随后的委派生效", zap.Int("max_concurrency", n))
}

// MaxConcurrency 返回当前并发上限。
func (r *AgentRegistry) MaxConcurrency() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.maxConc
}

// Close 释放所有条目的 MCP 连接。
//
// 先在锁内摘下条目表，再在锁外逐个关闭：关闭期间的查询立即看到空表，
// 不会拿到指向已关闭资源的条目。groot 的条目保留，其 MCP 连接同样关闭。
func (r *AgentRegistry) Close() error {
	r.mu.Lock()
	snapshot := r.entries
	r.entries = make(map[string]*AgentEntry)
	r.mu.Unlock()

	for _, e := range snapshot {
		e.MCPManager.Close()
	}
	r.main.MCPManager.Close()
	return nil
}

// Slot 是一次被委派执行持有的并发名额。
//
// 名额归还到取得时的那个信号量：SetMaxConcurrency 会整体替换注册表的信号量，
// 若归还到新信号量上会凭空多出容量。
//
// 不变量：任一时刻至多占一个名额，至多有一次取名额的等待在进行（acquiring）。
type Slot struct {
	sem *semaphore.Weighted

	mu       sync.Mutex
	pending  int  // 本执行发起且尚未返回的委派数
	held     bool // 当前是否占着名额
	released bool // 已 Release，此后不再取得名额

	acquiring     chan struct{}      // 非 nil：有一次 Resume 正在等名额；等待结束时关闭
	cancelAcquire context.CancelFunc // 结束那次等待，Release 时调用
}

// Release 归还名额并结束该句柄，幂等。正在等名额的 Resume 随即返回。
func (s *Slot) Release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.released = true
	if s.cancelAcquire != nil {
		s.cancelAcquire()
	}
	s.giveBackLocked()
}

// Yield 在等待自己发起的委派前调用：未完成的委派数从 0 变 1 时让出名额。
func (s *Slot) Yield() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending++
	s.giveBackLocked()
}

// Resume 在委派返回后调用：未完成的委派数从 1 变 0 时重新取得名额。
// ctx 取消导致取不到名额时返回该错误，此后 Release 不再归还。
//
// 同一时刻只有一次 Resume 去等名额，其余需要名额的 Resume 等它的结果：
// 并行委派交错返回时，整个执行只排一次队、只占一个名额。
func (s *Slot) Resume(ctx context.Context) error {
	s.mu.Lock()
	if s.pending > 0 {
		s.pending--
	}
	for {
		if s.pending > 0 || s.held || s.released {
			s.mu.Unlock()
			return nil
		}
		if s.acquiring == nil {
			break
		}
		inFlight := s.acquiring
		s.mu.Unlock()
		select {
		case <-inFlight:
		case <-ctx.Done():
			return ctx.Err()
		}
		s.mu.Lock()
	}

	done := make(chan struct{})
	acquireCtx, cancel := context.WithCancel(ctx)
	s.acquiring, s.cancelAcquire = done, cancel
	s.mu.Unlock()

	err := s.sem.Acquire(acquireCtx, 1)

	s.mu.Lock()
	defer s.mu.Unlock()
	cancel()
	s.acquiring, s.cancelAcquire = nil, nil
	close(done)
	switch {
	case err != nil:
		if s.released {
			return nil // 等待是被 Release 结束的
		}
		return err
	case s.released || s.pending > 0:
		// 等待期间句柄已释放，或又有委派未返回：不占名额，
		// 后者由最后一个委派返回时的 Resume 重新取得
		s.sem.Release(1)
	default:
		s.held = true
	}
	return nil
}

func (s *Slot) giveBackLocked() {
	if s.held {
		s.held = false
		s.sem.Release(1)
	}
}

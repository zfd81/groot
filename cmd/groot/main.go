package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go.uber.org/zap"

	"github.com/go-co-op/gocron/v2"

	"github.com/cloudwego/eino-ext/adk/backend/local"
	"github.com/cloudwego/eino/adk"
	einoskill "github.com/cloudwego/eino/adk/middlewares/skill"

	"github.com/zfd81/groot/internal/agent"
	"github.com/zfd81/groot/internal/api"
	"github.com/zfd81/groot/internal/cluster"
	"github.com/zfd81/groot/internal/cmd"
	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/db"
	"github.com/zfd81/groot/internal/filesystem"
	"github.com/zfd81/groot/internal/lifecycle"
	"github.com/zfd81/groot/internal/llm"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/mcp"
	"github.com/zfd81/groot/internal/memory"
	"github.com/zfd81/groot/internal/plugin"
	"github.com/zfd81/groot/internal/repo/repofactory"
	"github.com/zfd81/groot/internal/schedule"
	"github.com/zfd81/groot/internal/scheduler"
	"github.com/zfd81/groot/internal/setting"
)

var (
	port          int
	showHelp      bool
	showVersion   bool
	singleProcess bool
)

func init() {
	flag.IntVar(&port, "p", 0, "HTTP端口 (默认配置文件值)")
	flag.IntVar(&port, "port", 0, "HTTP端口 (默认配置文件值)")
	flag.BoolVar(&showHelp, "h", false, "显示帮助")
	flag.BoolVar(&showHelp, "help", false, "显示帮助")
	flag.BoolVar(&showVersion, "v", false, "显示版本")
	flag.BoolVar(&showVersion, "version", false, "显示版本")
	flag.BoolVar(&singleProcess, "single-process", false, "单进程运行（无监督进程，不支持重启）")
}

func main() {
	flag.Parse()

	if showHelp {
		printHelp()
		return
	}

	if showVersion {
		fmt.Println("Groot Agent v1.0.0")
		return
	}

	// Get remaining arguments after flag parsing
	args := flag.Args()

	// Handle subcommands
	if len(args) > 0 {
		command := args[0]
		switch command {
		case "init":
			handleInitCommand(args[1:])
			return
		case "status":
			handleStatusCommand(args[1:])
			return
		case "tail":
			handleTailCommand(args[1:])
			return
		case "user":
			handleUserCommand(args[1:])
			return
		case "plugins":
			handlePluginsCommand(args[1:])
			return
		default:
			fmt.Fprintf(os.Stderr, "未知命令: %s\n\n", command)
			printHelp()
			os.Exit(1)
		}
		return
	}

	// No subcommand: 按角色启动
	role := lifecycle.DetectRole(os.Getenv(lifecycle.EnvSupervised), singleProcess)
	if role == lifecycle.RoleSupervisor {
		os.Exit(runSupervisor())
	}
	startServer(cmd.GetDefaultHome(), port, role)
}

// runSupervisor 以监督进程身份运行：拉起同一二进制作为工作进程，并把关闭信号转交给它。
// 工作进程通过环境变量 GROOT_SUPERVISED=1 识别身份，命令行参数原样传递。
func runSupervisor() int {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "无法确定可执行文件路径: %s\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	sup := lifecycle.NewSupervisor(lifecycle.Options{
		Exe:  exe,
		Args: os.Args[1:],
	})
	return sup.Run(ctx)
}

func handleStatusCommand(args []string) {
	flags, err := cmd.ParseStatusFlags(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: %s\n", err)
		os.Exit(1)
	}

	if err := cmd.RunStatus(flags); err != nil {
		fmt.Fprintf(os.Stderr, "错误: %s\n", err)
		os.Exit(1)
	}
}

func handleTailCommand(args []string) {
	flags, err := cmd.ParseTailFlags(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: %s\n", err)
		os.Exit(1)
	}

	if err := cmd.RunTail(flags); err != nil {
		fmt.Fprintf(os.Stderr, "错误: %s\n", err)
		os.Exit(1)
	}
}

// openRepos 为需要访问数据库的子命令加载配置并打开数据库，返回全部 Repos。
func openRepos(homeDir string) *repofactory.Repos {
	boot, err := config.LoadBootstrap(homeDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "加载配置失败: %s\n", err)
		os.Exit(1)
	}
	sqlxDB, dbDialect, err := db.Open(boot.Database, homeDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "初始化数据库失败: %s\n", err)
		os.Exit(1)
	}
	// Note: sqlxDB is intentionally not closed here; the process exits after the command.
	return repofactory.NewRepos(sqlxDB, dbDialect, homeDir)
}

func handleUserCommand(args []string) {
	flags, err := cmd.ParseUserFlags(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: %s\n", err)
		os.Exit(1)
	}
	homeDir := cmd.GetDefaultHome()
	repos := openRepos(homeDir)
	if err := cmd.RunUserReset(flags, repos.User, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "错误: %s\n", err)
		os.Exit(1)
	}
}

func handlePluginsCommand(args []string) {
	if len(args) == 0 {
		code, err := cmd.RunPluginsShell(cmd.GetDefaultHome(), cmd.PluginsShellOptions{})
		if err != nil {
			fmt.Fprintf(os.Stderr, "错误: %s\n", err)
			os.Exit(1)
		}
		os.Exit(code)
	}

	switch args[0] {
	case "-h", "--help":
		cmd.PrintPluginsHelp()
		return
	case "init":
		flags, err := cmd.ParsePluginsInitFlags(args[1:])
		if err != nil {
			fmt.Fprintf(os.Stderr, "错误: %s\n", err)
			os.Exit(1)
		}
		opts := cmd.PluginsInitOptions{Python: flags.Python}
		if err := cmd.RunPluginsInit(cmd.GetDefaultHome(), opts); err != nil {
			fmt.Fprintf(os.Stderr, "错误: %s\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "未知子命令: %s\n\n", args[0])
		cmd.PrintPluginsHelp()
		os.Exit(1)
	}
}

func handleInitCommand(args []string) {
	_, err := cmd.ParseInitFlags(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: %s\n", err)
		os.Exit(1)
	}

	if err := cmd.RunInit(cmd.GetDefaultHome()); err != nil {
		fmt.Fprintf(os.Stderr, "错误: %s\n", err)
		os.Exit(1)
	}
}

func startServer(homeDir string, port int, role lifecycle.Role) {
	// Ensure home directory exists
	if err := os.MkdirAll(homeDir, 0755); err != nil {
		fmt.Fprintf(os.Stderr, "无法创建工作目录: %s\n", err)
		os.Exit(1)
	}

	// 读取 bootstrap 配置；老部署首次启动时先做文件侧迁移
	legacy, err := config.MigrateLegacy(homeDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "迁移老配置文件失败: %s\n", err)
		os.Exit(1)
	}
	boot, err := config.LoadBootstrap(homeDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "无法加载配置: %s\n", err)
		os.Exit(1)
	}

	// Override port if specified
	if port > 0 {
		boot.Server.Port = port
	}

	// Resolve log directory path (before logger initialization)
	boot.Logging.File.Directory = config.ResolvePath(boot.Logging.File.Directory, homeDir)

	// Initialize logger
	log := logger.New(boot.Logging)
	logger.SetDefault(log)
	defer log.Sync()

	log.Info("Groot Agent 启动中...",
		zap.String("home", homeDir),
		zap.String("config", filepath.Join(homeDir, config.BootstrapFileName)),
	)
	if legacy != nil {
		log.Info("已从 config.yaml/env.yaml 迁移到 bootstrap.yaml，老文件保留原地，确认后可删除")
	}
	log.Info("进程模式", zap.String("mode", role.ProcessMode()), zap.Int("pid", os.Getpid()))
	startedAt := time.Now()
	ctrl := lifecycle.NewController(role)

	// Initialize skills via eino skill middleware
	skillsDir := filepath.Join(homeDir, "skills")
	if err := os.MkdirAll(skillsDir, 0755); err != nil {
		log.Error("无法创建 Skills 目录", zap.Error(err))
	}

	// Create local filesystem backend
	localBackend, err := local.NewBackend(context.Background(), &local.Config{})
	if err != nil {
		log.Error("无法创建文件系统后端", zap.Error(err))
	}

	// Create skill backend (scans {skillsDir}/*/SKILL.md)
	// Wrap local backend with symlink support for skill directories
	symlinkBackend := filesystem.NewSymlinkBackend(localBackend)
	skillBackend, err := einoskill.NewBackendFromFilesystem(context.Background(), &einoskill.BackendFromFilesystemConfig{
		Backend: symlinkBackend,
		BaseDir: skillsDir,
	})
	if err != nil {
		log.Error("无法创建Skill后端", zap.Error(err))
	}

	// Create skill middleware with custom system prompt
	// Skill metadata (name + description) is injected into the system prompt so the LLM
	// always sees available skills. Full skill content is still loaded on demand via the
	// skill tool, preserving progressive disclosure.
	skillMiddleware, err := einoskill.NewMiddleware(context.Background(), &einoskill.Config{
		Backend: skillBackend,
		CustomSystemPrompt: func(ctx context.Context, toolName string) string {
			matters, err := skillBackend.List(ctx)
			if err != nil || len(matters) == 0 {
				return ""
			}

			var b strings.Builder
			b.WriteString("## 可用 Skill\n\n")
			b.WriteString("以下 Skill 提供专业能力和结构化工作流程。")
			b.WriteString("当用户请求与某个 Skill 描述匹配时，必须使用 `" + toolName + "` 工具加载完整指令后执行。\n\n")
			b.WriteString("| Skill | 描述 |\n")
			b.WriteString("|-------|------|\n")
			for _, m := range matters {
				b.WriteString("| **" + m.Name + "** | " + m.Description + " |\n")
			}
			b.WriteString("\n")
			b.WriteString("**重要**：以上仅为概要，完整操作指令需通过 `" + toolName + "(\"<名称>\")` 工具获取。")
			b.WriteString("匹配到 Skill 时必须先加载再执行，不要跳过。\n")
			return b.String()
		},
	})
	if err != nil {
		log.Error("无法创建Skill中间件", zap.Error(err))
	}

	// Log skill count
	if skillBackend != nil {
		matters, listErr := skillBackend.List(context.Background())
		if listErr == nil {
			log.Info("Skills 加载完成", zap.Int("count", len(matters)), zap.String("dir", skillsDir))
		}
	}

	// Initialize MCP manager
	mcpMgr := mcp.NewManager(log)

	// Load MCP configs (fixed directory: {GROOT_HOME}/mcp)
	mcpDir := filepath.Join(homeDir, "mcp")
	if err := mcpMgr.LoadAll(mcpDir); err != nil {
		log.Error("无法加载MCP配置", zap.Error(err))
	}
	log.Info("MCP 加载完成", zap.Int("count", mcpMgr.Count()), zap.String("dir", mcpDir))

	// Initialize database and repositories
	sqlxDB, dbDialect, err := db.Open(boot.Database, homeDir)
	if err != nil {
		log.Error("无法初始化数据库", zap.Error(err))
		os.Exit(1)
	}
	defer sqlxDB.Close()
	repos := repofactory.NewRepos(sqlxDB, dbDialect, homeDir)
	log.Info("数据库初始化完成", zap.Int("dialect", int(dbDialect)))

	// 配置读取入口：静态层与配置表的差异由它屏蔽，全进程共用一个实例。
	// 在 repos 之后构造，因为运行时配置的读取依赖配置表仓储。
	settings := setting.New(*boot, repos.Setting)

	// 老部署首次启动：把老 config.yaml 的业务项写入配置表（只写表内没有的键）
	if legacy != nil {
		if err := settings.ImportLegacy(context.Background(), legacy); err != nil {
			// 文件侧迁移已完成（bootstrap.yaml 已生成），重启不会自动重试表侧迁移；
			// 老文件仍在原地，删除 bootstrap.yaml 后重启即可重新触发完整迁移
			log.Error("迁移业务配置到配置表失败；重启不会自动重试，请删除 bootstrap.yaml 后重新启动以重新迁移", zap.Error(err))
			fmt.Fprintf(os.Stderr, "迁移业务配置到配置表失败；重启不会自动重试，请删除 bootstrap.yaml 后重新启动以重新迁移: %s\n", err)
			os.Exit(1)
		}
		log.Info("业务配置已迁入配置表")
	}

	// JWT 签名密钥存于配置表：缺失时生成（首启或老版本升级），幂等
	if _, err := settings.EnsureAuthSecret(context.Background()); err != nil {
		log.Error("初始化认证密钥失败", zap.Error(err))
		os.Exit(1)
	}

	// 组装完整配置视图：bootstrap 静态项 + 配置表业务项（启动时快照）
	cfg, err := settings.AssembleConfig(context.Background())
	if err != nil {
		log.Error("组装配置失败", zap.Error(err))
		os.Exit(1)
	}

	// 模型配置业务层：模型配置唯一存储于数据库，每次使用实时读取
	modelService := llm.NewModelService(repos.Model)

	// Initialize memory manager
	memMgr := memory.NewManager(log, repos.Memory)
	log.Info("Memory 初始化完成")

	// Initialize runtime state
	runtimeState := agent.NewRuntimeState()

	// Load sub-agents (fixed directory: {GROOT_HOME}/subagents)
	subAgentDir := filepath.Join(homeDir, "subagents")
	subAgentReg := agent.BuildSubAgentRegistry(context.Background(), subAgentDir, cfg.SubAgent, modelService, log)
	log.Info("SubAgents 加载完成", zap.Strings("agents", subAgentReg.Names()))

	// Create executor (used by both API server and schedule runner)
	exec := agent.NewExecutor(homeDir, memMgr, []adk.ChatModelAgentMiddleware{skillMiddleware}, mcpMgr, subAgentReg, runtimeState, modelService, settings, log)

	// Declare schedule module variables (used by leader callbacks and API server)
	var sched *scheduler.Scheduler
	var scheduleMgr *schedule.Manager
	var scheduleEngine *schedule.Engine
	var scheduleStorage *schedule.Storage
	var scheduleRunner *schedule.Runner
	// 集群消息服务：在 clusterInst 创建后赋值，startLeaderTasks 闭包中引用
	var clusterMsg *cluster.MessageService

	// Initialize schedule module (storage and runner needed regardless of leader status)
	scheduleStorage = schedule.NewStorage(repos.Schedule, log)
	scheduleRunner = schedule.NewRunner(exec, memMgr, scheduleStorage, log)

	// Define leader task callbacks
	startLeaderTasks := func() {
		maxConcurrent := cfg.Schedule.MaxConcurrentTasks
		if maxConcurrent <= 0 {
			maxConcurrent = 10
		}
		var err error
		sched, err = scheduler.New(log, maxConcurrent)
		if err != nil {
			log.Error("无法创建调度器", zap.Error(err))
			return
		}

		scheduleEngine = schedule.NewEngine(sched, scheduleRunner, scheduleStorage, log)
		if err := scheduleEngine.Start(); err != nil {
			log.Error("无法启动调度引擎", zap.Error(err))
			return
		}

		// Register sync task
		syncInterval, _ := time.ParseDuration(cfg.Schedule.SyncInterval)
		if syncInterval <= 0 {
			syncInterval = 30 * time.Second
		}
		sched.AddDuration(syncInterval, gocron.NewTask(schedule.NewSyncTask(scheduleEngine, scheduleStorage, log)), "system-sync", "sync")

		// Register cluster message cleanup (daily 03:00, leader only; retention 见 cluster.messageRetention)
		if clusterMsg != nil {
			sched.AddDaily(3, 0, gocron.NewTask(cluster.NewMessageCleanupTask(clusterMsg, log)),
				"system-cluster-message-cleanup", "cleanup")
		} else {
			// 正常接线下不可达：clusterMsg 必须在 clusterInst.Join 之前赋值
			log.Error("集群消息服务未挂接,跳过清理任务注册")
		}

		// 调度工具一律注册，可见性交给门控每次求值：
		// 开关是「是否允许在对话中创建定时任务」的策略判断，改完下一次对话即生效，
		// 不必重启。注册与否若跟着开关走，就又变成了启动期决定。
		scheduleMgr = schedule.NewManager(scheduleStorage, scheduleEngine, scheduleRunner, log)
		mcpMgr.SetBuiltinGate(mcp.BuiltinGroupSchedule, func() bool {
			// 读表加超时：DB 挂起时不能让取工具无限等待，超时同样走默认值回退
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			sc, err := settings.Schedule(ctx)
			if err != nil {
				// 配置表读取失败时按代码默认值（关闭）判定，一次查询失败不应打开本应关闭的功能
				log.Warn("读取调度开关失败,按代码默认值处理", zap.Error(err))
				return false
			}
			return sc.Enabled
		})
		scheduleTools := schedule.NewScheduleTools(scheduleMgr)
		mcpMgr.RegisterBuiltinTools(scheduleTools)
		log.Info("调度工具已注册", zap.Int("count", len(scheduleTools)))

		sched.Start()
		log.Info("统一调度器已启动 (Leader)",
			zap.Int("max_concurrent", maxConcurrent),
		)
	}

	stopLeaderTasks := func() {
		if sched != nil {
			if err := sched.Stop(); err != nil {
				log.Error("无法停止调度器", zap.Error(err))
			}
			sched = nil
		}
		if scheduleMgr != nil {
			mcpMgr.UnregisterBuiltinTools()
			scheduleMgr = nil
		}
	}

	// Check if port is available before starting
	addr := net.JoinHostPort(cfg.Server.Host, strconv.Itoa(cfg.Server.Port))
	conn, err := net.Dial("tcp", addr)
	if err == nil {
		conn.Close()
		log.Error("端口已被占用",
			zap.String("host", cfg.Server.Host),
			zap.Int("port", cfg.Server.Port))
		fmt.Fprintf(os.Stderr, "错误: 端口 %d 已被占用\n", cfg.Server.Port)
		fmt.Fprintf(os.Stderr, "提示: 请检查是否有其他 Groot 进程运行，或使用 -p 指定其他端口\n")
		os.Exit(1)
	}

	// Initialize cluster
	// server.host 是监听地址，0.0.0.0/:: 不可作为成员地址登记，需解析为本机真实 IP
	clusterInst := cluster.New(cluster.ResolveAdvertiseHost(cfg.Server.Host), cfg.Server.Port, log, repos.Member)
	clusterInst.SetCallbacks(startLeaderTasks, stopLeaderTasks)

	// 集群消息服务必须在 Join 之前挂接：Join 会同步触发 register → onBecomeLeader，
	// 且心跳 goroutine 启动后不再允许修改 Cluster 的挂接字段。
	clusterMsg = cluster.NewMessageService(repos.ClusterMessage, log, clusterInst.RegID)
	clusterInst.SetMessageService(clusterMsg)
	// 生命周期指令处理器（重启）：模块名 lifecycle，早于 startedAt 的指令被忽略
	clusterMsg.RegisterHandler(lifecycle.ModuleName, lifecycle.NewClusterHandler(ctrl, startedAt, log))
	// 对话指令处理器（跨节点取消）：模块名 chat，本地未命中不算错误
	clusterMsg.RegisterHandler(agent.ClusterModuleName, agent.NewClusterHandler(runtimeState, log))

	if err := clusterInst.Join(context.Background()); err != nil {
		log.Error("加入集群失败", zap.Error(err))
	}

	log.Info("集群状态",
		zap.String("role", clusterInst.Role()),
		zap.String("reg_id", clusterInst.RegID()),
	)

	// Python 插件管理器：在配置组装之后、创建 API server 之前构造，
	// 使路由注册与鉴权权限解析能看到本次启动发现的插件。
	pluginMgr := plugin.NewManager(plugin.Options{HomeDir: homeDir, Log: log, LogLevel: cfg.Logging.Level})

	// Create API server
	srv := api.NewServer(*cfg, homeDir, log, memMgr, runtimeState, skillBackend, skillMiddleware, mcpMgr, exec, subAgentReg, &scheduleMgr, repos.User, modelService, repos.APIKey, repos.Member, repos.SyncResource, settings, clusterInst, role, pluginMgr)

	// 停止来源 1：操作系统信号
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		// 按信号计数而不是查 ctrl.Stopping()：受监督模式下 Ctrl+C 会同时打到两个进程，
		// 工作进程可能先经管道 EOF 进入停止态，此时它收到的第一个信号不应被当作"再次收到"。
		n := 0
		for sig := range sigCh {
			n++
			if n > 1 {
				// 优雅关闭进行中再次收到信号：视为使用者要求立刻退出，不再等待
				log.Warn("关闭过程中再次收到信号，强制退出", zap.String("signal", sig.String()))
				log.Sync()
				os.Exit(1)
			}
			log.Info("收到信号，准备关闭", zap.String("signal", sig.String()))
			ctrl.RequestStop(lifecycle.ReasonSignal) // 已在停止中则为 no-op
		}
	}()

	// 停止来源 2：监督进程关闭了 stdin 管道（仅受监督模式；单进程的 stdin 可能是终端或 /dev/null）
	if role == lifecycle.RoleWorker {
		lifecycle.WatchStdin(os.Stdin, func() {
			log.Info("监督进程已关闭管道，准备关闭")
			ctrl.RequestStop(lifecycle.ReasonSupervisorClosed)
		})
	}

	// 停止来源 3：重启指令，由 lifecycle.ClusterHandler 调用 ctrl.RequestRestart()

	// 唯一的关闭流程：等第一个停止原因，然后按固定顺序释放资源
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		reason := <-ctrl.Done()
		log.Info("开始关闭", zap.String("reason", reason.String()), zap.Int("exit_code", reason.ExitCode()))

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		// Leave cluster before shutting down
		clusterInst.Leave()

		// Stop server（使 srv.Start() 返回）
		srv.Stop(ctx)

		// Stop Python 插件进程（ctx 已带 30s 超时）
		pluginMgr.Stop(ctx)

		// Close MCP clients
		mcpMgr.Close()

		// Close sub-agent registry (closes per-agent MCP managers)
		if subAgentReg != nil {
			subAgentReg.Close()
		}

		log.Info("Groot Agent 已关闭")
	}()

	// Start server
	log.Info("API 服务启动",
		zap.String("host", cfg.Server.Host),
		zap.Int("port", cfg.Server.Port),
	)
	// 拉起 Python 插件进程（异步）：失败只体现在健康检查与插件状态，不阻断主服务
	go pluginMgr.Start(context.Background())

	err = srv.Start()

	// 已有停止原因：Start 的返回值是关闭的副产物，不作为错误处理；
	// 等关闭流程跑完，显式刷新日志、关库，再以该原因的退出码退出（os.Exit 不执行 defer）。
	if ctrl.Stopping() {
		<-shutdownDone
		code := ctrl.Reason().ExitCode()
		log.Info("进程退出", zap.Int("exit_code", code))
		log.Sync()
		sqlxDB.Close()
		os.Exit(code)
	}
	if err != nil {
		log.Error("服务启动失败", zap.Error(err))
		// Python 插件已在异步拉起，监听失败时主动收尾，不留下靠生命线才退出的子进程。
		stopCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		pluginMgr.Stop(stopCtx)
		cancel()
		os.Exit(1)
	}
}

func printHelp() {
	fmt.Println("用法: groot [选项] <子命令>")
	fmt.Println()
	fmt.Println("子命令:")
	fmt.Println("  init              初始化工作目录")
	fmt.Println("  status            查看运行中实例的状态")
	fmt.Println("  tail              实时日志查看")
	fmt.Println("  user              管理 Web 登录用户（reset）")
	fmt.Println("  plugins           进入 Python 插件环境 / 插件环境管理")
	fmt.Println()
	fmt.Println("选项:")
	fmt.Println("  -p, --port <port> HTTP端口 (默认配置文件值)")
	fmt.Println("  --single-process  单进程运行（无监督进程，不支持 Web 重启；调试或容器托管场景使用）")
	fmt.Println("  -h, --help        显示帮助")
	fmt.Println("  -v, --version     显示版本")
	fmt.Println()
	fmt.Println("init 子命令选项:")
	fmt.Println("  -h, --help        显示 init 子命令帮助")
	fmt.Println()
	fmt.Println("status 子命令选项:")
	fmt.Println("  -p <port>        指定 Groot 服务端口")
	fmt.Println("  -h, --help        显示 status 子命令帮助")
	fmt.Println()
	fmt.Println("user 子命令:")
	fmt.Println("  reset             重置 Web 登录用户（删除用户表全部数据，-y 跳过确认）")
	fmt.Println()
	fmt.Println("plugins 子命令:")
	fmt.Println("  无子命令          进入 Python 插件环境（工作目录 {GROOT_HOME}/plugins，共享虚拟环境已激活）")
	fmt.Println("  init              初始化 Python 插件环境（目录布局、共享虚拟环境、基础依赖）")
	fmt.Println("  --py <路径>       指定 Python 解释器（plugins init 使用）")
	fmt.Println()
	fmt.Println("tail 子命令选项:")
	fmt.Println("  -n <N>            显示最近 N 行日志 (默认 100)")
	fmt.Println("  -l <level>        按日志级别过滤 (error/warn/info/debug)")
	fmt.Println("  -k <keyword>      按关键词过滤")
	fmt.Println("  -h, --help        显示 tail 子命令帮助")
	fmt.Println()
	fmt.Println("环境变量:")
	fmt.Println("  GROOT_HOME        工作目录")
	fmt.Println()
	fmt.Println("示例:")
	fmt.Println("  groot                         # 使用默认配置启动服务")
	fmt.Println("  groot init                    # 初始化默认工作目录 ~/.groot")
	fmt.Println("  groot status                  # 查看实例状态")
	fmt.Println("  groot status -p 9090          # 查看 9090 端口实例状态")
	fmt.Println("  groot -p 9090                 # 指定端口启动服务")
	fmt.Println("  groot tail                    # 显示最近 100 行日志")
	fmt.Println("  groot tail -n 50 -l error     # 显示最近 50 行错误日志")
	fmt.Println("  groot plugins                 # 进入 Python 插件环境")
	fmt.Println("  groot plugins init            # 初始化 Python 插件环境")
	fmt.Println("  groot --single-process        # 单进程运行，不启动监督进程")
}

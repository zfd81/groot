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
	"syscall"
	"time"

	"go.uber.org/zap"

	"github.com/go-co-op/gocron/v2"

	"github.com/zfd81/groot/internal/agent"
	"github.com/zfd81/groot/internal/agentdir"
	"github.com/zfd81/groot/internal/api"
	"github.com/zfd81/groot/internal/cluster"
	"github.com/zfd81/groot/internal/cmd"
	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/db"
	"github.com/zfd81/groot/internal/lifecycle"
	"github.com/zfd81/groot/internal/llm"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/memory"
	"github.com/zfd81/groot/internal/monitoring"
	"github.com/zfd81/groot/internal/plugin"
	"github.com/zfd81/groot/internal/repo/monitoringmemberdb"
	"github.com/zfd81/groot/internal/repo/repofactory"
	"github.com/zfd81/groot/internal/scheduler"
	"github.com/zfd81/groot/internal/setting"
)

var (
	port        int
	showHelp    bool
	showVersion bool
)

func init() {
	flag.IntVar(&port, "p", 0, "HTTP端口 (默认配置文件值)")
	flag.IntVar(&port, "port", 0, "HTTP端口 (默认配置文件值)")
	flag.BoolVar(&showHelp, "h", false, "显示帮助")
	flag.BoolVar(&showHelp, "help", false, "显示帮助")
	flag.BoolVar(&showVersion, "v", false, "显示版本")
	flag.BoolVar(&showVersion, "version", false, "显示版本")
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
	role := lifecycle.DetectRole(os.Getenv(lifecycle.EnvSupervised))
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
	case "create":
		flags, err := cmd.ParsePluginsCreateFlags(args[1:])
		if err != nil {
			fmt.Fprintf(os.Stderr, "错误: %s\n", err)
			os.Exit(1)
		}
		if err := cmd.RunPluginsCreate(cmd.GetDefaultHome(), flags, cmd.PluginsCreateOptions{In: os.Stdin, Out: os.Stdout}); err != nil {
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
	ctrl := lifecycle.NewController()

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

	// 加载全部 Agent（固定目录 {GROOT_HOME}/agents），各自带自己的 skills 与 MCP
	agentsDir := filepath.Join(homeDir, agentdir.AgentsDir)
	reg := agent.BuildAgentRegistry(context.Background(), agentsDir, cfg.Delegation, modelService, log)
	log.Info("Agents 加载完成", zap.Strings("agents", reg.Names()), zap.String("dir", agentsDir))

	// Create executor (used by API server)
	exec := agent.NewExecutor(memMgr, reg, runtimeState, settings, log)

	// 统一调度器：仅由 Leader 启动
	var sched *scheduler.Scheduler
	// 集群消息服务：在 clusterInst 创建后赋值，startLeaderTasks 闭包中引用
	var clusterMsg *cluster.MessageService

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

		// Register cluster message cleanup (daily 03:00, leader only; retention 见 cluster.messageRetention)
		if clusterMsg != nil {
			sched.AddDaily(3, 0, gocron.NewTask(cluster.NewMessageCleanupTask(clusterMsg, log)),
				"system-cluster-message-cleanup", "cleanup")
		} else {
			// 正常接线下不可达：clusterMsg 必须在 clusterInst.Join 之前赋值
			log.Error("集群消息服务未挂接,跳过清理任务注册")
		}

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

	// 独立资源监控：只读成员清单，Join 后启动；与心跳没有 tick、锁或写接口共享。
	monitorIdentity := monitoring.ResolveHostIdentityForStartup(cluster.ResolveAdvertiseHost(cfg.Server.Host), os.Hostname, log)
	monitorCollector := monitoring.NewCollector(
		monitoringmemberdb.New(sqlxDB, dbDialect),
		repos.InstanceMetric,
		monitoring.NewGopsutilSampler(),
		clusterInst.RegID,
		monitorIdentity,
		log,
	)
	monitorCtx, stopMonitor := context.WithCancel(context.Background())
	monitorCollector.Start(monitorCtx)

	// 监控聚合服务：与 Collector 共享同一只读成员视图和指标仓储。
	monitorOverviewSvc := monitoring.NewOverviewService(monitoringmemberdb.New(sqlxDB, dbDialect), repos.InstanceMetric)

	// Python 插件管理器：在配置组装之后、创建 API server 之前构造，
	// 使路由注册与鉴权权限解析能看到本次启动发现的插件。
	pluginMgr := plugin.NewManager(plugin.Options{HomeDir: homeDir, Log: log, LogLevel: cfg.Logging.Level})

	// Create API server
	srv := api.NewServer(*cfg, homeDir, log, memMgr, runtimeState, exec, reg, repos.User, modelService, repos.APIKey, repos.Member, repos.SyncResource, settings, clusterInst, role, pluginMgr, monitorOverviewSvc)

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

	// 停止来源 2：监督进程关闭了 stdin 管道（仅工作进程）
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

		// Stop independent monitoring before Leave removes the self member row.
		stopMonitor()
		monitorCollector.Stop()

		// Leave cluster before shutting down
		clusterInst.Leave()

		// Stop server（使 srv.Start() 返回）
		srv.Stop(ctx)

		// Stop Python 插件进程（ctx 已带 30s 超时）
		pluginMgr.Stop(ctx)

		// 关闭注册表：释放全部 Agent 的 MCP 连接
		reg.Close()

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
		// HTTP 启动失败也要先停监控，再移除集群成员和清理插件。
		stopMonitor()
		monitorCollector.Stop()
		clusterInst.Leave()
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
	fmt.Println("  -h, --help        显示帮助")
	fmt.Println("  -v, --version     显示版本")
	fmt.Println()
	fmt.Println("init 子命令选项:")
	fmt.Println("  -h, --help        显示 init 子命令帮助")
	fmt.Println()
	fmt.Println("status 子命令选项:")
	fmt.Println("  -p <port>         指定 Groot 服务端口")
	fmt.Println("  -h, --help        显示 status 子命令帮助")
	fmt.Println()
	fmt.Println("user 子命令:")
	fmt.Println("  reset             重置 Web 登录用户（删除用户表全部数据，-y 跳过确认）")
	fmt.Println()
	fmt.Println("plugins 子命令:")
	fmt.Println("  无子命令          进入 Python 插件环境（工作目录 {GROOT_HOME}/plugins，共享虚拟环境已激活）")
	fmt.Println("  init              初始化 Python 插件环境（目录布局、共享虚拟环境、基础依赖）")
	fmt.Println("  create            在 {GROOT_HOME}/plugins 下创建插件骨架")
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
	fmt.Println("  groot plugins create word-count  # 创建插件骨架")
}

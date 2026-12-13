package agent

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"

	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/mcp"
	"github.com/zfd81/groot/internal/memory"
	"github.com/zfd81/groot/internal/setting"
)

// TaskStatus represents task status (temporary definition until memory module)
type TaskStatus string

const (
	StatusRunning   TaskStatus = "running"
	StatusCompleted TaskStatus = "completed"
	StatusFailed    TaskStatus = "failed"
	StatusCancelled TaskStatus = "cancelled"
)

// MultimodalContent carries attachment data for multimodal LLM processing
type MultimodalContent struct {
	Type           string // image, audio, video, file
	Name           string
	MIMEType       string // e.g. "image/png", "audio/wav"
	Base64Data     string // Base64 encoded binary data (for image/audio/video)
	DecodedContent string // decoded text content (for file type, already base64-decoded)
}

// Task represents a task (temporary definition until memory module)
type Task struct {
	ID                 string
	Instruction        string
	Prompt             string
	Status             TaskStatus
	StartTime          time.Time
	EndTime            *time.Time
	Duration           int
	Result             string
	Error              *TaskError
	Steps              []StepRecord
	MultiModalContents []MultimodalContent // carried for multimodal LLM processing
	Caller             string
	Progress           *ProgressInfo
	Round              int
	HistoryMessages    []memory.Message
	CallerHistory      []memory.Message // 调用方在 messages 中提供的历史，接在服务端上下文之后
	ModelName          string           // 请求显式指定的模型，未指定为空
	ResolvedModel      string           // 本次执行实际使用的模型，由 Execute 回写
	AgentName          string           // 执行者的 Agent 名；空或 "groot" 即 groot
	DisableTools       bool             // 请求级工具开关：true 时不挂 MCP 工具、call_agent 与 skill 中间件
}

// TaskError represents task error
type TaskError struct {
	Code    string
	Message string
}

// StepRecord represents execution step
type StepRecord struct {
	StepID       string
	Type         string
	Name         string
	StartTime    *time.Time
	EndTime      *time.Time
	Status       TaskStatus
	NestingLevel int
	Error        *TaskError
}

// ProgressInfo represents task progress
type ProgressInfo struct {
	CurrentStep    string
	StepsCompleted int
	Percentage     int
}

// Executor 执行一次顶层请求：解析执行者、装配、运行并落库整棵委派树。
type Executor struct {
	memoryManager *memory.Manager
	registry      *AgentRegistry
	runtimeState  *RuntimeState
	settings      *setting.Settings
	logger        *logger.Logger
}

// NewExecutor creates a new task executor
func NewExecutor(memMgr *memory.Manager, registry *AgentRegistry, runtime *RuntimeState, settings *setting.Settings, log *logger.Logger) *Executor {
	// runtime 为 nil 时补一个空状态：Execute 的已结束计数与委派作用域始终有可用依赖，
	// 调用方无需做空值特判；该独立实例不影响其他执行器持有的 RuntimeState。
	if runtime == nil {
		runtime = NewRuntimeState()
	}
	return &Executor{
		memoryManager: memMgr,
		registry:      registry,
		runtimeState:  runtime,
		settings:      settings,
		logger:        log,
	}
}

// CodeExecutionError 是顶层执行失败（运行期错误）的错误码，对外导出供 API 层复用。
const CodeExecutionError = "execution_error"

// emptyResultText 是顶层执行者没有输出任何正文时的结果。
const emptyResultText = "任务执行完成，但未获得明确结果"

// delegationLimits 返回本次请求的最大委派深度与单次委派超时。
// 深度非正取 3；超时无法解析或非正取 5 分钟。
func delegationLimits(cfg config.DelegationConfig) (maxDepth int, execTimeout time.Duration) {
	maxDepth = cfg.MaxDepth
	if maxDepth <= 0 {
		maxDepth = 3
	}
	execTimeout, _ = time.ParseDuration(cfg.ExecTimeout)
	if execTimeout <= 0 {
		execTimeout = 5 * time.Minute
	}
	return maxDepth, execTimeout
}

// Execute 执行一次顶层请求，结束后把状态、结果、错误与实际模型回写到 task。
// events 为事件写出目标（SSE / 聚合 / 丢弃）；传 nil 时按 NopEventWriter 处理。
// task.StartTime 为零值时取当前时间并回写到 task。
func (e *Executor) Execute(parentCtx context.Context, sessionID string, task *Task, events EventWriter) {
	// 已结束计数：顶层执行的统一退出路径，每次调用恰好 +1，无论正常完成、失败还是取消。
	// 它表示执行已结束，不要求客户端成功接收完整响应，也不要求对话记录保存成功。
	// 子 Agent 委派与工具调用不经过本方法，不会重复计数。
	if e.runtimeState != nil {
		defer e.runtimeState.MarkChatCompleted()
	}

	if events == nil {
		events = NopEventWriter()
	}

	// 派生携带 session_id 的会话级 logger，本次执行链路统一使用
	sessionLog := e.logger.With(zap.String("session_id", sessionID))

	// 请求级禁用工具时显式记录一次，便于排障时区分「模型没调工具」与「请求禁用了工具」。
	if task.DisableTools {
		sessionLog.Info("请求级禁用工具：本回合不挂载任何工具", zap.String("chat_id", task.ID))
	}

	// 运行时配置在每次执行开始时读一次，本次执行内保持一致：
	// 中途被改动不影响正在跑的对话，下一次对话即用新值。
	// 读取失败退回 YAML 值，配置表故障不该让对话无法执行。
	rt, err := e.settings.Runtime(parentCtx)
	if err != nil {
		sessionLog.Error("读取运行时配置失败，本次执行使用 YAML 默认值", zap.Error(err))
		rt = e.settings.RuntimeStatic()
	}
	ctx, cancel := context.WithCancel(logger.NewContext(parentCtx, sessionLog))
	defer cancel()
	// 请求级熔断状态随本次执行存活：同一请求内的 MCP 失败计数共享，
	// 请求结束即丢弃，不跨请求、不跨用户。
	ctx = mcp.WithRequestState(ctx)

	// 解析执行者：空名或 groot 取 groot，其余取注册表中的同名条目
	entry, _, found := e.registry.Get(task.AgentName)
	rootAgentName := task.AgentName
	if found {
		rootAgentName = entry.Name
	}
	// 调用方未设置开始时间时，以执行开始的时刻为准，落库的 started_at 与耗时才真实
	if task.StartTime.IsZero() {
		task.StartTime = time.Now()
	}
	// 根节点先于装配登记：装配会把实际模型记到它上面
	tree := NewExecutionTree(task.ID, rootAgentName, task.Instruction, task.StartTime)

	// streamClosed 记录 Engine 是否已经写出流的结尾（usage 与 [DONE]）。
	// Engine 只在返回 nil error 时写出；其余出口（执行者不存在、装配失败、运行出错）由下方补上，
	// 保证每条路径上 [DONE] 恰好一次、有用量时 usage 恰好一次且在它之前。
	var runErr error
	streamClosed := false
	cancelled := false
	if !found {
		sessionLog.Error("Agent 不可用", zap.String("agent_name", task.AgentName))
		runErr = &RunError{Code: CodeAgentUnavailable, Message: msgAgentUnavailable}
	} else {
		streamClosed, cancelled, runErr = e.run(ctx, sessionID, task, entry, tree, rt, events, sessionLog)
	}

	root := tree.RootChatID()
	switch {
	case ctx.Err() != nil || cancelled:
		// 请求断开、用户停止与上层超时都记为取消；引擎在请求 ctx 仍存活时报告
		// Cancelled（错误链里出现 context.Canceled）同样按取消收尾，不写 error 事件。
		task.Status = StatusCancelled
		tree.Finish(root, "", string(StatusCancelled), nil, time.Now())
	case runErr != nil:
		var re *RunError
		if !errors.As(runErr, &re) {
			// 装配期等未归类的错误同样先经终止判定：模型缺失/禁用归为 agent_unavailable，
			// 其余归为 execution_error。classifyTermination 对取消返回 nil，此时用兜底码。
			if re = classifyTermination(ctx, runErr); re == nil {
				re = &RunError{Code: CodeExecutionError, Message: msgExecution, Cause: runErr}
			}
		}
		// 堆栈与原始错误进日志；事件与记录只带面向用户的文案
		sessionLog.Error("Agent execution failed",
			zap.String("code", re.Code),
			zap.String("message", re.Message),
			zap.NamedError("cause", re.Cause),
		)
		// 错误必须到达事件流：否则用户界面表现为静默空回复
		if writeErr := events.WriteError(EventSource{}, re.Code, re.Message); writeErr != nil {
			sessionLog.Error("Failed to write SSE error: " + writeErr.Error())
		}
		task.Status = StatusFailed
		task.Error = &TaskError{Code: re.Code, Message: re.Message}
		// 最大步数耗尽时，该轮已产出的正文仍对用户有价值，随失败轮次落库
		result := ""
		if re.Code == CodeMaxIterationsExceeded {
			result = tree.Content(root)
		}
		task.Result = result
		tree.Finish(root, result, string(StatusFailed), task.Error, time.Now())
	default:
		// 只取顶层执行者自己的正文，被委派执行的输出不进入结果
		result := tree.Content(root)
		if result == "" {
			result = emptyResultText
		}
		task.Status = StatusCompleted
		task.Result = result
		tree.Finish(root, result, string(StatusCompleted), nil, time.Now())
	}

	if !streamClosed {
		// 已消耗的 token 是真实开销，出错与取消时同样下发
		if total := tree.TotalUsage(); total.Total > 0 {
			if writeErr := events.WriteUsage(total); writeErr != nil {
				sessionLog.Error("Failed to write SSE usage: " + writeErr.Error())
			}
		}
		if writeErr := events.WriteDone(); writeErr != nil {
			sessionLog.Error("Failed to write SSE done: " + writeErr.Error())
		}
	}

	if e.memoryManager != nil {
		rootRec, children := tree.Records(sessionID, task.Round, task.Caller, task.Prompt, time.Now())
		if saveErr := e.memoryManager.SaveChatTree(sessionID, rootRec, children); saveErr != nil {
			sessionLog.Error("保存对话记录失败: " + saveErr.Error())
		}
	}
}

// run 装配执行者并运行到结束。装配成功后把实际模型同步给事件输出与 task。
// streamClosed 报告 Engine 是否已写出流的结尾（usage 与 [DONE]）：它只在返回 nil error 时写出。
func (e *Executor) run(ctx context.Context, sessionID string, task *Task, entry *AgentEntry, tree *ExecutionTree,
	rt setting.RuntimeSettings, events EventWriter, log *logger.Logger) (streamClosed bool, cancelled bool, err error) {
	maxDepth, execTimeout := delegationLimits(rt.Delegation)
	var extraPrompt []string
	if task.Prompt != "" {
		extraPrompt = []string{task.Prompt}
	}
	ag, resolvedModel, err := entry.Build(ctx, BuildRequest{
		ExecutionID:  task.ID,
		RequestModel: task.ModelName,
		React:        rt.React,
		Chain:        []string{entry.Name},
		DisableTools: task.DisableTools,
		ExtraPrompt:  extraPrompt,
		Scope: &RunScope{
			Registry:     e.registry,
			Tree:         tree,
			SessionID:    sessionID,
			MaxTaskLen:   rt.Delegation.MaxTaskLength,
			MaxResultLen: rt.Delegation.MaxResultLength,
			MaxDepth:     maxDepth,
			ExecTimeout:  execTimeout,
			RuntimeState: e.runtimeState,
			Log:          log,
		},
	})
	if err != nil {
		return false, false, err
	}
	events.SetModel(resolvedModel)
	task.ResolvedModel = resolvedModel

	msgs := buildMessageList(task.Instruction, historyFor(task), task.MultiModalContents)
	res, err := NewEngine(EngineConfig{Log: log, Tree: tree}).Run(ctx, ag, msgs, newProgressCallback(ctx, events))
	if err != nil {
		return false, false, err
	}
	return true, res.Cancelled, nil
}

// historyFor 组装传给引擎的历史消息：服务端会话历史在前，调用方在 messages 中
// 提供的历史接在其后，末条 user 提问由引擎追加。
// 返回新切片，不修改 task 中两个切片的底层数组。
func historyFor(task *Task) []memory.Message {
	return append(append([]memory.Message{}, task.HistoryMessages...), task.CallerHistory...)
}

// convertSteps converts agent steps to memory steps
func convertSteps(steps []StepRecord) []memory.Step {
	result := make([]memory.Step, len(steps))
	for i, s := range steps {
		result[i] = memory.Step{
			StepID:       s.StepID,
			Type:         s.Type,
			Name:         s.Name,
			Status:       string(s.Status),
			NestingLevel: s.NestingLevel,
		}
		if s.Error != nil {
			result[i].Error = &memory.Error{
				Code:    s.Error.Code,
				Message: s.Error.Message,
			}
		}
		if s.StartTime != nil {
			result[i].StartTime = *s.StartTime
		}
		if s.EndTime != nil {
			result[i].EndTime = *s.EndTime
		}
	}
	return result
}

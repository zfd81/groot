package agent

import (
	"context"
	"fmt"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"go.uber.org/zap"

	"github.com/zfd81/groot/internal/llm"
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
	ModelName          string
	AgentName          string // Solo 模式时为子 Agent 名；编排模式空字符串
	DisableTools       bool   // 请求级工具开关：true 时不挂 MCP 工具、call_agent 与 skill 中间件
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

// Executor executes tasks with ReAct mode
type Executor struct {
	homeDir           string // GROOT_HOME 目录
	memoryManager     *memory.Manager
	middlewares       []adk.ChatModelAgentMiddleware
	mcpManager        *mcp.Manager
	subAgentRegistry  *SubAgentRegistry
	tokenAccumulators *TokenAccumulators
	runtimeState      *RuntimeState
	models            *llm.ModelService
	settings          *setting.Settings
	logger            *logger.Logger
}

// NewExecutor creates a new task executor
func NewExecutor(
	homeDir string,
	memMgr *memory.Manager,
	middlewares []adk.ChatModelAgentMiddleware,
	mcpMgr *mcp.Manager,
	subAgentReg *SubAgentRegistry,
	runtime *RuntimeState,
	models *llm.ModelService,
	settings *setting.Settings,
	log *logger.Logger,
) *Executor {
	return &Executor{
		homeDir:           homeDir,
		memoryManager:     memMgr,
		middlewares:       middlewares,
		mcpManager:        mcpMgr,
		subAgentRegistry:  subAgentReg,
		tokenAccumulators: NewTokenAccumulators(),
		runtimeState:      runtime,
		models:            models,
		settings:          settings,
		logger:            log,
	}
}

// shouldMountCallAgent 报告主 Agent 是否挂载 call_agent。
// 只有注册表非空时才挂载：没有任何可调度目标时，该工具只会诱导模型
// 编造子 Agent 名，而 eino 的工具错误会直接终止本轮 ReAct 图。
func shouldMountCallAgent(reg *SubAgentRegistry) bool {
	return reg != nil && reg.HasEntries()
}

// Execute starts task execution
// events 为事件写出目标（SSE / 聚合 / 丢弃）；传 nil 时按 NopEventWriter 处理。
func (e *Executor) Execute(parentCtx context.Context, sessionID string, task *Task, events EventWriter) {
	if events == nil {
		events = NopEventWriter()
	}

	// 派生携带 session_id 的会话级 logger，本次执行链路统一使用。
	// 同时放入 ctx，作为后续下游代码的取用入口（当前尚无 FromContext 消费方，
	// 实际带上 session_id 的路径是下方 CallAgentToolConfig.Log 与 EngineConfig.Log）。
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
	parentCtx = logger.NewContext(parentCtx, sessionLog)

	// Read SESSION.md content
	sessionMdContent := ""
	if e.memoryManager != nil {
		content, err := e.memoryManager.GetSessionMdContent(sessionID)
		if err == nil {
			sessionMdContent = content
		}
	}

	// 区分 Solo / 编排模式：
	// - Solo：task.AgentName 指向已注册子 Agent，使用其 Instruction/MCP/Skill 直接执行
	// - 编排（默认/主 Agent）：注册表非空时挂载 call_agent 工具并打开 EmitInternalEvents
	var (
		agentName           = MainAgentName
		agentMdContent      = ""
		mcpMgr              = e.mcpManager
		middlewares         = e.middlewares
		extraTools          []tool.BaseTool
		emitInternal        = false
		subAgentInstruction = ""
		soloErr             error
	)

	if task.AgentName != "" && task.AgentName != MainAgentName {
		// Solo 模式
		agentName = task.AgentName
		if e.subAgentRegistry == nil {
			soloErr = fmt.Errorf("子 Agent 注册表未初始化")
		} else if entry, ok := e.subAgentRegistry.Get(task.AgentName); !ok {
			soloErr = fmt.Errorf("子 Agent 不存在: %s", task.AgentName)
		} else {
			agentMdContent = entry.Instruction
			mcpMgr = entry.MCPManager
			// agent.md 显式声明的 model 在 Solo 模式下覆盖 task.ModelName，
			// 与 BuildAgentTool 中的 AgentMdModel 优先级语义一致。
			if entry.AgentMdModel != "" {
				task.ModelName = entry.AgentMdModel
				// 同步到 SSEWriter，使 Solo 模式下 chunk.model 为 agent.md 钉死的模型名
				events.SetModel(entry.AgentMdModel)
			}
			if entry.SkillMW != nil {
				middlewares = []adk.ChatModelAgentMiddleware{entry.SkillMW}
			} else if entry.SkillBK != nil {
				mw, err := BuildSkillMiddleware(parentCtx, entry.SkillBK)
				if err == nil && mw != nil {
					middlewares = []adk.ChatModelAgentMiddleware{mw}
				} else if err != nil {
					// skill 中间件构建失败时降级为「无 skill」继续执行子 Agent，
					// 用户能感知到 skill 未生效，所以必须明确 log。
					sessionLog.Error("子 Agent skill 中间件创建失败",
						zap.String("agent", task.AgentName),
						zap.Error(err))
					middlewares = nil
				} else {
					// mw == nil 且无错误：backend 不可用，降级为「无 skill」，
					// 不能沿用外部传入的 middlewares。
					middlewares = nil
				}
			} else {
				middlewares = nil
			}
			// Solo 模式不挂 call_agent；emitInternal 保持 false
		}
	} else {
		// 编排模式 - 主 Agent；空注册表不挂 call_agent，请求级禁用工具时同样不挂
		if !task.DisableTools && shouldMountCallAgent(e.subAgentRegistry) {
			execTimeout, _ := time.ParseDuration(rt.SubAgent.ExecTimeout)
			if execTimeout <= 0 {
				execTimeout = 5 * time.Minute
			}
			callAgent := NewCallAgentTool(CallAgentToolConfig{
				Registry:          e.subAgentRegistry,
				ParentChatID:      task.ID,
				SessionID:         sessionID,
				MaxTaskLen:        rt.SubAgent.MaxTaskLength,
				MaxResultLen:      rt.SubAgent.MaxResultLength,
				ExecTimeout:       execTimeout,
				React:             rt.React,
				Memory:            e.memoryManager,
				RuntimeState:      e.runtimeState,
				TokenAccumulators: e.tokenAccumulators,
				Log:               sessionLog,
				ParentRound:       task.Round,
				SSE:               events,
			})
			extraTools = append(extraTools, callAgent)
			emitInternal = true
			// 挂载 call_agent 时把子 Agent 调度说明追加到系统提示词末尾
			subAgentInstruction = e.subAgentRegistry.BuildInstruction()
		}
	}

	// Solo 校验失败时直接走错误持久化路径，不创建 engine
	if soloErr != nil {
		events.WriteError(sseAgentName(agentName), soloErr.Error())
		events.WriteDone()
		if e.memoryManager != nil {
			endTime := time.Now()
			record := &memory.ChatRecord{
				ChatID:      task.ID,
				SessionID:   sessionID,
				Round:       task.Round,
				Timestamp:   endTime,
				StartedAt:   task.StartTime,
				EndedAt:     endTime,
				Instruction: task.Instruction,
				Duration:    int(endTime.Sub(task.StartTime).Seconds()),
				Status:      "failed",
				Error:       &memory.Error{Code: "subagent_unavailable", Message: soloErr.Error()},
				AgentName:   task.AgentName,
			}
			if saveErr := e.memoryManager.SaveChatRecord(sessionID, record); saveErr != nil {
				sessionLog.Error("保存对话记录失败: " + saveErr.Error())
			}
			msg := &memory.Message{
				ChatID:      task.ID,
				Round:       task.Round,
				Timestamp:   endTime,
				Instruction: task.Instruction,
				Duration:    int(endTime.Sub(task.StartTime).Seconds()),
				Status:      "failed",
				AgentName:   task.AgentName,
				Error:       &memory.Error{Code: "subagent_unavailable", Message: soloErr.Error()},
			}
			if appendErr := e.memoryManager.AppendMessage(sessionID, msg); appendErr != nil {
				sessionLog.Error("追加历史消息失败: " + appendErr.Error())
			}
		}
		task.Status = StatusFailed
		task.Error = &TaskError{Code: "subagent_unavailable", Message: soloErr.Error()}
		return
	}

	// Create engine using eino
	engine := NewEngine(EngineConfig{
		Models:              e.models,
		HomeDir:             e.homeDir,
		Middlewares:         middlewares,
		MCP:                 mcpMgr,
		ExtraTools:          extraTools,
		React:               rt.React,
		Log:                 sessionLog,
		AgentName:           agentName,
		EmitInternalEvents:  emitInternal,
		TokenAccumulators:   e.tokenAccumulators,
		DisableTools:        task.DisableTools,
		SubAgentInstruction: subAgentInstruction,
	})

	// Create context derived from parent (SSE disconnect will cancel parentCtx).
	// 把主 Agent 的 chatID 注入 ctx，引擎事件循环用它把主 Agent 自身的
	// token / step 累积到 tokenAccumulators，Run 收尾时回写 RunResult.Tokens。
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()
	ctx = WithMainChatID(ctx, task.ID)

	// Run engine with simplified progress callback
	result, err := engine.Run(
		ctx,
		task.Instruction,
		task.Prompt,
		sessionMdContent,
		historyFor(task),
		task.ModelName,
		task.MultiModalContents,
		&ProgressCallback{
			WriteThinking: func(agentName, content string) error {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
					return events.WriteThinking(agentName, content)
				}
			},
			WriteMessage: func(agentName, content string) error {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
					return events.WriteMessage(agentName, content)
				}
			},
			WriteToolCalls: func(agentName string, toolCalls []ToolCall) error {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
					return events.WriteToolCalls(agentName, toolCalls)
				}
			},
			WriteFinish: func(agentName, reason string) error {
				return events.WriteFinish(agentName, reason)
			},
			WriteToolResult: func(agentName, toolCallID, toolName, content string, isError bool) error {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
					return events.WriteToolResult(agentName, toolCallID, toolName, content, isError)
				}
			},
			WriteError: func(agentName, message string) error {
				return events.WriteError(agentName, message)
			},
			WriteUsage: func(u TokenUsage) error {
				return events.WriteUsage(u)
			},
			WriteDone: func() error {
				return events.WriteDone()
			},
		},
		agentMdContent,
	)

	// Calculate duration
	startTime := task.StartTime
	endTime := time.Now()
	duration := endTime.Sub(startTime)

	// Determine final status
	ctxCancelled := ctx.Err() == context.Canceled

	// If execution failed (not cancelled), close SSE stream
	if err != nil && !ctxCancelled {
		sessionLog.Error("Agent execution failed: " + err.Error())
		// 错误必须到达 SSE 流：否则用户界面表现为静默空回复
		// （典型场景：模型配置不可用——尚未创建模型 / 模型被禁用）。
		if writeErr := events.WriteError(sseAgentName(agentName), err.Error()); writeErr != nil {
			sessionLog.Error("Failed to write SSE error: " + writeErr.Error())
		}
		if writeErr := events.WriteDone(); writeErr != nil {
			sessionLog.Error("Failed to write SSE done: " + writeErr.Error())
		}
	}

	// Save chat record to memory
	if e.memoryManager != nil {
		// 统一的状态判断（只判断一次）
		var chatStatus string
		var chatResult string
		var chatSteps []memory.Step
		var chatError *memory.Error

		if ctxCancelled {
			chatStatus = "cancelled"
		} else if err != nil {
			chatStatus = "failed"
			chatError = &memory.Error{Code: "execution_error", Message: err.Error()}
		} else if result != nil && result.Cancelled {
			chatStatus = "cancelled"
		} else if result != nil {
			chatStatus = "completed"
			chatResult = result.Content
			chatSteps = convertSteps(result.Steps)
		} else {
			chatStatus = "failed"
			chatError = &memory.Error{Code: "unknown_error", Message: "执行完成但无结果"}
		}

		// 构建 ChatRecord
		var (
			recModel      string
			recPrompt     int
			recCompletion int
			recTotal      int
		)
		if result != nil {
			recModel = result.Model
			recPrompt = result.Tokens.Prompt
			recCompletion = result.Tokens.Completion
			recTotal = result.Tokens.Total
		}
		record := &memory.ChatRecord{
			ChatID:           task.ID,
			SessionID:        sessionID,
			Round:            task.Round,
			Timestamp:        endTime,
			StartedAt:        startTime,
			EndedAt:          endTime,
			Instruction:      task.Instruction,
			Duration:         int(duration.Seconds()),
			DurationMs:       duration.Milliseconds(),
			Status:           chatStatus,
			Result:           chatResult,
			Steps:            chatSteps,
			Error:            chatError,
			AgentName:        task.AgentName,
			Model:            recModel,
			PromptTokens:     recPrompt,
			CompletionTokens: recCompletion,
			TotalTokens:      recTotal,
		}

		if saveErr := e.memoryManager.SaveChatRecord(sessionID, record); saveErr != nil {
			sessionLog.Error("保存对话记录失败: " + saveErr.Error())
		}

		// 构建 Message（status 等字段直接从 record 拷贝）
		var stepsCount int
		if result != nil {
			stepsCount = len(result.Steps)
		}

		msg := &memory.Message{
			ChatID:      task.ID,
			Round:       task.Round,
			Timestamp:   endTime,
			Instruction: task.Instruction,
			Duration:    int(duration.Seconds()),
			StepsCount:  stepsCount,
			Status:      chatStatus,
			Result:      chatResult,
			AgentName:   task.AgentName,
			Error:       chatError,
		}

		if appendErr := e.memoryManager.AppendMessage(sessionID, msg); appendErr != nil {
			sessionLog.Error("追加历史消息失败: " + appendErr.Error())
		}

		// 回写最终状态、结果与错误到 task，供调用方（chat handler、定时任务）查询
		task.Status = TaskStatus(chatStatus)
		task.Result = chatResult
		if chatError != nil {
			task.Error = &TaskError{Code: chatError.Code, Message: chatError.Message}
		}
	}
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

// formatDuration formats duration for display
func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	minutes := int(d.Minutes())
	seconds := int(d.Seconds()) - minutes*60
	if seconds == 0 {
		return fmt.Sprintf("%dm", minutes)
	}
	return fmt.Sprintf("%dm%ds", minutes, seconds)
}

// sseAgentName 把 Executor 内部使用的 agentName 映射为 SSE 事件的 agent_name：
// 主 Agent（编排模式）的事件不带 agent_name，故返回空串；Solo 模式的真实子 Agent 名原样返回。
func sseAgentName(name string) string {
	if name == MainAgentName {
		return ""
	}
	return name
}

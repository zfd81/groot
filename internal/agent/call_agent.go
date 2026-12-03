// Package agent CallAgentTool: 主 Agent 调度子 Agent 的请求级工具入口。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"go.uber.org/zap"

	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/memory"
)

// CallAgentArgument 工具入参。
type CallAgentArgument struct {
	AgentName string `json:"agent_name"`
	Task      string `json:"task"`
}

// parentModelKey 在 ctx 里携带「父任务运行时 model 名」，由 Engine 注入，
// CallAgentTool.InvokableRun 取出后透传给 SubAgentEntry.BuildAgentTool。
// 在编排模式下保证子 Agent 跟随父 Agent 当前选定的 model。
type parentModelKey struct{}

// WithParentModel 把父任务的 modelName 放进 ctx，供 CallAgentTool 读取。
// 由 Engine.Run 在创建 ChatModelAgent 前调用一次。
func WithParentModel(ctx context.Context, modelName string) context.Context {
	return context.WithValue(ctx, parentModelKey{}, modelName)
}

// ParentModelFromContext 取出父任务 modelName；不存在返回空字符串
// （由 BuildAgentTool 通过 ModelService 解析默认模型）。
func ParentModelFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(parentModelKey{}).(string); ok {
		return v
	}
	return ""
}

// CallAgentTool 主 Agent 调度子 Agent 的入口。请求级实例。
type CallAgentTool struct {
	registry          *SubAgentRegistry
	parentChatID      string
	sessionID         string
	maxTaskLen        int
	maxResultLen      int
	execTimeout       time.Duration
	react             config.ReactConfig // 本次请求的推理循环参数，透传给 BuildAgentTool
	memory            *memory.Manager
	runtimeState      *RuntimeState
	tokenAccumulators *TokenAccumulators
	log               *logger.Logger
	parentRound       int
	sse               EventWriter // 可为 nil；用于在子 Agent 运行期间登记其实际模型名
}

// CallAgentToolConfig 是 NewCallAgentTool 的命名参数集合。
type CallAgentToolConfig struct {
	Registry          *SubAgentRegistry
	ParentChatID      string
	SessionID         string
	MaxTaskLen        int
	MaxResultLen      int
	ExecTimeout       time.Duration
	React             config.ReactConfig
	Memory            *memory.Manager
	RuntimeState      *RuntimeState
	TokenAccumulators *TokenAccumulators
	Log               *logger.Logger
	ParentRound       int
	SSE               EventWriter // 可为 nil
}

// NewCallAgentTool 构造一个请求级 CallAgentTool。
func NewCallAgentTool(cfg CallAgentToolConfig) *CallAgentTool {
	return &CallAgentTool{
		registry:          cfg.Registry,
		parentChatID:      cfg.ParentChatID,
		sessionID:         cfg.SessionID,
		maxTaskLen:        cfg.MaxTaskLen,
		maxResultLen:      cfg.MaxResultLen,
		execTimeout:       cfg.ExecTimeout,
		react:             cfg.React,
		memory:            cfg.Memory,
		runtimeState:      cfg.RuntimeState,
		tokenAccumulators: cfg.TokenAccumulators,
		log:               cfg.Log,
		parentRound:       cfg.ParentRound,
		sse:               cfg.SSE,
	}
}

// Info 满足 tool.InvokableTool。工具描述启动期由 BuildDescription 拼接。
func (t *CallAgentTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	agentParam := &schema.ParameterInfo{Desc: "子 Agent 名称", Required: true, Type: schema.String}
	if names := t.registry.Names(); len(names) > 0 {
		agentParam.Enum = names
	}
	return &schema.ToolInfo{
		Name: "call_agent",
		Desc: t.registry.BuildDescription(),
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"agent_name": agentParam,
			"task":       {Desc: "任务描述。子 Agent 看不到主对话历史，task 必须自带完成任务所需的完整上下文", Required: true, Type: schema.String},
		}),
	}, nil
}

// unknownAgentToolResult 把「名称未注册」转成模型可读的工具结果。
// 返回字符串而不是 error：eino 的工具 error 会终止整轮 ReAct 图，
// 模型没有机会换名字或改为直接回答。
func unknownAgentToolResult(name string, names []string) string {
	if len(names) == 0 {
		return fmt.Sprintf("未知的子 Agent %q。当前没有可用的子 Agent，请直接完成用户请求，不要调用 call_agent。", name)
	}
	return fmt.Sprintf("未知的子 Agent %q。当前可用的子 Agent：%s。请从可用列表中选择；若都不合适，请直接完成用户请求，不要再次调用 call_agent。", name, strings.Join(names, "、"))
}

func subagentUnavailableToolResult(name string, err error) string {
	return fmt.Sprintf("子 Agent %q 当前不可用：%v。请尝试其他子 Agent，或直接完成用户请求。", name, err)
}

func subagentRunFailedToolResult(name string, err error) string {
	return fmt.Sprintf("子 Agent %q 执行失败：%v。你可以简化 task 后重试、换用其他子 Agent，或直接完成用户请求。", name, err)
}

// InvokableRun 委托链路：参数校验 → semaphore → 独立超时 ctx → 子 chatID 注入 →
// 调用子 Agent tool → 结果截断 → ChatRecord 写入。模型可纠正的失败（名称未注册、
// task 超长、构建/执行失败/超时）以工具结果返回；父 ctx 取消与非法 JSON 返回 error。
func (t *CallAgentTool) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	var input CallAgentArgument
	if err := json.Unmarshal([]byte(argumentsInJSON), &input); err != nil {
		return "", fmt.Errorf("failed to unmarshal call_agent input: %w", err)
	}

	entry, ok := t.registry.Get(input.AgentName)
	if !ok {
		if t.log != nil {
			t.log.Error("call_agent unknown subagent",
				zap.String("agent_name", input.AgentName),
				zap.Strings("available", t.registry.Names()),
				zap.String("parent_chat_id", t.parentChatID),
				zap.String("session_id", t.sessionID))
		}
		return unknownAgentToolResult(input.AgentName, t.registry.Names()), nil
	}
	if t.maxTaskLen > 0 {
		if n := utf8.RuneCountInString(input.Task); n > t.maxTaskLen {
			return fmt.Sprintf("task 长度超过 %d 字符上限（实际 %d 字符），请缩短后重试。", t.maxTaskLen, n), nil
		}
	}

	release, err := t.registry.Acquire(ctx)
	if err != nil {
		return "", fmt.Errorf("acquire subagent semaphore: %w", err)
	}
	defer release()

	execCtx, cancel := context.WithTimeout(ctx, t.execTimeout)
	defer cancel()

	childChatID := memory.GenerateChildChatID(t.parentChatID, input.AgentName)
	execCtx = context.WithValue(execCtx, childChatIDKey{}, childChatID)

	// 向累加器登记本轮 (主 chatID, agentName) → childChatID，引擎据此把子 Agent 事件
	// 中的 token 归到正确的子 chatID；结束时由 PopChild 取出（登记保留到 PopRound 兜底扫描）。
	if t.tokenAccumulators != nil {
		t.tokenAccumulators.RegisterChild(t.parentChatID, input.AgentName, childChatID)
	}

	// 把当前子 Agent 标记为运行中；defer 在调用结束（含错误/超时）后移除。
	if t.runtimeState != nil {
		t.runtimeState.AddSubAgent(t.sessionID, input.AgentName)
		defer t.runtimeState.RemoveSubAgent(t.sessionID, input.AgentName)
	}

	startTime := time.Now()
	params, _ := json.Marshal(map[string]string{"request": input.Task})

	// 现场按运行时父 model 构造子 Agent Tool —— 让子 Agent 跟随主 Agent 当前 model。
	// 详细优先级见 SubAgentEntry.BuildAgentTool 注释。
	parentModel := ParentModelFromContext(ctx)
	subTool, resolvedModel, buildErr := entry.BuildAgentTool(execCtx, parentModel, t.react)
	if buildErr != nil {
		// 构建失败也要归还累加项并落盘 ChatRecord，避免泄漏与失败不可见。
		var aggregate ChatAggregate
		if t.tokenAccumulators != nil {
			aggregate = t.tokenAccumulators.PopChild(t.parentChatID, input.AgentName, childChatID)
		}
		if t.memory != nil {
			t.saveChildChatRecord(childChatID, input, "", buildErr, startTime, time.Now(), aggregate)
		}
		return subagentUnavailableToolResult(input.AgentName, buildErr), nil
	}

	// 把本次实际选用的 model 名提前写入累加器，结束时随 token / steps 一起 PopChild 取出。
	if t.tokenAccumulators != nil && resolvedModel != "" {
		t.tokenAccumulators.SetModel(childChatID, resolvedModel)
	}

	// 向 EventWriter 登记该子 Agent 的模型名，让其 chunk.model 反映实际模型。
	// 映射在请求生命周期内保留、不在此处清除：SSEWriter 按请求创建，且一次请求内
	// 子 Agent 的模型固定；引擎在另一 goroutine 上转发子 Agent 事件，InvokableRun
	// 返回后仍可能写出该子 Agent 的尾部 content/finish chunk，提前清除会使其误标为主模型。
	if t.sse != nil && resolvedModel != "" {
		t.sse.SetAgentModel(input.AgentName, resolvedModel)
	}

	result, runErr := subTool.InvokableRun(execCtx, string(params), opts...)
	endTime := time.Now()

	if t.maxResultLen > 0 {
		result = truncateWithWarning(result, t.maxResultLen)
	}

	// 累加器无条件 pop：与持久化解耦——即便 t.memory == nil，
	// 也要释放本次调用占用的累加项，避免长期运行时 map 缓慢膨胀。
	// 同时归还到本轮合计：PopChild 把子 Agent 的 token 累入主 chatID 的轮次状态并记录 childChatID；
	// 登记不移除——引擎可能在此之后才处理子 Agent 的最后一个 usage chunk，
	// 迟到写入仍按登记归属，由引擎 PopRound 兜底汇总输出 usage。
	var aggregate ChatAggregate
	if t.tokenAccumulators != nil {
		aggregate = t.tokenAccumulators.PopChild(t.parentChatID, input.AgentName, childChatID)
	}

	// 写 ChatRecord（错误吞掉，不影响主 Agent 返回）
	if t.memory != nil {
		t.saveChildChatRecord(childChatID, input, result, runErr, startTime, endTime, aggregate)
	}

	// 父 ctx 仍存活时，子 Agent 的执行失败/超时是可纠正的：回灌为工具结果。
	// 父 ctx 已取消时没有可恢复的后续步骤，保持返回 error。
	if runErr != nil && ctx.Err() == nil {
		return subagentRunFailedToolResult(input.AgentName, runErr), nil
	}
	return result, runErr
}

// saveChildChatRecord 把子 Agent 一次执行落盘为 ChatRecord。错误仅记录日志。
func (t *CallAgentTool) saveChildChatRecord(childChatID string, input CallAgentArgument, result string, runErr error, startTime, endTime time.Time, aggregate ChatAggregate) {
	status := "completed"
	var memErr *memory.Error
	if runErr != nil {
		status = "failed"
		memErr = &memory.Error{Code: "execution_error", Message: runErr.Error()}
	}
	durationMs := endTime.Sub(startTime).Milliseconds()
	record := &memory.ChatRecord{
		ChatID:           childChatID,
		ParentChatID:     t.parentChatID,
		SessionID:        t.sessionID,
		Round:            t.parentRound,
		Timestamp:        endTime,
		StartedAt:        startTime,
		EndedAt:          endTime,
		Instruction:      input.Task,
		Result:           result,
		Status:           status,
		Duration:         int(endTime.Sub(startTime).Seconds()),
		DurationMs:       durationMs,
		AgentName:        input.AgentName,
		Model:            aggregate.Model,
		Steps:            convertSteps(aggregate.Steps),
		PromptTokens:     aggregate.Tokens.Prompt,
		CompletionTokens: aggregate.Tokens.Completion,
		TotalTokens:      aggregate.Tokens.Total,
		Error:            memErr,
	}
	if err := t.memory.SaveChildChatRecord(t.sessionID, record); err != nil && t.log != nil {
		t.log.Error("save subagent chat record failed: " + err.Error())
	}
}

// truncateWithWarning 超过 maxLen 个字符时截断，并在结果前添加警告横幅。
// maxLen 与警告文案中的长度均为 Unicode 码点数；截断按 rune 边界，绝不切开多字节字符。
func truncateWithWarning(s string, maxLen int) string {
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return fmt.Sprintf(
		"⚠️ 结果已被截断（原始长度: %d 字符，仅显示前 %d 字符）。如需完整数据，请缩小 task 范围或指定输出字段。\n──────────────────\n%s",
		len(runes), maxLen, string(runes[:maxLen]),
	)
}

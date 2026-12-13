package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"go.uber.org/zap"

	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/toolerr"
)

// defaultAgentDescription 是定义未给出 description 时 eino Agent 的描述，仅为可读。
const defaultAgentDescription = "Groot Agent"

// ErrAgentUnavailable 表示注册表中没有该 Agent。
var ErrAgentUnavailable = errors.New("agent unavailable")

// RunScope 是一次顶层请求内所有执行共享的依赖。
type RunScope struct {
	Registry     *AgentRegistry
	Tree         *ExecutionTree
	SessionID    string
	MaxTaskLen   int
	MaxResultLen int
	MaxDepth     int
	ExecTimeout  time.Duration
	RuntimeState *RuntimeState // 可为 nil
	Log          *logger.Logger
}

// BuildRequest 描述一次执行（顶层或被委派）的装配输入。
type BuildRequest struct {
	ExecutionID  string             // 本次执行的 chat_id
	RequestModel string             // 仅顶层：请求显式指定的模型名，未指定为空
	CallerModel  string             // 仅被委派：发起方本次执行实际使用的模型名
	React        config.ReactConfig // 本次请求读取的推理参数
	Chain        []string           // 调用链上的 Agent 名，含本 Agent；长度 1 即顶层
	DisableTools bool               // 请求级工具开关
	ExtraPrompt  []string           // 仅顶层：追加到系统提示词的段落（请求 prompt）
	Scope        *RunScope
}

// TopLevelModelName 返回顶层执行交给模型解析的配置名：
// 请求显式指定的模型 > 定义的 model > ""（系统默认模型）。
func TopLevelModelName(requestModel, definedModel string) string {
	if requestModel != "" {
		return requestModel
	}
	return definedModel
}

// DelegatedModelName 返回被委派执行交给模型解析的配置名：
// 定义的 model > 发起方本次执行实际使用的模型。
func DelegatedModelName(definedModel, callerModel string) string {
	if definedModel != "" {
		return definedModel
	}
	return callerModel
}

// Build 按已加载的定义解析模型，装配并返回 eino Agent 与实际模型名。
// 顶层执行与被委派执行都经由它装配。成功后已调用
// Scope.Tree.SetModel(ExecutionID, resolvedModel)。
func (e *AgentEntry) Build(ctx context.Context, req BuildRequest) (adk.Agent, string, error) {
	scope := req.Scope
	if scope == nil || scope.Registry == nil || scope.Tree == nil {
		return nil, "", errors.New("build agent: Scope 及其 Registry、Tree 不能为空")
	}
	def := e.def

	modelName := DelegatedModelName(def.Model, req.CallerModel)
	if len(req.Chain) <= 1 {
		modelName = TopLevelModelName(req.RequestModel, def.Model)
	}
	rr := deriveReactRuntime(req.React)
	chatModel, resolvedModel, err := scope.Registry.ResolveModel(ctx, modelName, rr.stepTimeout)
	if err != nil {
		return nil, "", err
	}

	var (
		tools     []tool.BaseTool
		handlers  []adk.ChatModelAgentMiddleware
		delegates []DelegateInfo
	)
	if !req.DisableTools {
		tools = append(tools, e.MCPManager.GetTools()...)
		if e.SkillMW != nil {
			handlers = append(handlers, e.SkillMW)
		}
		if len(req.Chain) <= scope.MaxDepth {
			delegates = scope.Registry.Delegates(e.Name, req.Chain)
		}
	}

	sections := make([]string, 0, len(req.ExtraPrompt)+2)
	sections = append(sections, def.Instruction)
	sections = append(sections, req.ExtraPrompt...)
	if len(delegates) > 0 {
		tools = append(tools, newDelegationTool(scope, req.ExecutionID, resolvedModel, req.Chain, delegates, req.React))
		sections = append(sections, delegationInstruction(delegates))
	}

	description := def.Description
	if description == "" {
		description = defaultAgentDescription
	}
	agentCfg := &adk.ChatModelAgentConfig{
		// 事件的 AgentName 取自这里：用执行 ID，同名 Agent 的多次执行才能区分
		Name:          req.ExecutionID,
		Description:   description,
		Instruction:   joinPromptSections(sections),
		Model:         chatModel,
		MaxIterations: rr.maxIterations,
		ToolsConfig: adk.ToolsConfig{
			ToolsNodeConfig: compose.ToolsNodeConfig{
				Tools:               tools,
				UnknownToolsHandler: newUnknownToolsHandler(tools, scope.Log),
			},
			// 持有 call_agent 的执行把委派对象的事件向上透出
			EmitInternalEvents: len(delegates) > 0,
		},
		ModelRetryConfig: rr.retryConfig,
		Handlers:         handlers,
	}
	agent, err := adk.NewChatModelAgent(ctx, agentCfg)
	if err != nil {
		return nil, "", fmt.Errorf("chat model agent: %w", err)
	}
	scope.Tree.SetModel(req.ExecutionID, resolvedModel)
	return agent, resolvedModel, nil
}

// joinPromptSections 以空行连接系统提示词的各段，跳过空段。
func joinPromptSections(sections []string) string {
	kept := make([]string, 0, len(sections))
	for _, s := range sections {
		if s = strings.TrimSpace(s); s != "" {
			kept = append(kept, s)
		}
	}
	return strings.Join(kept, "\n\n")
}

// reactRuntime 是从 config.ReactConfig 派生出的、可直接喂给 adk 的推理参数。
type reactRuntime struct {
	maxIterations int                   // 已应用默认值（>=1）
	retryConfig   *adk.ModelRetryConfig // ErrorRetry 为 0 时为 nil
	stepTimeout   time.Duration         // 单步 LLM 调用超时
}

// deriveReactRuntime 把配置值换算成 adk 需要的形式。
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

// toolNames 按出现顺序收集工具名，跳过 Info 报错与空名的工具，并去重。
func toolNames(ctx context.Context, tools []tool.BaseTool) []string {
	names := make([]string, 0, len(tools))
	seen := make(map[string]struct{}, len(tools))
	for _, t := range tools {
		info, err := t.Info(ctx)
		if err != nil || info == nil || info.Name == "" {
			continue
		}
		if _, ok := seen[info.Name]; ok {
			continue
		}
		seen[info.Name] = struct{}{}
		names = append(names, info.Name)
	}
	return names
}

// newUnknownToolsHandler 返回 compose.ToolsNodeConfig 的 UnknownToolsHandler：
// 模型调用不存在的工具时，把可用工具清单与纠正提示作为工具结果回给模型，
// 而不是中断工具节点。ctx 已取消时返回 ctx error。
func newUnknownToolsHandler(tools []tool.BaseTool, log *logger.Logger) func(ctx context.Context, name, input string) (string, error) {
	return func(ctx context.Context, name, _ string) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if log != nil {
			log.Warn("模型调用了不存在的工具",
				zap.String("tool_name", name),
				zap.String("code", "tool_not_found"))
		}
		available := "（无）"
		if names := toolNames(ctx, tools); len(names) > 0 {
			available = strings.Join(names, "、")
		}
		msg := fmt.Sprintf("未知工具 %q。当前可用工具：%s。请从可用工具中选择，或直接回答用户，不要重复调用不存在的工具。", name, available)
		return toolerr.New(toolerr.CodeToolNotFound, msg, name).JSON(), nil
	}
}

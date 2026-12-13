package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	"go.uber.org/zap"

	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/memory"
	"github.com/zfd81/groot/internal/toolerr"
)

// delegationToolName 是委派工具对模型暴露的名字。
const delegationToolName = "call_agent"

// 以工具结果返回的委派失败，记到发起方步骤上的错误码。
const (
	codeDelegationUnknownAgent = "delegation_unknown_agent"
	codeDelegationDenied       = "delegation_denied"
	codeDelegationTaskTooLong  = "delegation_task_too_long"
	codeDelegationUnavailable  = "delegation_unavailable"
	codeDelegationFailed       = "delegation_failed"
)

const delegationTaskParamDesc = "任务描述。被委派的 Agent 看不到当前对话历史，task 必须自带完成任务所需的完整上下文"

// slotContextKey 在 ctx 中携带当前执行的并发名额句柄。
type slotContextKey struct{}

// withSlot 把被委派执行持有的名额句柄放入 ctx，供它发起委派时让出与重取。
func withSlot(ctx context.Context, s *Slot) context.Context {
	return context.WithValue(ctx, slotContextKey{}, s)
}

// slotFromContext 取出当前执行的名额句柄；顶层执行不占名额，返回 nil。
func slotFromContext(ctx context.Context) *Slot {
	s, _ := ctx.Value(slotContextKey{}).(*Slot)
	return s
}

// delegationArgument 是 call_agent 的入参。
type delegationArgument struct {
	AgentName string `json:"agent_name"`
	Task      string `json:"task"`
}

// delegationTool 是一次执行专属的 call_agent：记录发起方的执行 ID、实际模型、
// 调用链与本次可委派名单。
type delegationTool struct {
	scope             *RunScope
	callerExecutionID string
	callerModel       string
	callerChain       []string
	delegates         []DelegateInfo
	react             config.ReactConfig
}

func newDelegationTool(scope *RunScope, callerExecutionID, callerModel string, callerChain []string, delegates []DelegateInfo, react config.ReactConfig) *delegationTool {
	return &delegationTool{
		scope:             scope,
		callerExecutionID: callerExecutionID,
		callerModel:       callerModel,
		callerChain:       append([]string(nil), callerChain...),
		delegates:         append([]DelegateInfo(nil), delegates...),
		react:             react,
	}
}

// writeDelegateList 逐行写出可委派名单。
func writeDelegateList(sb *strings.Builder, delegates []DelegateInfo) {
	for _, d := range delegates {
		fmt.Fprintf(sb, "- %s: %s\n", d.Name, d.Description)
	}
}

// delegationInstruction 生成挂载 call_agent 时追加到系统提示词的委派说明。
func delegationInstruction(delegates []DelegateInfo) string {
	var sb strings.Builder
	sb.WriteString("# Agent 委派\n\n可以通过 call_agent 工具把独立任务委派给以下 Agent：\n\n")
	writeDelegateList(&sb, delegates)
	sb.WriteString("\n使用时机：任务与某个 Agent 的描述匹配，且可以独立完成。\n")
	sb.WriteString("不要使用：任务简单、只需直接回答，或没有合适的 Agent。\n")
	sb.WriteString("调用时 task 必须自带完成任务所需的完整上下文，被委派的 Agent 看不到当前对话历史。")
	return sb.String()
}

// DelegationToolDescription 生成 call_agent 的工具描述。
func DelegationToolDescription(delegates []DelegateInfo) string {
	var sb strings.Builder
	sb.WriteString("把任务委派给指定的 Agent 执行。可委派的 Agent：\n\n")
	writeDelegateList(&sb, delegates)
	sb.WriteString("\n参数:\n  - agent_name: Agent 名称（必填）\n  - task: 任务描述（必填）。被委派的 Agent 看不到当前对话历史，task 必须自带完成任务所需的完整上下文")
	return sb.String()
}

func (t *delegationTool) delegateNames() []string {
	names := make([]string, 0, len(t.delegates))
	for _, d := range t.delegates {
		names = append(names, d.Name)
	}
	return names
}

func (t *delegationTool) isDelegate(name string) bool {
	for _, d := range t.delegates {
		if d.Name == name {
			return true
		}
	}
	return false
}

// Info 满足 tool.InvokableTool。
func (t *delegationTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: delegationToolName,
		Desc: DelegationToolDescription(t.delegates),
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"agent_name": {Desc: "Agent 名称", Required: true, Type: schema.String, Enum: t.delegateNames()},
			"task":       {Desc: delegationTaskParamDesc, Required: true, Type: schema.String},
		}),
	}, nil
}

// stageFailure 把以工具结果返回的失败暂存到发起方节点上，由事件循环合并进对应步骤。
func (t *delegationTool) stageFailure(ctx context.Context, agentName, code, message string) {
	t.scope.Tree.StageFailure(t.callerExecutionID, compose.GetToolCallID(ctx), code, message)
	if t.scope.Log != nil {
		t.scope.Log.Error("call_agent 委派失败",
			zap.String("agent_name", agentName),
			zap.String("code", code),
			zap.String("message", message),
			zap.String("caller_chat_id", t.callerExecutionID),
			zap.String("session_id", t.scope.SessionID))
	}
}

// InvokableRun 发起一次委派。模型可以纠正的失败（入参非法 JSON、名称不可委派、
// task 超长、构建失败、执行失败或超时）以工具结果返回；只有发起方 ctx 已取消返回 error。
func (t *delegationTool) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	var input delegationArgument
	if err := json.Unmarshal([]byte(argumentsInJSON), &input); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		const msg = "call_agent 入参不是合法 JSON"
		t.stageFailure(ctx, "", toolerr.CodeToolArgumentsInvalid, msg)
		return toolerr.New(toolerr.CodeToolArgumentsInvalid,
			`call_agent 入参不是合法 JSON，应形如 {"agent_name":"...","task":"..."}。请修正后重试。`,
			err.Error()).JSON(), nil
	}

	// 只认本次可委派名单里的确切名字；注册表的"空名取 groot"不适用于委派对象
	if !t.isDelegate(input.AgentName) {
		// 空名不是任何已注册 Agent 的名字，不查注册表（Get 会把空名映射为 groot）
		code, reason := codeDelegationUnknownAgent, "该 Agent 不存在"
		if input.AgentName != "" {
			if _, _, registered := t.scope.Registry.Get(input.AgentName); registered {
				code, reason = codeDelegationDenied, "该 Agent 不在可委派范围内"
			}
		}
		t.stageFailure(ctx, input.AgentName, code, reason)
		return fmt.Sprintf("无法委派给 Agent %q：%s。当前可委派的 Agent：%s。请从列表中选择；若都不合适，请直接完成任务，不要再次调用 call_agent。",
			input.AgentName, reason, strings.Join(t.delegateNames(), "、")), nil
	}
	if max := t.scope.MaxTaskLen; max > 0 {
		if n := utf8.RuneCountInString(input.Task); n > max {
			msg := fmt.Sprintf("task 长度超过 %d 字符上限（实际 %d 字符），请缩短后重试。", max, n)
			t.stageFailure(ctx, input.AgentName, codeDelegationTaskTooLong, msg)
			return msg, nil
		}
	}

	childID := memory.GenerateChatID()
	t.scope.Tree.AddChild(t.callerExecutionID, childID, input.AgentName, input.Task, time.Now())

	// 等待委派返回期间让出发起方的名额，返回后重新取得
	callerSlot := slotFromContext(ctx)
	if callerSlot != nil {
		callerSlot.Yield()
	}
	result, err := t.runChild(ctx, childID, input, opts)
	if callerSlot != nil {
		if resumeErr := callerSlot.Resume(ctx); resumeErr != nil && err == nil {
			return "", fmt.Errorf("call_agent: 重新取得并发名额: %w", resumeErr)
		}
	}
	return result, err
}

// runChild 在取得名额后运行被委派执行，并写入子节点的终态。返回前归还子执行的名额。
func (t *delegationTool) runChild(ctx context.Context, childID string, input delegationArgument, opts []tool.Option) (string, error) {
	tree := t.scope.Tree

	childSlot, err := t.scope.Registry.Acquire(ctx)
	if err != nil {
		// 等名额只受发起方 ctx 约束，取不到即发起方已取消
		tree.Finish(childID, "", string(StatusCancelled), nil, time.Now())
		return "", err
	}
	defer childSlot.Release()

	if rs := t.scope.RuntimeState; rs != nil {
		rs.AddDelegatedAgent(t.scope.SessionID, input.AgentName)
		defer rs.RemoveDelegatedAgent(t.scope.SessionID, input.AgentName)
	}

	// 超时自取得名额后计时
	execCtx, cancel := context.WithTimeout(ctx, t.scope.ExecTimeout)
	defer cancel()
	execCtx = withSlot(execCtx, childSlot)

	const (
		unavailableFormat = "Agent %q 当前不可用：%v。请尝试其他 Agent，或直接完成任务。"
		failedFormat      = "Agent %q 执行失败：%v。你可以简化 task 后重试、换用其他 Agent，或直接完成任务。"
	)
	// fail 处理构建或执行出错：发起方已取消时没有可恢复的后续步骤，返回 error；
	// 否则记为失败并以工具结果返回。子节点与暂存失败写面向用户的分类文案；
	// 工具结果保留原始错误，供模型判断如何纠正。partial 是子执行已产出的正文，
	// 仅在步数耗尽时随「未完成」标注一并返回并落库。
	fail := func(runErr error, partial, code, format string) (string, error) {
		if ctxErr := ctx.Err(); ctxErr != nil {
			tree.Finish(childID, "", string(StatusCancelled), nil, time.Now())
			return "", ctxErr
		}
		run := classifyTermination(ctx, runErr)
		if run == nil {
			run = &RunError{Code: CodeExecutionError, Message: msgExecution, Cause: runErr}
		}
		if isMaxIterations(runErr) {
			tree.Finish(childID, partial, string(StatusFailed),
				&TaskError{Code: CodeMaxIterationsExceeded, Message: run.Message}, time.Now())
			t.stageFailure(ctx, input.AgentName, CodeMaxIterationsExceeded, run.Message)
			result := fmt.Sprintf(failedFormat, input.AgentName, run)
			if partial != "" {
				result += "\n\n⚠️ 该次执行未完成，已产出但未完成的内容：\n" + partial
			}
			return result, nil
		}
		tree.Finish(childID, "", string(StatusFailed),
			&TaskError{Code: run.Code, Message: run.Message}, time.Now())
		t.stageFailure(ctx, input.AgentName, code, run.Message)
		return fmt.Sprintf(format, input.AgentName, runErr), nil
	}

	agent, err := t.buildChild(execCtx, childID, input.AgentName)
	if err != nil {
		return fail(err, "", codeDelegationUnavailable, unavailableFormat)
	}
	// AgentTool 以被包装 Agent 的名字（这里是执行 ID）为工具名，只在 call_agent 内部使用
	agentTool, ok := adk.NewAgentTool(execCtx, agent).(tool.InvokableTool)
	if !ok {
		return fail(errors.New("agent tool does not implement InvokableTool"), "", codeDelegationUnavailable, unavailableFormat)
	}
	params, err := json.Marshal(map[string]string{"request": input.Task})
	if err != nil {
		return fail(err, "", codeDelegationFailed, failedFormat)
	}

	// opts 原样传递：其中携带发起方的事件输出，子执行的事件由此逐层透出
	result, err := agentTool.InvokableRun(execCtx, string(params), opts...)
	if err != nil {
		return fail(err, tree.Content(childID), codeDelegationFailed, failedFormat)
	}
	result = truncateWithWarning(result, t.scope.MaxResultLen)
	tree.Finish(childID, result, string(StatusCompleted), nil, time.Now())
	return result, nil
}

// buildChild 装配被委派的 Agent。
func (t *delegationTool) buildChild(ctx context.Context, childID, agentName string) (adk.Agent, error) {
	entry := t.scope.Registry.registered(agentName)
	if entry == nil {
		return nil, fmt.Errorf("%w: %s", ErrAgentUnavailable, agentName)
	}
	chain := make([]string, 0, len(t.callerChain)+1)
	chain = append(chain, t.callerChain...)
	chain = append(chain, agentName)
	agent, _, err := entry.Build(ctx, BuildRequest{
		ExecutionID: childID,
		CallerModel: t.callerModel,
		React:       t.react,
		Chain:       chain,
		Scope:       t.scope,
	})
	return agent, err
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
	return fmt.Sprintf("⚠️ 结果已被截断（原始长度: %d 字符，仅显示前 %d 字符）。如需完整数据，请缩小 task 范围或指定输出字段。\n──────────────────\n%s", len(runes), maxLen, string(runes[:maxLen]))
}

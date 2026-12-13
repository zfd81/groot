package agent

import (
	"strings"
	"sync"
	"time"

	"github.com/zfd81/groot/internal/memory"
)

// TokenUsage 是一组 token 用量，Total 恒为 Prompt + Completion。
type TokenUsage struct {
	Prompt     int
	Completion int
	Total      int
}

// ExecutionInfo 是执行树节点的只读身份信息。
type ExecutionInfo struct{ ChatID, ParentChatID, AgentName, Model string }

// executionNode 是执行树中的一次执行（顶层或被委派）。
type executionNode struct {
	chatID       string
	parentChatID string
	agentName    string
	instruction  string
	startedAt    time.Time

	model   string
	usage   TokenUsage
	steps   []StepRecord
	content strings.Builder
	// staged 为 call_agent 暂存的委派失败，键为工具调用 ID（即步骤的 StepID）。
	staged map[string]TaskError

	finished bool
	result   string
	status   string
	err      *TaskError
	endedAt  time.Time
}

// ExecutionTree 是一次顶层请求的执行树：顶层执行与全部被委派执行，按 chat_id 索引。
// 并发安全，生命周期与顶层请求相同。
type ExecutionTree struct {
	mu         sync.Mutex
	rootChatID string
	nodes      map[string]*executionNode
	// order 为节点的登记顺序，首项为根节点。
	order []*executionNode
}

// NewExecutionTree 创建执行树并登记根节点。
// agentName 传执行者的真实名字（groot 也传 "groot"）。
func NewExecutionTree(rootChatID, agentName, instruction string, startedAt time.Time) *ExecutionTree {
	root := &executionNode{
		chatID:      rootChatID,
		agentName:   agentName,
		instruction: instruction,
		startedAt:   startedAt,
	}
	return &ExecutionTree{
		rootChatID: rootChatID,
		nodes:      map[string]*executionNode{rootChatID: root},
		order:      []*executionNode{root},
	}
}

// RootChatID 返回顶层执行的 chat_id。
func (t *ExecutionTree) RootChatID() string {
	return t.rootChatID
}

// AddChild 在 parentChatID 之下登记一次被委派执行。
// 父节点不存在或 chatID 已登记时是空操作。
func (t *ExecutionTree) AddChild(parentChatID, chatID, agentName, instruction string, startedAt time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.nodes[parentChatID]; !ok {
		return
	}
	if _, ok := t.nodes[chatID]; ok {
		return
	}
	n := &executionNode{
		chatID:       chatID,
		parentChatID: parentChatID,
		agentName:    agentName,
		instruction:  instruction,
		startedAt:    startedAt,
	}
	t.nodes[chatID] = n
	t.order = append(t.order, n)
}

// Info 返回节点的身份信息；节点不存在时第二个返回值为 false。
func (t *ExecutionTree) Info(chatID string) (ExecutionInfo, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n, ok := t.nodes[chatID]
	if !ok {
		return ExecutionInfo{}, false
	}
	return ExecutionInfo{
		ChatID:       n.chatID,
		ParentChatID: n.parentChatID,
		AgentName:    n.agentName,
		Model:        n.model,
	}, true
}

// SetModel 记录节点实际使用的模型。
func (t *ExecutionTree) SetModel(chatID, model string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if n, ok := t.nodes[chatID]; ok {
		n.model = model
	}
}

// AddUsage 累加节点的 token 用量；节点已有终态时仍然计入。
func (t *ExecutionTree) AddUsage(chatID string, prompt, completion int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if n, ok := t.nodes[chatID]; ok {
		n.usage.Prompt += prompt
		n.usage.Completion += completion
		n.usage.Total = n.usage.Prompt + n.usage.Completion
	}
}

// AppendStep 在节点的步骤序列末尾追加一个步骤。
func (t *ExecutionTree) AppendStep(chatID string, step StepRecord) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if n, ok := t.nodes[chatID]; ok {
		n.steps = append(n.steps, step)
	}
}

// FinishStep 把 stepID 对应的步骤记为完成；该步骤有暂存失败时记为 failed 并带上错误，返回 true。
// 已经是 failed 的步骤保持不变，返回 true。步骤没有结束时间时补上当前时间。stepID 不匹配任何步骤时是空操作，返回 false。
func (t *ExecutionTree) FinishStep(chatID, stepID string) (failed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n, ok := t.nodes[chatID]
	if !ok {
		return false
	}
	// 从后往前找：同一 ID 重复出现时取最近追加的步骤。
	for i := len(n.steps) - 1; i >= 0; i-- {
		s := &n.steps[i]
		if s.StepID != stepID {
			continue
		}
		if s.Status == StatusFailed {
			return true
		}
		if s.EndTime == nil {
			now := time.Now()
			s.EndTime = &now
		}
		if staged, ok := n.staged[stepID]; ok {
			delete(n.staged, stepID)
			s.Status = StatusFailed
			s.Error = &staged
			return true
		}
		s.Status = StatusCompleted
		return false
	}
	return false
}

// StageFailure 暂存一次委派失败，键为工具调用 ID；由 FinishStep 合并进对应步骤。
// 可以先于或后于该步骤的 AppendStep 到达。
func (t *ExecutionTree) StageFailure(chatID, toolCallID, code, message string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n, ok := t.nodes[chatID]
	if !ok {
		return
	}
	if n.staged == nil {
		n.staged = make(map[string]TaskError)
	}
	n.staged[toolCallID] = TaskError{Code: code, Message: message}
}

// FailOpenSteps 把节点上仍处于 running 且没有结束时间的步骤置为 failed，
// 补上结束时间与该次终止的错误。工具按 abort 策略终止本轮时，其结果事件不会到达，
// 用它收尾仍在运行的步骤；其他状态的步骤保持原样。节点不存在时是空操作。
func (t *ExecutionTree) FailOpenSteps(chatID, code, message string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n, ok := t.nodes[chatID]
	if !ok {
		return
	}
	now := time.Now()
	for i := range n.steps {
		s := &n.steps[i]
		if s.Status != StatusRunning || s.EndTime != nil {
			continue
		}
		s.Status = StatusFailed
		s.EndTime = &now
		s.Error = &TaskError{Code: code, Message: message}
	}
}

// AppendContent 向节点的正文输出追加一段文本。
func (t *ExecutionTree) AppendContent(chatID, s string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if n, ok := t.nodes[chatID]; ok {
		n.content.WriteString(s)
	}
}

// Content 返回节点已累积的正文输出；节点不存在时返回空字符串。
func (t *ExecutionTree) Content(chatID string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if n, ok := t.nodes[chatID]; ok {
		return n.content.String()
	}
	return ""
}

// Finish 写入节点的终态。
// status 取 "completed" / "failed" / "cancelled"；result 为该次执行的最终输出。
func (t *ExecutionTree) Finish(chatID, result, status string, err *TaskError, endedAt time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n, ok := t.nodes[chatID]
	if !ok {
		return
	}
	n.finished = true
	n.result = result
	n.status = status
	n.endedAt = endedAt
	n.err = nil
	if err != nil {
		e := *err
		n.err = &e
	}
}

// TotalUsage 返回整棵树全部节点的 token 合计。
func (t *ExecutionTree) TotalUsage() TokenUsage {
	t.mu.Lock()
	defer t.mu.Unlock()
	var total TokenUsage
	for _, n := range t.order {
		total.Prompt += n.usage.Prompt
		total.Completion += n.usage.Completion
	}
	total.Total = total.Prompt + total.Completion
	return total
}

// Records 生成落库记录，每个节点一条；children 按登记顺序返回。
// 没有终态的节点记为 cancelled，EndedAt 取 now。caller、prompt 只写在根记录上。
func (t *ExecutionTree) Records(sessionID string, round int, caller, prompt string, now time.Time) (root *memory.ChatRecord, children []*memory.ChatRecord) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i, n := range t.order {
		rec := t.recordLocked(n, sessionID, round, now)
		if i == 0 {
			rec.Caller = caller
			rec.Prompt = prompt
			if n.agentName == MainAgentName {
				rec.AgentName = ""
			}
			root = rec
			continue
		}
		children = append(children, rec)
	}
	return root, children
}

// recordLocked 把一个节点映射为落库记录；调用方须持有 t.mu。
func (t *ExecutionTree) recordLocked(n *executionNode, sessionID string, round int, now time.Time) *memory.ChatRecord {
	status, endedAt := string(StatusCancelled), now
	if n.finished {
		status, endedAt = n.status, n.endedAt
	}
	duration := endedAt.Sub(n.startedAt)
	rec := &memory.ChatRecord{
		ChatID:           n.chatID,
		SessionID:        sessionID,
		Round:            round,
		Timestamp:        endedAt,
		StartedAt:        n.startedAt,
		EndedAt:          endedAt,
		Instruction:      n.instruction,
		Status:           status,
		Duration:         int(duration.Seconds()),
		DurationMs:       duration.Milliseconds(),
		Steps:            convertSteps(n.steps),
		AgentName:        n.agentName,
		ParentChatID:     n.parentChatID,
		RootChatID:       t.rootChatID,
		Model:            n.model,
		PromptTokens:     n.usage.Prompt,
		CompletionTokens: n.usage.Completion,
		TotalTokens:      n.usage.Total,
	}
	if n.finished {
		rec.Result = n.result
	}
	if status == string(StatusFailed) {
		rec.Error = &memory.Error{Code: "execution_error"}
		if n.err != nil {
			rec.Error.Message = n.err.Message
			if n.err.Code != "" {
				rec.Error.Code = n.err.Code
			}
		}
	}
	return rec
}

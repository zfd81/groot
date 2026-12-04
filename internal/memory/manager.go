package memory

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/repo"
)

// Manager Memory 接口的实现
type Manager struct {
	log  *logger.Logger
	repo repo.MemoryRepo
}

// NewManager 创建 Memory Manager。
// memRepo 用于会话/聊天记录的数据库读写，必须非 nil。
func NewManager(log *logger.Logger, memRepo repo.MemoryRepo) *Manager {
	if memRepo == nil {
		panic("memory: NewManager: memRepo must not be nil")
	}

	return &Manager{
		log:  log,
		repo: memRepo,
	}
}

// CreateSession 创建新会话，tenantID、userID、title 均可为空字符串。
// title 由调用方负责截断（见 TruncateTitle）。
func (m *Manager) CreateSession(sessionID, tenantID, userID, title string) error {
	now := time.Now()
	return m.repo.CreateSession(context.Background(), &repo.Session{
		SessionID: sessionID,
		TenantID:  tenantID,
		UserID:    userID,
		Title:     title,
		CreatedAt: now,
		UpdatedAt: now,
	})
}

// RenameSession 修改会话标题；会话不存在时返回 repo.ErrNotFound。
// 标题的校验与截断由调用方负责。
func (m *Manager) RenameSession(sessionID, title string) error {
	return m.repo.UpdateTitle(context.Background(), sessionID, title)
}

// OwnsSession 判断会话是否归属于给定租户与用户：
// 会话存在且 TenantID、UserID 同时等值匹配时返回 true，否则（含会话不存在）返回 false。
func (m *Manager) OwnsSession(sessionID, tenantID, userID string) bool {
	s, err := m.repo.GetSession(context.Background(), sessionID)
	if err != nil {
		return false
	}
	return s.TenantID == tenantID && s.UserID == userID
}

// ExistsSession 检查会话是否存在
func (m *Manager) ExistsSession(sessionID string) bool {
	exists, err := m.repo.ExistsSession(context.Background(), sessionID)
	if err != nil {
		return false
	}
	return exists
}

// GetSessionInfo 获取会话信息
func (m *Manager) GetSessionInfo(sessionID string) (*SessionInfo, error) {
	s, err := m.repo.GetSession(context.Background(), sessionID)
	if err != nil {
		return nil, fmt.Errorf("会话不存在: %s", sessionID)
	}

	// 获取最后活跃时间（UpdatedAt 即最后一次 SaveChat 的时间）
	lastActiveAt := ""
	if !s.UpdatedAt.IsZero() && s.Round > 0 {
		lastActiveAt = s.UpdatedAt.Format("2006-01-02T15:04:05Z")
	}

	return &SessionInfo{
		SessionID:    sessionID,
		Title:        s.Title,
		CreatedAt:    s.CreatedAt,
		RoundCount:   s.Round,
		LastActiveAt: lastActiveAt,
		Path:         "",
	}, nil
}

// ListSessions 查询会话列表的一页。分页与总数均由 SQL 完成（LIMIT/OFFSET + COUNT），
// 进程内不加载该归属下的全部会话。
// owner 为 nil 时返回全部会话；非 nil 时只返回 tenant_id 与 user_id 同时匹配的会话。
func (m *Manager) ListSessions(owner *repo.SessionOwner, limit, offset int) ([]SessionInfo, int, error) {
	ctx := context.Background()
	total, err := m.repo.CountSessions(ctx, owner)
	if err != nil {
		return nil, 0, fmt.Errorf("统计会话总数失败: %w", err)
	}
	sessions, err := m.repo.ListSessions(ctx, owner, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("查询会话列表失败: %w", err)
	}

	infos := make([]SessionInfo, 0, len(sessions))
	for _, s := range sessions {
		lastActiveAt := ""
		if !s.UpdatedAt.IsZero() && s.Round > 0 {
			lastActiveAt = s.UpdatedAt.Format("2006-01-02T15:04:05Z")
		}
		infos = append(infos, SessionInfo{
			SessionID:    s.SessionID,
			CreatedAt:    s.CreatedAt,
			RoundCount:   s.Round,
			LastActiveAt: lastActiveAt,
			Title:        s.Title,
			Path:         "",
		})
	}
	return infos, total, nil
}

// GetHistory 获取会话历史（从 DB 重建 History 结构）
func (m *Manager) GetHistory(sessionID string) (*History, error) {
	s, err := m.repo.GetSession(context.Background(), sessionID)
	if err != nil {
		return nil, fmt.Errorf("会话不存在: %s", sessionID)
	}

	chats, err := m.repo.LoadHistory(context.Background(), sessionID)
	if err != nil {
		return nil, fmt.Errorf("读取对话历史失败: %w", err)
	}

	messages := make([]Message, 0, len(chats))
	for _, c := range chats {
		msg := Message{
			Round:            c.Round,
			ChatID:           c.ChatID,
			Timestamp:        c.EndedAt,
			Instruction:      c.Instruction,
			Result:           c.Result,
			Status:           c.Status,
			Duration:         c.Duration,
			DurationMs:       c.DurationMs,
			StepsCount:       len(c.Steps),
			AgentName:        c.AgentName,
			ParentChatID:     c.ParentChatID,
			Model:            c.Model,
			PromptTokens:     c.PromptTokens,
			CompletionTokens: c.CompletionTokens,
			TotalTokens:      c.TotalTokens,
			Error:            c.Error,
		}
		messages = append(messages, msg)
	}

	return &History{
		SessionID: sessionID,
		CreatedAt: s.CreatedAt,
		Messages:  messages,
	}, nil
}

// AppendMessage 在 DB 模式下为空操作：轮次信息已由 SaveChatRecord/SaveChat 自动维护。
// 生产代码中没有调用方；方法保留是因为它属于 Memory 接口（memory.go）。
func (m *Manager) AppendMessage(sessionID string, message *Message) error {
	// SaveChat 已将 round 自增并更新 updated_at，无需额外操作
	return nil
}

// GetRoundCount 获取对话轮数
func (m *Manager) GetRoundCount(sessionID string) int {
	s, err := m.repo.GetSession(context.Background(), sessionID)
	if err != nil {
		return 0
	}
	return s.Round
}

// GetContextMessages 返回用于 LLM 上下文构建的历史消息（截断后）
// windowSize: 保留最近 N 轮，<= 0 表示不限制
func (m *Manager) GetContextMessages(sessionID string, windowSize int) ([]Message, error) {
	history, err := m.GetHistory(sessionID)
	if err != nil {
		return nil, err
	}

	if windowSize <= 0 || len(history.Messages) <= windowSize {
		return history.Messages, nil
	}

	return history.Messages[len(history.Messages)-windowSize:], nil
}

// GetContextMessagesWithTokenLimit 返回用于 LLM 上下文构建的历史消息（两层截断）
// 第一层：按 windowSize 截轮数（<= 0 表示不限制轮数）
// 第二层：按 maxContextTokens 截 token（<= 0 表示不限制 token）
func (m *Manager) GetContextMessagesWithTokenLimit(sessionID string, windowSize int, maxContextTokens int) ([]Message, error) {
	// 1. 获取完整历史
	history, err := m.GetHistory(sessionID)
	if err != nil {
		return nil, err
	}

	messages := history.Messages

	// 2. 第一层截断：按轮数
	if windowSize > 0 && len(messages) > windowSize {
		messages = messages[len(messages)-windowSize:]
	}

	// 3. 第二层截断：按 token
	if maxContextTokens <= 0 {
		// 不限制 token，直接返回
		return messages, nil
	}

	// 按轮分组（从最新往旧遍历）
	estimator := &DefaultTokenEstimator{}
	var result []Message
	accumulated := 0

	// 从最新一轮往前累加
	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		// 估算这条消息的 token
		instructionTokens := estimator.Estimate(msg.Instruction)
		resultTokens := estimator.Estimate(msg.Result)
		msgTokens := instructionTokens + resultTokens

		// 判断加入这条消息后是否超预算
		if accumulated+msgTokens > maxContextTokens {
			// 如果已经有消息，就停止；如果还没有消息，至少保留这一轮
			if len(result) > 0 {
				break
			}
			// len(result) == 0，这是第一条消息，即使超预算也要保留（最小保障）
		}

		// 加入结果（尾插，更高效）
		result = append(result, msg)
		accumulated += msgTokens
	}

	// 反转 result 以恢复时间正序
	for i, j := 0, len(result)-1; i < j; i, j = i+1, j-1 {
		result[i], result[j] = result[j], result[i]
	}

	return result, nil
}

// SaveChatRecord 保存详细对话记录到数据库
func (m *Manager) SaveChatRecord(sessionID string, record *ChatRecord) error {
	// 确保 SessionID 字段已设置
	if record.SessionID == "" {
		record.SessionID = sessionID
	}
	return m.repo.SaveChat(context.Background(), record)
}

// SaveChatTree 在一个事务内保存一次请求产生的整棵委派树（根记录与各级委派记录），
// 会话轮次只推进一次。
func (m *Manager) SaveChatTree(sessionID string, root *ChatRecord, children []*ChatRecord) error {
	if root.SessionID == "" {
		root.SessionID = sessionID
	}
	for _, child := range children {
		if child.SessionID == "" {
			child.SessionID = sessionID
		}
	}
	return m.repo.SaveChatTree(context.Background(), root, children)
}

// ListExecutions 返回以 rootChatID 为根的委派树内全部执行记录（按开始时间升序）
// 及其 token 合计。查询限定在 sessionID 之内；根记录在该会话内不存在时返回空切片
// 与零合计。
func (m *Manager) ListExecutions(sessionID, rootChatID string) ([]*ChatRecord, repo.TokenSum, error) {
	ctx := context.Background()
	_, err := m.repo.GetChat(ctx, sessionID, rootChatID)
	if errors.Is(err, repo.ErrNotFound) {
		return []*ChatRecord{}, repo.TokenSum{}, nil
	}
	if err != nil {
		return nil, repo.TokenSum{}, fmt.Errorf("读取根对话记录失败: %w", err)
	}
	recs, err := m.repo.ListExecutions(ctx, sessionID, rootChatID)
	if err != nil {
		return nil, repo.TokenSum{}, fmt.Errorf("查询执行记录失败: %w", err)
	}
	sum, err := m.repo.SumExecutionTokens(ctx, sessionID, rootChatID)
	if err != nil {
		return nil, repo.TokenSum{}, fmt.Errorf("统计执行记录 token 失败: %w", err)
	}
	return recs, sum, nil
}

// GetChatRecord 获取单次对话详情。
// 查询限定在 sessionID 之内，记录在该会话内不存在时视为未找到。
func (m *Manager) GetChatRecord(sessionID string, chatID string) (*ChatRecord, error) {
	rec, err := m.repo.GetChat(context.Background(), sessionID, chatID)
	if err != nil {
		return nil, fmt.Errorf("对话记录不存在: %s", chatID)
	}
	return rec, nil
}

// GetLatestChatRecord 获取最近一次顶层对话记录，不加载整个历史。
func (m *Manager) GetLatestChatRecord(sessionID string) (*ChatRecord, error) {
	rec, err := m.repo.GetLatestChat(context.Background(), sessionID)
	if errors.Is(err, repo.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取最近对话失败: %w", err)
	}
	return rec, nil
}

// DeleteSession 删除会话及其所有对话记录
func (m *Manager) DeleteSession(sessionID string) error {
	return m.repo.DeleteSession(context.Background(), sessionID)
}

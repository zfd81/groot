package memory

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/db"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/repo/memorydb"
)

func initTestLogger() *logger.Logger {
	return logger.New(config.LoggingConfig{Level: "debug", Format: "json", Output: []string{"stdout"}})
}

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { sqlxDB.Close() })
	memRepo := memorydb.New(sqlxDB, dialect)
	return NewManager(initTestLogger(), memRepo)
}

func TestGenerateSessionID(t *testing.T) {
	id := GenerateSessionID()

	// 验证格式: {YYYYMMDDHHMMSSmmm}_{random4}
	if !strings.Contains(id, "_") {
		t.Errorf("GenerateSessionID() 格式错误: 应包含 '_' 分隔符, got %s", id)
	}

	parts := strings.Split(id, "_")
	if len(parts) != 2 {
		t.Errorf("GenerateSessionID() 格式错误: 应有 2 部分, got %d", len(parts))
	}

	// 时间戳部分应为 17 位 (YYYYMMDDHHMMSSmmm)
	if len(parts[0]) != 17 {
		t.Errorf("GenerateSessionID() 时间戳部分长度错误: got %d, want 17", len(parts[0]))
	}

	// 随机部分应为 4 位
	if len(parts[1]) != 4 {
		t.Errorf("GenerateSessionID() 随机部分长度错误: got %d, want 4", len(parts[1]))
	}
}

func TestGenerateSessionID_Uniqueness(t *testing.T) {
	ids := make(map[string]bool)
	for i := 0; i < 100; i++ {
		id := GenerateSessionID()
		if ids[id] {
			t.Errorf("GenerateSessionID() 生成重复 ID: %s", id)
		}
		ids[id] = true
	}
}

func TestGenerateStepID(t *testing.T) {
	id := GenerateStepID()

	// 验证格式: {YYYYMMDD}-{HHMMSSmmm}-{random6}
	parts := strings.Split(id, "-")
	if len(parts) != 3 {
		t.Errorf("GenerateStepID() 格式错误: 应有 3 部分, got %d", len(parts))
	}

	// 日期部分应为 8 位
	if len(parts[0]) != 8 {
		t.Errorf("GenerateStepID() 日期部分长度错误: got %d, want 8", len(parts[0]))
	}

	// 时间部分应为 9 位
	if len(parts[1]) != 9 {
		t.Errorf("GenerateStepID() 时间部分长度错误: got %d, want 9", len(parts[1]))
	}

	// 随机部分应为 6 位
	if len(parts[2]) != 6 {
		t.Errorf("GenerateStepID() 随机部分长度错误: got %d, want 6", len(parts[2]))
	}
}

func TestGenerateStepID_Uniqueness(t *testing.T) {
	ids := make(map[string]bool)
	for i := 0; i < 100; i++ {
		id := GenerateStepID()
		if ids[id] {
			t.Errorf("GenerateStepID() 生成重复 ID: %s", id)
		}
		ids[id] = true
	}
}

// Manager 测试

func TestNewManager(t *testing.T) {
	if mgr := newTestManager(t); mgr == nil {
		t.Fatal("NewManager() 返回 nil")
	}
}

func TestNewManager_PanicsOnNilRepo(t *testing.T) {
	log := initTestLogger()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected panic on nil memRepo")
		}
	}()
	_ = NewManager(log, nil)
}

func TestManager_CreateSession(t *testing.T) {
	mgr := newTestManager(t)

	t.Run("空 userID", func(t *testing.T) {
		sessionID := "test_session_001"
		if err := mgr.CreateSession(sessionID, "", "", ""); err != nil {
			t.Fatalf("CreateSession() 失败: %v", err)
		}
		if !mgr.ExistsSession(sessionID) {
			t.Error("CreateSession() 后 ExistsSession() 应返回 true")
		}
	})

	t.Run("带 userID", func(t *testing.T) {
		sessionID := "test_session_002"
		userID := "user-abc"
		if err := mgr.CreateSession(sessionID, "", userID, ""); err != nil {
			t.Fatalf("CreateSession() with userID 失败: %v", err)
		}
		if !mgr.ExistsSession(sessionID) {
			t.Error("CreateSession() 后 ExistsSession() 应返回 true")
		}
		// 验证 user_id 已写入
		s, err := mgr.repo.GetSession(context.Background(), sessionID)
		if err != nil {
			t.Fatalf("GetSession() 失败: %v", err)
		}
		if s.UserID != userID {
			t.Errorf("UserID 期望 %q，实际 %q", userID, s.UserID)
		}
	})
}

func TestManager_ExistsSession(t *testing.T) {
	mgr := newTestManager(t)

	sessionID := "test_session_002"

	// 未创建时不应存在
	if mgr.ExistsSession(sessionID) {
		t.Error("ExistsSession() 应返回 false 未创建会话")
	}

	// 创建后应存在
	mgr.CreateSession(sessionID, "", "", "")
	if !mgr.ExistsSession(sessionID) {
		t.Error("ExistsSession() 应返回 true 已创建会话")
	}
}

func TestManager_GetHistory(t *testing.T) {
	mgr := newTestManager(t)

	sessionID := "test_session_003"
	mgr.CreateSession(sessionID, "", "", "")

	history, err := mgr.GetHistory(sessionID)
	if err != nil {
		t.Fatalf("GetHistory() 失败: %v", err)
	}

	if history.SessionID != sessionID {
		t.Errorf("GetHistory().SessionID = %s, want %s", history.SessionID, sessionID)
	}

	if len(history.Messages) != 0 {
		t.Errorf("GetHistory().Messages 初始应为空, got %d", len(history.Messages))
	}
}

func TestManager_GetHistory_NotExist(t *testing.T) {
	mgr := newTestManager(t)

	_, err := mgr.GetHistory("nonexistent")
	if err == nil {
		t.Error("GetHistory() 应返回错误当会话不存在")
	}
}

// GetHistory 的消息应携带该轮的 token 用量与毫秒级耗时（供 Web 界面展示）。
func TestManager_GetHistory_TokensAndDuration(t *testing.T) {
	mgr := newTestManager(t)

	sessionID := "test_session_tokens"
	mgr.CreateSession(sessionID, "", "", "")

	rec := &ChatRecord{
		ChatID:           "chat_tok_001",
		SessionID:        sessionID,
		Instruction:      "问题",
		Result:           "回答",
		Status:           "completed",
		StartedAt:        time.Now(),
		EndedAt:          time.Now(),
		Duration:         15,
		DurationMs:       15300,
		PromptTokens:     3588,
		CompletionTokens: 244,
		TotalTokens:      3832,
	}
	if err := mgr.SaveChatRecord(sessionID, rec); err != nil {
		t.Fatalf("SaveChatRecord() 失败: %v", err)
	}

	history, err := mgr.GetHistory(sessionID)
	if err != nil {
		t.Fatalf("GetHistory() 失败: %v", err)
	}
	if len(history.Messages) != 1 {
		t.Fatalf("GetHistory().Messages 长度 = %d, want 1", len(history.Messages))
	}

	msg := history.Messages[0]
	if msg.PromptTokens != 3588 {
		t.Errorf("PromptTokens = %d, want 3588", msg.PromptTokens)
	}
	if msg.CompletionTokens != 244 {
		t.Errorf("CompletionTokens = %d, want 244", msg.CompletionTokens)
	}
	if msg.TotalTokens != 3832 {
		t.Errorf("TotalTokens = %d, want 3832", msg.TotalTokens)
	}
	if msg.DurationMs != 15300 {
		t.Errorf("DurationMs = %d, want 15300", msg.DurationMs)
	}
	if msg.Duration != 15 {
		t.Errorf("Duration = %d, want 15", msg.Duration)
	}
}

func TestManager_AppendMessage(t *testing.T) {
	mgr := newTestManager(t)

	sessionID := "test_session_004"
	mgr.CreateSession(sessionID, "", "", "")

	// AppendMessage 在 DB 模式下是空操作，不影响 GetHistory 结果
	// (轮次数据由 SaveChatRecord 维护)
	msg := &Message{
		Round:       1,
		ChatID:      "chat_001",
		Timestamp:   time.Now(),
		Instruction: "测试指令",
		Result:      "测试结果",
		Status:      "completed",
	}

	err := mgr.AppendMessage(sessionID, msg)
	if err != nil {
		t.Fatalf("AppendMessage() 失败: %v", err)
	}
}

func TestManager_GetRoundCount(t *testing.T) {
	mgr := newTestManager(t)

	sessionID := "test_session_005"
	mgr.CreateSession(sessionID, "", "", "")

	// 初始应为 0
	if mgr.GetRoundCount(sessionID) != 0 {
		t.Errorf("GetRoundCount() 初始应为 0, got %d", mgr.GetRoundCount(sessionID))
	}

	// SaveChatRecord 后 round 递增
	for i := 1; i <= 3; i++ {
		rec := &ChatRecord{
			ChatID:    fmt.Sprintf("chat_%03d", i),
			SessionID: sessionID,
			Status:    "success",
			StartedAt: time.Now(),
		}
		if err := mgr.SaveChatRecord(sessionID, rec); err != nil {
			t.Fatalf("SaveChatRecord round=%d: %v", i, err)
		}
	}

	if mgr.GetRoundCount(sessionID) != 3 {
		t.Errorf("GetRoundCount() 应为 3, got %d", mgr.GetRoundCount(sessionID))
	}
}

func TestManager_SaveChatRecord(t *testing.T) {
	mgr := newTestManager(t)

	sessionID := "test_session_006"
	mgr.CreateSession(sessionID, "", "", "")

	record := &ChatRecord{
		ChatID:      "20260611100000001",
		SessionID:   sessionID,
		Instruction: "测试指令",
		Result:      "测试结果",
		Status:      "success",
		StartedAt:   time.Now(),
		Steps: []Step{
			{StepID: "step_001", Type: "tool", Name: "test_tool", Status: "success"},
		},
	}

	err := mgr.SaveChatRecord(sessionID, record)
	if err != nil {
		t.Fatalf("SaveChatRecord() 失败: %v", err)
	}

	// 验证可以读回
	got, err := mgr.GetChatRecord(sessionID, "20260611100000001")
	if err != nil {
		t.Fatalf("GetChatRecord() 失败: %v", err)
	}
	if got.Instruction != "测试指令" {
		t.Errorf("Instruction mismatch: got %s, want 测试指令", got.Instruction)
	}
}

func TestManager_GetChatRecord(t *testing.T) {
	mgr := newTestManager(t)

	sessionID := "test_session_007"
	mgr.CreateSession(sessionID, "", "", "")

	record := &ChatRecord{
		ChatID:      "20260611100000002",
		SessionID:   sessionID,
		Instruction: "测试指令",
		Result:      "测试结果",
		Status:      "success",
		StartedAt:   time.Now(),
	}
	mgr.SaveChatRecord(sessionID, record)

	got, err := mgr.GetChatRecord(sessionID, "20260611100000002")
	if err != nil {
		t.Fatalf("GetChatRecord() 失败: %v", err)
	}

	if got.Instruction != "测试指令" {
		t.Errorf("GetChatRecord().Instruction = %s, want 测试指令", got.Instruction)
	}
}

func TestManager_GetChatRecord_NotExist(t *testing.T) {
	mgr := newTestManager(t)

	if err := mgr.CreateSession("test-session", "", "", ""); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	_, err := mgr.GetChatRecord("test-session", "nonexistent-chat-id")
	if err == nil {
		t.Fatal("expected error for non-existent chat record")
	}
	if !strings.Contains(err.Error(), "对话记录不存在") {
		t.Errorf("expected error to contain '对话记录不存在', got: %v", err)
	}
}

func TestManager_ListSessions(t *testing.T) {
	mgr := newTestManager(t)

	// 创建多个会话
	for i := 1; i <= 5; i++ {
		sessionID := GenerateSessionID()
		mgr.CreateSession(sessionID, "", "", "")
		time.Sleep(1 * time.Millisecond) // 确保时间不同
	}

	sessions, total, err := mgr.ListSessions(nil, 10, 0)
	if err != nil {
		t.Fatalf("ListSessions() 失败: %v", err)
	}

	if total != 5 {
		t.Errorf("ListSessions() total = %d, want 5", total)
	}

	if len(sessions) != 5 {
		t.Errorf("ListSessions() 返回数量 = %d, want 5", len(sessions))
	}
}

func TestManager_ListSessions_Pagination(t *testing.T) {
	mgr := newTestManager(t)

	// 创建 10 个会话
	for i := 1; i <= 10; i++ {
		sessionID := GenerateSessionID()
		mgr.CreateSession(sessionID, "", "", "")
		time.Sleep(1 * time.Millisecond)
	}

	// 第一页
	sessions, _, _ := mgr.ListSessions(nil, 3, 0)
	if len(sessions) != 3 {
		t.Errorf("ListSessions(limit=3, offset=0) 应返回 3 条, got %d", len(sessions))
	}

	// 第二页
	sessions2, _, _ := mgr.ListSessions(nil, 3, 3)
	if len(sessions2) != 3 {
		t.Errorf("ListSessions(limit=3, offset=3) 应返回 3 条, got %d", len(sessions2))
	}

	// 验证分页不重叠
	if sessions[0].SessionID == sessions2[0].SessionID {
		t.Error("分页应返回不同会话")
	}

	// 超出范围
	sessions3, _, _ := mgr.ListSessions(nil, 3, 100)
	if len(sessions3) != 0 {
		t.Errorf("ListSessions(offset=100) 应返回空, got %d", len(sessions3))
	}
}

func TestManager_GetContextMessages(t *testing.T) {
	mgr := newTestManager(t)

	sessionID := "test_session_context"
	mgr.CreateSession(sessionID, "", "", "")

	// 保存 5 条成功的 chat record（只有 completed + agent_name="" 才进 LoadHistory）
	for i := 1; i <= 5; i++ {
		rec := &ChatRecord{
			ChatID:      fmt.Sprintf("2026061110000000%d", i),
			SessionID:   sessionID,
			Instruction: fmt.Sprintf("指令 %d", i),
			Result:      fmt.Sprintf("结果 %d", i),
			Status:      "completed",
			StartedAt:   time.Now(),
		}
		if err := mgr.SaveChatRecord(sessionID, rec); err != nil {
			t.Fatalf("SaveChatRecord i=%d: %v", i, err)
		}
	}

	t.Run("窗口内全部返回", func(t *testing.T) {
		msgs, err := mgr.GetContextMessages(sessionID, 10)
		if err != nil {
			t.Fatalf("GetContextMessages() 失败: %v", err)
		}
		if len(msgs) != 5 {
			t.Errorf("windowSize=10 时应返回全部 5 条, got %d", len(msgs))
		}
	})

	t.Run("窗口截断", func(t *testing.T) {
		msgs, err := mgr.GetContextMessages(sessionID, 3)
		if err != nil {
			t.Fatalf("GetContextMessages() 失败: %v", err)
		}
		if len(msgs) != 3 {
			t.Errorf("windowSize=3 时应返回 3 条, got %d", len(msgs))
		}
		if msgs[0].Round != 3 {
			t.Errorf("截断后第一条应为 round=3, got %d", msgs[0].Round)
		}
		if msgs[2].Round != 5 {
			t.Errorf("截断后最后一条应为 round=5, got %d", msgs[2].Round)
		}
	})

	t.Run("windowSize=0 不限制", func(t *testing.T) {
		msgs, err := mgr.GetContextMessages(sessionID, 0)
		if err != nil {
			t.Fatalf("GetContextMessages() 失败: %v", err)
		}
		if len(msgs) != 5 {
			t.Errorf("windowSize=0 时应返回全部, got %d", len(msgs))
		}
	})

	t.Run("windowSize=-1 不限制", func(t *testing.T) {
		msgs, err := mgr.GetContextMessages(sessionID, -1)
		if err != nil {
			t.Fatalf("GetContextMessages() 失败: %v", err)
		}
		if len(msgs) != 5 {
			t.Errorf("windowSize=-1 时应返回全部, got %d", len(msgs))
		}
	})

	t.Run("会话不存在", func(t *testing.T) {
		_, err := mgr.GetContextMessages("nonexistent", 10)
		if err == nil {
			t.Error("GetContextMessages() 应对不存在的会话返回错误")
		}
	})
}

func TestManager_GetLatestChatRecord(t *testing.T) {
	mgr := newTestManager(t)

	sessionID := "test_session_latest"
	mgr.CreateSession(sessionID, "", "", "")

	// 无记录时应返回 nil, nil
	rec, err := mgr.GetLatestChatRecord(sessionID)
	if err != nil {
		t.Fatalf("GetLatestChatRecord() (empty) 失败: %v", err)
	}
	if rec != nil {
		t.Errorf("GetLatestChatRecord() 空会话应返回 nil, got %+v", rec)
	}

	// 保存两条记录
	for i := 1; i <= 2; i++ {
		mgr.SaveChatRecord(sessionID, &ChatRecord{
			ChatID:      fmt.Sprintf("2026061110000010%d", i),
			SessionID:   sessionID,
			Instruction: fmt.Sprintf("指令 %d", i),
			Status:      "completed",
			StartedAt:   time.Now(),
		})
	}

	latest, err := mgr.GetLatestChatRecord(sessionID)
	if err != nil {
		t.Fatalf("GetLatestChatRecord() 失败: %v", err)
	}
	if latest == nil {
		t.Fatal("GetLatestChatRecord() 应返回最后一条记录, got nil")
	}
	if latest.Instruction != "指令 2" {
		t.Errorf("GetLatestChatRecord() 应返回最后一条, got instruction=%s", latest.Instruction)
	}
}

func TestManager_DeleteSession(t *testing.T) {
	mgr := newTestManager(t)

	sessionID := "test_session_delete"
	mgr.CreateSession(sessionID, "", "", "")

	// 保存一条记录
	mgr.SaveChatRecord(sessionID, &ChatRecord{
		ChatID:    "20260611100000200",
		SessionID: sessionID,
		Status:    "success",
		StartedAt: time.Now(),
	})

	if err := mgr.DeleteSession(sessionID); err != nil {
		t.Fatalf("DeleteSession() 失败: %v", err)
	}

	// 删除后会话不应存在
	if mgr.ExistsSession(sessionID) {
		t.Error("DeleteSession() 后 ExistsSession() 应返回 false")
	}

	// GetHistory 应返回错误
	if _, err := mgr.GetHistory(sessionID); err == nil {
		t.Error("DeleteSession() 后 GetHistory() 应返回错误")
	}
}

func TestManager_GetContextMessagesWithTokenLimit_OnlyTokenLimit(t *testing.T) {
	mgr := newTestManager(t)
	sessionID := "test-session-token-limit"

	if err := mgr.CreateSession(sessionID, "", "user1", ""); err != nil {
		t.Fatalf("创建会话失败: %v", err)
	}

	// 添加 3 轮消息
	// 轮1: "AAAA" + "AAAA" = 1 + 1 = 2 tokens (每个4字符/4=1 token)
	mgr.SaveChatRecord(sessionID, &ChatRecord{
		ChatID:      "20260626100000001",
		SessionID:   sessionID,
		Instruction: "AAAA",
		Result:      "AAAA",
		Status:      "completed",
		StartedAt:   time.Now(),
	})
	// 轮2: "BBBBBBBB" + "BBBBBBBB" = 2 + 2 = 4 tokens (每个8字符/4=2 tokens)
	mgr.SaveChatRecord(sessionID, &ChatRecord{
		ChatID:      "20260626100000002",
		SessionID:   sessionID,
		Instruction: "BBBBBBBB",
		Result:      "BBBBBBBB",
		Status:      "completed",
		StartedAt:   time.Now(),
	})
	// 轮3: "CCCCCCCCCCCCCCCC" + "CCCCCCCCCCCCCCCC" = 4 + 4 = 8 tokens (每个16字符/4=4 tokens)
	mgr.SaveChatRecord(sessionID, &ChatRecord{
		ChatID:      "20260626100000003",
		SessionID:   sessionID,
		Instruction: "CCCCCCCCCCCCCCCC",
		Result:      "CCCCCCCCCCCCCCCC",
		Status:      "completed",
		StartedAt:   time.Now(),
	})

	// 限制 13 tokens：应该返回轮2和轮3（4+8=12 tokens < 13）
	msgs, err := mgr.GetContextMessagesWithTokenLimit(sessionID, -1, 13)
	if err != nil {
		t.Fatalf("GetContextMessagesWithTokenLimit() 失败: %v", err)
	}

	if len(msgs) != 2 {
		t.Errorf("期望返回 2 条消息（轮2+轮3），实际 %d 条", len(msgs))
	}
	if len(msgs) > 0 && msgs[0].Round != 2 {
		t.Errorf("第一条消息应该是轮2，实际 %d", msgs[0].Round)
	}
}

func TestManager_GetContextMessagesWithTokenLimit_BothLimits(t *testing.T) {
	mgr := newTestManager(t)
	sessionID := "test-session-both-limits"

	if err := mgr.CreateSession(sessionID, "", "user1", ""); err != nil {
		t.Fatalf("创建会话失败: %v", err)
	}

	// 添加 5 轮消息，每轮 "AAAA" + "AAAA" = 1 + 1 = 2 tokens
	for i := 1; i <= 5; i++ {
		mgr.SaveChatRecord(sessionID, &ChatRecord{
			ChatID:      fmt.Sprintf("2026062610000000%d", i),
			SessionID:   sessionID,
			Instruction: "AAAA", // 4字符/4=1 token
			Result:      "AAAA", // 4字符/4=1 token，合计 2 tokens/轮
			Status:      "completed",
			StartedAt:   time.Now(),
		})
	}

	// windowSize=3 先截到最近 3 轮（轮3、4、5，共 6 tokens）
	// maxContextTokens=4 再截到 4 tokens（轮4、5，共 4 tokens）
	msgs, err := mgr.GetContextMessagesWithTokenLimit(sessionID, 3, 4)
	if err != nil {
		t.Fatalf("GetContextMessagesWithTokenLimit() 失败: %v", err)
	}

	if len(msgs) != 2 {
		t.Errorf("期望返回 2 条消息（轮4+轮5），实际 %d 条", len(msgs))
	}
	if len(msgs) > 0 && msgs[0].Round != 4 {
		t.Errorf("第一条消息应该是轮4，实际 %d", msgs[0].Round)
	}
}

func TestManager_GetContextMessagesWithTokenLimit_MinGuarantee(t *testing.T) {
	mgr := newTestManager(t)
	sessionID := "test-session-min-guarantee"

	if err := mgr.CreateSession(sessionID, "", "user1", ""); err != nil {
		t.Fatalf("创建会话失败: %v", err)
	}

	// 添加 1 轮，内容很长（超过预算）
	longText := string(make([]byte, 100)) // 100 字符 = 25 tokens
	mgr.SaveChatRecord(sessionID, &ChatRecord{
		ChatID:      "20260626100000001",
		SessionID:   sessionID,
		Instruction: longText,
		Result:      longText,
		Status:      "completed",
		StartedAt:   time.Now(),
	})

	// 预算只有 10 tokens，但应该至少返回最近一轮
	msgs, err := mgr.GetContextMessagesWithTokenLimit(sessionID, -1, 10)
	if err != nil {
		t.Fatalf("GetContextMessagesWithTokenLimit() 失败: %v", err)
	}

	if len(msgs) != 1 {
		t.Errorf("即使超预算，应至少返回最近一轮，实际 %d 条", len(msgs))
	}
}

// GetHistory 的消息应携带该轮实际使用的模型名；旧记录为空时保持空串。
func TestManager_GetHistory_Model(t *testing.T) {
	mgr := newTestManager(t)

	sessionID := "test_session_model"
	mgr.CreateSession(sessionID, "", "", "")

	first := time.Now().Add(-time.Minute)
	records := []*ChatRecord{
		{
			ChatID: "chat_model_001", SessionID: sessionID, Round: 1,
			Instruction: "问1", Result: "答1", Status: "completed",
			StartedAt: first, EndedAt: first, Model: "qwen3-max",
		},
		{
			ChatID: "chat_model_002", SessionID: sessionID, Round: 2,
			Instruction: "问2", Result: "答2", Status: "completed",
			StartedAt: time.Now(), EndedAt: time.Now(),
		},
	}
	for _, rec := range records {
		if err := mgr.SaveChatRecord(sessionID, rec); err != nil {
			t.Fatalf("SaveChatRecord(%s) 失败: %v", rec.ChatID, err)
		}
	}

	history, err := mgr.GetHistory(sessionID)
	if err != nil {
		t.Fatalf("GetHistory() 失败: %v", err)
	}
	if len(history.Messages) != 2 {
		t.Fatalf("GetHistory().Messages 长度 = %d, want 2", len(history.Messages))
	}
	if got := history.Messages[0].Model; got != "qwen3-max" {
		t.Errorf("Messages[0].Model = %q, want %q", got, "qwen3-max")
	}
	if got := history.Messages[1].Model; got != "" {
		t.Errorf("Messages[1].Model = %q, want 空串", got)
	}
}

package memory

import "github.com/zfd81/groot/internal/repo"

// Memory 接口定义
type Memory interface {
	// Session 管理
	CreateSession(sessionID, tenantID, userID, title string) error
	RenameSession(sessionID, title string) error
	ExistsSession(sessionID string) bool
	OwnsSession(sessionID, tenantID, userID string) bool
	GetSessionInfo(sessionID string) (*SessionInfo, error)
	ListSessions(owner *repo.SessionOwner, limit, offset int) ([]SessionInfo, int, error)

	// History 管理
	AppendMessage(sessionID string, message *Message) error
	GetHistory(sessionID string) (*History, error)
	GetRoundCount(sessionID string) int
	GetContextMessages(sessionID string, windowSize int) ([]Message, error)
	GetContextMessagesWithTokenLimit(sessionID string, windowSize int, maxContextTokens int) ([]Message, error)

	// Chat 记录管理
	SaveChatRecord(sessionID string, record *ChatRecord) error
	SaveChildChatRecord(sessionID string, record *ChatRecord) error
	GetChatRecord(sessionID string, chatID string) (*ChatRecord, error)
	GetLatestChatRecord(sessionID string) (*ChatRecord, error)

	// 会话文件目录提示
	GetSessionMdContent(sessionID string) (string, error)
}

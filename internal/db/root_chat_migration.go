package db

import (
	"fmt"

	"github.com/jmoiron/sqlx"
)

// rootChatIndexQueryMySQL 探测 idx_mc_root 是否已存在。MySQL 不支持
// CREATE INDEX IF NOT EXISTS，需先查 information_schema。
const rootChatIndexQueryMySQL = `SELECT COUNT(*) FROM information_schema.statistics
	WHERE table_schema=DATABASE() AND table_name='memory_chats' AND index_name='idx_mc_root'`

// MigrateRootChatID 确保 memory_chats 上有 root_chat_id 列及其索引 idx_mc_root。
// 可重复执行；既有记录的 root_chat_id 保持空串，不回填。
// 索引只在这里创建：建表语句先于补列执行，写进建表语句列表会让既有库因列不存在而失败。
func MigrateRootChatID(db *sqlx.DB, dialect Dialect) error {
	var count int
	if err := db.Get(&count, rootChatColumnQuery(dialect)); err != nil {
		return fmt.Errorf("check memory_chats.root_chat_id: %w", err)
	}
	if count == 0 {
		if _, err := db.Exec(`ALTER TABLE memory_chats ADD COLUMN root_chat_id VARCHAR(128) NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("add memory_chats.root_chat_id: %w", err)
		}
	}

	createIndex := `CREATE INDEX IF NOT EXISTS idx_mc_root ON memory_chats(root_chat_id)`
	if dialect == DialectMySQL {
		if err := db.Get(&count, rootChatIndexQueryMySQL); err != nil {
			return fmt.Errorf("check index idx_mc_root: %w", err)
		}
		if count > 0 {
			return nil
		}
		createIndex = `CREATE INDEX idx_mc_root ON memory_chats(root_chat_id)`
	}
	if _, err := db.Exec(createIndex); err != nil {
		return fmt.Errorf("create index idx_mc_root: %w", err)
	}
	return nil
}

func rootChatColumnQuery(dialect Dialect) string {
	switch dialect {
	case DialectMySQL:
		return `SELECT COUNT(*) FROM information_schema.columns
			WHERE table_schema=DATABASE() AND table_name='memory_chats' AND column_name='root_chat_id'`
	case DialectPostgres:
		return `SELECT COUNT(*) FROM information_schema.columns
			WHERE table_schema=current_schema() AND table_name='memory_chats' AND column_name='root_chat_id'`
	default:
		return `SELECT COUNT(*) FROM pragma_table_info('memory_chats') WHERE name='root_chat_id'`
	}
}

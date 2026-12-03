package db

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jmoiron/sqlx"

	"github.com/zfd81/groot/internal/repo"
)

// MigrateParentChatID adds the approved parent-chat column to an existing
// memory_chats table, then restores relations against genuine parent records.
// Existing columns are untouched and a rerun never overwrites a known parent.
func MigrateParentChatID(db *sqlx.DB, dialect Dialect) error {
	exists, err := parentChatColumnExists(db, dialect)
	if err != nil {
		return fmt.Errorf("check memory_chats.parent_chat_id: %w", err)
	}
	if !exists {
		if _, err := db.Exec(`ALTER TABLE memory_chats ADD COLUMN parent_chat_id VARCHAR(128) NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("add memory_chats.parent_chat_id: %w", err)
		}
	}
	return backfillParentChatIDs(db, dialect)
}

func parentChatColumnExists(db *sqlx.DB, dialect Dialect) (bool, error) {
	var query string
	switch dialect {
	case DialectMySQL:
		query = `SELECT COUNT(*) FROM information_schema.columns
			WHERE table_schema=DATABASE() AND table_name='memory_chats' AND column_name='parent_chat_id'`
	case DialectPostgres:
		query = `SELECT COUNT(*) FROM information_schema.columns
			WHERE table_schema=current_schema() AND table_name='memory_chats' AND column_name='parent_chat_id'`
	default:
		query = `SELECT COUNT(*) FROM pragma_table_info('memory_chats') WHERE name='parent_chat_id'`
	}
	var count int
	if err := db.Get(&count, db.Rebind(query)); err != nil {
		return false, err
	}
	return count > 0, nil
}

// backfillParentChatIDs requires parent_chat_id to exist. Callers must invoke
// MigrateParentChatID for column detection/creation first.
func backfillParentChatIDs(db *sqlx.DB, dialect Dialect) error {
	var pending int
	if err := db.Get(&pending, `SELECT COUNT(*) FROM memory_chats WHERE agent_name <> '' AND parent_chat_id=''`); err != nil {
		return fmt.Errorf("find unassigned child chats: %w", err)
	}
	if pending == 0 {
		return nil
	}
	var parents []struct {
		ChatID    string `db:"chat_id"`
		SessionID string `db:"session_id"`
		Round     int    `db:"round"`
	}
	parentQuery := `SELECT DISTINCT p.chat_id, p.session_id, p.round
		FROM memory_chats AS p
		INNER JOIN memory_chats AS c
		ON c.session_id=p.session_id AND c.round=p.round AND c.agent_name <> '' AND c.parent_chat_id=''
		WHERE p.parent_chat_id='' AND p.chat_id <> ''
		AND (SUBSTR(c.chat_id,1,LENGTH(p.chat_id)+1)=p.chat_id||'_'
		OR c.chat_id GLOB 'p[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]_*')`
	if dialect == DialectMySQL {
		parentQuery = `SELECT DISTINCT p.chat_id, p.session_id, p.round
		FROM memory_chats AS p
		INNER JOIN memory_chats AS c ON c.session_id=p.session_id AND c.round=p.round
			AND c.agent_name <> '' AND c.parent_chat_id=''
		WHERE p.parent_chat_id='' AND p.chat_id <> ''
		AND (LEFT(c.chat_id,CHAR_LENGTH(p.chat_id)+1)=CONCAT(p.chat_id,'_')
		OR c.chat_id REGEXP '^p[0-9a-f]{16}_')`
	} else if dialect == DialectPostgres {
		parentQuery = strings.ReplaceAll(parentQuery, `c.chat_id GLOB 'p`, `c.chat_id SIMILAR TO 'p`)
	}
	if err := db.Select(&parents, db.Rebind(parentQuery)); err != nil {
		return fmt.Errorf("select parent chat IDs: %w", err)
	}
	if len(parents) == 0 {
		return nil
	}
	// A typed NULL sentinel keeps every SQL dialect's VALUES table well-typed,
	// including when the first genuine candidate has an integer round. It never
	// matches because the parent join requires a non-null session_id.
	values := "(?,?,?,?)"
	if dialect == DialectPostgres {
		values = "(CAST(? AS TEXT),CAST(? AS TEXT),CAST(? AS TEXT),CAST(? AS INT))"
	}
	args := []interface{}{nil, nil, nil, nil}
	for _, parent := range parents {
		compactID := repo.CompactChildPrefix(parent.ChatID)
		if utf8.RuneCountInString(parent.ChatID)+3+13 <= 64 {
			values += ",(?,?,?,?)"
			args = append(args, parent.ChatID, parent.ChatID, parent.SessionID, parent.Round)
		}
		values += ",(?,?,?,?)"
		args = append(args, parent.ChatID, compactID, parent.SessionID, parent.Round)
	}
	candidateRelation := `(VALUES ` + values + `) AS candidates(original_id, representative_id, session_id, round)`
	if dialect == DialectSQLite {
		candidateRelation = `(SELECT column1 AS original_id, column2 AS representative_id, column3 AS session_id, column4 AS round
			FROM (VALUES ` + values + `) LIMIT -1 OFFSET 0) AS candidates`
	}
	length := "LENGTH"
	if dialect == DialectMySQL {
		length = "CHAR_LENGTH"
	}
	// This joined query has one candidate row per chat/parent ID pair and does
	// not correlate an UPDATE target from a self-select subquery. Duplicate raw
	// and compact representations of one parent select the identical original
	// ID, so the join does not create ambiguous values.
	update := `UPDATE memory_chats AS c SET parent_chat_id=candidates.original_id
		FROM ` + candidateRelation + `
		INNER JOIN memory_chats AS p
			ON p.chat_id=candidates.original_id AND p.session_id=candidates.session_id AND p.round=candidates.round
		WHERE c.agent_name <> '' AND c.parent_chat_id=''
			AND c.session_id=candidates.session_id AND c.round=candidates.round
			AND SUBSTR(c.chat_id,1,` + length + `(candidates.representative_id)+1)=candidates.representative_id||'_'`
	if dialect == DialectMySQL {
		update = `UPDATE memory_chats AS c
			INNER JOIN ` + candidateRelation + `
				ON LEFT(c.chat_id,CHAR_LENGTH(candidates.representative_id)+1)=CONCAT(candidates.representative_id,'_')
			INNER JOIN memory_chats AS p
				ON p.chat_id=candidates.original_id AND p.session_id=candidates.session_id AND p.round=candidates.round
			SET c.parent_chat_id=candidates.original_id
			WHERE c.agent_name <> '' AND c.parent_chat_id=''
				AND c.session_id=candidates.session_id AND c.round=candidates.round`
	}
	if _, err := db.Exec(db.Rebind(update), args...); err != nil {
		return fmt.Errorf("backfill memory_chats.parent_chat_id: %w", err)
	}
	return nil
}

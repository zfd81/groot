package db

import (
	"fmt"

	"github.com/jmoiron/sqlx"
)

// Migrate 按方言执行建表语句，建出尚不存在的表和索引。
// 只新建：库中已存在的表保持原样，不补列、不改索引、不改数据。
func Migrate(db *sqlx.DB, dialect Dialect) error {
	for _, stmt := range ddlStatements(dialect) {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("db migrate: %w", err)
		}
	}
	return nil
}

func ddlStatements(d Dialect) []string {
	switch d {
	case DialectMySQL:
		return mysqlDDL()
	case DialectPostgres:
		return postgresDDL()
	default:
		return sqliteDDL()
	}
}

func sqliteDDL() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS cluster_members (
			reg_id       TEXT NOT NULL PRIMARY KEY,
			role         TEXT NOT NULL,
			host         TEXT NOT NULL,
			port         INTEGER NOT NULL,
			pid          INTEGER NOT NULL,
			heartbeat_at INTEGER NOT NULL,
			created_at   INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS schedule_tasks (
			id            INTEGER PRIMARY KEY AUTOINCREMENT,
			task_id       TEXT NOT NULL,
			name          TEXT NOT NULL,
			schedule_expr TEXT NOT NULL,
			status        TEXT NOT NULL,
			payload       TEXT NOT NULL,
			next_run_at   INTEGER,
			last_run_at   INTEGER,
			version       INTEGER NOT NULL DEFAULT 0,
			created_at    INTEGER NOT NULL,
			updated_at    INTEGER NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_task_id ON schedule_tasks(task_id)`,
		`CREATE INDEX IF NOT EXISTS idx_status_next_run ON schedule_tasks(status, next_run_at)`,
		`CREATE INDEX IF NOT EXISTS idx_st_updated_at ON schedule_tasks(updated_at)`,
		`CREATE TABLE IF NOT EXISTS schedule_executions (
			id           INTEGER PRIMARY KEY AUTOINCREMENT,
			execution_id TEXT NOT NULL,
			task_id      TEXT NOT NULL,
			started_at   INTEGER NOT NULL,
			finished_at  INTEGER,
			status       TEXT NOT NULL,
			detail       TEXT NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_execution_id ON schedule_executions(execution_id)`,
		`CREATE INDEX IF NOT EXISTS idx_task_started ON schedule_executions(task_id, started_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_se_started_at ON schedule_executions(started_at)`,
		`CREATE TABLE IF NOT EXISTS memory_sessions (
			session_id TEXT NOT NULL PRIMARY KEY,
			tenant_id  TEXT NOT NULL DEFAULT '',
			user_id    TEXT NOT NULL DEFAULT '',
			title      TEXT NOT NULL DEFAULT '',
			prompt     TEXT NOT NULL DEFAULT '',
			round      INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ms_user_id ON memory_sessions(user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_ms_tenant_user ON memory_sessions(tenant_id, user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_ms_updated_at ON memory_sessions(updated_at)`,
		`CREATE TABLE IF NOT EXISTS memory_chats (
			chat_id           TEXT NOT NULL,
			session_id        TEXT NOT NULL,
			round             INTEGER NOT NULL,
			parent_chat_id    VARCHAR(128) NOT NULL DEFAULT '',
			root_chat_id      VARCHAR(128) NOT NULL DEFAULT '',
			agent_name        TEXT NOT NULL DEFAULT '',
			caller            TEXT NOT NULL DEFAULT '',
			prompt            TEXT NOT NULL DEFAULT '',
			instruction       TEXT NOT NULL,
			result            TEXT NOT NULL DEFAULT '',
			steps             TEXT NOT NULL DEFAULT '',
			status            TEXT NOT NULL,
			error             TEXT NOT NULL DEFAULT '',
			model             TEXT NOT NULL DEFAULT '',
			prompt_tokens     INTEGER NOT NULL DEFAULT 0,
			completion_tokens INTEGER NOT NULL DEFAULT 0,
			total_tokens      INTEGER NOT NULL DEFAULT 0,
			duration_ms       INTEGER NOT NULL DEFAULT 0,
			started_at        INTEGER NOT NULL,
			finished_at       INTEGER,
			PRIMARY KEY (session_id, chat_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_mc_session_round ON memory_chats(session_id, round)`,
		`CREATE INDEX IF NOT EXISTS idx_mc_session_started ON memory_chats(session_id, started_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_mc_started_at ON memory_chats(started_at)`,
		`CREATE INDEX IF NOT EXISTS idx_mc_status ON memory_chats(status)`,
		`CREATE INDEX IF NOT EXISTS idx_mc_root ON memory_chats(session_id, root_chat_id)`,
		`CREATE TABLE IF NOT EXISTS shared_resources (
			path         TEXT NOT NULL PRIMARY KEY,
			content      BLOB NOT NULL,
			content_type TEXT NOT NULL DEFAULT '',
			size         INTEGER NOT NULL,
			content_hash TEXT NOT NULL DEFAULT '',
			updated_at   INTEGER NOT NULL,
			status       TEXT NOT NULL DEFAULT 'active'
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sr_updated_at ON shared_resources(updated_at)`,
		`CREATE TABLE IF NOT EXISTS users (
			id            TEXT NOT NULL PRIMARY KEY,
			username      TEXT NOT NULL,
			password      TEXT NOT NULL,
			created_at    INTEGER NOT NULL,
			updated_at    INTEGER NOT NULL,
			last_login_at INTEGER
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_users_username ON users(username)`,
		`CREATE TABLE IF NOT EXISTS models (
			id                    INTEGER PRIMARY KEY AUTOINCREMENT,
			name                  TEXT NOT NULL,
			base_url              TEXT NOT NULL,
			api_key               TEXT NOT NULL,
			model                 TEXT NOT NULL,
			max_completion_tokens INTEGER NOT NULL DEFAULT 0,
			max_context_tokens    INTEGER NOT NULL DEFAULT 0,
			temperature           REAL NOT NULL DEFAULT 0.7,
			top_p                 REAL NOT NULL DEFAULT 1.0,
			frequency_penalty     REAL NOT NULL DEFAULT 0,
			presence_penalty      REAL NOT NULL DEFAULT 0,
			seed                  INTEGER NOT NULL DEFAULT 0,
			stop                  TEXT NOT NULL DEFAULT '[]',
			thinking              INTEGER NOT NULL DEFAULT 0,
			default_flags         INTEGER NOT NULL DEFAULT 0,
			enabled               INTEGER NOT NULL DEFAULT 1,
			created_at            INTEGER NOT NULL,
			updated_at            INTEGER NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_models_name ON models(name)`,
		`CREATE TABLE IF NOT EXISTS settings (
			scope      TEXT    NOT NULL DEFAULT 'global',
			scope_id   TEXT    NOT NULL DEFAULT '',
			name       TEXT    NOT NULL,
			value      TEXT    NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (scope, scope_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS api_keys (
			id          TEXT NOT NULL PRIMARY KEY,
			name        TEXT NOT NULL,
			tenant_id      TEXT NOT NULL DEFAULT '',
			permissions TEXT NOT NULL DEFAULT '[]',
			expires_at  INTEGER NOT NULL,
			created_at  INTEGER NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_api_keys_name ON api_keys(name)`,
		`CREATE TABLE IF NOT EXISTS cluster_messages (
			id              INTEGER PRIMARY KEY AUTOINCREMENT,
			message_type    TEXT    NOT NULL,
			payload         TEXT    NOT NULL,
			target_instance TEXT    NOT NULL DEFAULT '',
			target_module   TEXT    NOT NULL DEFAULT '',
			priority        INTEGER NOT NULL DEFAULT 5,
			created_at      INTEGER NOT NULL,
			expires_at      INTEGER NOT NULL,
			source_instance TEXT    NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_cm_target_expires ON cluster_messages(target_instance, expires_at)`,
		`CREATE INDEX IF NOT EXISTS idx_cm_priority_created ON cluster_messages(priority, created_at)`,
		`CREATE TABLE IF NOT EXISTS cluster_message_consumers (
			message_id    INTEGER NOT NULL,
			instance_id   TEXT    NOT NULL,
			consumed_at   INTEGER NOT NULL,
			status        TEXT    NOT NULL,
			error_message TEXT    NOT NULL DEFAULT '',
			PRIMARY KEY (message_id, instance_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_cmc_instance_consumed ON cluster_message_consumers(instance_id, consumed_at)`,
	}
}

func mysqlDDL() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS cluster_members (
			reg_id       VARCHAR(32)  NOT NULL PRIMARY KEY,
			role         VARCHAR(16)  NOT NULL,
			host         VARCHAR(64)  NOT NULL,
			port         INT          NOT NULL,
			pid          INT          NOT NULL,
			heartbeat_at BIGINT       NOT NULL,
			created_at   BIGINT       NOT NULL
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS schedule_tasks (
			id            BIGINT       PRIMARY KEY AUTO_INCREMENT,
			task_id       VARCHAR(64)  NOT NULL,
			name          VARCHAR(255) NOT NULL,
			schedule_expr VARCHAR(64)  NOT NULL,
			status        VARCHAR(16)  NOT NULL,
			payload       LONGTEXT     NOT NULL,
			next_run_at   BIGINT,
			last_run_at   BIGINT,
			version       BIGINT       NOT NULL DEFAULT 0,
			created_at    BIGINT       NOT NULL,
			updated_at    BIGINT       NOT NULL,
			UNIQUE KEY uk_task_id (task_id),
			KEY idx_status_next_run (status, next_run_at),
			KEY idx_updated_at (updated_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS schedule_executions (
			id           BIGINT      PRIMARY KEY AUTO_INCREMENT,
			execution_id VARCHAR(64) NOT NULL,
			task_id      VARCHAR(64) NOT NULL,
			started_at   BIGINT      NOT NULL,
			finished_at  BIGINT,
			status       VARCHAR(16) NOT NULL,
			detail       LONGTEXT    NOT NULL,
			UNIQUE KEY uk_execution_id (execution_id),
			KEY idx_task_started (task_id, started_at DESC),
			KEY idx_started_at (started_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS memory_sessions (
			session_id VARCHAR(64)  NOT NULL PRIMARY KEY,
			tenant_id  VARCHAR(64)  NOT NULL DEFAULT '',
			user_id    VARCHAR(64)  NOT NULL DEFAULT '',
			title      VARCHAR(100) NOT NULL DEFAULT '',
			prompt     LONGTEXT     NOT NULL,
			round      INT          NOT NULL DEFAULT 0,
			created_at BIGINT       NOT NULL,
			updated_at BIGINT       NOT NULL,
			KEY idx_user_id (user_id),
			KEY idx_tenant_user (tenant_id, user_id),
			KEY idx_updated_at (updated_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS memory_chats (
			chat_id           VARCHAR(64)  NOT NULL,
			session_id        VARCHAR(64)  NOT NULL,
			round             INT          NOT NULL,
			parent_chat_id    VARCHAR(128) NOT NULL DEFAULT '',
			root_chat_id      VARCHAR(128) NOT NULL DEFAULT '',
			agent_name        VARCHAR(64)  NOT NULL DEFAULT '',
			caller            VARCHAR(64)  NOT NULL DEFAULT '',
			prompt            LONGTEXT     NOT NULL,
			instruction       LONGTEXT     NOT NULL,
			result            LONGTEXT     NOT NULL,
			steps             LONGTEXT     NOT NULL,
			status            VARCHAR(16)  NOT NULL,
			error             TEXT         NOT NULL,
			model             VARCHAR(64)  NOT NULL DEFAULT '',
			prompt_tokens     INT          NOT NULL DEFAULT 0,
			completion_tokens INT          NOT NULL DEFAULT 0,
			total_tokens      INT          NOT NULL DEFAULT 0,
			duration_ms       BIGINT       NOT NULL DEFAULT 0,
			started_at        BIGINT       NOT NULL,
			finished_at       BIGINT,
			PRIMARY KEY (session_id, chat_id),
			KEY idx_session_round (session_id, round),
			KEY idx_session_started (session_id, started_at DESC),
			KEY idx_started_at (started_at),
			KEY idx_status (status),
			KEY idx_mc_root (session_id, root_chat_id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS shared_resources (
			path         VARCHAR(512) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL PRIMARY KEY,
			content      LONGBLOB     NOT NULL,
			content_type VARCHAR(64)  NOT NULL DEFAULT '',
			size         BIGINT       NOT NULL,
			content_hash CHAR(40)     NOT NULL DEFAULT '',
			updated_at   BIGINT       NOT NULL,
			status       VARCHAR(16)  NOT NULL DEFAULT 'active',
			KEY idx_updated_at (updated_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS users (
			id            VARCHAR(32)  NOT NULL PRIMARY KEY,
			username      VARCHAR(64)  NOT NULL,
			password      VARCHAR(100) NOT NULL,
			created_at    BIGINT       NOT NULL,
			updated_at    BIGINT       NOT NULL,
			last_login_at BIGINT,
			UNIQUE KEY uk_users_username (username)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS models (
			id                    BIGINT PRIMARY KEY AUTO_INCREMENT,
			name                  VARCHAR(64)  NOT NULL,
			base_url              VARCHAR(255) NOT NULL,
			api_key               VARCHAR(512) NOT NULL,
			model                 VARCHAR(128) NOT NULL,
			max_completion_tokens INT     NOT NULL DEFAULT 0,
			max_context_tokens    INT     NOT NULL DEFAULT 0,
			temperature           DOUBLE  NOT NULL DEFAULT 0.7,
			top_p                 DOUBLE  NOT NULL DEFAULT 1.0,
			frequency_penalty     DOUBLE  NOT NULL DEFAULT 0,
			presence_penalty      DOUBLE  NOT NULL DEFAULT 0,
			seed                  INT     NOT NULL DEFAULT 0,
			stop                  TEXT    NOT NULL,
			thinking              TINYINT(1) NOT NULL DEFAULT 0,
			default_flags         INTEGER NOT NULL DEFAULT 0,
			enabled               TINYINT(1) NOT NULL DEFAULT 1,
			created_at            BIGINT NOT NULL,
			updated_at            BIGINT NOT NULL,
			UNIQUE KEY uk_models_name (name)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS settings (
			scope      VARCHAR(32)  NOT NULL DEFAULT 'global',
			scope_id   VARCHAR(128) NOT NULL DEFAULT '',
			name       VARCHAR(128) NOT NULL,
			value      TEXT         NOT NULL,
			updated_at BIGINT       NOT NULL,
			PRIMARY KEY (scope, scope_id, name)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS api_keys (
			id          VARCHAR(14)  NOT NULL PRIMARY KEY,
			name        VARCHAR(64)  NOT NULL,
			tenant_id      VARCHAR(64)  NOT NULL DEFAULT '',
			permissions TEXT         NOT NULL,
			expires_at  BIGINT       NOT NULL,
			created_at  BIGINT       NOT NULL,
			UNIQUE KEY uk_api_keys_name (name)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS cluster_messages (
			id              BIGINT       PRIMARY KEY AUTO_INCREMENT,
			message_type    VARCHAR(64)  NOT NULL,
			payload         LONGTEXT     NOT NULL,
			target_instance VARCHAR(32)  NOT NULL DEFAULT '',
			target_module   VARCHAR(64)  NOT NULL DEFAULT '',
			priority        INT          NOT NULL DEFAULT 5,
			created_at      BIGINT       NOT NULL,
			expires_at      BIGINT       NOT NULL,
			source_instance VARCHAR(32)  NOT NULL DEFAULT '',
			KEY idx_cm_target_expires (target_instance, expires_at),
			KEY idx_cm_priority_created (priority, created_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS cluster_message_consumers (
			message_id    BIGINT       NOT NULL,
			instance_id   VARCHAR(32)  NOT NULL,
			consumed_at   BIGINT       NOT NULL,
			status        VARCHAR(16)  NOT NULL,
			error_message TEXT         NOT NULL,
			PRIMARY KEY (message_id, instance_id),
			KEY idx_cmc_instance_consumed (instance_id, consumed_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	}
}

func postgresDDL() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS cluster_members (
			reg_id       VARCHAR(32)  NOT NULL PRIMARY KEY,
			role         VARCHAR(16)  NOT NULL,
			host         VARCHAR(64)  NOT NULL,
			port         INTEGER      NOT NULL,
			pid          INTEGER      NOT NULL,
			heartbeat_at BIGINT       NOT NULL,
			created_at   BIGINT       NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS schedule_tasks (
			id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			task_id       VARCHAR(64)  NOT NULL,
			name          VARCHAR(255) NOT NULL,
			schedule_expr VARCHAR(64)  NOT NULL,
			status        VARCHAR(16)  NOT NULL,
			payload       TEXT         NOT NULL,
			next_run_at   BIGINT,
			last_run_at   BIGINT,
			version       BIGINT       NOT NULL DEFAULT 0,
			created_at    BIGINT       NOT NULL,
			updated_at    BIGINT       NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_task_id ON schedule_tasks(task_id)`,
		`CREATE INDEX IF NOT EXISTS idx_status_next_run ON schedule_tasks(status, next_run_at)`,
		`CREATE INDEX IF NOT EXISTS idx_st_updated_at ON schedule_tasks(updated_at)`,
		`CREATE TABLE IF NOT EXISTS schedule_executions (
			id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			execution_id VARCHAR(64) NOT NULL,
			task_id      VARCHAR(64) NOT NULL,
			started_at   BIGINT      NOT NULL,
			finished_at  BIGINT,
			status       VARCHAR(16) NOT NULL,
			detail       TEXT        NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_execution_id ON schedule_executions(execution_id)`,
		`CREATE INDEX IF NOT EXISTS idx_task_started ON schedule_executions(task_id, started_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_se_started_at ON schedule_executions(started_at)`,
		`CREATE TABLE IF NOT EXISTS memory_sessions (
			session_id VARCHAR(64)  NOT NULL PRIMARY KEY,
			tenant_id  VARCHAR(64)  NOT NULL DEFAULT '',
			user_id    VARCHAR(64)  NOT NULL DEFAULT '',
			title      VARCHAR(100) NOT NULL DEFAULT '',
			prompt     TEXT         NOT NULL DEFAULT '',
			round      INTEGER      NOT NULL DEFAULT 0,
			created_at BIGINT       NOT NULL,
			updated_at BIGINT       NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ms_user_id ON memory_sessions(user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_ms_tenant_user ON memory_sessions(tenant_id, user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_ms_updated_at ON memory_sessions(updated_at)`,
		`CREATE TABLE IF NOT EXISTS memory_chats (
			chat_id           VARCHAR(64)  NOT NULL,
			session_id        VARCHAR(64)  NOT NULL,
			round             INTEGER      NOT NULL,
			parent_chat_id    VARCHAR(128) NOT NULL DEFAULT '',
			root_chat_id      VARCHAR(128) NOT NULL DEFAULT '',
			agent_name        VARCHAR(64)  NOT NULL DEFAULT '',
			caller            VARCHAR(64)  NOT NULL DEFAULT '',
			prompt            TEXT         NOT NULL DEFAULT '',
			instruction       TEXT         NOT NULL,
			result            TEXT         NOT NULL DEFAULT '',
			steps             TEXT         NOT NULL DEFAULT '',
			status            VARCHAR(16)  NOT NULL,
			error             TEXT         NOT NULL DEFAULT '',
			model             VARCHAR(64)  NOT NULL DEFAULT '',
			prompt_tokens     INTEGER      NOT NULL DEFAULT 0,
			completion_tokens INTEGER      NOT NULL DEFAULT 0,
			total_tokens      INTEGER      NOT NULL DEFAULT 0,
			duration_ms       BIGINT       NOT NULL DEFAULT 0,
			started_at        BIGINT       NOT NULL,
			finished_at       BIGINT,
			PRIMARY KEY (session_id, chat_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_mc_session_round ON memory_chats(session_id, round)`,
		`CREATE INDEX IF NOT EXISTS idx_mc_session_started ON memory_chats(session_id, started_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_mc_started_at ON memory_chats(started_at)`,
		`CREATE INDEX IF NOT EXISTS idx_mc_status ON memory_chats(status)`,
		`CREATE INDEX IF NOT EXISTS idx_mc_root ON memory_chats(session_id, root_chat_id)`,
		`CREATE TABLE IF NOT EXISTS shared_resources (
			path         VARCHAR(512) NOT NULL PRIMARY KEY,
			content      BYTEA        NOT NULL,
			content_type VARCHAR(64)  NOT NULL DEFAULT '',
			size         BIGINT       NOT NULL,
			content_hash CHAR(40)     NOT NULL DEFAULT '',
			updated_at   BIGINT       NOT NULL,
			status       VARCHAR(16)  NOT NULL DEFAULT 'active'
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sr_updated_at ON shared_resources(updated_at)`,
		`CREATE TABLE IF NOT EXISTS users (
			id            VARCHAR(32)  NOT NULL PRIMARY KEY,
			username      VARCHAR(64)  NOT NULL,
			password      VARCHAR(100) NOT NULL,
			created_at    BIGINT       NOT NULL,
			updated_at    BIGINT       NOT NULL,
			last_login_at BIGINT
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_users_username ON users(username)`,
		`CREATE TABLE IF NOT EXISTS models (
			id                    BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			name                  VARCHAR(64)  NOT NULL,
			base_url              VARCHAR(255) NOT NULL,
			api_key               VARCHAR(512) NOT NULL,
			model                 VARCHAR(128) NOT NULL,
			max_completion_tokens INTEGER NOT NULL DEFAULT 0,
			max_context_tokens    INTEGER NOT NULL DEFAULT 0,
			temperature           DOUBLE PRECISION NOT NULL DEFAULT 0.7,
			top_p                 DOUBLE PRECISION NOT NULL DEFAULT 1.0,
			frequency_penalty     DOUBLE PRECISION NOT NULL DEFAULT 0,
			presence_penalty      DOUBLE PRECISION NOT NULL DEFAULT 0,
			seed                  INTEGER NOT NULL DEFAULT 0,
			stop                  TEXT NOT NULL DEFAULT '[]',
			thinking              BOOLEAN NOT NULL DEFAULT FALSE,
			default_flags         INTEGER NOT NULL DEFAULT 0,
			enabled               BOOLEAN NOT NULL DEFAULT TRUE,
			created_at            BIGINT NOT NULL,
			updated_at            BIGINT NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_models_name ON models(name)`,
		`CREATE TABLE IF NOT EXISTS settings (
			scope      VARCHAR(32)  NOT NULL DEFAULT 'global',
			scope_id   VARCHAR(128) NOT NULL DEFAULT '',
			name       VARCHAR(128) NOT NULL,
			value      TEXT         NOT NULL DEFAULT '',
			updated_at BIGINT       NOT NULL,
			PRIMARY KEY (scope, scope_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS api_keys (
			id          VARCHAR(14)  NOT NULL PRIMARY KEY,
			name        VARCHAR(64)  NOT NULL,
			tenant_id      VARCHAR(64)  NOT NULL DEFAULT '',
			permissions TEXT         NOT NULL DEFAULT '[]',
			expires_at  BIGINT       NOT NULL,
			created_at  BIGINT       NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_api_keys_name ON api_keys(name)`,
		`CREATE TABLE IF NOT EXISTS cluster_messages (
			id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			message_type    VARCHAR(64)  NOT NULL,
			payload         TEXT         NOT NULL,
			target_instance VARCHAR(32)  NOT NULL DEFAULT '',
			target_module   VARCHAR(64)  NOT NULL DEFAULT '',
			priority        INTEGER      NOT NULL DEFAULT 5,
			created_at      BIGINT       NOT NULL,
			expires_at      BIGINT       NOT NULL,
			source_instance VARCHAR(32)  NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_cm_target_expires ON cluster_messages(target_instance, expires_at)`,
		`CREATE INDEX IF NOT EXISTS idx_cm_priority_created ON cluster_messages(priority, created_at)`,
		`CREATE TABLE IF NOT EXISTS cluster_message_consumers (
			message_id    BIGINT       NOT NULL,
			instance_id   VARCHAR(32)  NOT NULL,
			consumed_at   BIGINT       NOT NULL,
			status        VARCHAR(16)  NOT NULL,
			error_message TEXT         NOT NULL DEFAULT '',
			PRIMARY KEY (message_id, instance_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_cmc_instance_consumed ON cluster_message_consumers(instance_id, consumed_at)`,
	}
}

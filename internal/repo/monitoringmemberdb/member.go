package monitoringmemberdb

import (
	"context"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/zfd81/groot/internal/db"
	"github.com/zfd81/groot/internal/monitoring"
)

type memberLister struct {
	db *sqlx.DB
}

type memberRow struct {
	RegID       string `db:"reg_id"`
	Role        string `db:"role"`
	Host        string `db:"host"`
	Port        int    `db:"port"`
	Pid         int    `db:"pid"`
	HeartbeatAt int64  `db:"heartbeat_at"`
	CreatedAt   int64  `db:"created_at"`
}

// New constructs a read-only view over the existing cluster members.
func New(sqlxDB *sqlx.DB, _ db.Dialect) monitoring.MemberLister {
	return &memberLister{db: sqlxDB}
}

func (l *memberLister) ListAll(ctx context.Context) ([]*monitoring.Member, error) {
	var rows []memberRow
	if err := l.db.SelectContext(ctx, &rows,
		`SELECT reg_id, role, host, port, pid, heartbeat_at, created_at FROM cluster_members`); err != nil {
		return nil, err
	}
	members := make([]*monitoring.Member, len(rows))
	for i, row := range rows {
		members[i] = &monitoring.Member{
			RegID:       row.RegID,
			Role:        row.Role,
			Host:        row.Host,
			Port:        row.Port,
			Pid:         row.Pid,
			HeartbeatAt: time.UnixMilli(row.HeartbeatAt),
			CreatedAt:   time.UnixMilli(row.CreatedAt),
		}
	}
	return members, nil
}

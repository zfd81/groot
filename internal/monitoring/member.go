package monitoring

import (
	"context"
	"time"
)

// Member is the read-only monitoring view of a registered cluster member.
type Member struct {
	RegID       string
	Role        string
	Host        string
	Port        int
	Pid         int
	HeartbeatAt time.Time
	CreatedAt   time.Time
}

// MemberLister reads cluster members without exposing lifecycle mutations.
type MemberLister interface {
	ListAll(ctx context.Context) ([]*Member, error)
}

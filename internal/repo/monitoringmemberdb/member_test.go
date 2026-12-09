package monitoringmemberdb

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/zfd81/groot/internal/db"
	"github.com/zfd81/groot/internal/monitoring"
	"github.com/zfd81/groot/internal/repo"
	"github.com/zfd81/groot/internal/repo/memberdb"
)

func TestMemberListerListAll(t *testing.T) {
	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { sqlxDB.Close() })

	ctx := context.Background()
	writer := memberdb.New(sqlxDB, dialect)
	createdAt := time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)
	for _, member := range []*repo.Member{
		{
			RegID: "20261208093000001", Role: "leader",
			Host: "192.0.2.10", Port: 8080, Pid: 12034,
			HeartbeatAt: createdAt.Add(3 * time.Minute), CreatedAt: createdAt,
		},
		{
			RegID: "20261208093000002", Role: "follower",
			Host: "192.0.2.10", Port: 8081, Pid: 12088,
			HeartbeatAt: createdAt.Add(2 * time.Minute), CreatedAt: createdAt.Add(time.Minute),
		},
	} {
		if err := writer.Register(ctx, member); err != nil {
			t.Fatalf("Register(%s): %v", member.RegID, err)
		}
	}
	before, err := writer.ListAll(ctx)
	if err != nil {
		t.Fatalf("read original members: %v", err)
	}

	lister := New(sqlxDB, dialect)
	var readOnly monitoring.MemberLister = lister
	got, err := readOnly.ListAll(ctx)
	if err != nil {
		t.Fatalf("ListAll: %v", err)
	}
	want := []*monitoring.Member{
		{
			RegID: "20261208093000001", Role: "leader",
			Host: "192.0.2.10", Port: 8080, Pid: 12034,
			HeartbeatAt: createdAt.Add(3 * time.Minute), CreatedAt: createdAt,
		},
		{
			RegID: "20261208093000002", Role: "follower",
			Host: "192.0.2.10", Port: 8081, Pid: 12088,
			HeartbeatAt: createdAt.Add(2 * time.Minute), CreatedAt: createdAt.Add(time.Minute),
		},
	}

	if len(got) != len(want) {
		t.Fatalf("ListAll returned %d members, want %d", len(got), len(want))
	}
	for i := range want {
		if !got[i].HeartbeatAt.Equal(want[i].HeartbeatAt) || !got[i].CreatedAt.Equal(want[i].CreatedAt) {
			t.Errorf("member %d timestamps = heartbeat %s, created %s; want heartbeat %s, created %s",
				i, got[i].HeartbeatAt, got[i].CreatedAt, want[i].HeartbeatAt, want[i].CreatedAt)
		}
		got[i].HeartbeatAt = want[i].HeartbeatAt
		got[i].CreatedAt = want[i].CreatedAt
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ListAll() = %#v, want %#v", got, want)
		for i := range got {
			t.Errorf("member %d: got %+v, want %+v", i, *got[i], *want[i])
		}
	}
	after, err := writer.ListAll(ctx)
	if err != nil {
		t.Fatalf("read original members after ListAll: %v", err)
	}
	if !reflect.DeepEqual(after, before) {
		t.Errorf("original cluster members changed by ListAll: before %#v, after %#v", before, after)
	}
}

func TestMemberListerEmptyAndReadErrors(t *testing.T) {
	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { sqlxDB.Close() })
	lister := New(sqlxDB, dialect)

	got, err := lister.ListAll(context.Background())
	if err != nil {
		t.Fatalf("ListAll empty members: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Errorf("ListAll empty members = %#v, want non-nil empty slice", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err = lister.ListAll(ctx)
	if err == nil {
		t.Fatal("ListAll with canceled context returned no error")
	}
	if got != nil {
		t.Errorf("ListAll error result = %#v, want nil", got)
	}

	if err := sqlxDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	got, err = lister.ListAll(context.Background())
	if err == nil {
		t.Fatal("ListAll with closed database returned no error")
	}
	if got != nil {
		t.Errorf("ListAll closed database result = %#v, want nil", got)
	}
}

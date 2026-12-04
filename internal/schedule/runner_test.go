package schedule_test

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/zfd81/groot/internal/agent"
	"github.com/zfd81/groot/internal/db"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/memory"
	"github.com/zfd81/groot/internal/repo/memorydb"
	"github.com/zfd81/groot/internal/repo/scheduledb"
	"github.com/zfd81/groot/internal/schedule"
)

var chatIDPattern = regexp.MustCompile(`^\d{17}_[0-9a-z]{4}$`)

// recordingExecutor 记录每次调用收到的会话、任务与调用时刻，并把任务标记为完成。
type recordingExecutor struct {
	sessions []string
	tasks    []*agent.Task
	calledAt []time.Time
}

func (e *recordingExecutor) Execute(_ context.Context, sessionID string, task *agent.Task, _ agent.EventWriter) {
	e.sessions = append(e.sessions, sessionID)
	e.tasks = append(e.tasks, task)
	e.calledAt = append(e.calledAt, time.Now())
	task.Status = agent.StatusCompleted
}

// newRunnerFixture 用同一个 SQLite 库建会话库、调度库与 Runner。
func newRunnerFixture(t *testing.T) (*schedule.Runner, *schedule.Storage, *recordingExecutor) {
	t.Helper()
	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { sqlxDB.Close() })

	mem := memory.NewManager(logger.NewNop(), memorydb.New(sqlxDB, dialect))
	storage := schedule.NewStorage(scheduledb.New(sqlxDB, dialect), logger.NewNop())
	exec := &recordingExecutor{}
	return schedule.NewRunnerWithExecutor(exec, mem, storage, logger.NewNop()), storage, exec
}

func TestRunner_ChatIDPerExecution(t *testing.T) {
	runner, storage, exec := newRunnerFixture(t)
	scheduled, manual := sampleTask("t-run"), sampleTask("t-now")
	for _, task := range []*schedule.Task{scheduled, manual} {
		if err := storage.SaveTask(task); err != nil {
			t.Fatalf("SaveTask: %v", err)
		}
	}

	runner.Run("t-run")()
	if err := runner.RunImmediate(manual); err != nil {
		t.Fatalf("RunImmediate: %v", err)
	}

	if len(exec.tasks) != 2 {
		t.Fatalf("executor called %d times, want 2", len(exec.tasks))
	}
	if exec.tasks[0].ID == exec.tasks[1].ID {
		t.Errorf("both executions share chat_id %q", exec.tasks[0].ID)
	}
	for i, taskID := range []string{"t-run", "t-now"} {
		got := exec.tasks[i]
		if !chatIDPattern.MatchString(got.ID) {
			t.Errorf("%s chat_id = %q, want %s", taskID, got.ID, chatIDPattern)
		}
		records, err := storage.LoadExecutions(taskID)
		if err != nil || len(records) != 1 {
			t.Fatalf("LoadExecutions(%s) = %d records, %v; want 1", taskID, len(records), err)
		}
		rec := records[0]
		if rec.ChatID != got.ID {
			t.Errorf("%s execution record chat_id = %q, want %q", taskID, rec.ChatID, got.ID)
		}
		if rec.SessionID != exec.sessions[i] {
			t.Errorf("%s execution record session_id = %q, want %q", taskID, rec.SessionID, exec.sessions[i])
		}
		if got.StartTime.IsZero() || got.StartTime.UnixMilli() != rec.StartedAt.UnixMilli() {
			t.Errorf("%s task StartTime = %v, want execution record started_at %v", taskID, got.StartTime, rec.StartedAt)
		}
	}
}

// TestRunner_ExecutionRecordHasFinishedAt 定时触发与立即执行两条路径保存的调度执行记录
// 都带结束时间：不早于执行器被调用的时刻，不晚于 Runner 返回的时刻。
func TestRunner_ExecutionRecordHasFinishedAt(t *testing.T) {
	runner, storage, exec := newRunnerFixture(t)
	scheduled, manual := sampleTask("t-fin-run"), sampleTask("t-fin-now")
	for _, task := range []*schedule.Task{scheduled, manual} {
		if err := storage.SaveTask(task); err != nil {
			t.Fatalf("SaveTask: %v", err)
		}
	}

	runner.Run("t-fin-run")()
	if err := runner.RunImmediate(manual); err != nil {
		t.Fatalf("RunImmediate: %v", err)
	}
	returnedAt := time.Now()

	if len(exec.calledAt) != 2 {
		t.Fatalf("executor called %d times, want 2", len(exec.calledAt))
	}
	for i, taskID := range []string{"t-fin-run", "t-fin-now"} {
		records, err := storage.LoadExecutions(taskID)
		if err != nil || len(records) != 1 {
			t.Fatalf("LoadExecutions(%s) = %d records, %v; want 1", taskID, len(records), err)
		}
		rec := records[0]
		if rec.FinishedAt == nil {
			t.Errorf("%s execution record finished_at = nil, want the time the execution ended", taskID)
			continue
		}
		if rec.FinishedAt.Before(exec.calledAt[i]) || rec.FinishedAt.After(returnedAt) {
			t.Errorf("%s finished_at = %v, want between executor call %v and runner return %v",
				taskID, rec.FinishedAt, exec.calledAt[i], returnedAt)
		}
		if rec.FinishedAt.Before(rec.StartedAt) {
			t.Errorf("%s finished_at %v is before started_at %v", taskID, rec.FinishedAt, rec.StartedAt)
		}
	}
}

func TestRunner_NotifyRoundHasOwnChatID(t *testing.T) {
	runner, storage, exec := newRunnerFixture(t)
	task := sampleTask("t-notify")
	task.Notification = schedule.NotificationConfig{OnSuccess: "发一封邮件"}
	if err := storage.SaveTask(task); err != nil {
		t.Fatalf("SaveTask: %v", err)
	}

	runner.Run("t-notify")()

	if len(exec.tasks) != 2 {
		t.Fatalf("executor called %d times, want 2 (task round, notify round)", len(exec.tasks))
	}
	taskRound, notifyRound := exec.tasks[0], exec.tasks[1]
	if notifyRound.Caller != "schedule_notify" {
		t.Fatalf("second call caller = %q, want schedule_notify", notifyRound.Caller)
	}
	if exec.sessions[0] != exec.sessions[1] {
		t.Errorf("notify round ran in session %q, want %q", exec.sessions[1], exec.sessions[0])
	}
	if !chatIDPattern.MatchString(notifyRound.ID) || notifyRound.ID == taskRound.ID {
		t.Errorf("notify chat_id = %q (task round %q), want a distinct id matching %s", notifyRound.ID, taskRound.ID, chatIDPattern)
	}
}

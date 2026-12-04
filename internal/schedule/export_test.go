package schedule

import (
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/memory"
)

// NewRunnerWithExecutor 供外部测试包注入执行器替身。
func NewRunnerWithExecutor(exec taskExecutor, mem *memory.Manager, storage *Storage, log *logger.Logger) *Runner {
	return &Runner{
		executor:  exec,
		memoryMgr: mem,
		storage:   storage,
		log:       log,
	}
}

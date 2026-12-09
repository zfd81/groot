//go:build !darwin

package monitoring

import (
	"context"

	"github.com/shirou/gopsutil/v4/process"
)

func newProcessReader(ctx context.Context, pid int32) (processReader, error) {
	return process.NewProcessWithContext(ctx, pid)
}

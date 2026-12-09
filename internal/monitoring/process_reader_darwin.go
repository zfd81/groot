package monitoring

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/shirou/gopsutil/v4/process"
)

func newProcessReader(ctx context.Context, pid int32) (processReader, error) {
	if _, err := process.NewProcessWithContext(ctx, pid); err != nil {
		return nil, err
	}
	return darwinProcessReader{pid: pid}, nil
}

// gopsutil v4.26.11 discards proc_pidinfo's return value on Darwin. This
// reader checks the same OS call so failure cannot become a zero RSS sample.
type darwinProcessReader struct {
	pid int32
}

const darwinProcPIDTaskInfo = 4

// Layout matches proc_taskinfo in gopsutil's generated Darwin arm64/amd64
// files and the selected macOS SDK: six uint64 fields followed by 12 int32s.
type darwinProcTaskInfo struct {
	virtualSize      uint64
	residentSize     uint64
	totalUser        uint64
	totalSystem      uint64
	threadsUser      uint64
	threadsSystem    uint64
	policy           int32
	faults           int32
	pageins          int32
	cowFaults        int32
	messagesSent     int32
	messagesReceived int32
	syscallsMach     int32
	syscallsUnix     int32
	csw              int32
	threadNum        int32
	numRunning       int32
	priority         int32
}

var darwinProcPidInfo = checkedProcPidInfo

func checkedProcPidInfo(pid, flavor int32, arg uint64, buffer unsafe.Pointer, size int32) (int32, error) {
	// errno is thread-local. Keep resolving __error, calling proc_pidinfo, and
	// reading errno on one OS thread; resolving the symbol first avoids clobber.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	functions, err := darwinLibcProcPidInfo()
	if err != nil {
		return -1, err
	}
	result := functions.procPidInfo(pid, flavor, arg, buffer, size)
	if result <= 0 {
		errno := syscall.Errno(*functions.errnoLocation())
		if errno == 0 {
			return result, fmt.Errorf("proc_pidinfo returned %d without errno", result)
		}
		return result, errno
	}
	return result, nil
}

type darwinLibcProcPidInfoFunctions struct {
	errnoLocation func() *int32
	procPidInfo   func(int32, int32, uint64, unsafe.Pointer, int32) int32
}

var darwinLibcProcPidInfo = sync.OnceValues(resolveDarwinLibcProcPidInfo)

func resolveDarwinLibcProcPidInfo() (darwinLibcProcPidInfoFunctions, error) {
	handle, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return darwinLibcProcPidInfoFunctions{}, err
	}
	var functions darwinLibcProcPidInfoFunctions
	purego.RegisterLibFunc(&functions.errnoLocation, handle, "__error")
	purego.RegisterLibFunc(&functions.procPidInfo, handle, "proc_pidinfo")
	return functions, nil
}

func (r darwinProcessReader) MemoryInfoWithContext(ctx context.Context) (*process.MemoryInfoStat, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var info darwinProcTaskInfo
	size := int32(unsafe.Sizeof(info))
	result, err := darwinProcPidInfo(
		r.pid, darwinProcPIDTaskInfo, 0, unsafe.Pointer(&info), size,
	)
	if err != nil {
		return nil, fmt.Errorf("proc_pidinfo PID %d: %w", r.pid, err)
	}
	if result != size {
		return nil, fmt.Errorf("proc_pidinfo PID %d: got %d bytes, want %d", r.pid, result, size)
	}
	// A complete successful read may legitimately contain zero RSS.
	return &process.MemoryInfoStat{RSS: info.residentSize, VMS: info.virtualSize}, nil
}

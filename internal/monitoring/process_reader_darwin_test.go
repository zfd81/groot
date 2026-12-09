package monitoring

import (
	"context"
	"errors"
	"math"
	"os"
	"sync"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// A discard of proc_pidinfo's result must fail this test. Zero is accepted
// only after a complete successful read, never as a failure heuristic.
func TestDarwinProcessReaderChecksResultAndPreservesZero(t *testing.T) {
	original := darwinProcPidInfo
	t.Cleanup(func() { darwinProcPidInfo = original })
	reader := darwinProcessReader{pid: 12034}

	darwinProcPidInfo = func(pid, flavor int32, arg uint64, buffer unsafe.Pointer, size int32) (int32, error) {
		if pid != 12034 || flavor != darwinProcPIDTaskInfo || arg != 0 || size != 96 {
			t.Errorf("proc_pidinfo args = (%d, %d, %d, %d), want (12034, 4, 0, 96)", pid, flavor, arg, size)
		}
		return 0, unix.EPERM
	}
	memory, err := reader.MemoryInfoWithContext(context.Background())
	if !errors.Is(err, unix.EPERM) || memory != nil {
		t.Fatalf("failed read = (%+v, %v), want nil memory and EPERM", memory, err)
	}

	darwinProcPidInfo = func(pid, flavor int32, arg uint64, buffer unsafe.Pointer, size int32) (int32, error) {
		info := (*darwinProcTaskInfo)(buffer)
		info.virtualSize = 8192
		info.residentSize = 0
		return size, nil
	}
	memory, err = reader.MemoryInfoWithContext(context.Background())
	if err != nil || memory == nil || memory.RSS != 0 || memory.VMS != 8192 {
		t.Fatalf("complete zero-RSS read = (%+v, %v), want known zero RSS and VMS 8192", memory, err)
	}

	darwinProcPidInfo = func(pid, flavor int32, arg uint64, buffer unsafe.Pointer, size int32) (int32, error) {
		return size - 1, nil
	}
	memory, err = reader.MemoryInfoWithContext(context.Background())
	if err == nil || memory != nil {
		t.Fatalf("short read = (%+v, %v), want nil memory and size error", memory, err)
	}
}

// The checked reader must produce the same data as gopsutil for a live PID;
// this also exercises the real libc ABI and catches a wrong struct layout.
func TestDarwinProcessReaderMatchesGopsutilForCurrentProcess(t *testing.T) {
	worker, err := newProcessReader(context.Background(), int32(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	want, err := worker.MemoryInfoWithContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, err := (darwinProcessReader{pid: int32(os.Getpid())}).MemoryInfoWithContext(context.Background())
	if err != nil {
		t.Fatalf("checked process read error = %v", err)
	}
	if got.RSS == 0 || got.VMS == 0 {
		t.Fatalf("checked current-process memory = %+v, want nonzero RSS/VMS", got)
	}
	if got.RSS < want.RSS/2 || got.RSS > want.RSS*2 {
		t.Fatalf("checked RSS = %d, gopsutil RSS = %d; layouts disagree", got.RSS, want.RSS)
	}
}

func TestCheckedProcPidInfoResolvesLibcOnce(t *testing.T) {
	original := darwinLibcProcPidInfo
	t.Cleanup(func() { darwinLibcProcPidInfo = original })
	resolutions := 0
	darwinLibcProcPidInfo = sync.OnceValues(func() (darwinLibcProcPidInfoFunctions, error) {
		resolutions++
		return darwinLibcProcPidInfoFunctions{
			errnoLocation: func() *int32 { return new(int32) },
			procPidInfo: func(_, _ int32, _ uint64, _ unsafe.Pointer, size int32) int32 {
				return size
			},
		}, nil
	})
	for i := 0; i < 2; i++ {
		result, err := checkedProcPidInfo(1, darwinProcPIDTaskInfo, 0, nil, 96)
		if result != 96 || err != nil {
			t.Fatalf("checked read %d = (%d, %v), want (96, nil)", i, result, err)
		}
	}
	if resolutions != 1 {
		t.Fatalf("libc resolutions = %d, want 1", resolutions)
	}
}

func TestDarwinProcessReaderHonorsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	memory, err := (darwinProcessReader{pid: 1}).MemoryInfoWithContext(ctx)
	if !errors.Is(err, context.Canceled) || memory != nil {
		t.Fatalf("canceled read = (%+v, %v), want nil and context.Canceled", memory, err)
	}
}

// When gopsutil's existence check cannot prevent the read, SampleProcess must
// still reject proc_pidinfo failure instead of accepting its zeroed output.
func TestGopsutilSamplerRejectsFailedDarwinReadAsUnknown(t *testing.T) {
	original := darwinProcPidInfo
	t.Cleanup(func() { darwinProcPidInfo = original })
	darwinProcPidInfo = func(pid, flavor int32, arg uint64, buffer unsafe.Pointer, size int32) (int32, error) {
		return -1, unix.ESRCH
	}
	sampler := &gopsutilSampler{newProcess: func(ctx context.Context, pid int32) (processReader, error) {
		return darwinProcessReader{pid: pid}, nil
	}}
	got, err := sampler.SampleProcess(context.Background(), math.MaxInt32-1)
	if !errors.Is(err, unix.ESRCH) {
		t.Fatalf("SampleProcess() error = %v, want ESRCH", err)
	}
	if got.RSSBytes != nil {
		t.Fatalf("failed read RSS = %d, want nil", *got.RSSBytes)
	}
}

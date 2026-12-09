//go:build darwin

package monitoring

import (
	"context"
	"testing"
	"unsafe"

	"github.com/ebitengine/purego"
)

type referenceVMStatistics struct {
	free     uint32
	active   uint32
	inactive uint32
	wired    uint32
	_        [44]byte
}

func TestDarwinMemoryMatchesDirectMachCounters(t *testing.T) {
	if testing.Short() {
		t.Skip("real Darwin memory validation")
	}
	handle, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		t.Fatal(err)
	}
	var hostSelf func() uint32
	var hostStatistics func(uint32, int32, unsafe.Pointer, *uint32) int32
	purego.RegisterLibFunc(&hostSelf, handle, "mach_host_self")
	purego.RegisterLibFunc(&hostStatistics, handle, "host_statistics")
	pageAddress, err := purego.Dlsym(handle, "vm_kernel_page_size")
	if err != nil {
		t.Fatal(err)
	}
	pageSize := **(**uint64)(unsafe.Pointer(&pageAddress))
	read := func() referenceVMStatistics {
		var stat referenceVMStatistics
		count := uint32(15)
		if status := hostStatistics(hostSelf(), 2, unsafe.Pointer(&stat), &count); status != 0 || count != 15 {
			t.Fatalf("host_statistics status=%d count=%d", status, count)
		}
		return stat
	}
	before := read()
	sampler := NewGopsutilSampler().(*gopsutilSampler)
	memory, err := sampler.virtualMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	after := read()
	if memory.Total != parseUintCommand(t, "sysctl", "-n", "hw.memsize") {
		t.Fatalf("total=%d, sysctl=%d", memory.Total, parseUintCommand(t, "sysctl", "-n", "hw.memsize"))
	}
	checks := []struct {
		name                  string
		actual, before, after uint64
	}{
		{"free", memory.Free / pageSize, uint64(before.free), uint64(after.free)},
		{"active", memory.Active / pageSize, uint64(before.active), uint64(after.active)},
		{"inactive", memory.Inactive / pageSize, uint64(before.inactive), uint64(after.inactive)},
		{"wired", memory.Wired / pageSize, uint64(before.wired), uint64(after.wired)},
	}
	for _, check := range checks {
		if check.actual < minUint64(check.before, check.after) || check.actual > maxUint64(check.before, check.after) {
			t.Errorf("%s pages=%d, direct Mach bracket=%d/%d", check.name, check.actual, check.before, check.after)
		}
		t.Logf("%s pages: sampler=%d direct-Mach-before/after=%d/%d", check.name, check.actual, check.before, check.after)
	}
	if memory.Available != memory.Free+memory.Inactive || memory.Used != memory.Total-memory.Available {
		t.Fatalf("used formula differs from direct counters: %+v", memory)
	}
	t.Logf("direct Darwin memory: page-size=%d total=%d used=%d available=%d", pageSize, memory.Total, memory.Used, memory.Available)
}

package memory

import (
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestGenerateChildChatID_Format(t *testing.T) {
	parent := "chat_20260524103000523"
	got := GenerateChildChatID(parent, "db-agent")

	// 前缀必须是父 chatID + "_"
	if !strings.HasPrefix(got, parent+"_") {
		t.Fatalf("child chatID must start with parent+'_': got %q", got)
	}
	// 整体格式: chat_{14digits3}_{9digits}_{4lowerAlnum}_{agentName}
	re := regexp.MustCompile(`^chat_\d{17}_\d{9}_[a-z0-9]{4}_db-agent$`)
	if !re.MatchString(got) {
		t.Fatalf("child chatID format mismatch: %q", got)
	}
}

func TestGenerateChildChatID_MaxNameFitsColumn(t *testing.T) {
	parent := "20260101120000000" // GenerateChatID 的固定 17 位形态
	for _, name := range []string{
		strings.Repeat("a", MaxChildAgentNameLen),
		strings.Repeat("中", MaxChildAgentNameLen),
	} {
		id := GenerateChildChatID(parent, name)
		if got := utf8.RuneCountInString(id); got != 64 {
			t.Errorf("child chat id for %d-char name = %d chars, want 64: %q", MaxChildAgentNameLen, got, id)
		}
	}
}

func TestGenerateChildChatID_UniqueWithinMillisecond(t *testing.T) {
	parent := "chat_20260524103000523"
	seen := make(map[string]struct{}, 1000)
	deadline := time.Now().Add(50 * time.Millisecond)
	for time.Now().Before(deadline) {
		id := GenerateChildChatID(parent, "x")
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate child chatID generated: %s", id)
		}
		seen[id] = struct{}{}
	}
	if len(seen) < 100 {
		t.Fatalf("too few samples generated (%d), test environment too slow?", len(seen))
	}
}

func TestGenerateChildChatID_ConcurrentNoDuplicates(t *testing.T) {
	t.Parallel()
	// 提示运行时使用全部 CPU，最大化跨毫秒乱序触发竞态的概率。
	runtime.GOMAXPROCS(runtime.NumCPU())
	const goroutines = 64
	const perGoroutine = 500
	parent := "chat_20260524103000523"

	type result struct {
		ids []string
	}
	results := make(chan result, goroutines)

	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids := make([]string, perGoroutine)
			for i := 0; i < perGoroutine; i++ {
				ids[i] = GenerateChildChatID(parent, "x")
			}
			results <- result{ids: ids}
		}()
	}
	wg.Wait()
	close(results)

	seen := make(map[string]struct{}, goroutines*perGoroutine)
	for r := range results {
		for _, id := range r.ids {
			if _, dup := seen[id]; dup {
				t.Fatalf("duplicate child chatID under concurrency: %s", id)
			}
			seen[id] = struct{}{}
		}
	}
	if len(seen) != goroutines*perGoroutine {
		t.Fatalf("expected %d unique IDs, got %d", goroutines*perGoroutine, len(seen))
	}
}

// TestGenerateChildChatID_StressManyMs 极端压力测试：高并发覆盖跨毫秒边界。
// 历史 bug：goroutine 调度延迟导致「老毫秒」在锁内被当作「新毫秒」重置 counter，
// 生日悖论让 offset 重抽碰撞复现历史 ID。该测试用更高并发量提升竞态触发概率。
func TestGenerateChildChatID_StressManyMs(t *testing.T) {
	if testing.Short() {
		t.Skip("stress test")
	}
	const goroutines = 128
	const perGoroutine = 1000
	parent := "chat_20260524103000523"

	type result struct{ ids []string }
	results := make(chan result, goroutines)
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids := make([]string, perGoroutine)
			for i := 0; i < perGoroutine; i++ {
				ids[i] = GenerateChildChatID(parent, "x")
			}
			results <- result{ids: ids}
		}()
	}
	wg.Wait()
	close(results)

	seen := make(map[string]struct{}, goroutines*perGoroutine)
	for r := range results {
		for _, id := range r.ids {
			if _, dup := seen[id]; dup {
				t.Fatalf("duplicate child chatID under stress: %s", id)
			}
			seen[id] = struct{}{}
		}
	}
	if len(seen) != goroutines*perGoroutine {
		t.Fatalf("expected %d unique IDs, got %d", goroutines*perGoroutine, len(seen))
	}
}

func TestGenerateChildChatID_LongParentCompacts(t *testing.T) {
	longParent := strings.Repeat("task-check-daily-report-", 3) // > 17 字符
	name := strings.Repeat("a", MaxChildAgentNameLen)
	id := GenerateChildChatID(longParent, name)
	if got := utf8.RuneCountInString(id); got > 64 {
		t.Fatalf("child chat id must fit 64 chars, got %d: %q", got, id)
	}
	if !strings.HasPrefix(id, "p") {
		t.Fatalf("long parent should be replaced by a compact token: %q", id)
	}
	short := GenerateChildChatID("20260101120000000", "weather")
	if !strings.HasPrefix(short, "20260101120000000_") {
		t.Fatalf("short parent must keep the readable prefix: %q", short)
	}
}

func TestCompactChildPrefixUsesFullParentSHA(t *testing.T) {
	if got, want := CompactChildPrefix("plain-parent-id"), "pf5db79598554bdba"; got != want {
		t.Errorf("CompactChildPrefix = %q, want independently derived SHA-256/8-byte prefix %q", got, want)
	}
}

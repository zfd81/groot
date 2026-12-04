package memory

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var chatIDPattern = regexp.MustCompile(`^\d{17}_[0-9a-z]{4}$`)

const chatIDSuffixSpan = 36 * 36 * 36 * 36

func suffixValue(t *testing.T, id string) uint64 {
	t.Helper()
	v, err := strconv.ParseUint(id[18:], 36, 32)
	if err != nil {
		t.Fatalf("suffix of %q is not base36: %v", id, err)
	}
	return v
}

var fixedNow = time.Date(2026, 12, 4, 10, 30, 0, 523_000_000, time.Local)

func TestGenerateChatID_Format(t *testing.T) {
	id := GenerateChatID()
	if len(id) != 22 || !chatIDPattern.MatchString(id) {
		t.Fatalf("GenerateChatID() = %q, want 22 chars matching %s", id, chatIDPattern)
	}
}

func TestChatIDGenerator_TimePartIsLocalMillisecond(t *testing.T) {
	g := &chatIDGenerator{}
	if id := g.next(fixedNow); !strings.HasPrefix(id, "20261204103000523_") {
		t.Fatalf("id = %q, want prefix 20261204103000523_", id)
	}
}

func TestChatIDGenerator_SameMillisecondIncrements(t *testing.T) {
	g := &chatIDGenerator{}
	a, b, c := g.next(fixedNow), g.next(fixedNow), g.next(fixedNow)
	base := suffixValue(t, a)
	if suffixValue(t, b) != (base+1)%chatIDSuffixSpan || suffixValue(t, c) != (base+2)%chatIDSuffixSpan {
		t.Fatalf("suffixes %q %q %q are not consecutive", a[18:], b[18:], c[18:])
	}
}

func TestChatIDGenerator_SuffixWrapsAround(t *testing.T) {
	g := &chatIDGenerator{}
	g.next(fixedNow)
	g.offset, g.counter = chatIDSuffixSpan-1, 0
	if got := g.next(fixedNow)[18:]; got != "zzzz" {
		t.Fatalf("suffix = %q, want zzzz", got)
	}
	if got := g.next(fixedNow); got[18:] != "0000" || len(got) != 22 {
		t.Fatalf("id after wrap = %q, want 22 chars ending in 0000", got)
	}
}

func TestChatIDGenerator_ClockRollbackKeepsLastMillisecond(t *testing.T) {
	g := &chatIDGenerator{}
	first := g.next(fixedNow)
	second := g.next(fixedNow.Add(-5 * time.Second))
	if second[:17] != "20261204103000523" {
		t.Errorf("time part after rollback = %q, want 20261204103000523", second[:17])
	}
	if suffixValue(t, second) != (suffixValue(t, first)+1)%chatIDSuffixSpan {
		t.Errorf("suffix after rollback %q does not follow %q", second[18:], first[18:])
	}
}

func TestChatIDGenerator_MillisecondAdvanceUpdatesTimePart(t *testing.T) {
	g := &chatIDGenerator{}
	first := g.next(fixedNow)
	second := g.next(fixedNow.Add(time.Millisecond))
	if first[:17] != "20261204103000523" {
		t.Errorf("first time part = %q, want 20261204103000523", first[:17])
	}
	if second[:17] != "20261204103000524" {
		t.Errorf("time part after advancing one millisecond = %q, want 20261204103000524", second[:17])
	}
	for _, id := range []string{first, second} {
		if !chatIDPattern.MatchString(id) {
			t.Errorf("id %q does not match %s", id, chatIDPattern)
		}
	}
}

func TestGenerateChatID_ConcurrentNoDuplicates(t *testing.T) {
	const workers, perWorker = 64, 2000
	ids := make(chan string, workers*perWorker)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < perWorker; j++ {
				ids <- GenerateChatID()
			}
		}()
	}
	wg.Wait()
	close(ids)
	seen := make(map[string]struct{}, workers*perWorker)
	for id := range ids {
		if !chatIDPattern.MatchString(id) {
			t.Fatalf("id %q does not match %s", id, chatIDPattern)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate chat id: %s", id)
		}
		seen[id] = struct{}{}
	}
}

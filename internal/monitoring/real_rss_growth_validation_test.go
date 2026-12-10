//go:build darwin

package monitoring_test

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zfd81/groot/internal/monitoring"
)

func TestRealRSSTracksControlledProcessGrowth(t *testing.T) {
	if testing.Short() {
		t.Skip("real RSS growth validation")
	}
	helperSource := `package main
import (
 "bufio"
 "fmt"
 "os"
)
func main() {
 memory := make([][]byte, 0)
 allocate := func(mib int) {
  block := make([]byte, mib<<20)
  for i := range block { block[i] = byte(i) }
  memory = append(memory, block)
 }
 allocate(64)
 fmt.Println("ready")
 scanner := bufio.NewScanner(os.Stdin)
 for scanner.Scan() {
  if scanner.Text() == "grow" { allocate(128); fmt.Println("grown") }
 }
}
`
	dir := t.TempDir()
	sourcePath := filepath.Join(dir, "main.go")
	binaryPath := filepath.Join(dir, "rss-helper")
	if err := os.WriteFile(sourcePath, []byte(helperSource), 0o600); err != nil {
		t.Fatal(err)
	}
	buildCtx, cancelBuild := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelBuild()
	if output, err := exec.CommandContext(buildCtx, "go", "build", "-o", binaryPath, sourcePath).CombinedOutput(); err != nil {
		t.Fatalf("build helper: %v: %s", err, output)
	}
	helperCtx, cancelHelper := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelHelper()
	helper := exec.CommandContext(helperCtx, binaryPath)
	stdin, err := helper.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := helper.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	helper.Stderr = os.Stderr
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		_ = helper.Process.Kill()
		_, _ = helper.Process.Wait()
	}()
	scanner := bufio.NewScanner(stdout)
	if !scanner.Scan() || scanner.Text() != "ready" {
		t.Fatalf("helper did not become ready: %q %v", scanner.Text(), scanner.Err())
	}
	pid := helper.Process.Pid
	sampler := monitoring.NewGopsutilSampler()
	before, err := sampler.SampleProcess(helperCtx, pid)
	if err != nil {
		t.Fatal(err)
	}
	psBefore := commandRSS(t, strconv.Itoa(pid))
	if before.RSSBytes == nil || *before.RSSBytes != psBefore {
		t.Fatalf("initial RSS=%v ps=%d", before.RSSBytes, psBefore)
	}
	if _, err := fmt.Fprintln(stdin, "grow"); err != nil {
		t.Fatal(err)
	}
	if !scanner.Scan() || scanner.Text() != "grown" {
		t.Fatalf("helper did not grow: %q %v", scanner.Text(), scanner.Err())
	}
	after, err := sampler.SampleProcess(helperCtx, pid)
	if err != nil {
		t.Fatal(err)
	}
	psAfter := commandRSS(t, strconv.Itoa(pid))
	if after.RSSBytes == nil || *after.RSSBytes != psAfter {
		t.Fatalf("grown RSS=%v ps=%d", after.RSSBytes, psAfter)
	}
	growth := int64(*after.RSSBytes) - int64(*before.RSSBytes)
	const target = int64(128 << 20)
	if growth < target-8<<20 || growth > target+8<<20 {
		t.Fatalf("RSS growth=%d bytes, want %d +/- 8MiB (before=%d after=%d)", growth, target, *before.RSSBytes, *after.RSSBytes)
	}
	t.Logf("controlled RSS growth: before=%d after=%d growth=%d bytes target=%d; ps matched exactly", *before.RSSBytes, *after.RSSBytes, growth, target)
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	wait := make(chan error, 1)
	go func() { wait <- helper.Wait() }()
	select {
	case err := <-wait:
		if err != nil {
			t.Fatalf("helper normal exit: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("helper did not exit after stdin close")
	}
}

// commandRSS is the independent ps reference for this process's resident bytes.
func commandRSS(t *testing.T, pid string) uint64 {
	t.Helper()
	output, err := exec.Command("ps", "-p", pid, "-o", "rss=").Output()
	if err != nil {
		t.Fatal(err)
	}
	pages, err := strconv.ParseUint(strings.TrimSpace(string(output)), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return pages * 1024
}

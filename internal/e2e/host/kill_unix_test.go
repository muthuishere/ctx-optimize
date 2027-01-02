//go:build !windows

package host

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestExecKillsTheWholeProcessGroupOnTimeout(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	// the shell backgrounds a long sleep (a grandchild), records its pid, then waits
	res := Exec(context.Background(), Cmd{Argv: []string{"sh", "-c", "sleep 60 & echo $! > " + pidFile + "; wait"}, Dir: dir, Timeout: 700 * time.Millisecond,
		Env: map[string]string{"PATH": os.Getenv("PATH")}})
	if !res.TimedOut || res.ExitCode != 124 {
		t.Fatalf("timed out=%v exit=%d err=%v", res.TimedOut, res.ExitCode, res.Err)
	}
	b, _ := os.ReadFile(pidFile)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if pid <= 0 {
		t.Fatal("no grandchild pid recorded")
	}
	time.Sleep(200 * time.Millisecond)
	if err := syscall.Kill(pid, 0); err == nil {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Fatal("the grandchild survived: the process group was not killed")
	}
}

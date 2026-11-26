//go:build !windows

package verify

import (
	"os/exec"
	"syscall"
	"time"
)

// own puts the test run in its own process group and kills the whole group on
// timeout, so a child the tests started cannot outlive the verdict.
func own(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
}

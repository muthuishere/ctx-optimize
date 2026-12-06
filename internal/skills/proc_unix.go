//go:build !windows

package skills

import (
	"os/exec"
	"syscall"
	"time"
)

// ownProcessGroup puts a probe in its own process group and kills the whole group on timeout, so a
// background child the probe started (holding its stdout open) cannot stretch the time cap.
func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 500 * time.Millisecond
}

// killGroup kills what is left of the probe's process group (a background child holding its stdout).
func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

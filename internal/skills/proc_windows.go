//go:build windows

package skills

import (
	"os/exec"
	"time"
)

func ownProcessGroup(cmd *exec.Cmd) { cmd.WaitDelay = 500 * time.Millisecond }

func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

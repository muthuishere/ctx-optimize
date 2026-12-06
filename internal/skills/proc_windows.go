//go:build windows

package skills

import (
	"os/exec"
	"time"
)

func ownProcessGroup(cmd *exec.Cmd) { cmd.WaitDelay = 500 * time.Millisecond }

//go:build windows

package verify

import "os/exec"

func own(cmd *exec.Cmd) {}

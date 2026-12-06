//go:build !unix

package host

import "os/exec"

// No process groups here: the default Cancel kills the direct child only.
func setGroup(cmd *exec.Cmd) {}

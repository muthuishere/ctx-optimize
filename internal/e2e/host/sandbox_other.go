//go:build !darwin

package host

import (
	"context"
	"errors"
	"runtime"
	"time"
)

// SandboxSupport reports whether the network sandbox can run here.
func SandboxSupport() (bool, string) {
	return false, "no network sandbox on " + runtime.GOOS + " yet (an unshare -n / netns runner would need the model listener inside the namespace): proxy-respecting egress only"
}

// Wrap is unreachable when SandboxSupport is false.
func (s *Sandbox) Wrap(argv []string) []string { return argv }

// Violations is unsupported here.
func (s *Sandbox) Violations(context.Context, time.Time) ([]Violation, error) {
	return nil, errors.New("network sandbox unsupported on " + runtime.GOOS)
}

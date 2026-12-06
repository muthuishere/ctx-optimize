package host

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var versionRe = regexp.MustCompile(`\d+(\.\d+)+`)

// probe runs "<bin> <args...>" with a throwaway HOME and a short timeout and returns the output.
func probe(ctx context.Context, bin string, args ...string) (string, bool) {
	path, err := exec.LookPath(bin)
	if err != nil {
		return "", false
	}
	tmp, err := os.MkdirTemp("", "ctxe2e-probe-")
	if err != nil {
		return "", false
	}
	defer os.RemoveAll(tmp)
	r := Exec(ctx, Cmd{Argv: append([]string{path}, args...), Dir: tmp, Timeout: 20 * time.Second,
		Env: map[string]string{"PATH": os.Getenv("PATH"), "HOME": tmp, "TERM": "dumb", "NO_COLOR": "1"}})
	return string(r.Stdout) + string(r.Stderr), true
}

// detect fills the install/version part of a capability.
func detect(ctx context.Context, c *Capability, bin string) {
	c.Binary = bin
	path, err := exec.LookPath(bin)
	if err != nil {
		c.Status, c.Reason = Missing, bin+" is not on PATH"
		return
	}
	c.Installed, c.Binary = true, path
	if out, ok := probe(ctx, bin, "--version"); ok {
		for _, line := range strings.Split(out, "\n") {
			if m := versionRe.FindString(line); m != "" {
				c.Version = m
				break
			}
		}
	}
}

func writeIfAbsent(path, content string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

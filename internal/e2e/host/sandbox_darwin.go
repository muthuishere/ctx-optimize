package host

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const sandboxExec = "/usr/bin/sandbox-exec"

// SandboxSupport reports whether the network sandbox can run here.
func SandboxSupport() (bool, string) {
	if _, err := os.Stat(sandboxExec); err != nil {
		return false, "sandbox-exec not found"
	}
	if _, err := os.Stat("/usr/bin/log"); err != nil {
		return false, "/usr/bin/log not found (violations could not be read back)"
	}
	return true, "sandbox-exec (macOS): network limited to the harness's loopback ports, DNS denied"
}

// Wrap prefixes argv with sandbox-exec and the profile.
func (s *Sandbox) Wrap(argv []string) []string {
	return append([]string{sandboxExec, "-p", s.Profile()}, argv...)
}

var violationRe = regexp.MustCompile(`Sandbox: (.+?)\((\d+)\) deny\(\d+\) (network-outbound .*)`)

// Violations returns the network accesses the sandbox denied for this tag since 'since', as
// "process: network-outbound <target>". It first triggers a tagged canary violation and waits
// until the log shows it, so every earlier REPORTED violation has been flushed.
//
// Measured on macOS 26 (2026-12-06): the sandbox BLOCKS every process in the tree (connect gets
// EPERM, DNS fails, a foreign loopback listener sees no connection), but the kernel only LOGS the
// denial for Apple platform binaries (curl, nc, python3). A node or Go process is blocked
// silently, so for those hosts this list is not a complete inventory; the block still holds.
func (s *Sandbox) Violations(ctx context.Context, since time.Time) ([]string, error) {
	canary := exec.CommandContext(ctx, sandboxExec, "-p", s.Profile(), "/usr/bin/nc", "-z", "-w", "1", "127.0.0.1", "9")
	_ = canary.Run()
	canaryPid := 0
	if canary.Process != nil {
		canaryPid = canary.Process.Pid
	}
	start := since.Add(-2 * time.Second).Format("2006-01-02 15:04:05")
	deadline := time.Now().Add(15 * time.Second)
	for {
		out, err := exec.CommandContext(ctx, "/usr/bin/log", "show", "--start", start, "--style", "ndjson",
			"--predicate", fmt.Sprintf("sender == \"Sandbox\" AND eventMessage CONTAINS %q", s.Tag)).Output()
		if err != nil {
			return nil, fmt.Errorf("reading sandbox violations: %v", err)
		}
		var got []string
		sawCanary := false
		sc := bufio.NewScanner(bytes.NewReader(out))
		sc.Buffer(make([]byte, 1<<20), 16<<20)
		for sc.Scan() {
			var e struct {
				Msg string `json:"eventMessage"`
			}
			if json.Unmarshal(sc.Bytes(), &e) != nil || e.Msg == "" {
				continue
			}
			m := violationRe.FindStringSubmatch(e.Msg)
			if m == nil {
				continue
			}
			if m[2] == fmt.Sprint(canaryPid) {
				sawCanary = true
				continue
			}
			got = append(got, m[1]+": "+strings.TrimSpace(m[3]))
		}
		if sawCanary {
			return dedupe(got), nil
		}
		if time.Now().After(deadline) {
			return dedupe(got), fmt.Errorf("sandbox canary never reached the log: violations may be missing")
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

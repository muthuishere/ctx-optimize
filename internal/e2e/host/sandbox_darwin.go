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

// "Sandbox: proc(pid) deny(1) network-outbound TARGET\nTAG[ kind]"; a repeat is summarised as
// "N duplicate report(s) for Sandbox: proc(pid) deny(1) network-outbound\nTAG[ kind]" with no target.
var violationRe = regexp.MustCompile(`^(\d+ duplicate reports? for )?Sandbox: (.+?)\((\d+)\) deny\(\d+\) network-outbound ?([^\n]*)\n(\S+)(?: (\w+))?`)

// Violations returns the network accesses the sandbox denied for this tag since 'since', as
// structured violations (kind and the exact target the log shows). It first triggers a tagged canary violation and waits
// until the log shows it, so every earlier REPORTED violation has been flushed.
//
// Measured on macOS 26 (2026-12-06): the sandbox BLOCKS every process in the tree (connect gets
// EPERM, DNS fails, a foreign loopback listener sees no connection), but the kernel only LOGS the
// denial for some processes (curl, nc, python3, agy, opencode; never our Go test probe), and a
// repeat may only be summarised. So this list is not a complete inventory; the block still holds.
func (s *Sandbox) Violations(ctx context.Context, since time.Time) ([]Violation, error) {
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
		var got []Violation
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
			if m[5] != s.Tag {
				continue
			}
			if m[3] == fmt.Sprint(canaryPid) {
				sawCanary = true
				continue
			}
			got = append(got, parseViolation(m[2], strings.TrimSpace(m[4]), m[6], m[1] != ""))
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

func parseViolation(proc, target, kind string, duplicate bool) Violation {
	v := Violation{Proc: proc, Kind: EgressRemote}
	switch kind {
	case EgressLoopback, EgressDNS:
		v.Kind = kind
	}
	switch {
	case duplicate || target == "":
		v.Target = "(not logged)"
	case v.Kind == EgressDNS:
		v.Target = "(name not visible)"
	default:
		port := target[strings.LastIndex(target, ":")+1:]
		if v.Kind == EgressLoopback {
			v.Target = "localhost:" + port
		} else {
			v.Target = "*:" + port
		}
	}
	return v
}

// dedupe drops repeats and a duplicate-only summary when the same process already has a full
// report of that kind (a summary alone stays: an attempt nobody can name).
func dedupe(in []Violation) []Violation {
	full := map[string]bool{}
	for _, v := range in {
		if v.Target != "(not logged)" {
			full[v.Proc+" "+v.Kind] = true
		}
	}
	seen := map[Violation]bool{}
	var out []Violation
	for _, v := range in {
		if seen[v] || (v.Target == "(not logged)" && full[v.Proc+" "+v.Kind]) {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

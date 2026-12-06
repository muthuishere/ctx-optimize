package host

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"sort"
	"time"
)

// Cmd is one process to run with an EXACT environment (nothing is inherited).
type Cmd struct {
	Argv    []string
	Env     map[string]string
	Dir     string
	Timeout time.Duration
	Stdin   string
}

// Result is what a process did.
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
	TimedOut bool
	Duration time.Duration
	Err      error
}

const maxOutput = 16 << 20

type capBuf struct {
	b   bytes.Buffer
	cut bool
}

func (c *capBuf) Write(p []byte) (int, error) {
	if c.b.Len()+len(p) > maxOutput {
		c.cut = true
		p = p[:max(0, maxOutput-c.b.Len())]
	}
	c.b.Write(p)
	return len(p), nil // always claim the full write so the child never blocks on a full pipe
}

// Exec runs the command in its own process group with a hard timeout; on timeout or context
// cancellation the WHOLE group is killed (a host's children included).
func Exec(ctx context.Context, c Cmd) Result {
	if len(c.Argv) == 0 {
		return Result{ExitCode: -1, Err: errors.New("host: empty argv")}
	}
	if c.Timeout <= 0 {
		c.Timeout = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Argv[0], c.Argv[1:]...)
	cmd.Dir = c.Dir
	keys := make([]string, 0, len(c.Env))
	for k := range c.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	cmd.Env = make([]string, 0, len(keys))
	for _, k := range keys {
		cmd.Env = append(cmd.Env, k+"="+c.Env[k])
	}
	if c.Stdin != "" {
		cmd.Stdin = bytes.NewBufferString(c.Stdin)
	} else {
		cmd.Stdin = nil // /dev/null
	}
	var out, errb capBuf
	cmd.Stdout, cmd.Stderr = &out, &errb
	setGroup(cmd)
	cmd.WaitDelay = 3 * time.Second
	start := time.Now()
	err := cmd.Run()
	res := Result{Stdout: out.b.Bytes(), Stderr: errb.b.Bytes(), Duration: time.Since(start), ExitCode: 0}
	if ctx.Err() == context.DeadlineExceeded {
		res.TimedOut = true
	}
	if err != nil {
		res.Err = err
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			res.ExitCode = ee.ExitCode()
		} else {
			res.ExitCode = -1
		}
		if res.TimedOut {
			res.ExitCode = 124
		}
	}
	return res
}

// realHome returns the caller's home directory (for the tripwire only).
func realHome() string {
	h, _ := os.UserHomeDir()
	return h
}

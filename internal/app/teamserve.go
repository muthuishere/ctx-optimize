package app

// `serve` as a team server (ADR 2026-12-26-query-server): the CLI's own lookup
// and gather functions behind internal/teamserver.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/blob"
	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/secretref"
	"github.com/muthuishere/ctx-optimize/internal/teamserver"
)

const serverDataEnv = "CTX_SERVER_DATA"

// lookupVerbs are the commands a server answers, by every name they have.
var lookupVerbs = map[string]string{"query": "query", "ask": "query", "card": "card", "node": "card",
	"affected": "affected", "impact": "affected", "change-plan": "change-plan", "plan": "change-plan"}

// runLookup is one lookup command on this machine.
func runLookup(verb string, args []string, stdout, stderr io.Writer) error {
	switch lookupVerbs[verb] {
	case "query":
		return cmdQuery(args, stdout, stderr)
	case "card":
		return cmdCard(args, stdout)
	case "affected":
		return cmdAffected(args, stdout, stderr)
	case "change-plan":
		return cmdChangePlan(args, stdout)
	}
	return fmt.Errorf("%q is not a lookup", verb)
}

// errServerBusy: too many whole-graph loads are waiting. Only a server says it.
var errServerBusy = errors.New("the server is busy; try again")

// loadGate, set by a server, lets one whole graph load at a time: several big
// ones at once would use up its memory. A command on its own never waits.
var loadGate chan struct{}

func servingTeam() bool { return loadGate != nil }

func enterLoad() (leave func(), err error) {
	if loadGate == nil {
		return func() {}, nil
	}
	select {
	case loadGate <- struct{}{}:
		return func() { <-loadGate }, nil
	case <-time.After(2 * time.Second):
		return nil, errServerBusy
	}
}

func teamOps() teamserver.Ops {
	return teamserver.Ops{
		Flags: func(verb string) []string {
			if lookupVerbs[verb] == "" {
				return nil
			}
			return append([]string{"json", "root"}, verbFlags[verb]...)
		},
		Lookup: func(verb string, args []string, dir, graph string, stdout, stderr io.Writer) (int, bool) {
			if err := checkFlags(verb, args); err != nil {
				fmt.Fprintf(stderr, "ctx-optimize: %v\n", err)
				return 2, false
			}
			err := runLookup(verb, append(slices.Clone(args), "--path", dir, "--store", graph), stdout, stderr)
			if errors.Is(err, errServerBusy) {
				return 1, true
			} else if err != nil {
				fmt.Fprintf(stderr, "ctx-optimize: %v\n", err)
				return 1, false
			}
			return 0, false
		},
		Build: func(src, graph string) error {
			at := []string{"--path", src, "--store", graph}
			if _, err := os.Stat(filepath.Join(src, filepath.FromSlash(project.FileName))); errors.Is(err, fs.ErrNotExist) {
				if err := cmdInit(append([]string{"--scan", "--yes", "--instructions", "NONE"}, at...), io.Discard); err != nil {
					return err
				}
			}
			gather := append([]string{"--no-adapters", "--no-wiki"}, at...)
			if err := cmdAdd(gather, io.Discard, strings.NewReader("")); err == nil {
				return nil
			}
			// A commit may delete most of a repo; the guard against that is for a
			// person's half-finished checkout. This one is whole: build it anew.
			return cmdAdd(append(gather, "--force"), io.Discard, strings.NewReader(""))
		},
		Index: func(graph string) error { return indexPulled(graph, graph) },
	}
}

// serveTeam runs the team server when it is set up; ok=false means it is not
// and `serve` is the personal dashboard.
func serveTeam(f *flags, root string, stdout io.Writer) (ok bool, err error) {
	addr := os.Getenv(serverDataEnv)
	opt := teamserver.Options{Root: root, Cache: filepath.Join(root, ".team-cache"), Ops: teamOps()}
	if addr == "" {
		if _, err := os.Stat(filepath.Join(root, "server.yaml")); err != nil {
			return false, nil
		}
		opt.Data = blob.Dir(filepath.Join(root, ".team"))
	} else {
		if !strings.HasPrefix(addr, "s3://") {
			return true, fmt.Errorf("%s must be s3://bucket/folder", serverDataEnv)
		}
		opt.Bucket = true
		if opt.Data, err = blob.Open(addr); err != nil {
			return true, err
		}
	}
	for _, n := range []string{"host", "port", "path"} {
		if f.strs[n] != "" {
			return true, fmt.Errorf("--%s is for your own dashboard; a team server takes its address from listen in server.yaml", n)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	refs, err := teamserver.SecretRefs(ctx, opt)
	if err != nil {
		return true, err
	}
	if c, err := againWithSec(refs); err != nil {
		return true, err
	} else if c != nil {
		c.Stdin, c.Stdout, c.Stderr = os.Stdin, stdout, stderrW
		c.Cancel = nil
		if err := c.Start(); err != nil {
			return true, errors.New("sec could not run")
		}
		go func() { <-ctx.Done(); c.Process.Signal(syscall.SIGTERM) }()
		return true, c.Wait()
	}
	limitMemory()
	loadGate = make(chan struct{}, 1)
	s, err := teamserver.New(ctx, opt, stdout)
	if err != nil {
		return true, err
	}
	ln, err := net.Listen("tcp", s.Listen())
	if err != nil {
		return true, err
	}
	fmt.Fprintf(stdout, "team server on %s, data in %s\n", ln.Addr(), opt.Data)
	return true, s.Run(ctx, ln, stdout)
}

// againWithSec returns this same command started through `sec`, or nil when no
// reference needs it.
func againWithSec(refs []secretref.Ref) (*exec.Cmd, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return secretref.SecCommand(refs, append([]string{self}, os.Args[1:]...))
}

// limitMemory makes the garbage collector work harder near the container's
// limit instead of being killed at it. GOMEMLIMIT, if set, already did it.
func limitMemory() {
	if os.Getenv("GOMEMLIMIT") != "" {
		return
	}
	b, err := os.ReadFile("/sys/fs/cgroup/memory.max")
	if err != nil {
		return
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && n > 0 {
		debug.SetMemoryLimit(n / 10 * 8)
	}
}

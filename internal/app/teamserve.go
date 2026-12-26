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
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/blob"
	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/schema"
	"github.com/muthuishere/ctx-optimize/internal/secretref"
	"github.com/muthuishere/ctx-optimize/internal/store"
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

// errServerBusy: a whole graph could not be loaded in time. Only a server says it.
var errServerBusy = errors.New("the server is busy; try again")

// loadGate, set by a server, lets one whole graph load at a time: several big
// ones at once would use up its memory. A command on its own never waits.
var loadGate chan struct{}

func servingTeam() bool { return loadGate != nil }

const (
	loadWait  = 10 * time.Second
	graphIdle = 2 * time.Minute
)

// loaded holds whole graphs that requests share. Most lookups never need one:
// the index answers. A name that does not exist, one that many symbols have, or
// a filter does, and loading Kubernetes for each such question would be all a
// server had time for. Nothing may change a shared graph
// (TestLookupsDoNotChangeTheGraph). A graph's key is its folder, which no two
// versions of a repo share.
var loaded struct {
	sync.Mutex
	graphs map[string]*loadedGraph
	room   int64 // estimated bytes to keep
}

type loadedGraph struct {
	done  chan struct{} // closed when the rest is set
	nodes []schema.Node
	edges []schema.Edge
	err   error
	used  time.Time
}

// size is a rough estimate of the memory a graph takes.
func (g *loadedGraph) size() int64 { return int64(len(g.nodes))*1000 + int64(len(g.edges))*500 }

func (g *loadedGraph) ready() bool {
	select {
	case <-g.done:
		return true
	default:
		return false
	}
}

// Working on a whole graph takes memory of its own, so only so many requests do
// it at once; the others are lookups the index answers, and never wait here. A
// request names itself with a flag clients cannot send, and holds its place
// until the command has returned.
const requestFlag = "team-request"

var heavy struct {
	slots   chan struct{} // nil: no limit
	next    atomic.Int64
	holding sync.Map // request id -> struct{}
}

func enterHeavy(request string) error {
	if heavy.slots == nil || request == "" {
		return nil
	}
	if _, has := heavy.holding.Load(request); has {
		return nil
	}
	select {
	case heavy.slots <- struct{}{}:
		heavy.holding.Store(request, struct{}{})
		return nil
	case <-time.After(loadWait):
		return errServerBusy
	}
}

func leaveHeavy(request string) {
	if _, had := heavy.holding.LoadAndDelete(request); had {
		<-heavy.slots
	}
}

// loadStore reads one store whole.
func loadStore(sc *scope, s *store.Store) ([]schema.Node, []schema.Edge, error) {
	return shareGraph(sc.request, s.Dir, func() ([]schema.Node, []schema.Edge, error) {
		nodes, err := s.Nodes()
		if err != nil {
			return nil, nil, err
		}
		edges, err := s.Edges()
		return nodes, edges, err
	})
}

// shareGraph is load itself for a command. On a server, requests that need the
// same graph get one copy. key "" loads without keeping the result.
func shareGraph(request, key string, load func() ([]schema.Node, []schema.Edge, error)) ([]schema.Node, []schema.Edge, error) {
	if !servingTeam() {
		return load()
	}
	if err := enterHeavy(request); err != nil {
		return nil, nil, err
	}
	loaded.Lock()
	g := loaded.graphs[key]
	mine := g == nil
	if mine {
		g = &loadedGraph{done: make(chan struct{})}
		if key != "" {
			if loaded.graphs == nil {
				loaded.graphs = map[string]*loadedGraph{}
			}
			loaded.graphs[key] = g
		}
	}
	g.used = time.Now()
	loaded.Unlock()
	if !mine {
		select {
		case <-g.done:
			return g.nodes, g.edges, g.err
		case <-time.After(loadWait):
			return nil, nil, errServerBusy
		}
	}
	defer func() { // also if load panics: the others must not wait for nothing
		if g.nodes == nil && g.err == nil {
			g.err = errServerBusy
		}
		close(g.done)
		loaded.Lock()
		defer loaded.Unlock()
		if g.err != nil && loaded.graphs[key] == g {
			delete(loaded.graphs, key)
		}
		dropGraphs(key)
	}()
	select {
	case loadGate <- struct{}{}:
		defer func() { <-loadGate }()
	case <-time.After(loadWait / 2):
		g.err = errServerBusy
		return nil, nil, g.err
	}
	nodes, edges, err := load()
	if nodes == nil {
		nodes = []schema.Node{}
	}
	// Clipped: an append by one request must not write into another's copy.
	g.nodes, g.edges, g.err = slices.Clip(nodes), slices.Clip(edges), err
	return g.nodes, g.edges, g.err
}

// dropGraphs forgets idle graphs, and the least recently used ones when there
// is no room. keep stays. The caller holds the lock.
func dropGraphs(keep string) {
	var keys []string
	var total int64
	for k, g := range loaded.graphs {
		if !g.ready() {
			continue
		}
		if k != keep && time.Since(g.used) >= graphIdle {
			delete(loaded.graphs, k)
			continue
		}
		total += g.size()
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int { return loaded.graphs[a].used.Compare(loaded.graphs[b].used) })
	for _, k := range keys {
		if total > loaded.room && k != keep {
			total -= loaded.graphs[k].size()
			delete(loaded.graphs, k)
		}
	}
}

// dropIdleGraphs runs as long as the server does.
func dropIdleGraphs(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(graphIdle / 4):
			loaded.Lock()
			before := len(loaded.graphs)
			dropGraphs("")
			gone := before - len(loaded.graphs)
			loaded.Unlock()
			if gone > 0 {
				debug.FreeOSMemory() // hundreds of MB; give them back now
			}
		}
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
			request := strconv.FormatInt(heavy.next.Add(1), 10)
			defer leaveHeavy(request)
			err := runLookup(verb, append(slices.Clone(args), "--path", dir, "--store", graph, "--"+requestFlag, request), stdout, stderr)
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
	go dropIdleGraphs(ctx)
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
// limit instead of being killed at it, and sizes the room for shared graphs.
func limitMemory() {
	limit := int64(4 << 30)
	if b, err := os.ReadFile("/sys/fs/cgroup/memory.max"); err == nil {
		if n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && n > 0 {
			limit = n
			if os.Getenv("GOMEMLIMIT") == "" {
				debug.SetMemoryLimit(n / 10 * 8)
			}
		}
	}
	loaded.room = limit / 10 * 4
	heavy.slots = make(chan struct{}, min(max(int(limit>>30), 1), runtime.GOMAXPROCS(0)))
}

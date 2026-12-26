package app

// `serve` as a team server (ADR 2026-12-26-query-server): the CLI's own lookup
// and gather functions behind internal/teamserver.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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

	"github.com/muthuishere/ctx-optimize/internal/analyze"
	"github.com/muthuishere/ctx-optimize/internal/blob"
	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/scan"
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

// startServing turns this process into a server. room is the memory for whole
// graphs, heavySlots how many requests may work on one at a time.
func startServing(room int64, heavySlots int) {
	loaded.room, nameLists.room = room, room/4
	heavySlot = make(chan struct{}, heavySlots)
	loadGate = make(chan struct{}, 1)
	scan.Confine()
}

// mayRead: on a server only files of the repo itself, whatever a graph says.
func mayRead(source string) bool {
	return !servingTeam() || filepath.IsLocal(filepath.FromSlash(source))
}

const (
	loadWait  = 2500 * time.Millisecond // less than a client waits by default (3s), so it hears "busy"
	graphIdle = 2 * time.Minute
)

// errTooBig travels like errServerBusy, but trying again does not help.
var errTooBig = fmt.Errorf("%w", errServerBusy)

const tooBig = "this question needs the whole graph, and the graph is too big for this server's memory. " +
	"Ask with an exact name and no filter, or use --profile local"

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
	size  int64
}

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

var (
	heavySlot   chan struct{}
	requests    sync.Map // id -> *teamRequest
	nextRequest atomic.Int64
)

type teamRequest struct {
	ctx   context.Context // ends when the client left or waited long enough
	mu    sync.Mutex
	heavy bool
}

func beginRequest(ctx context.Context) (id string, end func()) {
	ctx, cancel := context.WithTimeout(ctx, loadWait)
	r := &teamRequest{ctx: ctx}
	id = strconv.FormatInt(nextRequest.Add(1), 10)
	requests.Store(id, r)
	return id, func() {
		cancel()
		requests.Delete(id)
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.heavy {
			<-heavySlot
		}
	}
}

func (r *teamRequest) enterHeavy() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.heavy {
		return nil
	}
	select {
	case heavySlot <- struct{}{}:
		r.heavy = true
		return nil
	case <-r.ctx.Done():
		return errServerBusy
	}
}

// loadStore reads one store whole.
func loadStore(sc *scope, s *store.Store) ([]schema.Node, []schema.Edge, error) {
	return shareGraph(sc, s.Dir, []string{s.Dir}, func() ([]schema.Node, []schema.Edge, error) {
		nodes, err := s.Nodes()
		if err != nil {
			return nil, nil, err
		}
		edges, err := s.Edges()
		return nodes, edges, err
	})
}

// graphSize estimates the memory the graphs in these stores take together:
// about three times their files.
func graphSize(dirs []string) (n int64) {
	for _, d := range dirs {
		for _, f := range []string{"nodes.ndjson", "edges.ndjson"} {
			if fi, err := os.Stat(filepath.Join(d, "graph", f)); err == nil {
				n += 3 * fi.Size()
			}
		}
	}
	return n
}

// shareGraph is load itself for a command, and for a server's own builds. A
// server's requests that need the same graph get one copy.
func shareGraph(sc *scope, key string, dirs []string, load func() ([]schema.Node, []schema.Edge, error)) ([]schema.Node, []schema.Edge, error) {
	v, ok := requests.Load(sc.request)
	if !ok {
		return load()
	}
	r := v.(*teamRequest)
	size := graphSize(dirs)
	if size > loaded.room {
		return nil, nil, errTooBig
	}
	if err := r.enterHeavy(); err != nil {
		return nil, nil, err
	}
	loaded.Lock()
	g := loaded.graphs[key]
	mine := g == nil
	if mine {
		g = &loadedGraph{done: make(chan struct{}), size: size}
		if loaded.graphs == nil {
			loaded.graphs = map[string]*loadedGraph{}
		}
		loaded.graphs[key] = g
	}
	g.used = time.Now()
	loaded.Unlock()
	if !mine {
		select {
		case <-g.done:
			return g.nodes, g.edges, g.err
		case <-r.ctx.Done():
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
	case <-r.ctx.Done():
		g.err = errServerBusy
		return nil, nil, g.err
	}
	loaded.Lock()
	makeRoom(size, key)
	loaded.Unlock()
	nodes, edges, err := load()
	if nodes == nil {
		nodes = []schema.Node{}
	}
	// Clipped: an append by one request must not write into another's copy.
	g.nodes, g.edges, g.err = slices.Clip(nodes), slices.Clip(edges), err
	return g.nodes, g.edges, g.err
}

// nameLists holds what a missing name is answered from: per node file only the
// names. Branches share the lists of the files they did not change.
var nameLists struct {
	sync.Mutex
	m    map[string]*nameList // by content
	size int64
	room int64
}

type nameList struct {
	once sync.Once
	list []analyze.Candidate
	err  error
	size int64
	used time.Time
}

func readNames(s *store.Store) ([]analyze.Candidate, error) {
	all, err := store.ReadNodes[analyze.Candidate](s)
	return analyze.NamesOf(all), err
}

func namesOf(s *store.Store) ([]analyze.Candidate, error) {
	key, ok := s.NodesHash()
	if !servingTeam() || !ok {
		return readNames(s)
	}
	n := &nameLists
	n.Lock()
	l := n.m[key]
	if l == nil {
		l = &nameList{}
		if fi, err := os.Stat(filepath.Join(s.Dir, "graph", "nodes.ndjson")); err == nil {
			l.size = fi.Size()
		}
		if n.m == nil {
			n.m = map[string]*nameList{}
		}
		n.m[key] = l
		for n.size += l.size; n.size > n.room && len(n.m) > 1; {
			old := ""
			for k, o := range n.m {
				if k != key && (old == "" || o.used.Before(n.m[old].used)) {
					old = k
				}
			}
			n.size -= n.m[old].size
			delete(n.m, old)
		}
	}
	l.used = time.Now()
	n.Unlock()
	l.once.Do(func() { l.list, l.err = readNames(s) })
	if l.err != nil {
		n.Lock()
		if n.m[key] == l {
			n.size -= l.size
			delete(n.m, key)
		}
		n.Unlock()
	}
	return l.list, l.err
}

// dropGraphs forgets idle graphs. The caller holds the lock.
func dropGraphs(keep string) {
	for k, g := range loaded.graphs {
		if k != keep && g.ready() && time.Since(g.used) >= graphIdle {
			delete(loaded.graphs, k)
		}
	}
}

// makeRoom forgets the least recently used graphs until size more fit. The
// caller holds the lock.
func makeRoom(size int64, keep string) {
	var keys []string
	total := size
	for k, g := range loaded.graphs {
		if k != keep && g.ready() {
			total += g.size
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, func(a, b string) int { return loaded.graphs[a].used.Compare(loaded.graphs[b].used) })
	for _, k := range keys {
		if total <= loaded.room {
			return
		}
		total -= loaded.graphs[k].size
		delete(loaded.graphs, k)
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
		Lookup: func(ctx context.Context, verb string, args []string, dir, graph string, stdout, stderr io.Writer) (int, bool) {
			if err := checkFlags(verb, args); err != nil {
				fmt.Fprintf(stderr, "ctx-optimize: %v\n", err)
				return 2, false
			}
			request, end := beginRequest(ctx)
			defer end()
			err := runLookup(verb, append(slices.Clone(args), "--path", dir, "--store", graph, "--"+requestFlag, request), stdout, stderr)
			if errors.Is(err, errTooBig) {
				err = errors.New(tooBig)
			}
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
			if err := sameLayout(src, graph); err != nil {
				return err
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

// sameLayout empties the build folder when the repo's configs are not the ones
// it was last used with. All branches are built there, and a config says which
// folder goes into which graph: without this a branch could leave its code in
// the graph of another branch's module.
func sameLayout(src, graph string) error {
	h := sha256.New()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return fs.SkipDir
		}
		if !d.Type().IsRegular() || !strings.EqualFold(filepath.Base(filepath.Dir(p)), filepath.Dir(filepath.FromSlash(project.FileName))) {
			return nil
		}
		data, err := os.ReadFile(p)
		rel, _ := filepath.Rel(src, p)
		fmt.Fprintf(h, "%q %d\n", rel, len(data))
		h.Write(data)
		return err
	})
	if err != nil {
		return err
	}
	mark, now := graph+".layout", hex.EncodeToString(h.Sum(nil))
	if was, err := os.ReadFile(mark); err == nil && string(was) == now {
		return nil
	}
	if err := errors.Join(os.RemoveAll(graph), os.MkdirAll(graph, 0o700)); err != nil {
		return err
	}
	return os.WriteFile(mark, []byte(now), 0o600)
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
		opt.Image = true
		if filepath.IsAbs(addr) { // a volume of one server
			if err := os.MkdirAll(addr, 0o700); err != nil {
				return true, fmt.Errorf("%s: this folder cannot be made: %s", serverDataEnv, addr)
			}
			opt.Root, opt.Data = addr, blob.Dir(addr)
		} else if !strings.HasPrefix(addr, "s3://") {
			return true, fmt.Errorf("%s must be s3://bucket/folder, or a folder such as /data/team", serverDataEnv)
		} else {
			opt.Bucket = true
			if opt.Data, err = blob.Open(addr); err != nil {
				return true, err
			}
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
	limit := limitMemory()
	startServing(limit/10*4, min(max(int(limit>>30), 1), runtime.GOMAXPROCS(0)))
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
// limit instead of being killed at it. It returns the limit, or 4 GB.
func limitMemory() int64 {
	limit := int64(4 << 30)
	if b, err := os.ReadFile("/sys/fs/cgroup/memory.max"); err == nil {
		if n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && n > 0 {
			limit = n
			if os.Getenv("GOMEMLIMIT") == "" {
				debug.SetMemoryLimit(n / 10 * 8)
			}
		}
	}
	return limit
}

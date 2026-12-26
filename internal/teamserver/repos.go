package teamserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/blob"
	"github.com/muthuishere/ctx-optimize/internal/profile"
)

const (
	reposFile = "repos.json"
	leaseFile = "sync-lease.json"
	maxRepos  = 16 << 20
	keepPacks = time.Hour           // a big repo's pack is tens of MB
	idleFor   = 14 * 24 * time.Hour // a branch nobody asked about is dropped
	rebaseAge = 24 * time.Hour      // a branch on an old base moves to the current one
)

// Repo is one line of repos.json: a repo ("host/owner/repo") or one more branch
// of it ("host/owner/repo#branch"). Pack names the code and graph that are live;
// changing it is what switches every server to a new version.
type Repo struct {
	Commit string    `json:"commit"`
	Branch string    `json:"branch,omitempty"` // its real name; "" when the host's HEAD is no branch
	Fixed  bool      `json:"fixed,omitempty"`  // an admin chose the branch; otherwise the host's default
	Built  time.Time `json:"built"`
	Pack   string    `json:"pack"`
	Base   string    `json:"base,omitempty"` // the full pack that Pack is a delta of; "" = Pack is full
	Bytes  int64     `json:"bytes"`
	Asked  time.Time `json:"asked,omitzero"` // branches: about when someone last asked
}

// full is the full pack that holds most of this version.
func (r Repo) full() string {
	if r.Base != "" {
		return r.Base
	}
	return r.Pack
}

func branchKey(id, branch string) string { return id + "#" + branch }

// isBranch: the key of one more branch, not of the repo itself.
func isBranch(key string) bool { return strings.Contains(key, "#") }

func repoOf(key string) string { id, _, _ := strings.Cut(key, "#"); return id }

// unpacked is one pack on this disk. Lookups hold it while they read, and the
// folder is deleted when it is replaced and the last of them is done.
type unpacked struct {
	Repo
	dir     string
	users   int
	retired bool
}

type liveRepo struct {
	fetch sync.Mutex // one download at a time per repo or branch
	now   *unpacked  // guarded by Server.mu
}

// baseCopy is a full pack on this disk. It never answers itself: what answers
// are folders linked to its files, so it can go while they are in use.
type baseCopy struct {
	mu  sync.Mutex
	dir string // "" = not here
}

var errBusy = errors.New("the server is busy; try again")

type notHere string

func (e notHere) Error() string { return string(e) }

func (s *Server) readRepos(ctx context.Context) (map[string]Repo, string, error) {
	data, tag, err := blob.ReadAll(ctx, s.opt.Data, reposFile, maxRepos)
	if errors.Is(err, blob.ErrNotFound) {
		return map[string]Repo{}, "", nil
	} else if err != nil {
		return nil, "", err
	}
	m := map[string]Repo{}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, "", fmt.Errorf("%s in %s is damaged", reposFile, s.opt.Data)
	}
	for key, r := range m {
		id, branch, more := strings.Cut(key, "#")
		in := "packs/" + id + "/"
		if !profile.ValidRepoID(id) || more && !goodBranch(branch) || !strings.HasPrefix(r.Pack, in) || r.Base != "" && !strings.HasPrefix(r.Base, in) {
			return nil, "", fmt.Errorf("%s in %s is damaged", reposFile, s.opt.Data)
		}
	}
	return m, tag, nil
}

// change edits repos.json. When another server was faster it reads the new list
// and asks edit again, so nobody's change is lost.
func (s *Server) change(ctx context.Context, edit func(map[string]Repo) error) error {
	for range 50 {
		m, tag, err := s.readRepos(ctx)
		if err != nil {
			return err
		}
		if err := edit(m); err != nil {
			return err
		}
		data, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return err
		}
		_, err = s.opt.Data.Put(ctx, reposFile, blob.Bytes(append(data, '\n')), blob.Cond{IfTag: tag, IfAbsent: tag == ""})
		if err == nil {
			s.mu.Lock()
			s.changes++
			s.mu.Unlock()
			s.setRepos(m)
			return nil
		}
		if !errors.Is(err, blob.ErrChanged) {
			return err
		}
		time.Sleep(time.Duration(20+randByte()) * time.Millisecond)
	}
	return errBusy
}

func randByte() int { b := make([]byte, 1); rand.Read(b); return int(b[0]) }

func (s *Server) setRepos(m map[string]Repo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.repos = m
	for id, l := range s.live {
		if _, ok := m[id]; !ok && l.now != nil {
			s.retire(l.now)
			l.now = nil
		}
	}
}

// load reads the list and goes by it, unless this server changed it meanwhile:
// then what was read may be older.
func (s *Server) load(ctx context.Context) (map[string]Repo, error) {
	s.mu.Lock()
	at := s.changes
	s.mu.Unlock()
	m, _, err := s.readRepos(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	same := at == s.changes
	s.mu.Unlock()
	if same {
		s.setRepos(maps.Clone(m)) // the caller's stays its own
	}
	return m, nil
}

// refresh picks up what other servers changed.
func (s *Server) refresh(ctx context.Context) error {
	if _, err := s.load(ctx); err != nil {
		return err
	}
	p, tag, err := loadPlugins(ctx, s.opt.Data)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.plugins, s.pluginsTag = p, tag
	s.mu.Unlock()
	return nil
}

// find resolves a full id, or a short name that only one repo has.
func (s *Server) find(name string) (string, Repo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.repos[name]; ok && !isBranch(name) {
		return name, r, nil
	}
	var hit []string
	for id := range s.repos {
		if isBranch(id) {
			continue
		}
		if strings.EqualFold(id, name) || !strings.Contains(name, "/") && path.Base(id) == name {
			hit = append(hit, id)
		}
	}
	switch len(hit) {
	case 1:
		return hit[0], s.repos[hit[0]], nil
	case 0:
		return "", Repo{}, notHere(fmt.Sprintf("%.200q is not on this server; an admin can add it with: ctx-optimize server onboard HOST/OWNER/REPO", name))
	}
	slices.Sort(hit)
	return "", Repo{}, notHere(fmt.Sprintf("%q could be: %s", name, strings.Join(hit, ", ")))
}

// use returns the live version of a repo, fetching it first if this server does
// not have it. While a newer one is being fetched the old one still answers.
func (s *Server) use(ctx context.Context, id string) (v *unpacked, done func(), err error) {
	for {
		s.mu.Lock()
		l, want := s.live[id], s.repos[id]
		if l != nil && l.now != nil {
			v := l.now
			v.users++
			s.mu.Unlock()
			return v, func() {
				s.mu.Lock()
				v.users--
				s.dropIfUnused(v)
				s.mu.Unlock()
			}, nil
		}
		s.mu.Unlock()
		if want.Pack == "" {
			return nil, nil, notHere(id + " was removed")
		}
		if err := s.fetch(ctx, id); err != nil {
			return nil, nil, err
		}
	}
}

func (s *Server) retire(v *unpacked) { v.retired = true; s.dropIfUnused(v) }

func (s *Server) dropIfUnused(v *unpacked) {
	if v.retired && v.users == 0 && v.dir != "" {
		dir := v.dir
		v.dir = ""
		go os.RemoveAll(dir) // always a folder fetch made inside the cache
	}
}

// fetch brings the wanted version of a repo onto this server and switches to it.
func (s *Server) fetch(ctx context.Context, id string) error {
	s.mu.Lock()
	l := s.live[id]
	if l == nil {
		l = &liveRepo{}
		s.live[id] = l
	}
	s.mu.Unlock()
	l.fetch.Lock()
	defer l.fetch.Unlock()
	s.mu.Lock()
	want, ok := s.repos[id]
	have := l.now
	s.mu.Unlock()
	if !ok || have != nil && have.Pack == want.Pack {
		return nil
	}
	dir, err := s.unpack(ctx, id, want)
	if err != nil {
		if errors.Is(err, blob.ErrNotFound) {
			return errors.New("the graph of " + id + " was just replaced; try again")
		}
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := &unpacked{Repo: want, dir: dir}
	if _, still := s.repos[id]; !still {
		s.retire(next)
		return nil
	}
	if l.now != nil {
		s.retire(l.now)
	}
	l.now = next
	return nil
}

func (s *Server) liveDir(key, pack string) string {
	return filepath.Join(s.opt.Cache, "live", filepath.FromSlash(repoOf(key)), strings.TrimSuffix(path.Base(pack), ".tar.gz")+"-"+randHex(4))
}

// unpack makes the folder of one version: its delta, and links to its base.
func (s *Server) unpack(ctx context.Context, key string, want Repo) (dir string, err error) {
	base, unlock, err := s.base(ctx, key, want.full())
	if err != nil {
		return "", err
	}
	defer unlock()
	dir = s.liveDir(key, want.Pack)
	has, gone := map[string]bool{}, []string(nil)
	if want.Base != "" {
		if has, gone, err = fetchPack(ctx, s.opt.Data, want.Pack, dir); err != nil {
			return "", err
		}
	}
	if err = linkBase(dir, base, has, gone); err == nil {
		err = s.index(key, dir)
	}
	if err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func (s *Server) index(key, dir string) error {
	if err := s.opt.Ops.Index(filepath.Join(dir, "graph")); err != nil {
		return fmt.Errorf("%s: the index could not be built", key)
	}
	return nil
}

// base returns the folder of a full pack, fetching it if it is not here. It
// stays until unlock.
func (s *Server) base(ctx context.Context, key, pack string) (dir string, unlock func(), err error) {
	s.mu.Lock()
	b := s.bases[pack]
	if b == nil {
		b = &baseCopy{}
		s.bases[pack] = b
	}
	s.mu.Unlock()
	b.mu.Lock()
	if b.dir == "" {
		dir := s.liveDir(key, "base-"+path.Base(pack))
		if _, _, err = fetchPack(ctx, s.opt.Data, pack, dir); err == nil {
			err = s.index(key, dir)
		}
		if err != nil {
			os.RemoveAll(dir)
			b.mu.Unlock()
			return "", nil, err
		}
		b.dir = dir
	}
	return b.dir, b.mu.Unlock, nil
}

// dropBases deletes the full packs on this disk that no live version is built
// on. The folders linked to their files keep those.
func (s *Server) dropBases() {
	s.mu.Lock()
	used, all := map[string]bool{}, map[string]*baseCopy{}
	for _, r := range s.repos {
		used[r.full()] = true
	}
	for p, b := range s.bases {
		if !used[p] {
			all[p] = b
		}
	}
	s.mu.Unlock()
	for _, b := range all {
		if b.mu.TryLock() {
			if b.dir != "" {
				os.RemoveAll(b.dir)
				b.dir = ""
			}
			b.mu.Unlock()
		}
	}
}

func randHex(n int) string { b := make([]byte, n); rand.Read(b); return hex.EncodeToString(b) }

// job is one build. Without onboard or add, a repo or branch that is not (or no
// longer) on the list stays off it.
type job struct {
	key     string
	onboard bool
	branch  string // onboard: the branch an admin chose
	add     bool   // a branch may be new
	heads   *heads // asked already
}

const maxWaiting = 32 // builds people asked for

// build makes and publishes the newest version of a repo or of one branch. All
// branches use one clone and one build folder, so each costs only what it
// changes.
func (s *Server) build(ctx context.Context, j job, say io.Writer) error {
	id, branch, _ := strings.Cut(j.key, "#")
	if !profile.ValidRepoID(id) {
		return errors.New("a repo is written host/owner/repo, for example github.com/acme/api")
	}
	for _, b := range []string{branch, j.branch} {
		if b != "" && !goodBranch(b) || isBranch(j.key) && branch == "" {
			return errors.New("that is not a branch name this server can use")
		}
	}
	if g, _ := s.git(); !g.allows(id) {
		return fmt.Errorf("%s is not allowed here; allowed are the repos in repos.allow or on the Settings page", id)
	}
	if s.waiting.Add(1) > maxWaiting && j.heads == nil { // people cannot keep the timer out
		s.waiting.Add(-1)
		return errBusy
	}
	fmt.Fprintf(say, "%s: waiting for its turn\n", j.key)
	select {
	case s.building <- struct{}{}:
		s.waiting.Add(-1)
		defer func() { <-s.building }()
	case <-ctx.Done():
		s.waiting.Add(-1)
		return ctx.Err()
	}
	m, err := s.load(ctx)
	if err != nil {
		return err
	}
	before, known := m[j.key]
	main, haveRepo := m[id]
	if !known && !j.onboard && !(j.add && haveRepo) {
		return notHere(j.key + " was removed")
	}
	h := j.heads
	if h == nil {
		now, err := s.remoteHeads(ctx, id)
		if err != nil {
			return err
		}
		h = &now
	}
	want, fixed := h.def, false
	switch {
	case branch != "":
		want = branch
	case j.branch != "":
		want, fixed = j.branch, true
	case before.Fixed:
		want, fixed = before.Branch, true
	}
	head := h.at[want]
	if head == "" {
		return noBranch(want)
	}
	drop := ""
	if !known && branch != "" && countBranches(m, id) >= s.cfg.branches() {
		if drop = longestUnused(m, id); drop == "" {
			return fmt.Errorf("%s has %d more branches here already, the limit (branches in server.yaml)", id, s.cfg.branches())
		}
	}
	if j.heads != nil && branch != "" && head == main.Commit && head != before.Commit {
		// The timer asked a while ago. Someone may have synced a newer commit
		// since, and this would go back to an older one without looking.
		now, err := s.remoteHeads(ctx, id)
		if err != nil {
			return err
		}
		if head = now.at[want]; head == "" {
			return noBranch(want)
		}
	}
	oldBase := branch != "" && known && before.full() != main.full() && time.Since(before.Built) > rebaseAge
	if known && head == before.Commit && want == before.Branch && fixed == before.Fixed && !oldBase {
		fmt.Fprintf(say, "%s: up to date at %.7s\n", j.key, head)
		return s.fetch(ctx, j.key)
	}
	next := Repo{Commit: head, Branch: want, Fixed: fixed}
	if branch != "" && head == main.Commit {
		next.Built, next.Pack, next.Base, next.Bytes = main.Built, main.Pack, main.Base, main.Bytes // the same files: nothing to do
	} else if next, err = s.make(ctx, id, next, main, say); err != nil {
		return err
	}
	own, raced := next.Pack != main.Pack, false
	err = s.change(ctx, func(m map[string]Repo) error {
		now, ok := m[j.key]
		// Someone else published or removed it since we looked: theirs stays. And
		// what this builds on must still be in use, or it may be deleted.
		if raced = ok != known || now.Pack != before.Pack || !stands(m, next, own); raced {
			return errRaced
		}
		if next.Asked = now.Asked; branch != "" && !known {
			next.Asked = time.Now().UTC().Truncate(time.Second)
			if countBranches(m, id) >= s.cfg.branches() {
				delete(m, drop)
			}
		}
		m[j.key] = next
		return nil
	})
	if raced {
		if own {
			s.opt.Data.Delete(ctx, next.Pack)
		}
		if err := s.refresh(ctx); err != nil {
			return err
		}
		fmt.Fprintf(say, "%s: another server changed it at the same time; keeping that\n", j.key)
		return nil
	} else if err != nil {
		return err
	}
	if err := s.fetch(ctx, j.key); err != nil {
		return err
	}
	fmt.Fprintf(say, "%s: live at %.7s\n", j.key, next.Commit)
	return nil
}

var errRaced = errors.New("raced")

// stands: what r is made of, besides a pack of its own, is in use in m.
func stands(m map[string]Repo, r Repo, own bool) bool {
	if own && r.Base == "" {
		return true
	}
	for _, o := range m {
		if o.Pack == r.Pack || own && o.full() == r.Base {
			return true
		}
	}
	return false
}

func countBranches(m map[string]Repo, id string) (n int) {
	for k := range m {
		if strings.HasPrefix(k, id+"#") {
			n++
		}
	}
	return n
}

// longestUnused is the branch that makes room for a new one: nobody asked for
// it for two days. (Asked is written once a day.) "" = all are in use.
func longestUnused(m map[string]Repo, id string) (key string) {
	for k, r := range m {
		if strings.HasPrefix(k, id+"#") && time.Since(r.Asked) > 48*time.Hour && (key == "" || r.Asked.Before(m[key].Asked)) {
			key = k
		}
	}
	return key
}

// make builds one version and stores its pack: a delta of the repo's full pack
// (main's), or a full one when there is none or the repo itself moved too far.
func (s *Server) make(ctx context.Context, id string, next, main Repo, say io.Writer) (Repo, error) {
	work := filepath.Join(s.opt.Cache, "work", filepath.FromSlash(id))
	src, graph := filepath.Join(work, "src"), filepath.Join(work, "graph")
	for _, d := range []string{src, graph} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return next, err
		}
	}
	t0 := time.Now()
	commit, err := s.checkout(ctx, id, next.Branch, src)
	if err != nil {
		return next, err
	}
	if err := disarm(src); err != nil {
		return next, err
	}
	fmt.Fprintf(say, "%s: got %.7s in %s, building\n", id, commit, time.Since(t0).Round(100*time.Millisecond))
	t0 = time.Now()
	if err := s.opt.Ops.Build(src, graph); err != nil {
		return next, fmt.Errorf("%s: the graph could not be built: %w", id, err)
	}
	next.Commit, next.Built = commit, time.Now().UTC().Truncate(time.Second)
	files, err := listFiles(src, graph)
	if err != nil {
		return next, err
	}
	var gone []string
	if main.Pack != "" {
		base, unlock, err := s.base(ctx, id, main.full())
		if err != nil {
			// The repo itself starts afresh when its stored pack is lost.
			fmt.Fprintf(say, "%s: the stored copy cannot be used (%v), storing a full one\n", id, err)
		} else {
			changed, g, size, err := differ(files, base)
			unlock()
			if err != nil {
				return next, err
			}
			total := int64(0)
			for _, f := range files {
				total += f.size
			}
			if next.Branch != main.Branch || size*2 < total {
				files, gone, next.Base = changed, g, main.full()
			}
		}
	}
	tmp, err := os.CreateTemp(work, "pack-*")
	if err != nil {
		return next, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := writePack(tmp, files, gone); err != nil {
		return next, fmt.Errorf("%s: %w", id, err)
	}
	if next.Bytes, err = tmp.Seek(0, io.SeekCurrent); err != nil {
		return next, err
	}
	fmt.Fprintf(say, "%s: built in %s, storing %.1f MB\n", id, time.Since(t0).Round(100*time.Millisecond), float64(next.Bytes)/(1<<20))
	next.Pack = fmt.Sprintf("packs/%s/%.12s-%s.tar.gz", id, commit, randHex(4))
	_, err = s.opt.Data.Put(ctx, next.Pack, tmp, blob.Cond{IfAbsent: true})
	return next, err
}

// disarm deletes what a repo could use to run code or to reach out while its
// graph is built: grammar files (they are programs), adapters and .env files.
// The folder is our own copy.
func disarm(src string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := strings.ToLower(d.Name())
		if p != src && d.IsDir() && name == ".git" {
			return fs.SkipDir
		}
		in := strings.EqualFold(filepath.Base(filepath.Dir(p)), ".ctxoptimize")
		if in && (name == "grammars" || name == "adapters") || name == ".env" || strings.HasPrefix(name, ".env.") {
			if err := os.RemoveAll(p); err != nil {
				return err
			}
			if d.IsDir() {
				return fs.SkipDir
			}
		}
		return nil
	})
}

func validID(id string) bool { return profile.ValidRepoID(id) }

// remove takes a repo with all its branches, or one branch, off the server.
func (s *Server) remove(ctx context.Context, key string) error {
	if err := s.change(ctx, func(m map[string]Repo) error {
		if _, ok := m[key]; !ok {
			return notHere(key + " is not on this server")
		}
		for k := range m {
			if k == key || strings.HasPrefix(k, key+"#") {
				delete(m, k)
			}
		}
		return nil
	}); err != nil || isBranch(key) {
		return err // the packs of a branch may be shared; sweep deletes them
	}
	s.building <- struct{}{} // not while a build uses the folder
	os.RemoveAll(filepath.Join(s.opt.Cache, "work", filepath.FromSlash(key)))
	<-s.building
	packs, err := s.opt.Data.List(ctx, "packs/"+key+"/")
	for _, p := range packs {
		err = errors.Join(err, s.opt.Data.Delete(ctx, p.Key))
	}
	return err
}

// ---- branches people ask from ----

type adding struct {
	busy bool
	err  string
	at   time.Time
}

const askAgain = 5 * time.Minute // after a branch could not be added

// pick says which version answers someone who is on branch: that branch, or the
// repo's own with a note why. A branch that is not here yet is added behind the
// scenes; nobody waits for it.
func (s *Server) pick(id, branch, who string) (from, note string) {
	key := branchKey(id, branch)
	s.mu.Lock()
	main := s.repos[id]
	r, here := s.repos[key]
	live := s.live[key] != nil && s.live[key].now != nil
	s.mu.Unlock()
	if branch == "" || branch == main.Branch {
		return id, ""
	}
	if here {
		if live {
			s.asked(key, r)
			return key, ""
		}
		l := s.loadBranch(key)
		select {
		case <-l.done:
			if l.err == nil {
				s.asked(key, r)
				return key, ""
			}
			return id, "branch " + branch + " could not be loaded"
		case <-time.After(time.Second):
			return id, "branch " + branch + " is being loaded"
		}
	}
	if !s.cfg.syncs() || s.cfg.branches() == 0 || !goodBranch(branch) {
		return id, fmt.Sprintf("branch %.80q is not on this server", branch)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.adding[key]
	if a == nil || !a.busy && time.Since(a.at) > askAgain {
		if len(s.adding) > 1000 {
			s.adding = map[string]*adding{}
		}
		a = &adding{busy: true}
		s.adding[key] = a
		s.bg.Go(func() {
			err := s.build(s.life, job{key: key, add: true}, io.Discard)
			if err == nil {
				s.audit(s.life, who, "branch", key)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			a.busy, a.at = false, time.Now()
			if errors.Is(err, errBusy) {
				delete(s.adding, key) // the next question tries again
			} else if err != nil {
				a.err = err.Error()
			}
		})
	}
	if a.err != "" && !a.busy {
		return id, "branch " + branch + ": " + a.err
	}
	return id, "branch " + branch + " is being added"
}

// loading is one download of a branch, however many ask for it.
type loading struct {
	done chan struct{}
	err  error // once done
	at   time.Time
}

const loadAgain = 10 * time.Second // after a branch could not be loaded

func (s *Server) loadBranch(key string) *loading {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.loading[key]; l != nil {
		select {
		case <-l.done:
			if l.err != nil && time.Since(l.at) < loadAgain {
				return l
			}
		default:
			return l
		}
	}
	l := &loading{done: make(chan struct{})}
	s.loading[key] = l
	s.bg.Go(func() {
		err := s.fetch(s.life, key)
		s.mu.Lock()
		defer s.mu.Unlock()
		if l.err, l.at = err, time.Now(); err == nil {
			delete(s.loading, key)
		}
		close(l.done)
	})
	return l
}

// asked remembers, about once a day, that a branch is in use.
func (s *Server) asked(key string, r Repo) {
	if time.Since(r.Asked) < 24*time.Hour {
		return
	}
	s.mu.Lock()
	r, here := s.repos[key]
	again := here && time.Since(r.Asked) >= 24*time.Hour
	if again {
		r.Asked = time.Now().UTC().Truncate(time.Second)
		s.repos[key] = r // so that the next lookup does not do this too
	}
	s.mu.Unlock()
	if again {
		s.bg.Go(func() {
			s.change(s.life, func(m map[string]Repo) error {
				now, ok := m[key]
				if !ok {
					return errRaced
				}
				now.Asked = r.Asked
				m[key] = now
				return nil
			})
		})
	}
}

// tidy drops the branches that are gone from the git host or that nobody uses.
func (s *Server) tidy(ctx context.Context, id string, h heads) error {
	old := func(m map[string]Repo) (keys []string) {
		for k, r := range m {
			if b, ok := strings.CutPrefix(k, id+"#"); ok && (h.at[b] == "" || time.Since(r.Asked) > idleFor || b == m[id].Branch) {
				keys = append(keys, k)
			}
		}
		return keys
	}
	s.mu.Lock()
	some := len(old(s.repos)) > 0
	s.mu.Unlock()
	if !some {
		return nil
	}
	return s.change(ctx, func(m map[string]Repo) error {
		for _, k := range old(m) { // as it is now: another server may have noted a use
			delete(m, k)
		}
		return nil
	})
}

// sweep deletes packs that are not live, once they are older than keepPacks.
func (s *Server) sweep(ctx context.Context) error {
	packs, err := s.opt.Data.List(ctx, "packs/") // before the list of repos: a pack made since is not in it
	if err != nil {
		return err
	}
	m, _, err := s.readRepos(ctx)
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for _, r := range m {
		used[r.Pack], used[r.full()] = true, true
	}
	for _, p := range packs {
		if !used[p.Key] && time.Since(p.Modified) > keepPacks {
			err = errors.Join(err, s.opt.Data.Delete(ctx, p.Key))
		}
	}
	return err
}

// releaseLease lets another server take over the timed syncs at once.
func (s *Server) releaseLease() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	data, tag, err := blob.ReadAll(ctx, s.opt.Data, leaseFile, 4<<10)
	if err == nil && strings.Contains(string(data), `"`+s.who+`"`) {
		s.opt.Data.Put(ctx, leaseFile, blob.Bytes([]byte("{}")), blob.Cond{IfTag: tag})
	}
}

// lease says whether this server does the timed syncs now. It only saves double
// work: if two think so, build still lets just one win.
func (s *Server) lease(ctx context.Context) bool {
	var l struct {
		Who   string    `json:"who"`
		Until time.Time `json:"until"`
	}
	data, tag, err := blob.ReadAll(ctx, s.opt.Data, leaseFile, 4<<10)
	if err != nil && !errors.Is(err, blob.ErrNotFound) {
		return false
	}
	json.Unmarshal(data, &l)
	if l.Who != s.who && time.Now().Before(l.Until) {
		return false
	}
	l.Who, l.Until = s.who, time.Now().Add(2*s.cfg.SyncEvery+time.Minute).UTC()
	data, _ = json.Marshal(l)
	_, err = s.opt.Data.Put(ctx, leaseFile, blob.Bytes(data), blob.Cond{IfTag: tag, IfAbsent: tag == ""})
	return err == nil
}

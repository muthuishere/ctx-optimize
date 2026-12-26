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
	keepPacks = time.Hour // a big repo's pack is tens of MB, and one is made per sync
)

// Repo is one line of repos.json. Pack names the code and graph that are live;
// changing it is what switches every server to a new version.
type Repo struct {
	Commit string    `json:"commit"`
	Branch string    `json:"branch,omitempty"` // "" = the host's default
	Built  time.Time `json:"built"`
	Pack   string    `json:"pack"`
	Bytes  int64     `json:"bytes"`
}

// unpacked is one pack on this disk. Lookups hold it while they read, and the
// folder is deleted when it is replaced and the last of them is done.
type unpacked struct {
	Repo
	dir     string
	users   int
	retired bool
}

type liveRepo struct {
	fetch sync.Mutex // one download at a time per repo
	now   *unpacked  // guarded by Server.mu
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
	for id, r := range m {
		if !profile.ValidRepoID(id) || !strings.HasPrefix(r.Pack, "packs/"+id+"/") {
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

// refresh picks up what other servers changed.
func (s *Server) refresh(ctx context.Context) error {
	m, _, err := s.readRepos(ctx)
	if err != nil {
		return err
	}
	p, tag, err := loadPlugins(ctx, s.opt.Data)
	if err != nil {
		return err
	}
	s.setRepos(m)
	s.mu.Lock()
	s.plugins, s.pluginsTag = p, tag
	s.mu.Unlock()
	return nil
}

// find resolves a full id, or a short name that only one repo has.
func (s *Server) find(name string) (string, Repo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.repos[name]; ok {
		return name, r, nil
	}
	var hit []string
	for id := range s.repos {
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
	dir := filepath.Join(s.opt.Cache, "live", filepath.FromSlash(id), strings.TrimSuffix(path.Base(want.Pack), ".tar.gz")+"-"+randHex(4))
	if err := fetchPack(ctx, s.opt.Data, want.Pack, dir); err != nil {
		if errors.Is(err, blob.ErrNotFound) {
			return errors.New("the graph of " + id + " was just replaced; try again")
		}
		return err
	}
	if err := s.opt.Ops.Index(filepath.Join(dir, "graph")); err != nil {
		os.RemoveAll(dir)
		return fmt.Errorf("%s: the index could not be built", id)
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

func randHex(n int) string { b := make([]byte, n); rand.Read(b); return hex.EncodeToString(b) }

// build makes and publishes the newest version of a repo. onboard adds it if it
// is new; otherwise a repo removed meanwhile stays removed.
func (s *Server) build(ctx context.Context, id, branch string, onboard bool, say io.Writer) error {
	if !profile.ValidRepoID(id) {
		return errors.New("a repo is written host/owner/repo, for example github.com/acme/api")
	}
	if branch != "" && (!branchRe.MatchString(branch) || strings.Contains(branch, "..")) {
		return errors.New("that is not a branch name")
	}
	if g, _ := s.git(); !g.allows(id) {
		return fmt.Errorf("%s is not allowed here; allowed are the repos in repos.allow or on the Settings page", id)
	}
	fmt.Fprintf(say, "%s: waiting for its turn\n", id)
	select {
	case s.building <- struct{}{}:
		defer func() { <-s.building }()
	case <-ctx.Done():
		return ctx.Err()
	}
	before, known, err := s.current(ctx, id)
	if err != nil {
		return err
	}
	if !known && !onboard {
		return notHere(id + " was removed")
	}
	if onboard && known && branch == "" {
		branch = before.Branch
	} else if !onboard {
		branch = before.Branch
	}
	head, err := s.remoteHead(ctx, id, branch)
	if err != nil {
		return err
	}
	if known && head == before.Commit && branch == before.Branch {
		fmt.Fprintf(say, "%s: up to date at %.7s\n", id, head)
		return s.fetch(ctx, id)
	}
	work := filepath.Join(s.opt.Cache, "work", filepath.FromSlash(id))
	src, graph := filepath.Join(work, "src"), filepath.Join(work, "graph")
	for _, d := range []string{src, graph} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	t0 := time.Now()
	commit, err := s.checkout(ctx, id, branch, src)
	if err != nil {
		return err
	}
	if err := disarm(src); err != nil {
		return err
	}
	fmt.Fprintf(say, "%s: got %.7s in %s, building\n", id, commit, time.Since(t0).Round(100*time.Millisecond))
	t0 = time.Now()
	if err := s.opt.Ops.Build(src, graph); err != nil {
		return fmt.Errorf("%s: the graph could not be built: %w", id, err)
	}
	built := time.Now().UTC().Truncate(time.Second)
	tmp, err := os.CreateTemp(work, "pack-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := writePack(tmp, src, graph); err != nil {
		return fmt.Errorf("%s: %w", id, err)
	}
	size, err := tmp.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	fmt.Fprintf(say, "%s: built in %s, storing %d MB\n", id, time.Since(t0).Round(100*time.Millisecond), size>>20)
	next := Repo{Commit: commit, Branch: branch, Built: built, Bytes: size, Pack: fmt.Sprintf("packs/%s/%.12s-%s.tar.gz", id, commit, randHex(4))}
	if _, err := s.opt.Data.Put(ctx, next.Pack, tmp, blob.Cond{IfAbsent: true}); err != nil {
		return err
	}
	raced := false
	err = s.change(ctx, func(m map[string]Repo) error {
		now, ok := m[id]
		// Someone else published or removed it since we looked: theirs stays.
		if raced = ok != known || now.Pack != before.Pack; raced {
			return errRaced
		}
		m[id] = next
		return nil
	})
	if raced {
		s.opt.Data.Delete(ctx, next.Pack)
		if err := s.refresh(ctx); err != nil {
			return err
		}
		fmt.Fprintf(say, "%s: another server changed it at the same time; keeping that\n", id)
		return nil
	} else if err != nil {
		return err
	}
	if err := s.fetch(ctx, id); err != nil {
		return err
	}
	fmt.Fprintf(say, "%s: live at %.7s\n", id, commit)
	return nil
}

var errRaced = errors.New("raced")

func (s *Server) current(ctx context.Context, id string) (Repo, bool, error) {
	m, _, err := s.readRepos(ctx)
	if err != nil {
		return Repo{}, false, err
	}
	s.setRepos(m)
	r, ok := m[id]
	return r, ok, nil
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

func (s *Server) remove(ctx context.Context, id string) error {
	if err := s.change(ctx, func(m map[string]Repo) error {
		if _, ok := m[id]; !ok {
			return notHere(id + " is not on this server")
		}
		delete(m, id)
		return nil
	}); err != nil {
		return err
	}
	s.building <- struct{}{} // not while a build uses the folder
	os.RemoveAll(filepath.Join(s.opt.Cache, "work", filepath.FromSlash(id)))
	<-s.building
	packs, err := s.opt.Data.List(ctx, "packs/"+id+"/")
	for _, p := range packs {
		err = errors.Join(err, s.opt.Data.Delete(ctx, p.Key))
	}
	return err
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
		used[r.Pack] = true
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

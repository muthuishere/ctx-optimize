package teamserver

import (
	"container/list"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/muthuishere/ctx-optimize/internal/blob"
	"github.com/muthuishere/ctx-optimize/internal/version"
)

//go:embed ui
var uiFS embed.FS

// Ops are the CLI's own functions, so an answer is the one the CLI prints.
type Ops struct {
	Lookup func(ctx context.Context, verb string, args []string, dir, graph string, stdout, stderr io.Writer) (code int, busy bool)
	Flags  func(verb string) []string // what a client may pass; nil = not a lookup
	Build  func(src, graph string) error
	Index  func(graph string) error
}

type Options struct {
	Root   string     // store root: server.yaml and server.token when there is no bucket
	Data   blob.Store // repos.json, packs/, plugins.yaml, audit/
	Bucket bool       // Data is shared: server.yaml comes from it, tokens must be set
	Cache  string     // folder on this machine that may be lost at any time
	Ops    Ops
}

type Server struct {
	opt         Options
	cfg         *Config
	read, admin string
	who         string // this server, in the lease and the audit log
	building    chan struct{}
	lookups     chan struct{}
	cache       *lru
	ready       atomic.Bool

	mu         sync.Mutex
	repos      map[string]Repo
	live       map[string]*liveRepo
	plugins    Plugins
	pluginsTag string
	failed     map[string]string // repo -> its last sync error on this server
}

// New checks everything that can be wrong before the first request.
func New(ctx context.Context, opt Options, say io.Writer) (*Server, error) {
	cfg, err := readConfig(ctx, opt)
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	s := &Server{opt: opt, cfg: cfg, who: host + "-" + randHex(4), building: make(chan struct{}, 1),
		lookups: make(chan struct{}, 8*runtime.GOMAXPROCS(0)), cache: newLRU(int64(cfg.CacheMB) << 20),
		repos: map[string]Repo{}, live: map[string]*liveRepo{}, failed: map[string]string{}}
	if s.read, s.admin, err = s.tokens(say); err != nil {
		return nil, err
	}
	if opt.Bucket && cfg.syncs() {
		err := blob.CheckConditional(ctx, opt.Data)
		for try := 1; err != nil && !errors.Is(err, blob.ErrIgnores) && try < 5; try++ { // storage often starts along with the server
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(try) * time.Second):
			}
			err = blob.CheckConditional(ctx, opt.Data)
		}
		if err != nil {
			return nil, err
		}
	}
	// What an earlier run unpacked is not trusted: it may be half done.
	if err := os.RemoveAll(filepath.Join(opt.Cache, "live")); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(opt.Cache, 0o700); err != nil {
		return nil, err
	}
	return s, s.refresh(ctx)
}

func (s *Server) git() (GitSettings, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return merged(s.cfg, s.plugins)
}

// Listen is the address to serve on.
func (s *Server) Listen() string { return s.cfg.Listen }

// Run serves until ctx ends.
func (s *Server) Run(ctx context.Context, ln net.Listener, say io.Writer) error {
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10, BaseContext: func(net.Listener) context.Context { return ctx }}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); s.follow(ctx, say) }()
	if s.cfg.syncs() {
		wg.Add(1)
		go func() { defer wg.Done(); s.timer(ctx, say) }()
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(c)
	}()
	err := srv.Serve(ln)
	if ctx.Err() != nil {
		<-stopped
		wg.Wait()
		return nil
	}
	return err
}

const followEvery = 5 * time.Second

// follow keeps this server on the versions repos.json names. If the storage is
// away for a while, what is here keeps answering.
func (s *Server) follow(ctx context.Context, say io.Writer) {
	last := ""
	for {
		err := s.refresh(ctx)
		if err == nil {
			for _, id := range s.ids() {
				err = errors.Join(err, s.fetch(ctx, id))
			}
			s.ready.Store(true)
		}
		if ctx.Err() != nil {
			return
		}
		if msg := fmt.Sprint(err); err != nil && msg != last {
			fmt.Fprintln(say, msg)
			last = msg
		} else if err == nil {
			last = ""
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(followEvery):
		}
	}
}

func (s *Server) ids() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.repos))
	for id := range s.repos {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

func (s *Server) timer(ctx context.Context, say io.Writer) {
	defer s.releaseLease()
	var swept time.Time
	for {
		if s.lease(ctx) {
			for _, id := range s.ids() {
				if ctx.Err() != nil {
					return
				}
				before := s.repo(id).Pack
				err := s.build(ctx, id, "", false, io.Discard)
				if ctx.Err() != nil {
					return
				}
				s.note(id, err, say)
				if err == nil && s.repo(id).Pack != before {
					s.audit(ctx, "timer", "sync", id)
				}
			}
			if time.Since(swept) > time.Hour {
				if err := s.sweep(ctx); err != nil {
					fmt.Fprintln(say, err)
				}
				swept = time.Now()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.cfg.SyncEvery):
		}
	}
}

func (s *Server) repo(id string) Repo { s.mu.Lock(); defer s.mu.Unlock(); return s.repos[id] }

func (s *Server) note(id string, err error, say io.Writer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		delete(s.failed, id)
	} else if msg := err.Error(); s.failed[id] != msg {
		s.failed[id] = msg
		fmt.Fprintf(say, "%s: %s\n", id, msg)
	}
}

func (s *Server) audit(ctx context.Context, who, action, target string) {
	now := time.Now().UTC()
	line, _ := json.Marshal(map[string]string{"ts": now.Format(time.RFC3339), "actor": who, "action": action, "target": target, "server": s.who})
	key := fmt.Sprintf("audit/%s/%s-%d.ndjson", now.Format("2006-01-02"), s.who, now.UnixNano())
	s.opt.Data.Put(context.WithoutCancel(ctx), key, blob.Bytes(append(line, '\n')), blob.Cond{})
}

// ---- who may do what ----

type role int

const (
	nobody role = iota
	reader
	admin
)

func same(a, b string) bool {
	x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

func (s *Server) roleOf(token string) role {
	a, r := same(token, s.admin), same(token, s.read)
	switch {
	case a:
		return admin
	case r:
		return reader
	}
	return nobody
}

const (
	cookieName = "ctx_session"
	sessionFor = 12 * time.Hour
)

// A session is its role and end time, signed with that role's token. Every
// server with the same tokens accepts it, and changing a token ends it.
func (s *Server) seal(r role, until int64) string {
	key := s.read
	if r == admin {
		key = s.admin
	}
	body := fmt.Sprintf("%d.%d", r, until)
	m := hmac.New(sha256.New, []byte("session:"+key))
	m.Write([]byte(body))
	return body + "." + hex.EncodeToString(m.Sum(nil))
}

func (s *Server) session(r *http.Request) role {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nobody
	}
	p := strings.Split(c.Value, ".")
	if len(p) != 3 {
		return nobody
	}
	n, err1 := strconv.Atoi(p[0])
	until, err2 := strconv.ParseInt(p[1], 10, 64)
	who := role(n)
	if err1 != nil || err2 != nil || who != reader && who != admin || time.Now().Unix() > until || !same(c.Value, s.seal(who, until)) {
		return nobody
	}
	return who
}

func (s *Server) need(want role, h func(http.ResponseWriter, *http.Request, role)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var have role
		if t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			have = s.roleOf(t)
		} else if have = s.session(r); have != nobody && r.Method != "GET" && r.Header.Get("X-Ctx") != "1" {
			have = nobody // another site's form cannot set this header
		}
		switch {
		case have == nobody:
			fail(w, 401, "the token was not accepted")
		case have < want:
			fail(w, 403, "this needs the admin token")
		default:
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
			h(w, r, have)
		}
	}
}

func fail(w http.ResponseWriter, code int, msg string) {
	reply(w, code, map[string]string{"error": msg})
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func body(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(v) != nil {
		fail(w, 400, "the request was not understood; the server and the client may be different versions")
		return false
	}
	return true
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	ui, _ := fs.Sub(uiFS, "ui")
	mux.Handle("GET /", http.FileServerFS(ui)) // the empty page: it holds no data
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok\n") })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !s.ready.Load() {
			w.WriteHeader(503)
			io.WriteString(w, "fetching the graphs\n")
			return
		}
		io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("POST /v1/session", s.signIn)
	mux.HandleFunc("DELETE /v1/session", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /v1/lookup", s.need(reader, s.lookup))
	mux.HandleFunc("GET /v1/repos", s.need(reader, s.listRepos))
	mux.HandleFunc("POST /v1/repos/{do}", s.need(admin, s.manage))
	mux.HandleFunc("GET /v1/settings", s.need(admin, s.getSettings))
	mux.HandleFunc("PUT /v1/settings", s.need(admin, s.putSettings))
	mux.HandleFunc("POST /v1/settings/test", s.need(admin, s.testSettings))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Ctx-Version", version.Version)
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var q struct{ Token string }
	if !body(w, r, &q) {
		return
	}
	who := s.roleOf(strings.TrimSpace(q.Token))
	if who == nobody {
		fail(w, 401, "the token was not accepted")
		return
	}
	until := time.Now().Add(sessionFor)
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.seal(who, until.Unix()), Path: "/", Expires: until, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"})
	reply(w, 200, map[string]bool{"admin": who == admin})
}

// ---- lookups ----

// Ask and Answer are what the CLI and the server say to each other.
type Ask struct {
	Verb   string   `json:"verb"`
	Repo   string   `json:"repo"`
	Folder string   `json:"folder,omitempty"`
	Args   []string `json:"args"`
}

type Answer struct {
	Repo   string    `json:"repo"`
	Commit string    `json:"commit"`
	Branch string    `json:"branch,omitempty"`
	Built  time.Time `json:"built"`
	Out    string    `json:"out"`
	Err    string    `json:"err,omitempty"`
	Code   int       `json:"code"`
}

const maxAnswer = 16 << 20

type capped struct {
	b    []byte
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	if len(c.b)+len(p) > maxAnswer {
		c.over = true
		return 0, errors.New("the answer is too large")
	}
	c.b = append(c.b, p...)
	return len(p), nil
}

func (s *Server) lookup(w http.ResponseWriter, r *http.Request, _ role) {
	var q Ask
	if !body(w, r, &q) {
		return
	}
	flags := s.opt.Ops.Flags(q.Verb)
	if flags == nil {
		fail(w, 400, "that command is not answered by a server")
		return
	}
	for _, a := range q.Args {
		if n, _, _ := strings.Cut(strings.TrimPrefix(a, "--"), "="); strings.HasPrefix(a, "--") && !slices.Contains(flags, n) {
			fail(w, 400, fmt.Sprintf("--%.40s cannot be used with a server", n))
			return
		}
	}
	if q.Folder != "" && !filepath.IsLocal(filepath.FromSlash(q.Folder)) {
		fail(w, 400, "that is not a folder in the repo")
		return
	}
	id, _, err := s.find(q.Repo)
	if err != nil {
		fail(w, 404, err.Error())
		return
	}
	v, done, err := s.use(r.Context(), id)
	if err != nil {
		code := 503
		if errors.As(err, new(notHere)) {
			code = 404
		}
		fail(w, code, err.Error())
		return
	}
	defer done()
	key, _ := json.Marshal([]any{v.Pack, q.Verb, q.Folder, q.Args})
	if a, ok := s.cache.get(string(key)); ok {
		reply(w, 200, a)
		return
	}
	select {
	case s.lookups <- struct{}{}:
		defer func() { <-s.lookups }()
	case <-time.After(5 * time.Second):
		fail(w, 503, errBusy.Error())
		return
	case <-r.Context().Done():
		return
	}
	dir := filepath.Join(v.dir, "src", filepath.FromSlash(q.Folder))
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		fail(w, 404, fmt.Sprintf("%s has no folder %.200q at %.7s", id, q.Folder, v.Commit))
		return
	}
	var out, msg capped
	code, busy := s.opt.Ops.Lookup(r.Context(), q.Verb, q.Args, dir, filepath.Join(v.dir, "graph"), &out, &msg)
	switch {
	case busy:
		fail(w, 503, errBusy.Error())
		return
	case out.over || msg.over:
		fail(w, 413, "the answer is too large; ask for less")
		return
	}
	a := Answer{Repo: id, Commit: v.Commit, Branch: v.Branch, Built: v.Built, Out: string(out.b), Err: string(msg.b), Code: code}
	s.cache.put(string(key), a, int64(len(key)+len(a.Out)+len(a.Err)+300))
	reply(w, 200, a)
}

// lru keeps answers up to a number of bytes. A key names the exact pack, so an
// answer never outlives its graph, and a new binary starts with none.
type lru struct {
	mu    sync.Mutex
	max   int64
	size  int64
	order *list.List
	byKey map[string]*list.Element
}

type cached struct {
	key  string
	a    Answer
	size int64
}

func newLRU(max int64) *lru {
	return &lru{max: max, order: list.New(), byKey: map[string]*list.Element{}}
}

func (c *lru) get(key string) (Answer, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.byKey[key]
	if !ok {
		return Answer{}, false
	}
	c.order.MoveToFront(e)
	return e.Value.(*cached).a, true
}

func (c *lru) put(key string, a Answer, size int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.byKey[key]; ok || size > c.max/8 {
		return
	}
	c.byKey[key] = c.order.PushFront(&cached{key, a, size})
	for c.size += size; c.size > c.max; {
		e := c.order.Back()
		old := c.order.Remove(e).(*cached)
		delete(c.byKey, old.key)
		c.size -= old.size
	}
}

// ---- repos ----

// RepoLine is one row of the list of repos.
type RepoLine struct {
	ID     string    `json:"id"`
	Commit string    `json:"commit"`
	Branch string    `json:"branch,omitempty"`
	Built  time.Time `json:"built"`
	Bytes  int64     `json:"bytes"`
	Error  string    `json:"error,omitempty"`
}

func (s *Server) listRepos(w http.ResponseWriter, _ *http.Request, who role) {
	s.mu.Lock()
	out := make([]RepoLine, 0, len(s.repos))
	for id, r := range s.repos {
		out = append(out, RepoLine{id, r.Commit, r.Branch, r.Built, r.Bytes, s.failed[id]})
	}
	s.mu.Unlock()
	slices.SortFunc(out, func(a, b RepoLine) int { return strings.Compare(a.ID, b.ID) })
	reply(w, 200, map[string]any{"repos": out, "admin": who == admin, "syncs": s.cfg.syncs()})
}

// Progress is one line of a running onboard, sync or remove. The connection
// stays open until it ends, so it works with any number of servers behind one
// address.
type Progress struct {
	Say   string `json:"say,omitempty"`
	Error string `json:"error,omitempty"`
	Done  bool   `json:"done,omitempty"`
}

func (s *Server) manage(w http.ResponseWriter, r *http.Request, _ role) {
	var q struct{ Repo, Branch string }
	if !body(w, r, &q) {
		return
	}
	do, id := r.PathValue("do"), q.Repo
	switch do {
	case "onboard":
		if !s.cfg.syncs() {
			fail(w, 409, "this server only answers (sync: off); ask one that syncs")
			return
		}
	case "sync", "remove":
		if err := s.refresh(r.Context()); err != nil {
			fail(w, 503, err.Error())
			return
		}
		full, _, err := s.find(q.Repo)
		if err != nil {
			fail(w, 404, err.Error())
			return
		}
		id = full
	default:
		fail(w, 404, "unknown action")
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("X-Accel-Buffering", "no")
	http.NewResponseController(w).SetReadDeadline(time.Time{}) // a build may take minutes
	lines := make(chan Progress, 16)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		defer close(lines)
		var err error
		switch say := (sayer{ctx, lines}); do {
		case "remove":
			err = s.remove(ctx, id)
		default:
			err = s.build(ctx, id, q.Branch, do == "onboard", say)
			if s.repo(id).Pack != "" {
				s.note(id, err, io.Discard)
			}
		}
		if err == nil {
			s.audit(ctx, "admin", do, id)
			lines <- Progress{Done: true}
		} else {
			lines <- Progress{Error: err.Error()}
		}
	}()
	enc := json.NewEncoder(w)
	beat := time.NewTicker(10 * time.Second) // proxies close a silent connection
	defer beat.Stop()
	for {
		var err error
		select {
		case l, ok := <-lines:
			if !ok {
				return
			}
			err = enc.Encode(l)
		case <-beat.C:
			err = enc.Encode(Progress{})
		}
		if err == nil {
			err = http.NewResponseController(w).Flush()
		}
		if err != nil { // the client left: stop, and let the job end
			cancel()
			for range lines {
			}
			return
		}
	}
}

type sayer struct {
	ctx context.Context
	to  chan<- Progress
}

func (s sayer) Write(p []byte) (int, error) {
	select {
	case s.to <- Progress{Say: strings.TrimRight(string(p), "\n")}:
	case <-s.ctx.Done():
	}
	return len(p), nil
}

// ---- settings ----

func (s *Server) getSettings(w http.ResponseWriter, _ *http.Request, _ role) {
	s.mu.Lock()
	page := s.plugins.Git
	s.mu.Unlock()
	reply(w, 200, map[string]any{"git": page, "locked": GitSettings{Allow: s.cfg.Repos.Allow, Hosts: s.cfg.Git.Hosts}})
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request, _ role) {
	var q struct {
		Git GitSettings `json:"git"`
	}
	if !body(w, r, &q) {
		return
	}
	if err := q.Git.check(true); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if s.cfg.Repos.Allow != nil && len(q.Git.Allow) > 0 {
		fail(w, 409, "which repos are allowed is set in server.yaml and cannot be changed here")
		return
	}
	for h := range q.Git.Hosts {
		if _, ok := s.cfg.Git.Hosts[h]; ok {
			fail(w, 409, h+" is set in server.yaml and cannot be changed here")
			return
		}
	}
	data, err := yaml.Marshal(Plugins{Git: q.Git})
	if err != nil {
		fail(w, 500, "could not save")
		return
	}
	s.mu.Lock()
	tag := s.pluginsTag
	s.mu.Unlock()
	_, err = s.opt.Data.Put(r.Context(), pluginsFile, blob.Bytes(data), blob.Cond{IfTag: tag, IfAbsent: tag == ""})
	if errors.Is(err, blob.ErrChanged) {
		s.refresh(r.Context())
		fail(w, 409, "someone else changed the settings meanwhile; look at them again")
		return
	}
	if err == nil {
		err = s.refresh(r.Context())
	}
	if err != nil {
		fail(w, 503, err.Error())
		return
	}
	s.audit(r.Context(), "admin", "settings", "git")
	w.WriteHeader(204)
}

func (s *Server) testSettings(w http.ResponseWriter, r *http.Request, _ role) {
	var q struct{ Repo string }
	if !body(w, r, &q) {
		return
	}
	if g, _ := s.git(); !validID(q.Repo) || !g.allows(q.Repo) {
		fail(w, 400, "give a repo that is allowed here, for example github.com/acme/api")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	sha, err := s.remoteHead(ctx, q.Repo, "")
	if err != nil {
		fail(w, 502, err.Error())
		return
	}
	reply(w, 200, map[string]string{"commit": sha})
}

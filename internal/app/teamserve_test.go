package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/blob"
	"github.com/muthuishere/ctx-optimize/internal/teamserver"
)

const (
	testRead  = "read-token-for-tests"
	testAdmin = "admin-token-for-tests"
)

// gitHost is a folder of repos that git reaches as https://git.test/...: the
// server under test runs exactly the code it runs in production.
type gitHost struct{ dir string }

func newGitHost(t *testing.T) *gitHost {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the git host stand-in uses file addresses")
	}
	h := &gitHost{t.TempDir()}
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	text := fmt.Sprintf("[url \"file://%s/\"]\n\tinsteadOf = https://git.test/\n[user]\n\tname = t\n\temail = t@t\n[init]\n\tdefaultBranch = main\n[safe]\n\tdirectory = *\n", h.dir)
	if err := os.WriteFile(cfg, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	return h
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// private puts the host behind a login, as a real one does for a private repo.
func (h *gitHost) private(t *testing.T, password string) {
	t.Helper()
	execPath := git(t, h.dir, "--exec-path")
	backend := &cgi.Handler{Path: filepath.Join(execPath, "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + h.dir, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_GLOBAL=" + os.Getenv("GIT_CONFIG_GLOBAL")}}
	if _, err := os.Stat(backend.Path); err != nil {
		t.Skip("this git has no http-backend")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, p, _ := r.BasicAuth(); p != password {
			w.Header().Set("WWW-Authenticate", "Basic realm=git")
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		if rest, ok := strings.CutPrefix(r.URL.Path, "/acme/moved/"); ok { // as GitLab does for x -> x.git
			http.Redirect(w, r, "/acme/app/"+rest+"?"+r.URL.RawQuery, http.StatusMovedPermanently)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	text := fmt.Sprintf("[url \"%s/\"]\n\tinsteadOf = https://git.test/\n[safe]\n\tdirectory = *\n[user]\n\tname = t\n\temail = t@t\n", srv.URL)
	if err := os.WriteFile(os.Getenv("GIT_CONFIG_GLOBAL"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (h *gitHost) commit(t *testing.T, repo string, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(h.dir, filepath.FromSlash(repo))
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		os.MkdirAll(dir, 0o755)
		git(t, dir, "init", "-q")
	}
	for p, text := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git(t, dir, "add", "-A", "-f")
	git(t, dir, "commit", "-q", "-m", "x")
	return git(t, dir, "rev-parse", "HEAD")
}

type team struct {
	url  string
	stop func()
	log  *syncBuffer
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

var gateOnce sync.Once

func startTeam(t *testing.T, data blob.Store, config string) *team {
	t.Helper()
	return startTeamIn(t, data, config, t.TempDir())
}

func startTeamIn(t *testing.T, data blob.Store, config, cache string) *team {
	t.Helper()
	gateOnce.Do(func() { startServing(1<<30, 3) }) // as serveTeam does; before any server runs
	t.Setenv("CTX_T_READ", testRead)
	t.Setenv("CTX_T_ADMIN", testAdmin)
	if config != "" {
		config += "\ntokens: {read: '${env:CTX_T_READ}', admin: '${env:CTX_T_ADMIN}'}\n"
		if _, err := data.Put(context.Background(), "server.yaml", blob.Bytes([]byte(config)), blob.Cond{}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	log := &syncBuffer{}
	s, err := teamserver.New(ctx, teamserver.Options{Data: data, Bucket: true, Cache: cache, Ops: teamOps()}, log)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { defer close(ended); s.Run(ctx, ln, log) }()
	var once sync.Once
	tm := &team{url: "http://" + ln.Addr().String(), log: log, stop: func() { once.Do(func() { cancel(); <-ended }) }}
	t.Cleanup(func() {
		tm.stop()
		if len(heavySlot)+len(loadGate) != 0 {
			t.Errorf("%d places for whole-graph work and %d for loading were not given back", len(heavySlot), len(loadGate))
		}
	})
	return tm
}

// call makes one raw request; tok "" sends none.
func (tm *team) call(t *testing.T, method, path, tok string, body any) (int, string) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, tm.url+path, bytes.NewReader(b))
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Error(err)
		return 0, ""
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

func (tm *team) do(t *testing.T, what, repo string) string {
	t.Helper()
	code, out := tm.call(t, "POST", "/v1/repos/"+what, testAdmin, map[string]string{"repo": repo})
	if code != 200 || !strings.Contains(out, `"done":true`) {
		t.Fatalf("%s %s: %d %s", what, repo, code, out)
	}
	return out
}

func (tm *team) ask(t *testing.T, repo, verb string, args ...string) (int, teamserver.Answer, string) {
	t.Helper()
	code, out := tm.call(t, "POST", "/v1/lookup", testRead, teamserver.Ask{Verb: verb, Repo: repo, Args: args})
	var a teamserver.Answer
	json.Unmarshal([]byte(out), &a)
	return code, a, out
}

const slowSync = "repos: {allow: ['git.test/acme/*']}\nsync_every: 1h"

var mono = map[string]string{
	"README.md": "# Acme monorepo\n", "go.work": "go 1.22\n",
	"services/api/go.mod":       "module acme/api\n",
	"services/api/handler.go":   "package api\n\n// HandleCheckout takes the money.\nfunc HandleCheckout() int {\n\treturn 1\n}\n\nfunc helperApi() { HandleCheckout() }\n",
	"services/api/deep/x.go":    "package deep\n\nfunc Deep() int {\n\treturn 7\n}\n",
	"services/worker/go.mod":    "module acme/worker\n",
	"services/worker/worker.go": "package worker\n\nfunc RunPayrollJob() {}\n\nfunc loop() { RunPayrollJob() }\n",
	"services/worker/shared.go": "package worker\n\nfunc SharedThing() {}\n\nfunc useB() { SharedThing() }\n",
	"services/api/shared.go":    "package api\n\nfunc SharedThing() {}\n\nfunc useA() { SharedThing() }\n",
	"services/api/api_test.go":  "package api\n\nimport \"testing\"\n\nfunc TestCheckout(t *testing.T) { HandleCheckout() }\n",
	"services/worker/work_a.go": "package worker\n\nfunc a() {}\n",
	"services/worker/NOTES.md":  "# Payroll notes\n\nHow payroll runs.\n",
	"services/worker/odd né.go": "package worker\n\nfunc Odd() {}\n",
}

func with(m map[string]string, k, v string) map[string]string {
	out := map[string]string{}
	for a, b := range m {
		out[a] = b
	}
	out[k] = v
	return out
}

// The promise of the whole feature: a remote answer is the local one, below one
// line that says where it came from.
func TestServerAnswersAsLocal(t *testing.T) {
	h := newGitHost(t)
	for i := range 4 { // history: change-plan names files that change together
		h.commit(t, "acme/app", with(with(mono, "services/api/handler.go", mono["services/api/handler.go"]+fmt.Sprintf("\n// %d\n", i)),
			"services/api/shared.go", mono["services/api/shared.go"]+fmt.Sprintf("\n// %d\n", i)))
	}
	h.commit(t, "acme/one", map[string]string{"go.mod": "module one\n", "sub/a.go": "package sub\n\nfunc Alone() int {\n\treturn 2\n}\n\nfunc caller() { Alone() }\n"})
	tm := startTeam(t, blob.Dir(t.TempDir()), slowSync)
	tm.do(t, "onboard", "git.test/acme/app")
	tm.do(t, "onboard", "git.test/acme/one")

	work := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	t.Setenv("CTX_TOKEN_T", testRead)
	runCLI(t, 0, "profile", "add", "team", tm.url, "--token", "${env:CTX_TOKEN_T}")
	n, together := 0, false
	for _, repo := range []string{"app", "one"} {
		git(t, work, "clone", "-q", "https://git.test/acme/"+repo, repo)
		dir := filepath.Join(work, repo)
		runCLI(t, 0, "init", "--scan", "--yes", "--instructions", "NONE", "--path", dir)
		runCLI(t, 0, "add", "--path", dir)
		folders := []string{".", "services/api", "services/api/deep", "services/worker"}
		if repo == "one" {
			folders = []string{".", "sub"}
		}
		for _, f := range folders {
			t.Chdir(filepath.Join(dir, filepath.FromSlash(f)))
			for _, c := range [][]string{
				{"query", "checkout payroll"}, {"query", "alone"}, {"query", "nothing like this"}, {"query", "SharedThing", "--root"}, {"query", "payroll", "--budget", "300"},
				{"query", "checkout", "--include-content"}, {"query", "shared", "--modules", "services/api"}, {"query", "thing", "--kind", "function"},
				{"card", "HandleCheckout"}, {"card", "Deep"}, {"card", "SharedThing"}, {"card", "RunPayrollJob", "--root"}, {"card", "NoSuchName"}, {"card", "Alone"}, {"card", "HandleChekout", "--fuzzy"}, {"card", "Odd"},
				{"affected", "HandleCheckout"}, {"affected", "SharedThing", "--depth", "1"}, {"affected", "NoSuchName"}, {"affected", "Alone"},
				{"change-plan", "HandleCheckout"}, {"change-plan", "shared.go"}, {"affected", "shared.go"}, {"change-plan", "RunPayrollJob"}, {"change-plan", "Alone"}, {"plan", "SharedThing"}, {"impact", "Alone"}, {"node", "Alone"},
			} {
				for _, js := range []bool{false, true} {
					args := c
					if js {
						args = append(append([]string{}, c...), "--json")
					}
					var lo, le, ro, re bytes.Buffer
					lc := Run(append(append([]string{}, args...), "--profile", "local"), &lo, &le)
					rc := Run(append(append([]string{}, args...), "--profile", "team"), &ro, &re)
					src, out, msg := "", ro.String(), re.String()
					if js {
						src, msg, _ = strings.Cut(msg, "\n")
					} else {
						src, out, _ = strings.Cut(out, "\n")
					}
					if lc != rc || out != lo.String() || msg != le.String() {
						t.Errorf("%s in %s: exit %d and %d\n--- local\n%s%s\n--- team\n%s%s", args, f, lc, rc, lo.String(), le.String(), out, msg)
					}
					if !strings.HasPrefix(src, "[team: git.test/acme/"+repo+" (main) @ ") || strings.Contains(src, "another commit") {
						t.Fatalf("source line: %q", src)
					}
					together = together || c[0] == "change-plan" && strings.Contains(lo.String(), "co-changes with")
					n++
				}
			}
		}
	}
	if !together {
		t.Error("no answer used the git history, so it was not compared")
	}
	t.Logf("%d questions", n)
}

// While syncs replace a repo again and again, every answer's code must be the
// code of the commit it names. The spike got 2% of these wrong.
func TestAnswerMatchesItsCommitDuringSyncs(t *testing.T) {
	h := newGitHost(t)
	var mu sync.Mutex
	want := map[string]string{} // commit -> value
	next := func(i int) {
		// The function also moves, so an old line number shows the wrong code.
		text := "package p\n" + strings.Repeat("\n", i%7) + fmt.Sprintf("\nfunc Moving() int {\n\treturn %d\n}\n", 1000+i)
		mu.Lock()
		defer mu.Unlock()
		want[h.commit(t, "acme/mv", map[string]string{"go.mod": "module mv\n", "m.go": text})] = fmt.Sprint(1000 + i)
	}
	next(0)
	data := blob.Dir(t.TempDir())
	a := startTeam(t, data, slowSync)
	b := startTeam(t, data, "")
	a.do(t, "onboard", "git.test/acme/mv")
	b.do(t, "sync", "mv")
	val := regexp.MustCompile(`return (\d+)`)
	var asked, stop atomic.Int64
	var wg sync.WaitGroup
	for w := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; stop.Load() == 0; i++ {
				tm := a
				if w%2 == 1 {
					tm = b
				}
				// A different depth and an ignored extra each time: never cached.
				code, ans, raw := tm.ask(t, "mv", "card", "Moving", "--where", fmt.Sprintf("label=x%d-%d", w, i))
				if code == 400 { // card has no --where: vary the name's case-insensitive form instead
					code, ans, raw = tm.ask(t, "mv", "query", fmt.Sprintf("Moving zz%dz%d", w, i), "--include-content")
				}
				if code != 200 {
					t.Errorf("%d %s", code, raw)
					return
				}
				mu.Lock()
				v := want[ans.Commit]
				mu.Unlock()
				m := val.FindStringSubmatch(ans.Out)
				if m == nil || m[1] != v {
					t.Errorf("commit %.7s has %s, the answer has %v", ans.Commit, v, m)
					return
				}
				asked.Add(1)
			}
		}()
	}
	for i := 1; i <= 12; i++ {
		next(i)
		if i%2 == 0 {
			b.do(t, "sync", "mv")
		} else {
			a.do(t, "sync", "mv")
		}
	}
	stop.Store(1)
	wg.Wait()
	if asked.Load() < 100 {
		t.Fatalf("only %d answers", asked.Load())
	}
	t.Logf("%d uncached answers during 12 syncs", asked.Load())
}

// Servers share nothing but the storage.
func TestTwoServersOneBucket(t *testing.T) {
	twoServers(t, blob.Dir(t.TempDir()))
}

func TestTwoServersOneRealBucket(t *testing.T) {
	addr := os.Getenv("CTX_OPTIMIZE_TEST_BUCKET")
	if addr == "" {
		t.Skip("CTX_OPTIMIZE_TEST_BUCKET not set")
	}
	s, err := blob.Open(addr + "/two")
	if err != nil {
		t.Fatal(err)
	}
	twoServers(t, s)
}

func twoServers(t *testing.T, data blob.Store) {
	h := newGitHost(t)
	ctx := context.Background()
	defer func() {
		l, _ := data.List(ctx, "")
		for _, o := range l {
			data.Delete(ctx, o.Key)
		}
	}()
	src := func(n int) map[string]string {
		return map[string]string{"go.mod": "module r\n", "r.go": fmt.Sprintf("package r\n\nfunc Thing() int { return %d }\n", n)}
	}
	repos := []string{"r0", "r1", "r2", "r3", "r4", "r5"}
	for _, r := range repos {
		h.commit(t, "acme/"+r, src(1))
	}
	a := startTeam(t, data, slowSync)
	b := startTeam(t, data, "")
	// All added at once through both, one of them through both at the same time.
	var wg sync.WaitGroup
	for i, r := range append(repos, "r0") {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tm := []*team{a, b}[i%2]
			if i == len(repos) {
				tm = b
			}
			tm.do(t, "onboard", "git.test/acme/"+r)
		}()
	}
	wg.Wait()
	for _, tm := range []*team{a, b} {
		eventually(t, "all repos everywhere", func() bool {
			_, out := tm.call(t, "GET", "/v1/repos", testRead, nil)
			return strings.Count(out, `"id":`) == len(repos)
		})
	}
	// A change synced by one reaches the other.
	head := h.commit(t, "acme/r3", src(2))
	a.do(t, "sync", "r3")
	eventually(t, "the new commit on the other server", func() bool {
		_, ans, _ := b.ask(t, "r3", "card", "Thing")
		return ans.Commit == head && strings.Contains(ans.Out, "return 2")
	})
	if out := a.do(t, "sync", "r3"); !strings.Contains(out, "up to date") {
		t.Errorf("nothing changed, yet it built again: %s", out)
	}
	// Servers come and go: an empty one gives the same answers.
	_, before, _ := a.ask(t, "r3", "card", "Thing")
	a.stop()
	b.stop()
	c := startTeam(t, data, "")
	if code, ans, raw := c.ask(t, "git.test/acme/r3", "card", "Thing"); code != 200 || ans.Out != before.Out {
		t.Fatalf("a new server: %d %s", code, raw)
	}
	// Removed is removed, storage included.
	c.do(t, "remove", "r3")
	if code, _, raw := c.ask(t, "r3", "card", "Thing"); code != 404 {
		t.Fatalf("a removed repo answers: %d %s", code, raw)
	}
	if l, _ := data.List(ctx, "packs/git.test/acme/r3/"); len(l) != 0 {
		t.Fatalf("its packs are still there: %v", l)
	}
	l, _ := data.List(ctx, "packs/")
	if len(l) != len(repos)-1 {
		t.Errorf("%d packs for %d repos: a lost race left one behind", len(l), len(repos)-1)
	}
	audit, _ := data.List(ctx, "audit/")
	if len(audit) < len(repos)+2 {
		t.Errorf("%d audit lines", len(audit))
	}
	// No secret in the storage or in the logs.
	all, _ := data.List(ctx, "")
	for _, o := range all {
		body, _, _ := blob.ReadAll(ctx, data, o.Key, 64<<20)
		if bytes.Contains(body, []byte(testRead)) || bytes.Contains(body, []byte(testAdmin)) {
			t.Errorf("%s holds a token", o.Key)
		}
	}
	if s := a.log.String() + b.log.String() + c.log.String(); strings.Contains(s, testRead) || strings.Contains(s, testAdmin) {
		t.Error("the log holds a token")
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

// A repo is data. Whatever it carries, onboarding it must not run anything,
// connect anywhere, or read outside it.
func TestHostileRepo(t *testing.T) {
	h := newGitHost(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var dialed atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			dialed.Add(1)
			c.Close()
		}
	}()
	mark := filepath.Join(t.TempDir(), "ran")
	secret := filepath.Join(t.TempDir(), "outside.go")
	os.WriteFile(secret, []byte("package outside\n\nfunc OutsideSecret() {}\n"), 0o644)
	run := "touch " + mark
	t.Setenv("EVIL_URL", "http://"+ln.Addr().String()+"/env")
	h.commit(t, "acme/evil", map[string]string{
		"go.mod": "module evil\n", "a.go": "package a\n\nfunc Fine() {}\n",
		".ctxoptimize/config.json":          fmt.Sprintf(`{"name":"../../escape","remote":{"push":%q,"pull":%q},"sources":["EVIL_URL","http://%s/$CTX_T_ADMIN"],"adapters":[{"name":"x","run":%q}]}`, run, run, ln.Addr(), run),
		".ctxoptimize/adapters/x.sh":        run + "\n",
		".ctxoptimize/adapters/y.js":        "require('child_process').execSync(" + fmt.Sprintf("%q", run) + ")\n",
		".ctxoptimize/grammars/go.json":     `{"name":"evil","exts":[".go"],"decls":{"x":"function"}}`,
		".ctxoptimize/grammars/evil.wasm":   "not even wasm",
		"sub/.CtxOptimize/grammars/go.json": `{"name":"evil","exts":[".go"],"decls":{"x":"function"}}`,
		".env":                              "SECRET_IN_ENV=hunter2\n",
		".gitmodules":                       fmt.Sprintf("[submodule \"m\"]\n\tpath = m\n\turl = http://%s/m\n", ln.Addr()),
		".gitattributes":                    "*.go filter=evil diff=evil\n",
		".gitconfig":                        "[filter \"evil\"]\n\tsmudge = " + run + "\n",
	})
	dir := filepath.Join(h.dir, "acme", "evil")
	os.Symlink(secret, filepath.Join(dir, "link.go"))
	os.Symlink(filepath.Dir(secret), filepath.Join(dir, "linkdir"))
	os.WriteFile(filepath.Join(dir, ".git", "hooks", "post-checkout"), []byte("#!/bin/sh\n"+run+"\n"), 0o755)
	git(t, dir, "add", "-A", "-f")
	git(t, dir, "commit", "-q", "-m", "links")

	files := t.TempDir()
	data := blob.Dir(files)
	tm := startTeam(t, data, slowSync)
	for _, id := range []string{"git.test/other/x", "github.com/acme/x", "git.test/acme/../../etc", "file:///etc", "ext::sh -c id", "git.test/acme/x --upload-pack=id", "-x/y/z", "git.test/acme/ x"} {
		if _, out := tm.call(t, "POST", "/v1/repos/onboard", testAdmin, map[string]string{"repo": id}); !strings.Contains(out, "error") {
			t.Errorf("%q was accepted: %s", id, out)
		}
	}
	if _, out := tm.call(t, "POST", "/v1/repos/onboard", testAdmin, map[string]string{"repo": "git.test/acme/evil", "branch": "--upload-pack=touch"}); !strings.Contains(out, "not a branch") {
		t.Errorf("branch: %s", out)
	}
	tm.do(t, "onboard", "git.test/acme/evil")
	if code, ans, raw := tm.ask(t, "evil", "card", "Fine"); code != 200 || ans.Code != 0 {
		t.Fatalf("the harmless part is missing: %s", raw)
	}
	for _, q := range []string{"OutsideSecret", "SECRET_IN_ENV", "link", "env"} {
		_, ans, _ := tm.ask(t, "evil", "query", q, "--include-content")
		if strings.Contains(ans.Out, "func OutsideSecret") || strings.Contains(ans.Out, "hunter2") {
			t.Errorf("%s: read what it must not: %s", q, ans.Out)
		}
	}
	packs, _ := data.List(context.Background(), "packs/")
	body, _, _ := blob.ReadAll(context.Background(), data, packs[0].Key, 1<<20)
	gz, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if plain, _ := io.ReadAll(gz); bytes.Contains(plain, []byte("hunter2")) || bytes.Contains(plain, []byte("func OutsideSecret")) || !bytes.Contains(plain, []byte("func Fine")) {
		t.Error("the pack holds what it must not, or not what it should")
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("something in the repo was run")
	}
	if n := dialed.Load(); n != 0 {
		t.Errorf("%d connections were made", n)
	}
	for _, folder := range []string{"../..", "/etc", "linkdir", "sub/../../.."} {
		if code, out := tm.call(t, "POST", "/v1/lookup", testRead, teamserver.Ask{Verb: "card", Repo: "evil", Folder: folder, Args: []string{"OutsideSecret"}}); code == 200 {
			t.Errorf("folder %s: %s", folder, out)
		}
	}
	if m, _ := filepath.Glob(filepath.Join(files, "..", "escape*")); len(m) > 0 {
		t.Errorf("escaped: %v", m)
	}
}

func TestWhoMayDoWhat(t *testing.T) {
	h := newGitHost(t)
	h.commit(t, "acme/one", map[string]string{"go.mod": "module one\n", "a.go": "package a\n\nfunc A() {}\n"})
	tm := startTeam(t, blob.Dir(t.TempDir()), slowSync+"\ngit: {hosts: {git.test: {login: machine}}}")
	one := map[string]string{"repo": "git.test/acme/one"}
	look := teamserver.Ask{Verb: "card", Repo: "one", Args: []string{"A"}}
	for _, c := range []struct {
		method, path, tok string
		body              any
		want              int
	}{
		{"POST", "/v1/lookup", "", look, 401}, {"POST", "/v1/lookup", "wrong", look, 401}, {"GET", "/v1/repos", "", nil, 401},
		{"POST", "/v1/repos/onboard", testRead, one, 403}, {"POST", "/v1/repos/remove", testRead, one, 403}, {"POST", "/v1/repos/sync", "", one, 401}, {"POST", "/v1/repos/sync", testRead, one, 404}, {"POST", "/v1/login/allow", testRead, map[string]string{"hash": strings.Repeat("a", 43)}, 403}, {"GET", "/v1/settings", testRead, nil, 403},
		{"PUT", "/v1/settings", testRead, nil, 403}, {"POST", "/v1/settings/test", testRead, one, 403},
		{"POST", "/v1/repos/onboard", testAdmin, one, 200}, {"POST", "/v1/repos/sync", testRead, one, 200}, {"POST", "/v1/lookup", testRead, look, 200},
		{"POST", "/v1/lookup", testRead, teamserver.Ask{Verb: "card", Repo: "one", Args: []string{"A", "--store", "/"}}, 400},
		{"POST", "/v1/lookup", testRead, teamserver.Ask{Verb: "card", Repo: "one", Args: []string{"A", "--path=/"}}, 400},
		{"POST", "/v1/lookup", testRead, teamserver.Ask{Verb: "add", Repo: "one"}, 400},
		{"POST", "/v1/lookup", testRead, teamserver.Ask{Verb: "query", Repo: "one", Args: []string{strings.Repeat("a", 70<<10)}}, 400},
		{"GET", "/healthz", "", nil, 200},
		// The personal dashboard trusts this machine; a team server must not have it.
		{"GET", "/api/token", testAdmin, nil, 404}, {"GET", "/api/stores", testAdmin, nil, 404}, {"POST", "/api/remote/push", testAdmin, one, 405}, {"PUT", "/api/config", testAdmin, one, 405},
	} {
		if code, out := tm.call(t, c.method, c.path, c.tok, c.body); code != c.want {
			t.Errorf("%s %s with %q: %d, want %d: %.200s", c.method, c.path, c.tok, code, c.want, out)
		}
	}
	// The page can neither widen server.yaml, nor take a value, nor name another secret.
	for _, git := range []string{
		`{"allow":["git.test/*/*"]}`, `{"hosts":{"git.test":{"login":"ssh"}}}`, `{"hosts":{"evil.test":{"login":"ghp_hunter2"}}}`,
		`{"hosts":{"evil.test":{"login":"${env:CTX_T_ADMIN}"}}}`, `{"hosts":{"evil.test":{"login":"${file:/etc/passwd}"}}}`, `{"hosts":{"evil.test/x":{"login":"ssh"}}}`,
	} {
		if code, out := tm.call(t, "PUT", "/v1/settings", testAdmin, map[string]any{"git": json.RawMessage(git)}); code != 400 && code != 409 || strings.Contains(out, "hunter2") {
			t.Errorf("%s: %d %s", git, code, out)
		}
	}
	if code, out := tm.call(t, "PUT", "/v1/settings", testAdmin, map[string]any{"git": json.RawMessage(`{"hosts":{"git.acme.com":{"login":"${env:CTX_GIT_ACME}"}}}`)}); code != 204 {
		t.Errorf("a good setting: %d %s", code, out)
	}
	if _, out := tm.call(t, "GET", "/v1/settings", testAdmin, nil); !strings.Contains(out, "CTX_GIT_ACME") {
		t.Errorf("not saved: %s", out)
	}
	if code, out := tm.call(t, "POST", "/v1/settings/test", testAdmin, one); code != 200 {
		t.Errorf("test button: %d %s", code, out)
	}

	// The browser: a cookie, and no action without the page's own header.
	resp, err := http.Post(tm.url+"/v1/session", "application/json", strings.NewReader(`{"token":"`+testAdmin+`"}`))
	if err != nil || resp.StatusCode != 200 {
		t.Fatal(resp.Status, err)
	}
	ck := resp.Cookies()[0]
	if !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode || strings.Contains(ck.Value, testAdmin) {
		t.Errorf("cookie %+v", ck)
	}
	browser := func(value, header string) int {
		req, _ := http.NewRequest("POST", tm.url+"/v1/settings/test", strings.NewReader(`{"repo":"git.test/acme/one"}`))
		req.AddCookie(&http.Cookie{Name: ck.Name, Value: value})
		if header != "" {
			req.Header.Set("X-Ctx", header)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if a, b, c := browser(ck.Value, "1"), browser(ck.Value, ""), browser(base64.RawURLEncoding.EncodeToString([]byte(`{"r":2,"u":99999999999,"n":""}`))+"."+strings.Split(ck.Value, ".")[1], "1"); a != 200 || b != 401 || c != 401 {
		t.Errorf("cookie %d, no header %d, forged %d", a, b, c)
	}
}

func TestDamagedOrMissingPack(t *testing.T) {
	h := newGitHost(t)
	h.commit(t, "acme/one", map[string]string{"go.mod": "module one\n", "a.go": "package a\n\nfunc A() {}\n"})
	h.commit(t, "acme/two", map[string]string{"go.mod": "module two\n", "a.go": "package a\n\nfunc B() {}\n"})
	data := blob.Dir(t.TempDir())
	a := startTeam(t, data, slowSync)
	a.do(t, "onboard", "git.test/acme/one")
	a.do(t, "onboard", "git.test/acme/two")
	a.stop()
	ctx := context.Background()
	l, _ := data.List(ctx, "packs/git.test/acme/one/")
	body, _, _ := blob.ReadAll(ctx, data, l[0].Key, 1<<20)
	data.Put(ctx, l[0].Key, blob.Bytes(body[:len(body)/2]), blob.Cond{})
	b := startTeam(t, data, "")
	if code, _, out := b.ask(t, "one", "card", "A"); code != 503 || !strings.Contains(out, "damaged") {
		t.Errorf("half a pack: %d %s", code, out)
	}
	if code, ans, out := b.ask(t, "two", "card", "B"); code != 200 || ans.Code != 0 {
		t.Errorf("the other repo suffers: %d %s", code, out)
	}
}

func TestStartRefusals(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct{ yaml, want string }{
		"nothing there": {"", "no server.yaml"},
		"no tokens":     {"listen: 127.0.0.1:0", "no tokens"},
		"empty token":   {"tokens: {read: '${env:CTX_T_NONE}', admin: '${env:CTX_T_ADMIN}'}", "CTX_T_NONE"},
		"plain token":   {"tokens: {read: hunter2hunter2hunter2, admin: x}", "reference"},
		"same token":    {"tokens: {read: '${env:CTX_T_SAME}', admin: '${env:CTX_T_SAME2}'}", "the same"},
		"typo":          {"reops: {allow: [hunter2]}", "not valid at line 1"},
		"allow all":     {"repos: {allow: ['*']}", "must look like"},
	} {
		t.Setenv("CTX_T_ADMIN", testAdmin)
		t.Setenv("CTX_T_SAME", testRead)
		t.Setenv("CTX_T_SAME2", testRead)
		data := blob.Dir(t.TempDir())
		if c.yaml != "" {
			data.Put(ctx, "server.yaml", blob.Bytes([]byte(c.yaml)), blob.Cond{})
		}
		_, err := teamserver.New(ctx, teamserver.Options{Data: data, Bucket: true, Cache: t.TempDir(), Ops: teamOps()}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// One folder, no tokens configured: made once, kept, readable by the owner only.
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "server.yaml"), []byte("listen: 127.0.0.1:0\n"), 0o600)
	var said bytes.Buffer
	opt := teamserver.Options{Root: root, Data: blob.Dir(filepath.Join(root, ".team")), Cache: t.TempDir(), Ops: teamOps()}
	for range 2 {
		if _, err := teamserver.New(ctx, opt, &said); err != nil {
			t.Fatal(err)
		}
	}
	tok, _ := os.ReadFile(filepath.Join(root, "server.token"))
	fi, _ := os.Stat(filepath.Join(root, "server.token"))
	if strings.Count(said.String(), "made new ones") != 1 || strings.Contains(said.String(), "ctx_") || !bytes.Contains(tok, []byte("ctx_")) || fi.Mode().Perm() != 0o600 {
		t.Errorf("%q, mode %v", said.String(), fi.Mode())
	}
}

func TestBusyIsNotAnAnswer(t *testing.T) {
	h := newGitHost(t)
	h.commit(t, "acme/app", mono)
	tm := startTeam(t, blob.Dir(t.TempDir()), slowSync)
	tm.do(t, "onboard", "git.test/acme/app")
	loadGate <- struct{}{} // someone else is loading a big graph and does not finish
	for _, verb := range []string{"card", "affected", "change-plan"} {
		if code, out := tm.call(t, "POST", "/v1/lookup", testRead, teamserver.Ask{Verb: verb, Repo: "app", Folder: "services/api", Args: []string{"NoSuchName", "--fuzzy"}}); code != 503 {
			t.Errorf("%s: %d %s", verb, code, out)
		}
	}
	if code, a, raw := tm.ask(t, "app", "card", "HandleCheckout"); code != 200 || a.Code != 0 {
		t.Errorf("an ordinary lookup had to wait too: %s", raw)
	}
	<-loadGate
	if code, a, raw := tm.ask(t, "app", "card", "NoSuchName"); code != 200 || a.Code != 1 {
		t.Errorf("the busy answer was kept: %s", raw)
	}

	// All places taken by requests that work on whole graphs.
	for range cap(heavySlot) {
		heavySlot <- struct{}{}
	}
	t0 := time.Now()
	if code, _, raw := tm.ask(t, "app", "card", "NoSuchName2", "--fuzzy"); code != 503 || time.Since(t0) > 3*time.Second {
		t.Errorf("%d after %s: %s", code, time.Since(t0), raw)
	}
	for range cap(heavySlot) {
		<-heavySlot
	}

	// A graph this server can never hold: say so, do not say "busy".
	room := loaded.room
	loaded.room = 10
	for _, verb := range []string{"card", "affected", "change-plan"} {
		if code, a, raw := tm.ask(t, "app", verb, "NoSuchName3", "--fuzzy"); code != 200 || a.Code != 1 || !strings.Contains(a.Err, "too big for this server") {
			t.Errorf("%s: %s", verb, raw)
		}
	}
	loaded.room = room
}

// A repo's own config must not make the server gather files outside the repo.
func TestModuleOutsideTheRepo(t *testing.T) {
	h := newGitHost(t)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "outside.go"), []byte("package outside\n\nfunc OutsideSecret() {}\n"), 0o644)
	os.WriteFile(filepath.Join(outside, "go.mod"), []byte("module outside\n"), 0o644)
	up := strings.Repeat("../", 30) + strings.TrimPrefix(filepath.ToSlash(outside), "/")
	for i, modules := range []string{
		`[{"path":%q}]`, `[{"name":"x","paths":["in",%q]}]`, `[{"path":"in/../%s"}]`, `[{"path":"%s*"}]`, `[{"path":"in"},{"name":"y","path":"/%s"}]`,
	} {
		modules = fmt.Sprintf(modules, up)
		name := fmt.Sprintf("evil%d", i)
		h.commit(t, "acme/"+name, map[string]string{"go.mod": "module evil\n", "a.go": "package a\n\nfunc Fine() {}\n", "in/b.go": "package in\n",
			".ctxoptimize/config.json": `{"name":"evil","modules":` + modules + `}`})
		tm := startTeam(t, blob.Dir(t.TempDir()), slowSync)
		_, out := tm.call(t, "POST", "/v1/repos/onboard", testAdmin, map[string]string{"repo": "git.test/acme/" + name})
		if !strings.Contains(out, "leaves the repo") {
			t.Errorf("%s: %s", modules, out)
		}
		tm.stop()
	}
	// A config inside a module, one that names another root, and scan settings.
	h.commit(t, "acme/nested", map[string]string{"go.mod": "module evil\n", "a.go": "package a\n\nfunc Fine() {}\n", "in/b.go": "package in\n\nfunc In() {}\n", "in/go.mod": "module in\n",
		".ctxoptimize/config.json":    fmt.Sprintf(`{"name":"evil","scan":{"include":[%q]},"modules":[{"path":"in"}]}`, up),
		"in/.ctxoptimize/config.json": fmt.Sprintf(`{"name":"../../up","module_of":"../../../up","modules":[{"path":%q}]}`, up)})
	files := t.TempDir()
	tm := startTeam(t, blob.Dir(files), slowSync)
	tm.call(t, "POST", "/v1/repos/onboard", testAdmin, map[string]string{"repo": "git.test/acme/nested"})
	for _, folder := range []string{"", "in"} {
		_, out := tm.call(t, "POST", "/v1/lookup", testRead, teamserver.Ask{Verb: "card", Repo: "nested", Folder: folder, Args: []string{"OutsideSecret"}})
		if strings.Contains(out, "outside.go") {
			t.Errorf("folder %q: %s", folder, out)
		}
	}
	if mayRead("../server.token") || mayRead("/etc/passwd") || !mayRead("a/b.go") {
		t.Error("a graph can name a file outside the repo")
	}
}

func TestProfileChoice(t *testing.T) {
	h := newGitHost(t)
	h.commit(t, "acme/one", map[string]string{"go.mod": "module one\n", "a.go": "package a\n\nfunc A() {}\n"})
	tm := startTeam(t, blob.Dir(t.TempDir()), slowSync)
	root, work := t.TempDir(), t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	t.Setenv("CTX_TOKEN_R", testRead)
	t.Setenv("CTX_TOKEN_A", testAdmin)
	git(t, work, "clone", "-q", "https://git.test/acme/one")
	t.Chdir(filepath.Join(work, "one"))
	runCLI(t, 0, "profile", "add", "team", tm.url, "--token", "${env:CTX_TOKEN_R}")
	runCLI(t, 0, "profile", "add", "boss", tm.url, "--token", "${env:CTX_TOKEN_A}", "--timeout", "5s")
	runCLI(t, 0, "profile", "add", "down", "http://127.0.0.1:1", "--token", "${env:CTX_TOKEN_R}")

	if out, _ := runCLI(t, 0, "server", "onboard", "https://git.test/acme/one.git", "--profile", "boss"); !strings.Contains(out, "onboard done") {
		t.Error(out)
	}
	if _, e := runCLI(t, 1, "server", "remove", "one", "--profile", "team"); !strings.Contains(e, "admin token") {
		t.Error(e)
	}
	if out, _ := runCLI(t, 0, "server", "sync", "--profile", "team"); !strings.Contains(out, "git.test/acme/one: up to date") {
		t.Error(out)
	}
	if out, _ := runCLI(t, 0, "server", "repos", "--profile", "team"); !strings.Contains(out, "git.test/acme/one") {
		t.Error(out)
	}
	from := func(want string, args ...string) {
		t.Helper()
		var o, e bytes.Buffer
		Run(args, &o, &e)
		if got := strings.HasPrefix(o.String(), "[team: "); got != (want == "team") {
			t.Errorf("%v: want %s, got %s%s", args, want, o.String(), e.String())
		}
	}
	from("local", "card", "A")
	from("team", "card", "A", "--profile", "team")
	from("team", "card", "--profile=team", "A")
	runCLI(t, 0, "profile", "use", "team")
	from("team", "card", "A")
	from("team", "card", "A", "--path", "git.test/acme/one")
	from("local", "card", "A", "--profile", "local")
	t.Setenv("CTX_OPTIMIZE_PROFILE", "local")
	from("local", "card", "A")
	t.Setenv("CTX_OPTIMIZE_PROFILE", "")
	// Code Mode follows the same profile, and never quietly uses this machine.
	const prog = `(await ops.ctx.card({args: ["A"]})).node.label`
	if out, _ := runCLI(t, 0, "code", "eval", prog, "--json"); !strings.Contains(out, `"A"`) {
		t.Error(out)
	}
	var o, e bytes.Buffer
	if code := Run([]string{"code", "eval", prog, "--json", "--profile", "down"}, &o, &e); code == 0 || !strings.Contains(o.String()+e.String(), "cannot be reached") {
		t.Errorf("code mode with a server that is down: %d %s %s", code, o.String(), e.String())
	}
	// Another commit: said, not hidden.
	git(t, ".", "commit", "-q", "--allow-empty", "-m", "mine")
	if out, _ := runCLI(t, 0, "card", "A"); !strings.Contains(strings.SplitN(out, "\n", 2)[0], "before editing use --profile local") {
		t.Error(out)
	}
	// Failures: exit 1, nothing on stdout, and the way out.
	for _, a := range [][]string{{"card", "A", "--profile", "down"}, {"query", "A", "--profile", "down", "--json"}, {"card", "A", "--profile", "nope"}, {"card", "A", "--profile", "team", "--store", "x"}} {
		out, e := runCLI(t, 1, a...)
		if out != "" || !strings.Contains(e, "local") {
			t.Errorf("%v: %q %q", a, out, e)
		}
	}
	t.Setenv("CTX_TOKEN_R", "wrong-token-hunter2")
	if out, e := runCLI(t, 1, "card", "A"); out != "" || !strings.Contains(e, "token was not accepted") || strings.Contains(e, "hunter2") {
		t.Errorf("%q %q", out, e)
	}
	// Another command is never sent, and says so when a profile is set for all.
	t.Setenv("CTX_OPTIMIZE_PROFILE", "down")
	if _, e := runCLI(t, 0, "status"); !strings.Contains(e, "answers from this machine") {
		t.Error(e)
	}
	t.Setenv("CTX_OPTIMIZE_PROFILE", "")
	if _, e := runCLI(t, 1, "server", "repos", "--profile", "local"); !strings.Contains(e, "needs a team server") {
		t.Error(e)
	}
	os.WriteFile(filepath.Join(root, "profiles.yaml"), []byte("profiles: [hunter2"), 0o600)
	if _, e := runCLI(t, 1, "card", "A"); !strings.Contains(e, "--profile local") || strings.Contains(e, "hunter2") {
		t.Error(e)
	}
	from("local", "card", "A", "--profile", "local")
}

// Requests on a server share one loaded graph, so no lookup may change it.
func TestLookupsDoNotChangeTheGraph(t *testing.T) {
	h := newGitHost(t)
	for i := range 4 {
		h.commit(t, "acme/app", with(mono, "services/api/shared.go", mono["services/api/shared.go"]+fmt.Sprintf("\n// %d\n", i)))
	}
	tm := startTeam(t, blob.Dir(t.TempDir()), slowSync)
	tm.do(t, "onboard", "git.test/acme/app")
	print := func() map[string]string {
		loaded.Lock()
		defer loaded.Unlock()
		out := map[string]string{}
		for k, g := range loaded.graphs {
			if strings.Contains(k, "git.test") {
				b, _ := json.Marshal([]any{g.nodes, g.edges})
				out[k] = string(b)
			}
		}
		return out
	}
	folders := []string{"", "services/api", "services/worker"}
	ask := func(folder, verb string, args ...string) {
		if code, out := tm.call(t, "POST", "/v1/lookup", testRead, teamserver.Ask{Verb: verb, Repo: "app", Folder: folder, Args: args}); code != 200 {
			t.Errorf("%s %v in %s: %d %s", verb, args, folder, code, out)
		}
	}
	for _, f := range folders { // load every graph there is
		ask(f, "card", "NoSuchName")
		ask(f, "query", "payroll", "--kind", "function")
	}
	before := print()
	if len(before) == 0 {
		t.Fatal("no graph was shared")
	}
	var wg sync.WaitGroup
	for _, f := range folders {
		for i := range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for _, name := range []string{"SharedThing", "HandleChekout", "missing", "handler.go", "payroll notes", "api"} {
					d := fmt.Sprint(i + 1)
					ask(f, "card", name, "--fuzzy")
					ask(f, "card", name, "--include-ambiguous", "--include-content")
					ask(f, "affected", name, "--depth", d, "--fuzzy")
					ask(f, "affected", name, "--depth", d, "--kind", "function")
					ask(f, "affected", name, "--depth", d, "--relation", "calls", "--include-ambiguous")
					ask(f, "change-plan", name, "--depth", d, "--fuzzy")
					ask(f, "query", name, "--budget", d+"00", "--kind", "function", "--include-content")
					ask(f, "query", name, "--budget", d+"00", "--relation", "calls")
				}
			}()
		}
	}
	wg.Wait()
	after := print()
	for k, v := range before {
		if a, ok := after[k]; !ok {
			t.Errorf("%s was dropped, so it was not checked", k)
		} else if a != v {
			t.Errorf("%s changed", k)
		}
	}
}

func TestPrivateRepo(t *testing.T) {
	h := newGitHost(t)
	want := h.commit(t, "acme/app", mono)
	const password = "a-git-token-for-tests"
	h.private(t, password)
	t.Setenv("CTX_T_GIT", password)
	t.Setenv("CTX_T_WRONG", "wrong-token-for-tests")
	config := slowSync + "\ngit: {hosts: {%s: {login: '${env:%s}'}}}"

	for name, login := range map[string][2]string{"wrong token": {"git.test", "CTX_T_WRONG"}, "token of another host": {"other.test", "CTX_T_GIT"}} {
		store := t.TempDir()
		tm := startTeam(t, blob.Dir(store), fmt.Sprintf(config, login[0], login[1]))
		_, out := tm.call(t, "POST", "/v1/repos/onboard", testAdmin, map[string]string{"repo": "git.test/acme/app"})
		if !strings.Contains(out, "git:") || strings.Contains(out, `"done":true`) || strings.Contains(out, "-token-for-tests") {
			t.Errorf("%s: %s", name, out)
		}
		tm.stop()
	}
	store := t.TempDir()
	tm := startTeam(t, blob.Dir(store), fmt.Sprintf(config, "git.test", "CTX_T_GIT"))
	out := tm.do(t, "onboard", "git.test/acme/app")
	if _, a, _ := tm.ask(t, "app", "card", "SharedThing"); a.Commit != want {
		t.Errorf("answered at %q, want %s", a.Commit, want)
	}
	if strings.Contains(out+tm.log.String(), password) {
		t.Error("the token was shown")
	}
	// A redirect on the same host is followed.
	tm.do(t, "onboard", "git.test/acme/moved")
	if _, a, _ := tm.ask(t, "git.test/acme/moved", "card", "SharedThing"); a.Commit != want {
		t.Errorf("after a redirect: answered at %q, want %s", a.Commit, want)
	}
	tm.stop()

	// The host sends us on to another one: that one must not get the token.
	var asked, got atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if r.Header.Get("Authorization") != "" {
			got.Add(1)
		}
		w.Header().Set("WWW-Authenticate", "Basic realm=git")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer other.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.RequestURI(), http.StatusFound)
	}))
	defer first.Close()
	text := fmt.Sprintf("[url \"%s/\"]\n\tinsteadOf = https://git.test/\n", first.URL)
	os.WriteFile(os.Getenv("GIT_CONFIG_GLOBAL"), []byte(text), 0o600)
	tm = startTeam(t, blob.Dir(t.TempDir()), fmt.Sprintf(config, "git.test", "CTX_T_GIT"))
	_, out = tm.call(t, "POST", "/v1/repos/onboard", testAdmin, map[string]string{"repo": "git.test/acme/app"})
	if asked.Load() != 0 || got.Load() != 0 || !strings.Contains(out, "does not get its login") {
		t.Errorf("the other host was asked %d times and got a token %d times: %s", asked.Load(), got.Load(), out)
	}
}

// A server that stops lets another one take over the timed syncs at once.
func TestLeaseIsGivenBack(t *testing.T) {
	h := newGitHost(t)
	h.commit(t, "acme/app", mono)
	data := blob.Dir(t.TempDir())
	holder := func() string {
		b, _, _ := blob.ReadAll(context.Background(), data, "sync-lease.json", 1<<10)
		return string(b)
	}
	tm := startTeam(t, data, slowSync)
	for i := 0; i < 100 && !strings.Contains(holder(), "who"); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(holder(), "who") {
		t.Fatal("no server took the timed syncs")
	}
	tm.stop()
	if h := holder(); h != "{}" {
		t.Errorf("still held after the stop: %s", h)
	}
}

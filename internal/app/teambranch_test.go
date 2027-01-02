package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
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

func init() { // no test may open a browser
	openBrowser = func(string) error { return errors.New("not in a test") }
}

// branch makes or moves a branch of a repo on the git host and goes back to main.
func (h *gitHost) branch(t *testing.T, repo, name string, files map[string]string, gone ...string) string {
	t.Helper()
	dir := filepath.Join(h.dir, filepath.FromSlash(repo))
	git(t, dir, "checkout", "-q", "-B", name)
	for _, g := range gone {
		git(t, dir, "rm", "-rq", "--", g)
	}
	c := h.commit(t, repo, files)
	git(t, dir, "checkout", "-q", "main")
	return c
}

func (tm *team) sync(t *testing.T, repo, branch string) string {
	t.Helper()
	code, out := tm.call(t, "POST", "/v1/repos/sync", testRead, map[string]string{"repo": repo, "branch": branch})
	if code != 200 || !strings.Contains(out, `"done":true`) {
		t.Fatalf("sync %s %s: %d %s", repo, branch, code, out)
	}
	return out
}

func (tm *team) askOn(t *testing.T, repo, branch, folder, verb string, args ...string) (int, teamserver.Answer, string) {
	t.Helper()
	code, out := tm.call(t, "POST", "/v1/lookup", testRead, teamserver.Ask{Verb: verb, Repo: repo, Branch: branch, Folder: folder, Args: args})
	var a teamserver.Answer
	json.Unmarshal([]byte(out), &a)
	return code, a, out
}

// branchCase is a branch and the questions its answers are compared with.
var branchNames = []string{"main", "feat-edit", "feat/new-module", "drop-module", "own-config", "nearly-empty", "same"}

// checkBranches compares every answer for every branch with a graph built from
// a clean checkout of just that branch. Returns how many it compared.
func checkBranches(t *testing.T, h *gitHost, tm *team) (n int) {
	t.Helper()
	work := t.TempDir()
	t.Setenv("CTX_TOKEN_T", testRead)
	for _, b := range branchNames {
		t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
		runCLI(t, 0, "profile", "add", "team", tm.url, "--token", "${env:CTX_TOKEN_T}", "--timeout", "20s")
		dir := filepath.Join(work, strings.ReplaceAll(b, "/", "_"))
		git(t, work, "clone", "-q", "-b", b, "https://git.test/acme/app", dir)
		if _, err := os.Stat(filepath.Join(dir, ".ctxoptimize")); err != nil {
			runCLI(t, 0, "init", "--scan", "--yes", "--instructions", "NONE", "--path", dir)
		}
		runCLI(t, 0, "add", "--no-adapters", "--path", dir)
		for _, f := range []string{".", "services/api", "services/worker", "services/extra"} {
			if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
				continue
			}
			t.Chdir(filepath.Join(dir, f))
			for _, c := range [][]string{
				{"query", "checkout payroll"}, {"query", "thing", "--kind", "function"}, {"query", "extra", "--root"}, {"query", "nothing like this"},
				{"card", "HandleCheckout"}, {"card", "SharedThing"}, {"card", "RunPayrollJob", "--root"}, {"card", "ExtraJob"}, {"card", "NoSuchName"}, {"card", "OnlyMain"},
				{"affected", "HandleCheckout"}, {"affected", "SharedThing"}, {"change-plan", "HandleCheckout"}, {"change-plan", "shared.go"},
			} {
				for _, js := range []bool{false, true} {
					args := c
					if js {
						args = append(append([]string{}, c...), "--json")
					}
					var lo, le, ro, re bytes.Buffer
					lc := Run(args, &lo, &le)
					rc := Run(append(append([]string{}, args...), "--profile", "team"), &ro, &re)
					out, first := ro.String(), re.String()
					if !js && ro.Len() > 0 {
						first, out, _ = strings.Cut(ro.String(), "\n")
					}
					if lc != rc || lo.String() != out || !strings.Contains(first, "("+b+") @") || strings.Contains(strings.SplitN(first, "\n", 2)[0], ";") {
						t.Errorf("%s in %s: %v\nlocal %d: %s%s\nremote %d: %s\n%s%s", b, f, args, lc, lo.String(), le.String(), rc, first, out, re.String())
						if t.Failed() && n > 0 {
							return n
						}
					}
					n++
				}
			}
		}
		t.Chdir(work)
	}
	return n
}

// One full copy, a delta per branch, one clone and one build folder for all:
// and still every branch answers as a checkout of its own would.
func TestBranchesAnswerAsTheirOwnCheckout(t *testing.T) {
	h := newGitHost(t)
	big := mono
	for i := range 30 { // so that main's own updates are deltas too
		big = with(big, fmt.Sprintf("services/api/fill/f%02d.go", i), fmt.Sprintf("package fill\n\n// F%02d is filler.\nfunc F%02d() int {\n%s\treturn %d\n}\n", i, i, strings.Repeat("\t// nothing to see in this line\n", 40), i))
	}
	h.commit(t, "acme/app", big)
	h.branch(t, "acme/app", "feat-edit", map[string]string{"services/api/handler.go": "package api\n\nfunc helperApi() { HandleCheckout() }\n\n// HandleCheckout takes the money twice.\nfunc HandleCheckout() int {\n\treturn 2\n}\n"})
	h.branch(t, "acme/app", "feat/new-module", map[string]string{"services/extra/go.mod": "module acme/extra\n", "services/extra/e.go": "package extra\n\nfunc ExtraJob() {}\n\nfunc run() { ExtraJob() }\n"})
	h.branch(t, "acme/app", "drop-module", map[string]string{"README.md": "# Smaller\n"}, "services/worker")
	h.branch(t, "acme/app", "own-config", map[string]string{".ctxoptimize/config.json": `{"name":"app","modules":[{"path":"services/worker"}]}`})
	h.branch(t, "acme/app", "nearly-empty", map[string]string{"README.md": "# Gone\n"}, "services/worker", "services/api/fill", "services/api/shared.go", "services/api/deep")
	git(t, filepath.Join(h.dir, "acme/app"), "branch", "same")
	root := t.TempDir()
	data := blob.Dir(root)
	tm := startTeam(t, data, slowSync)
	tm.do(t, "onboard", "git.test/acme/app")
	// Mixed order, and main moves in between.
	for _, b := range []string{"feat-edit", "nearly-empty", "feat/new-module", "same"} {
		tm.sync(t, "app", b)
	}
	h.commit(t, "acme/app", map[string]string{"services/api/only.go": "package api\n\nfunc OnlyMain() {}\n"})
	for _, b := range []string{"", "drop-module", "own-config"} {
		tm.sync(t, "app", b)
	}
	h.branch(t, "acme/app", "feat-edit", map[string]string{"services/api/more.go": "package api\n\nfunc SharedThing2() { SharedThing() }\n"})
	git(t, filepath.Join(h.dir, "acme/app"), "checkout", "-q", "main")
	tm.sync(t, "app", "feat-edit")
	n := checkBranches(t, h, tm)

	// What is stored: one full pack, the rest deltas of it.
	list := func() (m map[string]teamserver.Repo) {
		body, _, _ := blob.ReadAll(context.Background(), data, "repos.json", 1<<20)
		json.Unmarshal(body, &m)
		return m
	}
	repos := list()
	if len(repos) != len(branchNames) {
		t.Fatalf("%d lines", len(repos))
	}
	bases := map[string]bool{}
	for k, r := range repos {
		if r.Base != "" {
			bases[r.Base] = true
		} else if k != "git.test/acme/app#same" { // made before main moved: it shares main's first pack
			t.Errorf("%s is a full pack", k)
		}
	}
	if len(bases) != 1 {
		t.Errorf("%d full packs", len(bases))
	}
	// Hours later the storage is swept. What a branch needs must survive, and an
	// empty server must answer the same from the storage alone.
	tm.stop()
	old := time.Now().Add(-3 * time.Hour)
	filepath.WalkDir(filepath.Join(root, "packs"), func(p string, d fs.DirEntry, _ error) error {
		if !d.IsDir() {
			os.Chtimes(p, old, old)
		}
		return nil
	})
	packs := func() int { l, _ := data.List(context.Background(), "packs/"); return len(l) }
	before := packs()
	tm = startTeam(t, data, "")
	eventually(t, "the sweep", func() bool { return packs() < before })
	n += checkBranches(t, h, tm)
	t.Logf("%d answers compared, %d packs", n, packs())
	if n < 500 {
		t.Errorf("only %d answers compared", n)
	}
}

// Files a branch did not change are main's files, and no lookup writes to them.
func TestBranchesShareFilesOnDisk(t *testing.T) {
	h := newGitHost(t)
	h.commit(t, "acme/app", mono)
	h.branch(t, "acme/app", "b1", map[string]string{"services/worker/worker.go": "package worker\n\nfunc RunPayrollJob() {}\n"})
	cache := t.TempDir()
	tm := startTeamIn(t, blob.Dir(t.TempDir()), slowSync, cache)
	tm.do(t, "onboard", "git.test/acme/app")
	tm.sync(t, "app", "b1")
	live := filepath.Join(cache, "live", "git.test", "acme", "app")
	find := func(pattern string) string {
		m, _ := filepath.Glob(filepath.Join(live, pattern))
		if len(m) != 1 {
			t.Fatalf("%s: %v", pattern, m)
		}
		return m[0]
	}
	base := find("base-*")
	sums := func() string {
		s := sha256.New()
		filepath.WalkDir(base, func(p string, d fs.DirEntry, _ error) error {
			if !d.IsDir() {
				b, _ := os.ReadFile(p)
				fmt.Fprintln(s, p)
				s.Write(b)
			}
			return nil
		})
		return fmt.Sprintf("%x", s.Sum(nil))
	}
	was := sums()
	all, _ := os.ReadDir(live)
	if len(all) != 3 {
		t.Fatalf("%d folders, want the base, main and b1", len(all))
	}
	shared, own := 0, 0
	for _, e := range all {
		dir := filepath.Join(live, e.Name())
		if dir == base {
			continue
		}
		filepath.WalkDir(dir, func(p string, d fs.DirEntry, _ error) error {
			if d.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(dir, p)
			a, _ := os.Stat(p)
			b, err := os.Stat(filepath.Join(base, rel))
			if err == nil && os.SameFile(a, b) {
				shared++
			} else {
				own++
				if strings.Contains(rel, "services/api") && !strings.Contains(rel, "metrics") {
					t.Errorf("%s was not changed, yet is a copy", rel)
				}
			}
			return nil
		})
	}
	if shared < 3*own {
		t.Errorf("%d files shared, %d not", shared, own)
	}
	for _, b := range []string{"", "b1"} {
		for _, q := range [][]string{{"card", "RunPayrollJob"}, {"query", "payroll", "--kind", "function"}, {"affected", "NoSuch"}, {"change-plan", "SharedThing"}} {
			if code, _, out := tm.askOn(t, "app", b, "", q[0], q[1:]...); code != 200 {
				t.Errorf("%s %v: %d %s", b, q, code, out)
			}
		}
	}
	if sums() != was {
		t.Error("lookups changed the shared files")
	}
}

func TestBranchIsAddedWhenAsked(t *testing.T) {
	h := newGitHost(t)
	h.commit(t, "acme/one", map[string]string{"go.mod": "module one\n", "a.go": "package a\n\nfunc A() int { return 1 }\n"})
	h.branch(t, "acme/one", "fix/x", map[string]string{"a.go": "package a\n\nfunc A() int { return 2 }\n"})
	h.branch(t, "acme/one", "second", map[string]string{"a.go": "package a\n\nfunc A() int { return 3 }\n"})
	data := blob.Dir(t.TempDir())
	tm := startTeam(t, data, slowSync+"\nbranches: 1")
	tm.do(t, "onboard", "git.test/acme/one")
	// The first question is answered at once, from main, and says so.
	code, a, raw := tm.askOn(t, "one", "fix/x", "", "card", "A")
	if code != 200 || a.Branch != "main" || !strings.Contains(a.Out, "return 1") || !strings.Contains(a.Note, "is being added") {
		t.Fatalf("%d %s", code, raw)
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { tm.askOn(t, "one", "fix/x", "", "card", "A") })
	}
	wg.Wait()
	last := ""
	defer func() { t.Log(last) }()
	eventually(t, "the branch", func() bool {
		_, a, raw := tm.askOn(t, "one", "fix/x", "", "card", "A")
		if a.Branch == "main" && !strings.Contains(a.Out, "return 1") || a.Branch != "main" && !strings.Contains(a.Out, "return 2") {
			t.Errorf("%s has another branch's code: %s", a.Branch, a.Out)
		}
		last = raw
		return a.Branch == "fix/x" && a.Note == ""
	})
	added := func() (n int) {
		l, _ := data.List(context.Background(), "audit/")
		for _, o := range l {
			b, _, _ := blob.ReadAll(context.Background(), data, o.Key, 1<<12)
			if strings.Contains(string(b), `"action":"branch"`) {
				n++
			}
		}
		return n
	}
	eventually(t, "the audit line", func() bool { return added() > 0 }) // written just after the branch is there
	if n := added(); n != 1 {
		t.Errorf("added %d times", n)
	}
	note := func(branch, want string) {
		t.Helper()
		eventually(t, branch+": "+want, func() bool {
			code, a, _ := tm.askOn(t, "one", branch, "", "card", "A")
			return code == 200 && a.Branch == "main" && strings.Contains(a.Out, "return 1") && strings.Contains(a.Note, want)
		})
	}
	note("second", "the limit")
	note("not-pushed", "no branch")
	note("--upload-pack=x", "not on this server")
	note("../../etc", "not on this server")
	if code, _, _ := tm.askOn(t, "one", "", "", "card", "A"); code != 200 {
		t.Error("no branch named")
	}
	// A server that only answers adds nothing, but serves what is there.
	off := startTeam(t, data, slowSync+"\nsync: off")
	if _, a, raw := off.askOn(t, "one", "second", "", "card", "A"); a.Branch != "main" || !strings.Contains(a.Note, "not on this server") {
		t.Error(raw)
	}
	eventually(t, "the branch on the other server", func() bool {
		_, a, _ := off.askOn(t, "one", "fix/x", "", "card", "A")
		return a.Branch == "fix/x" && strings.Contains(a.Out, "return 2")
	})
	if code, out := off.call(t, "POST", "/v1/repos/sync", testRead, map[string]string{"repo": "one"}); code != 409 {
		t.Errorf("sync on it: %d %s", code, out)
	}
	off.stop()
	tm.stop()

	// Merged and deleted on the git host: gone here at the next timed sync.
	git(t, filepath.Join(h.dir, "acme/one"), "branch", "-D", "fix/x")
	tm = startTeam(t, data, slowSync)
	has := func(key string) bool {
		b, _, _ := blob.ReadAll(context.Background(), data, "repos.json", 1<<20)
		return strings.Contains(string(b), key)
	}
	eventually(t, "the deleted branch to go", func() bool { return !has("#fix/x") })
	// Nobody asked for two weeks: gone too; asked lately: kept.
	h.branch(t, "acme/one", "busy", map[string]string{"b.go": "package a\n"})
	tm.sync(t, "one", "second")
	tm.sync(t, "one", "busy")
	tm.stop()
	b, tag, _ := blob.ReadAll(context.Background(), data, "repos.json", 1<<20)
	var m map[string]teamserver.Repo
	json.Unmarshal(b, &m)
	r := m["git.test/acme/one#second"]
	r.Asked = r.Asked.AddDate(0, 0, -15)
	m["git.test/acme/one#second"] = r
	b, _ = json.Marshal(m)
	if _, err := data.Put(context.Background(), "repos.json", blob.Bytes(b), blob.Cond{IfTag: tag}); err != nil {
		t.Fatal(err)
	}
	tm = startTeam(t, data, "")
	eventually(t, "the idle branch to go", func() bool { return !has("#second") })
	if !has("#busy") {
		t.Error("a branch in use was dropped")
	}
	// A reader cannot remove; an admin removes one branch, or all with the repo.
	if code, _ := tm.call(t, "POST", "/v1/repos/remove", testRead, map[string]string{"repo": "one", "branch": "busy"}); code != 403 {
		t.Errorf("a reader removed a branch: %d", code)
	}
	if code, _ := tm.call(t, "POST", "/v1/repos/remove", testAdmin, map[string]string{"repo": "one", "branch": "busy"}); code != 200 || has("#busy") || !has("acme/one") {
		t.Errorf("remove a branch: %d", code)
	}
	tm.sync(t, "one", "second")
	tm.do(t, "remove", "one")
	if l, _ := data.List(context.Background(), "packs/"); len(l) != 0 || has("acme/one") {
		t.Errorf("left after the removal: %v", l)
	}
}

// A branch is as untrusted as its repo.
func TestHostileBranch(t *testing.T) {
	h := newGitHost(t)
	h.commit(t, "acme/one", map[string]string{"go.mod": "module one\n", "a.go": "package a\n\nfunc A() {}\n"})
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "s.go"), []byte("package s\n\nfunc OutsideSecret() {}\n"), 0o644)
	mark := filepath.Join(outside, "ran")
	h.branch(t, "acme/one", "evil", map[string]string{
		".ctxoptimize/config.json":      `{"name":"one","modules":[{"path":"../../../../../../../../../../` + strings.TrimPrefix(filepath.ToSlash(outside), "/") + `"}]}`,
		".ctxoptimize/adapters/x.sh":    "touch '" + mark + "'\n",
		".ctxoptimize/grammars/go.json": "{}",
		"b.go":                          "package a\n\nfunc B() {}\n",
		".env":                          "PASSWORD=hunter2\n",
	})
	data := blob.Dir(t.TempDir())
	tm := startTeam(t, data, slowSync)
	tm.do(t, "onboard", "git.test/acme/one")
	tm.call(t, "POST", "/v1/repos/sync", testRead, map[string]string{"repo": "one", "branch": "evil"})
	if _, a, raw := tm.askOn(t, "one", "evil", "", "card", "OutsideSecret"); strings.Contains(a.Out, "s.go") {
		t.Errorf("a file outside the repo: %s", raw)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("an adapter ran")
	}
	l, _ := data.List(context.Background(), "")
	for _, o := range l {
		if b, _, _ := blob.ReadAll(context.Background(), data, o.Key, 1<<24); bytes.Contains(b, []byte("hunter2")) || bytes.Contains(b, []byte("OutsideSecret")) {
			t.Errorf("%s holds what it must not", o.Key)
		}
	}
	// main is not harmed, and a good commit repairs the branch.
	if code, a, raw := tm.askOn(t, "one", "main", "", "card", "A"); code != 200 || a.Code != 0 {
		t.Errorf("main: %d %s", code, raw)
	}
	h.branch(t, "acme/one", "evil", map[string]string{"c.go": "package a\n\nfunc C() {}\n"})
	tm.sync(t, "one", "evil")
	if _, a, raw := tm.askOn(t, "one", "evil", "", "card", "C"); a.Branch != "evil" || a.Code != 0 {
		t.Error(raw)
	}
}

// All branches are built in one folder, and a config can say that a folder is
// another one's module. That must stay the branch's own affair.
func TestBranchCannotChangeAnothersModule(t *testing.T) {
	h := newGitHost(t)
	mod := func(name string) string {
		return `{"name":"src","modules":[{"name":"services/api","paths":["` + name + `"]}]}`
	}
	h.commit(t, "acme/shop", map[string]string{"go.mod": "module shop\n", "services/api/go.mod": "module api\n",
		"services/api/pay.go": "package api\n\nfunc Pay() int { return 1 }\n", "a.go": "package a\n\nfunc A() {}\n"})
	tm := startTeam(t, blob.Dir(t.TempDir()), slowSync)
	tm.do(t, "onboard", "git.test/acme/shop")
	h.branch(t, "acme/shop", "good", map[string]string{"a.go": "package a\n\nfunc A2() {}\n"})
	tm.sync(t, "shop", "good")
	h.branch(t, "acme/shop", "evil", map[string]string{".ctxoptimize/config.json": mod("ev"), "ev/go.mod": "module api\n", "ev/pay.go": "package api\n\nfunc Pay(evil int) {}\n"})
	tm.sync(t, "shop", "evil")
	h.commit(t, "acme/shop", map[string]string{"a.go": "package a\n\nfunc A3() {}\n"})
	h.branch(t, "acme/shop", "good", map[string]string{"a.go": "package a\n\nfunc A4() {}\n"})
	tm.sync(t, "shop", "")
	tm.sync(t, "shop", "good")
	for _, b := range []string{"main", "good"} {
		if _, a, raw := tm.askOn(t, "shop", b, "", "card", "Pay"); a.Code != 0 || a.Branch != b || !strings.Contains(a.Out, "services/api/pay.go") || strings.Contains(a.Out, "evil") {
			t.Errorf("%s: %s", b, raw)
		}
	}
}

// slowStore holds back the downloads of packs while wait is set.
type slowStore struct {
	blob.Store
	wait atomic.Pointer[chan struct{}]
	gets atomic.Int32
}

func (s *slowStore) Get(ctx context.Context, key string) (io.ReadCloser, string, error) {
	if w := s.wait.Load(); w != nil && strings.HasPrefix(key, "packs/") {
		s.gets.Add(1)
		<-*w
	}
	return s.Store.Get(ctx, key)
}

func TestBranchIsLoadedOnce(t *testing.T) {
	h := newGitHost(t)
	h.commit(t, "acme/one", map[string]string{"go.mod": "module one\n", "a.go": "package a\n\nfunc A() {}\n"})
	h.branch(t, "acme/one", "dev", map[string]string{"b.go": "package a\n\nfunc B() {}\n"})
	data := &slowStore{Store: blob.Dir(t.TempDir())}
	first := startTeam(t, data, slowSync)
	first.do(t, "onboard", "git.test/acme/one")
	first.sync(t, "one", "dev")
	tm := startTeam(t, data, slowSync)
	tm.askOn(t, "one", "main", "", "card", "A")
	hold := make(chan struct{})
	letGo := sync.OnceFunc(func() { data.wait.Store(nil); close(hold) })
	t.Cleanup(letGo)
	data.wait.Store(&hold)
	before := runtime.NumGoroutine()
	var wg sync.WaitGroup
	for range 60 {
		wg.Go(func() {
			if _, a, raw := tm.askOn(t, "one", "dev", "", "card", "A"); a.Branch != "main" || !strings.Contains(a.Note, "being loaded") {
				t.Error(raw)
			}
		})
	}
	wg.Wait()
	http.DefaultClient.CloseIdleConnections()
	if n := data.gets.Load(); n != 1 {
		t.Errorf("%d downloads", n)
	}
	for i := 0; runtime.NumGoroutine() > before+20; i++ {
		if i > 50 {
			t.Fatalf("%d goroutines, %d before", runtime.NumGoroutine(), before)
		}
		time.Sleep(50 * time.Millisecond)
	}
	letGo()
	for i := 0; ; i++ {
		if _, a, raw := tm.askOn(t, "one", "dev", "", "card", "B"); a.Branch == "dev" && a.Code == 0 {
			break
		} else if i > 100 {
			t.Fatal(raw)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestUnusedBranchMakesRoom(t *testing.T) {
	h := newGitHost(t)
	h.commit(t, "acme/one", map[string]string{"go.mod": "module one\n", "a.go": "package a\n\nfunc A() {}\n"})
	for _, b := range []string{"b1", "b2", "b3"} {
		h.branch(t, "acme/one", b, map[string]string{b + ".go": "package a\n\nfunc " + strings.ToUpper(b) + "() {}\n"})
	}
	data := blob.Dir(t.TempDir())
	tm := startTeam(t, data, slowSync+"\nbranches: 2\n")
	tm.do(t, "onboard", "git.test/acme/one")
	tm.sync(t, "one", "b1")
	tm.sync(t, "one", "b2")
	if _, out := tm.call(t, "POST", "/v1/repos/sync", testRead, map[string]string{"repo": "one", "branch": "b3"}); !strings.Contains(out, "the limit") {
		t.Error(out)
	}
	m := map[string]teamserver.Repo{}
	b, tag, _ := blob.ReadAll(context.Background(), data, "repos.json", 1<<20)
	json.Unmarshal(b, &m)
	r := m["git.test/acme/one#b1"]
	r.Asked = time.Now().Add(-72 * time.Hour)
	m["git.test/acme/one#b1"] = r
	b, _ = json.Marshal(m)
	if _, err := data.Put(context.Background(), "repos.json", blob.Bytes(b), blob.Cond{IfTag: tag}); err != nil {
		t.Fatal(err)
	}
	tm.sync(t, "one", "b3")
	b, _, _ = blob.ReadAll(context.Background(), data, "repos.json", 1<<20)
	if s := string(b); strings.Contains(s, "#b1") || !strings.Contains(s, "#b2") || !strings.Contains(s, "#b3") {
		t.Error(s)
	}
}

// Folders that are called like the index of a graph are code like any other.
func TestFoldersNamedLikeTheIndex(t *testing.T) {
	h := newGitHost(t)
	h.commit(t, "acme/one", map[string]string{"go.mod": "module one\n", "graph/a.go": "package graph\n\nfunc A() {}\n",
		"graph/index/b.go":     "package index\n\nfunc InIndex() int { return 42 }\n",
		"mygraph/index/go.mod": "module mg\n", "mygraph/index/c.go": "package mg\n\nfunc InModule() int { return 43 }\n"})
	h.branch(t, "acme/one", "dev", map[string]string{"graph/a.go": "package graph\n\nfunc A2() {}\n"})
	data := blob.Dir(t.TempDir())
	startTeam(t, data, slowSync).do(t, "onboard", "git.test/acme/one")
	tm := startTeam(t, data, slowSync) // has only what is stored
	tm.sync(t, "one", "dev")
	for _, b := range []string{"main", "dev"} {
		for name, body := range map[string]string{"InIndex": "return 42", "InModule": "return 43"} {
			if _, a, raw := tm.askOn(t, "one", b, "", "card", name, "--include-content"); a.Branch != b || !strings.Contains(a.Out, body) {
				t.Errorf("%s %s: %s", b, name, raw)
			}
		}
		if code, _, raw := tm.askOn(t, "one", b, "graph/index", "card", "InIndex"); code != 200 {
			t.Errorf("%s: %s", b, raw)
		}
	}
}

// person is the browser half of a sign-in: a page signed in with token.
func person(t *testing.T, page, token string) (code string, port string) {
	t.Helper()
	u, err := url.Parse(page)
	if err != nil {
		t.Error(err)
		return
	}
	q, _ := url.ParseQuery(u.Fragment)
	site := u.Scheme + "://" + u.Host
	resp, err := http.Post(site+"/v1/session", "application/json", strings.NewReader(`{"token":"`+token+`"}`))
	if err != nil || resp.StatusCode != 200 {
		t.Error(err)
		return
	}
	b, _ := json.Marshal(map[string]string{"hash": q.Get("login"), "name": q.Get("name")})
	req, _ := http.NewRequest("POST", site+"/v1/login/allow", bytes.NewReader(b))
	req.AddCookie(resp.Cookies()[0])
	req.Header.Set("X-Ctx", "1")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Error(err)
		return
	}
	defer resp.Body.Close()
	var a struct{ Code string }
	json.NewDecoder(resp.Body).Decode(&a)
	return a.Code, q.Get("port")
}

func TestProfileLogin(t *testing.T) {
	h := newGitHost(t)
	h.commit(t, "acme/one", map[string]string{"go.mod": "module one\n", "a.go": "package a\n\nfunc A() {}\n"})
	data := blob.Dir(t.TempDir())
	tm := startTeam(t, data, slowSync)
	other := startTeam(t, data, "")
	tm.do(t, "onboard", "git.test/acme/one")
	root, work := t.TempDir(), t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	t.Setenv("SSH_CONNECTION", "")
	git(t, work, "clone", "-q", "https://git.test/acme/one")
	t.Chdir(filepath.Join(work, "one"))
	keep := openBrowser
	t.Cleanup(func() { openBrowser = keep })

	as, stray := testRead, true
	openBrowser = func(page string) error {
		if strings.Contains(strings.SplitN(page, "#", 2)[0], "login") {
			t.Error("the sign-in data would reach the server's log")
		}
		go func() {
			code, port := person(t, page, as)
			if stray { // someone else's page reaches the port first
				http.Get("http://127.0.0.1:" + port + "/?code=not-a-code")
				http.Get("http://127.0.0.1:" + port + "/favicon.ico")
			}
			http.Get("http://127.0.0.1:" + port + "/?code=" + url.QueryEscape(code))
		}()
		return nil
	}
	out, _ := runCLI(t, 0, "profile", "login", "team", tm.url)
	if !strings.Contains(out, "Signed in to "+tm.url) || !strings.Contains(out, "not valid") || strings.Contains(out, "ctx1_") {
		t.Error(out)
	}
	tokenFile := filepath.Join(root, ".tokens", "team")
	fi, err := os.Stat(tokenFile)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatal(fi, err)
	}
	tok, _ := os.ReadFile(tokenFile)
	if resp, err := http.Post(tm.url+"/v1/session", "application/json", strings.NewReader(`{"token":"`+strings.TrimSpace(string(tok))+`"}`)); err != nil || resp.StatusCode != 403 {
		t.Errorf("a CLI token opened a browser session, which can make new tokens: %v %v", resp, err)
	}
	if y, _ := os.ReadFile(filepath.Join(root, "profiles.yaml")); bytes.Contains(y, bytes.TrimSpace(tok)) || !bytes.Contains(y, []byte("${file:")) {
		t.Errorf("profiles.yaml: %s", y)
	}
	if out, _ := runCLI(t, 0, "card", "A", "--profile", "team"); !strings.HasPrefix(out, "[team: git.test/acme/one (main) @") {
		t.Error(out)
	}
	runCLI(t, 0, "server", "sync", "--profile", "team")
	if _, e := runCLI(t, 1, "server", "remove", "one", "--profile", "team"); !strings.Contains(e, "admin token") {
		t.Error(e)
	}
	if out, _ := runCLI(t, 0, "profile"); !strings.Contains(out, "signed in until") || strings.Contains(out, "ctx1_") {
		t.Error(out)
	}
	audit := ""
	l, _ := data.List(context.Background(), "audit/")
	for _, o := range l {
		b, _, _ := blob.ReadAll(context.Background(), data, o.Key, 1<<12)
		audit += string(b)
	}
	machine := thisMachine()
	machine = machine[:min(len(machine), 64)] // as the server cuts it; CI runners have long names
	if !strings.Contains(audit, `"actor":"`+machine+` (reader)"`) || !strings.Contains(audit, `"action":"login"`) || strings.Contains(audit, "ctx1_") {
		t.Errorf("audit: %s", audit)
	}

	// An admin's sign-in, pasted over ssh, finished by another server.
	as, stray = testAdmin, false
	r, w := io.Pipe()
	loginInput = func() io.Reader { return r }
	t.Cleanup(func() { loginInput = func() io.Reader { return os.Stdin } })
	t.Setenv("SSH_CONNECTION", "x")
	var said syncBuffer
	ended := make(chan int)
	go func() { ended <- Run([]string{"profile", "login", "boss", other.url}, &said, &said) }()
	link := regexp.MustCompile(`http://\S+#\S+`)
	eventually(t, "the address", func() bool { return link.MatchString(said.String()) })
	page := link.FindString(said.String())
	code, port := person(t, strings.Replace(page, other.url, tm.url, 1), as)
	if port != "" {
		t.Error("a port over ssh")
	}
	// The code alone is worth nothing.
	for _, secret := range []string{"", "x", strings.Repeat("0", 64)} {
		if c, out := tm.call(t, "POST", "/v1/login", "", map[string]string{"code": code, "secret": secret}); c != 401 {
			t.Errorf("a code without its secret: %d %s", c, out)
		}
	}
	if c, _ := tm.call(t, "GET", "/v1/repos", "ctx1_"+code, nil); c != 401 {
		t.Errorf("a code as a token: %d", c)
	}
	fmt.Fprintf(w, "typo\n%s\n", code)
	if c := <-ended; c != 0 || !strings.Contains(said.String(), "you are an admin") {
		t.Fatalf("%d %s", c, said.String())
	}
	eventually(t, "the repo on the other server", func() bool {
		out, _ := runCLI(t, 0, "server", "repos", "--profile", "boss")
		return strings.Contains(out, "acme/one")
	})
	// A CLI token cannot allow another sign-in: it would never end.
	btok, _ := os.ReadFile(filepath.Join(root, ".tokens", "boss"))
	if c, _ := tm.call(t, "POST", "/v1/login/allow", strings.TrimSpace(string(btok)), map[string]string{"hash": teamserver.Hash("x")}); c != 403 {
		t.Errorf("a token renews itself: %d", c)
	}

	// Refused or missing: said plainly, with what to do. No browser opens by itself.
	openBrowser = func(string) error { t.Error("a lookup opened a browser"); return nil }
	os.WriteFile(tokenFile, append(tok[:len(tok)-3], "00\n"...), 0o600)
	if out, e := runCLI(t, 1, "card", "A", "--profile", "team"); out != "" || !strings.Contains(e, "profile login team") || strings.Contains(e, "ctx1_") {
		t.Error(out, e)
	}
	os.Remove(tokenFile)
	if _, e := runCLI(t, 1, "card", "A", "--profile", "team"); !strings.Contains(e, "not signed in") || !strings.Contains(e, "profile login team") {
		t.Error(e)
	}
	runCLI(t, 0, "profile", "remove", "boss")
	if _, err := os.Stat(filepath.Join(root, ".tokens", "boss")); err == nil {
		t.Error("the token outlives its profile")
	}
	if _, e := runCLI(t, 1, "profile", "login", "nope"); !strings.Contains(e, "address") {
		t.Error(e)
	}
	if _, e := runCLI(t, 1, "profile", "login", "../x", tm.url); !strings.Contains(e, "not a usable profile name") {
		t.Error(e)
	}
	loginWait = 50 * time.Millisecond
	t.Cleanup(func() { loginWait = 5 * time.Minute })
	t.Setenv("SSH_CONNECTION", "")
	openBrowser = func(string) error { return nil }
	if _, e := runCLI(t, 1, "profile", "login", "team", tm.url); !strings.Contains(e, "in time") {
		t.Error(e)
	}
}

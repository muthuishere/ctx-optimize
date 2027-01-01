package storecap

// The dangerous side of the one disk limit (ADR 2027-01-01-one-disk-limit).
// Each test names the guard it holds.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

type box struct {
	root    string
	folders Folders
}

// newBox builds a root and every known folder outside it, all under a temp tree.
func newBox(t *testing.T) box {
	t.Helper()
	// everything sits under this test's own temp folder: the delete primitive
	// refuses anything outside os.TempDir() under go test
	base := filepath.Join(t.TempDir(), "tmp")
	t.Setenv("TMPDIR", base)
	t.Setenv("TMP", base)
	b := box{root: filepath.Join(base, "root"), folders: Folders{
		Toolchain: filepath.Join(base, "home", "ctxoptimize", "toolchain"),
		Cache:     filepath.Join(base, "cache", "wazero"),
		Temp:      base,
		Copilot:   filepath.Join(base, "ctx-optimize-copilot-1", "artifacts"),
	}}
	for _, d := range []string{b.root, b.folders.Toolchain, b.folders.Cache, b.folders.Temp, b.folders.Copilot} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

// age sets the mtime of path and of every directory from it up to top.
func age(top, path string, d time.Duration) {
	old := time.Now().Add(-d)
	for p := path; len(p) > len(top); p = filepath.Dir(p) {
		os.Chtimes(p, old, old)
	}
}

func file(t *testing.T, top, rel string, d time.Duration) string {
	t.Helper()
	p := filepath.Join(top, filepath.FromSlash(rel))
	put(t, p, 10*kb, d)
	age(top, p, d)
	return p
}

// clean removes everything the limit allows, at the smallest possible limit.
func (b box) clean(t *testing.T) *Plan {
	t.Helper()
	p, err := MakePlan(Input{Root: b.root, CapBytes: 1, Folders: b.folders})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(p, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	return p
}

func check(t *testing.T, kept, gone []string) {
	t.Helper()
	for _, p := range kept {
		if !exists(p) {
			t.Errorf("must be kept: %s", p)
		}
	}
	for _, p := range gone {
		if exists(p) {
			t.Errorf("should be deleted: %s", p)
		}
	}
}

const day = 24 * hour

func TestEveryPlaceIsCleanedAndOnlyOurNames(t *testing.T) {
	b := newBox(t)
	f, tmp := b.folders, b.folders.Temp
	gone := []string{
		file(t, tmp, "ctx-grammar-123/src/a.c", 48*hour),
		file(t, tmp, "ctxopt-worker-9/x", 48*hour),
		file(t, tmp, "ctxo-ocr-check-5.png", 48*hour),
		file(t, b.root, "artifacts/.tmp-77", 48*hour),
		file(t, b.root, "s/graph/.nodes.ndjson.tmp-42", 48*hour),
		file(t, b.root, "artifacts/a.txt", 48*hour),
		file(t, f.Copilot, "images/c.png", 48*hour),
		file(t, f.Toolchain, "zig-x86-linux-0.16.0/zig", 48*hour),
		file(t, f.Toolchain, "tree-sitter-runtime/lib/src/lib.c", 48*hour),
		file(t, b.root, "toolchain/zig-arm-macos-0.16.0/zig", 48*hour),
		file(t, f.Cache, "wazero-v1-arm64-darwin/abc", 48*hour),
		file(t, b.root, "compress-1700000000.ndjson.gz", 40*day),
		// the compressed names (ADR 2027-01-01-smaller-files)
		file(t, b.root, "compress-1700000000-2.ndjson.gz", 40*day),
		file(t, b.root, "artifacts/0a0b.txt.gz", 48*hour),
		file(t, b.root, "artifacts/0a0b.pretty.json.gz", 48*hour),
	}
	kept := []string{
		file(t, tmp, "ctxguard/x", 48*hour),
		file(t, tmp, "ctx-grammar-mine/x", 48*hour), // not the name CreateTemp makes
		file(t, tmp, "ctx-grammar-456/x", 2*hour),   // not old
		file(t, tmp, "ctxe2e-1/x", 48*hour),         // not in the list
		file(t, tmp, "report.tmp-1", 48*hour),       // someone else's
		file(t, f.Toolchain, "mine/notes", 48*hour), // not a tool we download
		file(t, f.Cache, "other/abc", 48*hour),      // not wazero's
		file(t, b.root, "artifacts/.compacted", 48*hour),
		file(t, b.root, "notastore/.x.json.tmp-1", 48*hour),
		file(t, b.root, "compress-1800000000.ndjson", 48*hour), // inside keep-days
	}
	file(t, b.root, "s/graph/nodes.ndjson", 48*hour) // makes "s" a store
	b.clean(t)
	check(t, kept, gone)
	// wazero writes into the directory it made at start: it stays
	check(t, []string{filepath.Join(f.Cache, "wazero-v1-arm64-darwin")}, nil)
}

func TestSettingsSignInsProfilesLogsAndPacksAreNeverDeleted(t *testing.T) {
	b := newBox(t)
	var kept []string
	for _, rel := range []string{"config.json", "config.yaml", "profiles.yaml", "audit.ndjson", "compress.pruned",
		".tokens/t", "grammars/mine.wasm", "routes/mine.json", "manifests/mine.json", "server.yaml", "server.token"} {
		kept = append(kept, file(t, b.root, rel, 99*day))
	}
	mkStore(t, b.root, "old", 10*kb, 99*day)
	b.clean(t)
	check(t, kept, []string{filepath.Join(b.root, "old")})
}

func TestATeamServersDataIsNeverDeleted(t *testing.T) {
	b := newBox(t)
	var kept []string
	for _, rel := range []string{
		".team/repos.json", ".team/packs/a/graph/nodes.ndjson",
		".team-cache/live/h/o/r/graph/nodes.ndjson",
		"packs/h/graph/nodes.ndjson", "audit/graph/nodes.ndjson",
		// CTX_SERVER_DATA pointed at a folder inside the root
		"teamdata/repos.json", "teamdata/live/graph/nodes.ndjson",
		"other-data/server.token", "other-data/x/graph/nodes.ndjson",
	} {
		kept = append(kept, file(t, b.root, rel, 99*day))
	}
	b.clean(t)
	check(t, kept, nil)
}

// elsewhere is a folder that is not one of ours. It sits inside the test's temp
// folder, so only the guard under test keeps it safe.
func (b box) elsewhere() string { return filepath.Join(b.folders.Temp, "elsewhere") }

func TestAKnownFolderMustLookLikeOne(t *testing.T) {
	b := newBox(t)
	other := b.elsewhere()
	kept := []string{
		file(t, other, "zig-1/zig", 99*day),
		file(t, other, "wazero-1/abc", 99*day),
		file(t, other, "ctx-grammar-1/x", 99*day),
		file(t, other, "a.txt", 99*day),
	}
	b.folders = Folders{Toolchain: other, Cache: other, Temp: other, Copilot: other}
	b.clean(t)
	check(t, kept, nil)
}

func TestAKnownFolderThatIsASymlinkIsNotEntered(t *testing.T) {
	b := newBox(t)
	// the temp folder is read with ReadDir, which follows a link
	target := filepath.Join(b.folders.Temp, "elsewhere")
	kept := []string{file(t, target, "ctx-grammar-1/x", 99*day)}
	link := filepath.Join(b.folders.Temp, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	t.Setenv("TMPDIR", link)
	t.Setenv("TMP", link)
	b.folders = Folders{Temp: link}
	b.root = filepath.Join(target, "root")
	os.MkdirAll(b.root, 0o755)
	b.clean(t)
	check(t, kept, nil)
}

func TestALinkAmongOurFilesIsLeftAlone(t *testing.T) {
	b := newBox(t)
	keep := file(t, b.elsewhere(), "victim", 99*day)
	link := filepath.Join(b.root, "artifacts", "linked.txt")
	os.MkdirAll(filepath.Dir(link), 0o755)
	if err := os.Symlink(keep, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	// a link's own time cannot be set from here: look a day ahead instead
	p, err := MakePlan(Input{Root: b.root, CapBytes: 1, Now: time.Now().Add(day)})
	if err != nil || len(p.Items) != 0 {
		t.Fatalf("a link is not ours to delete: %v %v", err, p.Items)
	}
	check(t, []string{keep, link}, nil)
}

func TestTheRepoInUseIsKeptHoweverOld(t *testing.T) {
	b := newBox(t)
	mkStore(t, b.root, "mine", 10*kb, 99*day)
	mkStore(t, b.root, "other", 10*kb, 99*day)
	p, err := MakePlan(Input{Root: b.root, CapBytes: 1, Protect: []string{"mine"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(names(p), ","); got != "least recently used stores:other" {
		t.Fatalf("plan: %s", got)
	}
}

func TestRemoveRefusesToGoThroughASymlinkedDirectory(t *testing.T) {
	b := newBox(t)
	outside := t.TempDir()
	keep := file(t, outside, "victim", 99*day)
	if err := os.Symlink(outside, filepath.Join(b.root, "artifacts")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	// what a plan would look like if the folder were swapped for a link after the walk
	if err := remove(b.root, filepath.Join(b.root, "artifacts", "victim")); err == nil {
		t.Error("remove followed a symlinked directory out of the root")
	}
	check(t, []string{keep}, nil)
}

func TestRemoveRefusesOutsideAKnownFolder(t *testing.T) {
	b := newBox(t)
	keep := file(t, b.folders.Temp, "keep", 99*day)
	if err := remove(b.folders.Cache, keep); err == nil {
		t.Error("a path outside the folder must be refused")
	}
	if err := remove(b.folders.Cache, b.folders.Cache+"/../../keep"); err == nil {
		t.Error("a path climbing out must be refused")
	}
	check(t, []string{keep}, nil)
}

func TestAGatherThatStartsAfterThePlanKeepsItsStore(t *testing.T) {
	b := newBox(t)
	mkStore(t, b.root, "busy", 10*kb, 99*day)
	p, err := MakePlan(Input{Root: b.root, CapBytes: 1})
	if err != nil || len(p.Items) != 1 {
		t.Fatalf("plan: %v %v", err, p.Items)
	}
	put(t, filepath.Join(b.root, "busy", "source.json"), 10, 0) // the gather arrives
	res, err := Apply(p, "test", time.Now())
	if err != nil || len(res.Deleted) != 0 {
		t.Fatalf("a store in use was deleted: %v %v", err, res.Deleted)
	}
	check(t, []string{filepath.Join(b.root, "busy", "graph", "nodes.ndjson")}, nil)
}

func TestAToolInUseIsKeptAndNotCounted(t *testing.T) {
	b := newBox(t)
	zig := file(t, b.folders.Toolchain, "zig-1/zig", 99*day)
	now := time.Now()
	os.Chtimes(filepath.Dir(zig), now, now) // the stamp grammar build leaves
	p := b.clean(t)
	check(t, []string{zig}, nil)
	if p.Size != 0 || p.InUse != 10*kb {
		t.Fatalf("a tool in use counts against nothing: size %d in use %d", p.Size, p.InUse)
	}
}

func TestTwoCleanersAtOnce(t *testing.T) {
	b := newBox(t)
	for i := range 40 {
		mkStore(t, b.root, "s"+strings.Repeat("x", i), kb, 99*day)
		file(t, b.folders.Cache, "wazero-1/"+strings.Repeat("y", i+1), 99*day)
	}
	keep := file(t, b.root, "config.json", 99*day)
	var wg sync.WaitGroup
	var mu sync.Mutex
	deleted := 0
	for range 2 {
		p, err := MakePlan(Input{Root: b.root, CapBytes: 1, Folders: b.folders})
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := Apply(p, "test", time.Now())
			if err != nil {
				t.Error(err)
			}
			// the only skip: a store the other cleaner is emptying right now
			for _, s := range res.Skipped {
				if !strings.Contains(s, "touched in the last 10 minutes") {
					t.Error(s)
				}
			}
			mu.Lock()
			deleted += len(res.Deleted)
			mu.Unlock()
		}()
	}
	wg.Wait()
	check(t, []string{keep}, nil)
	left, _ := filepath.Glob(filepath.Join(b.root, "s*", "graph", "nodes.ndjson"))
	cached, _ := filepath.Glob(filepath.Join(b.folders.Cache, "wazero-1", "*"))
	if len(left)+len(cached) != 0 || deleted < 80 {
		t.Fatalf("deleted %d of 80, left %d", deleted, len(left)+len(cached))
	}
}

func TestAStoreWithAFolderWeCannotReadIsKept(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs unix permissions and a normal user")
	}
	b := newBox(t)
	mkStore(t, b.root, "locked", 10*kb, 99*day)
	hidden := file(t, b.root, "locked/reflections/note", 99*day)
	if err := os.Chmod(filepath.Dir(hidden), 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Dir(hidden), 0o755)
	mkStore(t, b.root, "plain", 10*kb, 99*day)
	b.clean(t)
	check(t, []string{filepath.Join(b.root, "locked", "graph", "nodes.ndjson")}, []string{filepath.Join(b.root, "plain")})
}

func TestLogKeepsWhatIsInsideKeepDays(t *testing.T) {
	b := newBox(t)
	line := func(d time.Duration, s string) string {
		return `{"ts":"` + time.Now().Add(-d).UTC().Format(time.RFC3339) + `","tool":"` + s + `"}` + "\n"
	}
	log := filepath.Join(b.root, logFile)
	os.WriteFile(log, []byte(line(90*day, "ancient")+line(30*day, "month")+line(hour, "today")), 0o600)
	p, _ := MakePlan(Input{Root: b.root, CapBytes: 1, KeepDays: 60})
	if _, err := Apply(p, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(log)
	if strings.Contains(string(got), "ancient") || !strings.Contains(string(got), "month") || !strings.Contains(string(got), "today") {
		t.Fatalf("keep-days 60:\n%s", got)
	}
}

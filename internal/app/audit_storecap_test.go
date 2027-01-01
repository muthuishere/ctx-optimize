package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/compress"
	"github.com/muthuishere/ctx-optimize/internal/storecap"
)

// ---- audit switch (ADR 2026-11-30-audit-switch-store-cap) ----

func ndjsonLines(root string) int {
	b, _ := os.ReadFile(filepath.Join(root, "compress.ndjson"))
	if strings.TrimSpace(string(b)) == "" {
		return 0
	}
	return strings.Count(strings.TrimSpace(string(b)), "\n") + 1
}

func artifactCount(root string) int {
	ents, _ := os.ReadDir(compress.Dir(root))
	return len(ents)
}

// Audit off: compression still happens (an artifact is saved, the result is
// replaced) and compress.ndjson gets no row; on: a row appears; off again: no more.
func TestAuditOffWritesNoRowsButCompressionIsUnchanged(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	cwd := t.TempDir()
	os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"all":"on"}`), 0o644)
	payload := withCwd(switchPayload(cwd), cwd)

	out := runHookRaw(t, payload, "post-tool")
	if !strings.Contains(out, "updatedToolOutput") {
		t.Fatalf("compression must work with audit off: %q", out)
	}
	if n := ndjsonLines(root); n != 0 {
		t.Fatalf("audit off (default) must write no rows, got %d", n)
	}
	a0 := artifactCount(root)
	if a0 == 0 {
		t.Fatal("audit off: the saved artifact must still be created")
	}

	runCLI(t, 0, "config", "input-compress", "audit", "on")
	runHookRaw(t, payload, "post-tool")
	if ndjsonLines(root) != 1 {
		t.Fatalf("audit on: want one row, got %d", ndjsonLines(root))
	}
	runCLI(t, 0, "config", "input-compress", "audit", "off")
	before := ndjsonLines(root)
	if out := runHookRaw(t, payload, "post-tool"); !strings.Contains(out, "updatedToolOutput") {
		t.Fatalf("compression must still work: %q", out)
	}
	if ndjsonLines(root) != before {
		t.Fatalf("audit off again: the row count must not move (%d -> %d)", before, ndjsonLines(root))
	}
}

func TestAuditOffWritesNoDisabledImageOrRecoveryRows(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	cwd := t.TempDir()
	// compression off + audit off: the disabled row must not be written either
	runHookRaw(t, withCwd(switchPayload(cwd), cwd), "post-tool")
	// image: switch on, audit off
	os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"image_compression":"on"}`), 0o644)
	img := bigPNG(t, cwd, "shot.png", 1920, 1080)
	if out := runHookRaw(t, preToolPayload("Read", "file_path", img, cwd), "pre-tool"); !strings.Contains(out, "updatedInput") {
		t.Fatalf("image shrink must still work: %q", out)
	}
	// recovery
	art := compress.PathFor(root, manyLines(60))
	os.MkdirAll(filepath.Dir(art), 0o755)
	os.WriteFile(art, []byte(manyLines(60)), 0o600)
	runCLI(t, 0, "read-lines", art, "--from", "1", "--to", "3")
	if n := ndjsonLines(root); n != 0 {
		t.Fatalf("no disabled/image/recovery rows with audit off, got %d", n)
	}
	os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"image_compression":"on","compress_audit":"on"}`), 0o644)
	runCLI(t, 0, "read-lines", art, "--from", "1", "--to", "3")
	runHookRaw(t, preToolPayload("Read", "file_path", img, cwd), "pre-tool")
	if n := ndjsonLines(root); n != 2 {
		t.Fatalf("audit on: want a recovery and an image row, got %d", n)
	}
}

func TestAuditIsIndependentOfAll(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	for _, tc := range []struct{ cfg, want string }{
		{`{"all":"on"}`, "off"},
		{`{"all":"off","compress_audit":"on"}`, "on"},
		{`{"all":"on","compress_audit":"off"}`, "off"},
		{`{}`, "off"},
	} {
		os.WriteFile(filepath.Join(root, "config.json"), []byte(tc.cfg), 0o644)
		if o, _ := runCLI(t, 0, "config", "compress_audit"); strings.TrimSpace(o) != tc.want {
			t.Errorf("%s: audit = %q, want %s", tc.cfg, o, tc.want)
		}
	}
}

func TestUsageCompressSaysWhenAuditIsOff(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	out, _ := runCLI(t, 0, "usage", "--compress")
	if !strings.Contains(out, "audit is OFF") || !strings.Contains(out, "ctx-optimize config input-compress audit on") {
		t.Fatalf("usage --compress must say audit is off and how to turn it on:\n%s", out)
	}
	if strings.Contains(out, "no compression decisions recorded yet") {
		t.Fatalf("an empty file with audit off is not 'no decisions yet':\n%s", out)
	}
	js, _ := runCLI(t, 0, "usage", "--compress", "--json")
	if !strings.Contains(js, `"audit": "off"`) {
		t.Fatalf("json must carry audit:\n%s", js)
	}
	// existing rows stay readable, labelled as old
	os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"all":"on","compress_audit":"on"}`), 0o644)
	runHookRaw(t, withCwd(switchPayload(t.TempDir()), t.TempDir()), "post-tool")
	runCLI(t, 0, "config", "input-compress", "audit", "off")
	out, _ = runCLI(t, 0, "usage", "--compress")
	if !strings.Contains(out, "audit is OFF") || !strings.Contains(out, "decisions 1") {
		t.Fatalf("old rows must stay readable next to the off notice:\n%s", out)
	}
	runCLI(t, 0, "config", "input-compress", "audit", "on")
	out, _ = runCLI(t, 0, "usage", "--compress")
	if strings.Contains(out, "audit is OFF") {
		t.Fatalf("audit on: no off notice:\n%s", out)
	}
}

func TestStatusSwitchesLineShowsRealStateAndHintOnlyWhenOff(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	repo := t.TempDir()
	os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n"), 0o644)
	runCLI(t, 0, "add", repo)
	os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"input_compression":"on","image_compression":"on"}`), 0o644)
	out, _ := runCLI(t, 0, "status", "--path", repo)
	if !strings.Contains(out, "input-compress-text=on") || !strings.Contains(out, "input-compress-image=on") || !strings.Contains(out, "input-compress-audit=off") {
		t.Fatalf("status must show the real state of text, image and audit:\n%s", out)
	}
	if strings.Contains(out, "off by default") {
		t.Fatalf("compression is on: the off-by-default hint must not print:\n%s", out)
	}
	if !strings.Contains(out, "config input-compress audit on") {
		t.Fatalf("audit off must be explained:\n%s", out)
	}
}

func TestInputCompressSwitchWordTableAgrees(t *testing.T) {
	hostEnv(t)
	out, _ := runCLI(t, 0, "config", "input-compress")
	help := usageText()
	_, errOut := runCLI(t, 1, "config", "input-compress", "zzz")
	for _, w := range switchWords {
		for name, text := range map[string]string{"no-arg output": out, "help": help, "wrong-word error": errOut} {
			if !strings.Contains(text, w.word) {
				t.Errorf("%s lacks the switch word %q", name, w.word)
			}
		}
		if o, _ := runCLI(t, 0, "config", "input-compress", w.word); strings.TrimSpace(o) != "off" {
			t.Errorf("%s must read off by default, got %q", w.word, o)
		}
		runCLI(t, 0, "config", "input-compress", w.word, "off")
	}
	for _, s := range storeWords {
		if !strings.Contains(help, s.word) {
			t.Errorf("help lacks %s", s.word)
		}
	}
	if !strings.Contains(help, "mutation log") {
		t.Error("help must keep the two audits apart (measurement vs mutation log)")
	}
}

// ---- store cap ----

func mkTestStore(t *testing.T, root, key string, size int, age time.Duration) {
	t.Helper()
	p := filepath.Join(root, key, "graph", "nodes.ndjson")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, make([]byte, size), 0o644)
	old := time.Now().Add(-age)
	os.Chtimes(p, old, old)
	os.Chtimes(filepath.Dir(p), old, old)
	os.Chtimes(filepath.Join(root, key), old, old)
}

func TestConfigStoreWords(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	fakeDisk(t, 1<<40) // a large disk: the default is the 3 GB ceiling
	if o, _ := runCLI(t, 0, "config", "store-max-mb"); strings.TrimSpace(o) != "3072" {
		t.Fatalf("default cap must be 3072, got %q", o)
	}
	runCLI(t, 0, "config", "store-max-mb", "2048")
	if o, _ := runCLI(t, 0, "config", "store-max-mb"); strings.TrimSpace(o) != "2048" {
		t.Fatalf("set did not stick: %q", o)
	}
	runCLI(t, 0, "config", "store-max-mb", "0")
	if o, _ := runCLI(t, 0, "config", "store-max-mb"); strings.TrimSpace(o) != "3072" {
		t.Fatalf("0 restores the default: %q", o)
	}
	runCLI(t, 1, "config", "store-max-mb", "lots")
	runCLI(t, 1, "config", "store-max-mb", "-3")
	runCLI(t, 1, "config", "store-max-mb", "10", "--project")
	if o, _ := runCLI(t, 0, "config", "store-auto-prune"); strings.TrimSpace(o) != "on" {
		t.Fatalf("auto-prune defaults on: %q", o)
	}
	runCLI(t, 0, "config", "store-auto-prune", "off")
	if o, _ := runCLI(t, 0, "config", "store-auto-prune"); strings.TrimSpace(o) != "off" {
		t.Fatalf("auto-prune off did not stick: %q", o)
	}
	b, _ := os.ReadFile(filepath.Join(root, "audit.ndjson"))
	if !strings.Contains(string(b), "config.set store-max-mb=2048") {
		t.Fatalf("config set must be audited:\n%s", b)
	}
}

func TestStorePruneDryRunThenYes(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	mb := 800 << 10
	mkTestStore(t, root, "old", mb, 96*time.Hour)
	mkTestStore(t, root, "newer", mb, 5*time.Hour)
	runCLI(t, 0, "config", "store-max-mb", "1")
	out, _ := runCLI(t, 0, "store", "prune")
	if !strings.Contains(out, "would delete") || !strings.Contains(out, "dry run") || !strings.Contains(out, "old") {
		t.Fatalf("dry run must list what would go:\n%s", out)
	}
	if !strings.Contains(out, "ctx-optimize up") {
		t.Fatalf("the plan must say the graph is rebuilt by up:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "old", "graph", "nodes.ndjson")); err != nil {
		t.Fatal("dry run deleted something")
	}
	out, _ = runCLI(t, 0, "store", "prune", "--yes")
	if !strings.Contains(out, "deleted 1 least recently used stores") {
		t.Fatalf("expected the LRU store to go:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "old")); err == nil {
		t.Fatal("old must be gone")
	}
	if _, err := os.Stat(filepath.Join(root, "newer", "graph", "nodes.ndjson")); err != nil {
		t.Fatal("stop as soon as under: newer must stay")
	}
	b, _ := os.ReadFile(filepath.Join(root, "audit.ndjson"))
	if !strings.Contains(string(b), "store.prune least recently used stores") {
		t.Fatalf("not audited:\n%s", b)
	}
	if o, _ := runCLI(t, 0, "store", "prune"); !strings.Contains(o, "under the cap") {
		t.Fatalf("under the cap is a no-op:\n%s", o)
	}
}

func TestAutoStoreCapOnWriteVerbs(t *testing.T) {
	inlineCleaner(t) // the real one is a detached process
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	mb := 1 << 20
	mkTestStore(t, root, "stale", mb, 96*time.Hour)
	runCLI(t, 0, "config", "store-max-mb", "1")
	runCLI(t, 0, "config", "store-auto-prune", "off")
	repo := t.TempDir()
	os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n"), 0o644)
	out, _ := runCLI(t, 0, "add", repo)
	if strings.Contains(out, "pruning") {
		t.Fatalf("auto-prune off: add must not prune:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "stale")); err != nil {
		t.Fatal("auto-prune off must delete nothing")
	}
	runCLI(t, 0, "config", "store-auto-prune", "on")
	// a read verb never prunes
	runCLI(t, 0, "status", "--path", repo)
	if _, err := os.Stat(filepath.Join(root, "stale")); err != nil {
		t.Fatal("a read verb must never prune")
	}
	// the repo being added is the current repo: never deleted, even over the cap
	out, _ = runCLI(t, 0, "add", repo)
	if !strings.Contains(out, "over its") || !strings.Contains(out, "deleted 1 least recently used stores") {
		t.Fatalf("add must prune by itself and say so, one line per kind:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "stale")); err == nil {
		t.Fatal("stale must be gone")
	}
	if _, err := os.Stat(filepath.Join(root, filepath.Base(repo))); err != nil {
		t.Fatal("the current repo's store must never be deleted")
	}
	// under the cap now and recently checked: the next write verb is silent and does not walk
	out, _ = runCLI(t, 0, "add", repo)
	if strings.Contains(out, "pruning") {
		t.Fatalf("under the cap: silent:\n%s", out)
	}
}

func TestStorePruneRefusesWhileAnotherPruneHoldsTheLock(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	mkTestStore(t, root, "a", 1<<20, 96*time.Hour)
	release, ok := storecap.Lock(root)
	if !ok {
		t.Fatal("lock")
	}
	defer release()
	_, e := runCLI(t, 1, "store", "prune", "--yes")
	if !strings.Contains(e, "another prune is running") {
		t.Fatalf("got %q", e)
	}
}

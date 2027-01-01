package app

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/storecap"
)

// fakeDisk fixes the disk size so no test depends on the real one.
func fakeDisk(t *testing.T, bytes int64) {
	t.Helper()
	old := diskTotal
	diskTotal = func(string) int64 { return bytes }
	t.Cleanup(func() { diskTotal = old })
}

// inlineCleaner runs the background cleaner in this process.
func inlineCleaner(t *testing.T) {
	t.Helper()
	old := spawnCleaner
	spawnCleaner = func(root, dir string, out io.Writer) {
		if err := cmdStoreClean([]string{"--store", root, "--path", dir}, out); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { spawnCleaner = old })
}

// limitStore is a fresh root holding one old 1 MiB store.
func limitStore(t *testing.T) (root, old string) {
	t.Helper()
	root = t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	// keep this test's caches and temp leftovers its own
	t.Setenv("CTX_OPTIMIZE_CACHE_DIR", t.TempDir())
	mkTestStore(t, root, "old", 1<<20, 96*time.Hour)
	return root, filepath.Join(root, "old", "graph", "nodes.ndjson")
}

func has(p string) bool { _, err := os.Stat(p); return err == nil }

func TestStoreMaxValues(t *testing.T) {
	root, _ := limitStore(t)
	fakeDisk(t, 100<<30)
	mb := func() string { o, _ := runCLI(t, 0, "config", "store-max-mb"); return strings.TrimSpace(o) }
	if mb() != "3072" {
		t.Fatalf("default is 5%% capped at 3 GB: %s", mb())
	}
	for v, want := range map[string]string{"5%": "5120", "2GB": "2048", "800mb": "800", "0.5%": "512", "default": "3072"} {
		runCLI(t, 0, "config", "store-max", v)
		if mb() != want {
			t.Errorf("store-max %s = %s MB, want %s", v, mb(), want)
		}
	}
	runCLI(t, 0, "config", "store-max", "2GB")
	for _, bad := range []string{"0%", "101%", "-5%", "5", "2G B x", "abc", "0MB", "1e30GB", "NaN%", ""} {
		runCLI(t, 1, "config", "store-max", bad)
	}
	runCLI(t, 1, "config", "store-max", "1GB", "--project")
	if mb() != "2048" {
		t.Fatalf("a bad value must change nothing: %s", mb())
	}
	runCLI(t, 0, "config", "store-max-mb", "10") // the last one set wins
	if mb() != "10" {
		t.Fatalf("store-max-mb after store-max: %s", mb())
	}
	_ = root
}

func TestAnUnreadableSettingDeletesNothing(t *testing.T) {
	inlineCleaner(t)
	fakeDisk(t, 1<<20)
	for _, cfg := range []string{`{"store_max":"banana"}`, `{"store_max":`, `{"store_max":"-1GB"}`} {
		root, old := limitStore(t)
		os.WriteFile(filepath.Join(root, "config.json"), []byte(cfg), 0o600)
		os.WriteFile(filepath.Join(root, storecap.NoticedName), nil, 0o600)
		ago := time.Now().Add(-5 * time.Hour)
		os.Chtimes(filepath.Join(root, storecap.NoticedName), ago, ago)
		autoStoreCap(nil, io.Discard)
		_ = cmdStoreClean(nil, io.Discard)
		if !has(old) {
			t.Fatalf("%s: deleted on a guess", cfg)
		}
	}
}

func TestOverTheDefaultIsToldFirstAndCleanedAnHourLater(t *testing.T) {
	inlineCleaner(t)
	fakeDisk(t, 2<<20) // 5% of a tiny disk: about 100 KB
	root, old := limitStore(t)
	run := func() string {
		os.Remove(filepath.Join(root, storecap.MarkerName)) // "an hour later"
		var b strings.Builder
		autoStoreCap(nil, &b)
		return b.String()
	}
	if out := run(); out != "" || !has(old) {
		t.Fatalf("the first check only leaves a notice: %q", out)
	}
	out := run()
	for _, want := range []string{"Nothing was deleted", "least recently used stores", "config store-max", "store-auto-prune off"} {
		if !strings.Contains(out, want) {
			t.Errorf("notice lacks %q:\n%s", want, out)
		}
	}
	if !has(old) {
		t.Fatal("deleted in the same hour it told")
	}
	noticed := filepath.Join(root, storecap.NoticedName)
	ago := time.Now().Add(-2 * time.Hour)
	os.Chtimes(noticed, ago, ago)
	if out = run(); has(old) || !strings.Contains(out, "deleted 1 least recently used stores") {
		t.Fatalf("an hour after telling it cleans:\n%s", out)
	}
}

func TestALimitSomeoneSetHasNoPause(t *testing.T) {
	inlineCleaner(t)
	for _, set := range [][]string{{"store-max", "1%"}, {"store-max-mb", "1"}, {"store-max", "1MB"}} {
		fakeDisk(t, 2<<20)
		root, old := limitStore(t)
		mkTestStore(t, root, "old2", 1<<20, 50*time.Hour)
		runCLI(t, 0, "config", set[0], set[1])
		autoStoreCap(nil, io.Discard)
		if has(old) {
			t.Fatalf("%v: a set limit applies at once", set)
		}
	}
}

func TestAutomaticCleaningRunsAtMostHourlyAndCanBeOff(t *testing.T) {
	root, old := limitStore(t)
	started := 0
	prev := spawnCleaner
	spawnCleaner = func(string, string, io.Writer) { started++ }
	defer func() { spawnCleaner = prev }()
	runCLI(t, 0, "config", "store-auto-prune", "off")
	autoStoreCap(nil, io.Discard)
	runCLI(t, 0, "config", "store-auto-prune", "on")
	autoStoreCap(nil, io.Discard)
	autoStoreCap(nil, io.Discard)
	if started != 1 {
		t.Fatalf("started %d times", started)
	}
	ago := time.Now().Add(-2 * time.Hour)
	os.Chtimes(filepath.Join(root, storecap.MarkerName), ago, ago)
	out := runHook(t, `{"hook_event_name":"SessionStart","cwd":"`+filepath.ToSlash(t.TempDir())+`"}`, "session-start")
	if started != 2 || out != "" {
		t.Fatalf("session start cleans and says nothing: %d %q", started, out)
	}
	_ = old
}

func TestTheCleanerItselfHonoursTheOffSwitch(t *testing.T) {
	root, old := limitStore(t)
	mkTestStore(t, root, "old2", 1<<20, 50*time.Hour)
	runCLI(t, 0, "config", "store-max-mb", "1")
	runCLI(t, 0, "config", "store-auto-prune", "off")
	if err := cmdStoreClean(nil, io.Discard); err != nil || !has(old) {
		t.Fatalf("cleaned while switched off: %v", err)
	}
}

func TestBareStoreReportsAndDeletesNothing(t *testing.T) {
	root, old := limitStore(t)
	runCLI(t, 0, "config", "store-max-mb", "1")
	mkTestStore(t, root, "old2", 1<<20, 50*time.Hour)
	out, _ := runCLI(t, 0, "store")
	for _, want := range []string{"least recently used stores", "limit", "would delete", "store delete", "store gc", "store prune"} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	js, _ := runCLI(t, 0, "store", "--json")
	for _, want := range []string{`"limit_bytes": 1048576`, `"kinds"`, `"next"`, `"over": true`} {
		if !strings.Contains(js, want) {
			t.Errorf("json lacks %q:\n%s", want, js)
		}
	}
	if !has(old) {
		t.Fatal("the report deleted something")
	}
	none := filepath.Join(t.TempDir(), "none")
	runCLI(t, 0, "store", "--store", none)
	if has(none) {
		t.Fatal("the report must not create a store root")
	}
	runCLI(t, 1, "store", "nonsense")
}

func TestCleanerHoldsBackWhileAnotherIsRunning(t *testing.T) {
	root, old := limitStore(t)
	runCLI(t, 0, "config", "store-max-mb", "1")
	mkTestStore(t, root, "old2", 1<<20, 50*time.Hour)
	release, ok := storecap.Lock(root)
	if !ok {
		t.Fatal("lock")
	}
	defer release()
	if err := cmdStoreClean(nil, io.Discard); err != nil || !has(old) {
		t.Fatalf("cleaned under another's lock: %v", err)
	}
}

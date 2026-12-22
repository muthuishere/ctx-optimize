package skills

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func agyHooksFile(t *testing.T) string {
	t.Helper()
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir()) // the image entry follows the machine config
	p, err := AgyHooksPath()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAgyInstallIsGroupedIdempotentAndKeepsOtherOwners(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := agyHooksFile(t)
	other := `{"klark":{"PreInvocation":[{"command":"bash x session","timeout":10,"type":"command"}]}}`
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(other), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := InstallAgyCompress(); err != nil || !changed {
		t.Fatalf("first install: %v %v", changed, err)
	}
	first, _ := os.ReadFile(p)
	if _, changed, err := InstallAgyCompress(); err != nil || changed {
		t.Fatalf("second install must change nothing: %v %v", changed, err)
	}
	second, _ := os.ReadFile(p)
	if string(first) != string(second) {
		t.Fatal("a second run must be byte-identical")
	}
	var m map[string]map[string][]map[string]any
	if err := json.Unmarshal(first, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["klark"]["PreInvocation"]; !ok {
		t.Fatal("another owner's hooks must survive")
	}
	g := m[AgyOwnerKey]["PostToolUse"]
	if len(g) != 1 || g[0]["matcher"] != AgyPostMatcher || g[0]["hooks"] == nil {
		t.Fatalf("PostToolUse must be the grouped shape (matcher + hooks): %v", g)
	}
	if strings.Contains(string(first), "PreToolUse") {
		t.Fatal("no PreToolUse entry while agy-image is off (the default)")
	}
	if !strings.Contains(string(first), "--host agy") {
		t.Fatal("the command must carry --host agy")
	}
}

func TestAgyUninstallRestoresTheExactBytes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := agyHooksFile(t)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	// odd spacing and key order a re-marshal would lose
	orig := "{\n\t\"zed\":{\"Stop\":[{\"type\":\"command\",\"command\":\"a && b\"}]},\n  \"klark\": {}  }\n"
	if err := os.WriteFile(p, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, _, err := InstallAgyCompress(); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, err := RemoveAgyHooks(); err != nil || !ok {
		t.Fatalf("remove: %v %v", ok, err)
	}
	if b, _ := os.ReadFile(p); string(b) != orig {
		t.Fatalf("not restored byte for byte:\n%q", b)
	}
	if _, err := os.Stat(p + ".ctx-optimize-before"); !os.IsNotExist(err) {
		t.Fatal("the saved copy must not be left behind")
	}
	// a file the user changed after the install is not rolled back
	if _, _, err := InstallAgyCompress(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if err := os.WriteFile(p, []byte(strings.Replace(string(b), "\"klark\"", "\"herdr\"", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := RemoveAgyHooks(); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(p)
	if !strings.Contains(string(after), "herdr") || strings.Contains(string(after), AgyOwnerKey) {
		t.Fatalf("the user's later change was lost: %s", after)
	}
}

func TestAgyImageEntryFollowsTheSwitch(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := agyHooksFile(t)
	root := os.Getenv("CTX_OPTIMIZE_STORE")
	set := func(v string) {
		if err := os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"compress":{"agy_image":"`+v+`"}}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	set("on")
	if _, changed, err := SyncAgyImageHook(); err != nil || changed {
		t.Fatalf("with nothing installed the switch must not create the file: %v %v", changed, err)
	}
	for _, c := range []struct {
		v    string
		want bool
	}{{"on", true}, {"off", false}} {
		set(c.v)
		if _, _, err := InstallAgyCompress(); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(p)
		if got := strings.Contains(string(b), "pre-tool --host agy"); got != c.want || !strings.Contains(string(b), "post-tool --host agy") {
			t.Fatalf("agy-image %s: %s", c.v, b)
		}
	}
}

func TestAgyRemoveTakesOnlyOurOwnerKey(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := agyHooksFile(t)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	_ = os.WriteFile(p, []byte(`{"herdr":{"PreInvocation":[{"command":"x","type":"command"}]}}`), 0o644)
	before, _ := os.ReadFile(p)
	if _, _, err := InstallAgyCompress(); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := RemoveAgyHooks(); err != nil || !ok {
		t.Fatalf("remove: %v %v", ok, err)
	}
	after, _ := os.ReadFile(p)
	var a, b map[string]any
	_ = json.Unmarshal(before, &a)
	_ = json.Unmarshal(after, &b)
	ab, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	if string(ab) != string(bb) {
		t.Fatalf("remove must leave the other owner exactly as it was:\n%s\n%s", ab, bb)
	}
	if _, ok, _ := RemoveAgyHooks(); ok {
		t.Fatal("a second remove has nothing to do")
	}
	// when ours is the only entry, the file goes away
	t.Setenv("HOME", t.TempDir())
	if _, _, err := InstallAgyCompress(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := RemoveAgyHooks(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(agyHooksFile(t)); err == nil {
		t.Fatal("an emptied hooks.json we created should be removed")
	}
}

func TestAgyInstallRefusesAFileItCannotParse(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := agyHooksFile(t)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	_ = os.WriteFile(p, []byte("not json"), 0o644)
	if _, _, err := InstallAgyCompress(); err == nil {
		t.Fatal("must refuse")
	}
	if b, _ := os.ReadFile(p); string(b) != "not json" {
		t.Fatal("must leave it alone")
	}
}

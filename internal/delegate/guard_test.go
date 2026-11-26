package delegate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func guardWS(t *testing.T) (*Guard, string) {
	t.Helper()
	d := t.TempDir()
	g, err := NewGuard(d, true, []string{"go test", "go vet", "npm test"})
	if err != nil {
		t.Fatal(err)
	}
	return g, d
}

func TestGuardPathMatrix(t *testing.T) {
	g, d := guardWS(t)
	outside := t.TempDir()
	os.MkdirAll(filepath.Join(outside, "a", "b"), 0o755)
	os.Symlink(filepath.Join(outside, "a", "b"), filepath.Join(d, "link"))
	for path, wantRefused := range map[string]bool{
		"src/main.go":             false,
		"./src/main.go":           false,
		"../x":                    true,
		"src/../x":                true,
		d + "/link/../x":          true, // `..` after a symlink (F1)
		"link/file.txt":           true, // symlink out
		".env":                    true,
		".ENV":                    true,
		"app/.env.production":     true,
		"prod.env":                true,
		".git/config":             true,
		".Git/HEAD":               true,
		".git-credentials":        true,
		"credentials.json":        true,
		"deploy/key.pem":          true,
		"cert.p12":                true,
		"infra/terraform.tfstate": true,
		".docker/config.json":     true,
		"id_rsa":                  true,
		"notes/envelope.txt":      false,
	} {
		got := g.Check("read", map[string]any{"path": path}) != ""
		if got != wantRefused {
			t.Errorf("read %q refused=%v want %v", path, got, wantRefused)
		}
	}
}

func TestGuardPatchHeaders(t *testing.T) {
	g, _ := guardWS(t)
	for name, patch := range map[string]string{
		"add .env":     "*** Begin Patch\n*** Add File: .env\n+K=v\n*** End Patch",
		"crlf":         "*** Begin Patch\r\n*** Add File: .env\r\n+K=v\r\n*** End Patch",
		"update outer": "*** Begin Patch\n*** Update File: ../x\n@@\n-a\n+b\n*** End Patch",
		"move to":      "*** Begin Patch\n*** Update File: ok.txt\n*** Move to: .ssh/authorized_keys\n*** End Patch",
		"second hunk":  "*** Begin Patch\n*** Add File: ok.txt\n+a\n*** Delete File: .git/config\n*** End Patch",
	} {
		if g.Check("apply_patch", map[string]any{"patchText": patch}) == "" {
			t.Errorf("%s: must be refused", name)
		}
	}
	if g.Check("apply_patch", map[string]any{"patchText": "*** Begin Patch\n*** Add File: pkg/new.go\n+x\n*** End Patch"}) != "" {
		t.Error("a normal patch must pass")
	}
}

func TestGuardShellFlagsAndPaths(t *testing.T) {
	g, _ := guardWS(t)
	for cmd, wantRefused := range map[string]bool{
		"go test ./...":                   false,
		"go test -run TestX ./pkg":        false,
		"go test -v -count=1 ./...":       false,
		"go test -c -o /tmp/x":            true,
		"go test -o out.bin":              true,
		"go test -exec /bin/sh":           true,
		"go test -coverprofile=cover.out": true,
		"go test -coverprofile=/etc/x":    true,
		"go test -cpuprofile cpu.out":     true,
		"go vet -vettool=/tmp/evil":       true,
		"go test -toolexec sh":            true,
		"go test [-]exec=x":               true,
		"npm test --script-shell=/bin/sh": true,
		"go test /abs/path":               true,
		"go test ../other":                true,
		"go test -run=/x":                 true,
	} {
		if got := g.Check("bash", map[string]any{"command": cmd}) != ""; got != wantRefused {
			t.Errorf("%q refused=%v want %v", cmd, got, wantRefused)
		}
	}
	if g.Check("bash", map[string]any{"command": "go test ./...", "workdir": "../.."}) == "" {
		t.Error("workdir outside the workspace must be refused")
	}
}

func TestGuardFilterDropsProtectedGrepLinesIncludingContext(t *testing.T) {
	g, d := guardWS(t)
	out := strings.Join([]string{
		"src/a.go:10:token := load()",
		".env:3:API=sk-secret",
		".env-2-before-line",
		".env-4-after-line",
		filepath.Join(d, "deploy", "prod.env") + ":1:X=1",
		"notes.txt:7:fine",
	}, "\n")
	got := g.FilterOutput("grep", out)
	for _, bad := range []string{"sk-secret", "before-line", "after-line", "X=1"} {
		if strings.Contains(got, bad) {
			t.Errorf("protected line survived (%s):\n%s", bad, got)
		}
	}
	if !strings.Contains(got, "src/a.go:10") || !strings.Contains(got, "notes.txt:7") {
		t.Errorf("legit lines were dropped:\n%s", got)
	}
}

func TestStateDirIsOffLimits(t *testing.T) {
	d := t.TempDir()
	state := filepath.Join(t.TempDir(), "delegate")
	os.MkdirAll(state, 0o700)
	g, _ := NewGuard(d, false, nil)
	g.Deny = append(g.Deny, canonical(state))
	os.Symlink(state, filepath.Join(d, "sneak"))
	for _, p := range []string{filepath.Join(state, "w-1.json"), "sneak/w-1.json"} {
		if g.Check("read", map[string]any{"path": p}) == "" {
			t.Errorf("%s: transcripts must be unreadable to the worker", p)
		}
	}
}

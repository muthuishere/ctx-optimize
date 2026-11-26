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

// Re-review findings N1-N4 (reproduced by the CEO session).
func TestPatchHeaderWhitespaceCannotHideAPath(t *testing.T) {
	g, _ := guardWS(t)
	for _, p := range []string{
		"*** Begin Patch\n*** Update File:  .git/config\n@@\n+x\n*** End Patch",
		"*** Begin Patch\n*** Add File:\t.env\n+x\n*** End Patch",
		"*** Begin Patch\n   *** Add File: id_rsa\n+x\n*** End Patch",
		"*** Begin Patch\n*** add file: .ssh/authorized_keys\n+x\n*** End Patch",
		"*** Begin Patch\n*** Add File :  .env\n+x\n*** End Patch",
	} {
		if g.Check("apply_patch", map[string]any{"patchText": p}) == "" {
			t.Errorf("bypass: %q", p)
		}
	}
}

func TestGrepFilterJudgesEveryPathCandidate(t *testing.T) {
	g, _ := guardWS(t)
	for _, line := range []string{
		"keys/release-2024-01.key:1:-----BEGIN PRIVATE KEY-----",
		"cfg-2-prod/.env:1:API_KEY=abc",
		"a-1-b/.git/config:3:x",
		"deploy/prod.env-12-context",
	} {
		if out := g.FilterOutput("grep", line); out != "" {
			t.Errorf("leak: %q", out)
		}
	}
	if out := g.FilterOutput("grep", "cfg-2-prod/app.go:9:ok"); out == "" {
		t.Error("a legitimate line with dashes in its path was dropped")
	}
}

func TestShellFlagsNormaliseLeadingDashes(t *testing.T) {
	g, _ := guardWS(t)
	for _, c := range []string{
		"go test --toolexec=./x.sh ./...", "go test --exec=./x.sh ./...", "go test --o=out ./...", "go test -test.coverprofile=c.out ./...",
		"go test -overlay=o.json ./...", "go test -modfile=m.mod ./...", "go test ---exec=x", "go test -test.cpuprofile=c",
	} {
		if g.Check("bash", map[string]any{"command": c}) == "" {
			t.Errorf("allowed: %s", c)
		}
	}
	for _, c := range []string{"go test -v -count=1 ./...", "go test -run TestX -race ./pkg"} {
		if g.Check("bash", map[string]any{"command": c}) != "" {
			t.Errorf("refused a normal command: %s", c)
		}
	}
}

func TestGrepAndGlobOutputNeverShowTheStateDirInsideTheWorkspace(t *testing.T) {
	g, d := guardWS(t)
	sd := filepath.Join(d, "store", "delegate")
	os.MkdirAll(sd, 0o700)
	g.Deny = append(g.Deny, canonical(sd))
	if out := g.FilterOutput("grep", "store/delegate/w-12345678.json:1:secret transcript"); out != "" {
		t.Errorf("leak: %q", out)
	}
	if out := g.FilterOutput("glob", "store/delegate/w-12345678.json"); out != "" {
		t.Errorf("leak: %q", out)
	}
	if out := g.FilterOutput("glob", "store/other.txt"); out == "" {
		t.Error("an unrelated file was dropped")
	}
}

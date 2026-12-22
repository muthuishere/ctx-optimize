package app

import (
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The agy image lane, one case per way it must stay off (ADR 2026-12-07-agy-host).

type agyImageBox struct{ home, store, ws, img string }

func newAgyImageBox(t *testing.T) agyImageBox {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := agyImageBox{home: filepath.Join(base, "home"), store: filepath.Join(base, "store"), ws: filepath.Join(base, "ws")}
	b.img = filepath.Join(b.ws, "big.png")
	for _, d := range []string{b.home, b.store, b.ws} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestPNG(t, b.img)
	t.Setenv("HOME", b.home)
	t.Setenv("CTX_OPTIMIZE_STORE", b.store)
	b.file(t, filepath.Join(b.store, "config.json"), `{"image_compression":"on","compress":{"agy_image":"on"}}`)
	ps, sys := agyProcessArgs, agySystemConfigs
	agyProcessArgs = func() ([]byte, error) { return []byte("/usr/local/bin/agy -p hi\n"), nil }
	agySystemConfigs = []string{filepath.Join(base, "admin_settings.json")}
	t.Cleanup(func() { agyProcessArgs, agySystemConfigs = ps, sys })
	return b
}

func (b agyImageBox) file(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (b agyImageBox) read(t *testing.T, path string) string {
	t.Helper()
	p, _ := json.Marshal(map[string]any{"cwd": b.ws, "workspacePaths": []string{b.ws}, "conversationId": "c",
		"rootConversationId": "c", "toolCall": map[string]any{"name": "read_file", "args": map[string]any{"Path": path}}})
	return strings.TrimSpace(runHook(t, string(p), "pre-tool", "--host", "agy"))
}

func writeTestPNG(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 2400, 1600))); err != nil {
		t.Fatal(err)
	}
}

func TestAgyImageOverwritesOnlyThePathAndDecidesNothing(t *testing.T) {
	b := newAgyImageBox(t)
	out := b.read(t, b.img)
	var r map[string]map[string]string
	if err := json.Unmarshal([]byte(out), &r); err != nil || len(r) != 1 || r["overwrite"]["Path"] == "" || r["overwrite"]["Path"] == b.img {
		t.Fatalf("want only {overwrite:{Path:copy}}, got %q", out)
	}
	if strings.Contains(out, "decision") {
		t.Fatalf("the image lane must never approve a call: %q", out)
	}
}

func TestAgyImageOffByDefault(t *testing.T) {
	b := newAgyImageBox(t)
	b.file(t, filepath.Join(b.store, "config.json"), `{"image_compression":"on"}`)
	if out := b.read(t, b.img); out != "" {
		t.Fatalf("off by default: %q", out)
	}
}

func TestAgyImageStaysOff(t *testing.T) {
	cases := map[string]func(t *testing.T, b *agyImageBox){
		"user deny rule": func(t *testing.T, b *agyImageBox) {
			b.file(t, filepath.Join(b.home, ".gemini/antigravity-cli/settings.json"), `{"permissions":{"deny":["read_file(/x)"]}}`)
		},
		"user ask rule": func(t *testing.T, b *agyImageBox) {
			b.file(t, filepath.Join(b.home, ".gemini/antigravity-cli/settings.json"), `{"permissions":{"ask":["read_file(*)"]}}`)
		},
		"wildcard deny": func(t *testing.T, b *agyImageBox) {
			b.file(t, filepath.Join(b.home, ".gemini/settings.json"), `{"permissions":{"deny":["*"]}}`)
		},
		"project config grant": func(t *testing.T, b *agyImageBox) {
			b.file(t, filepath.Join(b.home, ".gemini/config/projects/p.json"), `{"permissionGrants":{"deny":["read_file(/x)"]}}`)
		},
		"global config dir": func(t *testing.T, b *agyImageBox) {
			b.file(t, filepath.Join(b.home, ".gemini/config/config.json"), `{"userSettings":{"permissions":{"denyRules":["read_file(/x)"]}}}`)
		},
		"workspace config": func(t *testing.T, b *agyImageBox) {
			b.file(t, filepath.Join(b.ws, ".agents/settings.json"), `{"permissions":{"deny":["read_file(/x)"]}}`)
		},
		"parent of the workspace": func(t *testing.T, b *agyImageBox) {
			b.file(t, filepath.Join(filepath.Dir(b.ws), ".gemini/settings.json"), `{"permissions":{"ask":["read_file(/x)"]}}`)
		},
		"admin config": func(t *testing.T, b *agyImageBox) {
			b.file(t, agySystemConfigs[0], `{"permissions":{"deny":["read_file(/x)"]}}`)
		},
		"strict tool permission": func(t *testing.T, b *agyImageBox) {
			b.file(t, filepath.Join(b.home, ".gemini/antigravity-cli/settings.json"), `{"toolPermission":"strict"}`)
		},
		"unparseable config": func(t *testing.T, b *agyImageBox) {
			b.file(t, filepath.Join(b.home, ".gemini/antigravity-cli/settings.json"), "{ // comment\n}")
		},
		"unparseable workspace config": func(t *testing.T, b *agyImageBox) {
			b.file(t, filepath.Join(b.ws, ".agents/x.json"), "{")
		},
		"unreadable config": func(t *testing.T, b *agyImageBox) {
			if err := os.MkdirAll(filepath.Join(b.home, ".gemini/antigravity-cli/settings.json"), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"session --settings": func(t *testing.T, b *agyImageBox) {
			agyProcessArgs = func() ([]byte, error) { return []byte("agy --settings {} -p x\n"), nil }
		},
		"no process list": func(t *testing.T, b *agyImageBox) {
			agyProcessArgs = func() ([]byte, error) { return nil, errors.New("no ps") }
		},
		"outside the workspace": func(t *testing.T, b *agyImageBox) {
			b.img = filepath.Join(b.home, "out.png")
			writeTestPNG(t, b.img)
		},
		"dot-dot out of the workspace": func(t *testing.T, b *agyImageBox) {
			writeTestPNG(t, filepath.Join(filepath.Dir(b.ws), "out.png"))
			b.img = b.ws + "/../out.png"
		},
		"symlink file leading outside": func(t *testing.T, b *agyImageBox) {
			out := filepath.Join(b.home, "secret.png")
			writeTestPNG(t, out)
			b.img = filepath.Join(b.ws, "link.png")
			if err := os.Symlink(out, b.img); err != nil {
				t.Fatal(err)
			}
		},
		"symlink dir leading outside": func(t *testing.T, b *agyImageBox) {
			writeTestPNG(t, filepath.Join(b.home, "secret.png"))
			if err := os.Symlink(b.home, filepath.Join(b.ws, "d")); err != nil {
				t.Fatal(err)
			}
			b.img = filepath.Join(b.ws, "d", "secret.png")
		},
	}
	for name, arrange := range cases {
		t.Run(name, func(t *testing.T) {
			b := newAgyImageBox(t)
			arrange(t, &b)
			if out := b.read(t, b.img); out != "" {
				t.Fatalf("must pass through, got %q", out)
			}
		})
	}
}

// Rules about other things, and empty files, do not turn the lane off.
func TestAgyImageUnrelatedRulesDoNotBlock(t *testing.T) {
	b := newAgyImageBox(t)
	b.file(t, filepath.Join(b.home, ".gemini/antigravity-cli/settings.json"), `{"permissions":{"deny":["command(rm)","write_file(/x)"],"ask":[],"allow":["read_file(*)"]}}`)
	b.file(t, filepath.Join(b.home, ".gemini/config/mcp_config.json"), "")
	b.file(t, filepath.Join(b.home, ".gemini/config/config.json"), "")
	if out := b.read(t, b.img); !strings.Contains(out, "overwrite") {
		t.Fatalf("unrelated rules turned the lane off: %q", out)
	}
}

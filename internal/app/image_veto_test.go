package app

import (
	"strings"
	"testing"
)

// A global image-mode off is a machine veto over a project ocr; the CLI must show what takes effect.
func TestImageModeReadShowsTheVetoNotTheProjectValue(t *testing.T) {
	hostEnv(t)
	repo := scopeRepo(t, map[string]string{".ctxoptimize/config.json": "{}"})
	runCLI(t, 0, "config", "input-compress", "image-mode", "off")
	out, _ := runCLI(t, 0, "config", "input-compress", "image-mode", "ocr", "--project", "--path", repo)
	if !strings.Contains(out, "note: effective value stays off") {
		t.Fatalf("writing a vetoed project ocr must say so:\n%s", out)
	}
	val, src := runCLI(t, 0, "config", "input-compress", "image-mode", "--path", repo)
	if strings.TrimSpace(val) != "off" || !strings.Contains(src, "vetoed by global off") {
		t.Fatalf("read: value %q source %q", val, src)
	}
	list, _ := runCLI(t, 0, "config", "input-compress", "--path", repo)
	if strings.Contains(list, "image-mode") && !strings.Contains(list, "vetoed by global off") {
		t.Fatalf("the listing must show the veto for image-mode:\n%s", list)
	}
	if raw, _ := runCLI(t, 0, "config", "input-compress", "image-mode", "--project", "--path", repo); strings.TrimSpace(raw) != "ocr" {
		t.Fatalf("--project still shows what that file holds: %q", raw)
	}
}

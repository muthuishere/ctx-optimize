package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func postWith(t *testing.T, store string, resp map[string]any, transcript string) string {
	t.Helper()
	seedAllOn(store)
	b, _ := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "seq 1 20000"}, "tool_response": resp, "transcript_path": transcript})
	var out bytes.Buffer
	_ = cmdHook([]string{"post-tool", "--store", store}, &out, bytes.NewReader(b))
	return out.String()
}

func fullArtifact(t *testing.T, store, needle string) bool {
	ents, _ := os.ReadDir(filepath.Join(store, "artifacts"))
	for _, e := range ents {
		if b, _ := os.ReadFile(filepath.Join(store, "artifacts", e.Name())); strings.Contains(string(b), needle) {
			return true
		}
	}
	return false
}

func TestPostToolUsesHostPersistedFullOutput(t *testing.T) {
	store, proj := t.TempDir(), t.TempDir()
	transcript := filepath.Join(proj, "s.jsonl")
	os.WriteFile(transcript, []byte("{}\n"), 0o600)
	var full strings.Builder
	for i := 1; i <= 20000; i++ {
		full.WriteString(strings.Repeat("x", 10) + " row " + strconv.Itoa(i) + "\n")
	}
	spill := filepath.Join(proj, "sess", "tool-results", "b1.txt")
	os.MkdirAll(filepath.Dir(spill), 0o700)
	os.WriteFile(spill, []byte(full.String()), 0o600)
	head := full.String()[:30000]
	resp := map[string]any{"stdout": head, "stderr": "", "interrupted": false, "isImage": false, "persistedOutputPath": spill, "persistedOutputSize": len(full.String())}
	out := postWith(t, store, resp, transcript)
	if !strings.Contains(out, "read-lines") || !fullArtifact(t, store, " row 15000\n") {
		t.Fatalf("artifact is not the full output: %.300s", out)
	}
}

func TestPostToolPersistedKeepsStderrAndRejectsBinary(t *testing.T) {
	store, proj := t.TempDir(), t.TempDir()
	transcript := filepath.Join(proj, "s.jsonl")
	os.WriteFile(transcript, []byte("{}\n"), 0o600)
	dir := filepath.Join(proj, "sess", "tool-results")
	os.MkdirAll(dir, 0o700)
	full := strings.Repeat("stdout row of the spilled output\n", 3000)
	spill := filepath.Join(dir, "a.txt")
	os.WriteFile(spill, []byte(full), 0o600)
	resp := map[string]any{"stdout": full[:3000], "stderr": "WARN: deprecated flag\n", "interrupted": false, "isImage": false, "persistedOutputPath": spill, "persistedOutputSize": len(full)}
	postWith(t, store, resp, transcript)
	if !fullArtifact(t, store, "WARN: deprecated flag") || !fullArtifact(t, store, "stdout row") {
		t.Fatal("stderr dropped when compressing from the spill file")
	}
	store2 := t.TempDir()
	bin := append([]byte(strings.Repeat("ok line\n", 3000)), 0xff, 0xfe)
	bspill := filepath.Join(dir, "b.txt")
	os.WriteFile(bspill, bin, 0o600)
	resp2 := map[string]any{"stdout": strings.Repeat("head row\n", 3000), "stderr": "", "interrupted": false, "isImage": false, "persistedOutputPath": bspill, "persistedOutputSize": len(bin)}
	postWith(t, store2, resp2, transcript)
	if fullArtifact(t, store2, "ok line") {
		t.Fatal("non-UTF-8 spill file used")
	}
}

func TestPostToolIgnoresUntrustedPersistedPath(t *testing.T) {
	proj, other := t.TempDir(), t.TempDir()
	transcript := filepath.Join(proj, "s.jsonl")
	os.WriteFile(transcript, []byte("{}\n"), 0o600)
	body := strings.Repeat("secret line outside the project\n", 3000)
	outside := filepath.Join(other, "x.txt")
	os.WriteFile(outside, []byte(body), 0o600)
	inside := filepath.Join(proj, "y.txt")
	os.WriteFile(inside, []byte(body), 0o600)
	link := filepath.Join(proj, "link.txt")
	os.Symlink(outside, link)
	head := strings.Repeat("head line\n", 3000)
	for name, c := range map[string]map[string]any{
		"outside":          {"persistedOutputPath": outside, "persistedOutputSize": len(body)},
		"symlink-out":      {"persistedOutputPath": link, "persistedOutputSize": len(body)},
		"size-mismatch":    {"persistedOutputPath": inside, "persistedOutputSize": len(body) + 1},
		"not-tool-results": {"persistedOutputPath": inside, "persistedOutputSize": len(body)},
	} {
		store := t.TempDir()
		resp := map[string]any{"stdout": head, "stderr": "", "interrupted": false, "isImage": false}
		for k, v := range c {
			resp[k] = v
		}
		postWith(t, store, resp, transcript)
		if fullArtifact(t, store, "secret line") {
			t.Fatalf("%s: read an untrusted persisted file", name)
		}
	}
}

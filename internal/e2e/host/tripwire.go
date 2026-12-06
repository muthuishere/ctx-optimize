package host

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Tripwire records a content hash of the owner's REAL config paths and reports which changed.
// It never prints content. A directory hashes every regular file under it (names and bytes).
type Tripwire struct {
	paths  []string
	before map[string]string
}

// NewTripwire hashes the paths now.
func NewTripwire(paths []string) *Tripwire {
	seen := map[string]bool{}
	t := &Tripwire{before: map[string]string{}}
	for _, p := range paths {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		t.paths = append(t.paths, p)
	}
	sort.Strings(t.paths)
	for _, p := range t.paths {
		t.before[p] = hashPath(p)
	}
	return t
}

// Changed returns the paths whose hash differs from the one taken at construction.
func (t *Tripwire) Changed() []string {
	var out []string
	for _, p := range t.paths {
		if hashPath(p) != t.before[p] {
			out = append(out, p)
		}
	}
	return out
}

// Paths is how many distinct paths are watched.
func (t *Tripwire) Paths() int { return len(t.paths) }

// KeyedPath names a JSON file of which only some keys are watched ("path#k1,k2"; "a.*.b" walks
// every entry of object a). For files another live process rewrites all the time.
func KeyedPath(path string, keys ...string) string { return path + "#" + strings.Join(keys, ",") }

func hashKeyed(p string) string {
	path, spec, _ := strings.Cut(p, "#")
	raw, err := os.ReadFile(path)
	if err != nil {
		return "absent"
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return "unparsable:" + hashBytes(raw)
	}
	sel := map[string]any{}
	for _, k := range strings.Split(spec, ",") {
		parts := strings.Split(k, ".")
		if len(parts) == 3 && parts[1] == "*" {
			if obj, ok := doc[parts[0]].(map[string]any); ok {
				for name, v := range obj {
					if vo, ok := v.(map[string]any); ok {
						if x, ok := vo[parts[2]]; ok && !emptyJSON(x) {
							sel[parts[0]+"/"+name+"/"+parts[2]] = x
						}
					}
				}
			}
			continue
		}
		if v, ok := doc[k]; ok && !emptyJSON(v) {
			sel[k] = v
		}
	}
	b, _ := json.Marshal(sel) // map keys are sorted: stable
	return hashBytes(b)
}

// emptyJSON: a key holding nothing (null, "", false, [], {}) carries no security state. A live
// session adds a project entry with empty defaults (allowedTools: [], mcpServers: {}) whenever a
// new directory is opened; that must not trip the wire (measured: it did, in a hermetic test).
func emptyJSON(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return !x
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

func hashBytes(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func hashPath(p string) string {
	if strings.Contains(p, "#") {
		return hashKeyed(p)
	}
	st, err := os.Lstat(p)
	if err != nil {
		return "absent"
	}
	h := sha256.New()
	if !st.IsDir() {
		hashFile(h, p)
		return hex.EncodeToString(h.Sum(nil))
	}
	n := 0
	_ = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if n > 5000 {
			return filepath.SkipAll
		}
		if d.Type().IsRegular() {
			n++
			rel, _ := filepath.Rel(p, path)
			io.WriteString(h, rel+"\x00")
			hashFile(h, path)
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))
}

func hashFile(h io.Writer, p string) {
	f, err := os.Open(p)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = io.Copy(h, io.LimitReader(f, 8<<20))
}

// StandardGuardPaths are the real config locations every adapter's tripwire covers, derived from
// the adapters and the caller's environment (CLAUDE_CONFIG_DIR is honoured: it is where Claude
// really reads from for this user).
func StandardGuardPaths() []string {
	home := realHome()
	var out []string
	for _, a := range All() {
		out = append(out, a.RealConfigPaths(home)...)
	}
	return out
}

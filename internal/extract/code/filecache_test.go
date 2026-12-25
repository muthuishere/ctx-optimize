package code

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"unsafe"
)

// fill sets every field, unexported ones included, to something non-zero, so a
// field added to a record later cannot be forgotten by the cache in silence.
func fill(v reflect.Value, n *int) {
	*n++
	switch v.Kind() {
	case reflect.String:
		v.SetString(fmt.Sprintf("s%d", *n))
	case reflect.Int:
		v.SetInt(int64(*n))
	case reflect.Float64:
		v.SetFloat(float64(*n) + 0.5)
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 2, 2))
		fill(v.Index(0), n)
		fill(v.Index(1), n)
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		for range 2 {
			k, x := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
			fill(k, n)
			fill(x, n)
			v.SetMapIndex(k, x)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			f := v.Field(i)
			fill(reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem(), n)
		}
	default:
		panic("fill: a new kind of field: " + v.Type().String())
	}
}

func TestCacheKeepsEveryField(t *testing.T) {
	var want fileResult
	n := 0
	rt := reflect.TypeOf(want)
	v := reflect.ValueOf(&want).Elem()
	for i := 0; i < rt.NumField(); i++ {
		switch rt.Field(i).Name {
		case "err", "path", "stored": // set by the reader, never stored
			continue
		}
		f := v.Field(i)
		fill(reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem(), &n)
	}
	got, err := decodeResult(encodeResult(&want))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip lost something\n got %+v\nwant %+v", got, want)
	}
	for _, r := range []fileResult{{}, {scopeNames: map[string]map[string]bool{}}} {
		if got, err := decodeResult(encodeResult(&r)); err != nil || !reflect.DeepEqual(got, r) {
			t.Fatalf("got %+v (%v), want %+v", got, err, r)
		}
	}
}

// Damage must cost a parse, never a panic or a wrong answer.
func TestDamagedEntryIsRefused(t *testing.T) {
	var r fileResult
	n := 0
	fill(reflect.ValueOf(&r.nodes).Elem(), &n)
	fill(reflect.ValueOf(&r.edges).Elem(), &n)
	good := newEntry(hash{}, &r)
	rnd := rand.New(rand.NewSource(1))
	for i := 0; i < 5000; i++ {
		body := bytes.Clone(good.body)
		body[rnd.Intn(len(body))] ^= byte(1 + rnd.Intn(255))
		body = body[:rnd.Intn(len(body)+1)]
		_, _ = decodeResult(body) // must return, whatever it says
		if _, ok := (cacheEntry{sum: good.sum, body: body}).result("x"); ok {
			t.Fatal("a damaged entry passed its checksum")
		}
	}
}

func extractJSON(t *testing.T, root string, c Cache) string {
	t.Helper()
	cb, bb, err := ExtractCached(root, []string{root}, nil, c)
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal([]any{cb, bb})
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestCachedExtractionEqualsCold(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	put := func(name, body string) {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("a/a.go", "package a\n\nimport \"os\"\n\nfunc Run() { Help(); _ = os.Getenv(\"API_TOKEN\") }\n")
	put("b/b.go", "package b\n\nfunc Help() {}\n")
	put("web/app.ts", "import express from 'express'\nconst app = express()\napp.get('/users', list)\nfunction list() { fetch('https://api.example.com/x') }\n")
	put("py/m.py", "class Store:\n    def merge(self):\n        return self.load()\n    def load(self):\n        return 1\n")
	cache := Cache{Path: filepath.Join(dir, CacheName)}
	step := func(what string) {
		t.Helper()
		cold := extractJSON(t, root, Cache{})
		if got := extractJSON(t, root, cache); got != cold {
			t.Fatalf("%s: cached differs from cold\n got %s\nwant %s", what, got, cold)
		}
		if got := extractJSON(t, root, cache); got != cold {
			t.Fatalf("%s, again: cached differs from cold", what)
		}
	}
	step("first")
	// A name that was unique stops being so: calls in an untouched file change.
	put("c/c.go", "package c\n\nfunc Help() {}\n")
	step("second definition")
	if err := os.Remove(filepath.Join(root, "b/b.go")); err != nil {
		t.Fatal(err)
	}
	step("removed file")
	put("d/moved.go", "package c\n\nfunc Help() {}\n") // same bytes, another path
	step("same content elsewhere")
	if err := os.WriteFile(cache.Path, []byte("not a cache"), 0o644); err != nil {
		t.Fatal(err)
	}
	step("garbage cache")

	// The entries really are used: a planted one shows up in the graph.
	src, _ := os.ReadFile(filepath.Join(root, "c/c.go"))
	planted := decodeOrDie(t, cache.Path, "c/c.go")
	planted.nodes[0].Label = "planted"
	c := readAnySig(t, cache.Path)
	c.entries["c/c.go"] = newEntry(hash(shaOf(src)), &planted)
	if err := writeCache(cache.Path, c.sig, c.entries); err != nil {
		t.Fatal(err)
	}
	if got := extractJSON(t, root, cache); !bytes.Contains([]byte(got), []byte("planted")) {
		t.Fatal("the cache was not read")
	}
	// Another checkout's cache serves when there is no own one, and is left alone.
	before, _ := os.ReadFile(cache.Path)
	other := Cache{Path: filepath.Join(dir, "other", CacheName), Seeds: []string{filepath.Join(dir, "absent"), cache.Path}}
	if got := extractJSON(t, root, other); !bytes.Contains([]byte(got), []byte("planted")) {
		t.Fatal("the seed was not read")
	}
	if after, _ := os.ReadFile(cache.Path); !bytes.Equal(before, after) {
		t.Fatal("reading a seed changed it")
	}
	// Another rule set must not read entries made under this one.
	c.sig[0] ^= 1
	if err := writeCache(cache.Path, c.sig, c.entries); err != nil {
		t.Fatal(err)
	}
	if got := extractJSON(t, root, cache); bytes.Contains([]byte(got), []byte("planted")) {
		t.Fatal("an entry made under other rules was used")
	}
}

type anySig struct {
	sig     hash
	entries fileCache
}

func readAnySig(t *testing.T, path string) anySig {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sig := hash(data[len(cacheMagic) : len(cacheMagic)+len(hash{})])
	return anySig{sig, readCache(path, sig)}
}

func decodeOrDie(t *testing.T, path, name string) fileResult {
	t.Helper()
	r, ok := readAnySig(t, path).entries[name].result(name)
	if !ok {
		t.Fatalf("no entry for %s", name)
	}
	return r
}

func shaOf(b []byte) [32]byte { return sha256.Sum256(b) }

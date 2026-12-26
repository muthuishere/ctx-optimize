package blob

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func clearAWS(t *testing.T) {
	for _, n := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_REGION", "AWS_DEFAULT_REGION",
		"AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_S3", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_ROLE_ARN", "AWS_CONTAINER_CREDENTIALS_FULL_URI",
		"AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "AWS_CONTAINER_AUTHORIZATION_TOKEN", "AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE"} {
		t.Setenv(n, "")
	}
}

// contract is what the server relies on, for any store.
func contract(t *testing.T, s Store) {
	ctx := context.Background()
	if _, _, err := s.Get(ctx, "none/x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing object: %v", err)
	}
	if err := CheckConditional(ctx, s); err != nil {
		t.Fatal(err)
	}
	if left, err := s.List(ctx, "check/"); err != nil || len(left) != 0 {
		t.Fatalf("the check left something behind: %v %v", left, err)
	}
	key := "packs/github.com/a+b/c d~é/1.tar.gz"
	big := bytes.Repeat([]byte("0123456789"), 300_000)
	rd := Bytes(big)
	rd.Seek(0, io.SeekEnd) // as after writing a file
	if _, err := s.Put(ctx, key, rd, Cond{}); err != nil {
		t.Fatal(err)
	}
	got, _, err := ReadAll(ctx, s, key, 10<<20)
	if err != nil || !bytes.Equal(got, big) {
		t.Fatalf("read back %d bytes, %v", len(got), err)
	}
	if _, _, err := ReadAll(ctx, s, key, 100); err == nil {
		t.Fatal("a too large object was accepted")
	}
	if _, err := s.Put(ctx, "empty", Bytes(nil), Cond{}); err != nil {
		t.Fatal(err)
	}
	l, err := s.List(ctx, "packs/")
	if err != nil || len(l) != 1 || l[0].Key != key || l[0].Size != int64(len(big)) || time.Since(l[0].Modified).Abs() > time.Hour {
		t.Fatalf("list: %+v %v", l, err)
	}
	for _, bad := range []string{"", "/x", "a/../b", "a//b", ".."} {
		if _, err := s.Put(ctx, bad, Bytes(nil), Cond{}); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
	// Many writers adding one line each: no line may get lost.
	const n = 12
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				old, tag, err := ReadAll(ctx, s, "list", 1<<20)
				c := Cond{IfTag: tag}
				if errors.Is(err, ErrNotFound) {
					c = Cond{IfAbsent: true}
				} else if err != nil {
					t.Error(err)
					return
				}
				_, err = s.Put(ctx, "list", Bytes(append(old, fmt.Sprintf("<%d>", i)...)), c)
				if err == nil {
					return
				} else if !errors.Is(err, ErrChanged) {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	all, _, _ := ReadAll(ctx, s, "list", 1<<20)
	for i := range n {
		if !strings.Contains(string(all), fmt.Sprintf("<%d>", i)) {
			t.Fatalf("a change was lost: %s", all)
		}
	}
	for _, k := range []string{key, "empty", "list", "never-there"} {
		if err := s.Delete(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	if l, err := s.List(ctx, ""); err != nil || len(l) != 0 {
		t.Fatalf("left over: %v %v", l, err)
	}
}

func TestDir(t *testing.T) { contract(t, Dir(filepath.Join(t.TempDir(), "new"))) }

// Against a real S3-compatible server. Needs an empty folder in a bucket and
// the usual AWS_* variables.
func TestRealBucket(t *testing.T) {
	addr := os.Getenv("CTX_OPTIMIZE_TEST_BUCKET")
	if addr == "" {
		t.Skip("CTX_OPTIMIZE_TEST_BUCKET not set")
	}
	s, err := Open(addr)
	if err != nil {
		t.Fatal(err)
	}
	contract(t, s)
	b, _ := Open("s3://no-such-bucket-ctx-optimize/x")
	if _, _, err := b.Get(context.Background(), "x"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("a missing bucket looks like an empty one: %v", err)
	}
	t.Setenv("AWS_SECRET_ACCESS_KEY", "not-the-key")
	w, _ := Open(addr)
	if _, _, err := w.Get(context.Background(), "x"); err == nil || errors.Is(err, ErrNotFound) || strings.Contains(err.Error(), "not-the-key") {
		t.Fatalf("wrong key: %v", err)
	}
}

func TestAddress(t *testing.T) {
	clearAWS(t)
	for _, a := range []string{"s3://", "s3://KEY:hunter2@host/b", "s3://b/x?secret=hunter2", "gs://b/x", "s3://b/../c"} {
		_, err := Open(a)
		if err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: %v", a, err)
		}
	}
	t.Setenv("AWS_REGION", "eu-west-1")
	s, err := Open("s3://team/a/b/")
	if err != nil || s.(*s3).base.String() != "https://team.s3.eu-west-1.amazonaws.com" || s.String() != "s3://team/a/b" {
		t.Fatalf("%v %v", s, err)
	}
}

func fake(t *testing.T, h http.HandlerFunc) Store {
	clearAWS(t)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	t.Setenv("AWS_ENDPOINT_URL", srv.URL)
	t.Setenv("AWS_ACCESS_KEY_ID", "k")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "s")
	s, err := Open("s3://bucket/f")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestFailures(t *testing.T) {
	ctx := context.Background()
	ignores := fake(t, func(w http.ResponseWriter, r *http.Request) { w.Header().Set("ETag", `"1"`) })
	if err := CheckConditional(ctx, ignores); err == nil || !strings.Contains(err.Error(), "ignores conditional") {
		t.Fatalf("a store without conditional writes passed: %v", err)
	}
	var n atomic.Int32
	flaky := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) < 3 {
			w.WriteHeader(503)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if string(b) != "body" {
			t.Errorf("a repeat sent %q", b)
		}
	})
	if _, err := flaky.Put(ctx, "x", strings.NewReader("body"), Cond{}); err != nil || n.Load() != 3 {
		t.Fatalf("%v after %d", err, n.Load())
	}
	n.Store(0)
	once := fake(t, func(w http.ResponseWriter, r *http.Request) { n.Add(1); w.WriteHeader(500) })
	if _, err := once.Put(ctx, "x", strings.NewReader("b"), Cond{IfAbsent: true}); err == nil || errors.Is(err, ErrChanged) || n.Load() != 1 {
		t.Fatalf("a conditional write was repeated %d times: %v", n.Load(), err)
	}
	gone := fake(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		io.WriteString(w, "<Error><Code>NoSuchBucket</Code></Error>")
	})
	if _, _, err := gone.Get(ctx, "x"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("no bucket: %v", err)
	}
}

func TestRoles(t *testing.T) {
	clearAWS(t)
	c := newCredSource()
	if _, err := c.get(context.Background()); err == nil || !strings.Contains(err.Error(), "AWS_ACCESS_KEY_ID") {
		t.Fatalf("no keys: %v", err)
	}
	soon := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method == "POST" {
			r.ParseForm()
			if r.Form.Get("WebIdentityToken") != "jwt" || r.Form.Get("RoleArn") != "arn:x" {
				w.WriteHeader(403)
				return
			}
			fmt.Fprintf(w, "<R><AssumeRoleWithWebIdentityResult><Credentials><AccessKeyId>web</AccessKeyId><SecretAccessKey>s</SecretAccessKey><SessionToken>t</SessionToken><Expiration>%s</Expiration></Credentials></AssumeRoleWithWebIdentityResult></R>", soon)
			return
		}
		if r.Header.Get("Authorization") != "pod" {
			w.WriteHeader(401)
			return
		}
		fmt.Fprintf(w, `{"AccessKeyId":"task","SecretAccessKey":"s","Token":"t","Expiration":%q}`, soon)
	}))
	defer srv.Close()
	f := filepath.Join(t.TempDir(), "jwt")
	os.WriteFile(f, []byte("jwt\n"), 0o600)
	t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", srv.URL)
	t.Setenv("AWS_CONTAINER_AUTHORIZATION_TOKEN", "pod")
	for range 3 {
		if got, err := c.get(context.Background()); err != nil || got.Key != "task" || got.Session != "t" {
			t.Fatalf("%v %v", got.Key, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("asked for the role's keys %d times", calls.Load())
	}
	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", f)
	t.Setenv("AWS_ROLE_ARN", "arn:x")
	c.reset()
	c.sts = srv.URL
	if got, err := c.get(context.Background()); err != nil || got.Key != "web" {
		t.Fatalf("%v %v", got.Key, err)
	}
}

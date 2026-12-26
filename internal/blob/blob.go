// Package blob keeps the team server's files in a folder or in an S3-compatible
// bucket, behind one interface (ADR 2026-12-26-query-server).
package blob

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

var (
	// ErrNotFound: there is no such object. A missing bucket is NOT this: that
	// would make a wrong address look like an empty server.
	ErrNotFound = errors.New("not found")
	// ErrChanged: the condition of a Put did not hold.
	ErrChanged = errors.New("changed by someone else")
	// ErrIgnores: the storage takes a conditional write and ignores the condition.
	ErrIgnores = errors.New("this storage ignores conditional writes, so two servers could undo each other's changes")
)

// Cond makes a Put conditional. The zero value always writes.
type Cond struct {
	IfTag    string // only if the object still has this tag
	IfAbsent bool   // only if there is no object yet
}

type Object struct {
	Key      string
	Size     int64
	Modified time.Time
}

// Store holds whole objects under slash-separated keys. A reader never sees
// half a Put.
type Store interface {
	Get(ctx context.Context, key string) (body io.ReadCloser, tag string, err error)
	// Put writes the whole body, wherever it was read up to.
	Put(ctx context.Context, key string, body io.ReadSeeker, cond Cond) (tag string, err error)
	List(ctx context.Context, prefix string) ([]Object, error)
	Delete(ctx context.Context, key string) error // deleting nothing is fine
	String() string                               // where it is; never a credential
}

// Open takes s3://bucket[/folder] or a folder on this machine.
func Open(addr string) (Store, error) {
	if strings.HasPrefix(addr, "s3://") {
		return openS3(addr)
	}
	if strings.Contains(addr, "://") {
		return nil, errors.New("storage must be s3://bucket/folder or a folder on this machine")
	}
	return Dir(addr), nil
}

// ReadAll gets a small object, refusing one larger than max bytes.
func ReadAll(ctx context.Context, s Store, key string, max int64) (data []byte, tag string, err error) {
	rc, tag, err := s.Get(ctx, key)
	if err != nil {
		return nil, "", err
	}
	defer rc.Close()
	data, err = io.ReadAll(io.LimitReader(rc, max+1))
	if err != nil {
		return nil, "", fmt.Errorf("%s: read %s: interrupted", s, key)
	}
	if int64(len(data)) > max {
		return nil, "", fmt.Errorf("%s: %s is larger than %d bytes", s, key, max)
	}
	return data, tag, nil
}

// CheckConditional proves the store honours conditional writes. Two servers on
// a store that ignores them would silently undo each other's changes.
func CheckConditional(ctx context.Context, s Store) error {
	b := make([]byte, 8)
	rand.Read(b)
	key := "check/" + hex.EncodeToString(b)
	tag, err := s.Put(ctx, key, strings.NewReader("1"), Cond{IfAbsent: true})
	if err != nil {
		return fmt.Errorf("%s: cannot write: %w", s, err)
	}
	defer s.Delete(ctx, key)
	unsupported := fmt.Errorf("%s: %w", s, ErrIgnores)
	if _, err := s.Put(ctx, key, strings.NewReader("2"), Cond{IfAbsent: true}); !errors.Is(err, ErrChanged) {
		return orErr(err, unsupported)
	}
	if _, err := s.Put(ctx, key, strings.NewReader("3"), Cond{IfTag: tag}); err != nil {
		return fmt.Errorf("%s: a conditional write failed: %w", s, err)
	}
	if _, err := s.Put(ctx, key, strings.NewReader("4"), Cond{IfTag: tag}); !errors.Is(err, ErrChanged) {
		return orErr(err, unsupported)
	}
	return nil
}

func orErr(err, otherwise error) error {
	if err != nil {
		return err
	}
	return otherwise
}

func validKey(key string) error {
	if key == "" || strings.HasPrefix(key, "/") || strings.ContainsAny(key, "\\\x00") {
		return fmt.Errorf("bad object name %q", key)
	}
	for _, p := range strings.Split(key, "/") {
		if p == "" || p == "." || p == ".." {
			return fmt.Errorf("bad object name %q", key)
		}
	}
	return nil
}

// Bytes is a Put body.
func Bytes(b []byte) io.ReadSeeker { return bytes.NewReader(b) }

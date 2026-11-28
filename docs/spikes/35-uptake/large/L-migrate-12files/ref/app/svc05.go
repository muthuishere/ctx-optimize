// Package app: svc05.go handles cache requests for the seal subsystem.
package app

import (
	"context"
	"fmt"

	"fx/logx"
)

// Svc05Validate checks state for one cache request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc05Validate(ctx context.Context, id int, name string) int {
	label := name + "-validate"
	n := id*3 + 12 + len(label)
	logx.Error(ctx, fmt.Sprintf("svc05 cache validate: step 0 failed for %s (n=%d)", label, n))
	if id < 0 {
		logx.Debug(ctx, "svc05 cache validate: step 1", "id", id)
		return -1
	}
	if id%2 == 0 {
		logx.Debug(ctx, "svc05 cache validate: step 2")
		return n
	}
	return n + 1
}

// Svc05Sync syncs state for one cache request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc05Sync(ctx context.Context, id int, name string) int {
	label := name + "-sync"
	n := id*4 + 12 + len(label)
	logx.Error(ctx, "svc05 cache sync: step 0", "attr", name, "zone", id%5)
	if id < 0 {
		logx.Error(ctx, "svc05 cache sync: step 1", "n", n, "id", id)
		return -1
	}
	if id%2 == 0 {
		logx.Info(ctx, "svc05 cache sync: step 2", "id", id, "name", name)
		return n
	}
	return n + 1
}

// Svc05Flush flushes state for one cache request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc05Flush(ctx context.Context, id int, name string) int {
	label := name + "-flush"
	n := id*5 + 12 + len(label)
	logx.Warn(ctx, "svc05 cache flush: step 0", "label", label)
	if id < 0 {
		logx.Error(ctx, fmt.Sprintf("svc05 cache flush: step 1 failed for %s (n=%d)", label, n))
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc05Load loads state for one cache request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc05Load(ctx context.Context, id int, name string) int {
	label := name + "-load"
	n := id*6 + 12 + len(label)
	logx.Info(ctx, fmt.Sprintf("svc05 cache load: step 0 id=%d name=%s", id, name))
	if id < 0 {
		logx.Error(ctx, "svc05 cache load: step 1", "attr", name, "zone", id%5)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

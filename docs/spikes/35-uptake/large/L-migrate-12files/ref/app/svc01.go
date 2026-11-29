// Package app: svc01.go handles sync requests for the quota subsystem.
package app

import (
	"context"
	"fmt"

	"fx/logx"
)

// Svc01Validate checks state for one sync request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc01Validate(ctx context.Context, id int, name string) int {
	label := name + "-validate"
	n := id*3 + 8 + len(label)
	logx.Warn(ctx, "svc01 sync validate: step 0", "label", label, "n", n)
	if id < 0 {
		logx.Warn(ctx, "svc01 sync validate: step 1", "label", label)
		return -1
	}
	if id%2 == 0 {
		logx.Error(ctx, fmt.Sprintf("svc01 sync validate: step 2 failed for %s (n=%d)", label, n))
		return n
	}
	return n + 1
}

// Svc01Sync syncs state for one sync request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc01Sync(ctx context.Context, id int, name string) int {
	label := name + "-sync"
	n := id*4 + 8 + len(label)
	logx.Info(ctx, "svc01 sync sync: step 0", "id", id, "name", name)
	if id < 0 {
		logx.Info(ctx, fmt.Sprintf("svc01 sync sync: step 1 id=%d name=%s", id, name))
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc01Flush flushes state for one sync request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc01Flush(ctx context.Context, id int, name string) int {
	label := name + "-flush"
	n := id*5 + 8 + len(label)
	logx.Debug(ctx, "svc01 sync flush: step 0")
	if id < 0 {
		logx.Warn(ctx, "svc01 sync flush: step 1", "label", label, "n", n)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc01Load loads state for one sync request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc01Load(ctx context.Context, id int, name string) int {
	label := name + "-load"
	n := id*6 + 8 + len(label)
	logx.Info(ctx, "svc01 sync load: step 0", "id", id, "name", name)
	if id < 0 {
		logx.Info(ctx, "svc01 sync load: step 1", "id", id, "name", name)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

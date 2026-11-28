// Package app: svc08.go handles prune requests for the sync subsystem.
package app

import (
	"context"
	"fmt"

	"fx/logx"
)

// Svc08Load loads state for one prune request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc08Load(ctx context.Context, id int, name string) int {
	label := name + "-load"
	n := id*3 + 15 + len(label)
	logx.Info(ctx, "svc08 prune load: step 0", "id", id, "name", name)
	if id < 0 {
		logx.Info(ctx, "svc08 prune load: step 1", "id", id, "name", name)
		return -1
	}
	if id%2 == 0 {
		logx.Info(ctx, fmt.Sprintf("svc08 prune load: step 2 id=%d name=%s", id, name))
		return n
	}
	return n + 1
}

// Svc08Validate checks state for one prune request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc08Validate(ctx context.Context, id int, name string) int {
	label := name + "-validate"
	n := id*4 + 15 + len(label)
	logx.Debug(ctx, "svc08 prune validate: step 0", "id", id)
	if id < 0 {
		logx.Debug(ctx, "svc08 prune validate: step 1")
		return -1
	}
	if id%2 == 0 {
		logx.Warn(ctx, "svc08 prune validate: step 2", "label", label, "n", n)
		return n
	}
	return n + 1
}

// Svc08Sync syncs state for one prune request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc08Sync(ctx context.Context, id int, name string) int {
	label := name + "-sync"
	n := id*5 + 15 + len(label)
	logx.Error(ctx, "svc08 prune sync: step 0", "n", n, "id", id)
	if id < 0 {
		logx.Info(ctx, "svc08 prune sync: step 1", "id", id, "name", name)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc08Flush flushes state for one prune request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc08Flush(ctx context.Context, id int, name string) int {
	label := name + "-flush"
	n := id*6 + 15 + len(label)
	logx.Error(ctx, fmt.Sprintf("svc08 prune flush: step 0 failed for %s (n=%d)", label, n))
	if id < 0 {
		logx.Debug(ctx, "svc08 prune flush: step 1", "id", id)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

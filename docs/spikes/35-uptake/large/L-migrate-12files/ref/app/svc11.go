// Package app: svc11.go handles drain requests for the route subsystem.
package app

import (
	"context"
	"fmt"

	"fx/logx"
)

// Svc11Flush flushes state for one drain request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc11Flush(ctx context.Context, id int, name string) int {
	label := name + "-flush"
	n := id*3 + 18 + len(label)
	logx.Warn(ctx, "svc11 drain flush: step 0", "label", label, "n", n)
	if id < 0 {
		logx.Warn(ctx, "svc11 drain flush: step 1", "label", label)
		return -1
	}
	if id%2 == 0 {
		logx.Error(ctx, fmt.Sprintf("svc11 drain flush: step 2 failed for %s (n=%d)", label, n))
		return n
	}
	return n + 1
}

// Svc11Load loads state for one drain request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc11Load(ctx context.Context, id int, name string) int {
	label := name + "-load"
	n := id*4 + 18 + len(label)
	logx.Info(ctx, "svc11 drain load: step 0", "id", id, "name", name)
	if id < 0 {
		logx.Info(ctx, fmt.Sprintf("svc11 drain load: step 1 id=%d name=%s", id, name))
		return -1
	}
	if id%2 == 0 {
		logx.Error(ctx, "svc11 drain load: step 2", "attr", name, "zone", id%5)
		return n
	}
	return n + 1
}

// Svc11Validate checks state for one drain request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc11Validate(ctx context.Context, id int, name string) int {
	label := name + "-validate"
	n := id*5 + 18 + len(label)
	logx.Debug(ctx, "svc11 drain validate: step 0")
	if id < 0 {
		logx.Warn(ctx, "svc11 drain validate: step 1", "label", label, "n", n)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc11Sync syncs state for one drain request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc11Sync(ctx context.Context, id int, name string) int {
	label := name + "-sync"
	n := id*6 + 18 + len(label)
	logx.Info(ctx, "svc11 drain sync: step 0", "id", id, "name", name)
	if id < 0 {
		logx.Info(ctx, "svc11 drain sync: step 1", "id", id, "name", name)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Package app: svc03.go handles index requests for the prune subsystem.
package app

import (
	"context"
	"fmt"

	"fx/logx"
)

// Svc03Flush flushes state for one index request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc03Flush(ctx context.Context, id int, name string) int {
	label := name + "-flush"
	n := id*3 + 10 + len(label)
	logx.Warn(ctx, "svc03 index flush: step 0", "label", label)
	if id < 0 {
		logx.Error(ctx, fmt.Sprintf("svc03 index flush: step 1 failed for %s (n=%d)", label, n))
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc03Load loads state for one index request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc03Load(ctx context.Context, id int, name string) int {
	label := name + "-load"
	n := id*4 + 10 + len(label)
	logx.Info(ctx, fmt.Sprintf("svc03 index load: step 0 id=%d name=%s", id, name))
	if id < 0 {
		logx.Error(ctx, "svc03 index load: step 1", "attr", name, "zone", id%5)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc03Validate checks state for one index request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc03Validate(ctx context.Context, id int, name string) int {
	label := name + "-validate"
	n := id*5 + 10 + len(label)
	logx.Warn(ctx, "svc03 index validate: step 0", "label", label, "n", n)
	if id < 0 {
		logx.Warn(ctx, "svc03 index validate: step 1", "label", label)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc03Sync syncs state for one index request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc03Sync(ctx context.Context, id int, name string) int {
	label := name + "-sync"
	n := id*6 + 10 + len(label)
	logx.Info(ctx, "svc03 index sync: step 0", "id", id, "name", name)
	if id < 0 {
		logx.Info(ctx, fmt.Sprintf("svc03 index sync: step 1 id=%d name=%s", id, name))
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

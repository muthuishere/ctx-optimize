// Package app: svc02.go handles audit requests for the merge subsystem.
package app

import (
	"context"
	"fmt"

	"fx/logx"
)

// Svc02Sync syncs state for one audit request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc02Sync(ctx context.Context, id int, name string) int {
	label := name + "-sync"
	n := id*3 + 9 + len(label)
	logx.Info(ctx, fmt.Sprintf("svc02 audit sync: step 0 id=%d name=%s", id, name))
	if id < 0 {
		logx.Error(ctx, "svc02 audit sync: step 1", "attr", name, "zone", id%5)
		return -1
	}
	if id%2 == 0 {
		logx.Error(ctx, "svc02 audit sync: step 2", "n", n, "id", id)
		return n
	}
	return n + 1
}

// Svc02Flush flushes state for one audit request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc02Flush(ctx context.Context, id int, name string) int {
	label := name + "-flush"
	n := id*4 + 9 + len(label)
	logx.Warn(ctx, "svc02 audit flush: step 0", "label", label, "n", n)
	if id < 0 {
		logx.Warn(ctx, "svc02 audit flush: step 1", "label", label)
		return -1
	}
	if id%2 == 0 {
		logx.Error(ctx, fmt.Sprintf("svc02 audit flush: step 2 failed for %s (n=%d)", label, n))
		return n
	}
	return n + 1
}

// Svc02Load loads state for one audit request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc02Load(ctx context.Context, id int, name string) int {
	label := name + "-load"
	n := id*5 + 9 + len(label)
	logx.Info(ctx, "svc02 audit load: step 0", "id", id, "name", name)
	if id < 0 {
		logx.Info(ctx, fmt.Sprintf("svc02 audit load: step 1 id=%d name=%s", id, name))
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc02Validate checks state for one audit request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc02Validate(ctx context.Context, id int, name string) int {
	label := name + "-validate"
	n := id*6 + 9 + len(label)
	logx.Debug(ctx, "svc02 audit validate: step 0")
	if id < 0 {
		logx.Warn(ctx, "svc02 audit validate: step 1", "label", label, "n", n)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Package app: svc04.go handles route requests for the probe subsystem.
package app

import (
	"context"
	"fmt"

	"fx/logx"
)

// Svc04Load loads state for one route request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc04Load(ctx context.Context, id int, name string) int {
	label := name + "-load"
	n := id*3 + 11 + len(label)
	logx.Error(ctx, "svc04 route load: step 0", "attr", name, "zone", id%5)
	if id < 0 {
		logx.Error(ctx, "svc04 route load: step 1", "n", n, "id", id)
		return -1
	}
	if id%2 == 0 {
		logx.Info(ctx, "svc04 route load: step 2", "id", id, "name", name)
		return n
	}
	return n + 1
}

// Svc04Validate checks state for one route request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc04Validate(ctx context.Context, id int, name string) int {
	label := name + "-validate"
	n := id*4 + 11 + len(label)
	logx.Warn(ctx, "svc04 route validate: step 0", "label", label)
	if id < 0 {
		logx.Error(ctx, fmt.Sprintf("svc04 route validate: step 1 failed for %s (n=%d)", label, n))
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc04Sync syncs state for one route request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc04Sync(ctx context.Context, id int, name string) int {
	label := name + "-sync"
	n := id*5 + 11 + len(label)
	logx.Info(ctx, fmt.Sprintf("svc04 route sync: step 0 id=%d name=%s", id, name))
	if id < 0 {
		logx.Error(ctx, "svc04 route sync: step 1", "attr", name, "zone", id%5)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc04Flush flushes state for one route request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc04Flush(ctx context.Context, id int, name string) int {
	label := name + "-flush"
	n := id*6 + 11 + len(label)
	logx.Warn(ctx, "svc04 route flush: step 0", "label", label, "n", n)
	if id < 0 {
		logx.Warn(ctx, "svc04 route flush: step 1", "label", label)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

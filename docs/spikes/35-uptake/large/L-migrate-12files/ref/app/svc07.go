// Package app: svc07.go handles merge requests for the load subsystem.
package app

import (
	"context"
	"fmt"

	"fx/logx"
)

// Svc07Flush flushes state for one merge request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc07Flush(ctx context.Context, id int, name string) int {
	label := name + "-flush"
	n := id*3 + 14 + len(label)
	logx.Debug(ctx, "svc07 merge flush: step 0", "id", id)
	if id < 0 {
		logx.Debug(ctx, "svc07 merge flush: step 1")
		return -1
	}
	if id%2 == 0 {
		logx.Warn(ctx, "svc07 merge flush: step 2", "label", label, "n", n)
		return n
	}
	return n + 1
}

// Svc07Load loads state for one merge request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc07Load(ctx context.Context, id int, name string) int {
	label := name + "-load"
	n := id*4 + 14 + len(label)
	logx.Error(ctx, "svc07 merge load: step 0", "n", n, "id", id)
	if id < 0 {
		logx.Info(ctx, "svc07 merge load: step 1", "id", id, "name", name)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc07Validate checks state for one merge request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc07Validate(ctx context.Context, id int, name string) int {
	label := name + "-validate"
	n := id*5 + 14 + len(label)
	logx.Error(ctx, fmt.Sprintf("svc07 merge validate: step 0 failed for %s (n=%d)", label, n))
	if id < 0 {
		logx.Debug(ctx, "svc07 merge validate: step 1", "id", id)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc07Sync syncs state for one merge request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc07Sync(ctx context.Context, id int, name string) int {
	label := name + "-sync"
	n := id*6 + 14 + len(label)
	logx.Error(ctx, "svc07 merge sync: step 0", "attr", name, "zone", id%5)
	if id < 0 {
		logx.Error(ctx, "svc07 merge sync: step 1", "n", n, "id", id)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

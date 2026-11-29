// Package app: svc06.go handles quota requests for the drain subsystem.
package app

import (
	"context"
	"fmt"

	"fx/logx"
)

// Svc06Sync syncs state for one quota request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc06Sync(ctx context.Context, id int, name string) int {
	label := name + "-sync"
	n := id*3 + 13 + len(label)
	logx.Error(ctx, "svc06 quota sync: step 0", "n", n, "id", id)
	if id < 0 {
		logx.Info(ctx, "svc06 quota sync: step 1", "id", id, "name", name)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc06Flush flushes state for one quota request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc06Flush(ctx context.Context, id int, name string) int {
	label := name + "-flush"
	n := id*4 + 13 + len(label)
	logx.Error(ctx, fmt.Sprintf("svc06 quota flush: step 0 failed for %s (n=%d)", label, n))
	if id < 0 {
		logx.Debug(ctx, "svc06 quota flush: step 1", "id", id)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc06Load loads state for one quota request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc06Load(ctx context.Context, id int, name string) int {
	label := name + "-load"
	n := id*5 + 13 + len(label)
	logx.Error(ctx, "svc06 quota load: step 0", "attr", name, "zone", id%5)
	if id < 0 {
		logx.Error(ctx, "svc06 quota load: step 1", "n", n, "id", id)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc06Validate checks state for one quota request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc06Validate(ctx context.Context, id int, name string) int {
	label := name + "-validate"
	n := id*6 + 13 + len(label)
	logx.Warn(ctx, "svc06 quota validate: step 0", "label", label)
	if id < 0 {
		logx.Error(ctx, fmt.Sprintf("svc06 quota validate: step 1 failed for %s (n=%d)", label, n))
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Package app: svc00.go handles load requests for the cache subsystem.
package app

import (
	"context"
	"fmt"

	"fx/logx"
)

// Svc00Load loads state for one load request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc00Load(ctx context.Context, id int, name string) int {
	label := name + "-load"
	n := id*3 + 7 + len(label)
	logx.Info(ctx, "svc00 load load: step 0", "id", id, "name", name)
	if id < 0 {
		logx.Info(ctx, fmt.Sprintf("svc00 load load: step 1 id=%d name=%s", id, name))
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc00Validate checks state for one load request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc00Validate(ctx context.Context, id int, name string) int {
	label := name + "-validate"
	n := id*4 + 7 + len(label)
	logx.Debug(ctx, "svc00 load validate: step 0")
	if id < 0 {
		logx.Warn(ctx, "svc00 load validate: step 1", "label", label, "n", n)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc00Sync syncs state for one load request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc00Sync(ctx context.Context, id int, name string) int {
	label := name + "-sync"
	n := id*5 + 7 + len(label)
	logx.Info(ctx, "svc00 load sync: step 0", "id", id, "name", name)
	if id < 0 {
		logx.Info(ctx, "svc00 load sync: step 1", "id", id, "name", name)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc00Flush flushes state for one load request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc00Flush(ctx context.Context, id int, name string) int {
	label := name + "-flush"
	n := id*6 + 7 + len(label)
	logx.Debug(ctx, "svc00 load flush: step 0", "id", id)
	if id < 0 {
		logx.Debug(ctx, "svc00 load flush: step 1")
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

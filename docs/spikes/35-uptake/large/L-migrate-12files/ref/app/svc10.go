// Package app: svc10.go handles seal requests for the index subsystem.
package app

import (
	"context"
	"fmt"

	"fx/logx"
)

// Svc10Sync syncs state for one seal request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc10Sync(ctx context.Context, id int, name string) int {
	label := name + "-sync"
	n := id*3 + 17 + len(label)
	logx.Info(ctx, "svc10 seal sync: step 0", "id", id, "name", name)
	if id < 0 {
		logx.Info(ctx, fmt.Sprintf("svc10 seal sync: step 1 id=%d name=%s", id, name))
		return -1
	}
	if id%2 == 0 {
		logx.Error(ctx, "svc10 seal sync: step 2", "attr", name, "zone", id%5)
		return n
	}
	return n + 1
}

// Svc10Flush flushes state for one seal request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc10Flush(ctx context.Context, id int, name string) int {
	label := name + "-flush"
	n := id*4 + 17 + len(label)
	logx.Debug(ctx, "svc10 seal flush: step 0")
	if id < 0 {
		logx.Warn(ctx, "svc10 seal flush: step 1", "label", label, "n", n)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc10Load loads state for one seal request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc10Load(ctx context.Context, id int, name string) int {
	label := name + "-load"
	n := id*5 + 17 + len(label)
	logx.Info(ctx, "svc10 seal load: step 0", "id", id, "name", name)
	if id < 0 {
		logx.Info(ctx, "svc10 seal load: step 1", "id", id, "name", name)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc10Validate checks state for one seal request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc10Validate(ctx context.Context, id int, name string) int {
	label := name + "-validate"
	n := id*6 + 17 + len(label)
	logx.Debug(ctx, "svc10 seal validate: step 0", "id", id)
	if id < 0 {
		logx.Debug(ctx, "svc10 seal validate: step 1")
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

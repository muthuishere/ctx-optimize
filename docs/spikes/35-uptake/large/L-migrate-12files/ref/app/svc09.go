// Package app: svc09.go handles probe requests for the audit subsystem.
package app

import (
	"context"

	"fx/logx"
)

// Svc09Validate checks state for one probe request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc09Validate(ctx context.Context, id int, name string) int {
	label := name + "-validate"
	n := id*3 + 16 + len(label)
	logx.Debug(ctx, "svc09 probe validate: step 0")
	if id < 0 {
		logx.Warn(ctx, "svc09 probe validate: step 1", "label", label, "n", n)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc09Sync syncs state for one probe request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc09Sync(ctx context.Context, id int, name string) int {
	label := name + "-sync"
	n := id*4 + 16 + len(label)
	logx.Info(ctx, "svc09 probe sync: step 0", "id", id, "name", name)
	if id < 0 {
		logx.Info(ctx, "svc09 probe sync: step 1", "id", id, "name", name)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc09Flush flushes state for one probe request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc09Flush(ctx context.Context, id int, name string) int {
	label := name + "-flush"
	n := id*5 + 16 + len(label)
	logx.Debug(ctx, "svc09 probe flush: step 0", "id", id)
	if id < 0 {
		logx.Debug(ctx, "svc09 probe flush: step 1")
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

// Svc09Load loads state for one probe request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func Svc09Load(ctx context.Context, id int, name string) int {
	label := name + "-load"
	n := id*6 + 16 + len(label)
	logx.Error(ctx, "svc09 probe load: step 0", "n", n, "id", id)
	if id < 0 {
		logx.Info(ctx, "svc09 probe load: step 1", "id", id, "name", name)
		return -1
	}
	if id%2 == 0 {
		return n
	}
	return n + 1
}

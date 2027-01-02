package filelock

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestOneHolderAtATime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "l")
	release, err := Acquire(path, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	slow := 0
	if _, err := Acquire(path, 60*time.Millisecond, 10*time.Millisecond, func() { slow++ }); !errors.Is(err, ErrBusy) {
		t.Fatalf("second holder: %v", err)
	}
	if slow != 1 {
		t.Fatalf("a slow wait is said once, got %d", slow)
	}
	release()
	again, err := Acquire(path, 0, 0, nil)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	again()
}

// A waiter that gets the lock of a file that is gone must lock the new one.
func TestTheLockFollowsTheName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("an open file cannot be removed")
	}
	path := filepath.Join(t.TempDir(), "l")
	first, err := Acquire(path, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan func())
	go func() {
		release, err := Acquire(path, 10*time.Second, time.Hour, nil)
		if err != nil {
			t.Error(err)
		}
		got <- release
	}()
	time.Sleep(30 * time.Millisecond)
	os.Remove(path)
	first()
	release := <-got
	if release == nil {
		t.Fatal("no lock")
	}
	defer release()
	if _, err := Acquire(path, 0, 0, nil); !errors.Is(err, ErrBusy) {
		t.Fatalf("the waiter locked a file nobody else can find: %v", err)
	}
}

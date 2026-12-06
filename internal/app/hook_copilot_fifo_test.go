//go:build !windows

package app

import (
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A FIFO swapped in after the vetting stat must not hang the hook: the open never blocks and the handle's mode is checked.
func TestCopilotSpillFIFOSwappedInAfterTheCheckNeitherHangsNorIsRead(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	tmp := pinCopilotTemp(t)
	content := seqText(60000)
	spill := writeSpill(t, tmp, content)
	copilotAfterLstat = func() {
		os.Remove(spill)
		if err := syscall.Mkfifo(spill, 0o600); err != nil {
			t.Errorf("mkfifo: %v", err)
		}
	}
	defer func() { copilotAfterLstat = nil }()
	payload := stubPayload(t, stubFor(t, spill, first500(content), 500))
	done := make(chan string, 1)
	go func() { done <- runHook(t, payload, copilotPost...) }()
	select {
	case out := <-done:
		if strings.TrimSpace(out) != "" {
			t.Fatalf("a FIFO must be refused, got %q", out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the hook blocked on a FIFO")
	}
	if len(artifactFiles(t, store)) != 0 {
		t.Fatal("nothing may be stored")
	}
}

// And a FIFO that is already there when the hook looks is refused by the stat.
func TestCopilotSpillFIFOInPlaceIsRefused(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	tmp := pinCopilotTemp(t)
	spill := tmp + "/" + copilotSpillName
	if err := syscall.Mkfifo(spill, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan string, 1)
	go func() {
		done <- runHook(t, stubPayload(t, stubFor(t, spill, strings.Repeat("a", 500), 500)), copilotPost...)
	}()
	select {
	case out := <-done:
		if strings.TrimSpace(out) != "" {
			t.Fatalf("got %q", out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the hook blocked on a FIFO")
	}
}

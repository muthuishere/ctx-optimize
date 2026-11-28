package compress

import (
	"fmt"
	"strings"
	"testing"
)

// bigLog is a plain log of n distinct lines with one ERROR in the middle.
func bigLog(n int) (string, int) {
	var b strings.Builder
	errAt := n/2 + 7
	for i := 1; i <= n; i++ {
		if i == errAt {
			fmt.Fprintf(&b, "2026-11-28T00:00:%05d ERROR payment-svc: charge failed for order %d: card_declined (code E4217)\n", i, i)
			continue
		}
		fmt.Fprintf(&b, "2026-11-28T00:00:%05d INFO worker-%d processed batch %d in %dms checksum=%08x ok\n", i, i%13, i, (i*37)%900, (i*2654435761)%4294967296)
	}
	return b.String(), errAt
}

// Every line preview leads with the pointer (ADR 2026-11-28-hint-first).
func TestLinePreviewPointerFirst(t *testing.T) {
	text, _ := bigLog(2000)
	code := 3
	d := Decide(t.TempDir(), Input{Command: "cat x.log", Text: text, ExitCode: &code}, Options{}, 7)
	if !d.Changed {
		t.Fatal("not compressed")
	}
	ls := strings.SplitN(d.Out, "\n", 4)
	if !strings.HasPrefix(ls[0], "Original: ") || !strings.HasPrefix(ls[1], "Read specific lines: ctx-optimize read-lines ") || ls[2] != "exit status: 3" {
		t.Fatalf("head is not pointer-first:\n%s", strings.Join(ls[:3], "\n"))
	}
	if strings.Contains(ls[3], "Original: ") {
		t.Error("pointer repeated after the preview")
	}
}

// A spilled Claude result: the whole answer fits the visible head, pointer
// first, and the error line (with its number) is inside it.
func TestHeadBytesFitsPointerAndError(t *testing.T) {
	text, errAt := bigLog(40000)
	zero := 0
	d := Decide(t.TempDir(), Input{Command: "cat f4m.log", Text: text, ExitCode: &zero, HeadBytes: ClaudeSpillHead}, Options{}, 7)
	if !d.Changed {
		t.Fatal("not compressed")
	}
	if len(d.Out) > ClaudeSpillHead {
		t.Errorf("answer %d bytes, head budget %d", len(d.Out), ClaudeSpillHead)
	}
	if !strings.HasPrefix(d.Out, "Original: ") || !strings.Contains(d.Out, "read-lines ") {
		t.Errorf("pointer missing from the head:\n%s", d.Out)
	}
	if want := fmt.Sprintf("%d | ", errAt); !strings.Contains(d.Out, want+"2026-11-28T00:00:") || !strings.Contains(d.Out, "ERROR payment-svc") {
		t.Errorf("error line %d not in the head:\n%s", errAt, d.Out)
	}
	// without the budget the same input is the full 100-line preview, still pointer first
	d2 := Decide(t.TempDir(), Input{Command: "cat f4m.log", Text: text, ExitCode: &zero}, Options{}, 7)
	if len(d2.Out) <= ClaudeSpillHead || !strings.HasPrefix(d2.Out, "Original: ") {
		t.Errorf("unbudgeted preview: %d bytes", len(d2.Out))
	}
}

package storecap

import (
	"os"
	"testing"
)

// TestMeasureCopy times the size walk on a COPY of a real store root (e.g. an
// APFS clone: cp -Rc ~/ctxoptimize <scratch>). Skipped unless
// CTX_STORECAP_MEASURE names the copy. It only reads; never point it at a live root.
func TestMeasureCopy(t *testing.T) {
	dir := os.Getenv("CTX_STORECAP_MEASURE")
	if dir == "" {
		t.Skip("set CTX_STORECAP_MEASURE to a copy of a store root")
	}
	for i := 0; i < 5; i++ {
		n, d, err := Measure(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("run %d: %d bytes in use, walk %v", i, n, d)
	}
	p, err := MakePlan(Input{Root: dir, CapBytes: 1 << 60})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("plan: %d top-level entries, size %d, walk %v, items %d", p.Entries, p.Size, p.WalkTime, len(p.Items))
}

package storecap

import (
	"testing"
	"time"
)

// BenchmarkDueNotDue is the cost the automatic path adds to up/add/sync when
// the last check was recent and under the cap: one small file read.
func BenchmarkDueNotDue(b *testing.B) {
	root := b.TempDir()
	now := time.Now()
	RecordCheck(root, 50, 100, now)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if Due(root, 100, now.Add(time.Minute)) {
			b.Fatal("due")
		}
	}
}

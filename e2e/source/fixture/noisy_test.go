package noisy

import (
	"fmt"
	"testing"
)

// A deliberately chatty suite: 40 tests log 150 lines each (6,000 lines of
// progress noise) and three of them fail.
func TestSuite(t *testing.T) {
	for i := 1; i <= 40; i++ {
		i := i
		t.Run(fmt.Sprintf("case%02d", i), func(t *testing.T) {
			for j := 1; j <= 150; j++ {
				fmt.Printf("step %03d.%03d: processing record batch with checksum %08x and verbose progress detail\n", i, j, i*7919+j*104729)
			}
			if i == 7 || i == 21 || i == 33 {
				t.Errorf("case%02d: expected total 100, got %d", i, 100-i)
			}
		})
	}
}

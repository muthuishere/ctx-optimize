package code

// The parse memory ceiling (ADR 2027-01-02-native-parsers). The wasm engine has
// one of its own, 1 GB a parser instance; the native engine takes this one.

import (
	"fmt"
	"os"
	"strconv"
)

// LimitEnv overrides the memory one file's parse may hold, in MB.
const LimitEnv = "CTX_OPTIMIZE_PARSE_MAX_MB"

const maxParseMB = 1024

// ParseSignature names what parses and under what limit, so that what was read
// under another is read again: a file skipped for its size is retried when the
// limit changes. It is empty for the wasm engine, whose limit never changes.
// The error is a bad LimitEnv, whichever the engine.
func ParseSignature() (string, error) { return engineSignature() }

// parseLimitMB is fixed for a machine or container, never what happens to be
// free: the same repo there always gives the same graph. 1 GB, or a quarter of
// the memory when that is less.
func parseLimitMB(memory uint64) (int, error) {
	if v, set := os.LookupEnv(LimitEnv); set {
		mb, err := strconv.Atoi(v)
		if err != nil || mb < 1 || mb > 1<<20 {
			return 0, fmt.Errorf("%s=%q: want a whole number of MB, from 1 to %d", LimitEnv, v, 1<<20)
		}
		return mb, nil
	}
	if quarter := memory / 4 >> 20; memory > 0 && quarter < maxParseMB {
		return max(int(quarter), 1), nil
	}
	return maxParseMB, nil
}

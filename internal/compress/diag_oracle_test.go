package compress

import (
	"regexp"
	"strings"
	"testing"
)

// The regexps diagFlags replaced, kept as the oracle for the hand-written scanner.
var (
	oracleErr  = regexp.MustCompile(`(?i)\b(error|errors|err|fatal|panic|panicked|exception|traceback|failed|failure|failures|fail|denied|refused|timeout|timed out|segfault|aborted|assertion)\b`)
	oracleCls  = regexp.MustCompile(`\b[A-Z]\w*(Exception|Error)\b`)
	oracleWarn = regexp.MustCompile(`(?i)\b(warn|warns|warning|warnings|deprecated|deprecation)\b|\b\w+warning\b`)
	oracleVerd = regexp.MustCompile(`(?i)\b(passed|succeeded|successful|success|summary)\b`)
)

func oracleFlags(l string) uint8 {
	var f uint8
	switch {
	case oracleErr.MatchString(l) || oracleCls.MatchString(l):
		f |= fErr
	case oracleWarn.MatchString(l) || warnLogRE.MatchString(l):
		f |= fWarn
	}
	if oracleVerd.MatchString(l) {
		f |= fSummary
	}
	return f
}

func TestScannerMatchesRegexpOracle(t *testing.T) {
	extra := []string{"timed out waiting", "it timed  out", "timed-out", "TIMED OUT", "Timeout", "UserWarning: x", "xWARNING y", "warning", "Warning:",
		"NullPointerException", "Exception", "ValueError: x", "Error", "myError", "terror", "errorless", "std_err", "über error ünder", "W/Tag(12): x", "W/o doubt",
		"level=warn", "[WARN]", "0 errors, 3 warnings", "Build SUCCESS", "x_warning", "é warning", ""}
	var lines []string
	for _, n := range []string{"gcc-build.txt", "gotest-failing.txt", "jest-failing.txt", "pytest-failing.txt", "ls-long.txt", "grep-rn.txt", "git-log.txt", "refused-loop.txt"} {
		lines = append(lines, Lines(loadFixture(t, n))...)
	}
	lines = append(lines, extra...)
	for _, l := range lines {
		if g, w := diagFlags(l), oracleFlags(l); g != w {
			t.Errorf("%q: scanner %b, regexp %b", l, g, w)
		}
	}
	_ = strings.ToLower
}

package app

import "regexp"

// A command that sends its output to a file (> f, >> f, 2> f, &> f, | tee f). Its
// result reaches the host nearly empty, so a hook has nothing to compress; the
// audit row says so (reason "redirected") instead of a bare "below-threshold".
var (
	redirectRE = regexp.MustCompile(`(?:^|[^<>&0-9])(?:[0-9]|&)?>>?[ \t]*([^&\s>|;()]+)`)
	teeRE      = regexp.MustCompile(`\|[ \t]*tee\b(?:[ \t]+-[A-Za-z]+)*[ \t]+([^\s;|&]+)`)
)

// redirectsToFile reports whether cmd writes its output to a real file
// (/dev/null does not count: nothing is kept there).
func redirectsToFile(cmd string) bool {
	for _, re := range []*regexp.Regexp{redirectRE, teeRE} {
		for _, m := range re.FindAllStringSubmatch(cmd, -1) {
			if m[1] != "/dev/null" && m[1] != "NUL" {
				return true
			}
		}
	}
	return false
}

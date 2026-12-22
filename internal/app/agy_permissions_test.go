package app

import "testing"

// The image redirect is allowed only when every running agy's command line is
// certain and holds only harmless flags.
func TestAgyCommandLinesAllowList(t *testing.T) {
	for _, c := range []struct {
		ps   string
		want string
	}{
		{"", "session-uncertain"},
		{"/usr/sbin/cupsd -l\nvim notes", "session-uncertain"},
		{"node /opt/agy/cli.js --settings x", "session-uncertain"},
		{"/usr/sbin/cupsd -l\nagy -p x", ""},
		{"agy", ""},
		{"/Users/a/.local/bin/agy -p run --output-format=stream-json -model m --new-project --add-dir /tmp/x", ""},
		{"agy -settings {}", "session-settings"},
		{"agy --settings={}", "session-settings"},
		{"agy -settings=/tmp/s.json", "session-settings"},
		{"agy --settings /tmp/s.json", "session-settings"},
		{"agy -gemini_dir /tmp/g", "session-settings"},
		{"agy --gemini_dir=/tmp/g", "session-settings"},
		{"agy -p hi --some-new-flag", "session-settings"},
		{"agy --dangerously-skip-permissions", "session-settings"},
		{"agy -p hi -- more", "session-settings"},
		{"/Users/a b/bin/agy -p hi", "session-uncertain"},
		{"/Applications/My Tools/agy", "session-uncertain"},
		{"/bin/x\n/Users/a/agy dir/agy --settings x", "session-settings"},
	} {
		if got := agyCommandLines(c.ps); got != c.want {
			t.Errorf("%q: %q, want %q", c.ps, got, c.want)
		}
	}
}

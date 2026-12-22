package app

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"strings"
)

// agy's script mode is run_workflow (a Python script). Where AGY enables
// call_tool for it, the script, not the model, reads a tool's result, and a
// preview there would break the program. The PostToolUse payload carries no
// field that says so, and call_tool could not be enabled on the builds we could
// drive (1.6.2), so the guard is deliberately wide: once a conversation has
// started a workflow whose script names call_tool (or lives in a file we do not
// open), its results are left alone.
const agyTranscriptMax = 64 << 20

func agyScriptPossible(transcript string) bool {
	if transcript == "" {
		return false
	}
	f, err := os.Open(transcript)
	if err != nil {
		return false // no signal: behave as before
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || fi.Size() > agyTranscriptMax {
		return true
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), agyTranscriptMax)
	for sc.Scan() {
		if !bytes.Contains(sc.Bytes(), []byte(`"run_workflow"`)) {
			continue
		}
		var step struct {
			Calls []struct {
				Name string         `json:"name"`
				Args map[string]any `json:"args"`
			} `json:"tool_calls"`
		}
		if json.Unmarshal(sc.Bytes(), &step) != nil {
			continue
		}
		for _, c := range step.Calls {
			if c.Name != "run_workflow" {
				continue
			}
			script, _ := c.Args["Script"].(string)
			if file, _ := c.Args["ScriptPath"].(string); file != "" || strings.Contains(script, "call_tool") {
				return true
			}
		}
	}
	return false
}

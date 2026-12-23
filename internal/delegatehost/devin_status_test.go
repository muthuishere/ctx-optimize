package delegatehost

import (
	"os"
	"testing"
)

// ADR 2026-12-23 item 4: a configured agent.subagent_model is what model-less workers run
// on, so status must show it and say where it comes from.
func TestDevinStatusShowsConfiguredSubagentModel(t *testing.T) {
	d := newTestDevinAdapter(t)
	if err := os.WriteFile(d.configPath(), []byte(`{"agent":{"subagent_model":"some-low"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Apply(d.DefaultConfig(), false); err != nil {
		t.Fatal(err)
	}
	st, err := d.Status()
	if err != nil || st.SubagentModel != "some-low" || st.SubagentModelSource != "agent.subagent_model" {
		t.Fatalf("err=%v model=%q source=%q", err, st.SubagentModel, st.SubagentModelSource)
	}
	// A worker that names its own model is shown, with the config value beside the source.
	if err := os.WriteFile(d.agentPath("ctx-scout"), []byte("---\nname: ctx-scout\nmodel: other\n---\n"+ManagedMarker+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err = d.Status()
	if err != nil || st.SubagentModel != "other" || st.SubagentModelSource != "worker files; agent.subagent_model=some-low" {
		t.Fatalf("err=%v model=%q source=%q", err, st.SubagentModel, st.SubagentModelSource)
	}
}

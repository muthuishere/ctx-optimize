package littlemodel_test

// A whole flow in a program that is not Go: jobs are added, taken, finished,
// and a worker may crash. No job may be lost or done twice.

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	lm "github.com/muthuishere/littlemodel"
)

type jobs struct{ Waiting, Running, Done string }

func jobModel() lm.Model[jobs, string] {
	has := func(s jobs, id string) bool { return strings.Contains(s.Waiting+s.Running+s.Done, id) }
	return lm.Model[jobs, string]{
		Init:    []jobs{{}},
		Actions: func(jobs) []string { return []string{"add a", "add b", "add c", "take", "finish", "crash"} },
		Step: func(s jobs, a string) (jobs, bool) {
			switch a {
			case "take":
				if s.Running != "" || s.Waiting == "" {
					return s, false
				}
				s.Running, s.Waiting = s.Waiting[:1], s.Waiting[1:]
			case "finish":
				if s.Running == "" {
					return s, false
				}
				s.Done, s.Running = sorted(s.Done+s.Running), ""
			case "crash":
				if s.Running == "" {
					return s, false
				}
				s.Waiting, s.Running = s.Waiting+s.Running, ""
			default:
				id := strings.TrimPrefix(a, "add ")
				if has(s, id) {
					return s, false
				}
				s.Waiting += id
			}
			return s, true
		},
		Check: func(before jobs, _ string, after jobs) string {
			for _, id := range []string{"a", "b", "c"} {
				n := strings.Count(after.Waiting+after.Running+after.Done, id)
				if has(before, id) && n != 1 || n > 1 {
					return "job " + id + " was lost or doubled"
				}
			}
			return ""
		},
		Reached: map[string]func(jobs, string, jobs) bool{
			"a worker crashed": func(_ jobs, a string, _ jobs) bool { return a == "crash" },
			"all jobs done":    func(_ jobs, _ string, s jobs) bool { return len(s.Done) == 3 },
		},
		CanReach: func(s jobs) bool { return s.Waiting+s.Running == "" },
	}
}

func sorted(s string) string {
	b := []byte(s)
	slices.Sort(b)
	return string(b)
}

func node(t *testing.T, env ...string) *lm.Program[jobs, string] {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		if os.Getenv("LITTLEMODEL_NEED_NODE") != "" {
			t.Fatal(err)
		}
		t.Skip("needs node: the JavaScript job queue was NOT checked")
	}
	return &lm.Program[jobs, string]{Args: []string{"node", "testdata/jobs.js"}, Env: env}
}

func TestNodeJobQueue(t *testing.T) {
	r := lm.Check(t, jobModel(), node(t), lm.Options{})
	t.Logf("MODEL node job queue: %v", r)
	t.Logf("MODEL jobs alone: %v", lm.Check(t, jobModel(), nil, lm.Options{}))
	lm.Check(t, jobModel(), node(t), lm.Options{Walks: 20, Length: 15})
	lm.Breaks(t, jobModel(), node(t, "JOBS_BUG=lost"), lm.Options{})
}

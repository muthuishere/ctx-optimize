package modelcheck_test

// The system under test can be another program: here a queue server, which is
// this test binary started again, spoken to in JSON lines.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/modelcheck"
)

const serverEnv = "MODELCHECK_QUEUE_SERVER"

type queue struct{ Items string } // at most three letters, oldest first

type request struct {
	Do   string // "reset", "push", "pop", "observe"
	Item string
}

func TestMain(m *testing.M) {
	if os.Getenv(serverEnv) != "" {
		serveQueue(os.Stdin, os.Stdout, os.Getenv(serverEnv) == "newest-first")
		return
	}
	os.Exit(m.Run())
}

// serveQueue is the program under test. With bug set it hands out the newest
// item instead of the oldest.
func serveQueue(in io.Reader, out io.Writer, bug bool) {
	var items []string
	sc := bufio.NewScanner(in)
	for sc.Scan() {
		var q request
		if json.Unmarshal(sc.Bytes(), &q) != nil {
			return
		}
		switch q.Do {
		case "reset":
			items = nil
		case "push":
			items = append(items, q.Item)
		case "pop":
			if bug {
				items = items[:len(items)-1]
			} else {
				items = items[1:]
			}
		}
		b, _ := json.Marshal(queue{strings.Join(items, "")})
		fmt.Fprintf(out, "%s\n", b)
	}
}

// child is the adapter: the three methods over the program's stdin and stdout.
type child struct {
	in   io.Writer
	out  *bufio.Reader
	last queue
}

func (c *child) ask(q request) error {
	b, _ := json.Marshal(q)
	if _, err := fmt.Fprintf(c.in, "%s\n", b); err != nil {
		return err
	}
	line, err := c.out.ReadBytes('\n')
	if err != nil {
		return err
	}
	return json.Unmarshal(line, &c.last)
}

func (c *child) Reset(queue) error     { return c.ask(request{Do: "reset"}) }
func (c *child) Apply(q request) error { return c.ask(q) }
func (c *child) Observe() (queue, error) {
	err := c.ask(request{Do: "observe"})
	return c.last, err
}

func start(t *testing.T, mode string) *child {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), serverEnv+"="+mode)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); cmd.Wait() })
	return &child{in: in, out: bufio.NewReader(out)}
}

func queueModel() modelcheck.Model[queue, request] {
	return modelcheck.Model[queue, request]{
		Init: []queue{{}},
		Actions: func(queue) []request {
			return []request{{Do: "push", Item: "a"}, {Do: "push", Item: "b"}, {Do: "pop"}}
		},
		Step: func(s queue, q request) (queue, bool) {
			if q.Do == "push" {
				return queue{s.Items + q.Item}, len(s.Items) < 3
			}
			if s.Items == "" {
				return s, false
			}
			return queue{s.Items[1:]}, true
		},
	}
}

func TestConformAnotherProcess(t *testing.T) {
	good := modelcheck.Conform(queueModel(), modelcheck.Bound{}, start(t, "ok"))
	t.Logf("MODEL queue process: %v", good)
	if good.Failure != nil {
		t.Fatal(good.Failure)
	}
	bad := modelcheck.Conform(queueModel(), modelcheck.Bound{}, start(t, "newest-first"))
	if bad.Failure == nil || len(bad.Failure.Path) != 3 {
		t.Fatalf("the planted bug needs push a, push b, pop: %v", bad.Failure)
	}
}

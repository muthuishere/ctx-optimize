package littlemodel_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	lm "github.com/muthuishere/littlemodel"
)

// The program under test is this test binary started again: a queue of at most
// three letters, speaking the protocol.

const mode = "LITTLEMODEL_TEST_QUEUE"

type queue struct{ Items string }

type message struct {
	Op     string
	State  *queue
	Action string
}

type server struct {
	items string
	bug   bool
}

// answer gives the reply line for one request line.
func (s *server) answer(line []byte) string {
	var q message
	if err := json.Unmarshal(line, &q); err != nil {
		return `{"error":"bad request"}`
	}
	switch {
	case q.Op == "reset":
		s.items = q.State.itemsOr("")
	case q.Op == "observe":
		b, _ := json.Marshal(map[string]any{"state": queue{s.items}})
		return string(b)
	case q.Action == "pop" && s.bug:
		s.items = s.items[:len(s.items)-1]
	case q.Action == "pop":
		s.items = s.items[1:]
	default:
		s.items += q.Action
	}
	return "{}"
}

func (q *queue) itemsOr(s string) string {
	if q == nil {
		return s
	}
	return q.Items
}

func TestMain(m *testing.M) {
	if how := os.Getenv(mode); how != "" {
		serve(how, os.Stdin, os.Stdout)
		return
	}
	os.Exit(m.Run())
}

func serve(how string, in io.Reader, out io.Writer) {
	s := &server{bug: how == "newest-first"}
	if how == "deaf" { // never reads
		time.Sleep(2 * time.Minute)
	}
	sc := bufio.NewScanner(in)
	for sc.Scan() {
		reply := s.answer(sc.Bytes())
		switch {
		case how == "die" && strings.Contains(sc.Text(), "pop"):
			fmt.Fprintln(os.Stderr, "queue: out of cheese")
			os.Exit(3)
		case how == "hang" && strings.Contains(sc.Text(), "pop"):
			time.Sleep(2 * time.Minute)
		case how == "crlf":
			fmt.Fprintf(out, "\r\n%s\r\n", reply)
		case how == "garbage":
			fmt.Fprintln(out, "ready!")
		case how == "complains":
			fmt.Fprintln(out, `{"error":"not today"}`)
		case how == "silent-state":
			fmt.Fprintln(out, "{}")
		case how == "extra-field" && strings.Contains(reply, "state"):
			fmt.Fprintln(out, `{"state":{"Items":"","Lost":1}}`)
		default:
			fmt.Fprintln(out, reply)
		}
	}
}

func queueModel() lm.Model[queue, string] {
	return lm.Model[queue, string]{
		Init:    []queue{{}},
		Actions: func(queue) []string { return []string{"a", "b", "pop"} },
		Step: func(s queue, a string) (queue, bool) {
			if a != "pop" {
				return queue{s.Items + a}, len(s.Items) < 3
			}
			if s.Items == "" {
				return s, false
			}
			return queue{s.Items[1:]}, true
		},
	}
}

func program(how string) *lm.Program[queue, string] {
	return &lm.Program[queue, string]{Args: []string{os.Args[0]}, Env: []string{mode + "=" + how}, Timeout: 20 * time.Second}
}

const queueLine = "every state within the bound visited: states 15, steps 28, longest path 3"

func TestProgram(t *testing.T) {
	r := lm.Check(t, queueModel(), program("ok"), lm.Options{})
	want(t, r, queueLine)
	t.Logf("MODEL queue program: %v", r)
	want(t, lm.Check(t, queueModel(), program("crlf"), lm.Options{}), queueLine)
	bad := lm.Breaks(t, queueModel(), program("newest-first"), lm.Options{})
	if bad.Failure == nil || len(bad.Failure.Path) != 3 {
		t.Fatal("needs push a, push b, pop", bad.Failure)
	}
}

func TestProgramThatFails(t *testing.T) {
	for how, says := range map[string][]string{
		"die":          {"the program is gone", "exit status 3", "out of cheese"},
		"hang":         {"no answer in"},
		"deaf":         {"no answer in"},
		"garbage":      {"not JSON", "ready!"},
		"complains":    {"not today"},
		"silent-state": {"no state"},
		"extra-field":  {"does not fit the model"},
	} {
		t.Run(how, func(t *testing.T) {
			p := program(how)
			if how == "hang" || how == "deaf" {
				p.Timeout = 2 * time.Second
			}
			m := queueModel()
			if how == "deaf" { // more than a pipe holds
				m.Init = []queue{{strings.Repeat("a", 1<<22)}}
			}
			done := make(chan lm.Result[queue, string], 1)
			go func() { done <- lm.Run(m, p, lm.Options{}) }()
			select {
			case r := <-done:
				if r.Failure == nil || r.Failure.Kind != lm.Errored {
					t.Fatal(r, r.Failure)
				}
				for _, s := range says {
					if !strings.Contains(r.Failure.Rule, s) {
						t.Errorf("no %q in: %s", s, r.Failure.Rule)
					}
				}
			case <-time.After(time.Minute):
				t.Fatal("hung")
			}
		})
	}
}

func TestProgramStartsAgain(t *testing.T) {
	p := program("die")
	defer p.Close()
	if err := p.Reset(queue{}); err != nil {
		t.Fatal(err)
	}
	if err := p.Apply("pop"); err == nil {
		t.Fatal("it should have died")
	}
	if err := p.Reset(queue{"ab"}); err != nil {
		t.Fatal(err)
	}
	if s, err := p.Observe(); err != nil || s.Items != "ab" {
		t.Fatal(s, err)
	}
	if err := (&lm.Program[queue, string]{}).Reset(queue{}); err == nil {
		t.Fatal("no program named")
	}
}

func TestHTTP(t *testing.T) {
	serveAs := func(s *server) *lm.HTTP[queue, string] {
		h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			io.WriteString(w, s.answer(body))
		}))
		t.Cleanup(h.Close)
		return &lm.HTTP[queue, string]{URL: h.URL}
	}
	r := lm.Check(t, queueModel(), serveAs(&server{}), lm.Options{})
	want(t, r, queueLine)
	t.Logf("MODEL queue http: %v", r)
	lm.Breaks(t, queueModel(), serveAs(&server{bug: true}), lm.Options{})

	stop := make(chan struct{})
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			<-stop
			return
		}
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer broken.Close()
	defer close(stop)
	for url, says := range map[string]string{broken.URL: "status 500: boom", broken.URL + "/slow": "deadline"} {
		got := lm.Run(queueModel(), &lm.HTTP[queue, string]{URL: url, Timeout: time.Second}, lm.Options{})
		if got.Failure == nil || !strings.Contains(got.Failure.Rule, says) {
			t.Fatal(url, got.Failure)
		}
	}
}

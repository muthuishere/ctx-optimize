package expr

import (
	"errors"
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-9*math.Max(1, math.Abs(b)) }

func TestEvalValues(t *testing.T) {
	vars := map[string]float64{"x": 3, "y": 4, "_z1": -2}
	cases := []struct {
		src  string
		want float64
	}{
		{"1", 1}, {"1+2", 3}, {"1+2*3", 7}, {"(1+2)*3", 9}, {"10-4-3", 3}, {"100/10/5", 2},
		{"2^3^2", 512}, {"-2^2", -4}, {"2^-1", 0.5}, {"2^-1^2", 0.5}, {"--2", 2}, {"2--2", 4},
		{"2*-3", -6}, {".5+.25", 0.75}, {"1e3", 1000}, {"2.5e-2", 0.025}, {"1E+2", 100},
		{"x*x+y*y", 25}, {"sqrt(x*x+y*y)", 5}, {"_z1*2", -4}, {"abs(_z1)", 2},
		{"min(3,1,2)", 1}, {"max(3,1,2)", 3}, {"min(7)", 7}, {"max(x,y,5)", 5},
		{"sin(0)", 0}, {"cos(0)", 1}, {" 1 +\t2\n*3 ", 7}, {"((((1))))", 1}, {"0^0", 1},
	}
	for _, c := range cases {
		got, err := Eval(c.src, vars)
		if err != nil || !near(got, c.want) {
			t.Errorf("Eval(%q) = %v, %v; want %v", c.src, got, err, c.want)
		}
	}
}

func TestEvalSentinels(t *testing.T) {
	cases := []struct {
		src  string
		want error
	}{
		{"1/0", ErrDivZero}, {"0/0", ErrDivZero}, {"1/(2-2)", ErrDivZero}, {"1+q", ErrUnknownVar},
		{"foo(1)", ErrUnknownFunc}, {"Sin(1)", ErrUnknownFunc}, {"sin", ErrUnknownVar},
	}
	for _, c := range cases {
		_, err := Eval(c.src, nil)
		if !errors.Is(err, c.want) {
			t.Errorf("Eval(%q) err = %v, want %v", c.src, err, c.want)
		}
	}
}

func TestEvalOtherErrors(t *testing.T) {
	for _, src := range []string{"sqrt(-1)", "10^400", "sin(1,2)", "min()", "abs()", "cos(1,2,3)"} {
		if _, err := Eval(src, nil); err == nil {
			t.Errorf("Eval(%q) expected error", src)
		}
	}
}

func TestSyntaxErrorPositions(t *testing.T) {
	cases := []struct {
		src string
		pos int
	}{
		{"", 0}, {"1 +", 3}, {"(1+2", 4}, {"1+2)", 3}, {"2 3", 2}, {"2 $ 3", 2}, {"*2", 0},
		{"1 + * 2", 4}, {"max(1,)", 6}, {"sin(1", 5}, {"+1", 0}, {"1.2.3", 3},
	}
	for _, c := range cases {
		_, err := Eval(c.src, nil)
		var se *SyntaxError
		if !errors.As(err, &se) {
			t.Errorf("Eval(%q) err = %v, want *SyntaxError", c.src, err)
			continue
		}
		if se.Pos != c.pos {
			t.Errorf("Eval(%q) Pos = %d, want %d", c.src, se.Pos, c.pos)
		}
		if se.Error() == "" {
			t.Errorf("empty message for %q", c.src)
		}
	}
}

func TestSyntaxBeforeEval(t *testing.T) {
	_, err := Eval("1/0 +", nil)
	var se *SyntaxError
	if !errors.As(err, &se) {
		t.Fatalf("want syntax error, got %v", err)
	}
}

func TestLexNumbers(t *testing.T) {
	toks, err := lex("12 3.5 .5 1e3 2e")
	if err != nil {
		t.Fatal(err)
	}
	// 12, 3.5, .5, 1e3, 2, e, EOF
	if len(toks) != 7 || toks[3].num != 1000 || toks[4].text != "2" || toks[5].text != "e" {
		t.Fatalf("tokens = %+v", toks)
	}
}

func TestParserShape(t *testing.T) {
	n, err := parse("2^3^2")
	if err != nil {
		t.Fatal(err)
	}
	b, ok := n.(binNode)
	if !ok || b.op != '^' {
		t.Fatalf("root = %#v", n)
	}
	if _, ok := b.r.(binNode); !ok {
		t.Fatalf("^ must be right associative: %#v", n)
	}
	n, _ = parse("-2^2")
	if _, ok := n.(negNode); !ok {
		t.Fatalf("-2^2 root should be negation: %#v", n)
	}
}

func TestVarsNilAndIsolation(t *testing.T) {
	if v, err := Eval("2*3", nil); err != nil || v != 6 {
		t.Fatalf("nil vars: %v %v", v, err)
	}
	vars := map[string]float64{"a": 1}
	if _, err := Eval("a+1", vars); err != nil || len(vars) != 1 {
		t.Fatalf("vars mutated: %v", vars)
	}
}

func TestFuncsTable(t *testing.T) {
	cases := []struct {
		name string
		args []float64
		want float64
		bad  bool
	}{
		{"sin", []float64{0}, 0, false},
		{"cos", []float64{0}, 1, false},
		{"abs", []float64{-4}, 4, false},
		{"sqrt", []float64{9}, 3, false},
		{"sqrt", []float64{-9}, 0, true},
		{"min", []float64{4, 2, 8}, 2, false},
		{"max", []float64{4, 2, 8}, 8, false},
		{"min", []float64{-1}, -1, false},
	}
	for _, c := range cases {
		got, err := funcs[c.name].fn(c.args)
		if (err != nil) != c.bad || (!c.bad && !near(got, c.want)) {
			t.Errorf("%s%v = %v, %v; want %v (bad=%v)", c.name, c.args, got, err, c.want, c.bad)
		}
	}
}

func TestErrorWrapping(t *testing.T) {
	_, err := Eval("1+missing", nil)
	if !errors.Is(err, ErrUnknownVar) || err.Error() == ErrUnknownVar.Error() {
		t.Fatalf("expected wrapped unknown var with name, got %v", err)
	}
	_, err = Eval("nofunc(1)", nil)
	if !errors.Is(err, ErrUnknownFunc) {
		t.Fatalf("got %v", err)
	}
	var se *SyntaxError
	if _, err = Eval("(", nil); !errors.As(err, &se) || se.Pos != 1 {
		t.Fatalf("got %v", err)
	}
}

func TestUnknownFuncBeforeArgs(t *testing.T) {
	_, err := Eval("nofunc(1/0)", nil)
	if !errors.Is(err, ErrUnknownFunc) {
		t.Fatalf("unknown function must be reported before args are evaluated: %v", err)
	}
}

func TestLexErrors(t *testing.T) {
	for _, src := range []string{"@", "1 ? 2", "a & b"} {
		if _, err := lex(src); err == nil {
			t.Errorf("lex(%q) expected error", src)
		}
	}
}

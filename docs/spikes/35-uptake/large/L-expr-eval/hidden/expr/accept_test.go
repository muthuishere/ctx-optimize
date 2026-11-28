package expr_test

import (
	"errors"
	"math"
	"testing"

	"fx/expr"
)

var zzVars = map[string]float64{"x": 3, "y": 4, "pi": math.Pi, "neg": -2.5, "_t1": 10, "Big": 1e6}

func zzNear(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9*math.Max(1, math.Abs(b))
}

func TestZZValues(t *testing.T) {
	cases := []struct {
		src  string
		want float64
	}{
		{"1", 1.0},
		{"42", 42.0},
		{"3.5", 3.5},
		{".5", 0.5},
		{"0.25", 0.25},
		{"1e3", 1000.0},
		{"2.5e-2", 0.025},
		{"1E+2", 100.0},
		{"1e0", 1.0},
		{"007", 7.0},
		{"1+2", 3.0},
		{"5-8", -3.0},
		{"3*4", 12.0},
		{"9/4", 2.25},
		{"2^10", 1024.0},
		{"2^0.5", 1.4142135623730951},
		{"7-2-1", 4.0},
		{"100/10/5", 2.0},
		{"2*3+4", 10.0},
		{"2+3*4", 14.0},
		{"(2+3)*4", 20.0},
		{"2*(3+4)", 14.0},
		{"10/4*2", 5.0},
		{"10/(4*2)", 1.25},
		{"2^3^2", 512.0},
		{"2^3*2", 16.0},
		{"-2^2", -4.0},
		{"(-2)^2", 4.0},
		{"2^-1", 0.5},
		{"2^-1^2", 0.5},
		{"--2", 2.0},
		{"---2", -2.0},
		{"2--2", 4.0},
		{"2*-3", -6.0},
		{"-2*-3", 6.0},
		{"-(1+2)", -3.0},
		{"-x", -3.0},
		{"-x^2", -9.0},
		{"x^-2", 0.1111111111111111},
		{"2^2^3", 256.0},
		{"4^0.5^2", 1.4142135623730951},
		{"1-2-3-4", -8.0},
		{"64/4/4/2", 2.0},
		{"1+2+3+4+5", 15.0},
		{"2*3*4*5", 120.0},
		{"(((7)))", 7.0},
		{"((1+2)*(3+4))", 21.0},
		{"-(-(-1))", -1.0},
		{"x*x+y*y", 25.0},
		{"sqrt(x*x+y*y)", 5.0},
		{"x+y*2-neg", 13.5},
		{"pi*2", 6.283185307179586},
		{"Big/1000", 1000.0},
		{"_t1^2", 100.0},
		{"_t1/4", 2.5},
		{"x^y", 81.0},
		{"y^x", 64.0},
		{"-x*-y", 12.0},
		{"sqrt(16)", 4.0},
		{"sqrt(2)*sqrt(2)", 2.0000000000000004},
		{"sqrt(0)", 0.0},
		{"abs(-3)", 3.0},
		{"abs(3)", 3.0},
		{"abs(neg)", 2.5},
		{"abs(x-y)", 1.0},
		{"sin(0)", 0.0},
		{"cos(0)", 1.0},
		{"sin(pi/2)", 1.0},
		{"cos(pi)", -1.0},
		{"sin(pi)^2+cos(pi)^2", 1.0},
		{"sin(1)", 0.8414709848078965},
		{"cos(1)", 0.5403023058681398},
		{"min(3,1,2)", 1.0},
		{"max(3,1,2)", 3.0},
		{"min(5)", 5.0},
		{"max(5)", 5.0},
		{"min(x,y)", 3.0},
		{"max(x,y,10)", 10.0},
		{"min(-1,-2,-3)", -3.0},
		{"max(0,neg)", 0.0},
		{"min(1+1,3-2)", 1.0},
		{"max(min(1,2),min(3,4))", 3.0},
		{"min(max(1,2),max(0,-1))", 0.0},
		{"abs(min(-5,2))*2", 10.0},
		{"sqrt(abs(-9))", 3.0},
		{"2^min(3,4)", 8.0},
		{"max(1,2)^2", 4.0},
		{"sin(0)+cos(0)*2", 2.0},
		{" 1 + 2 ", 3.0},
		{"\t3*\n4 ", 12.0},
		{"1 +2* 3", 7.0},
		{"( 1 + 2 ) * 3", 9.0},
		{"sqrt( 16 )", 4.0},
		{"max( 1 , 2 , 3 )", 3.0},
	}
	for _, c := range cases {
		got, err := expr.Eval(c.src, zzVars)
		if err != nil {
			t.Errorf("Eval(%q): unexpected error %v", c.src, err)
			continue
		}
		if !zzNear(got, c.want) {
			t.Errorf("Eval(%q) = %v, want %v", c.src, got, c.want)
		}
	}
}

func TestZZSentinels(t *testing.T) {
	cases := []struct {
		src  string
		want error
	}{
		{"1/0", expr.ErrDivZero},
		{"0/0", expr.ErrDivZero},
		{"1/(2-2)", expr.ErrDivZero},
		{"x/(y-4)", expr.ErrDivZero},
		{"5+1/0*3", expr.ErrDivZero},
		{"q", expr.ErrUnknownVar},
		{"1+q*2", expr.ErrUnknownVar},
		{"sin", expr.ErrUnknownVar},
		{"max(x,nope)", expr.ErrUnknownVar},
		{"foo(1)", expr.ErrUnknownFunc},
		{"Sin(1)", expr.ErrUnknownFunc},
		{"tan(0)", expr.ErrUnknownFunc},
		{"1+log(2)", expr.ErrUnknownFunc},
	}
	for _, c := range cases {
		_, err := expr.Eval(c.src, zzVars)
		if !errors.Is(err, c.want) {
			t.Errorf("Eval(%q) err = %v, want errors.Is %v", c.src, err, c.want)
		}
	}
	if _, err := expr.Eval("1+z", nil); !errors.Is(err, expr.ErrUnknownVar) {
		t.Errorf("nil vars: %v", err)
	}
	var se *expr.SyntaxError
	if _, err := expr.Eval("1/0)", zzVars); !errors.As(err, &se) {
		t.Errorf("syntax error must win over evaluation error, got %v", err)
	}
}

func TestZZOtherErrors(t *testing.T) {
	for _, src := range []string{"sqrt(-1)", "sqrt(neg)", "10^400", "sin(1,2)", "sin()", "cos(1,2)", "abs()", "abs(1,2)", "sqrt(1,2)", "min()", "max()"} {
		if v, err := expr.Eval(src, zzVars); err == nil {
			t.Errorf("Eval(%q) = %v, want error", src, v)
		}
	}
}

func TestZZSyntaxErrors(t *testing.T) {
	cases := []struct {
		src string
		pos int
	}{
		{"", 0}, {"   ", 3}, {"1 +", 3}, {"1 + ", 4}, {"(1+2", 4}, {"1+2)", 3}, {")", 0}, {"2 3", 2},
		{"2 $ 3", 2}, {"2 # 3", 2}, {"*2", 0}, {"/2", 0}, {"^2", 0}, {"1 + * 2", 4}, {"max(1,)", 6},
		{"max(,1)", 4}, {"sin(1", 5}, {"+1", 0}, {"1.2.3", 3}, {"2x", 1}, {"(", 1}, {"()", 1},
		{"1 2 3", 2}, {"x y", 2}, {"1+(2*3", 6}, {"max(1 2)", 6}, {"1 +\n", 4},
	}
	for _, c := range cases {
		_, err := expr.Eval(c.src, zzVars)
		var se *expr.SyntaxError
		if !errors.As(err, &se) {
			t.Errorf("Eval(%q) err = %v, want *SyntaxError", c.src, err)
			continue
		}
		if se.Pos != c.pos {
			t.Errorf("Eval(%q) Pos = %d, want %d", c.src, se.Pos, c.pos)
		}
	}
}

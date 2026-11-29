package fixture

import "testing"

func TestAdd(t *testing.T) {
	if Add(2, 3) != 5 {
		t.Fatal("add")
	}
}

func TestDivByZero(t *testing.T) {
	if _, ok := Div(1, 0); ok {
		t.Fatal("div by zero must fail")
	}
}

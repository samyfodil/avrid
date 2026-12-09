package decimal

import "testing"

// TestDecimal checks parsing, arithmetic and writing against what Chrome
// 143 writes in validation messages and range values.
func TestDecimal(t *testing.T) {
	p := func(s string) Decimal { return Parse([]byte(s)) }
	for _, c := range []struct{ in, want string }{
		{"1e3", "1e+3"}, {"1.50", "1.5"}, {"0.000001", "0.000001"}, {"1e21", "1e+21"}, {"12345.5", "12345.5"},
		{"-0.5", "-0.5"}, {"0", "0"}, {"007", "7"}, {"1.", "NaN"}, {"+1", "1"}, {"1e", "NaN"}, {".5", "0.5"},
		{"0.0000001", "1e-7"}, {"123456789012345678901", "1.23456789012345678e+20"},
	} {
		if got := p(c.in).String(); got != c.want {
			t.Errorf("%s: %s, want %s", c.in, got, c.want)
		}
	}
	step := p("0.1")
	if got := p("0.35").Div(step).Round().Mul(step).String(); got != "0.4" {
		t.Errorf("0.35 by step 0.1: %s, want 0.4", got)
	}
	if got := p("0.5").Add(p("3").Sub(p("0.5")).Div(Int(1)).Round()).String(); got != "3.5" {
		t.Errorf("3 by step 1 from 0.5: %s, want 3.5", got)
	}
	if got := p("0.1").Add(p("0.25")).String(); got != "0.35" {
		t.Errorf("0.1+0.25: %s, want 0.35", got)
	}
	if got := Float(0.1).String(); got != "0.1" {
		t.Errorf("Float(0.1): %s", got)
	}
	if got := Int(0).Neg().Serialize(nil); string(got) != "-0" {
		t.Errorf("-0 serialized as %s", got)
	}
	if !p("-1").Less(p("0.5")) || p("2").Less(p("2")) || !p("1e3").Equal(p("1000")) {
		t.Error("comparisons")
	}
	if got := p("7").Rem(p("2")).String(); got != "1" {
		t.Errorf("7 rem 2: %s", got)
	}
}

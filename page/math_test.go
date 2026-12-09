package page

import (
	"strings"
	"testing"
	"time"
)

// TestMathNestingIsPolynomial keeps math nested in math, through table
// cells, text with inline blocks and rows of stretchy operators, from
// being laid out a number of times exponential in the depth.
func TestMathNestingIsPolynomial(t *testing.T) {
	const depth = 60
	var b strings.Builder
	b.WriteString("<math>")
	for i := range depth {
		switch i % 3 {
		case 0:
			b.WriteString(`<mtable><mtr><mtd><mo>(</mo>`)
		case 1:
			b.WriteString(`<mtext><span style="display:inline-block"><math><mrow><mo>(</mo>`)
		default:
			b.WriteString(`<mrow><mo>[</mo><mspace width="1px"></mspace>`)
		}
	}
	b.WriteString("<mi>x</mi>")
	for i := depth - 1; i >= 0; i-- {
		switch i % 3 {
		case 0:
			b.WriteString(`</mtd></mtr></mtable>`)
		case 1:
			b.WriteString(`</mrow></math></span></mtext>`)
		default:
			b.WriteString(`<mo>]</mo></mrow>`)
		}
	}
	b.WriteString("</math>")
	start := time.Now()
	p, err := Load([]byte(b.String()), Options{Width: 800})
	if err != nil {
		t.Fatal(err)
	}
	p.Close()
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("math nested %d deep took %v", depth, d)
	}
}

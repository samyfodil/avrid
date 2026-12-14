package page

import (
	"html"
	"strconv"
	"strings"
	"testing"
)

// TestMathFunctionsChrome checks round(), mod(), rem(), the trigonometric
// functions, pow(), sqrt(), hypot(), log(), exp() and same-type ratios, and
// math functions where an integer goes, against Chrome's computed values;
// and those of percentages, which a calc program resolves in layout,
// against Chrome's boxes.
func TestMathFunctionsChrome(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<!doctype html><body style="font-size:16px">`)
	for i, c := range mathValues {
		b.WriteString(`<div id=m` + strconv.Itoa(i) + ` style="` + c[0] + `:` + html.EscapeString(c[1]) + `"></div>`)
	}
	b.WriteString(`<div style="width:403px;margin:-8px">`)
	for i, c := range mathBoxes {
		b.WriteString(`<div id=b` + strconv.Itoa(i) + ` style="height:2px;` + c.prop + `:` + html.EscapeString(c.value) + `"></div>`)
	}
	b.WriteString(`</div>`)
	p, err := Open([]byte(b.String()), Options{Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for i, c := range mathValues {
		if got := p.ElementByID("m" + strconv.Itoa(i)).ComputedStyle(c[0]); got != c[2] {
			t.Errorf("%s: %s: %q, want %q", c[0], c[1], got, c[2])
		}
	}
	for i, c := range mathBoxes {
		x, _, w, _, _ := p.ElementByID("b" + strconv.Itoa(i)).Bounds()
		if x != c.x || w != c.w {
			t.Errorf("%s: %s: x %v width %v, want %v %v", c.prop, c.value, x, w, c.x, c.w)
		}
	}
}

// Chrome's.
var mathValues = [...][3]string{
	{"width", "round(33.3px, 5px)", "35px"},
	{"width", "calc(mod(17px, 5px) * 10)", "20px"},
	{"margin-left", "rem(-17px, 5px)", "-2px"},
	{"margin-left", "mod(-17px, 5px)", "3px"},
	{"width", "hypot(30px, 40px)", "50px"},
	{"opacity", "sin(30deg)", "0.5"},
	{"opacity", "calc(pow(2, -1))", "0.5"},
	{"opacity", "sqrt(0.25)", "0.5"},
	{"opacity", "log(e)", "1"},
	{"opacity", "exp(-1)", "0.367879"},
	{"rotate", "atan2(1, 1)", "45deg"},
	{"rotate", "calc(asin(1))", "90deg"},
	{"rotate", "acos(-1)", "180deg"},
	{"width", "round(up, 31px, 10px)", "40px"},
	{"width", "round(down, 39px, 10px)", "30px"},
	{"margin-left", "round(to-zero, -31px, 10px)", "-30px"},
	{"line-height", "round(1.26, 0.1)", "20.8px"},
	{"width", "round(10.5px)", "384px"},
	{"width", "calc(1px * tan(45deg) * 100)", "100px"},
	{"width", "calc(100px * cos(60deg))", "50px"},
	{"width", "round(nearest, 25%, 10px)", "100px"},
	{"z-index", "round(2.5)", "3"},
	{"z-index", "round(-2.5)", "-2"},
	{"order", "mod(7, 3)", "1"},
	{"order", "rem(-7, 3)", "-1"},
	{"opacity", "calc(sin(1) - 0.84)", "0.00147098"},
	{"opacity", "calc(tan(1) / 2)", "0.778704"},
	{"rotate", "atan(1)", "45deg"},
	{"rotate", "atan2(-1px, -1px)", "-135deg"},
	{"rotate", "atan2(1em, 2em)", "26.5651deg"},
	{"width", "calc(1px * log(8, 2))", "3px"},
	{"width", "hypot(3em, 4em)", "80px"},
	{"width", "calc(10px * exp(1))", "27.1719px"},
	{"width", "round(7.5px, 1px)", "8px"},
	{"margin-left", "round(-7.5px, 1px)", "-7px"},
	{"width", "calc(100px / 3 * 3)", "100px"},
	{"opacity", "calc(1deg / 2deg)", "0.5"},
	{"opacity", "calc(10px / 20px)", "0.5"},
	{"opacity", "calc(50% / 100%)", "0.5"},
	{"width", "calc(1px * (2turn / 1deg))", "720px"},
	{"width", "round(17px, 0px)", "0px"},
	{"opacity", "sin(1rad)", "0.841471"},
	{"opacity", "calc(cos(0.5turn) + 1.5)", "0.5"},
	{"width", "calc(sign(-3px) * -10px)", "10px"},
	{"width", "calc(abs(-3em))", "48px"},
	{"rotate", "calc(atan2(3, 4) * 2)", "73.7398deg"},
	{"width", "calc(round(up, 1.2, 1) * 10px)", "20px"},
	{"width", "calc(pow(10, 2) * 1px)", "100px"},
	{"width", "calc(sqrt(16) * 1px)", "4px"},
	{"width", "calc(hypot(3, 4) * 1px)", "5px"},
	{"width", "hypot(3px, 4)", "384px"},
	{"width", "round(10px, 3)", "384px"},
	{"opacity", "pow(2px, 2)", "1"},
	{"opacity", "sqrt(4px)", "1"},
	{"opacity", "log(-1)", "0"},
	{"opacity", "sqrt(-1)", "0"},
	{"opacity", "calc(tan(90deg) * 0)", "0"},
	{"z-index", "calc(2.5)", "3"},
	{"z-index", "calc(-2.5)", "-2"},
	{"z-index", "calc(2.4)", "2"},
	{"z-index", "calc(1 / 0)", "2147483647"},
	{"z-index", "calc(-1 / 0)", "-2147483648"},
	{"z-index", "calc(0 / 0)", "0"},
	{"z-index", "calc(3)", "3"},
	{"z-index", "round(down, 7.9, 1)", "7"},
	{"z-index", "calc(1e10)", "2147483647"},
	{"order", "calc(1.5)", "2"},
	{"order", "calc(-1.5)", "-1"},
	{"orphans", "calc(2.5)", "3"},
	{"orphans", "calc(0)", "1"},
	{"orphans", "calc(-3)", "1"},
	{"widows", "calc(1.4)", "1"},
	{"column-count", "calc(2.5)", "3"},
	{"column-count", "calc(0)", "1"},
	{"column-count", "calc(2.5) 100px", "auto"},
	{"grid-row-start", "calc(2.5)", "3"},
	{"grid-row-start", "calc(0)", "auto"},
	{"grid-row-start", "span calc(2)", "span 2"},
	{"grid-row-start", "calc(-1.5)", "-1"},
	{"font-weight", "calc(2000)", "1000"},
	{"font-weight", "calc(0)", "1"},
	{"-webkit-line-clamp", "calc(2.5)", "3"},
	{"margin-left", "round(17px, 0px)", "0px"},
	{"opacity", "calc(1 / 0)", "1"},
	{"opacity", "calc(0 / 0)", "0"},
	{"margin-left", "calc(0px / 0)", "0px"},
	{"margin-left", "2e7px", "2e+07px"},
	{"grid-row-start", "span calc(-1)", "auto"},
	{"grid-row-start", "span calc(0)", "auto"},
	{"grid-row-start", "span calc(0.4)", "auto"},
	{"grid-row-start", "calc(0.4)", "auto"},
	{"-webkit-line-clamp", "calc(0)", "1"},
	{"-webkit-line-clamp", "calc(-2)", "1"},
	{"font-feature-settings", "\"liga\" calc(2.5)", "\"liga\" 3"},
	{"font-feature-settings", "\"liga\" calc(-1)", "\"liga\" -1"},
	{"math-depth", "calc(2.5)", "3"},
	{"math-depth", "add(calc(1.5))", "2"},
	{"columns", "calc(2.5) 100px", "100px 3"},
	{"columns", "calc(0)", "1"},
	{"column-count", "calc(1e9)", "65535"},
	{"z-index", "calc(1px / 1px)", "1"},
	{"z-index", "calc(1em / 1px)", "16"},
	{"order", "calc(infinity)", "2.14748e+09"},
	{"font-weight", "calc(-5)", "1"},
	{"orphans", "calc(1e10)", "32767"},
}

// Chrome's, in a 403px block.
var mathBoxes = [...]struct {
	prop, value string
	x, w        float64
}{
	{"width", "round(nearest, 25%, 10px)", 0, 100},
	{"width", "round(up, 26%, 10px)", 0, 110},
	{"width", "round(down, 26%, 7%)", 0, 84.625},
	{"width", "round(to-zero, 33%, 10px)", 0, 130},
	{"width", "mod(50%, 30px)", 0, 21.5},
	{"width", "rem(50%, 30px)", 0, 21.5},
	{"width", "hypot(30%, 40%)", 0, 201.5},
	{"width", "hypot(10%, 30px)", 0, 50.234375},
	{"width", "calc(round(25%, 10px) + 5px)", 0, 105},
	{"width", "calc(mod(25%, 30px) * 2)", 0, 21.5},
	{"width", "max(round(10%, 15px), 20px)", 0, 45},
	{"width", "round(25%, 0px)", 0, 0},
	{"margin-left", "round(25%, 10px)", 100, 303},
	{"padding-left", "mod(25%, 30px)", 0, 403},
	{"width", "round(25%, 1px)", 0, 101},
}

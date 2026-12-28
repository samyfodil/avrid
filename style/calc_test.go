package style

import (
	"fmt"
	"math"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

func TestCalcLengths(t *testing.T) {
	s := styledFull(t, `<!doctype html><style>
#a { width: calc(100% - 20px); margin: 0 5%; padding-top: 56.25%; min-height: 10%; max-width: calc(50% + 1em) }
#b { width: 30%; margin-left: 4px; left: calc(10% + 3px); top: 20% }
#c { width: inherit; margin: inherit; padding: calc(2% - 3px) }
#d { margin: 5%; margin-left: 3px; padding: -1% }
</style><div id=a><p id=c></p></div><div id=b></div><div id=d></div>`)
	a := s("a")
	if a.Flags&Calc == 0 || a.Width != Auto || a.Flags&PctWidth != 0 {
		t.Errorf("#a width: %v flags %x", a.Width, a.Flags)
	}
	want := map[int][2]float32{
		SlotWidth: {-20, 100}, SlotMargin + Right: {0, 5}, SlotMargin + Left: {0, 5},
		SlotPad + Top: {0, 56.25}, SlotMinHeight: {0, 10}, SlotMaxWidth: {16, 50},
	}
	for slot, v := range want {
		if a.CalcSet&(1<<slot) == 0 || a.Ext.Calc[slot] != v {
			t.Errorf("#a slot %d: %v (set %v), want %v", slot, a.Ext.Calc[slot], a.CalcSet&(1<<slot) != 0, v)
		}
	}
	if a.CalcSet&(1<<(SlotMargin+Top)) != 0 || a.MinHeight != 0 || a.MaxWidth != Auto {
		t.Errorf("#a: set %b min-height %v max-width %v", a.CalcSet, a.MinHeight, a.MaxWidth)
	}
	b := s("b")
	if b.Flags&PctWidth == 0 || b.Width != 30 || b.Inset[Top] != 20 || b.Flags&PctTop == 0 {
		t.Errorf("#b plain percentages: %+v", b.Style)
	}
	if b.CalcSet != 1<<(SlotInset+Left) || b.Ext.Calc[SlotInset+Left] != [2]float32{3, 10} || b.Inset[Left] != 3 {
		t.Errorf("#b left: %v %v", b.Inset[Left], b.Ext.Calc[SlotInset+Left])
	}
	c := s("c")
	if c.CalcSet&(1<<SlotWidth) == 0 || c.Ext.Calc[SlotMargin+Left] != [2]float32{0, 5} || c.Ext.Calc[SlotPad+Top] != [2]float32{-3, 2} || c.Pad[Top] != 0 {
		t.Errorf("#c inherit: set %b calc %v pad %v", c.CalcSet, c.Ext.Calc, c.Pad)
	}
	d := s("d")
	if d.CalcSet&(1<<(SlotMargin+Left)) != 0 || d.Margin[Left] != 3 || d.CalcSet&(1<<(SlotPad+Top)) != 0 {
		t.Errorf("#d override: set %b margin %v", d.CalcSet, d.Margin)
	}
}

func TestCalcPrograms(t *testing.T) {
	s := styledFull(t, `<!doctype html><style>
#a { width: min(100%, 600px); margin-left: max(5%, 20px); padding-top: clamp(10px, 10%, 50px) }
#b { width: calc(min(100% - 2em, 300px) / 2 + 10px); min-width: max(10%, 3px); left: calc(-1 * max(10%, 20px)) }
#c { width: min(50%, 300px) }
#d { width: min(10px, 5%, 1em, 50%); margin-left: min(5%, 10) }
</style><div id=a></div><div id=b></div><div id=c></div><div id=d></div>`)
	at := func(f full, slot int, base float32) float32 {
		if f.CalcSet&(1<<slot) == 0 || f.Prog[slot] == 0 {
			t.Fatalf("slot %d: not a program (set %b)", slot, f.CalcSet)
		}
		return f.CalcAt(f.m, slot, base)
	}
	a, b := s("a"), s("b")
	for _, c := range []struct {
		name      string
		got, want float32
	}{
		{"a width 400", at(a, SlotWidth, 400), 400},
		{"a width 1000", at(a, SlotWidth, 1000), 600},
		{"a margin 100", at(a, SlotMargin+Left, 100), 20},
		{"a margin 1000", at(a, SlotMargin+Left, 1000), 50},
		{"a padding 50", at(a, SlotPad+Top, 50), 10},
		{"a padding 200", at(a, SlotPad+Top, 200), 20},
		{"a padding 900", at(a, SlotPad+Top, 900), 50},
		{"b width 200", at(b, SlotWidth, 200), 94},
		{"b width 800", at(b, SlotWidth, 800), 160},
		{"b min-width", at(b, SlotMinWidth, 100), 10},
		{"b left", at(b, SlotInset+Left, 400), -40},
		{"a neutral margin", a.Margin[Left], 20},
		{"b neutral min-width", b.MinWidth, 3},
		{"b neutral left", b.Inset[Left], -20},
	} {
		if c.got != c.want {
			t.Errorf("%s: %v, want %v", c.name, c.got, c.want)
		}
	}
	if a.Width != Auto || a.Flags&PctWidth != 0 {
		t.Errorf("#a width field %v flags %x", a.Width, a.Flags)
	}
	if c := s("c"); c.Prog[SlotWidth] == 0 || c.Prog[SlotWidth] == a.Prog[SlotWidth] {
		t.Errorf("#c program %v, #a's %v", c.Prog[SlotWidth], a.Prog[SlotWidth])
	}
	d := s("d")
	if d.Prog[SlotWidth] == 0 || d.CalcAt(d.m, SlotWidth, 100) != 5 {
		t.Errorf("#d width: %v", d.CalcAt(d.m, SlotWidth, 100))
	}
	if d.CalcSet&(1<<(SlotMargin+Left)) != 0 || d.Margin[Left] != 0 {
		t.Errorf("#d invalid min() of a percentage and a number applied")
	}
}

func TestCalcProgramsShared(t *testing.T) {
	s := styledFull(t, `<!doctype html><style>
p { width: min(100%, 600px) }
</style><p id=a></p><p id=b class=x></p><p id=c title=y></p>`)
	a, b, c := s("a"), s("b"), s("c")
	if a.Prog[SlotWidth] == 0 || a.Prog[SlotWidth] != b.Prog[SlotWidth] || b.Prog[SlotWidth] != c.Prog[SlotWidth] {
		t.Errorf("programs not shared: %v %v %v", a.Prog[SlotWidth], b.Prog[SlotWidth], c.Prog[SlotWidth])
	}
}

func TestCalcSize(t *testing.T) {
	s := styledFull(t, `<!doctype html><style>
#a { width: calc-size(auto, size + 50px); min-height: calc-size(auto, size - 50px); min-width: calc-size(auto, size * 2 + 1em) }
#b { width: calc-size(30%, size + 10px); height: calc-size(any, 40px); min-width: calc-size(calc-size(auto, size + 10px), size * 2) }
#c { width: calc-size(fit-content, min(size, 100px)); height: calc-size(auto, size); height: calc-size(auto, size + 5%) }
#d { max-width: calc-size(auto, size); width: calc-size(auto, size); width: 10px; min-height: calc-size(stretch, sizes) }
#e { width: calc-size(auto, size + 1px); }
#e > p { width: inherit }
</style><div id=a></div><div id=b></div><div id=c></div><div id=d></div><div id=e><p id=f></div>`)
	run := func(f full, slot int, v float32) float32 { return f.Ext.SizeOf(f.m, slot, v) }
	a := s("a")
	if a.Width != Auto || run(a, SlotWidth, 50) != 100 || run(a, SlotMinHeight, 150) != 100 ||
		run(a, SlotMinWidth, 10) != 36 || a.MinHeight != 0 || a.MinWidth != 16 || a.Flags&AutoMinWidth == 0 {
		t.Errorf("#a: width %v min %v/%v fns %v", a.Width, a.MinWidth, a.MinHeight, a.Ext.SizeFn)
	}
	b := s("b")
	if b.CalcSet&(1<<SlotWidth) == 0 || b.Ext.Calc[SlotWidth] != [2]float32{10, 30} || b.Ext.SizeFn[SlotWidth] != 0 ||
		b.Height != 40 || run(b, SlotMinWidth, 5) != 30 {
		t.Errorf("#b: calc %v height %v fns %v", b.Ext.Calc[SlotWidth], b.Height, b.Ext.SizeFn)
	}
	c := s("c")
	if c.Flags&FitContent == 0 || run(c, SlotWidth, 50) != 50 || run(c, SlotWidth, 500) != 100 || run(c, SlotHeight, 7) != 7 {
		t.Errorf("#c: flags %x fns %v", c.Flags, c.Ext.SizeFn)
	}
	d := s("d")
	if d.MaxWidth != Auto || d.Width != 10 || d.Ext.SizeFn != [6]pagemem.Ref{} {
		t.Errorf("#d: max %v width %v fns %v", d.MaxWidth, d.Width, d.Ext.SizeFn)
	}
	if f := s("f"); run(f, SlotWidth, 9) != 10 {
		t.Errorf("#f inherit: fns %v", f.Ext.SizeFn)
	}
}

func TestTransforms(t *testing.T) {
	s := styledFull(t, `<!doctype html><style>
#a { transform: translate(10px, 50%) rotate(90deg) }
#b { transform: scale(2, 50%) translateX(25%); transform-origin: left 10px }
#c { transform: translate(5px) translate(5px, 1em); }
#d { rotate: 0 0 1 180deg; scale: 3; translate: 1px 2px; transform-origin: bottom right }
#e { transform: rotate(10deg) bogus(1); transform-origin: top 10px }
#f { transform: matrix(1, 2, 3, 4, 5, 6) skewX(45deg) }
#g { --w: min(100px, 50%); translate: calc(-1 * var(--w)) calc(10px + min(5px, 10%)) }
#h { transform: scale(2) translateX(min(100px, 50%)) }
</style><div id=a></div><div id=b></div><div id=c></div><div id=d></div><div id=e></div><div id=f></div><div id=g></div><div id=h></div>`)
	near := func(a, b [6]float32) bool {
		for i := range a {
			if d := a[i] - b[i]; d > 1e-4 || d < -1e-4 {
				return false
			}
		}
		return true
	}
	for _, c := range []struct {
		id   string
		w, h float32
		want [6]float32
		move bool
	}{
		// Around the center (50, 20): 10px, 20px right and down, then a
		// quarter turn.
		{"a", 100, 40, [6]float32{0, 1, -1, 0, 50 + 10 + 20, 20 + 20 - 50}, false},
		// Origin (0, 10): x' = 2(x + 25), y' = 10 + (y - 10)/2.
		{"b", 100, 40, [6]float32{2, 0, 0, 0.5, 50, 5}, false},
		{"c", 100, 40, [6]float32{1, 0, 0, 1, 10, 16}, true},
		// Origin (100, 40), moved by (1, 2), turned half way, tripled.
		{"d", 100, 40, [6]float32{-3, 0, 0, -3, 401, 162}, false},
		{"e", 100, 40, [6]float32{1, 0, 0, 1, 0, 0}, true},
		// matrix · skewX(45deg) = (1, 2, 3+1, 4+2, ...), around (50, 20).
		{"f", 100, 40, [6]float32{1, 2, 4, 6, 50 + 5 - 50 - 80, 20 + 6 - 100 - 120}, false},
		// -min(100px, 50% of 100px), 10px + min(5px, 10% of 40px).
		{"g", 100, 40, [6]float32{1, 0, 0, 1, -50, 14}, true},
		{"g", 300, 40, [6]float32{1, 0, 0, 1, -100, 14}, true},
		// Around (50, 20): x' = 50 + 2(x - 50 + 50), y' = 20 + 2(y - 20).
		{"h", 100, 40, [6]float32{2, 0, 0, 2, 50, -20}, false},
	} {
		f := s(c.id)
		x := f.Ext
		if got := x.Affine(f.m, c.w, c.h); !near(got, c.want) || x.Moves() != c.move {
			t.Errorf("#%s: %v (moves %v), want %v (%v)", c.id, got, x.Moves(), c.want, c.move)
		}
	}
}

// TestScalePercentCalc checks scale and transform's scale functions take a
// calculation coming to a percentage, as Tailwind's -scale-x-100 writes
// it, with the factors Chrome 143's getComputedStyle gives.
func TestScalePercentCalc(t *testing.T) {
	decls := []struct {
		css  string
		want [3]float64 // the matrix's diagonal; none for {1, 1, 1}
	}{
		{"scale: calc(100% * -1) 1", [3]float64{-1, 1, 1}},
		{"scale: -100% 1", [3]float64{-1, 1, 1}},
		{"scale: calc(-1) 1", [3]float64{-1, 1, 1}},
		{"scale: calc(50% + 10%)", [3]float64{0.6, 0.6, 1}},
		{"scale: calc(100% * -1) calc(200% / 4) 50%", [3]float64{-1, 0.5, 0.5}},
		{"scale: calc(-100%) 2", [3]float64{-1, 2, 1}},
		{"scale: calc(50% + 1)", [3]float64{1, 1, 1}},
		{"transform: scaleX(calc(100% * -1))", [3]float64{-1, 1, 1}},
		{"transform: scale(calc(50%), calc(100% * 2))", [3]float64{0.5, 2, 1}},
		{"transform: scaleY(calc(30%))", [3]float64{1, 0.3, 1}},
		{"transform: scale3d(calc(50%), 1, calc(200%))", [3]float64{0.5, 1, 2}},
		{"transform: scaleZ(calc(-100%))", [3]float64{1, 1, -1}},
		{"transform: scale(calc(50%))", [3]float64{0.5, 0.5, 1}},
		{"transform: scaleX(calc(50% + 0.5))", [3]float64{1, 1, 1}},
	}
	page := "<!doctype html><style>div { transform-origin: 0 0 }</style>"
	for i, d := range decls {
		page += fmt.Sprintf("<div id=d%d style=%q></div>", i, d.css)
	}
	s := styledFull(t, page)
	for i, d := range decls {
		f := s(fmt.Sprintf("d%d", i))
		m := f.Ext.Matrix4(f.m, 100, 100)
		want := [16]float64{d.want[0], 0, 0, 0, 0, d.want[1], 0, 0, 0, 0, d.want[2], 0, 0, 0, 0, 1}
		for j := range m {
			if math.Abs(m[j]-want[j]) > 1e-6 {
				t.Errorf("%s: matrix %v, want the diagonal %v", d.css, m, d.want)
				break
			}
		}
	}
}

package browser

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestRangeInputChrome clicks, drags and keys range inputs, left to
// right, right to left, stepped, with padding and a border and disabled,
// and number inputs, and checks their values and the input and change
// events they fire against Chrome 143's, in testdata/rangein/values.txt:
// a press on a range's track moves its thumb there, centered on the
// press, and dragging it moves it on, firing input, and change once
// released; the arrows, Page Up and Page Down, Home and End step it;
// the up and down arrows step a number input.
func TestRangeInputChrome(t *testing.T) {
	p, ctx := rangePage(t, "values")
	m, k := p.Mouse(), p.Keyboard()
	var got []string
	step := func(name string, f func()) {
		f()
		got = append(got, name+": "+rangeLog(t, p))
	}
	click := func(x, y float64) {
		if err := m.Click(ctx, x, y); err != nil {
			t.Fatal(err)
		}
	}
	keys := func(names ...string) {
		for _, n := range names {
			if err := k.Press(ctx, n); err != nil {
				t.Fatal(err)
			}
		}
	}
	box := func(id string) Box { return rangeBox(t, p, id) }
	r := box("r")
	step("click r +10", func() { click(r.X+10, r.Y+r.Height/2) })
	step("click r center", func() { click(r.X+r.Width/2, r.Y+r.Height/2) })
	step("click r center again", func() { click(r.X+r.Width/2, r.Y+r.Height/2) })
	step("drag r", func() {
		must(t, m.Move(ctx, r.X+r.Width/2, r.Y+8))
		must(t, m.Down(ctx))
		must(t, m.Move(ctx, r.X+r.Width*0.75, r.Y+8))
		must(t, m.Move(ctx, r.X+r.Width+40, r.Y+30))
		must(t, m.Up(ctx))
	})
	step("click r 37.3", func() { click(r.X+37.3, r.Y+3) })
	step("keys r", func() { keys("ArrowLeft", "ArrowDown", "PageDown", "Home", "ArrowLeft", "End", "PageUp", "ArrowUp") })
	r2 := box("r2")
	step("click r2 0.55", func() { click(r2.X+r2.Width*0.55, r2.Y+8) })
	step("keys r2", func() { keys("ArrowRight", "PageDown", "PageDown", "ArrowRight", "Space") })
	rr := box("rr")
	step("click rr +20", func() { click(rr.X+20, rr.Y+8) })
	step("keys rr", func() { keys("ArrowRight", "ArrowUp", "Home") })
	rs := box("rs")
	step("click rs +30", func() { click(rs.X+30, rs.Y+8) })
	step("click rs +3", func() { click(rs.X+3, rs.Y+8) })
	step("click rs 200.6", func() { click(rs.X+200.6, rs.Y+8) })
	rd := box("rd")
	step("click rd", func() { click(rd.X+20, rd.Y+8); keys("ArrowRight") })
	n := box("n")
	step("keys n", func() {
		click(n.X+20, n.Y+n.Height/2)
		keys("ArrowUp", "ArrowUp", "ArrowUp", "ArrowDown", "ArrowLeft", "Alt+ArrowDown")
	})
	step("tab out", func() { keys("Tab") })
	step("keys ne", func() { keys("ArrowDown", "ArrowDown") })
	step("keys no", func() { keys("Tab", "ArrowUp") })
	rangeWant(t, got, "testdata/rangein/values.txt")
}

// TestRangeDragChrome drags a range's thumb off it and releases it over
// another element, then presses the thumb itself, and checks the events
// and the hovered and active elements against Chrome 143's, in
// testdata/rangein/capture.txt: the range captures the pointer while it
// is dragged, holding the hover, and is clicked when released.
func TestRangeDragChrome(t *testing.T) {
	p, ctx := rangePage(t, "capture")
	m := p.Mouse()
	var got []string
	step := func(name string, f func() error) {
		must(t, f())
		got = append(got, name+": "+rangeLog(t, p))
	}
	r, o := rangeBox(t, p, "r"), rangeBox(t, p, "o")
	step("move in", func() error { return m.Move(ctx, r.X+20, r.Y+8) })
	step("down", func() error { return m.Down(ctx) })
	step("move along", func() error { return m.Move(ctx, r.X+60, r.Y+8) })
	step("move onto o", func() error { return m.Move(ctx, o.X+100, o.Y+20) })
	step("up on o", func() error { return m.Up(ctx) })
	step("move o", func() error { return m.Move(ctx, o.X+110, o.Y+20) })
	step("down on thumb", func() error {
		must(t, m.Move(ctx, r.X+8+78.0/100*(r.Width-16)+3, r.Y+8))
		return m.Down(ctx)
	})
	step("up", func() error { return m.Up(ctx) })
	rangeWant(t, got, "testdata/rangein/capture.txt")
}

func rangePage(t *testing.T, name string) (*Page, context.Context) {
	t.Helper()
	html, err := os.ReadFile("testdata/rangein/" + name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 800, Height: 300}, map[string]string{"/": string(html)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	return p, ctx
}

func rangeBox(t *testing.T, p *Page, id string) Box {
	t.Helper()
	b, _, err := p.Locator("#" + id).BoundingBox(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func rangeLog(t *testing.T, p *Page) string {
	t.Helper()
	v, err := p.Evaluate(context.Background(), "() => res()", nil)
	if err != nil {
		t.Fatal(err)
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func rangeWant(t *testing.T, got []string, file string) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimSpace(string(b)), "\n")
	for i := range max(len(got), len(want)) {
		g, w := "", ""
		if i < len(got) {
			g = strings.TrimSpace(got[i])
		}
		if i < len(want) {
			w = strings.TrimSpace(want[i])
		}
		if g != w {
			t.Errorf("line %d:\n got %s\nwant %s", i+1, g, w)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

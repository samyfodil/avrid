package browser

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// TestInputChrome drives testdata/input/input.html with clicks of each
// kind and option, the Mouse and the Keyboard, and checks the events the
// page receives and its state after each step against input.want, what
// Chrome 143 gives for the same steps sent through Playwright 1.58.
func TestInputChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/input/input.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/input/input.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 800, Height: 600}, map[string]string{"/": string(src)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	str := func(src string) string {
		t.Helper()
		v, err := p.Evaluate(ctx, src, nil)
		if err != nil {
			t.Fatal(err)
		}
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			t.Fatalf("%s: %s", src, v)
		}
		return s
	}
	var out []string
	step := func(name string, fn func() error) {
		t.Helper()
		str("() => (window.log = [], '')")
		if err := fn(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out = append(out, "-- "+name)
		if l := str("() => log.join('\\n')"); l != "" {
			out = append(out, strings.Split(l, "\n")...)
		}
		out = append(out, "state "+str("() => state()"))
	}
	m, k := p.Mouse(), p.Keyboard()
	b, in := p.Locator("#b"), p.Locator("#t")
	step("click right", func() error { return b.Click(ctx, ClickOptions{Button: ButtonRight}) })
	step("click middle", func() error { return p.Locator("#b2").Click(ctx, ClickOptions{Button: ButtonMiddle}) })
	step("dblclick", func() error { return b.DblClick(ctx) })
	step("click count 3", func() error { return b.Click(ctx, ClickOptions{ClickCount: 3}) })
	step("click modifiers", func() error { return b.Click(ctx, ClickOptions{Modifiers: ModShift | ModAlt}) })
	step("click position", func() error { return b.Click(ctx, ClickOptions{Position: &Point{3, 4}}) })
	step("dblclick right", func() error { return b.DblClick(ctx, ClickOptions{Button: ButtonRight}) })
	step("mouse drag", func() error {
		return all(m.Move(ctx, 50, 20), m.Down(ctx), m.Move(ctx, 80, 25, MoveOptions{Steps: 3}), m.Up(ctx))
	})
	step("mouse right", func() error {
		return all(m.Down(ctx, MouseOptions{Button: ButtonRight}), m.Up(ctx, MouseOptions{Button: ButtonRight}))
	})
	step("mouse two buttons", func() error {
		return all(m.Down(ctx), m.Down(ctx, MouseOptions{Button: ButtonRight}), m.Up(ctx), m.Up(ctx, MouseOptions{Button: ButtonRight}))
	})
	step("mouse click 2", func() error { return m.Click(ctx, 20, 20, MouseOptions{ClickCount: 2}) })
	step("mouse dblclick", func() error { return m.DblClick(ctx, 30, 20) })
	step("wheel page", func() error { return all(m.Move(ctx, 500, 300), m.Wheel(ctx, 0, 120)) })
	step("wheel back", func() error { return m.Wheel(ctx, 30, -50.5) })
	str("() => (scrollTo(0, 0), '')")
	step("wheel scroller", func() error { return all(m.Move(ctx, 20, 130), m.Wheel(ctx, 0, 50)) })
	str("() => (s.addEventListener('wheel', e => e.preventDefault(), { passive: false }), '')")
	step("wheel canceled", func() error { return m.Wheel(ctx, 0, 50) })
	step("dblclick word", func() error { return in.DblClick(ctx, ClickOptions{Position: &Point{60, 8}}) })
	step("triple click", func() error { return in.Click(ctx, ClickOptions{ClickCount: 3, Position: &Point{60, 8}}) })
	step("dblclick space", func() error { return in.DblClick(ctx, ClickOptions{Position: &Point{52, 8}}) })
	step("dblclick end", func() error { return in.DblClick(ctx, ClickOptions{Position: &Point{290, 8}}) })
	if err := in.Fill(ctx, ""); err != nil {
		t.Fatal(err)
	}
	step("shift held click", func() error { return all(k.Down(ctx, "Shift"), m.Click(ctx, 20, 20), k.Up(ctx, "Shift")) })
	if err := in.Focus(ctx); err != nil {
		t.Fatal(err)
	}
	step("repeat", func() error { return all(k.Down(ctx, "a"), k.Down(ctx, "a"), k.Up(ctx, "a")) })
	step("insert text", func() error { return k.InsertText(ctx, "é€") })
	step("type", func() error { return k.Type(ctx, "Hi!é\n") })
	step("shift arrow", func() error { return k.Press(ctx, "Shift+ArrowLeft") })
	step("control a", func() error { return all(k.Down(ctx, "Control"), k.Press(ctx, "a"), k.Up(ctx, "Control")) })
	step("press sequentially", func() error { return in.PressSequentially(ctx, "z", KeyOptions{Delay: 10 * time.Millisecond}) })
	step("shift then code", func() error {
		return all(k.Down(ctx, "Shift"), k.Down(ctx, "KeyA"), k.Up(ctx, "KeyA"), k.Up(ctx, "Shift"))
	})
	step("press shift", func() error { return k.Press(ctx, "Shift") })
	step("blur", func() error { return in.Blur(ctx) })
	step("focus", func() error { return b.Focus(ctx) })
	step("hover modifiers", func() error { return in.Hover(ctx, HoverOptions{Modifiers: ModControl}) })
	step("click delay", func() error { return b.Click(ctx, ClickOptions{Delay: 30 * time.Millisecond, ClickCount: 2}) })
	g, w := out, strings.Split(strings.TrimRight(string(want), "\n"), "\n")
	for i := range max(len(g), len(w)) {
		var a, b string
		if i < len(g) {
			a = g[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			t.Errorf("line %d:\n got %q\nwant %q", i+1, a, b)
		}
	}
	if t.Failed() {
		t.Logf("got:\n%s", strings.Join(out, "\n"))
	}
}

// all is the first of errs that is not nil.
func all(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// TestClickOptions checks that a trial click waits for the element but
// does not click it, and that a forced click does not wait for it to be
// uncovered, enabled or still, clicking what covers it, as Playwright's do.
func TestClickOptions(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 300}, map[string]string{"/": `<!doctype html>
<button id=b disabled style="position:absolute;left:10px;top:10px;width:100px;height:30px">B</button>
<div id=cover style="position:absolute;left:0;top:0;width:200px;height:100px"></div>
<button id=c style="position:absolute;left:10px;top:150px">C</button>
<script>
window.log = [];
for (const type of ['mousedown', 'click']) addEventListener(type, e => log.push(type + ' ' + e.target.id), true);
</script>`})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := p.Locator("#c").Click(ctx, ClickOptions{Trial: true}); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if err := p.Locator("#b").Click(short, ClickOptions{Trial: true}); err == nil {
		t.Error("a trial click of a covered, disabled button did not time out")
	}
	if err := p.Locator("#b").Click(ctx, ClickOptions{Force: true, Position: &Point{5, 5}}); err != nil {
		t.Fatal(err)
	}
	wantLog(t, p, "log", "mousedown cover", "click cover")
}

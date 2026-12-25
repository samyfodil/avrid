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

// TestKeyScrollChrome presses the keys that scroll, with modifiers, with
// keydown or keypress canceled, and with each kind of control, editable
// content, link, element in a shadow tree and scrolling box focused, of
// testdata/keyscroll/cases.json, then with a scrolling box last clicked
// and nothing focused, and checks how far the page and the boxes scroll
// against Chrome 143: a line is 40px, a page 87.5% of what scrolls, the
// first box around the focused element or the node last clicked that
// can move scrolls, then the page; what a control or editing takes, or a
// listener cancels, scrolls nothing.
func TestKeyScrollChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/keyscroll/page.html")
	if err != nil {
		t.Fatal(err)
	}
	cj, err := os.ReadFile("testdata/keyscroll/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases [][2]string
	if err := json.Unmarshal(cj, &cases); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/keyscroll/keyscroll.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 300, Height: 200}, map[string]string{"/top": string(html)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/top", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	eval := func(src string, arg any) {
		t.Helper()
		if _, err := p.Evaluate(ctx, src, arg); err != nil {
			t.Fatal(err)
		}
	}
	key := func(k, what string) {
		t.Helper()
		if err := pressSettled(p, k); err != nil {
			t.Fatal(err)
		}
		eval("s => at(s)", what+" "+k)
	}
	click := func(x, y float64) {
		t.Helper()
		if err := p.Mouse().Click(ctx, x, y, MouseOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range cases {
		where := c[0]
		if where != "" {
			eval("w => { stopDown = w === '-down'; stopPress = w === '-press'; reset(w.startsWith('-') ? '' : w); }", where)
		} else {
			where = "page"
		}
		key(c[1], where)
	}
	eval("() => reset('')", nil)
	click(10, 143)
	eval("() => at('clicked plain ' + document.activeElement.tagName)", nil)
	key("ArrowDown", "plain")
	key("PageDown", "plain")
	key("End", "plain")
	key("ArrowDown", "plain at end")
	eval("() => { reset('sc'); sc.scrollTop = 1000; }", nil)
	key("ArrowDown", "focused box at end")
	key("Home", "focused box at end")
	eval("() => reset('')", nil)
	click(250, 100)
	key("ArrowDown", "clicked page")
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), strings.Split(evalString(t, p, "() => log.join('\\n')", nil), "\n"))
}

// TestKeyScrollFramesChrome clicks into a frame that scrolls and one
// that does not, each showing its own URL, and presses keys that scroll,
// against Chrome 143: the frame scrolls, and what it cannot scroll the
// page around it does. Each frame's scroll is read in the frame, as the
// page cannot reach a frame that shows a URL yet.
func TestKeyScrollFramesChrome(t *testing.T) {
	files := map[string]string{}
	for path, f := range map[string]string{"/top": "frames.html", "/tall": "tall.html", "/short": "short.html"} {
		b, err := os.ReadFile("testdata/keyscroll/" + f)
		if err != nil {
			t.Fatal(err)
		}
		files[path] = string(b)
	}
	want, err := os.ReadFile("testdata/keyscroll/frames.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 300, Height: 200}, files)
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/top", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	var got []string
	scrollY := func(f *Frame) string {
		t.Helper()
		v, err := f.Evaluate(ctx, "() => scrollY", nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(v)
	}
	key := func(k, what string) {
		t.Helper()
		if err := pressSettled(p, k); err != nil {
			t.Fatal(err)
		}
		got = append(got, what+" "+k+" page "+scrollY(p.MainFrame())+" tall "+scrollY(p.FrameLocator("#tall"))+" short "+scrollY(p.FrameLocator("#short")))
	}
	click := func(x, y float64) {
		t.Helper()
		if err := p.Mouse().Click(ctx, x, y, MouseOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	click(20, 20)
	key("ArrowDown", "tall")
	key("End", "tall")
	key("ArrowDown", "tall at end")
	key("Home", "tall")
	if _, err := p.Evaluate(ctx, "() => scrollTo(0, 0)", nil); err != nil {
		t.Fatal(err)
	}
	click(20, 80)
	key("ArrowDown", "short")
	key("PageDown", "short")
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), got)
}

// TestScrollEndChrome checks the scrollend events of scrolls by scripts,
// the keys and automation's wheel against what Chrome 143 fires for them:
// one as each scroll ends, at the frame that shows it still, at the
// document for the viewport and at a box for its own, after its scroll
// events, and none for a scroll that goes nowhere.
func TestScrollEndChrome(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 300}, map[string]string{"/": `<!doctype html><body style="margin:0">
<div id=b style="height:150px;width:200px;overflow:auto"><div style="height:2000px"></div></div><div style="height:5000px"></div><script>
window.log = [];
const L = (where, e) => {
	const s = [e.type, where, e.target === document ? 'doc' : e.target.id, e.bubbles, e.cancelable, e.constructor.name, scrollY, b.scrollTop].join(' ');
	if (e.type === 'scroll' && log.length && log[log.length - 1].startsWith('scroll ' + where + ' ')) log.pop();
	log.push(s);
};
for (const ty of ['scroll', 'scrollend']) { addEventListener(ty, e => L('win', e)); b.addEventListener(ty, e => L('b', e)); }
</script>`})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	settle := func() {
		evalString(t, p, "() => new Promise(r => setTimeout(() => requestAnimationFrame(() => requestAnimationFrame(() => r(''))), 300))", nil)
	}
	for _, c := range []struct{ name, js, key string }{
		{"scrollTo", "scrollTo(0, 100)", ""},
		{"scrollTo where it is", "scrollTo(0, 100)", ""},
		{"box scrollTop", "b.scrollTop = 50", ""},
		{"two in a task", "scrollTo(0, 200); scrollTo(0, 300)", ""},
		{"there and back", "scrollTo(0, 400); scrollTo(0, 300)", ""},
		{"two tasks", "scrollTo(0, 350); setTimeout(() => scrollTo(0, 360), 0)", ""},
		{"key", "scrollTo(0, 0); b.scrollTop = 0", "ArrowDown"},
		{"wheel", "", "wheel"},
		{"into view", "b.scrollTop = 0; b.firstChild.scrollIntoView({block: 'end'})", ""},
	} {
		if c.key != "" && c.js != "" {
			evalString(t, p, "() => { log.push('-- reset'); "+c.js+"; return '' }", nil)
			settle()
			c.js = ""
		}
		evalString(t, p, "() => { log.push('-- "+c.name+"'); "+c.js+"; return '' }", nil)
		switch c.key {
		case "":
		case "wheel":
			if err := p.Mouse().Move(ctx, 300, 250, MoveOptions{}); err != nil {
				t.Fatal(err)
			}
			if err := p.Mouse().Wheel(ctx, 0, 120); err != nil {
				t.Fatal(err)
			}
		default:
			if err := p.Keyboard().Press(ctx, c.key); err != nil {
				t.Fatal(err)
			}
		}
		settle()
	}
	want := []string{
		"-- scrollTo", "scroll win doc true false Event 100 0", "scrollend win doc true false Event 100 0",
		"-- scrollTo where it is",
		"-- box scrollTop", "scroll b b false false Event 100 50", "scrollend b b false false Event 100 50",
		"-- two in a task", "scroll win doc true false Event 300 50", "scrollend win doc true false Event 300 50",
		"-- there and back", "scroll win doc true false Event 300 50", "scrollend win doc true false Event 300 50",
		"-- two tasks", "scroll win doc true false Event 360 50", "scrollend win doc true false Event 360 50",
		"-- key", "scroll win doc true false Event 40 0", "scrollend win doc true false Event 40 0",
		"-- wheel", "scroll win doc true false Event 160 0", "scrollend win doc true false Event 160 0",
		"-- into view", "scroll b b false false Event 0 1850", "scrollend b b false false Event 0 1850",
		"scroll win doc true false Event 0 1850", "scrollend win doc true false Event 0 1850",
	}
	var got []string
	reset := false
	for _, l := range strings.Split(evalString(t, p, "() => log.join('\\n')", nil), "\n") {
		if strings.HasPrefix(l, "-- ") {
			reset = l == "-- reset"
		}
		if !reset {
			got = append(got, l)
		}
	}
	compareSteps(t, want, got)
}

// TestSmoothScrollChrome checks scrolls scripts ask to be smooth, by
// their behavior or the scroll-behavior of what scrolls, against what
// Chrome 143 does: where the scroll is as the call returns, where it
// comes to rest and the scrollend events it ends with.
func TestSmoothScrollChrome(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 300}, map[string]string{"/": `<!doctype html><html><body style="margin:0">
<div id=b style="height:150px;width:200px;overflow:auto"><div style="height:2000px"></div></div><div style="height:3000px"></div><div id=far>far</div><div style="height:3000px"></div><script>
window.ends = [];
addEventListener('scrollend', () => ends.push('win ' + scrollY));
b.addEventListener('scrollend', () => ends.push('b ' + b.scrollTop));
</script>`})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, js, want string }{
		{"scrollTo", "scrollTo({top: 340, behavior: 'smooth'})", "0 0 / 340 0 / win 340"},
		{"scrollBy twice", "scrollBy({top: 100, behavior: 'smooth'}); scrollBy({top: 100, behavior: 'smooth'})", "0 0 / 100 0 / win 100"},
		{"root's style", "document.documentElement.style.scrollBehavior = 'smooth'; document.documentElement.scrollTop = 200", "0 0 / 200 0 / win 200"},
		{"body's style", "document.body.style.scrollBehavior = 'smooth'; scrollTo(0, 200)", "200 0 / 200 0 / win 200"},
		{"box's style", "b.style.scrollBehavior = 'smooth'; b.scrollTop = 100", "0 0 / 0 100 / b 100"},
		{"box's style, instant", "b.style.scrollBehavior = 'smooth'; b.scrollTo({top: 100, behavior: 'instant'})", "0 100 / 0 100 / b 100"},
		{"into view", "far.scrollIntoView({behavior: 'smooth'})", "0 0 / 3150 0 / win 3150"},
		{"fragment", "document.documentElement.style.scrollBehavior = 'smooth'; location.hash = '#far'", "0 0 / 3150 0 / win 3150"},
		{"instant stops it", "scrollTo({top: 400, behavior: 'smooth'}); setTimeout(() => scrollTo({top: 50, behavior: 'instant'}), 100)", "0 0 / 50 0 / win 50"},
		{"same again", "scrollTo({top: 400, behavior: 'smooth'}); setTimeout(() => scrollTo({top: 400, behavior: 'smooth'}), 100)", "0 0 / 400 0 / win 400"},
		{"scrollBy on the way", "scrollTo({top: 400, behavior: 'smooth'}); setTimeout(() => { window.mid = scrollY; scrollBy({top: 100, behavior: 'smooth'}) }, 100)", "0 0 / mid+100 0 / win mid+100"},
		{"unknown behavior", "let r = []; scrollTo({get behavior() { r.push('behavior'); return 'fast'; }, get top() { r.push('top'); return 9; }}); b.scrollIntoView({behavior: 'fast'}); b.scrollIntoView({block: 'bogus'}); window.read = r.join()", "0 0 / 0 0 / "},
	} {
		evalString(t, p, `() => { scrollTo({top: 0, behavior: 'instant'}); b.scrollTo({top: 0, behavior: 'instant'}); history.replaceState(null, '', '/');
			document.documentElement.style.scrollBehavior = b.style.scrollBehavior = document.body.style.scrollBehavior = ''; return '' }`, nil)
		evalString(t, p, "() => new Promise(r => setTimeout(() => requestAnimationFrame(() => requestAnimationFrame(() => { ends.length = 0; window.mid = undefined; r(''); })), 100))", nil)
		sync := evalString(t, p, "() => { "+c.js+"; return scrollY + ' ' + b.scrollTop }", nil)
		rest := evalString(t, p, `() => new Promise(r => setTimeout(() => requestAnimationFrame(() => requestAnimationFrame(() => {
			let s = scrollY + ' ' + b.scrollTop + ' / ' + ends.join();
			if (window.mid !== undefined) s = s.replaceAll(String(window.mid + 100), 'mid+100');
			r(s);
		})), 1300))`, nil)
		if got := sync + " / " + rest; got != c.want {
			t.Errorf("%s: got %q, Chrome gives %q", c.name, got, c.want)
		}
	}
	if got := evalString(t, p, "() => window.read", nil); got != "behavior" {
		t.Errorf("an unknown behavior read %q of the options, Chrome reads %q", got, "behavior")
	}
	if got := evalString(t, p, "() => { document.documentElement.style.scrollBehavior = 'smooth'; return [getComputedStyle(document.documentElement).scrollBehavior, getComputedStyle(document.body).scrollBehavior].join() }", nil); got != "smooth,auto" {
		t.Errorf("computed scroll-behavior %q, want smooth,auto", got)
	}
}

// TestScrollEventOrderChrome checks the scroll and scrollend events of
// scrolls in one frame fire in the order the scrolls came, as Chrome
// 143's do, each scrollend after its scroll.
func TestScrollEventOrderChrome(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 300}, map[string]string{"/": `<!doctype html><body style="margin:0">
<div id=b style="height:150px;width:200px;overflow:auto"><div style="height:2000px"></div></div><div style="height:5000px"></div><script>
window.log = [];
for (const ty of ['scroll', 'scrollend']) { addEventListener(ty, e => log.push(ty + ' ' + (e.target === document ? 'doc' : e.target.id))); b.addEventListener(ty, () => log.push(ty + ' b')); }
</script>`})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	settle := "() => new Promise(r => setTimeout(() => requestAnimationFrame(() => requestAnimationFrame(() => r(log.splice(0).join()))), 100))"
	for _, c := range []struct{ js, want string }{
		{"scrollTo(0, 100); b.scrollTop = 50", "scroll doc,scrollend doc,scroll b,scrollend b"},
		{"b.scrollTop = 60; scrollTo(0, 110)", "scroll b,scrollend b,scroll doc,scrollend doc"},
		{"scrollTo(0, 120); b.scrollTop = 70; scrollTo(0, 130)", "scroll doc,scrollend doc,scroll b,scrollend b"},
	} {
		evalString(t, p, "() => { "+c.js+"; return '' }", nil)
		if got := evalString(t, p, settle, nil); got != c.want {
			t.Errorf("%s: %q, Chrome fires %q", c.js, got, c.want)
		}
	}
}

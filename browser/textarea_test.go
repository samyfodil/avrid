package browser

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestTextAreaRevealChrome moves the caret of text areas that overflow
// down, across and in padding, types in them and turns the wheel over
// one, and checks each one's scrollTop, scrollLeft and selectionStart
// after each step against Chrome 143's under Playwright 1.58: the caret
// is scrolled into view as little as it takes, but not where a click puts
// it on a line partly out of view, until the user types there.
func TestTextAreaRevealChrome(t *testing.T) {
	lines := func(n int) string {
		s := make([]string, n)
		for i := range s {
			s[i] = strconv.Itoa(i + 1)
		}
		return strings.Join(s, "\n")
	}
	p, srv := newAutomated(t, ContextOptions{Width: 800, Height: 300}, map[string]string{"/": `<!doctype html><style>body{margin:8px} textarea{vertical-align:top;margin:2px}</style>
<textarea id=a rows=3>` + lines(8) + `</textarea>
<textarea id=b rows=3 style="padding:10px">` + lines(8) + `</textarea>
<textarea id=c wrap=off>short
a much longer line that runs past the right edge of the box</textarea>
<textarea id=w rows=3>` + lines(10) + `</textarea><br>
<textarea id=h style="height:41px">` + lines(6) + `</textarea>
<script>
window.res = () => [...document.querySelectorAll('textarea')].map(t => t.id + ' ' + t.scrollTop + ' ' + t.scrollLeft + ' ' + t.selectionStart).join(', ');
</script>`})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	k, m := p.Keyboard(), p.Mouse()
	all := func(errs ...error) error {
		for _, err := range errs {
			if err != nil {
				return err
			}
		}
		return nil
	}
	press := func(keys ...string) error {
		for _, key := range keys {
			if err := k.Press(ctx, key); err != nil {
				return err
			}
		}
		return nil
	}
	click := func(sel string) error { return p.Locator(sel).Click(ctx) }
	for _, c := range []struct {
		step string
		do   func() error
		want string
	}{
		{"click a, Control+End", func() error { return all(click("#a"), press("Control+End")) }, "a 73 0 15, b 0 0 0, c 0 0 0, w 0 0 0, h 0 0 0"},
		{"type x", func() error { return k.Type(ctx, "x") }, "a 73 0 16, b 0 0 0, c 0 0 0, w 0 0 0, h 0 0 0"},
		{"Control+Home", func() error { return press("Control+Home") }, "a 2 0 0, b 0 0 0, c 0 0 0, w 0 0 0, h 0 0 0"},
		{"click b, Control+End", func() error { return all(click("#b"), press("Control+End")) }, "a 2 0 0, b 65 0 15, c 0 0 0, w 0 0 0, h 0 0 0"},
		{"ArrowUp ×4", func() error { return press("ArrowUp", "ArrowUp", "ArrowUp", "ArrowUp") }, "a 2 0 0, b 55 0 7, c 0 0 0, w 0 0 0, h 0 0 0"},
		{"click c, Control+End", func() error { return all(click("#c"), press("Control+End")) }, "a 2 0 0, b 55 0 7, c 13 310 65, w 0 0 0, h 0 0 0"},
		{"Home", func() error { return press("Home") }, "a 2 0 0, b 55 0 7, c 13 2 6, w 0 0 0, h 0 0 0"},
		{"click h line 3", func() error {
			b, _, err := p.Locator("#h").BoundingBox(ctx)
			if err != nil {
				return err
			}
			return m.Click(ctx, b.X+20, b.Y+40)
		}, "a 2 0 0, b 55 0 7, c 13 2 6, w 0 0 0, h 0 0 5"},
		{"type z", func() error { return k.Type(ctx, "z") }, "a 2 0 0, b 55 0 7, c 13 2 6, w 0 0 0, h 2 0 6"},
		{"wheel w", func() error { return all(m.Move(ctx, 660, 30), m.Wheel(ctx, 0, 20)) }, "a 2 0 0, b 55 0 7, c 13 2 6, w 20 0 0, h 2 0 6"},
	} {
		if err := c.do(); err != nil {
			t.Fatalf("%s: %v", c.step, err)
		}
		if got := evalString(t, p, "() => res()", nil); got != c.want {
			t.Errorf("%s: scrollTop, scrollLeft and selectionStart %q, Chrome %q", c.step, got, c.want)
		}
	}
}

// TestTextAreaLayersChrome focuses a text area that does not scroll, one
// that scrolls across and one that scrolls both ways, among text areas
// that overflow down, across, both ways or not at all, and checks the
// page against Chrome 143's screenshots: which text Chrome draws in a
// layer over the caret's, grayscale, as it takes in what overlaps the
// caret, the focus ring or the scroll bars it draws as layers, and which
// it keeps LCD antialiased, on the page or in a layer of its own.
func TestTextAreaLayersChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/textarea/layers.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 800, Height: 300}, map[string]string{"/": string(html)})
	ctx := context.Background()
	for _, id := range []string{"a", "h1", "hv"} {
		if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		if err := p.Locator("#" + id).Click(ctx); err != nil {
			t.Fatal(err)
		}
		if err := p.Mouse().Move(ctx, 790, 290); err != nil {
			t.Fatal(err)
		}
		shotIs(t, p, "testdata/textarea/layers-"+id+".png")
	}
}

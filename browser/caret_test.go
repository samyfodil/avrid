package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// TestCaretChrome checks where the caret goes against Chrome 143 through
// Playwright 1.58 (zz_loc/caret/caret.mjs, testdata/caret/caret.want):
// the client rects of ranges in part of a text node, the caret
// caretPositionFromPoint and caretRangeFromPoint give for points over
// lines, wrapped ones, ligatures, combining marks and emoji, and spaced
// out letters, and where a click puts the caret in editable content.
func TestCaretChrome(t *testing.T) {
	notoEmoji(t)
	html, err := os.ReadFile("testdata/caret/caret.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/caret/caret.want")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(html)
	}))
	defer srv.Close()
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	lines := func(src string) []string {
		t.Helper()
		v, err := p.Evaluate(ctx, src, nil)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		if err := json.Unmarshal(v, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	var got []string
	for _, l := range lines("() => rangeRects()") {
		got = append(got, "rects "+l)
	}
	for _, l := range lines("() => carets()") {
		got = append(got, "caret "+l)
	}
	v, err := p.Evaluate(ctx, "() => { const r = ed.getBoundingClientRect(); return [r.left, r.top, r.width, r.height]; }", nil)
	if err != nil {
		t.Fatal(err)
	}
	var ed [4]float64
	if err := json.Unmarshal(v, &ed); err != nil {
		t.Fatal(err)
	}
	r2 := func(v float64) string { return fmt.Sprint(math.Round(v*100) / 100) }
	for y := ed[1] + 6; y < ed[1]+ed[3]; y += 9 {
		for x := ed[0] - 2; x < ed[0]+ed[2]+6; x += 11 {
			if err := p.Mouse().Click(ctx, x, y); err != nil {
				t.Fatal(err)
			}
			v, err := p.Evaluate(ctx, "() => sel()", nil)
			if err != nil {
				t.Fatal(err)
			}
			var s string
			if err := json.Unmarshal(v, &s); err != nil {
				t.Fatal(err)
			}
			got = append(got, "click "+r2(x)+","+r2(y)+" "+s)
		}
	}
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), got)
}

// TestEditLinesChrome moves the caret in editable content by the lines
// layout wraps it in, with ArrowUp and ArrowDown, which keep to the x they
// start from, Home and End, the last at a wrap leaving the caret on the
// line before it, with and without Shift, and checks the selection after
// each key against Chrome 143 through Playwright 1.58
// (zz_loc/lines/lines.mjs, testdata/caret/lines.want).
func TestEditLinesChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/caret/lines.html")
	if err != nil {
		t.Fatal(err)
	}
	steps, err := os.ReadFile("testdata/caret/lines.steps")
	if err != nil {
		t.Fatal(err)
	}
	p, done := editPage(t, string(html))
	defer done()
	ctx := context.Background()
	var got []string
	for _, s := range strings.Split(strings.TrimSpace(string(steps)), "\n") {
		f := strings.Fields(s)
		key, n := f[0], 1
		if k, times, ok := strings.Cut(key, "*"); ok {
			key = k
			fmt.Sscan(times, &n)
		}
		for i := range n {
			var err error
			switch key {
			case "focus":
				err = p.Locator("#ed").Focus(ctx)
			case "at":
				evalString(t, p, `a => at(a[0], +a[1], +a[2])`, f[1:])
			default:
				err = p.Keyboard().Press(ctx, key)
			}
			if err != nil {
				t.Fatal(err)
			}
			step := s
			if n > 1 {
				step += fmt.Sprintf(" #%d", i+1)
			}
			got = append(got, step+" -> "+evalString(t, p, `() => sel()`, nil))
		}
	}
	want, err := os.ReadFile("testdata/caret/lines.want")
	if err != nil {
		t.Fatal(err)
	}
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), got)
}

// TestShadowSelectionChrome selects text, puts the caret in editable
// content, and focuses a button in a shadow tree with text selected,
// each on testdata/shadowsel/page.html loaded afresh, and checks the
// page pixel for pixel, the button's box, what is hit at it and what
// has focus against Chrome 143: the shadow tree is laid out, painted and
// focusable whatever the selection is.
func TestShadowSelectionChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/shadowsel/page.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/shadowsel/shadowsel.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 300, Height: 120}, map[string]string{"/": string(src)})
	ctx := context.Background()
	var got []string
	for _, name := range []string{"range", "caret", "focus"} {
		if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Evaluate(ctx, "n => sel(n)", name); err != nil {
			t.Fatal(err)
		}
		b, err := p.Screenshot(ctx, ScreenshotOptions{Caret: true})
		if err != nil {
			t.Fatal(err)
		}
		g, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.ReadFile("testdata/shadowsel/" + name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		w, err := png.Decode(bytes.NewReader(f))
		if err != nil {
			t.Fatal(err)
		}
		if d := differ(rgba(g), rgba(w)); d != "" {
			t.Errorf("%s: %s", name, d)
		}
		got = append(got, name+" "+evalString(t, p, "() => probe()", nil))
	}
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), got)
}

// TestSelectionPaintChrome sets each selection of testdata/selpaint/
// sel.html on the page loaded afresh and checks it pixel for pixel
// against Chrome 143's screenshot with the caret shown, and the same for
// a click and a Shift click in editable content: the highlight of
// each text fragment, painted before its text, the selected text in
// white, unclipped where all of a fragment is selected, the line ends
// selected before more of the selection that shows, text user-select:
// none keeps unselected, and the caret in editable content, after the
// words of a wrapped line too, before and after the images of
// testdata/selpaint/img.html, as high as their lines, in the empty
// hosts of testdata/selpaint/empty.html, and in the text fields of
// testdata/selpaint/field.html, which show neither caret nor highlight
// while they have focus and the document's selection is elsewhere, the
// page then showing its own, and draw the text after a caret's focus ring
// grayscale antialiased (zz_loc/selpaint/field.mjs), and among the
// preserved spaces of testdata/selpaint/pre.html, those ending a line
// that hang past it too, kept in its box. Chrome paints the
// glyphs that are not selected whole before the selection's translucent
// highlight, where avrid clips them out of it: the columns listed for a
// case, at a fractional edge of its selection, may differ.
func TestSelectionPaintChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/selpaint/sel.html")
	if err != nil {
		t.Fatal(err)
	}
	img, err := os.ReadFile("testdata/selpaint/img.html")
	if err != nil {
		t.Fatal(err)
	}
	empty, err := os.ReadFile("testdata/selpaint/empty.html")
	if err != nil {
		t.Fatal(err)
	}
	field, err := os.ReadFile("testdata/selpaint/field.html")
	if err != nil {
		t.Fatal(err)
	}
	pre, err := os.ReadFile("testdata/selpaint/pre.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 300, Height: 240}, map[string]string{"/": string(src), "/img": string(img), "/empty": string(empty), "/field": string(field), "/pre": string(pre)})
	ctx := context.Background()
	edges := map[string][]int{"within": {28}, "shiftclick": {40}, "unselectable": {201}, "field-range": {19, 32}, "pre-range": {18}}
	names := []string{"within", "blocks", "inline", "all", "element", "caret", "caretbr", "caretend",
		"caretmid", "caretwrap", "caretup", "caretblock", "edrange", "none", "click", "shiftclick", "unselectable"}
	for _, n := range []string{"before", "after", "alonebefore", "aloneafter", "onlybefore", "onlyafter"} {
		names = append(names, "img-"+n)
	}
	for _, n := range "abcdefghi" {
		names = append(names, "empty-"+string(n))
	}
	for _, n := range []string{"caret", "range", "away", "awaycaret", "awaytext", "back", "area", "areacaret"} {
		names = append(names, "field-"+n)
	}
	for _, n := range []string{"end", "mid", "br", "wrapin", "wrap", "clamp", "range"} {
		names = append(names, "pre-"+n)
	}
	for _, name := range names {
		path, sel := "/", name
		if page, n, ok := strings.Cut(name, "-"); ok {
			path, sel = "/"+page, n
		}
		if _, err := p.Goto(ctx, srv.URL+path, GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		m, k := p.Mouse(), p.Keyboard()
		switch name {
		case "click":
			err = m.Click(ctx, 60, 155)
		case "shiftclick":
			err = errors.Join(m.Click(ctx, 40, 155), k.Down(ctx, "Shift"), m.Click(ctx, 100, 175), k.Up(ctx, "Shift"))
		default:
			_, err = p.Evaluate(ctx, "n => sel(n)", sel)
		}
		if err == nil && name == "caretup" {
			err = k.Press(ctx, "End")
		}
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b, err := p.Screenshot(ctx, ScreenshotOptions{Caret: true})
		if err != nil {
			t.Fatal(err)
		}
		g, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.ReadFile("testdata/selpaint/" + name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		w, err := png.Decode(bytes.NewReader(f))
		if err != nil {
			t.Fatal(err)
		}
		got, want := rgba(g), rgba(w)
		for _, x := range edges[name] {
			for y := range want.Rect.Dy() {
				got.SetRGBA(x, y, want.RGBAAt(x, y))
			}
		}
		if d := differ(got, want); d != "" {
			t.Errorf("%s: %s", name, d)
		}
	}
}

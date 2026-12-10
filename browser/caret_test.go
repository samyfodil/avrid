package browser

import (
	"context"
	"encoding/json"
	"fmt"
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

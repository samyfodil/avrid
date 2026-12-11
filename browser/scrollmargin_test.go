package browser

import (
	"context"
	"os"
	"testing"
)

// TestScrollMarginChrome checks scroll-margin and scroll-padding against
// Chrome 143: the margin grows the box scrollIntoView, scrollIntoViewIfNeeded
// and a fragment bring into view, and the padding, the root element's for
// the viewport, narrows what shows it; and their computed values, logical
// ones and shorthands, and the style attribute's.
func TestScrollMarginChrome(t *testing.T) {
	page, err := os.ReadFile("testdata/scrollmargin/page.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 300}, map[string]string{"/": string(page)})
	if _, err := p.Goto(context.Background(), srv.URL+"/#u", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := evalString(t, p, `() => String(scrollY)`, nil); got != "1954" {
		t.Errorf("fragment: scrollY %s, want 1954", got)
	}
	for _, c := range []struct{ id, arg, want string }{
		{"t", "undefined", "950 0"},
		{"t", "{block: 'end'}", "775 0"},
		{"t", "{block: 'center'}", "863 0"},
		{"t", "{block: 'nearest'}", "775 0"},
		{"u", "undefined", "1954 0"},
		{"in", "undefined", "80 485"},
		{"in", "{block: 'end'}", "0 433"},
	} {
		got := evalString(t, p, `() => { scrollTo(0, 0); document.getElementById('box').scrollTop = 0; document.getElementById('`+c.id+`').scrollIntoView(`+c.arg+`); return Math.round(scrollY) + ' ' + Math.round(document.getElementById('box').scrollTop) }`, nil)
		if got != c.want {
			t.Errorf("%s.scrollIntoView(%s): %s, want %s", c.id, c.arg, got, c.want)
		}
	}
	for arg, want := range map[string]string{"": "863", "false": "775"} {
		if got := evalString(t, p, `() => { scrollTo(0, 0); document.getElementById('t').scrollIntoViewIfNeeded(`+arg+`); return String(Math.round(scrollY)) }`, nil); got != want {
			t.Errorf("scrollIntoViewIfNeeded(%s): %s, want %s", arg, got, want)
		}
	}
	for _, c := range []struct{ id, prop, want string }{
		{"t", "scroll-margin", "20px 0px 10px"},
		{"t", "scroll-margin-top", "20px"},
		{"t", "scroll-margin-bottom", "10px"},
		{"u", "scroll-margin", "16px 0px 32px"},
		{"u", "scroll-margin-block-start", "16px"},
		{"u", "scroll-margin-bottom", "32px"},
		{"box", "scroll-padding", "10% 0px 5px"},
		{"box", "scroll-padding-top", "10%"},
		{"box", "scroll-padding-right", "0px"},
		{"box", "scroll-padding-bottom", "5px"},
		{"l", "scroll-margin", "0px 4px 0px 3px"},
		{"l", "scroll-margin-inline-start", "3px"},
		{"l", "scroll-padding", "1px 2% calc(10% + 2px)"},
		{"l", "scroll-padding-inline-start", "2%"},
		{"l", "scroll-padding-bottom", "calc(10% + 2px)"},
		{"l", "scroll-padding-block", "1px calc(10% + 2px)"},
		{"bad", "scroll-margin", "0px"},
		{"bad", "scroll-padding", "auto"},
	} {
		got := evalString(t, p, `([id, prop]) => getComputedStyle(document.getElementById(id)).getPropertyValue(prop)`, []string{c.id, c.prop})
		if got != c.want {
			t.Errorf("%s %s: %q, want %q", c.id, c.prop, got, c.want)
		}
	}
	if got := evalString(t, p, `() => getComputedStyle(document.documentElement).scrollPadding`, nil); got != "30px auto 5%" {
		t.Errorf("html scroll-padding: %q, want %q", got, "30px auto 5%")
	}
	got := evalString(t, p, `() => { const e = document.getElementById('bad'); e.style.scrollMargin = '1px 2px'; e.style.scrollPaddingBlock = '3px'; return e.style.cssText + ' | ' + getComputedStyle(e).scrollMarginLeft + ' ' + getComputedStyle(e).scrollPaddingBottom }`, nil)
	if want := "scroll-margin: 1px 2px; scroll-padding-block: 3px; | 2px 3px"; got != want {
		t.Errorf("style attribute: %q, want %q", got, want)
	}
}

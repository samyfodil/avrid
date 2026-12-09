package page

import (
	"fmt"
	"strings"
	"testing"
)

// TestStyleSharedByName checks that siblings matching the same rules share
// a style only if they have the same name, as what is set after the
// cascade depends on it: an element after a noscript is not hidden as the
// noscript is, and a replaced element under display: contents has no box,
// as in Chrome.
func TestStyleSharedByName(t *testing.T) {
	const src = `<!doctype html><style>.c{display:contents}</style><body><div id=d><span class=c>s</span><img class=c><input class=c><b class=c>b</b><noscript>ns</noscript><span>t</span></div>`
	p, err := Open([]byte(src), Options{Width: 800, Height: 600, Scripting: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	d := p.ElementByID("d")
	var got []string
	for _, e := range d.Children() {
		if e.LocalName() != "noscript" {
			got = append(got, e.LocalName()+":"+e.ComputedStyle("display"))
		}
	}
	got = append(got, fmt.Sprint(len(d.LastChild().Rects())))
	const chrome = "span:contents img:none input:none b:contents span:inline 1"
	if s := strings.Join(got, " "); s != chrome {
		t.Errorf("got %s\nChrome %s", s, chrome)
	}
}

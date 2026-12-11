package browser

import (
	"context"
	"os"
	"testing"
)

// TestBackgroundLocalChrome checks background layers of
// background-attachment: local against Chrome 143, run with its scroll
// bars shown, before and after its boxes scroll: positioned and painted
// in what a scroller scrolls, from its padding or content box there, as
// it scrolls down, right and, in right-to-left text, left, beside layers
// that stay put, in a box that only a script scrolls, and as scroll on a
// box that does not scroll; and the content of a box with rounded corners
// a script scrolls. A gradient tile repeated from the content box, and a
// gradient in a box only a script scrolls, which Chrome paints with the
// box rather than with what it scrolls, and the ends of horizontal scroll
// bars' thumbs can be a level off; the corners of the rounded box, three.
func TestBackgroundLocalChrome(t *testing.T) {
	page, err := os.ReadFile("testdata/bglocal/page.html")
	if err != nil {
		t.Fatal(err)
	}
	dot, err := os.ReadFile("testdata/bglocal/dot.png")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 420, Height: 360}, map[string]string{"/": string(page), "/dot.png": string(dot)})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	near := []nearBox{{[4]int{140, 12, 256, 112}, 1}, {[4]int{268, 120, 384, 220}, 1}, {[4]int{140, 120, 256, 220}, 3}, {[4]int{12, 304, 384, 328}, 1}}
	if d := nearShotBy(t, p, "testdata/bglocal/page.png", near); d != "" {
		t.Error(d)
	}
	evalString(t, p, `() => {
		for (const id of ['a', 'b', 'c', 'e', 'g', 'i']) document.getElementById(id).scrollTop = 50
		for (const id of ['f', 'g']) document.getElementById(id).scrollLeft = 60
		document.getElementById('h').scrollLeft = -60
		return ''
	}`, nil)
	if d := nearShotBy(t, p, "testdata/bglocal/scrolled.png", near); d != "" {
		t.Error(d)
	}
}

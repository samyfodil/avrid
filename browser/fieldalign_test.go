package browser

import (
	"context"
	"image"
	"os"
	"slices"
	"testing"
)

// TestFieldAlignChrome checks text fields aligned right and centered, and
// right to left, with text that fits and text that overflows, and their
// placeholders, against Chrome 143's screenshots: their lines are aligned
// as Blink aligns a last line, start-aligned if they overflow, and the
// caret is where Blink draws it at Home and End and as the user types,
// each edit bringing it into view. Chrome's spelling marks are left out.
func TestFieldAlignChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/states/align.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 400}, map[string]string{"/": string(html)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	top := map[string]int{"a1": 8, "a2": 33, "a3": 58, "a4": 83, "a5": 108, "a6": 133, "a8": 183, "a9": 208, "a10": 233, "a11": 258, "a12": 283}
	is := func(id, state string) {
		t.Helper()
		w := 193
		if id == "a12" {
			w = 56
		}
		r := image.Rect(8, top[id]-4, 8+w, top[id]+25)
		shotRegionIs(t, p, ScreenshotOptions{Caret: true}, r, "testdata/states/align-"+id+"-"+state+".png", 0)
	}
	blur := func(id string) {
		if _, err := p.Evaluate(ctx, "id => document.getElementById(id).blur()", id); err != nil {
			t.Fatal(err)
		}
	}
	must(t, p.Mouse().Move(ctx, 390, 390))
	for _, id := range []string{"a1", "a2", "a3", "a4", "a5", "a6", "a8", "a9", "a10", "a11", "a12"} {
		is(id, "none")
	}
	kb := p.Keyboard()
	for _, id := range []string{"a1", "a2", "a3", "a4", "a10", "a11", "a12"} {
		must(t, p.Locator("#"+id).Click(ctx))
		must(t, kb.Press(ctx, "Home"))
		is(id, "khome")
		must(t, kb.Press(ctx, "End"))
		is(id, "kend")
		blur(id)
	}
	for _, id := range []string{"a1", "a2", "a3", "a4", "a5", "a6", "a12"} {
		must(t, p.Locator("#"+id).Click(ctx))
		must(t, kb.Press(ctx, "End"))
		must(t, kb.Type(ctx, "x"))
		is(id, "typeend")
		must(t, kb.Press(ctx, "Home"))
		must(t, kb.Type(ctx, "y"))
		is(id, "typehome")
		must(t, kb.Press(ctx, "End"))
		if slices.Contains([]string{"a1", "a2", "a4", "a6", "a12"}, id) {
			is(id, "backend")
		}
		blur(id)
	}
}

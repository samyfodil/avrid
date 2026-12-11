package browser

import (
	"context"
	"os"
	"testing"
)

// TestRangeBoxChrome checks the box of a range input against Chrome
// 143's: with appearance auto its theme paints the track and thumb in
// place of its background and borders, which it does not paint even when
// set, but its shadows and outline are painted; with appearance none its
// background, Field unless set, and borders are painted under its thumb.
// The theme draws the track across the border box, the thumb in the
// content box. The antialiased ends of the track, which Chrome edges with
// a translucent stroke and avrid with opaque colors that match it over
// white, are up to 33 levels off over the page's red.
func TestRangeBoxChrome(t *testing.T) {
	page, err := os.ReadFile("testdata/range/page.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 300, Height: 300}, map[string]string{"/": string(page)})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	ends := []nearBox{{[4]int{21, 12, 25, 178}, 33}, {[4]int{144, 12, 148, 178}, 33}, {[4]int{150, 74, 154, 84}, 33}}
	if d := nearShotBy(t, p, "testdata/range/page.png", ends); d != "" {
		t.Error(d)
	}
	want := map[string]string{"a": "rgb(255, 255, 255)", "b": "rgb(51, 102, 204)", "g": "rgb(255, 255, 255)", "h": "rgb(51, 102, 204)"}
	for id, w := range want {
		if got := evalString(t, p, `(id) => getComputedStyle(document.getElementById(id)).backgroundColor`, id); got != w {
			t.Errorf("%s: background-color %q, want %q", id, got, w)
		}
	}
}

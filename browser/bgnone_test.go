package browser

import (
	"context"
	"os"
	"testing"
)

// TestBackgroundNoneLayerChrome checks background and mask layers whose
// image is none among others against Chrome 143: they keep the layers
// below them at their places in the lists of positions, sizes and
// repeats, as getComputedStyle prints, and paint nothing.
func TestBackgroundNoneLayerChrome(t *testing.T) {
	page, err := os.ReadFile("testdata/bgnone/page.html")
	if err != nil {
		t.Fatal(err)
	}
	dot, err := os.ReadFile("testdata/bgnone/dot.png")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 420, Height: 300}, map[string]string{"/": string(page), "/dot.png": string(dot)})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if d := nearShot(t, p, "testdata/bgnone/page.png", nil); d != "" {
		t.Error(d)
	}
	for _, c := range []struct{ id, prop, want string }{
		{"a", "background-image", "none, linear-gradient(90deg, rgb(204, 51, 51) 50%, rgb(51, 102, 204) 50%)"},
		{"a", "background-position", "0% 0%, 10px 10px"},
		{"a", "background-size", "auto, 40px 40px"},
		{"a", "background-repeat", "repeat, no-repeat"},
		{"b", "background-image", `none, url("` + srv.URL + `/dot.png")`},
		{"b", "background-position", "0% 0%, calc(100% - 10px) calc(100% - 10px)"},
		{"c", "background-image", "linear-gradient(rgb(51, 170, 51), rgb(51, 170, 51)), none, linear-gradient(rgb(204, 51, 51), rgb(204, 51, 51))"},
		{"c", "background-size", "30px 30px, 60px 60px, 90px 90px"},
		{"d", "mask-image", "none, linear-gradient(rgb(0, 0, 0), rgb(0, 0, 0))"},
		{"d", "mask-position", "0% 0%, 100% 100%"},
		{"d", "mask-size", "auto, 50% 50%"},
		{"f", "background-image", `url("` + srv.URL + `/dot.png"), none`},
		{"f", "background-repeat", "no-repeat, repeat"},
	} {
		got := evalString(t, p, `([id, prop]) => getComputedStyle(document.getElementById(id)).getPropertyValue(prop)`, []string{c.id, c.prop})
		if got != c.want {
			t.Errorf("%s %s: got %q, want %q", c.id, c.prop, got, c.want)
		}
	}
}

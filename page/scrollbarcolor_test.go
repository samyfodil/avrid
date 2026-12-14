package page

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"testing"
)

// TestColorSchemeComputed checks color-scheme's computed value against
// what Chrome 143's getComputedStyle gives, on the element and on a child
// that inherits it; a value Chrome rejects leaves it normal.
func TestColorSchemeComputed(t *testing.T) {
	for _, c := range [][2]string{
		{"", "normal"}, {"normal", "normal"}, {"NORMAL", "normal"}, {"light", "light"}, {"dark", "dark"},
		{"light dark", "light dark"}, {"dark light", "dark light"}, {"Light Dark", "light dark"},
		{"only dark", "dark only"}, {"dark only", "dark only"}, {"ONLY dark", "dark only"}, {"only light", "light only"},
		{"DARK", "dark"}, {"light foo", "light foo"}, {"FOO", "FOO"}, {"Foo dark", "Foo dark"}, {"only foo", "foo only"},
		{"light light", "light light"}, {"dark   light", "dark light"}, {"none", "none"}, {"auto", "auto"},
		{"only", "normal"}, {"Only", "normal"}, {"normal dark", "normal"}, {"dark normal", "normal"}, {"normal normal", "normal"},
		{"only only dark", "normal"}, {"light only dark", "normal"}, {"default", "normal"}, {"light, dark", "normal"},
		{"inherit dark", "normal"}, {"dark 5", "normal"}, {"dark 'x'", "normal"}, {"inherit", "normal"}, {"initial", "normal"},
	} {
		p, err := Open([]byte(`<!doctype html><div id=a style="color-scheme:`+c[0]+`"><div id=b></div></div>`), Options{Width: 100, Height: 100})
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"a", "b"} {
			if got := p.ElementByID(id).ComputedStyle("color-scheme"); got != c[1] {
				t.Errorf("color-scheme:%s: #%s computes %q, Chrome %q", c[0], id, got, c[1])
			}
		}
		p.Close()
	}
	// A meta color scheme changes the page's, not the property.
	p, err := Open([]byte(`<!doctype html><meta name=color-scheme content=dark><div id=a style="color:CanvasText"></div>`), Options{Width: 100, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	a := p.ElementByID("a")
	if got, col := a.ComputedStyle("color-scheme"), a.ComputedStyle("color"); got != "normal" || col != "rgb(255, 255, 255)" {
		t.Errorf("under a dark meta, color-scheme %q and CanvasText %q, Chrome normal and rgb(255, 255, 255)", got, col)
	}
}

// TestScrollbarColorComputed checks scrollbar-color's computed value
// against Chrome 143's: both colors resolved, currentcolor in the color of
// each element that inherits it, light-dark() in the scheme of the one
// that sets it, and auto for anything but two colors.
func TestScrollbarColorComputed(t *testing.T) {
	for _, c := range [][2]string{
		{"", "auto"}, {"auto", "auto"}, {"AUTO", "auto"}, {"#2a2f37 transparent", "rgb(42, 47, 55) rgba(0, 0, 0, 0)"},
		{"red blue", "rgb(255, 0, 0) rgb(0, 0, 255)"}, {"currentcolor red", "rgb(0, 128, 0) rgb(255, 0, 0)"},
		{"currentColor currentColor", "rgb(0, 128, 0) rgb(0, 128, 0)"},
		{"rgb(1 2 3 / .5) hsl(120 50% 50%)", "rgba(1, 2, 3, 0.5) rgb(64, 191, 64)"},
		{"transparent transparent", "rgba(0, 0, 0, 0) rgba(0, 0, 0, 0)"},
		{"red", "auto"}, {"red blue green", "auto"}, {"auto red", "auto"}, {"none", "auto"}, {"inherit", "auto"},
	} {
		p, err := Open([]byte(`<!doctype html><div id=a style="color:green;scrollbar-color:`+c[0]+`"><div id=b></div></div>`), Options{Width: 100, Height: 100})
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"a", "b"} {
			if got := p.ElementByID(id).ComputedStyle("scrollbar-color"); got != c[1] {
				t.Errorf("scrollbar-color:%s: #%s computes %q, Chrome %q", c[0], id, got, c[1])
			}
		}
		p.Close()
	}
	p, err := Open([]byte(`<!doctype html><div id=a style="color:green;scrollbar-color:currentcolor red;accent-color:currentcolor"><div id=b style="color:blue"></div></div>`+
		`<div id=c style="color-scheme:dark;scrollbar-color:light-dark(red,blue) light-dark(green,yellow)"><div id=d style="color-scheme:light"></div></div>`), Options{Width: 100, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, c := range [][3]string{
		{"a", "scrollbar-color", "rgb(0, 128, 0) rgb(255, 0, 0)"}, {"b", "scrollbar-color", "rgb(0, 0, 255) rgb(255, 0, 0)"},
		{"a", "accent-color", "rgb(0, 128, 0)"}, {"b", "accent-color", "rgb(0, 0, 255)"},
		{"c", "scrollbar-color", "rgb(0, 0, 255) rgb(255, 255, 0)"}, {"d", "scrollbar-color", "rgb(0, 0, 255) rgb(255, 255, 0)"},
	} {
		if got := p.ElementByID(c[0]).ComputedStyle(c[1]); got != c[2] {
			t.Errorf("#%s %s: %q, Chrome %q", c[0], c[1], got, c[2])
		}
	}
}

// TestScrollbarColorChrome draws scroll bars in the colors scrollbar-color
// gives them against Chrome 143's screenshots of testdata/bars/colors.html,
// to the pixel: opaque, thin on a transparent track, translucent,
// currentcolor, inherited from the root, whose colors the viewport's bars
// take too, and auto among them, scrolled so that some arrows cannot
// scroll further. Then with the mouse over a thumb of each kind, over an
// arrow that can scroll and one that cannot, and over the viewport's
// thumb, which sets the part apart from what is behind it as Chrome does.
func TestScrollbarColorChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/bars/colors.html")
	if err != nil {
		t.Fatal(err)
	}
	p := openScrolled(t, string(src), 420, 300)
	for _, s := range []struct {
		id        string
		top, left float64
	}{{"b", 200, 60}, {"c", 505, 185}, {"d", 100, 0}, {"e", 250, 90}, {"f", 300, 100}} {
		p.ElementByID(s.id).ScrollBoxTo(s.left, s.top)
	}
	hovers := [][2]float64{{122, 36}, {382, 78}, {382, 96}, {255, 53}, {40, 252}, {385, 155}, {412, 50}}
	for i := -1; i < len(hovers); i++ {
		name := "colors"
		if i >= 0 {
			name = fmt.Sprintf("colors-hover%d", i)
			p.MouseMove(hovers[i][0], hovers[i][1], Mods{})
		}
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open("testdata/bars/" + name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		want, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		got := viewport(p)
		if n, at := unlikePixels(got, want); n > 0 {
			t.Errorf("%s: %d pixels unlike Chrome's, first at %v", name, n, at)
		}
	}
}

// unlikePixels counts the pixels of got whose color is not want's, and
// gives the first.
func unlikePixels(got *image.RGBA, want image.Image) (n int, first image.Point) {
	b := want.Bounds()
	for y := range b.Dy() {
		for x := range b.Dx() {
			r, g, bl, _ := want.At(b.Min.X+x, b.Min.Y+y).RGBA()
			if c := got.RGBAAt(x, y); c.R != uint8(r>>8) || c.G != uint8(g>>8) || c.B != uint8(bl>>8) {
				if n == 0 {
					first = image.Pt(x, y)
				}
				n++
			}
		}
	}
	return n, first
}

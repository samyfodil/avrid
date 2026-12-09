package page

import (
	"slices"
	"strings"
	"testing"
)

func TestPickCandidate(t *testing.T) {
	for _, c := range []struct {
		set, src string
		size     float32
		url      string
		density  float32
	}{
		{"a.png", "", 800, "a.png", 1},
		{"a.png 1x, b.png 2x", "", 800, "a.png", 1},
		{"b.png 2x, c.png 3x", "s.png", 800, "s.png", 1},
		{"b.png 2x, c.png 3x", "", 800, "b.png", 2},
		{"h.png 0.5x, q.png 0.25x", "", 800, "h.png", 0.5},
		{"s.png 400w, m.png 800w, l.png 1600w", "x.png", 800, "m.png", 1},
		{"s.png 400w, l.png 1600w", "", 200, "s.png", 2},
		{"a.png,b.png 2x", "", 800, "a.png,b.png", 2},
		{"a.png, b.png 2x", "", 800, "a.png", 1},
		{"data:image/png;base64,AAA= 2x", "", 800, "data:image/png;base64,AAA=", 2},
		{"a.png 1x 2x, b.png 2x", "", 800, "b.png", 2},
		{"a.png -1x, b.png 1.5x", "", 800, "b.png", 1.5},
		{"a.png 100w 50h", "", 50, "a.png", 2},
		{"a.png 1e1x", "", 800, "a.png", 10},
		{"a.png nonsense", "", 800, "", 0},
	} {
		var src []byte
		if c.src != "" {
			src = []byte(c.src)
		}
		url, d, ok := pickCandidate([]byte(c.set), src, c.size)
		if string(url) != c.url || d != c.density || ok != (c.url != "") {
			t.Errorf("%q src %q: got %q %v %v, want %q %v", c.set, c.src, url, d, ok, c.url, c.density)
		}
	}
}

func TestParseDecimal(t *testing.T) {
	for in, want := range map[string]float64{"1": 1, "2.5": 2.5, ".5": .5, "3.": 3, "1e2": 100, "25E-1": 2.5} {
		if v, ok := parseDecimal([]byte(in)); !ok || v != want {
			t.Errorf("%q: %v %v, want %v", in, v, ok, want)
		}
	}
	for _, in := range []string{"", ".", "1e", "x", "1.2.3", "+1", "1e+"} {
		if _, ok := parseDecimal([]byte(in)); ok {
			t.Errorf("%q parsed", in)
		}
	}
}

// TestImageSource checks which URL an image element fetches: a matching
// picture source of a type the decoders read, or of none, its srcset by
// density or by width against sizes, or src.
func TestImageSource(t *testing.T) {
	for _, c := range []struct {
		html string
		want []string
	}{
		{`<img src="a.png" srcset="b.png 2x">`, []string{"a.png"}},
		{`<img srcset="b.png 2x">`, []string{"b.png"}},
		{`<img src="a.png" srcset="s.png 200w, l.png 800w" sizes="(max-width: 500px) 100px, 50vw">`, []string{"l.png"}},
		{`<img src="a.png" srcset="s.png 200w, l.png 800w" sizes="(min-width: 500px) 150px, 50vw">`, []string{"s.png"}},
		{`<picture><source srcset="v.avif" type="image/avif"><source media="(max-width: 100px)" srcset="n.png"><source srcset="p.png"><img src="a.png"></picture>`, []string{"p.png"}},
		{`<picture><source srcset="v.avif" type="image/avif"><source srcset="w.webp" type="image/webp"><img src="a.png"></picture>`, []string{"w.webp"}},
		{`<picture><source srcset="w.webp" type=" IMAGE/WEBP; codecs=x "><img src="a.png"></picture>`, []string{"w.webp"}},
		{`<picture><source srcset="b.bmp" type="image/bmp"><source srcset="s.svg" type="image/svg+xml"><img src="a.png"></picture>`, []string{"s.svg"}},
		{`<picture><source srcset="t.txt" type="text/plain"><source srcset="e.png" type=""><img src="a.png"></picture>`, []string{"e.png"}},
		{`<picture><source srcset="s.png" media="screen and (min-width: 300px)"><img src="a.png"></picture>`, []string{"s.png"}},
		{`<picture><img src="a.png"><source srcset="late.png"></picture>`, []string{"a.png"}},
		{`<picture><source srcset=" "><img src="a.png"></picture>`, []string{"a.png"}},
	} {
		var got []string
		res := func(u string, _ Kind) ([]byte, error) {
			got = append(got, strings.Clone(u)) // u lives in page memory
			return nil, errMissing
		}
		p, err := Load([]byte(c.html), Options{Width: 640, BaseURL: "http://x/", Resources: res})
		if err != nil {
			t.Fatal(err)
		}
		p.Close()
		for i := range got {
			got[i] = got[i][len("http://x/"):]
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: fetched %q, want %q", c.html, got, c.want)
		}
	}
}

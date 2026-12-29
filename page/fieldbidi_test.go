package page

import (
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"slices"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

// unitByte is the byte offset in v of UTF-16 offset u, as scripts count.
func unitByte(v string, u int) int {
	i := 0
	for k := 0; k < u && i < len(v); {
		r, n := utf8.DecodeRuneInString(v[i:])
		k += utf16.RuneLen(r)
		i += n
	}
	return i
}

// byteUnit is the UTF-16 offset of byte offset b of v.
func byteUnit(v string, b int) int { return len(utf16.Encode([]rune(v[:b]))) }

// TestFieldBidiStatesChrome draws the page of issue 28, text fields whose
// values hold Arabic alone and beside Latin letters and digits in fields
// of each direction, and the same in Hebrew with a text area, in the
// states the issue goes through (loaded, typed into, left, with the caret
// in a field), and with selections across runs of both directions,
// against Chrome's pixels. Each field's text is laid out by the bidi
// algorithm in the field's direction in every state. Hebrew matches to
// the pixel; Arabic letters are drawn a few levels off Chrome's along
// their joins, as they are in any text, by the counts given.
func TestFieldBidiStatesChrome(t *testing.T) {
	sel := func(id string, a, b int) func(p *Page) {
		return func(p *Page) {
			f := p.ElementByID(id)
			f.Focus()
			v := f.Value()
			if a < 0 {
				a, b = len(v), len(v)
			} else {
				a, b = unitByte(v, a), unitByte(v, b)
			}
			f.SetSelection(a, b, false)
		}
	}
	type state struct {
		name string
		do   func(p *Page)
		diff int
	}
	steps := func(word string, diffs ...int) []state {
		return []state{
			{"load", func(*Page) {}, diffs[0]},
			{"typed", func(p *Page) { p.ElementByID("g").Focus(); p.Type(word) }, diffs[1]},
			{"blur", func(p *Page) { p.ElementByID("g").Blur() }, diffs[2]},
			{"fcaret", sel("f", -1, -1), diffs[3]},
		}
	}
	for _, c := range []struct {
		name   string
		h      int
		states []state
	}{
		{"arabic", 300, steps("مرحبا", 561, 655, 655, 655)},
		{"hebrew", 350, append(steps("שלום", 0, 0, 0, 0),
			state{"fsel", sel("f", 2, 9), 0},
			state{"asel", sel("a", 1, 3), 0},
			state{"hsel", sel("h", 2, 10), 0},
			state{"hcaret", sel("h", 4, 4), 0})},
	} {
		t.Run(c.name, func(t *testing.T) {
			src, err := os.ReadFile("testdata/select/bidi-" + c.name + ".html")
			if err != nil {
				t.Fatal(err)
			}
			p, err := Open(src, Options{Width: 280, Height: c.h, MinHeight: c.h})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			for _, s := range c.states {
				s.do(p)
				if err := p.Render(); err != nil {
					t.Fatal(err)
				}
				r, err := os.Open("testdata/select/bidi-" + c.name + "-" + s.name + ".png")
				if err != nil {
					t.Fatal(err)
				}
				want, err := png.Decode(r)
				r.Close()
				if err != nil {
					t.Fatal(err)
				}
				if n := pixelsUnlike(p.Image(), want); n != s.diff {
					t.Errorf("%s: %d pixels unlike Chrome's, want %d", s.name, n, s.diff)
				}
			}
		})
	}
}

// bidiChrome is what Chrome 143 shows of each field of a page of
// bidi-chrome.json: the column of its caret, red, from the field's left,
// at each offset; the offsets ArrowRight takes the caret to from the
// start and ArrowLeft from the end; and the columns its selection's
// highlight fills, [from, to), for selections [a, b).
type bidiChrome struct {
	Caret       []int
	Right, Left []int
	Sel         []struct {
		A, B  int
		Spans [][2]int
	}
}

func (s *bidiChrome) UnmarshalJSON(b []byte) error {
	var raw struct {
		Caret       []int
		Right, Left []int
		Sel         [][3]json.RawMessage
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	s.Caret, s.Right, s.Left = raw.Caret, raw.Right, raw.Left
	for _, r := range raw.Sel {
		var e struct {
			A, B  int
			Spans [][2]int
		}
		for i, p := range []any{&e.A, &e.B, &e.Spans} {
			if err := json.Unmarshal(r[i], p); err != nil {
				return err
			}
		}
		s.Sel = append(s.Sel, e)
	}
	return nil
}

// TestFieldBidiCaretsChrome checks the caret and selection of text fields
// and text areas holding Arabic and Hebrew alone and beside Latin letters
// and digits, in each direction, against Chrome's: the caret at each
// offset where Blink's AdjustInlineCaretPositionForBidiText puts it
// between runs and at the line's ends, ArrowLeft and ArrowRight moving it
// a character back or on in the field's direction, and each run's part
// of a selection highlighted on its own. Password, url, tel and search
// fields and placeholders lay their text out as a text field does.
func TestFieldBidiCaretsChrome(t *testing.T) {
	b, err := os.ReadFile("testdata/select/bidi-chrome.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]map[string]*bidiChrome
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bidi-fields", "bidi-areas", "bidi-types"} {
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile("testdata/select/" + name + ".html")
			if err != nil {
				t.Fatal(err)
			}
			p, err := Open(src, Options{Width: 800, Height: 600})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			ids := make([]string, 0, len(want[name]))
			for id := range want[name] {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			for _, id := range ids {
				w := want[name][id]
				f := p.ElementByID(id)
				x, y, fw, fh, _ := f.Bounds()
				box := image.Rect(int(x), int(y), int(x+fw), int(y+fh))
				v := f.Value()
				set := func(a, b int) {
					f.Focus()
					f.SetSelection(unitByte(v, a), unitByte(v, b), false)
				}
				shot := func() *image.RGBA {
					if err := p.Render(); err != nil {
						t.Fatal(err)
					}
					return p.Image()
				}
				var caret []int
				for o := range w.Caret {
					set(o, o)
					caret = append(caret, redColumn(shot(), box))
				}
				if !slices.Equal(caret, w.Caret) {
					t.Errorf("%s %q: caret at %v, want %v", id, v, caret, w.Caret)
				}
				moves := func(from int, key string, n int) []int {
					set(from, from)
					var got []int
					for range n {
						p.KeyDown(key, "", Mods{})
						p.KeyUp(key, "", Mods{})
						a, _, _ := f.Selection()
						got = append(got, byteUnit(v, a))
					}
					return got
				}
				if w.Right != nil {
					if got := moves(0, "ArrowRight", len(w.Right)); !slices.Equal(got, w.Right) {
						t.Errorf("%s %q: ArrowRight to %v, want %v", id, v, got, w.Right)
					}
					if got := moves(len(w.Caret)-1, "ArrowLeft", len(w.Left)); !slices.Equal(got, w.Left) {
						t.Errorf("%s %q: ArrowLeft to %v, want %v", id, v, got, w.Left)
					}
				}
				for _, s := range w.Sel {
					set(s.A, s.B)
					if got := highlightSpans(shot(), box); fmt.Sprint(got) != fmt.Sprint(s.Spans) {
						t.Errorf("%s %q: %d,%d highlights %v, want %v", id, v, s.A, s.B, got, s.Spans)
					}
				}
			}
		})
	}
}

// redColumn is the first column of box in img with the red of a caret,
// from box's left, or -1.
func redColumn(img *image.RGBA, box image.Rectangle) int {
	for x := box.Min.X; x < box.Max.X; x++ {
		for y := box.Min.Y; y < box.Max.Y; y++ {
			if c := img.RGBAAt(x, y); c.R > 200 && c.G < 40 && c.B < 40 {
				return x - box.Min.X
			}
		}
	}
	return -1
}

// highlightSpans are the runs of columns of box in img the selection's
// highlight color is in, [from, to) from box's left.
func highlightSpans(img *image.RGBA, box image.Rectangle) [][2]int {
	on := func(x int) bool {
		for y := box.Min.Y; y < box.Max.Y; y++ {
			if c := img.RGBAAt(x, y); c.R == 51 && c.G == 103 && c.B == 209 {
				return true
			}
		}
		return false
	}
	out := [][2]int{}
	for x := box.Min.X; x < box.Max.X; x++ {
		if !on(x) {
			continue
		}
		e := x + 1
		for e < box.Max.X && on(e) {
			e++
		}
		out = append(out, [2]int{x - box.Min.X, e - box.Min.X})
		x = e
	}
	return out
}

// TestFieldBidiKeysChrome checks the arrow keys in text fields and text
// areas against Chrome's selections: ArrowLeft moves the caret, a
// character or with Control a word, on in a right-to-left field and back
// in a left-to-right one, and a selection collapses to the end on the
// key's side in its text's direction, as Blink's SelectionModifier
// moves it.
func TestFieldBidiKeysChrome(t *testing.T) {
	const page = `<!doctype html><meta charset="utf-8">` +
		`<input id=r dir=rtl value="abc def ghi"><input id=ra dir=rtl value="مرحبا بكم هنا">` +
		`<input id=l value="مرحبا بكم هنا"><input id=au dir=auto value="مرحبا بكم هنا">` +
		`<textarea id=ta dir=rtl>abc def ghi</textarea>`
	ctrl, shift := Mods{Ctrl: true}, Mods{Shift: true}
	steps := []struct {
		a, b int
		key  string
		m    Mods
	}{
		{2, 5, "ArrowLeft", Mods{}}, {2, 5, "ArrowRight", Mods{}},
		{0, 0, "ArrowLeft", ctrl}, {11, 11, "ArrowRight", ctrl},
		{5, 5, "ArrowLeft", ctrl}, {5, 5, "ArrowRight", ctrl},
		{3, 3, "ArrowLeft", shift}, {3, 3, "ArrowRight", shift},
	}
	// Chrome 143's selections after each step, as start,end and "<" if
	// backward.
	want := map[string][]string{
		"r":  {"2,2", "5,5", "3,3", "8,8", "7,7", "4,4", "3,4", "2,3<"},
		"ra": {"5,5", "2,2", "5,5", "10,10", "9,9", "0,0", "3,4", "2,3<"},
		"l":  {"5,5", "2,2", "0,0", "13,13", "0,0", "9,9", "2,3<", "3,4"},
		"au": {"5,5", "2,2", "5,5", "10,10", "9,9", "0,0", "3,4", "2,3<"},
		"ta": {"2,2", "5,5", "3,3", "8,8", "7,7", "4,4", "3,4", "2,3<"},
	}
	p := openLive(t, page)
	for id, w := range want {
		f := p.ElementByID(id)
		v := f.Value()
		for i, s := range steps {
			f.Focus()
			f.SetSelection(unitByte(v, s.a), unitByte(v, s.b), false)
			p.KeyDown(s.key, "", s.m)
			p.KeyUp(s.key, "", s.m)
			a, b, back := f.Selection()
			got := fmt.Sprintf("%d,%d", byteUnit(v, a), byteUnit(v, b))
			if back {
				got += "<"
			}
			if got != w[i] {
				t.Errorf("%s %d,%d %+v %s: %s, want %s", id, s.a, s.b, s.m, s.key, got, w[i])
			}
		}
	}
}

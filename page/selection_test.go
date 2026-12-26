package page

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

const fieldStyle = `<!doctype html><style>body{margin:8px;font:16px sans-serif} input,textarea{font:16px sans-serif} input{width:200px} textarea{width:130px;height:60px}</style><body>`

// sel is text field n's selection as "start,end", "<" after it if
// backward, then its value.
func sel(n Node) string {
	a, b, back := n.Selection()
	dir := ""
	if back {
		dir = "<"
	}
	return fmt.Sprintf("%d,%d%s %q", a, b, dir, n.Value())
}

func TestTextEditing(t *testing.T) {
	p := openLive(t, fieldStyle+`<input id=f value="hello world"><textarea id=t>first line
second</textarea><input id=g value="next">`)
	f, ta := p.ElementByID("f"), p.ElementByID("t")
	x, y, _, h, _ := f.Bounds()
	steps := []struct {
		do   func()
		n    Node
		want string
	}{
		// "hel|lo": the caret goes to the stop nearest the press.
		{func() { p.Click(x+4+22, y+h/2, Mods{}) }, f, `3,3 "hello world"`},
		{func() { p.Type("XY") }, f, `5,5 "helXYlo world"`},
		{func() { p.KeyDown("ArrowLeft", "", Mods{Shift: true}); p.KeyDown("ArrowLeft", "", Mods{Shift: true}) }, f, `3,5< "helXYlo world"`},
		{func() { p.Type("Z") }, f, `4,4 "helZlo world"`},
		{func() { p.KeyDown("Backspace", "", Mods{}) }, f, `3,3 "hello world"`},
		{func() { p.KeyDown("Delete", "", Mods{}) }, f, `3,3 "helo world"`},
		{func() { p.KeyDown("ArrowRight", "", Mods{Ctrl: true}) }, f, `4,4 "helo world"`},
		{func() { p.KeyDown("ArrowRight", "", Mods{Ctrl: true}) }, f, `10,10 "helo world"`},
		{func() { p.KeyDown("ArrowLeft", "", Mods{Ctrl: true, Shift: true}) }, f, `5,10< "helo world"`},
		{func() { p.KeyDown("ArrowLeft", "", Mods{}) }, f, `5,5 "helo world"`},
		{func() { p.KeyDown("Home", "", Mods{Shift: true}) }, f, `0,5< "helo world"`},
		{func() { p.KeyDown("End", "", Mods{}) }, f, `10,10 "helo world"`},
		{func() { p.KeyDown("a", "KeyA", Mods{Ctrl: true}) }, f, `0,10 "helo world"`},
		{func() { p.KeyDown("ArrowRight", "", Mods{}) }, f, `10,10 "helo world"`},
		// Tab selects all of an input, not of a text area.
		{func() { p.KeyDown("Tab", "Tab", Mods{}) }, ta, `0,0 "first line\nsecond"`},
		{func() { p.KeyDown("End", "", Mods{}) }, ta, `10,10 "first line\nsecond"`},
		{func() { p.KeyDown("ArrowDown", "", Mods{}) }, ta, `17,17 "first line\nsecond"`},
		{func() { p.KeyDown("ArrowUp", "", Mods{}) }, ta, `10,10 "first line\nsecond"`},
		// "first li|ne" is nearer "secon|d" than "second|".
		{func() {
			p.KeyDown("ArrowLeft", "", Mods{})
			p.KeyDown("ArrowLeft", "", Mods{})
			p.KeyDown("ArrowDown", "", Mods{})
		}, ta, `15,15 "first line\nsecond"`},
		{func() { p.KeyDown("End", "", Mods{}); p.KeyDown("Enter", "Enter", Mods{}) }, ta, `18,18 "first line\nsecond\n"`},
		{func() { p.KeyDown("ArrowUp", "", Mods{Ctrl: true}); p.KeyDown("Home", "", Mods{Ctrl: true}) }, ta, `0,0 "first line\nsecond\n"`},
		{func() { p.KeyDown("ArrowUp", "", Mods{}) }, ta, `0,0 "first line\nsecond\n"`},
		{func() { p.KeyDown("Tab", "Tab", Mods{}) }, p.ElementByID("g"), `0,4 "next"`},
	}
	for i, s := range steps {
		s.do()
		if got := sel(s.n); got != s.want {
			t.Fatalf("step %d: %s, want %s", i, got, s.want)
		}
	}

	// Dragging selects from the press to the mouse.
	p.MouseDown(x+4+3, y+h/2, 0, 1, Mods{})
	p.MouseMove(x+4+30, y+h/2, Mods{})
	p.MouseUp(x+4+30, y+h/2, 0, Mods{})
	if got := sel(f); got != `0,4 "helo world"` {
		t.Fatalf("dragged: %s", got)
	}
	// The selection stays while the field is not focused.
	p.Body().Focus()
	ta.Focus()
	if got := sel(f); got != `0,4 "helo world"` {
		t.Fatalf("kept: %s", got)
	}
}

// TestTextSelectionPaint compares a focused text field's caret and
// selection with Chrome's. Each differs from it only where a glyph
// crosses the edge of the selection, which Chrome clips anti-aliased.
func TestTextSelectionPaint(t *testing.T) {
	for _, c := range []struct {
		name, body string
		a, b, diff int
		// value, if not empty, is set as a script sets the field's value,
		// and the name is that of the golden of the same text in markup.
		value string
	}{
		{"caret", `<input id=f value="hello world">`, 3, 3, 0, ""},
		{"sel", `<input id=f value="hello world">`, 2, 7, 3, ""},
		{"sel", `<input id=f value="dv">`, 2, 7, 3, "hello world"},
		{"pw", `<input id=f type=password value="secret">`, 1, 4, 0, ""},
		{"ph", `<input id=f placeholder="type here">`, 0, 0, 0, ""},
		{"long", `<input id=f value="the quick brown fox jumps over the lazy dog">`, 43, 43, 0, ""},
		{"ta", "<textarea id=f>first line\nsecond line</textarea>", 3, 14, 3, ""},
		{"ta", "<textarea id=f>x</textarea>", 3, 14, 3, "first line\nsecond line"},
		{"taend", "<textarea id=f>first line\nsecond line</textarea>", 17, 17, 0, ""},
		{"tanl", "<textarea id=f>ab\n\ncd\n</textarea>", 0, 9, 0, ""},
		{"taeol", "<textarea id=f>ab\n</textarea>", 3, 3, 0, ""},
		// Preserved spaces ending a line hang past it, and the caret after
		// them stays in the line's box.
		{"tasp", "<textarea id=f>ab  </textarea>", 4, 4, 0, ""},
		{"taspnl", "<textarea id=f spellcheck=false>ab  \ncd</textarea>", 4, 4, 0, ""},
		{"taspsel", "<textarea id=f>ab  </textarea>", 1, 4, 1, ""},
		{"taspclamp", "<textarea id=f>ab" + strings.Repeat(" ", 40) + "</textarea>", 42, 42, 0, ""},
		{"taspwrapin", "<textarea id=f spellcheck=false>abc" + strings.Repeat(" ", 30) + "de</textarea>", 20, 20, 0, ""},
		{"taspwrap", "<textarea id=f spellcheck=false>abc" + strings.Repeat(" ", 30) + "de</textarea>", 33, 33, 0, ""},
		{"insp", `<input id=f value="ab  ">`, 4, 4, 0, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := Open([]byte(fieldStyle+c.body), Options{Width: 240, Height: 120, MinHeight: 120})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			f := p.ElementByID("f")
			if c.value != "" {
				f.SetValue(c.value)
			}
			f.Focus()
			f.SetSelection(c.a, c.b, false)
			if err := p.Render(); err != nil {
				t.Fatal(err)
			}
			r, err := os.Open("testdata/select/" + c.name + ".png")
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			want, err := png.Decode(r)
			if err != nil {
				t.Fatal(err)
			}
			if n := pixelsUnlike(p.Image(), want); n != c.diff {
				t.Errorf("%d pixels unlike Chrome's, want %d", n, c.diff)
			}
		})
	}
}

func pixelsUnlike(got *image.RGBA, want image.Image) int {
	n := 0
	b := want.Bounds()
	for y := range b.Dy() {
		for x := range b.Dx() {
			r, g, bl, _ := want.At(b.Min.X+x, b.Min.Y+y).RGBA()
			o := y*got.Stride + 4*x
			if uint32(got.Pix[o]) != r>>8 || uint32(got.Pix[o+1]) != g>>8 || uint32(got.Pix[o+2]) != bl>>8 {
				n++
			}
		}
	}
	return n
}

// TestInputScroll checks that an input scrolls its line to show the caret
// the user moves, not one a script puts out of view.
func TestInputScroll(t *testing.T) {
	p := openLive(t, fieldStyle+`<input id=f value="the quick brown fox jumps over the lazy dog">`)
	f := p.ElementByID("f")
	f.Focus()
	caret := func() float32 {
		s, _ := stopOf(p.stops(f), len(f.Value()))
		return s.X
	}
	f.SetSelection(43, 43, false)
	if x := caret(); x < 204 {
		t.Fatalf("a script's caret scrolled into view, at %v", x)
	}
	p.KeyDown("End", "End", Mods{})
	if x := caret(); x < 196 || x > 204 {
		t.Fatalf("the caret is at %v, not at the line's right edge", x)
	}
	p.KeyDown("Home", "Home", Mods{})
	if x := caret(); x < 204 {
		t.Fatalf("the end is at %v after Home", x)
	}
	if s, _ := stopOf(p.stops(f), 0); s.X != 3.5 {
		t.Fatalf("the start is at %v after Home", s.X)
	}
}

// TestFocusedFieldLive checks that a live page draws a focused text field
// as a page rendered once does.
func TestFocusedFieldLive(t *testing.T) {
	for _, h := range []string{
		fieldStyle + `<input autofocus value="hello world">`,
		fieldStyle + `<p>x</p><textarea autofocus>first line
second</textarea>`,
		fieldStyle + `<textarea autofocus></textarea>`,
		fieldStyle + `<input autofocus placeholder="type">`,
		`<input autofocus value="abc" style="margin-left:3.5px">`,
		`<textarea autofocus style="margin-left:3.3px;text-align:center">  ab
c</textarea>`,
	} {
		same(t, openLive(t, h), h)
	}
}

// FuzzTextEditing presses keys and the mouse in a text input and a text
// area at random, and checks that their selections stay inside their
// values, at character boundaries.
func FuzzTextEditing(f *testing.F) {
	f.Add([]byte("\x00a\x01\x02\x03\x04\x05\x06b\x07"), "héllo wörld😀", "a\nb c\n\nd")
	keys := []string{"ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown", "Home", "End", "Backspace", "Delete", "Enter", "Tab", "a", "é", "😀", " "}
	f.Fuzz(func(t *testing.T, ops []byte, value, text string) {
		if len(ops) > 64 || len(value) > 64 || len(text) > 64 {
			return
		}
		p, err := Open([]byte(fieldStyle+`<input id=f><textarea id=t></textarea>`), Options{Width: 240, Height: 120})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		fields := []Node{p.ElementByID("f"), p.ElementByID("t")}
		fields[0].SetValue(value)
		fields[1].SetValue(text)
		for i := 0; i+1 < len(ops); i += 2 {
			op, arg := ops[i], ops[i+1]
			m := Mods{Shift: arg&0x80 != 0, Ctrl: arg&0x40 != 0}
			x, y := float64(arg%50)*4, float64(arg/50)*20
			switch op % 6 {
			case 0:
				p.KeyDown(keys[int(arg)%len(keys)], "", m)
			case 1:
				p.Click(x, y, m)
			case 2:
				p.MouseDown(x, y, 0, 1, m)
				p.MouseMove(y*4, x/4, m)
				p.MouseUp(y*4, x/4, 0, m)
			case 3:
				fields[arg&1].Focus()
			case 4:
				fields[arg&1].SetSelection(int(arg>>1)%40, int(op)%40, arg&0x80 != 0)
			case 5:
				if err := p.Render(); err != nil {
					t.Fatal(err)
				}
			}
			for _, n := range fields {
				a, b, _ := n.Selection()
				v := n.Value()
				if a < 0 || a > b || b > len(v) || utf8.ValidString(v) && (!utf8.ValidString(v[:a]) || !utf8.ValidString(v[:b])) {
					t.Fatalf("selection %d,%d of %q", a, b, v)
				}
			}
		}
	})
}

package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"strings"
	"testing"
)

// TestControlStatesChrome hovers and presses text fields, a text area, a
// select, buttons, checkboxes and radio buttons, in the light and dark
// schemes and with accent colors of the author's, a dark one and a light
// one, and checks each control against Chrome 143's screenshots: Chrome's
// theme paints a control the mouse is over, or presses, in colors of its
// own, and moves an author's accent color lighter or darker for it, the
// other way for one it draws its marks dark on. A select pressed shows its
// popup, which is not checked.
func TestControlStatesChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/states/states.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 800, Height: 200}, map[string]string{"/": string(html)})
	ctx := context.Background()
	m := p.Mouse()
	// Skia antialiases a button's rounded corners a level or two apart.
	buttons := map[string]uint8{"b": 2, "sb": 2, "db": 2}
	for _, id := range []string{"i", "t", "e", "b", "sb", "cb", "cbc", "ra", "di", "de", "db", "dcb", "dcbc", "dra", "acbc", "lcbc"} {
		if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		b, _, err := p.Locator("#" + id).BoundingBox(ctx)
		if err != nil {
			t.Fatal(err)
		}
		x, y := int(math.Round(b.X)), int(math.Round(b.Y))
		r := image.Rect(x-6, y-6, x+int(math.Round(b.Width))+6, y+int(math.Round(b.Height))+6)
		if err := m.Move(ctx, 790, 190); err != nil {
			t.Fatal(err)
		}
		if err := m.Move(ctx, b.X+b.Width/2, b.Y+b.Height/2); err != nil {
			t.Fatal(err)
		}
		regionIs(t, p, r, "testdata/states/"+id+"-hover.png", buttons[id])
		if id == "e" || id == "de" {
			continue
		}
		if err := m.Down(ctx); err != nil {
			t.Fatal(err)
		}
		regionIs(t, p, r, "testdata/states/"+id+"-press.png", buttons[id])
		if err := m.Up(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// regionIs checks rectangle r of p's screenshot against PNG file want,
// each channel of each pixel within levels of it.
func regionIs(t *testing.T, p *Page, r image.Rectangle, want string, levels uint8) {
	t.Helper()
	shotRegionIs(t, p, ScreenshotOptions{}, r, want, levels)
}

// shotRegionIs is regionIs for a screenshot taken with opts.
func shotRegionIs(t *testing.T, p *Page, opts ScreenshotOptions, r image.Rectangle, want string, levels uint8) {
	t.Helper()
	w, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.Screenshot(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	gi, err := png.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	wi, err := png.Decode(bytes.NewReader(w))
	if err != nil {
		t.Fatal(err)
	}
	g, wr := rgba(gi), rgba(wi)
	if r.Size() != wr.Rect.Size() {
		t.Fatalf("%s: region %v, want %v", want, r.Size(), wr.Rect.Size())
	}
	near := func(a, b uint8) bool { return a-b <= levels || b-a <= levels }
	n, first := 0, ""
	for y := range r.Dy() {
		for x := range r.Dx() {
			a, b := g.RGBAAt(r.Min.X+x, r.Min.Y+y), wr.RGBAAt(wr.Rect.Min.X+x, wr.Rect.Min.Y+y)
			if near(a.R, b.R) && near(a.G, b.G) && near(a.B, b.B) && a.A == b.A {
				continue
			}
			if n++; first == "" {
				first = fmt.Sprintf("first at %d,%d %v, want %v", x, y, a, b)
			}
		}
	}
	if n > 0 {
		t.Errorf("%s: %d pixels differ, %s", want, n, first)
	}
}

// TestSpinButtonStatesChrome hovers number inputs, light, dark, holding
// more than they show, with a larger font, read-only and taller, then
// their spin buttons' halves, presses them and leaves them focused, and
// checks each against Chrome 143's screenshots: the spin button shows
// while the input is hovered or focused and can be changed, at the end of
// its content box, as tall as its line, the half pressed darker, and the
// text stops short of it.
func TestSpinButtonStatesChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/states/spin.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 800, Height: 300}, map[string]string{"/": string(html)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	m := p.Mouse()
	// The dark focus ring's corner is antialiased a level or two apart.
	levels := map[string]uint8{"nd": 2}
	for _, id := range []string{"n", "nd", "nw", "nb", "nr", "np"} {
		b, _, err := p.Locator("#" + id).BoundingBox(ctx)
		if err != nil {
			t.Fatal(err)
		}
		x, y := int(math.Round(b.X)), int(math.Round(b.Y))
		r := image.Rect(x-6, y-6, x+int(math.Round(b.Width))+6, y+int(math.Round(b.Height))+6)
		sx, up, dn := b.X+b.Width-2-2-7, b.Y+b.Height/2-3, b.Y+b.Height/2+3
		shot := func(state string) { regionIs(t, p, r, "testdata/states/spin-"+id+"-"+state+".png", levels[id]) }
		must(t, m.Move(ctx, 790, 290))
		must(t, m.Move(ctx, b.X+10, b.Y+b.Height/2))
		shot("hover")
		must(t, m.Move(ctx, sx, up))
		shot("hoverup")
		must(t, m.Down(ctx))
		shot("pressup")
		must(t, m.Up(ctx))
		must(t, m.Move(ctx, sx, dn))
		shot("hoverdown")
		must(t, m.Down(ctx))
		shot("pressdown")
		must(t, m.Up(ctx))
		must(t, m.Move(ctx, 790, 290))
		shot("focus")
	}
}

// TestRangeStatesChrome moves the mouse over range inputs, light, with an
// accent color of the author's and dark, then onto their thumbs, presses
// and drags them off, and presses their tracks, and checks each against
// Chrome 143's screenshots: the track looks hovered or pressed with the
// mouse anywhere over the input, the thumb only with the mouse over it or
// dragging it, pressed only if the press was on it.
func TestRangeStatesChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/states/range.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 200}, map[string]string{"/": string(html)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	m := p.Mouse()
	for _, id := range []string{"r", "ra", "rd"} {
		b, _, err := p.Locator("#" + id).BoundingBox(ctx)
		if err != nil {
			t.Fatal(err)
		}
		x, y := int(math.Round(b.X)), int(math.Round(b.Y))
		r := image.Rect(x-6, y-6, x+int(math.Round(b.Width))+6, y+int(math.Round(b.Height))+6)
		cy, tx := b.Y+b.Height/2, b.X+8+0.5*(b.Width-16)
		// Skia rounds the blend of the track's translucent edge a level
		// or two apart.
		shot := func(state string) { regionIs(t, p, r, "testdata/states/range-"+id+"-"+state+".png", 2) }
		must(t, m.Move(ctx, 390, 190))
		must(t, m.Move(ctx, b.X+10, cy))
		shot("track")
		must(t, m.Move(ctx, tx, cy))
		shot("thumb")
		must(t, m.Down(ctx))
		shot("pressthumb")
		must(t, m.Move(ctx, tx+3, cy))
		shot("dragthumb")
		must(t, m.Move(ctx, tx+3, cy+40))
		shot("dragoff")
		must(t, m.Up(ctx))
		shot("releasedoff")
		must(t, m.Move(ctx, b.X+20, cy))
		must(t, m.Down(ctx))
		shot("presstrack")
		must(t, m.Move(ctx, b.X+20, cy+40))
		shot("presstrackoff")
		must(t, m.Up(ctx))
		must(t, m.Move(ctx, 390, 190))
		shot("away")
		if _, err := p.Evaluate(ctx, "id => { document.getElementById(id).value = 50 }", id); err != nil {
			t.Fatal(err)
		}
	}
}

// TestFileStatesChrome moves the mouse over file inputs, light, dark and
// disabled, onto their buttons and their labels, presses each and moves
// off, and checks each against Chrome 143's screenshots: the button looks
// hovered with the mouse over it and pressed while a press that began on
// it lasts, but not for a press on the label.
func TestFileStatesChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/states/file.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 200}, map[string]string{"/": string(html)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	m := p.Mouse()
	for _, id := range []string{"f", "fd", "fx"} {
		b, _, err := p.Locator("#" + id).BoundingBox(ctx)
		if err != nil {
			t.Fatal(err)
		}
		x, y := int(math.Round(b.X)), int(math.Round(b.Y))
		r := image.Rect(x-6, y-6, x+int(math.Round(b.Width))+6, y+int(math.Round(b.Height))+6)
		cy := b.Y + b.Height/2
		// Skia antialiases a button's rounded corners a level or two apart.
		shot := func(state string) { regionIs(t, p, r, "testdata/states/file-"+id+"-"+state+".png", 2) }
		must(t, m.Move(ctx, 390, 190))
		must(t, m.Move(ctx, b.X+20, cy))
		shot("button")
		must(t, m.Move(ctx, b.X+150, cy))
		shot("text")
		must(t, m.Move(ctx, b.X+20, cy))
		must(t, m.Down(ctx))
		shot("pressbutton")
		must(t, m.Move(ctx, b.X+150, cy))
		shot("pressoff")
		must(t, m.Up(ctx))
		must(t, m.Move(ctx, b.X+150, cy))
		must(t, m.Down(ctx))
		shot("presstext")
		must(t, m.Up(ctx))
		must(t, m.Move(ctx, 390, 190))
		shot("away")
	}
}

// TestSearchCancelChrome hovers search fields, presses their cancel
// buttons, drags off and back and releases, and checks each against Chrome
// 143's screenshots and events: the button shows with a value while the
// field is hovered or focused, pressed while held, drags no selection, and
// its click empties the field, firing input, then search; a disabled or
// read-only field has none.
func TestSearchCancelChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/states/search.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 400}, map[string]string{"/": string(html)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	cleared := func(id string) string {
		return id + `:mousedown:"hello"|` + id + `:focus:"hello"|` + id + `:mouseup:"hello"|` + id + `:click:"hello"|` +
			id + `:input:"":undefined:true:Event|` + id + `:search:""`
	}
	pressed := func(id, v string) string {
		return id + `:mousedown:` + v + `|` + id + `:focus:` + v + `|` + id + `:mouseup:` + v + `|` + id + `:click:` + v
	}
	const fox = `"The quick brown fox jumps over the lazy dog"`
	for _, c := range []struct {
		id, log string
		size    float64
	}{
		{"s", cleared("s"), 9},
		{"sd", cleared("sd"), 9},
		{"se", pressed("se", `""`), 9},
		{"sx", "", 9},
		{"sr", pressed("sr", `"hello"`), 9},
		{"sb", cleared("sb"), 14},
		{"ss", cleared("ss"), 6},
		{"sl", strings.ReplaceAll(cleared("sl"), `"hello"`, fox), 9},
	} {
		b, _, err := p.Locator("#" + c.id).BoundingBox(ctx)
		if err != nil {
			t.Fatal(err)
		}
		x, y := int(math.Round(b.X)), int(math.Round(b.Y))
		r := image.Rect(x-6, y-6, x+int(math.Round(b.Width))+6, y+int(math.Round(b.Height))+6)
		// The dark focus ring's corner is antialiased a level or two apart.
		levels := uint8(0)
		if c.id == "sd" {
			levels = 2
		}
		shot := func(state string) { regionIs(t, p, r, "testdata/states/search-"+c.id+"-"+state+".png", levels) }
		cx, cy := b.X+b.Width-7-c.size/2, b.Y+b.Height/2
		m := p.Mouse()
		if _, err := p.Evaluate(ctx, "() => { log.length = 0 }", nil); err != nil {
			t.Fatal(err)
		}
		must(t, m.Move(ctx, 390, 390))
		must(t, m.Move(ctx, b.X+20, cy))
		shot("hover")
		must(t, m.Move(ctx, cx, cy))
		must(t, m.Down(ctx))
		shot("press")
		must(t, m.Move(ctx, cx, cy+30))
		shot("pressoff")
		must(t, m.Move(ctx, cx, cy))
		must(t, m.Up(ctx))
		must(t, m.Move(ctx, 390, 390))
		shot("focus")
		raw, err := p.Evaluate(ctx, "() => log.join('|')", nil)
		if err != nil {
			t.Fatal(err)
		}
		var got string
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got != c.log {
			t.Errorf("%s: events\n got %v\nwant %s", c.id, got, c.log)
		}
		v := "hello"
		switch c.id {
		case "se":
			v = ""
		case "sl":
			v = "The quick brown fox jumps over the lazy dog"
		}
		if _, err := p.Evaluate(ctx, "([id, v]) => { const e = document.getElementById(id); e.value = v; e.blur() }", []any{c.id, v}); err != nil {
			t.Fatal(err)
		}
	}
}

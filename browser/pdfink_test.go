package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"testing"
	"time"
)

// settledShot is the screen once two shots a little apart are the same.
func settledShot(t *testing.T, ctx context.Context, p *Page) []byte {
	t.Helper()
	var b []byte
	for range 40 {
		n, err := p.Screenshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(n, b) {
			break
		}
		b = n
		time.Sleep(50 * time.Millisecond)
	}
	return b
}

// TestPDFInkChrome draws in the viewer's annotation mode as
// pdf-notes/v2/B/ink.mjs and ink2.mjs did in Chrome 143: the Draw button
// pressed, the brushes' bar and its size and color dropdowns as Chrome
// shows them, a stroke drawn, undone and redone, a highlighter's over the
// page at 40%, the eraser taking a stroke whole// the strokes kept when the mode is left, offered by the download.
func TestPDFInkChrome(t *testing.T) {
	srv := pdfServer(t)
	defer srv.Close()
	ctx := context.Background()
	p := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	if _, err := p.Goto(ctx, srv.URL+"/hello.pdf", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	viewer := p.Locator("embed").ContentFrame()
	eval := func(expr string) string {
		t.Helper()
		v, err := viewer.Evaluate(ctx, expr, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(v)
	}
	m := p.Mouse()
	click := func(x, y float64) {
		t.Helper()
		if err := m.Click(ctx, x, y); err != nil {
			t.Fatal(err)
		}
	}
	// Each button: its id, aria-pressed and whether it is disabled.
	buttons := `['annotate', 'undo', 'redo'].map(id => { const b = document.getElementById(id); return id + ':' + b.getAttribute('aria-pressed') + ':' + b.disabled; }).join(' ')`
	click(509, 28)
	if got, want := eval(buttons), `"annotate:true:false undo:null:true redo:null:true"`; got != want {
		t.Errorf("Draw clicked: %s, want %s", got, want)
	}
	pdfShotLike(t, settledShot(t, ctx, p), "testdata/pdf/chrome-ink-mode.png")
	click(601, 570)
	pdfShotLike(t, settledShot(t, ctx, p), "testdata/pdf/chrome-ink-size.png")
	click(641, 570)
	pdfShotLike(t, settledShot(t, ctx, p), "testdata/pdf/chrome-ink-color.png")
	click(641, 570)

	// The page is 266×133 at [417.5,59]: user point x, y is at
	// 417.5+x×1.33, 59+(100-y)×1.33.
	at := func(x, y float64) (float64, float64) { return 417.5 + x*1.33, 59 + (100-y)*1.33 }
	stroke := func(pts ...[2]float64) {
		t.Helper()
		x, y := at(pts[0][0], pts[0][1])
		if err := m.Move(ctx, x, y); err != nil {
			t.Fatal(err)
		}
		if err := m.Down(ctx); err != nil {
			t.Fatal(err)
		}
		for _, q := range pts[1:] {
			x, y := at(q[0], q[1])
			if err := m.Move(ctx, x, y); err != nil {
				t.Fatal(err)
			}
		}
		if err := m.Up(ctx); err != nil {
			t.Fatal(err)
		}
	}
	px := func(x, y float64) [3]uint8 {
		t.Helper()
		img, err := png.Decode(bytes.NewReader(settledShot(t, ctx, p)))
		if err != nil {
			t.Fatal(err)
		}
		sx, sy := at(x, y)
		r, g, b, _ := img.At(int(sx), int(sy)).RGBA()
		return [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}
	}
	dark := func(c [3]uint8) bool { return c[0] < 80 && c[1] < 80 && c[2] < 80 }
	stroke([2]float64{120, 80}, [2]float64{140, 85}, [2]float64{160, 80}, [2]float64{180, 75})
	if c := px(140, 85); !dark(c) {
		t.Errorf("stroke: %v", c)
	}
	if got, want := eval(buttons), `"annotate:true:false undo:null:false redo:null:true"`; got != want {
		t.Errorf("stroke drawn: %s, want %s", got, want)
	}
	click(554, 28)
	if c := px(140, 85); c != [3]uint8{255, 255, 255} {
		t.Errorf("undone: %v", c)
	}
	if got, want := eval(buttons), `"annotate:true:false undo:null:true redo:null:false"`; got != want {
		t.Errorf("undone: %s, want %s", got, want)
	}
	click(586, 28)
	if c := px(140, 85); !dark(c) {
		t.Errorf("redone: %v", c)
	}

	// The highlighter, Light Red at 8, 40% over the page: rgb(250,209,205).
	click(500, 570)
	stroke([2]float64{120, 20}, [2]float64{180, 20})
	if c := px(150, 20); c[0] < 248 || c[1] < 206 || c[1] > 212 || c[2] < 202 || c[2] > 208 {
		t.Errorf("highlighter: %v, want 250,209,205", c)
	}
	// The eraser takes the pen's stroke whole.
	click(540, 570)
	stroke([2]float64{160, 90}, [2]float64{160, 70})
	if c := px(140, 85); c != [3]uint8{255, 255, 255} {
		t.Errorf("erased: %v", c)
	}
	if c := px(150, 20); c[1] > 212 {
		t.Errorf("highlighter erased too: %v", c)
	}
	click(554, 28)
	if c := px(140, 85); !dark(c) {
		t.Errorf("erase undone: %v", c)
	}

	// Leaving the mode keeps the strokes, and the download offers them.
	click(509, 28)
	if got, want := eval(buttons+` + ' ' + document.getElementById('save').getAttribute('aria-haspopup')`), `"annotate:false:false undo:null:false redo:null:false menu"`; got != want {
		t.Errorf("Draw left: %s, want %s", got, want)
	}
}

// TestPDFInkPanelChrome has the brushes in the side panel in a window
// 1280 pixels wide, as Chrome 143's viewer has them from 960
// (pdf-notes/v2/B/w-mode.png).
func TestPDFInkPanelChrome(t *testing.T) {
	srv := pdfServer(t)
	defer srv.Close()
	ctx := context.Background()
	p := newAutomatedOn(t, ContextOptions{Width: 1280, Height: 800}, srv)
	if _, err := p.Goto(ctx, srv.URL+"/multi.pdf", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	viewer := p.Locator("embed").ContentFrame()
	v, err := viewer.Evaluate(ctx, `(r => [r.x, r.y])(document.getElementById('annotate').getBoundingClientRect())`, nil)
	if err != nil {
		t.Fatal(err)
	}
	var a [2]float64
	if err := json.Unmarshal(v, &a); err != nil {
		t.Fatalf("annotate at %s: %v", v, err)
	}
	ax, ay := a[0], a[1]
	if err := p.Mouse().Click(ctx, ax+16, ay+16); err != nil {
		t.Fatal(err)
	}
	pdfShotLike(t, settledShot(t, ctx, p), "testdata/pdf/chrome-ink-panel.png")
}

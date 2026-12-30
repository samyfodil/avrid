package browser

import (
	"bytes"
	"context"
	"testing"
	"time"
)

// TestPDFFormsChrome fills in forms.pdf's fields in the viewer as
// pdf-notes/v2/B/forms2.mjs did in Chrome 143, comparing the screen with
// Chrome's at its steps, and checks the download button's menu once the
// form has changes (viewer-download-controls, forms2.out's MENU).
func TestPDFFormsChrome(t *testing.T) {
	srv := pdfServer(t)
	defer srv.Close()
	ctx := context.Background()
	p := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	if _, err := p.Goto(ctx, srv.URL+"/forms.pdf", GotoOptions{}); err != nil {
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
	m, k := p.Mouse(), p.Keyboard()
	// The page's user space to the screen, page 1 at [305.59,58.76]
	// 489.81×685.55 for its 400×560 points.
	click := func(x, y float64) {
		t.Helper()
		if err := m.Click(ctx, 305.5948+x*489.8103/400, 58.7569+(560-y)*685.5506/560); err != nil {
			t.Fatal(err)
		}
	}
	press := func(keys ...string) {
		t.Helper()
		for _, key := range keys {
			if err := k.Press(ctx, key); err != nil {
				t.Fatal(err)
			}
		}
	}
	typ := func(s string) {
		t.Helper()
		if err := k.Type(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	shot := func(want string) {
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
		pdfShotLike(t, b, want)
	}
	haspopup := `document.getElementById('save').getAttribute('aria-haspopup')`
	click(250, 520)
	typ("Hello World")
	shot("testdata/pdf/chrome-form-name-typed.png")
	if got := eval(haspopup); got != `"false"` {
		t.Errorf("typed: aria-haspopup %s", got)
	}
	click(300, 320)
	if got := eval(haspopup); got != `"menu"` {
		t.Errorf("blurred: aria-haspopup %s, want menu", got)
	}
	click(370, 490)
	press("End")
	typ(" grows")
	shot("testdata/pdf/chrome-form-auto-typed.png")
	click(250, 445)
	typ("line one is long enough to wrap around the box")
	press("Enter")
	typ("second")
	click(160, 400)
	typ("1234567")
	click(180, 370)
	typ("12345678")
	click(250, 340)
	typ("x")
	click(128, 308)
	shot("testdata/pdf/chrome-form-agree-click.png")
	click(188, 278)
	click(188, 278)
	click(190, 249)
	press("ArrowDown", "Enter")
	shot("testdata/pdf/chrome-form-combo-enter.png")
	click(325, 249)
	typ("Zed")
	// Chrome clicked at 195, within a pixel of the row's top; this is its middle.
	click(190, 193)
	shot("testdata/pdf/chrome-form-list-click.png")
	click(300, 320)
	if err := m.Click(ctx, 696, 28); err != nil {
		t.Fatal(err)
	}
	rect := `(r => [r.x, r.y, r.width, r.height].map(Math.round).join())`
	got := eval(`[document.getElementById('dlmenu').hidden, ` + rect + `(document.getElementById('save-edited').getBoundingClientRect()), document.activeElement.id,
		[...document.querySelectorAll('#dlmenu .dropdown-item')].map(b => b.textContent).join('|')].join(' ')`)
	// Chrome: the menu at 609,48 173.5×88, its items 36 tall; the width is
	// Roboto's text's, which Noto Sans makes a little wider.
	if want := `"false 6`; len(got) < len(want) || got[:len(want)] != want || !bytes.Contains([]byte(got), []byte(",56,")) ||
		!bytes.Contains([]byte(got), []byte(",36 save-edited With your changes|Without your changes")) {
		t.Errorf("download menu: %s", got)
	}
}

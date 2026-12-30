package browser

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// pdfServer serves testdata/pdf/hello.pdf, the PDF of issue #31, as
// application/pdf, as itself with no type, and pages that show it in an
// iframe, an embed and an object.
func pdfServer(t *testing.T) *httptest.Server {
	pdf, err := os.ReadFile("testdata/pdf/hello.pdf")
	if err != nil {
		t.Fatal(err)
	}
	multi, err := os.ReadFile("../pdf/testdata/multi.pdf")
	if err != nil {
		t.Fatal(err)
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/multi.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			w.Write(multi)
		case "/frame-multi.html":
			w.Write([]byte(`<!doctype html><body><iframe id=f src="multi.pdf" width="500" height="250"></iframe>`))
		case "/objects.html":
			w.Write([]byte(`<!doctype html><body style="margin:0"><object id=o data="multi.pdf" width="600" height="400"></object>` +
				`<embed id=e src="multi.pdf" width="400" height="300"><iframe id=f src="multi.pdf" width="300" height="200"></iframe>` + "\n" +
				`<object id=o2 data="multi.pdf" type="application/pdf"></object><embed id=e2 src="multi.pdf" type="application/pdf"></body>`))
		case "/outline.pdf":
			b, err := os.ReadFile("../pdf/testdata/outline.pdf")
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/pdf")
			w.Write(b)
		case "/forms.pdf":
			b, err := os.ReadFile("../pdf/testdata/forms.pdf")
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/pdf")
			w.Write(b)
		case "/pw.pdf":
			b, err := os.ReadFile("testdata/pdf/pw.pdf")
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/pdf")
			w.Write(b)
		case "/hello.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			w.Write(pdf)
		case "/untyped":
			w.Header()["Content-Type"] = nil
			w.Write(pdf)
		case "/frame.html":
			w.Write([]byte(`<!doctype html><body><iframe id=f src="hello.pdf" width="500" height="250"></iframe>`))
		case "/embed.html":
			w.Write([]byte(`<!doctype html><body><embed id=e src="hello.pdf" type="application/pdf" width="500" height="250">` +
				`<object id=o data="hello.pdf" type="application/pdf" width="500" height="250"></object>`))
		default:
			http.NotFound(w, r)
		}
	}))
}

// pdfGUID is the random name Chrome gives a PDF document's embed.
var pdfGUID = regexp.MustCompile(`[0-9A-F]{32}`)

// TestPDFDocumentChrome goes to a PDF, with its type and without, and has
// one in an iframe, and compares what scripts see of the document Chrome
// shows it in with what Chrome 143 gives (pdf-notes/tools/cdp.mjs).
func TestPDFDocumentChrome(t *testing.T) {
	srv := pdfServer(t)
	defer srv.Close()
	p := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	ctx := context.Background()
	const html = `"<html><head></head><body style=\"height: 100%; width: 100%; overflow: hidden; margin:0px; background-color: rgb(38, 38, 38);\">` +
		`<embed name=\"GUID\" style=\"position:absolute; left: 0; top: 0;\" width=\"100%\" height=\"100%\" src=\"about:blank\" type=\"application/pdf\" internalid=\"GUID\"></body></html>"`
	for _, path := range []string{"/hello.pdf", "/untyped"} {
		if _, err := p.Goto(ctx, srv.URL+path, GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		for _, c := range [][2]string{
			{"document.contentType", `"application/pdf"`},
			{"document.title", `""`},
			{"document.body.innerText", `""`},
			{"document.documentElement.outerHTML", html},
			{"[document.characterSet, document.compatMode, document.doctype.name, document.embeds.length, window.length].join()", `"windows-1252,CSS1Compat,html,1,1"`},
		} {
			got := pdfGUID.ReplaceAllString(eval(t, p, c[0]), "GUID")
			if got != c[1] {
				t.Errorf("%s: %s = %s, want %s", path, c[0], got, c[1])
			}
		}
	}
	if _, err := p.Goto(ctx, srv.URL+"/frame.html", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{
		{"f.contentDocument.contentType", `"application/pdf"`},
		{"f.contentDocument.documentElement.outerHTML", html},
		{"[f.contentWindow.length, f.contentWindow.location.href === f.src, f.contentDocument.readyState, f.contentDocument.embeds.length, " +
			"f.contentDocument.plugins.length, f.contentDocument.body.innerText, f.contentDocument.characterSet, f.contentDocument.compatMode, " +
			"f.contentDocument.body.firstChild.constructor.name, typeof f.contentDocument.body.firstChild.postMessage, f.contentWindow[0] === undefined, " +
			"(() => { try { return f.contentWindow[0].document } catch (e) { return e.name } })()].join()",
			`"1,true,complete,1,1,,windows-1252,CSS1Compat,HTMLEmbedElement,function,false,SecurityError"`},
	} {
		got := pdfGUID.ReplaceAllString(eval(t, p, c[0]), "GUID")
		if got != c[1] {
			t.Errorf("%s = %s, want %s", c[0], got, c[1])
		}
	}
	// An embed's and an object's PDF show on the viewer's dark page, where
	// Chrome 143's is rgb(40, 40, 40), as is the iframe's around its page.
	for _, path := range []string{"/embed.html", "/frame.html"} {
		if _, err := p.Goto(ctx, srv.URL+path, GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		shot, err := p.Screenshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(shot))
		if err != nil {
			t.Fatal(err)
		}
		pts := []image.Point{{12, 12}, {500, 240}, {20, 250}}
		if path == "/embed.html" {
			pts = append(pts, image.Pt(12, 266), image.Pt(400, 400))
		}
		for _, pt := range pts {
			if r, g, b, _ := img.At(pt.X, pt.Y).RGBA(); r>>8 != 40 || g>>8 != 40 || b>>8 != 40 {
				t.Errorf("%s: pixel %v is %d,%d,%d, want 40,40,40", path, pt, r>>8, g>>8, b>>8)
			}
		}
	}
	// The viewer's download button, in its toolbar at Chrome 143's place,
	// saves the PDF under the name its URL gives it.
	if _, err := p.Goto(ctx, srv.URL+"/hello.pdf", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []*Download
	if err := p.OnDownload(func(d *Download) {
		mu.Lock()
		got = append(got, d)
		mu.Unlock()
	}); err != nil {
		t.Fatal(err)
	}
	if err := p.Mouse().Click(ctx, 696, 28); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n > 0 {
			break
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("%d downloads, want 1", len(got))
	}
	at, err := got[0].Path()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(at)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile("testdata/pdf/hello.pdf")
	if name := got[0].SuggestedFilename(); name != "hello.pdf" || !bytes.Equal(b, want) {
		t.Errorf("downloaded %q, %d bytes, want hello.pdf, %d bytes", name, len(b), len(want))
	}
}

// TestPDFHook has an embedder take the PDFs a tab shows: it is offered
// the one in a frame, once, and the viewer's frame stays empty, the
// document's dark page showing; without it, the viewer shows.
func TestPDFHook(t *testing.T) {
	pdf, err := os.ReadFile("testdata/pdf/hello.pdf")
	if err != nil {
		t.Fatal(err)
	}
	for _, take := range []bool{true, false} {
		var mu sync.Mutex
		var offered []string
		opt := Options{Fetch: func(r *Request) ([]byte, error) {
			if strings.HasSuffix(r.URL, ".pdf") {
				return pdf, nil
			}
			return []byte(`<!doctype html><body style="margin:0"><iframe src="hello.pdf" style="border:0; display:block" width="400" height="200"></iframe>` +
				`<script>onload = () => document.title = 'loaded'</script>`), nil
		}}
		opt.PDF = func(u string, body []byte) bool {
			mu.Lock()
			offered = append(offered, fmt.Sprintf("%s %d", u, len(body)))
			mu.Unlock()
			return take
		}
		b, err := NewHeadless(400, 200, opt)
		if err != nil {
			t.Fatal(err)
		}
		h := b.win.(*headless)
		done := make(chan error, 1)
		go func() { done <- b.Run("http://test/") }()
		// The viewer's page is dark but for what it shows: the frame
		// is all the document's background if the embedder took it.
		var lit int
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			h.mu.Lock()
			title := h.title
			h.mu.Unlock()
			f := h.shown()
			if title != "loaded" || f == nil || f.RGBAAt(5, 5) != (color.RGBA{38, 38, 38, 255}) && f.RGBAAt(5, 5) != (color.RGBA{40, 40, 40, 255}) {
				continue
			}
			lit = 0
			for y := range 200 {
				for x := range 400 {
					if c := f.RGBAAt(x, y); c.R > 100 {
						lit++
					}
				}
			}
			if take || lit > 0 {
				break
			}
		}
		b.Stop()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		b.Close()
		mu.Lock()
		if want := []string{"http://test/hello.pdf 579"}; !slices.Equal(offered, want) {
			t.Errorf("take %v: offered %q, want %q", take, offered, want)
		}
		mu.Unlock()
		if take != (lit == 0) {
			t.Errorf("take %v: %d light pixels in the frame", take, lit)
		}
	}
}

// TestPDFViewerChrome shows multi.pdf in a tab at 800×600, scrolls it with
// the wheel, selects and copies text by dragging over it, steps its zoom
// and pages with keys, and shows it in a 500×250 iframe and in tabs of
// 600×500 and 380×400, comparing the viewer with Chrome 143's
// (pdf-notes/tools/cdpv.mjs drove Chrome the same way): its toolbar's
// fields, the text copied, and screenshots.
func TestPDFViewerChrome(t *testing.T) {
	srv := pdfServer(t)
	defer srv.Close()
	p := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	ctx := context.Background()
	viewer := p.Locator("embed").ContentFrame()
	fields := func() string {
		t.Helper()
		v, err := viewer.Evaluate(ctx, `[pageSelector.value, pagelength.textContent, zoom.value, document.querySelectorAll('.thumb').length,
			document.querySelector('.thumb.active .pn').textContent, fit.title].join()`, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(v)
	}
	shot := func(want string) {
		t.Helper()
		b, err := p.Screenshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		pdfShotLike(t, b, "testdata/pdf/"+want)
	}
	if _, err := p.Goto(ctx, srv.URL+"/multi.pdf", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if got, want := fields(), `"1,5,47%,5,1,Fit to page"`; got != want {
		t.Errorf("fields %s, want %s", got, want)
	}
	shot("chrome-viewer-800.png")
	m, k := p.Mouse(), p.Keyboard()
	for _, step := range []func() error{
		func() error { return m.Move(ctx, 600, 300) },
		func() error { return m.Wheel(ctx, 0, 300) },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	shot("chrome-viewer-wheel.png")
	for _, step := range []func() error{
		func() error { return k.Press(ctx, "Home") },
		func() error { return m.Move(ctx, 400, 140) },
		func() error { return m.Down(ctx) },
		func() error { return m.Move(ctx, 460, 150) },
		func() error { return m.Move(ctx, 520, 175) },
		func() error { return m.Up(ctx) },
		func() error { return k.Press(ctx, "Control+c") },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	shot("chrome-viewer-select.png")
	const copied = "The quick brown fox jumps over the lazy dog 1.1\nquick brown fox jumps over the lazy dog while 1.2\n" +
		"brown fox jumps over the lazy dog while five 1.3\nfox jumps over the lazy dog while five"
	if items := p.c.clip.Read(); len(items) != 1 || string(items[0].Data) != copied {
		t.Errorf("copied %q, want %q", items, copied)
	}
	for _, c := range []struct{ key, want string }{
		{"Control+Equal", `"1,5,50%,5,1,Fit to page"`},
		{"Control+Minus", `"1,5,33%,5,1,Fit to page"`},
		{"Control+0", `"1,5,47%,5,1,Fit to page"`},
		{"PageDown", `"2,5,47%,5,2,Fit to page"`},
		{"Control+Backslash", `"2,5,47%,5,2,Fit to width"`},
		{"ArrowRight", `"3,5,47%,5,3,Fit to width"`},
		{"End", `"5,5,47%,5,5,Fit to width"`},
	} {
		if err := k.Press(ctx, c.key); err != nil {
			t.Fatal(err)
		}
		if got := fields(); got != c.want {
			t.Errorf("after %s: fields %s, want %s", c.key, got, c.want)
		}
	}
	if _, err := p.Goto(ctx, srv.URL+"/frame-multi.html", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	shot("chrome-viewer-frame.png")
	// Narrower, the toolbar drops the title and zoom field, then the
	// sidebar and fit button, then all but its end, as Chrome's does.
	for _, c := range []struct {
		w, h       int
		want, file string
	}{
		{600, 500, `"1,5,28%,5,1,Fit to page"`, "chrome-viewer-600.png"},
		{380, 400, `"1,5,36%,5,1,Fit to page"`, "chrome-viewer-380.png"},
	} {
		p := newAutomatedOn(t, ContextOptions{Width: c.w, Height: c.h}, srv)
		if _, err := p.Goto(ctx, srv.URL+"/multi.pdf", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		viewer := p.Locator("embed").ContentFrame()
		v, err := viewer.Evaluate(ctx, `[pageSelector.value, pagelength.textContent, zoom.value, document.querySelectorAll('.thumb').length,
			document.querySelector('.thumb.active .pn').textContent, fit.title].join()`, nil)
		if err != nil {
			t.Fatal(err)
		}
		if string(v) != c.want {
			t.Errorf("%dx%d: fields %s, want %s", c.w, c.h, v, c.want)
		}
		b, err := p.Screenshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		pdfShotLike(t, b, "testdata/pdf/"+c.file)
	}
}

// TestPDFObjectChrome shows a PDF in objects and embeds of several
// sizes, and an iframe, and compares what scripts see of them and how they
// look with Chrome 143 (pdf-notes/v2/oe.js, cdp.mjs): each shows the
// viewer, with the toolbar its size gives it; an object's document is the
// PDF document, an embed has none, and both have the plugin's postMessage.
func TestPDFObjectChrome(t *testing.T) {
	srv := pdfServer(t)
	defer srv.Close()
	p := newAutomatedOn(t, ContextOptions{Width: 1100, Height: 900}, srv)
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/objects.html", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	v, err := p.Evaluate(ctx, `[...document.querySelectorAll('object,embed,iframe')].map(e => {
		let cd;
		try { cd = e.contentDocument; cd = cd === null ? 'null' : cd.contentType + ' ' + cd.body.firstChild.localName + ' ' + cd.body.firstChild.getAttribute('type'); } catch (x) { cd = 'ERR ' + x.message; }
		const r = e.getBoundingClientRect();
		return e.id + ' ' + [r.x, r.y, r.width, r.height].join() + ' cd=' + cd + ' cw=' + (e.contentWindow === null ? 'null' : typeof e.contentWindow) +
			' sv=' + e.getSVGDocument() + ' pm=' + typeof e.postMessage;
	}).join('\n') + '\n' + window.length`, nil)
	if err != nil {
		t.Fatal(err)
	}
	const want = `"o 0,0,600,400 cd=application/pdf embed application/pdf cw=object sv=null pm=function\n` +
		`e 600,100,400,300 cd=ERR Cannot read properties of undefined (reading 'contentType') cw=undefined sv=null pm=function\n` +
		`f 0,404,304,204 cd=application/pdf embed application/pdf cw=object sv=null pm=undefined\n` +
		`o2 308,458,300,150 cd=application/pdf embed application/pdf cw=object sv=null pm=function\n` +
		`e2 608,458,300,150 cd=ERR Cannot read properties of undefined (reading 'contentType') cw=undefined sv=null pm=function\n5"`
	if string(v) != want {
		t.Errorf("got %s\nwant %s", v, want)
	}
	b, err := p.Screenshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pdfShotLike(t, b, "testdata/pdf/chrome-objects.png")
}

// TestPDFSidebarChrome opens a PDF with an outline and checks the sidebar
// as Chrome 143 has it (pdf-notes/v2/A/facts.md): its tabs, the outline's
// rows, all collapsed, a bookmark's zoom and point, the document's title,
// and the sidebar closing and opening with the main area's width.
func TestPDFSidebarChrome(t *testing.T) {
	srv := pdfServer(t)
	defer srv.Close()
	p := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/outline.pdf", GotoOptions{}); err != nil {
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
	// The rects of what sel selects, to 2 decimals, but for their widths
	// if at is set: the text's, which Roboto would give Chrome's.
	const rects = `[...document.querySelectorAll(%q)].map(e => { const r = e.getBoundingClientRect(); return [r.x, r.y, r.width, r.height].map(n => Math.round(n * 100) / 100).filter((n, k) => !%t || k !== 2).join(); }).join(' ')`
	rect := func(sel string) string { return eval(fmt.Sprintf(rects, sel, false)) }
	at := func(sel string) string { return eval(fmt.Sprintf(rects, sel, true)) }
	if got, want := eval(`[document.title, title.textContent, [...document.querySelectorAll('[role=tab]')].map(b => b.title + ':' + b.getAttribute('aria-selected')).join()].join('|')`),
		`"Outline Test Doc|Outline Test Doc|Thumbnails:true,Document outline:false"`; got != want {
		t.Errorf("titles %s, want %s", got, want)
	}
	if got, want := rect(".tab-wrap"), `"0,68,64,36 0,128,64,36"`; got != want {
		t.Errorf("tabs at %s, want %s", got, want)
	}
	m := p.Mouse()
	click := func(x, y float64) {
		t.Helper()
		if err := m.Click(ctx, x, y); err != nil {
			t.Fatal(err)
		}
	}
	click(34, 146)
	if got, want := rect("#outline > .bm-item"), `"64,76,216,30.02 64,106.02,216,30.02 64,136.03,216,30.02"`; got != want {
		t.Errorf("outline rows at %s, want Chrome's %s", got, want)
	}
	if got, want := at("#outline > .bm-item > .bm-title"), `"92,81,20.02 92,111.02,20.02 92,141.03,20.02"`; got != want {
		t.Errorf("outline titles at %s, want Chrome's %s", got, want)
	}
	// Chapter 1 opens, then 1.2 Details; 1.2.1 Deep item goes to its
	// page's point 72, 200 at 200%, Chrome's position 202, 5865.
	click(78, 91)
	click(98, 151)
	if got, want := at(".bm-kids:not([hidden]) .bm-title"), `"112,111.02,20.02 112,141.03,20.02 132,171.05,20.02 132,201.06,80.06"`; got != want {
		t.Errorf("open rows at %s, want Chrome's %s", got, want)
	}
	click(180, 181)
	if got, want := eval(`String(zoom.value) + ' ' + pageSelector.value`), `"200% 3"`; got != want {
		t.Errorf("after the bookmark %s, want %s", got, want)
	}
	// Closed, the main area is 799 wide past the sidebar's border; open,
	// it is 499 again.
	click(32, 28)
	time.Sleep(400 * time.Millisecond)
	if got, want := rect("#main"), `"1,56,799,544"`; got != want {
		t.Errorf("main at %s with the sidebar closed, want %s", got, want)
	}
	if got := eval(`localStorage.getItem('sidenavCollapsed') + sidenavToggle.getAttribute('aria-expanded')`); got != `"1false"` {
		t.Errorf("closed: stored and expanded %s", got)
	}
	click(32, 28)
	time.Sleep(400 * time.Millisecond)
	if got, want := rect("#main"), `"301,56,499,544"`; got != want {
		t.Errorf("main at %s with the sidebar open again, want %s", got, want)
	}
}

// TestPDFMoreMenuChrome checks the viewer's more actions menu against
// Chrome 143's (pdf-notes/v2/A/facts.md): its items, the two-page view's
// layout and fitting, the document properties, presenting a page at a
// time, and the main area drawn again at its new size once the sidebar
// closes.
func TestPDFMoreMenuChrome(t *testing.T) {
	srv := pdfServer(t)
	defer srv.Close()
	ctx := context.Background()
	open := func(file string) (*Page, func(string) string) {
		t.Helper()
		p := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
		if _, err := p.Goto(ctx, srv.URL+file, GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		viewer := p.Locator("embed").ContentFrame()
		return p, func(expr string) string {
			t.Helper()
			v, err := viewer.Evaluate(ctx, expr, nil)
			if err != nil {
				t.Fatal(err)
			}
			return string(v)
		}
	}
	p, eval := open("/multi.pdf")
	m, k := p.Mouse(), p.Keyboard()
	click := func(x, y float64) {
		t.Helper()
		if err := m.Click(ctx, x, y); err != nil {
			t.Fatal(err)
		}
	}
	shot := func(want string) {
		t.Helper()
		time.Sleep(300 * time.Millisecond)
		b, err := p.Screenshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		pdfShotLike(t, b, want)
	}
	click(768, 28)
	if got, want := eval(`[...document.querySelectorAll('#menu .dropdown-item, #menu hr')].map(e => e.tagName === 'HR' ? '-' : e.textContent + ':' + e.getAttribute('role') + ':' + e.getAttribute('aria-checked') + ':' + e.disabled).join('|') + ' ' + document.activeElement.id + ' ' + (menu.getBoundingClientRect().right === more.getBoundingClientRect().right) + ' ' + menu.getBoundingClientRect().top`),
		`"Two page view:checkbox:false:false|Annotations:checkbox:true:false|-|Present:menuitem:null:false|Document properties:menuitem:null:false two-page-view-button true 44"`; got != want {
		t.Errorf("menu %s, want %s", got, want)
	}
	if err := k.Press(ctx, "Escape"); err != nil {
		t.Fatal(err)
	}
	if got := eval(`menu.hidden`); got != "true" {
		t.Errorf("menu hidden %s after Escape", got)
	}
	// The two-page view keeps the zoom, its pages two a row against the
	// middle; fitting fits the whole width, 499/2124.
	click(768, 28)
	click(690, 70)
	if got := eval(`zoom.value + ' ' + document.getElementById('two-page-view-button').getAttribute('aria-checked')`); got != `"47% true"` {
		t.Errorf("two-page view: %s", got)
	}
	shot("testdata/pdf/chrome-twoup.png")
	click(427, 28)
	if got := eval(`zoom.value`); got != `"23%"` {
		t.Errorf("two-page view fitted to %s, want Chrome's 23%%", got)
	}
	// The properties, as Chrome lists them.
	click(768, 28)
	click(690, 192)
	if got, want := eval(`[...document.querySelectorAll('#props tr')].map(r => r.textContent).join('|') + ' ' + document.activeElement.id`),
		`"File name:multi.pdf|File size:`; !strings.HasPrefix(got, want) || !strings.Contains(got, "|Page count:5|Page size:Varies|Fast web view:No props-title") {
		t.Errorf("properties %s", got)
	}
	click(520, 502)
	if got := eval(`document.getElementById('props-backdrop').hidden`); got != "true" {
		t.Errorf("properties still shown after Close")
	}
	p.Close()

	// Presenting: the page alone, fullscreen, the arrows a page at a time.
	p, eval = open("/multi.pdf")
	m, k = p.Mouse(), p.Keyboard()
	click(768, 28)
	click(690, 156)
	time.Sleep(300 * time.Millisecond)
	for _, key := range []string{"ArrowRight", "ArrowDown", "PageDown", "Space", "ArrowLeft"} {
		if err := k.Press(ctx, key); err != nil {
			t.Fatal(err)
		}
	}
	if got := eval(`document.fullscreenElement.id + ' ' + pageSelector.value`); got != `"main 2"` {
		t.Errorf("presenting: %s, want main 2", got)
	}
	shot("testdata/pdf/chrome-present.png")
	p.Close()

	// Present is off in an embedded viewer.
	p = newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	if _, err := p.Goto(ctx, srv.URL+"/frame-multi.html", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	v, err := p.FrameLocator("#f").FrameLocator("embed").Evaluate(ctx, `document.getElementById('present-button').disabled`, nil)
	if err != nil || string(v) != "true" {
		t.Errorf("embedded viewer's Present disabled: %s %v", v, err)
	}
	p.Close()

	// With the sidebar closed, the main area is drawn again at its new
	// width.
	p, _ = open("/multi.pdf")
	m = p.Mouse()
	click(32, 28)
	if err := m.Move(ctx, 400, 300); err != nil {
		t.Fatal(err)
	}
	shot("testdata/pdf/chrome-sidenav-closed.png")
}

// TestPDFPasswordChrome opens a file with a user password: the viewer
// asks for it with Chrome 143's dialog, the toolbar bare and the document
// untitled, and says a wrong one is, keeping it selected with nothing
// focused (pdf-notes/v2/B/facts.md); the right one opens its five pages.
func TestPDFPasswordChrome(t *testing.T) {
	srv := pdfServer(t)
	defer srv.Close()
	ctx := context.Background()
	p := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	if _, err := p.Goto(ctx, srv.URL+"/pw.pdf", GotoOptions{}); err != nil {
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
	const state = `[document.title, document.activeElement.id || document.activeElement.tagName, (r => [r.x, r.y, r.width, r.height].join())(document.getElementById('pw').getBoundingClientRect()), getComputedStyle(document.getElementById('center')).visibility].join('|')`
	if got, want := eval(state), `"|pw-input|144,195,512,210|hidden"`; got != want {
		t.Errorf("asking: %s, want %s", got, want)
	}
	shot := func(want string) {
		t.Helper()
		b, err := p.Screenshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		pdfShotLike(t, b, want)
	}
	shot("testdata/pdf/chrome-password.png")
	k := p.Keyboard()
	if err := k.Press(ctx, "Enter"); err != nil {
		t.Fatal(err)
	}
	if got := eval(`document.getElementById('pw').className`); got != `""` {
		t.Errorf("an empty password was sent: %s", got)
	}
	if err := k.Type(ctx, "wrong"); err != nil {
		t.Fatal(err)
	}
	if err := k.Press(ctx, "Enter"); err != nil {
		t.Fatal(err)
	}
	if got, want := eval(state+` + '|' + (i => i.value + i.selectionStart + i.selectionEnd)(document.getElementById('pw-input'))`), `"|BODY|144,192.5,512,215|hidden|wrong05"`; got != want {
		t.Errorf("after a wrong password: %s, want %s", got, want)
	}
	shot("testdata/pdf/chrome-password-wrong.png")
	// The wrong password stays selected in the field, which has lost
	// focus: clicking it and typing replaces it.
	if err := viewer.Locator("#pw-input").Click(ctx); err != nil {
		t.Fatal(err)
	}
	if err := k.Press(ctx, "Control+A"); err != nil {
		t.Fatal(err)
	}
	if err := k.Type(ctx, "secret"); err != nil {
		t.Fatal(err)
	}
	if err := k.Press(ctx, "Enter"); err != nil {
		t.Fatal(err)
	}
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := viewer.WaitForFunction(wctx, `() => document.getElementById('pagelength').textContent === '5' && getComputedStyle(document.getElementById('center')).visibility !== 'hidden'`, nil); err != nil {
		t.Errorf("after the password: %v; %s", err, eval(`[document.getElementById('pagelength').textContent, getComputedStyle(document.getElementById('center')).visibility, document.getElementById('pw').className].join('|')`))
	}
}

// pdfShotLike compares screenshot b with Chrome's, file want, in
// luminance: few pixels far apart, which text drawn with another
// rasterizer's antialiasing gives, and the backgrounds, shadows and
// page edges, where both are dark all around, alike.
func pdfShotLike(t *testing.T, b []byte, want string) {
	t.Helper()
	got, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := png.Decode(bytes.NewReader(f))
	if err != nil {
		t.Fatal(err)
	}
	if got.Bounds() != ref.Bounds() {
		t.Fatalf("%s: %v, want %v", want, got.Bounds(), ref.Bounds())
	}
	lum := func(img image.Image, x, y int) int {
		r, g, b, _ := img.At(x, y).RGBA()
		return int(299*r+587*g+114*b) / 1000 >> 8
	}
	r := ref.Bounds()
	n, far, dark, off := 0, 0, 0, 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			d := lum(got, x, y) - lum(ref, x, y)
			if d < 0 {
				d = -d
			}
			n++
			if d > 48 {
				far++
			}
			bg := true
			for _, o := range [9][2]int{{-1, -1}, {0, -1}, {1, -1}, {-1, 0}, {0, 0}, {1, 0}, {-1, 1}, {0, 1}, {1, 1}} {
				if p := (image.Point{x + o[0], y + o[1]}); p.In(r) && lum(ref, p.X, p.Y) > 64 {
					bg = false
				}
			}
			if bg {
				dark++
				if d > 3 {
					off++
				}
			}
		}
	}
	if far*100 > 3*n || off*1000 > 2*dark {
		t.Errorf("%s: %d of %d pixels far from Chrome's, %d of %d dark ones off", want, far, n, off, dark)
	}
}

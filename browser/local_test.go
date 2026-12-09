package browser

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// localPage loads an image, fetches and XHRs file: URL u, its lines in out
// in the order they came.
func localPage(u string) string {
	return `<!doctype html><title>local</title>
<img id=i src="` + u + `">
<script>
const out = [];
i.onload = () => out.push('img load'); i.onerror = () => out.push('img error');
fetch('` + u + `').then(() => out.push('fetch ok'), e => out.push('fetch ' + e.name + ': ' + e.message));
const x = new XMLHttpRequest(); x.open('GET', '` + u + `');
x.onload = () => out.push('xhr load'); x.onerror = () => out.push('xhr error');
try { x.send(); } catch (e) { out.push('xhr throws ' + e.name); }
</script>`
}

// localLines runs the page at u until it has logged three lines, which it
// gives sorted, as the order they come in depends on timing in Chrome too.
func localLines(t *testing.T, b *Browser, u string) string {
	t.Helper()
	b.visit(u)
	runUntil(t, b, func() bool {
		v, err := b.rt.Run("n", "typeof out === 'object' && out.length >= 3")
		return err == nil && v.ToBoolean()
	})
	v, err := b.rt.Run("out", "out.join('\\n')")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(v.String(), "\n")
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// TestLocalFiles checks which pages may load file: URLs against Chrome
// 143: a page on the web may not, its image failing, its fetch and XHR
// failing and a link to one doing nothing; a page at a file: URL may load
// an image there, but its scripts may fetch none.
func TestLocalFiles(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "a.png")
	if err := os.WriteFile(img, lcpPNG(4, 4, true), 0o644); err != nil {
		t.Fatal(err)
	}
	imgURL := "file://" + filepath.ToSlash(img)
	if err := os.WriteFile(filepath.Join(dir, "page.html"), []byte(localPage(imgURL)), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/link" {
			w.Write([]byte(`<!doctype html><title>link</title><body style="margin:0"><a href="` + imgURL + `" style="display:block;height:50px">x</a>`))
			return
		}
		w.Write([]byte(localPage(imgURL)))
	}))
	defer srv.Close()

	web, _ := newNetTest(t, Options{})
	// Chrome 143's lines, sorted.
	if got, want := localLines(t, web, srv.URL+"/"), "fetch TypeError: Failed to fetch\nimg error\nxhr error"; got != want {
		t.Errorf("a page on the web:\n%s\nwant\n%s", got, want)
	}
	local, _ := newNetTest(t, Options{})
	if got, want := localLines(t, local, "file://"+filepath.ToSlash(filepath.Join(dir, "page.html"))), "fetch TypeError: Failed to fetch\nimg load\nxhr error"; got != want {
		t.Errorf("a page at a file: URL:\n%s\nwant\n%s", got, want)
	}

	var logged []string
	b, _ := newNetTest(t, Options{Console: func(level, msg string) { logged = append(logged, level+": "+msg) }})
	b.visit(srv.URL + "/link")
	step(b)
	step(b, click(10, barHeight+10)...)
	if b.url != srv.URL+"/link" {
		t.Errorf("a link to a file: URL went to %q", b.url)
	}
	if want := "error: Not allowed to load local resource: " + imgURL; !slices.Contains(logged, want) {
		t.Errorf("logged %q, want %q among it", logged, want)
	}

	none, _ := newNetTest(t, Options{Files: FilesNone})
	none.visit(imgURL)
	step(none)
	if none.url != "about:blank" {
		t.Errorf("with FilesNone, the user went to %q", none.url)
	}
	all, _ := newNetTest(t, Options{Files: FilesAll})
	if got, want := localLines(t, all, srv.URL+"/"), "fetch ok\nimg load\nxhr load"; got != want {
		t.Errorf("with FilesAll, a page on the web:\n%s\nwant\n%s", got, want)
	}
}

// newNetTest is a browser on the network, as Options has it, in a window
// that keeps what it shows.
func newNetTest(t *testing.T, opt Options) (*Browser, *fakeWindow) {
	t.Helper()
	win := &fakeWindow{w: 640, h: 300}
	b, err := New(win, opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b, win
}

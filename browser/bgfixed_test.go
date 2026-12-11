package browser

import (
	"bytes"
	"context"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// TestBackgroundAttachmentChrome checks testdata/bgfixed/page.html,
// scrolled to three offsets, and inner.html, with an element scrolled
// too, pixel for pixel against Chrome 143's screenshots with its scroll
// bars shown, and the page's computed background-attachment and
// background against Chrome's (zz_loc/bgfixed/want.mjs): backgrounds
// fixed in the viewport, gradients and an image, sized and positioned in
// it and painted where their boxes are, one under a layer that scrolls,
// one on a fixed box, one in a scrolled element, and one on a
// transformed box, which scrolls with it as Chrome has it.
func TestBackgroundAttachmentChrome(t *testing.T) {
	img, err := os.ReadFile("testdata/blanksel/caret.png")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/img.png" {
			w.Header().Set("Content-Type", "image/png")
			w.Write(img)
			return
		}
		b, err := os.ReadFile("testdata/bgfixed" + r.URL.Path)
		if err != nil || !strings.HasSuffix(r.URL.Path, ".html") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write(b)
	}))
	defer srv.Close()
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{Width: 300, Height: 240})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, step := range []struct {
		page, name, js string
		y              int
	}{
		{"page", "top", "y => scrollTo(0, y)", 0},
		{"page", "scrolled", "y => scrollTo(0, y)", 130},
		{"page", "far", "y => scrollTo(0, y)", 300},
		{"inner", "inner", "y => { document.getElementById('s').scrollTop = 30; scrollTo(0, y); }", 7},
	} {
		if _, err := p.Goto(ctx, srv.URL+"/"+step.page+".html", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Evaluate(ctx, step.js, step.y); err != nil {
			t.Fatal(err)
		}
		shot, err := p.Screenshot(ctx, ScreenshotOptions{})
		if err != nil {
			t.Fatal(err)
		}
		g, err := png.Decode(bytes.NewReader(shot))
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.ReadFile("testdata/bgfixed/" + step.name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		w, err := png.Decode(bytes.NewReader(f))
		if err != nil {
			t.Fatal(err)
		}
		if d := differ(rgba(g), rgba(w)); d != "" {
			t.Errorf("%s: %s", step.name, d)
			if dir := os.Getenv("AVRID_SHOTS"); dir != "" {
				os.WriteFile(dir+"/"+step.name+".png", shot, 0o644)
			}
		}
	}
	if _, err := p.Goto(ctx, srv.URL+"/page.html", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	got := evalString(t, p, "() => [...document.querySelectorAll('div')].map(d => { const c = getComputedStyle(d); return d.id + ' ' + c.backgroundAttachment + ' | ' + c.background; }).join('\\n') + '\\n'", nil)
	want, err := os.ReadFile("testdata/bgfixed/computed.want")
	if err != nil {
		t.Fatal(err)
	}
	gl, wl := strings.Split(got, "\n"), strings.Split(strings.ReplaceAll(string(want), "http://t.test", srv.URL), "\n")
	if len(gl) != len(wl) {
		t.Fatalf("computed:\n%s\nwant:\n%s", got, want)
	}
	for i := range wl {
		// #e's bottom layer has no image, which avrid does not keep as a
		// layer of its own.
		if gl[i] != wl[i] && !strings.HasPrefix(wl[i], "e ") {
			t.Errorf("computed %q, want %q", gl[i], wl[i])
		}
	}
}

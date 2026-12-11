package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"testing"
)

// TestListImageChrome draws the list-style-image markers of
// testdata/listimage's pages as Chrome 143 does
// (zz_loc/listimage/want.mjs): a PNG or an SVG image at its natural size,
// and a gradient, or an SVG image without one, in a square half its
// font's ascent on a side, outside 7px before the content or inside 7px
// before the text, standing on the first line's baseline and moving it
// down when taller; the list-style-type marker when the image fails to
// load, and an empty one while it is being fetched; the ::marker content
// instead of the image when it has some; the marker that none of an
// item's lines takes on the first baseline of its table, flex or grid
// content, a table's being its first row's, as it is for a flex item or
// cell holding one, or else at the top of its content, which grows to
// hold it; an outside marker moved in by a float before the item beside
// its line, but not by the item's own floats; and floated items' markers,
// the items numbered with the others. It checks each page pixel for
// pixel, the boxes of the items and their text, the computed
// list-style-image and list-style, and list-style as the CSSOM sets and
// serializes it against Chrome's.
func TestListImageChrome(t *testing.T) {
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := path.Base(r.URL.Path)
		switch {
		case strings.HasPrefix(r.URL.Path, "/slow/"):
			select {
			case <-done:
			case <-r.Context().Done():
			}
			return
		case r.URL.Path == "/":
			name = "listimage.html"
		case !strings.HasPrefix(r.URL.Path, "/i/"):
			name += ".html"
		}
		b, err := os.ReadFile("testdata/listimage/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		switch path.Ext(name) {
		case ".svg":
			w.Header().Set("Content-Type", "image/svg+xml")
		case ".png":
			w.Header().Set("Content-Type", "image/png")
		default:
			w.Header().Set("Content-Type", "text/html")
		}
		w.Write(b)
	}))
	defer srv.Close()
	defer close(done)
	ctx := context.Background()
	// The load event does not wait for CSS images, as Chrome's does.
	for _, c := range []struct {
		name, path string
		h          int
		wait       WaitUntil
	}{
		{"listimage", "/", 520, WaitNetworkIdle},
		{"more", "/more", 360, WaitNetworkIdle},
		{"pending", "/pending", 160, WaitDOMContentLoaded},
		{"empty", "/empty", 540, WaitNetworkIdle},
		{"blocks", "/blocks", 440, WaitNetworkIdle},
		{"floats", "/floats", 400, WaitNetworkIdle},
	} {
		p, _ := newAutomated(t, ContextOptions{Width: 300, Height: c.h}, nil)
		if _, err := p.Goto(ctx, srv.URL+c.path, GotoOptions{WaitUntil: c.wait}); err != nil {
			t.Fatal(err)
		}
		b, err := p.Screenshot(ctx, ScreenshotOptions{})
		if err != nil {
			t.Fatal(err)
		}
		g, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.ReadFile("testdata/listimage/" + c.name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		w, err := png.Decode(bytes.NewReader(f))
		if err != nil {
			t.Fatal(err)
		}
		if d := differ(rgba(g), rgba(w)); d != "" {
			t.Errorf("%s: %s", c.name, d)
		}
		want, err := os.ReadFile("testdata/listimage/" + c.name + ".want")
		if err != nil {
			t.Fatal(err)
		}
		v, err := p.Evaluate(ctx, "() => probe()", nil)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		if err := json.Unmarshal(v, &got); err != nil {
			t.Fatal(err)
		}
		compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), got)
	}
}

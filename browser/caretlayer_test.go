package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"strings"
	"testing"
)

// TestCaretLayerChrome checks, for each case of testdata/caretlayer/
// layers.html, which text Chrome 143 draws grayscale antialiased rather
// than LCD as it paints over the caret's layer (zz_loc/caretlayer/
// layers.mjs, testdata/caretlayer/layers.want): what comes after the
// caret on the focus ring, or within the bounds of what reaches it, and
// what that layer takes in after it, but not text it would keep LCD on an
// opaque background, nor what is too far from it or in a layer of its
// own. A text is LCD where it shows colored pixels, grayscale where it
// shows gray ones only.
func TestCaretLayerChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/caretlayer/layers.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/caretlayer/layers.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 400}, map[string]string{"/": string(html)})
	ctx := context.Background()
	for _, line := range strings.Split(strings.TrimSpace(string(want)), "\n") {
		name, _, _ := strings.Cut(line, ": ")
		if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		// Each element checked: its id and the corners of its box.
		var rects [][5]any
		if err := json.Unmarshal([]byte(evalString(t, p, "n => show(n)", name)), &rects); err != nil {
			t.Fatal(err)
		}
		b, err := p.Screenshot(ctx, ScreenshotOptions{Caret: true})
		if err != nil {
			t.Fatal(err)
		}
		m, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		img := rgba(m)
		got := name + ":"
		for _, r := range rects {
			x0, y0, x1, y1 := int(r[1].(float64)), int(r[2].(float64)), int(r[3].(float64)), int(r[4].(float64))
			col, gray := 0, 0
			for y := max(0, y0); y < min(img.Rect.Dy(), y1); y++ {
				for x := max(0, x0); x < min(img.Rect.Dx(), x1); x++ {
					c := img.RGBAAt(x, y)
					switch {
					case max(c.R, c.G, c.B)-min(c.R, c.G, c.B) > 24:
						col++
					case c.R > 30 && c.R < 225 && c.R == c.G && c.G == c.B:
						gray++
					}
				}
			}
			kind := "none"
			switch {
			case col > 5:
				kind = "lcd"
			case gray > 5:
				kind = "gray"
			}
			got += fmt.Sprintf(" %s:%s", r[0], kind)
		}
		if got != line {
			t.Errorf("got  %s\nwant %s", got, line)
		}
	}
}

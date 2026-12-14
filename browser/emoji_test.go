package browser

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image/png"
	"os"
	"testing"
)

// notoEmoji skips a test whose references have emoji Chrome on Linux drew
// in Noto Color Emoji, unless the system has the one they were made with.
func notoEmoji(t *testing.T) {
	t.Helper()
	b, err := os.ReadFile("/usr/share/fonts/truetype/noto/NotoColorEmoji.ttf")
	if err != nil {
		t.Skip("no Noto Color Emoji:", err)
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != "93cdc4ee9aa40e2afceecc63da0ca05ec7aab4bec991ece51a6b52389f48a477" {
		t.Skip("not the Noto Color Emoji the references were made with")
	}
}

// TestEmojiPaintChrome checks the screenshots of testdata/emoji/
// paint.html, unselected, with part of a line selected and all selected,
// pixel for pixel against Chrome 143's (zz_loc/emoji/p4/shot4.mjs): color
// emoji untinted by color and -webkit-text-fill-color but faded by their
// alpha, by opacity and by canvas's globalAlpha, white selected text
// beside them, text shadows their silhouette, and canvas text in color.
// Column 32 of "sel", at the fractional edge where the selection starts,
// may differ (see TestSelectionPaintChrome).
func TestEmojiPaintChrome(t *testing.T) {
	notoEmoji(t)
	src, err := os.ReadFile("testdata/emoji/paint.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 300, Height: 220}, map[string]string{"/": string(src)})
	ctx := context.Background()
	for _, name := range []string{"plain", "sel", "all"} {
		if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Evaluate(ctx, "n => sel(n)", name); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		shot, err := p.Screenshot(ctx, ScreenshotOptions{})
		if err != nil {
			t.Fatal(err)
		}
		g, err := png.Decode(bytes.NewReader(shot))
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.ReadFile("testdata/emoji/" + name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		w, err := png.Decode(bytes.NewReader(f))
		if err != nil {
			t.Fatal(err)
		}
		got, want := rgba(g), rgba(w)
		if name == "sel" {
			for y := range want.Rect.Dy() {
				got.SetRGBA(32, y, want.RGBAAt(32, y))
			}
		}
		if d := differ(got, want); d != "" {
			t.Errorf("%s: %s", name, d)
		}
	}
}

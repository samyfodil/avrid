package page

import (
	"crypto/sha256"
	"encoding/hex"
	"image/png"
	"os"
	"testing"
)

// notoEmoji is the SHA-256 digest of the Noto Color Emoji (2.047, as
// Ubuntu ships it) the references were made with.
const notoEmoji = "93cdc4ee9aa40e2afceecc63da0ca05ec7aab4bec991ece51a6b52389f48a477"

// needEmoji skips t unless the system's emoji font is the Noto Color Emoji
// Chrome drew the references with.
func needEmoji(t *testing.T) {
	t.Helper()
	b, err := os.ReadFile("/usr/share/fonts/truetype/noto/NotoColorEmoji.ttf")
	if err != nil {
		t.Skip("no Noto Color Emoji:", err)
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != notoEmoji {
		t.Skip("not the Noto Color Emoji the references were made with")
	}
	fc, err := Fonts()
	if err != nil {
		t.Fatal(err)
	}
	if fc.Emoji() < 0 {
		t.Fatal("the system's emoji font is not loaded")
	}
}

// TestEmojiChrome compares the pages of testdata/emoji, emoji of Noto
// Color Emoji in text, pixel for pixel with Chrome 143's screenshots of
// them (zz_loc/emoji/want.mjs): its bitmaps scaled to the font size
// from their strike as Skia scales them, at each subpixel step, with the
// advance the bitmap gives.
func TestEmojiChrome(t *testing.T) {
	needEmoji(t)
	for _, c := range []struct {
		name string
		w, h int
	}{
		{"sizes", 300, 212},
	} {
		t.Run(c.name, func(t *testing.T) {
			src, err := os.ReadFile("testdata/emoji/" + c.name + ".html")
			if err != nil {
				t.Fatal(err)
			}
			p, err := Load(src, Options{Width: c.w, Height: c.h, MinHeight: c.h})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			r, err := os.Open("testdata/emoji/" + c.name + ".png")
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			want, err := png.Decode(r)
			if err != nil {
				t.Fatal(err)
			}
			if n := pixelsUnlike(p.Image(), want); n != 0 {
				t.Errorf("%d pixels unlike Chrome's", n)
			}
		})
	}
}

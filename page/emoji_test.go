package page

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path"
	"slices"
	"testing"
	"unicode/utf16"

	"github.com/samyfodil/avrid/internal/refcpu"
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
// advance the bitmap gives; sequences and fallback; font-variant-emoji.
func TestEmojiChrome(t *testing.T) {
	needEmoji(t)
	for _, c := range []struct {
		name string
		w, h int
	}{
		{"sizes", 300, 212},
		{"seq", 400, 420},
		{"variant", 400, 140},
	} {
		t.Run(c.name, func(t *testing.T) { emojiPage(t, c.name, c.w, c.h) })
	}
}

// emojiPage compares testdata/emoji/name.html, at w×h, with Chrome's
// screenshot of it, its fonts loaded from testdata/emoji.
func emojiPage(t *testing.T, name string, w, h int) { emojiPageOff(t, name, w, h, 0) }

// emojiPageOff is emojiPage where up to off pixels may be one level off
// Chrome's in a channel.
func emojiPageOff(t *testing.T, name string, w, h, off int) {
	src, err := os.ReadFile("testdata/emoji/" + name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	res := func(u string, _ Kind) ([]byte, error) { return os.ReadFile("testdata/emoji/" + path.Base(u)) }
	p, err := Load(src, Options{Width: w, Height: h, MinHeight: h, BaseURL: "http://x/", Resources: res})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	r, err := os.Open("testdata/emoji/" + name + ".png")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	want, err := png.Decode(r)
	if err != nil {
		t.Fatal(err)
	}
	got := p.Image()
	one, more := 0, 0
	b := want.Bounds()
	for y := range b.Dy() {
		for x := range b.Dx() {
			r, g, bl, _ := want.At(b.Min.X+x, b.Min.Y+y).RGBA()
			c := got.RGBAAt(x, y)
			d := max(absDiff(c.R, uint8(r>>8)), absDiff(c.G, uint8(g>>8)), absDiff(c.B, uint8(bl>>8)))
			switch {
			case d > 1:
				more++
			case d == 1:
				one++
			}
		}
	}
	if more != 0 || one > off {
		t.Errorf("%d pixels unlike Chrome's, %d by one level (%d allowed)", more+one, one, off)
	}
}

func absDiff(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

// TestCOLRChrome compares a web font's COLR glyphs (font/colr_test.go's
// colrFont) at sizes from 12 to 64px, at fractional positions and in
// translucent text, with Chrome 143's screenshot: each layer's outline
// filled by Skia's rasterizer in its palette color, the glyph placed at
// the pixel its subpixel position falls in.
func TestCOLRChrome(t *testing.T) { emojiPage(t, "colr", 300, 260) }

// TestCOLRv1Chrome compares a web font's COLR version 1 glyphs (every
// paint format, gradients in each extend mode, transforms, clips and
// composite modes, layers in the text color) at 32px and, in translucent
// text, at 13px with Chrome 143's screenshot. Ten pixels of sweep
// gradients in the translucent text are one level off. On a CPU whose
// reciprocal estimate is not the Intel one Chrome drew them with, any
// number of pixels may be one level off.
func TestCOLRv1Chrome(t *testing.T) {
	off := 10
	if !refcpu.IntelRcp() {
		off = math.MaxInt
	}
	emojiPageOff(t, "colrv1", 660, 450, off)
}

// TestCOLRv1VarChrome is TestCOLRv1Chrome for the variable paints of a
// variable COLR font, at its default instance and at axes
// font-variation-settings moves. 58 pixels at the edges of composites
// whose clip boxes vary are one level off.
func TestCOLRv1VarChrome(t *testing.T) { emojiPageOff(t, "colrv1var", 620, 660, 58) }

// TestFontPaletteChrome compares COLR glyphs drawn in font-palette's
// palettes with Chrome 143's screenshot: light, dark,
// @font-palette-values rules found by name and family (base palettes,
// overrides in and out of range, a later rule for the name, one for
// another family, a missing one) and palette-mix().
func TestFontPaletteChrome(t *testing.T) { emojiPage(t, "palette", 580, 350) }

// TestPaletteMixSpacesChrome draws color glyphs in palettes palette-mix()
// mixes in the wide-gamut RGB and XYZ spaces, as Chrome 143 does.
func TestPaletteMixSpacesChrome(t *testing.T) { emojiPage(t, "palettemix", 700, 200) }

// TestFontPaletteComputed checks getComputedStyle's font-palette against
// Chrome 143's: an invalid value keeps the inherited one, and
// palette-mix() is written back with the percentages Blink keeps, a mix
// of one palette with itself as that palette.
func TestFontPaletteComputed(t *testing.T) {
	cases := [][2]string{
		{"normal", "normal"},
		{"DARK", "dark"},
		{"--p", "--p"},
		{"--", "--"},
		{`--a\.b`, `--a\.b`},
		{"foo", "--outer"},
		{"palette-mix(in srgb, light, dark 30%)", "palette-mix(in srgb, light 70%, dark)"},
		{"palette-mix(in srgb,light,dark)", "palette-mix(in srgb, light, dark)"},
		{"palette-mix(in oklch longer hue, --a 20%, --b 30%)", "palette-mix(in oklch longer hue, --a 20%, --b 30%)"},
		{"palette-mix(in oklch shorter hue, --a, --b)", "palette-mix(in oklch, --a, --b)"},
		{"palette-mix(in srgb, --a, --a)", "--a"},
		{"palette-mix(in lab, light, light 20%)", "light"},
		{"palette-mix(in srgb, --a 40%, --b)", "palette-mix(in srgb, --a 40%, --b)"},
		{"palette-mix(in xyz, light, dark)", "palette-mix(in xyz-d65, light, dark)"},
		{"palette-mix(in xyz-d50, light, dark)", "palette-mix(in xyz-d50, light, dark)"},
		{"palette-mix(in hsl, light 10%, dark 10%)", "palette-mix(in hsl, light 10%, dark 10%)"},
		{"palette-mix(in display-p3, light 50%, dark)", "palette-mix(in display-p3, light, dark)"},
		{"palette-mix(in srgb, palette-mix(in oklab, light, dark), normal)", "palette-mix(in srgb, palette-mix(in oklab, light, dark), normal)"},
		{"palette-mix(in srgb, light 0%, dark 0%)", "--outer"},
		{"palette-mix(in srgb, light 150%, dark)", "--outer"},
		{"palette-mix(in srgb, light calc(20%), dark)", "palette-mix(in srgb, light 20%, dark)"},
		{"palette-mix(in srgb, 25% light, dark 25%)", "palette-mix(in srgb, light 25%, dark 25%)"},
		{"palette-mix(in srgb, light 0%, dark)", "palette-mix(in srgb, light 0%, dark)"},
		{"palette-mix(in srgb, light 12.3456789%, dark)", "palette-mix(in srgb, light 12.3457%, dark)"},
		{"palette-mix(in srgb, light 70%, dark 70%)", "palette-mix(in srgb, light 70%, dark 70%)"},
		{"palette-mix(in rec2020, light, dark)", "palette-mix(in rec2020, light, dark)"},
	}
	src := `<div style="font-palette:--outer">`
	for i, c := range cases {
		src += fmt.Sprintf(`<p id=p%d style="font-palette:%s"></p>`, i, c[0])
	}
	p := openLive(t, src+`</div>`)
	for i, c := range cases {
		if got := p.ElementByID(fmt.Sprintf("p%d", i)).ComputedStyle("font-palette"); got != c[1] {
			t.Errorf("font-palette:%s computes to %q, want %q", c[0], got, c[1])
		}
	}
}

// TestEmojiCaret moves the caret of a field over emoji and deletes them
// with keys, checking the offsets and lengths, in UTF-16 units, against
// Chrome 143's: arrows and Delete go a grapheme cluster at a time,
// Backspace an emoji sequence or a character.
func TestEmojiCaret(t *testing.T) {
	v := "a\U0001f468‍\U0001f469‍\U0001f467b\U0001f1eb\U0001f1f7\U0001f1e9\U0001f1ea1️⃣é❤️\U0001f44d\U0001f3fd"
	p := openLive(t, `<input id=f>`)
	f := p.ElementByID("f")
	units := func(s string) int { return len(utf16.Encode([]rune(s))) }
	keys := func(key string, n int, at func() int) []int {
		var got []int
		for range n {
			p.KeyDown(key, "", Mods{})
			got = append(got, at())
		}
		return got
	}
	caret := func() int {
		a, _, _ := f.Selection()
		return units(f.Value()[:a])
	}
	length := func() int { return units(f.Value()) }
	f.SetValue(v)
	f.Focus()
	f.SetSelection(0, 0, false)
	for _, c := range []struct {
		key  string
		at   func() int
		from int
		want []int
	}{
		{"ArrowRight", caret, 0, []int{1, 9, 10, 14, 18, 21, 23, 25, 29, 29}},
		{"ArrowLeft", caret, -1, []int{25, 23, 21, 18, 14, 10, 9, 1, 0, 0}},
		{"Backspace", length, len(v), []int{25, 23, 22, 21, 18, 14, 10, 9, 1}},
		{"Delete", length, 0, []int{28, 20, 19, 15, 11, 8, 6, 4, 0}},
	} {
		if c.from >= 0 {
			f.SetValue(v)
			f.SetSelection(c.from, c.from, false)
		}
		if got := keys(c.key, len(c.want), c.at); fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s: %v, want %v", c.key, got, c.want)
		}
	}
}

// TestEmojiFontOption draws an emoji with Options.EmojiFont: given the
// system's Noto Color Emoji it draws what the system's font draws, given
// DejaVu Sans, which has the emoji in black, it draws no yellow.
func TestEmojiFontOption(t *testing.T) {
	needEmoji(t)
	noto, err := os.ReadFile("/usr/share/fonts/truetype/noto/NotoColorEmoji.ttf")
	if err != nil {
		t.Fatal(err)
	}
	dejavu, err := os.ReadFile("/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf")
	if err != nil {
		t.Skip("no DejaVu Sans:", err)
	}
	draw := func(emoji []byte) *image.RGBA {
		p, err := Load([]byte(`<body style="margin:0;font:32px Liberation Sans">&#x1f600;</body>`),
			Options{Width: 64, Height: 48, MinHeight: 48, EmojiFont: emoji})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		img := p.Image()
		return &image.RGBA{Pix: slices.Clone(img.Pix), Stride: img.Stride, Rect: img.Rect}
	}
	// yellow counts the pixels of Noto's grinning face, of which the LCD
	// fringes of black text have a few.
	yellow := func(img *image.RGBA) (n int) {
		for i := 0; i < len(img.Pix); i += 4 {
			if img.Pix[i] > 200 && img.Pix[i+1] > 150 && img.Pix[i+2] < 100 {
				n++
			}
		}
		return n
	}
	system := draw(nil)
	face := yellow(system)
	if face < 200 {
		t.Fatalf("the system's emoji font drew %d yellow pixels", face)
	}
	if n := pixelsUnlike(draw(noto), system); n != 0 {
		t.Errorf("EmojiFont Noto Color Emoji: %d pixels unlike the system font's", n)
	}
	if n := yellow(draw(dejavu)); n > face/10 {
		t.Errorf("EmojiFont DejaVu Sans drew %d yellow pixels, the system's font %d", n, face)
	}
}

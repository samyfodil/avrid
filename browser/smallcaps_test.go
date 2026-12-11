package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"os"
	"strings"
	"testing"
)

// smallCapsProbe loads testdata/smallcaps/name.html in a 400x200 page and
// compares what its probe() gives with name.want, which Chrome 143 gave
// (zz_loc/smallcaps/want.mjs).
func smallCapsProbe(t *testing.T, name string) {
	src, err := os.ReadFile("testdata/smallcaps/" + name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/smallcaps/" + name + ".want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 200}, map[string]string{"/": string(src)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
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

// TestFontVariantComputedChrome checks the computed font-variant-caps,
// font-variant-ligatures, font-feature-settings, font-variant,
// font-kerning and font of testdata/smallcaps/computed.html against
// Chrome's: the font-variant shorthand, the font shorthand's small-caps
// and the longhands it resets, and inheritance (zz_loc/smallcaps/want.mjs).
func TestFontVariantComputedChrome(t *testing.T) {
	smallCapsProbe(t, "computed")
}

// TestFontVariantCSSOMChrome checks the style attribute's declarations of
// testdata/smallcaps/cssom.html as Chrome gives them: font-variant set
// as its seven longhands and written back as the shorthand where they
// allow it (zz_loc/smallcaps/want.mjs).
func TestFontVariantCSSOMChrome(t *testing.T) {
	smallCapsProbe(t, "cssom")
}

// TestSmallCapsWidthsChrome checks the widths and heights of text in each
// font-variant-caps value, in the built-in families and sizes of
// testdata/smallcaps/widths.html, against Chrome's: small caps the
// Liberation and DejaVu fonts lack are made of capitals at 0.7 the size,
// and Noto Sans draws its own (zz_loc/smallcaps/want.mjs).
func TestSmallCapsWidthsChrome(t *testing.T) {
	smallCapsProbe(t, "widths")
}

// TestFontFeaturesChrome checks the widths and heights of text in the
// built-in families of testdata/smallcaps/features.html against Chrome's,
// with the features the font-variant longhands and font-feature-settings
// turn on: the fonts' own superscripts, subscripts, discretionary and
// historical ligatures, figures, fractions and alternates
// (zz_loc/smallcaps/want.mjs).
func TestFontFeaturesChrome(t *testing.T) {
	smallCapsProbe(t, "features")
}

// TestTrailingSpaceKerningChrome checks the widths of floats and inline
// blocks of testdata/smallcaps/trailkern.html, whose font shorthand turns
// kerning back on, against Chrome's: a word is kerned with the space
// after it only where Blink keeps that space in the text it shapes, not
// at the end of a block or before a forced break, where it collapses
// away (zz_loc/smallcaps/want.mjs).
func TestTrailingSpaceKerningChrome(t *testing.T) {
	smallCapsProbe(t, "trailkern")
}

// TestSmallCapsPaintChrome compares testdata/smallcaps/paint.html, small
// caps of each kind drawn in the built-in families, with Chrome's
// screenshot of it (zz_loc/smallcaps/want.mjs).
func TestSmallCapsPaintChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/smallcaps/paint.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 200}, map[string]string{"/": string(src)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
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
	f, err := os.ReadFile("testdata/smallcaps/paint.png")
	if err != nil {
		t.Fatal(err)
	}
	w, err := png.Decode(bytes.NewReader(f))
	if err != nil {
		t.Fatal(err)
	}
	if d := differ(rgba(g), rgba(w)); d != "" {
		t.Error(d)
	}
}

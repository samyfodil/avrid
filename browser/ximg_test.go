package browser

import (
	"context"
	"maps"
	"os"
	"testing"
)

// TestTransformedImageChrome checks images drawn under transforms against
// Chrome 143's pixels: scaled and moved by fractions of a pixel, across a
// raster tile's edge, padded, with an opacity cc folds into the image,
// scaled down far enough that cc decodes a smaller level of it, and
// turned, skewed and mapped by matrices. Four of the turned images are a
// level off at a few pixels. Boxes takes backgrounds and borders through
// the same transforms: upright, turned and stretched, rounded, padded,
// and bordered as wide all round or not. Backgrounds takes background
// images through them: repeated, one way or both, sized so cc decodes a
// smaller level, placed once at fractions of a pixel, and under an
// opacity. Rounded takes one background image over a rounded box, which
// Blink fills with the image's shader, turned, scaled, skewed and under
// an opacity; a few pixels of the turned ones are a level off, and two at
// a scaled corner two. Imgturned takes rounded <img>s, which Blink draws
// through their rounded content box as a clip, scaled, turned, skewed,
// fitted, under an opacity and bordered; a few pixels of three are a
// level off. Imgopacity takes <img>s under an opacity, which cc draws in
// a layer Skia saves for a rounded one, filling its clip from the layer's
// corner, and folds into a lone square one: rounded, scaled, turned and
// at fractions of a pixel.
func TestTransformedImageChrome(t *testing.T) {
	ximgShots(t, []ximgCase{
		{"scaled", nil},
		{"boxes", nil},
		{"backgrounds", nil},
		{"rounded", []nearBox{{[4]int{0, 0, 280, 93}, 1}, {[4]int{380, 0, 420, 40}, 2}, {[4]int{280, 93, 420, 190}, 1}, {[4]int{0, 190, 140, 280}, 1}}},
		{"mip", nil},
		{"turned", []nearBox{{[4]int{140, 0, 270, 100}, 1}, {[4]int{0, 100, 140, 190}, 1}, {[4]int{140, 100, 280, 190}, 1},
			{[4]int{280, 100, 420, 190}, 1}, {[4]int{0, 190, 140, 280}, 1}, {[4]int{280, 190, 420, 280}, 1}}},
		{"imgturned", []nearBox{{[4]int{140, 0, 280, 100}, 1}, {[4]int{0, 200, 140, 280}, 1}, {[4]int{280, 200, 420, 280}, 1}}},
		{"imgopacity", nil},
	})
}

// TestImageBoxChrome checks <img>s against Chrome 143's pixels. Roundimg
// takes rounded ones, which Blink draws through their rounded content box
// as a clip: wider than a clip's longest run and across a raster tile's
// edge, small enough that Skia would fill them as a mask, round,
// elliptical and with separate corners, at fractions of a pixel,
// bordered, padded, scaled down to a smaller level, and fitted by
// object-fit as contain, none and cover, which Blink draws as the part of
// the image the box shows. Fitted takes square ones fitted every way,
// placed by object-position, and at fractions of a pixel, where the image
// snaps where its box ends up. Jpeg takes JPEGs scaled down to a half, a
// quarter and an eighth: one not a whole number of MCUs, which Blink
// decodes whole and cc scales, and ones that are, which libjpeg-turbo
// decodes at the scale. Each of those is drawn at one scale: where one
// image is drawn at several, cc may scale one from another's decode,
// depending on which of its decodes, run on worker threads, finishes
// first.
func TestImageBoxChrome(t *testing.T) {
	ximgShots(t, []ximgCase{{"roundimg", nil}, {"fitted", nil}, {"jpeg", nil}})
}

// TestOpacityLayerChrome checks boxes with an opacity on a page with text
// against Chrome 143's pixels. Opacitytext takes text in one, which cc
// saves starting as a copy of what is under it, keeping its text LCD
// antialiased; one around another on an opaque background, whose text
// Blink keeps LCD antialiased in a layer of its own, so that it composites
// the outer one, drawing its text in its own layer grayscale, and draws
// the surface of the two; that one again on a background, which keeps
// them in one layer; and rounded images under one. Opacityfold takes
// boxes with an opacity drawing one thing, into which cc folds the
// opacity, a border of one color all round being one rectangle Blink
// strokes, but text, which it draws in a layer, nested in others.
// Opacitynested nests a box with two layers in another, each a surface of
// its own, at opacities whose rounding tells how the compositor scales.
// Willchange takes boxes composited for will-change: one with more than
// one layer is a surface, text stays LCD on what is opaque under it
// whatever the opacity, and never for a transform.
func TestOpacityLayerChrome(t *testing.T) {
	ximgShots(t, []ximgCase{{"opacitytext", nil}, {"opacityfold", nil}, {"opacitynested", nil}, {"willchange", nil}})
}

// TestScaledBordersChrome draws boxes only scaled, on a page without text:
// Blink gives each an effect, which cc saves as a layer around its
// background and border, and draws the sides of a border not all of one
// color each by itself, the ones it leaves out, or draws transparent,
// joining the others square. Skia draws in a layer from its corner, so
// one edge rounds a level off.
func TestScaledBordersChrome(t *testing.T) {
	ximgShots(t, []ximgCase{{"scaledborders", []nearBox{{[4]int{160, 175, 170, 220}, 1}}}})
}

// TestDashedXformChrome draws dashed and dotted borders under transforms:
// Blink strokes each side's dashes along its middle and Skia fills them
// in device space, dashes as long as their gaps as rectangles, the dots
// at a thin dotted side's ends not antialiased, all cut at the corners.
// The boxes only scaled are drawn in a layer, so edges round a level or
// two off.
func TestDashedXformChrome(t *testing.T) {
	ximgShots(t, []ximgCase{{"dashedxform", []nearBox{
		{[4]int{162, 14, 169, 62}, 1},
		{[4]int{225, 103, 258, 131}, 2},
		{[4]int{321, 95, 371, 139}, 1},
	}}})
}

// TestRoundedDotsChrome draws rounded dotted borders: Blink strokes the
// path down the border's middle with dashes of no length and round caps,
// through each side's polygon and out of the inner rounded rectangle,
// and Skia cuts the stroke's edges at that clip's bounds. As the dots do
// not hide the background's edge, Blink paints the box in a layer the
// rounded border box clips once, unclipped inside. The turned box's
// outer edge, filled twice antialiased, is a few levels off.
func TestRoundedDotsChrome(t *testing.T) {
	ximgShots(t, []ximgCase{{"dottedround", []nearBox{{[4]int{19, 107, 112, 155}, 4}}}})
}

// TestBleedLayerChrome draws rounded borders that do not hide the
// background's edge, translucent, dotted, dashed or not all round, which
// Blink paints with the background in a layer it clips to the rounded
// border box: the background a rectangle, a ring of one width the border
// box less the inner rounded rectangle, Skia blending the layer back
// through the clip as SkBlendARGB32 does. The turned box's outer edge is
// a few levels off.
func TestBleedLayerChrome(t *testing.T) {
	ximgShots(t, []ximgCase{{"bleedlayer", []nearBox{{[4]int{159, 108, 246, 148}, 3}}}})
}

// TestBleedImagesChrome draws rounded boxes with background images. With
// no border, Blink paints one in a layer the rounded border box clips if
// its top image leaves what is under it, a color or more layers, to be
// seen, and so with a border that does not hide the background's edge:
// the color fills the border box and images of the border box are not
// clipped, while those of the padding box are, as its color is rounded,
// inside the layer too. Images drawn through a rounded clip blend a level
// or two off at the corners.
func TestBleedImagesChrome(t *testing.T) {
	ximgShots(t, []ximgCase{{"bleedimages", []nearBox{
		{[4]int{300, 20, 312, 50}, 2},
		{[4]int{300, 110, 388, 148}, 4},
	}}})
}

// TestDottedSidesChrome draws dotted borders whose sides differ in color,
// width or style, turned and moved: Skia fills each side's dots through
// the polygon its miters cut, their edges cut at the clip's bounds, in
// runs where the clip is antialiased. A few pixels where the turned
// sides meet are off.
func TestDottedSidesChrome(t *testing.T) {
	ximgShots(t, []ximgCase{{"dottedsides", []nearBox{
		{[4]int{230, 59, 232, 61}, 2},
		{[4]int{104, 109, 106, 112}, 10},
		{[4]int{384, 119, 391, 129}, 8},
		{[4]int{112, 144, 114, 147}, 2},
		{[4]int{175, 144, 177, 147}, 3},
	}}})
}

// TestRoundStripesChrome draws rounded double, groove, ridge, inset and
// mixed borders, some translucent. Blink paints a translucent border in a
// layer drawn through the border's rounded clip, the sides in it not
// clipped by it; in a bleed layer, the outer stripe of a double border is
// filled out to its edge and the inner stripe rounded. Skia cuts the
// rounded rectangle each stripe is clipped to at the side's clip's bounds.
func TestRoundStripesChrome(t *testing.T) {
	ximgShots(t, []ximgCase{{"roundstripes", nil}})
}

// TestInsetShadesChrome draws inset, outset, groove and ridge borders of
// dark, mid and very dark colors: Blink darkens the dark sides, and on
// the light ones keeps the color unless its contrast with the darkened
// one is under 1.75, when it lightens it.
func TestInsetShadesChrome(t *testing.T) {
	ximgShots(t, []ximgCase{{"insetshades", nil}})
}

// TestRoundSeamsChrome draws borders of two colors that meet at soft
// miters, rounded and square. Skia cuts each side's antialiased clip
// polygon at the bounds of the clip it cuts, the border's outer edge,
// before it snaps the cut ends to a quarter pixel: that tilts the miter.
func TestRoundSeamsChrome(t *testing.T) {
	ximgShots(t, []ximgCase{{"roundseams", nil}})
}

// TestSVGTilesChrome draws an SVG background with a natural size and no
// viewBox, repeated, spaced, rounded, sized and placed between pixels.
// Blink stretches it to each tile, and Chrome repeats the tile as a
// picture shader: Skia draws it into RGBA pixels of its own, the spaced
// tile rounded up to whole pixels, through its lowp pipeline, and
// samples that at the nearest pixel. Where the tile is rounded, the
// circle stretched across it differs at one edge pixel.
func TestSVGTilesChrome(t *testing.T) {
	ximgShots(t, []ximgCase{{"svgtiles", []nearBox{{[4]int{0, 100, 140, 180}, 1}, {[4]int{140, 100, 270, 180}, 8}}}})
}

// TestTranslucentSidesChrome draws borders of fewer than four sides,
// solid and of one translucent color, which Blink fills as one path, the
// sides' rectangles whole, nonzero: under transforms, where Skia fills
// the path antialiased, and in boxes with an opacity, which cc folds into
// that one draw.
func TestTranslucentSidesChrome(t *testing.T) {
	ximgShots(t, []ximgCase{{"alphasides", nil}, {"alphafold", nil}})
}

// TestXformTextChrome draws text rotated, skewed and scaled: Skia rounds
// the device matrix to 1/1024 for the glyphs, and Skrifa scales the
// outlines it does not hint to 26.6 pixels.
func TestXformTextChrome(t *testing.T) {
	ximgShots(t, []ximgCase{{"xformtext", nil}})
}

// TestXformClipsChrome draws clipped content under transforms. Blink
// clips an SVG <img> to its content box's pixels without antialiasing and
// to its viewport with, an <img>'s background and border to its border
// box, and overflow:hidden content to the padding box, even where those
// cut nothing untransformed. Skia makes the antialiased clip within the
// bounds of the one before, cutting the edges of its path there and of
// each path filled through it at its own, and multiplies the coverages.
// SVG shapes are filled again under the device matrix, rectangles kept
// upright by their area. Xformrrects takes rounded <img>s with a
// background and no border, which Blink fills as the border box's
// rectangle through the box rounded as an antialiased clip: turned,
// scaled, with separate radii and padded, and with an image drawn over
// it, or a border, which Blink draws the background inside instead.
func TestXformClipsChrome(t *testing.T) {
	ximgShots(t, []ximgCase{{"xformclips", nil}, {"xformrrects", nil}})
}

// ximgCase is a page of testdata/ximg, its Chrome screenshot beside it,
// and where it may be off.
type ximgCase struct {
	name string
	near []nearBox
}

// ximgShots checks each page's screenshot, its images testdata/ximg's
// t.png and JPEGs, against Chrome's.
func ximgShots(t *testing.T, cases []ximgCase) {
	files := map[string]string{}
	for _, f := range []string{"t.png", "t.jpg", "w.jpg", "w4.jpg", "w8.jpg", "wf.jpg"} {
		b, err := os.ReadFile("testdata/ximg/" + f)
		if err != nil {
			t.Fatal(err)
		}
		files["/"+f] = string(b)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			page, err := os.ReadFile("testdata/ximg/" + c.name + ".html")
			if err != nil {
				t.Fatal(err)
			}
			res := map[string]string{"/": string(page)}
			maps.Copy(res, files)
			p, srv := newAutomated(t, ContextOptions{Width: 420, Height: 280}, res)
			if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
				t.Fatal(err)
			}
			if d := nearShotBy(t, p, "testdata/ximg/"+c.name+".png", c.near); d != "" {
				t.Error(d)
			}
		})
	}
}

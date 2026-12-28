package page

import (
	"image"
	"image/draw"
	"image/png"
	"os"
	"path"
	"testing"

	"github.com/samyfodil/avrid/internal/refcpu"
)

// TestBgBlendChrome draws backgrounds with background-blend-mode against
// Chrome 143's screenshot of testdata/shapes/bgblend.html: each mode,
// gradients and an image over a color, lists, a mode with no color under
// it, rounded corners, content-box clips, opacity and a transform.
// The boxes in color-dodge, color-burn and the non-separable modes take
// Skia's approximate reciprocal, Chrome's here an Intel CPU's.
func TestBgBlendChrome(t *testing.T) {
	shapesChrome(t, "bgblend", image.Rect(4, 62, 64, 112), image.Rect(72, 62, 132, 112), image.Rect(4, 120, 64, 170),
		image.Rect(72, 120, 132, 170), image.Rect(140, 120, 200, 170))
}

// TestBgBlendRootChrome draws the root's background with blend modes and a
// translucent color, which Blink blends in a layer of their own over the
// canvas's base color, and a translucent box over it.
func TestBgBlendRootChrome(t *testing.T) { shapesChrome(t, "bgblendroot") }

// TestZoomChrome checks CSS zoom against Chrome's pixels: lengths, text,
// borders and shadows scaled by the effective zoom, borders snapped after,
// images and canvases at their natural sizes zoomed, native controls
// sized and painted at the zoom, and a half zoom shrinking them.
func TestZoomChrome(t *testing.T) { shapesChrome(t, "zoom") }

// shapesChrome draws testdata/shapes/name.html, 280 by 180, against
// Chrome 143's screenshot of it, name.png, but for the rectangles rcp
// where the CPU's approximate reciprocal is not Intel's.
func shapesChrome(t *testing.T, name string, rcp ...image.Rectangle) {
	src, err := os.ReadFile("testdata/shapes/" + name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Load(src, Options{Width: 280, Height: 180, MinHeight: 180, BaseURL: "http://x/",
		Resources: func(u string, _ Kind) ([]byte, error) { return os.ReadFile("testdata/shapes/" + path.Base(u)) }})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	f, err := os.Open("testdata/shapes/" + name + ".png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	got := p.Image()
	if !refcpu.IntelRcp() {
		for _, r := range rcp {
			draw.Draw(got, r, want, r.Min, draw.Src)
		}
	}
	if n, at := unlikePixels(got, want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}

// TestContainChrome checks contain: layout and paint against Chrome's
// pixels: either makes a box the containing block of its absolute and
// fixed descendants, a stacking context and a block formatting context,
// paint clips its contents to its padding box, and an inline block with
// layout containment has no baseline of its own.
func TestContainChrome(t *testing.T) { shapesChrome(t, "contain") }

// TestSVGClipShapeChrome checks clip-path basic shapes on SVG elements
// against Chrome's pixels: each shape in its reference box, under the
// element's transform, and a rectangle on whole pixels clipped to as a
// region, as Skia keeps it.
func TestSVGClipShapeChrome(t *testing.T) { shapesChrome(t, "svgclipshape") }

// TestAtomicPositionedChrome checks the absolute descendants of relatively
// positioned inline blocks and buttons against Chrome's pixels: they paint
// after the box's own background, in the stacking context around it.
func TestAtomicPositionedChrome(t *testing.T) { shapesChrome(t, "atomicpos") }

// TestCellAlignChrome checks the vertical alignment of table cells
// against Chrome's pixels: a cell aligns its content's height, not the
// height it is given, and a positioned cell lays out its absolute boxes
// in its row's height, only their static positions moving with its
// content.
func TestCellAlignChrome(t *testing.T) { shapesChrome(t, "cellalign") }

// TestFieldBidiChrome checks text fields whose values the bidi algorithm
// splits into runs of both directions against Chrome's pixels: each run
// is drawn in its direction, the runs in visual order.
func TestFieldBidiChrome(t *testing.T) { shapesChrome(t, "fieldbidi") }

// TestBlockButtonChrome checks the width of block-level buttons against
// Chrome's pixels: in block flow a button of automatic width fits its
// content, where flex, grid and an absolute box's insets stretch it.
func TestBlockButtonChrome(t *testing.T) { shapesChrome(t, "blockbutton") }

// TestSelectWordsChrome checks drop-down selects against Chrome's pixels:
// their width is their widest option's text measured as Blink's
// Font::Width measures it, word by word, so that no kerning pair reaches
// across a space, and their label is clipped to the inner box's content
// box, Blink's control clip.
func TestSelectWordsChrome(t *testing.T) { shapesChrome(t, "selectwords") }

// TestContentWidthChrome checks width, min-width and max-width of
// min-content and max-content against Chrome's pixels: on blocks, inline
// blocks, floats, absolute boxes and flex and grid items, in intrinsic
// sizes too. A word's min-content width is where the text run's positions
// rounded up to a 64th at its ends fall, as Blink's line breaker measures
// it, so words after the first can be a 64th narrower than alone.
func TestContentWidthChrome(t *testing.T) { shapesChrome(t, "contentwidth") }

// TestMinHeightKeywordChrome checks min-height: min-content and
// max-content against Chrome's pixels: on a block, a flex item and a
// border-box block of a smaller height, the content's height wins.
func TestMinHeightKeywordChrome(t *testing.T) { shapesChrome(t, "minheightkw") }

// TestReplacedKeywordChrome checks canvases sized by content size keywords
// against Chrome's pixels: a keyword width takes the height through the
// ratio, unless min-height or max-height is a keyword too, which names
// the height the ratio gives the width.
func TestReplacedKeywordChrome(t *testing.T) { shapesChrome(t, "replacedkw") }

// TestRatioBarsChrome checks boxes with a preferred aspect ratio and
// scroll bars against Chrome's pixels, taken with its scroll bars shown:
// a content-box ratio relates the content box with the bars' room, and a
// box whose overflow is auto shows bars where its content overflows, in
// a page rendered whole too.
func TestRatioBarsChrome(t *testing.T) { shapesChrome(t, "ratiobars") }

// TestAbsCenterChrome checks absolutely positioned boxes that a flex
// container centers at their static position against Chrome's pixels:
// their available width is twice the distance from the center to the
// nearer edge of the containing block, so near an edge they wrap.
func TestAbsCenterChrome(t *testing.T) { shapesChrome(t, "abscenter") }

// TestVAlignSpanChrome checks inline boxes of vertical-align top, bottom,
// text-top, text-bottom and middle, nested and wrapped, against Chrome's
// pixels: each is placed once what it aligns to is measured, top and
// bottom ones in the nearest top or bottom box around them or the line.
func TestVAlignSpanChrome(t *testing.T) { shapesChrome(t, "valignspan") }

// TestGradientNoneChrome checks gradients whose stops have components of
// none against Chrome's pixels: each takes those its neighbors have, one on
// each side, as two stops; and a legacy color with one is interpolated in
// Oklab.
func TestGradientNoneChrome(t *testing.T) {
	shapesChrome(t, "gradnone")
	shapesChrome(t, "gradnone2")
}

// TestGradientLayerLeftChrome checks gradients in boxes whose filters'
// layers reach left of the page against Chrome's pixels: each is dithered
// from the column of the layer's bitmap that Skia draws it at, counted from
// the layer's corner left of the page.
func TestGradientLayerLeftChrome(t *testing.T) { shapesChrome(t, "gradleft") }

// TestSelectMultipleChrome lays out a select multiple of size 1, which
// Chrome 143 shows as a drop-down: with the text of its one selected
// option, or how many are selected, as wide as either may be.
func TestSelectMultipleChrome(t *testing.T) { shapesChrome(t, "selectmulti") }

// TestControlStyledChrome checks which declarations of the page take a
// control's native look away against Chrome's pixels: any of background,
// border or border-radius but background-repeat, unless it reverts, even
// to the value the native look has; and a menu list without it is gray
// unless the page set its background color, white included.
func TestControlStyledChrome(t *testing.T) { shapesChrome(t, "controlstyled") }

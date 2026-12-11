// Package compose draws a frame from layers of pixels, as a compositor
// does, on the CPU. A GPU compositor draws the same layers to the same
// pixels.
package compose

import (
	"image"

	"github.com/samyfodil/avrid/kern"
)

// BandRows is how many rows a band of a layer's Bands versions holds.
const BandRows = 32

// Layer is what a frame shows of a W×H image of RGBA pixels, Pix, whose
// rows are Stride bytes apart: its part Src, with Src.Min at At in the
// frame. An Over layer's pixels are premultiplied and laid over what is
// under them as Skia restores a layer; any other is copied as it is. With
// no Pix, the layer is Src filled with Color, opaque RGBA, r in the low
// byte.
type Layer struct {
	Pix    []byte
	Stride int
	W, H   int
	Src    image.Rectangle
	At     image.Point
	Over   bool
	Color  uint32
	// Fade, if not 0, is the opacity an Over layer is drawn with, as
	// Chrome draws a layer it composites onto what is under it: as Skia
	// restores a saved layer (see kern.RestoreSaved).
	Fade uint8
	// Surface says Chrome draws the layer, with Fade, as it draws a
	// surface of layers of its own (see kern.RestoreSurface).
	Surface bool
	// ID names the layer from frame to frame, for a compositor that keeps
	// its pixels, and Bands are versions of its bands of BandRows rows: a
	// band whose version is not 0 and has not changed holds the pixels it
	// did. Without Bands every band may have changed.
	ID    uint64
	Bands []uint64
	// Place, for a layer that moves otherwise than the page as it
	// scrolls, as a box sticky in its viewport does, is its Src and At
	// with the page scrolled d pixels further, false if it is out of
	// view.
	Place func(d int) (src image.Rectangle, at image.Point, ok bool)
	// Backdrop, if not nil, is filtered from what is under the layer
	// before it is drawn.
	Backdrop *Backdrop
}

// Draw draws layers in turn into dst, each where it lands within dst.
func Draw(dst *image.RGBA, layers []Layer) {
	for i := range layers {
		l := &layers[i]
		src := l.Src
		if l.Pix != nil {
			src = src.Intersect(image.Rect(0, 0, l.W, l.H))
		}
		r := src.Sub(l.Src.Min).Add(l.At).Intersect(dst.Rect)
		if r.Empty() {
			continue
		}
		if l.Backdrop != nil {
			filterBackdrop(dst, l, r)
		}
		// Where r.Min is in the layer.
		sx, sy := r.Min.X-l.At.X+l.Src.Min.X, r.Min.Y-l.At.Y+l.Src.Min.Y
		n := 4 * r.Dx()
		for y := r.Min.Y; y < r.Max.Y; y++ {
			row := dst.Pix[dst.PixOffset(r.Min.X, y):][:n]
			switch {
			case l.Pix == nil:
				fill(row, l.Color)
			case l.Over && l.Surface && l.Fade != 0 && l.Fade != 255:
				o := (sy+y-r.Min.Y)*l.Stride + 4*sx
				kern.RestoreSurface(row, l.Pix[o:o+n], uint32(l.Fade))
			case l.Over && l.Fade != 0 && l.Fade != 255:
				o := (sy+y-r.Min.Y)*l.Stride + 4*sx
				kern.RestoreSaved(row, l.Pix[o:o+n], uint32(l.Fade))
			case l.Over:
				o := (sy+y-r.Min.Y)*l.Stride + 4*sx
				kern.RestoreLayer(row, l.Pix[o:o+n], 255)
			default:
				o := (sy+y-r.Min.Y)*l.Stride + 4*sx
				copy(row, l.Pix[o:o+n])
			}
		}
	}
}

func fill(row []byte, c uint32) {
	if len(row) < 4 {
		return
	}
	row[0], row[1], row[2], row[3] = byte(c), byte(c>>8), byte(c>>16), byte(c>>24)
	for n := 4; n < len(row); n *= 2 {
		copy(row[n:], row[:n])
	}
}

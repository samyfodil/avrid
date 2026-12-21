// Package canvas draws the canvas 2D context: paths, text, images,
// gradients and patterns, through transforms, clips, shadows and
// composite operations, into a bitmap in page memory, rasterized by scan
// as Chrome's Skia rasterizes them.
package canvas

import (
	"sync/atomic"
	"unsafe"

	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
)

// Limits on a canvas: a side, and the pixels in all, past which it has no
// bitmap, as Chrome's has none past its own.
const (
	maxSide = 32767
	maxArea = 1 << 26
)

// Surface is a canvas's bitmap in page memory, in an arena of its own:
// premultiplied RGBA laid out as a layout.Image, W×H with one more column
// and row, which Image fills before layout draws it, and the A8 buffers
// drawing rasterizes coverage into.
type Surface struct {
	W, H  int
	a     pagemem.Arena
	img   pagemem.Ref
	pix   pagemem.Ref
	cover pagemem.Ref
	over  pagemem.Ref
	base  pagemem.Mark
	// Changed is set when the bitmap changes, for the page to render.
	Changed bool
	// Draws counts what was drawn on the bitmap, for the tracks that
	// capture it to see it change.
	Draws uint32
	// Unclamped is set while the bitmap has colors above their alpha (see
	// layout.Image).
	Unclamped bool
	// Opaque is set for a context made with alpha: false: its bitmap is
	// opaque black where nothing is drawn, and stays opaque.
	Opaque bool
}

// Drew notes something was drawn on the bitmap.
func (s *Surface) Drew() {
	s.Changed = true
	s.Draws++
}

// NewSurface makes a w×h transparent surface in mem.
func NewSurface(mem *pagemem.Memory, w, h int) *Surface {
	s := &Surface{}
	s.a.Init(mem)
	s.Resize(w, h)
	return s
}

// Resize makes the bitmap w×h and transparent, or none if that is too
// large or empty. A bitmap of that size already is cleared where it is,
// for a display list drawing it to keep drawing it.
func (s *Surface) Resize(w, h int) {
	s.Changed = true
	if s.img != 0 && w == s.W && h == s.H {
		s.a.Release(s.base)
		clear(s.Pix())
		clear(s.mask(s.cover))
		clear(s.mask(s.over))
		s.opaque()
		return
	}
	s.a.Reset()
	s.img, s.pix, s.cover, s.over = 0, 0, 0, 0
	s.W, s.H = 0, 0
	if w <= 0 || h <= 0 || w > maxSide || h > maxSide || w*h > maxArea {
		s.base = s.a.Mark()
		return
	}
	need := uint64(4*(w+1)*(h+1)) + 2*uint64(w*h) + 1<<16
	if _, largest := s.a.Memory().Room(); largest < need {
		s.base = s.a.Mark()
		return
	}
	s.W, s.H = w, h
	s.pix = s.a.Alloc(uint32(4*(w+1)*(h+1)), 16)
	s.cover = s.a.Alloc(uint32(w*h), 16)
	s.over = s.a.Alloc(uint32(w*h), 16)
	s.img = s.a.Alloc(uint32(unsafe.Sizeof(layout.Image{})), 8)
	*(*layout.Image)(s.a.Memory().Ptr(s.img)) = layout.Image{Pix: s.pix, W: uint32(w), H: uint32(h)}
	s.base = s.a.Mark()
	s.opaque()
}

// Clear makes the bitmap transparent, leaving what the context's state
// holds in the surface's arena, as an OffscreenCanvas's bitmap is cleared
// once transferred.
func (s *Surface) Clear() {
	s.Changed, s.Unclamped = true, false
	clear(s.Pix())
	s.opaque()
}

// SetOpaque makes the surface Opaque, its bitmap opaque black.
func (s *Surface) SetOpaque() {
	s.Opaque = true
	clear(s.Pix())
	s.opaque()
}

// opaque makes the alpha of every pixel of an Opaque surface 255, as
// Skia keeps an opaque surface's.
func (s *Surface) opaque() {
	if !s.Opaque {
		return
	}
	s.Changed = true
	p, st := s.Pix(), s.Stride()
	for y := range s.H {
		row := p[y*st : y*st+4*s.W]
		for x := 3; x < len(row); x += 4 {
			row[x] = 255
		}
	}
}

// CopyFrom makes the bitmap src's, which is as large.
func (s *Surface) CopyFrom(src *Surface) {
	if s.W != src.W || s.H != src.H {
		return
	}
	s.Changed, s.Unclamped = true, src.Unclamped
	copy(s.Pix(), src.Pix())
}

// Close gives the surface's memory back.
func (s *Surface) Close() {
	s.a.Reset()
	s.W, s.H, s.img, s.pix = 0, 0, 0, 0
}

// Stride is the bytes between rows of Pix.
func (s *Surface) Stride() int { return 4 * (s.W + 1) }

// Pix is the bitmap, W×H at Stride, and its extra column and row.
func (s *Surface) Pix() []byte {
	if s.pix == 0 {
		return nil
	}
	return s.a.Memory().Slice(s.pix, uint32(s.Stride()*(s.H+1)))
}

func (s *Surface) mask(r pagemem.Ref) []byte {
	if r == 0 {
		return nil
	}
	return s.a.Memory().Slice(r, uint32(s.W*s.H))
}

// vers numbers the versions of all surfaces' bitmaps.
var vers atomic.Uint32

// Image is the bitmap as a layout.Image in page memory, its edge column
// and row brought up to date and, if it Changed, a new version, or 0 if
// the canvas has none.
func (s *Surface) Image() pagemem.Ref {
	if s.img == 0 {
		return 0
	}
	im := (*layout.Image)(s.a.Memory().Ptr(s.img))
	im.Unclamped = s.Unclamped
	if s.Changed || im.Ver == 0 {
		im.Ver = vers.Add(1)
		if im.Ver == 0 {
			im.Ver = vers.Add(1)
		}
	}
	p, st := s.Pix(), s.Stride()
	for y := 0; y < s.H; y++ {
		copy(p[y*st+4*s.W:y*st+4*s.W+4], p[y*st+4*(s.W-1):])
	}
	copy(p[s.H*st:s.H*st+st], p[(s.H-1)*st:])
	return s.img
}

// temp allocates n zeroed bytes until the matching release.
func (s *Surface) temp(n int) (pagemem.Mark, []byte) {
	m := s.a.Mark()
	if n <= 0 {
		return m, nil
	}
	r := s.a.Alloc(uint32(n), 16)
	return m, s.a.Memory().Slice(r, uint32(n))
}

func (s *Surface) release(m pagemem.Mark) { s.a.Release(m) }

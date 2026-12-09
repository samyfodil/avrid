package compose

import (
	"image"
	"sync"
	"unsafe"

	"github.com/samyfodil/avrid/kern"
)

// Backdrop is what a layer filters of what is drawn under it before it is
// drawn, as Chrome draws the backdrop of a box with a backdrop-filter
// whose layer it is: the frame's pixels under Rect, part of the layer's,
// where the layer shows, filtered by Ops in turn, reading past its edges
// as if they were mirrors, then laid back through Mask, the coverage of
// the box, a byte for each pixel of Rect, at opacity Alpha.
type Backdrop struct {
	Rect  image.Rectangle
	Mask  []byte
	Alpha uint8
	Ops   []FilterOp
}

// FilterOp is a blur, Skia's of box size Box, from 2 to kern.GaussMax-1,
// or, if Box is 0, color matrix M (see kern.ColorMatrix). A Backdrop
// blurs once at most.
type FilterOp struct {
	Box int
	M   [20]int32
}

// Margin is how far past its edges the backdrop's filters read.
func (b *Backdrop) Margin() int {
	for _, op := range b.Ops {
		if op.Box >= 2 {
			border, _, _ := kern.GaussParams(op.Box)
			return border
		}
	}
	return 0
}

// FrameRect is the part of frame rectangle r, where the layer is drawn,
// that its backdrop filters.
func (l *Layer) FrameRect(r image.Rectangle) image.Rectangle {
	return l.Backdrop.Rect.Sub(l.Src.Min).Add(l.At).Intersect(r)
}

var backdropBufs sync.Pool

// filterBackdrop filters what dst holds under the layer's backdrop, the
// layer drawn in r.
func filterBackdrop(dst *image.RGBA, l *Layer, r image.Rectangle) {
	b := l.Backdrop
	fr := l.FrameRect(r)
	if fr.Empty() || len(b.Mask) < b.Rect.Dx()*b.Rect.Dy() {
		return
	}
	bw, bh, m := fr.Dx(), fr.Dy(), b.Margin()
	lw, lh := bw+2*m, bh+2*m
	ls := 4 * lw
	need := 2*ls*lh + 4*3*kern.GaussMax*32
	bp, _ := backdropBufs.Get().(*[]byte)
	if bp == nil || cap(*bp) < need {
		bp = new([]byte)
		*bp = make([]byte, need)
	}
	defer backdropBufs.Put(bp)
	buf := (*bp)[:need]
	pix, tmp := buf[:ls*lh], buf[ls*lh:2*ls*lh]
	for y := range bh {
		copy(pix[(y+m)*ls+4*m:][:4*bw], dst.Pix[dst.PixOffset(fr.Min.X, fr.Min.Y+y):])
	}
	mirrorMargins(pix, lw, bw, bh, m)
	for _, op := range b.Ops {
		if op.Box == 0 {
			kern.ColorMatrix(pix, &op.M)
			continue
		}
		if op.Box < 2 {
			continue
		}
		border, factor, half := kern.GaussParams(op.Box)
		ring := u32s(buf[2*ls*lh:], 3*op.Box*32)
		for y := range lh {
			kern.GaussLines(tmp[y*ls:(y+1)*ls], pix[y*ls:(y+1)*ls], lw, 4, 4, op.Box, border, factor, half, ring)
		}
		for x := 0; x < ls; x += 32 {
			kern.GaussLines(pix[x:], tmp[x:], lh, ls, min(32, ls-x), op.Box, border, factor, half, ring)
		}
	}
	mw := b.Rect.Dx()
	mx, my := fr.Min.X-(b.Rect.Min.X-l.Src.Min.X+l.At.X), fr.Min.Y-(b.Rect.Min.Y-l.Src.Min.Y+l.At.Y)
	for y := range bh {
		s := pix[(y+m)*ls+4*m:][:4*bw]
		cov := b.Mask[(my+y)*mw+mx:][:bw]
		lo, hi := bw, 0
		for i, v := range cov {
			switch {
			case v == 0:
				clear(s[4*i : 4*i+4])
			case v < 255:
				p := s[4*i : 4*i+4]
				for k := range p {
					p[k] = byte((uint32(p[k])*uint32(v) + 127) / 255)
				}
			}
			if v != 0 {
				lo, hi = min(lo, i), i+1
			}
		}
		if lo < hi {
			o := dst.PixOffset(fr.Min.X, fr.Min.Y+y)
			kern.Composite(dst.Pix[o+4*lo:o+4*hi], s[4*lo:4*hi], uint32(b.Alpha))
		}
	}
}

// mirrorMargins fills the margins m wide around the bw×bh middle of pix,
// lw wide, by mirroring the middle at its edges.
func mirrorMargins(pix []byte, lw, bw, bh, m int) {
	ls := 4 * lw
	for y := m; y < m+bh; y++ {
		row := pix[y*ls : (y+1)*ls]
		for x := range m {
			sx := m + mirror(x-m, bw)
			copy(row[4*x:4*x+4], row[4*sx:4*sx+4])
			sx = m + mirror(bw+x, bw)
			copy(row[4*(m+bw+x):4*(m+bw+x)+4], row[4*sx:4*sx+4])
		}
	}
	for y := range m {
		copy(pix[y*ls:(y+1)*ls], pix[(m+mirror(y-m, bh))*ls:])
		copy(pix[(m+bh+y)*ls:(m+bh+y+1)*ls], pix[(m+mirror(bh+y, bh))*ls:])
	}
}

// mirror maps i onto [0, n), reflecting at the edges, which repeat.
func mirror(i, n int) int {
	i %= 2 * n
	if i < 0 {
		i += 2 * n
	}
	if i >= n {
		i = 2*n - 1 - i
	}
	return i
}

func u32s(b []byte, n int) []uint32 {
	return unsafe.Slice((*uint32)(unsafe.Pointer(unsafe.SliceData(b))), n)
}

package paint

import (
	"math"

	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
)

// phi is the standard normal distribution function, from the erf
// approximation of Abramowitz and Stegun 7.1.27 (error under 5e-4).
func phi(z float32) float32 {
	if z >= 4 {
		return 1
	}
	if z <= -4 {
		return 0
	}
	x := z * 0.70710678
	neg := x < 0
	if neg {
		x = -x
	}
	t := 1 + mul32(x, 0.278393+mul32(x, 0.230389+mul32(x, 0.000972+mul32(x, 0.078108))))
	t *= t
	e := 1 - 1/(t*t)
	if neg {
		e = -e
	}
	return 0.5 + 0.5*e
}

// quantiles split the normal distribution into eight equally likely
// parts: a blurred row of a rounded rectangle is the mean of the rows at
// these offsets, in standard deviations.
var quantiles = [8]float32{-1.5341, -0.8871, -0.4888, -0.1573, 0.1573, 0.4888, 0.8871, 1.5341}

// cover writes the coverage of the pixels x0..x1 of row y by q, 0 to 255,
// to acc: one sample row where no corner crosses it, else four.
func cover(q *rrect, y float32, x0, x1 int, acc []uint16) {
	clear(acc)
	steps, weight := 4, float32(64)
	if q.straight(y) {
		steps, weight = 1, 255
	}
	for s := range steps {
		l, r, ok := q.span(y + (float32(s)+0.5)/float32(steps))
		if !ok {
			continue
		}
		a, b := max(l, float32(x0)), min(r, float32(x1))
		if b <= a {
			continue
		}
		ia, ib := int(a), int(b)
		if ia == ib {
			acc[ia-x0] += uint16(weight * (b - a))
			continue
		}
		acc[ia-x0] += uint16(weight * (float32(ia+1) - a))
		for i := ia + 1; i < ib; i++ {
			acc[i-x0] += uint16(weight)
		}
		if ib < x1 {
			acc[ib-x0] += uint16(weight * (b - float32(ib)))
		}
	}
}

// blur writes to cov the coverage of the pixels x0..x1 of row y by q
// blurred with standard deviation sigma, for the pixels whose skip (if not
// nil) is below 255; the rest are left alone. Where the blur is
// separable, a row is the blurred columns, which prof holds once *have,
// scaled by the row's.
func blur(q *rrect, sigma, y float32, x0, x1 int, cov []float32, skip []uint16, prof []float32, have *bool) {
	fy := y + 0.5
	k := 1 / sigma
	reach := mul32(3, sigma)
	if fy+reach <= q.y0 || fy-reach >= q.y1 {
		clear(cov[:x1-x0])
		return
	}
	top := max(q.r[0][1], q.r[1][1])
	bottom := max(q.r[2][1], q.r[3][1])
	if top == 0 && bottom == 0 || fy-reach >= q.y0+top && fy+reach <= q.y1-bottom {
		// No sample row crosses a corner: the blur is separable.
		ky := phi((fy-q.y0)*k) - phi((fy-q.y1)*k)
		prof = prof[:x1-x0]
		if !*have {
			for i := range prof {
				fx := float32(x0+i) + 0.5
				prof[i] = phi((fx-q.x0)*k) - phi((fx-q.x1)*k)
			}
			*have = true
		}
		for i, p := range prof {
			if skip == nil || skip[i] < 255 {
				cov[i] = ky * p
			}
		}
		return
	}
	var ls, rs [len(quantiles)]float32
	var ok [len(quantiles)]bool
	for s, d := range quantiles {
		ls[s], rs[s], ok[s] = q.span(fy + mul32(d, sigma))
	}
	for i := range cov[:x1-x0] {
		if skip != nil && skip[i] >= 255 {
			continue
		}
		fx := float32(x0+i) + 0.5
		var v float32
		for s := range quantiles {
			if ok[s] {
				v += phi((fx-ls[s])*k) - phi((fx-rs[s])*k)
			}
		}
		cov[i] = v / float32(len(quantiles))
	}
}

// ninePatch maps p, a pixel of a nine-patch's box of n pixels, to its
// pixel of the w pixels of the mask that repeats pixel c, -1 if p is
// outside; stretch reports that p is in the repeated part.
func ninePatch(p, n, w, c int) (i int, stretch bool) {
	switch {
	case p < 0 || p >= n:
		return -1, false
	case c < 0 || p < c:
		return p, false
	case p >= n-(w-c-1):
		return p - (n - w), false
	}
	return c, true
}

// shadowMask writes to cov the coverage of the pixels x0..x1 of row y by b's
// Mask, laid over MBox moved by (ox, oy).
func shadowMask(b *layout.BoxShadow, m []byte, ox, oy, y, x0, x1 int, cov []float32) {
	mw, mx, my := int(b.MW), ox+int(b.MBox[0]), oy+int(b.MBox[1])
	row, sy := ninePatch(y-my, int(b.MBox[3]-b.MBox[1]), int(b.MH), int(b.CY))
	if row < 0 {
		clear(cov[:x1-x0])
		return
	}
	n := int(b.MBox[2] - b.MBox[0])
	for i := range cov[:x1-x0] {
		col, sx := ninePatch(x0+i-mx, n, mw, int(b.CX))
		switch {
		case col < 0:
			cov[i] = 0
		case sx && sy:
			cov[i] = 1
		default:
			cov[i] = float32(m[row*mw+col]) / 255
		}
	}
}

// clipTiles writes to acc, the clip coverage of the pixels from x0 on row
// y, b's Tiles where its clip's corners cross the row.
func clipTiles(b *layout.BoxShadow, mem *pagemem.Memory, ox, oy, y, x0 int, acc []uint16) {
	box := [4]int{ox + int(b.Clip[0]), oy + int(b.Clip[1]), ox + int(b.Clip[2]), oy + int(b.Clip[3])}
	cornerTiles(b.Tiles, &b.TW, &b.TH, box, mem, y, x0, acc)
}

// cornerTiles writes to acc the coverage of the pixels from x0 on row y
// of the tiles at off, tw[i]×th[i] in corner i of box, where they cross
// the row.
func cornerTiles(off pagemem.Ref, tws, ths *[4]int32, box [4]int, mem *pagemem.Memory, y, x0 int, acc []uint16) {
	for i := range 4 {
		tw, th := int(tws[i]), int(ths[i])
		if tw == 0 {
			continue
		}
		tx, ty := box[0], box[1]
		if i == 1 || i == 2 {
			tx = box[2] - tw
		}
		if i >= 2 {
			ty = box[3] - th
		}
		if y >= ty && y < ty+th {
			a, e := max(tx, x0), min(tx+tw, x0+len(acc))
			for x, v := range mem.Slice(off+uint32((y-ty)*tw+a-tx), uint32(max(e-a, 0))) {
				acc[a-x0+x] = uint16(v)
			}
		}
		off += uint32(tw * th)
	}
}

// The factors kern.CoverMask multiplies for a shadow's mask from its clip
// coverage a and shadow coverage c: (255-a)*c outside the box, a*(1-c)
// inside it, a*c inside it through a mask.
var (
	outerMask   = [4]float32{255, -1, 0, 1}
	insetMask   = [4]float32{0, 1, 1, -1}
	insetMasked = [4]float32{0, 1, 0, 1}
)

// shadow draws a CmdShadow's rows r0..r1, columns x0..x1. acc holds a
// row's clip coverage, cov the shadow's and mask the result; prof is
// scratch for the blur.
func shadow(c *layout.Cmd, b *layout.BoxShadow, mem *pagemem.Memory, dst []byte, stride, y0, x0, x1, r0, r1 int, acc []uint16, mask []byte, cov, prof []float32) {
	ox, oy := float32(c.X), float32(c.Y)
	box := rrect{ox + b.Box[0], oy + b.Box[1], ox + b.Box[2], oy + b.Box[3], b.R}
	clip := rrect{ox + b.Clip[0], oy + b.Clip[1], ox + b.Clip[2], oy + b.Clip[3], b.CR}
	empty := box.x1 <= box.x0 || box.y1 <= box.y0
	n := x1 - x0
	acc, mask, cov = acc[:n], mask[:n], cov[:n]
	var m []byte
	if b.Mask != 0 {
		m = mem.Slice(b.Mask, uint32(b.MW)*uint32(b.MH))
	}
	mode := &outerMask
	if b.Inset != 0 && b.Mask != 0 {
		mode = &insetMasked
	} else if b.Inset != 0 {
		mode = &insetMask
	}
	have := false
	// A sharp outer shadow is its rectangle drawn clipped out of the box.
	sharp := !empty && b.Sigma < 0.25 && b.Inset == 0
	for y := r0; y < r1; y++ {
		fy := float32(y)
		switch {
		case empty:
			clear(cov)
		case b.Sigma < 0.25:
			cover(&box, fy, x0, x1, acc)
			if b.BTiles != 0 {
				pb := [4]int{int(c.X) + int(math.Floor(float64(b.Box[0]))), int(c.Y) + int(math.Floor(float64(b.Box[1]))), int(c.X) + int(math.Ceil(float64(b.Box[2]))), int(c.Y) + int(math.Ceil(float64(b.Box[3])))}
				cornerTiles(b.BTiles, &b.BW, &b.BH, pb, mem, y, x0, acc)
			}
			for i, v := range acc {
				cov[i] = float32(min(v, 255)) / 255
				mask[i] = byte(min(v, 255))
			}
		case b.Mask != 0:
			shadowMask(b, m, int(c.X), int(c.Y), y, x0, x1, cov)
		}
		cover(&clip, fy, x0, x1, acc)
		if b.Tiles != 0 {
			clipTiles(b, mem, int(c.X), int(c.Y), y, x0, acc)
		}
		if !empty && b.Sigma >= 0.25 && b.Mask == 0 {
			skip := acc
			if b.Inset != 0 {
				skip = nil
			}
			blur(&box, b.Sigma, fy, x0, x1, cov, skip, prof, &have)
		}
		if sharp {
			// Skia's clip blitter merges the clip's coverage into the
			// rectangle's before the legacy blitter lays the color over.
			lo, hi := n, 0
			for i, a := range acc {
				v := byte(mulDiv255Round(uint32(mask[i]), 255-uint32(min(a, 255))))
				mask[i] = v
				if v != 0 {
					lo, hi = min(lo, i), i+1
				}
			}
			if lo < hi {
				kern.BlitMask(dst[(y-y0)*stride+4*(x0+lo):(y-y0)*stride+4*(x0+hi)], mask[lo:hi], nil, c.Color)
			}
			continue
		}
		if lo, hi := kern.CoverMask(mask, acc, cov, mode); lo < hi {
			row := dst[(y-y0)*stride+4*x0 : (y-y0)*stride+4*x1]
			kern.BlendMask(row[4*lo:4*hi], mask[lo:hi], c.Color)
		}
	}
}

package paint

import (
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
)

// tiled draws rows r0..r1, columns x0..x1 of the pattern layer xf: each
// pixel center, mapped into the tile, samples it bilinearly as if it
// repeated in every direction, through the shape's coverage, or LCD
// coverage, blitted as Skia blits LCD text with a shader. rgba is scratch
// for a row.
func tiled(xf *layout.Xform, mem *pagemem.Memory, dst []byte, stride, y0, x0, x1, r0, r1 int, rgba []byte) {
	pt := (*layout.Pattern)(mem.Ptr(xf.Pattern))
	lw, lh, tw, th := int(xf.W), int(xf.H), int(pt.TW), int(pt.TH)
	if tw < 1 || th < 1 || lw < tw+2 || lh < th+2 {
		return
	}
	pix := mem.Slice(xf.Buf, uint32(4*lw*lh))
	var cov []byte
	px := 1
	if pt.LCD {
		px = 3
	}
	if pt.Cov != 0 {
		cov = mem.Slice(pt.Cov, uint32(px*int(pt.W*pt.H)))
	}
	lo, hi := max(x0, int(pt.X)), min(x1, int(pt.X+pt.W))
	if lo >= hi {
		return
	}
	m := &pt.Map
	pu, pv := tw<<16, th<<16
	du, dv := wrapMod(fixed(float64(m[0])), pu), wrapMod(fixed(float64(m[1])), pv)
	cx := float64(lo) + 0.5
	for y := max(r0, int(pt.Y)); y < min(r1, int(pt.Y+pt.H)); y++ {
		cy := float64(y) + 0.5
		u := wrapMod(fixed(mul64(float64(m[0]), cx)+mul64(float64(m[2]), cy)+float64(m[4])-0.5), pu)
		v := wrapMod(fixed(mul64(float64(m[1]), cx)+mul64(float64(m[3]), cy)+float64(m[5])-0.5), pv)
		var crow []byte
		if cov != nil {
			crow = cov[px*((y-int(pt.Y))*int(pt.W)+lo-int(pt.X)):][:px*(hi-lo)]
		}
		row := rgba[:4*(hi-lo)]
		for i := range hi - lo {
			c := byte(255)
			if crow != nil {
				c = crow[i]
				if pt.LCD {
					c = 255
					if crow[3*i]|crow[3*i+1]|crow[3*i+2] == 0 {
						c = 0
					}
				}
			}
			o := row[4*i : 4*i+4 : 4*i+4]
			if c == 0 {
				o[0], o[1], o[2], o[3] = 0, 0, 0, 0
			} else {
				iu, iv := u>>16, v>>16
				fu, fv := uint32(u>>8)&255, uint32(v>>8)&255
				iu1, iv1 := iu+1, iv+1
				if iu1 == tw {
					iu1 = 0
				}
				if iv1 == th {
					iv1 = 0
				}
				r0, r1 := 4*((iv+1)*lw+1), 4*((iv1+1)*lw+1)
				a, b := pix[r0+4*iu:r0+4*iu+4], pix[r0+4*iu1:r0+4*iu1+4]
				e, f := pix[r1+4*iu:r1+4*iu+4], pix[r1+4*iu1:r1+4*iu1+4]
				for k := range 4 {
					top := uint32(a[k])*(256-fu) + uint32(b[k])*fu
					bot := uint32(e[k])*(256-fu) + uint32(f[k])*fu
					s := (top*(256-fv) + bot*fv + 1<<15) >> 16
					if c != 255 {
						s = (s*uint32(c) + 127) / 255
					}
					o[k] = byte(s)
				}
			}
			u += du
			if u >= pu {
				u -= pu
			}
			v += dv
			if v >= pv {
				v -= pv
			}
		}
		d := (y-y0)*stride + 4*lo
		if pt.LCD && crow != nil {
			if a := xf.Alpha & 0xff; a != 255 {
				for k, v := range row {
					row[k] = byte((uint32(v)*a + 127) / 255)
				}
			}
			kern.LerpLCD(dst[d:d+4*(hi-lo)], row, crow, &shaderLCDGamma)
			continue
		}
		kern.Composite(dst[d:d+4*(hi-lo)], row, xf.Alpha)
	}
}

// wrapMod is v modulo period p, in [0, p).
func wrapMod(v, p int) int {
	v %= p
	if v < 0 {
		v += p
	}
	return v
}

// shaderLCDGamma is the coverage correction Skia gives LCD text painted
// with a shader that names no color of its own, whose luminance it takes
// as that of 0x7F807F, for red, green and blue.
var shaderLCDGamma = [3]*[256]uint8{&font.MaskGamma[0x7f>>5], &font.MaskGamma[0x80>>5], &font.MaskGamma[0x7f>>5]}

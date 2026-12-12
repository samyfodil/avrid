package paint

import (
	"math"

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
	if pt.Nearest {
		nearestTiled(xf, pt, pix, cov, dst, stride, y0, lo, hi, r0, r1, rgba)
		return
	}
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

// nearestTiled is tiled for a pattern sampled at the nearest pixel, as
// Skia's raster pipeline samples a repeating image: each pixel center
// mapped by Map's scale and translation, wrapped into the tile, and
// rounded down, an exact integer to the pixel before it.
func nearestTiled(xf *layout.Xform, pt *layout.Pattern, pix, cov, dst []byte, stride, y0, lo, hi, r0, r1 int, rgba []byte) {
	lw, tw, th := int(xf.W), int(pt.TW), int(pt.TH)
	m := &pt.Map
	fw, fh := float32(tw), float32(th)
	iw, ih := 1/fw, 1/fh
	for y := max(r0, int(pt.Y)); y < min(r1, int(pt.Y+pt.H)); y++ {
		iv := nearestIndex(wrapTile(fmaf(float32(y)+0.5, m[3], m[5]), fh, ih), fh)
		var crow []byte
		if cov != nil {
			crow = cov[(y-int(pt.Y))*int(pt.W)+lo-int(pt.X):][:hi-lo]
		}
		src := pix[4*((iv+1)*lw+1):][:4*tw]
		row := rgba[:4*(hi-lo)]
		for i := range hi - lo {
			iu := nearestIndex(wrapTile(fmaf(float32(lo+i)+0.5, m[0], m[4]), fw, iw), fw)
			o, s := row[4*i:4*i+4:4*i+4], src[4*iu:4*iu+4:4*iu+4]
			c := uint32(255)
			if crow != nil {
				c = uint32(crow[i])
			}
			for k := range 4 {
				if c == 255 {
					o[k] = s[k]
				} else {
					o[k] = byte((uint32(s[k])*c + 127) / 255)
				}
			}
		}
		d := (y-y0)*stride + 4*lo
		kern.Composite(dst[d:d+4*(hi-lo)], row, xf.Alpha)
	}
}

// fmaf is a·b+c rounded once, as Skia's mad.
func fmaf(a, b, c float32) float32 {
	return float32(math.FMA(float64(a), float64(b), float64(c)))
}

// wrapTile is Skia's exclusive_repeat: v wrapped into [0, w).
func wrapTile(v, w, inv float32) float32 {
	f := float32(math.Floor(float64(v * inv)))
	return v - float32(f*w)
}

// nearestIndex is the pixel Skia's gather takes for coordinate v in a
// span w pixels long: v clamped inside it, and an exact integer rounded
// down to the pixel before.
func nearestIndex(v, w float32) int {
	v = min(max(v, 0x1p-126), math.Float32frombits(math.Float32bits(w)-1))
	return int(math.Float32frombits(math.Float32bits(v) - 1))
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

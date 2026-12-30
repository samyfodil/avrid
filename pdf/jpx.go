package pdf

import (
	"math/bits"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/pdf/internal/jpx"
)

// What PDFium does with a decoded JPX image (JpxDecodeAction in
// jpx_decode_conversion.cpp).
const (
	jpxNothing = iota // the PDF's color space reads the samples
	jpxGray
	jpxIndexed
	jpxRGB
	jpxCMYK
	jpxARGB // RGB and an alpha channel
)

// stockSpace is 'g', 'r' or 'k' when o names DeviceGray, DeviceRGB or
// DeviceCMYK itself, directly or through the ColorSpace resources: what
// PDFium compares with its stock color spaces.
func (d *Document) stockSpace(o Object, res Dict) byte {
	for range 4 {
		n, ok := d.resolve(o).(Name)
		if !ok {
			return 0
		}
		switch n {
		case "DeviceGray", "G":
			return 'g'
		case "DeviceRGB", "RGB":
			return 'r'
		case "DeviceCMYK", "CMYK":
			return 'k'
		}
		cs, _ := d.resolve(res["ColorSpace"]).(Dict)
		if o, ok = cs[n]; !ok {
			return 0
		}
	}
	return 0
}

// decodeJPX decodes a JPXDecode image of w×h samples into premultiplied
// RGBA, as PDFium's CPDF_DIB::LoadJpxBitmap and CJPX_Decoder decode and
// convert it (ISO 32000-2 §7.4.9, §8.9.5.3). It reports whether the
// image's alpha came from the JPX itself (SMaskInData 1), which then
// stands for its soft mask.
//
// An image (not a mask, depth 0) larger than the device is decoded with
// resolutions dropped, as PDFium asks OpenJPEG to: one for each halving
// that keeps it at least the device's size (CPDF_DIB::StartLoadDIBBase,
// given the render device's size by CPDF_ImageRenderer).
func (r *renderer) decodeJPX(dict Dict, data []byte, res Dict, w, h, depth int) (pix []byte, pw, ph int, inData, ok bool) {
	d := r.d
	reduce := 0
	if s := r.c.Surface(); depth == 0 && s.W > 0 && s.H > 0 {
		reduce = bits.Len(uint(max(1, min(w/s.W, h/s.H)))) - 1
		w >>= reduce
		h >>= reduce
		if w <= 0 || h <= 0 {
			return nil, 0, 0, false, false
		}
	}
	var cs *colorSpace
	var stock byte
	if _, has := dict["ColorSpace"]; has {
		cs = d.colorSpace(dict["ColorSpace"], res, 0)
		stock = d.stockSpace(dict["ColorSpace"], res)
	}
	a := r.scratch
	ref := a.Alloc(uint32(4*w*h), 8)
	pix = a.Memory().Slice(ref, uint32(4*w*h))
	// The JPX's samples are gone once its pixels are made.
	mark := a.Mark()
	defer a.Release(mark)
	img, err := jpx.Decode(data, jpx.Options{
		MaxSamples:    maxImagePixels,
		Alloc:         func(n int) []int32 { v := pagemem.MakeVec[int32](a, n); return v.Slice() },
		IgnorePalette: cs != nil && cs.kind == 'i',
		Reduce:        reduce,
	})
	if err != nil || len(img.Comps) == 0 {
		return nil, 0, 0, false, false
	}
	comps := img.Comps
	space := img.Space
	// CJPX_Decoder::StartDecode guesses sYCC from subsampled chroma and
	// gray from fewer than three components, and converts sYCC to RGB.
	if space != jpx.SYCC && len(comps) == 3 && comps[0].DX == comps[0].DY && comps[1].DX != 1 {
		space = jpx.SYCC
	} else if len(comps) <= 2 {
		space = jpx.Gray
	}
	if space == jpx.SYCC && syccToRGB(comps, a) {
		space = jpx.SRGB
	}
	channels := len(comps)
	cw, ch := comps[0].W, comps[0].H
	if cw < w || ch < h {
		return nil, 0, 0, false, false
	}

	// JpxDecodeConversion::Create.
	unknown := space == jpx.Unknown || space == jpx.Unspecified
	action := jpxNothing
	n := 0
	if cs != nil {
		n = cs.n
		switch {
		case stock == 'g':
			if space != jpx.Gray && !unknown {
				return nil, 0, 0, false, false
			}
			action = jpxGray
		case stock == 'r':
			if space != jpx.SRGB && !unknown {
				return nil, 0, 0, false, false
			}
			action = jpxRGB
			if channels > 3 {
				action = jpxARGB
			}
		case stock == 'k':
			if space != jpx.CMYK && !unknown {
				return nil, 0, 0, false, false
			}
			action = jpxCMYK
		case cs.n == 3 && channels == 4 && space == jpx.SRGB:
			action = jpxARGB
		case cs.kind == 'i':
			action = jpxIndexed
		}
	} else {
		switch space {
		case jpx.Unknown, jpx.Unspecified:
			n = channels
			if channels == 3 {
				action = jpxRGB
			}
		case jpx.SYCC, jpx.EYCC:
			n = 3
		case jpx.SRGB:
			n = 3
			action = jpxRGB
			if channels > 3 {
				action = jpxARGB
			}
		case jpx.Gray:
			n, action = 1, jpxGray
		case jpx.CMYK:
			n, action = 4, jpxCMYK
		}
	}
	switch action {
	case jpxGray:
		cs = csGray
		if _, has := dict["ColorSpace"]; !has {
			n = 1
		}
	case jpxCMYK:
		cs = csCMYK
	case jpxRGB, jpxARGB:
		cs = nil
	}

	// CJPX_Decoder::Decode: n channels (four for RGB with alpha) of 8 bits,
	// interleaved.
	nch := n
	if nch == 3 && channels == 4 {
		nch = 4
	}
	if n <= 0 || n > channels || (action == jpxRGB || action == jpxARGB) && nch < 3 {
		return nil, 0, 0, false, false
	}
	for i := 1; i < channels; i++ {
		if comps[i].DX != comps[i-1].DX || comps[i].DY != comps[i-1].DY || comps[i].Prec != comps[i-1].Prec {
			return nil, 0, 0, false, false
		}
	}
	rowLen := nch * w
	if action == jpxNothing && cs == nil {
		rowLen = max(rowLen, 3*w)
	}
	row := make([]byte, rowLen)
	smaskInData := false
	if action == jpxARGB {
		v, _ := num(d.resolve(dict["SMaskInData"]))
		smaskInData = v == 1
	}
	bpc, _ := num(d.resolve(dict["BitsPerComponent"]))
	decode := d.nums(dict["Decode"])
	maxv := 255.0
	if b := int(bpc); b > 0 && b < 31 {
		maxv = float64(int(1)<<b - 1)
	}
	var comp [32]float64
	for y := range h {
		clear(row)
		for c := range nch {
			jpxRow8(row[c:], nch, comps[c].Data[y*cw:y*cw+w], comps[c].Prec, comps[c].Signed)
		}
		out := pix[4*w*y : 4*w*(y+1)]
		switch {
		case action == jpxRGB || action == jpxARGB:
			for x := range w {
				p := row[nch*x:]
				o := out[4*x : 4*x+4]
				if smaskInData {
					// ConvertArgbJpxBitmapToRgb: the color over white, and
					// the alpha for the soft mask.
					al := int(p[3])
					for k := range 3 {
						c := (int(p[k])*al + 255*(255-al)) / 255
						o[k] = byte((c*al + 127) / 255)
					}
					o[3] = byte(al)
				} else {
					o[0], o[1], o[2], o[3] = p[0], p[1], p[2], 255
				}
			}
		case cs == nil:
			// No color space reads the samples: PDFium shows them as
			// they lie, three bytes to a pixel in blue, green, red order.
			for x := range w {
				p := row[3*x:]
				out[4*x], out[4*x+1], out[4*x+2], out[4*x+3] = p[2], p[1], p[0], 255
			}
		default:
			cn := min(n, len(comp))
			for x := range w {
				for k := range cn {
					s := row[n*x+k]
					if action == jpxIndexed && bpc < 8 {
						// LoadJpxBitmap shifts indices of fewer than 8 bits
						// (or of no BitsPerComponent) back down.
						s >>= 8 - max(0, int(bpc))
					}
					v := float64(s)
					switch {
					case 2*k+1 < len(decode):
						v = decode[2*k] + v*(decode[2*k+1]-decode[2*k])/maxv
					case action != jpxIndexed:
						v /= 255
					}
					comp[k] = v
				}
				rr, g, b := cs.rgb(comp[:cn])
				o := out[4*x : 4*x+4]
				o[0], o[1], o[2], o[3] = byte(rr*255+0.5), byte(g*255+0.5), byte(b*255+0.5), 255
			}
		}
	}
	return pix, w, h, smaskInData, true
}

// jpxRow8 writes a row of a component as 8-bit samples every stride bytes
// of dst, shifting deeper ones down with rounding and shallower ones up,
// as CJPX_Decoder::Decode does.
func jpxRow8(dst []byte, stride int, src []int32, prec int, signed bool) {
	off := int32(0)
	if signed {
		off = 1 << (prec - 1)
	}
	adj := prec - 8
	for x, v := range src {
		v += off
		var p int32
		switch {
		case adj < 0:
			p = int32(uint8(v << -adj))
		case adj == 0:
			p = int32(uint8(v))
		default:
			p = v>>adj + (v>>(adj-1))%2
			p = max(0, min(255, p))
		}
		dst[x*stride] = byte(p)
	}
}

// syccToRGB converts sYCC components to RGB in place as PDFium's
// color_sycc_to_rgb does, for 4:2:0, 4:2:2 and 4:4:4 chroma, reporting
// whether it did.
func syccToRGB(comps []jpx.Component, a *pagemem.Arena) bool {
	if len(comps) < 3 {
		return false
	}
	y, cb, cr := &comps[0], &comps[1], &comps[2]
	if y.DX != 1 || y.DY != 1 || cb.DX != cr.DX || cb.DY != cr.DY {
		return false
	}
	var sx, sy int
	switch {
	case cb.DX == 2 && cb.DY == 2:
		// sycc420_size_is_valid
		if (y.W+1)/2 != cb.W || cb.W != cr.W || cb.H != cr.H || (y.H+1)/2 != cb.H {
			return true
		}
		sx, sy = 1, 1
	case cb.DX == 2 && cb.DY == 1:
		if (y.W+1)/2 != cb.W || cb.W != cr.W || cb.H != cr.H || y.H != cb.H {
			return true
		}
		sx = 1
	case cb.DX == 1 && cb.DY == 1:
	default:
		return false
	}
	prec := y.Prec
	if prec <= 0 || prec > 30 {
		return true
	}
	off := 1 << (prec - 1)
	upb := 1<<prec - 1
	w, h := y.W, y.H
	if sx == 0 && sy == 0 {
		w, h = min(y.W, cb.W, cr.W), min(y.H, cb.H, cr.H)
	}
	alloc := func() []int32 { v := pagemem.MakeVec[int32](a, w*h); return v.Slice() }
	rr, gg, bb := alloc(), alloc(), alloc()
	for j := range h {
		for i := range w {
			yv := int(y.Data[j*y.W+i])
			k := (j>>sy)*cb.W + i>>sx
			u, v := int(cb.Data[k])-off, int(cr.Data[k])-off
			o := j*w + i
			rr[o] = int32(max(0, min(upb, yv+int(1.402*float64(v)))))
			gg[o] = int32(max(0, min(upb, yv-int(0.344*float64(u)+0.714*float64(v)))))
			bb[o] = int32(max(0, min(upb, yv+int(1.772*float64(u)))))
		}
	}
	for i, d := range [][]int32{rr, gg, bb} {
		comps[i].Data = d
		comps[i].W, comps[i].H = w, h
		comps[i].DX, comps[i].DY = y.DX, y.DY
	}
	return true
}

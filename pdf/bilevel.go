package pdf

import (
	"github.com/samyfodil/avrid/pdf/internal/ccitt"
	"github.com/samyfodil/avrid/pdf/internal/jbig2"
)

// bilevel decodes the data of a CCITTFaxDecode or JBIG2Decode image of w
// by h pixels to 1-bit samples, rows of (w+7)/8 bytes, as decodeImage's sample path
// reads them.
func (r *renderer) bilevel(filter Name, parms Dict, data []byte, w, h int, stencil bool, decode []float64, alloc func(int) []byte) ([]byte, bool) {
	d := r.d
	stride := (w + 7) / 8
	if stride*h > d.lim.Decoded-d.used {
		d.overBudget++
		return nil, false
	}
	d.used += stride * h
	out := alloc(stride * h)
	if filter == "JBIG2Decode" {
		var globals []byte
		if g, ok := d.resolve(parms["JBIG2Globals"]).(*Stream); ok {
			globals, _ = d.decode(g)
		}
		// The work JBIG2 may do, allocating, decoding and combining pixels,
		// is bounded by a few times the image's pixels, and some more for
		// regions larger than the image, which PDFium decodes whole.
		if jbig2.Decode(out, w, h, stride, data, globals, 8*w*h+1<<24) != nil {
			return nil, false
		}
		// JBIG2's 1 is black, a sample's 0.
		for i := range out {
			out[i] = ^out[i]
		}
		return out, true
	}
	p := ccitt.Params{Columns: 1728}
	if v, ok := d.intParm(parms, "K"); ok {
		p.K = v
	}
	if v, ok := d.intParm(parms, "Columns"); ok {
		p.Columns = v
	}
	if p.Columns == 0 {
		p.Columns = w
	}
	p.EndOfLine = d.flagParm(parms, "EndOfLine")
	p.EncodedByteAlign = d.flagParm(parms, "EncodedByteAlign")
	p.BlackIs1 = d.flagParm(parms, "BlackIs1")
	// Rows and EndOfBlock are not read: PDFium decodes as many rows as
	// the image has, until the data ends.
	rows, err := ccitt.Decode(out, stride, data, p)
	if err != nil {
		return nil, false
	}
	// Rows past the data are PDFium's empty scanlines: samples 0 in an
	// image, not painted in a stencil mask.
	var empty byte
	if stencil && (len(decode) == 0 || int(decode[0]) == 0) {
		empty = 0xff
	}
	for i := rows * stride; i < len(out); i++ {
		out[i] = empty
	}
	return out, true
}

// intParm is integer parameter k of parms, booleans read as 0 and 1, as
// PDFium's GetIntegerFor reads them.
func (d *Document) intParm(parms Dict, k Name) (int, bool) {
	switch v := d.resolve(parms[k]).(type) {
	case bool:
		if v {
			return 1, true
		}
		return 0, true
	default:
		if f, ok := num(v); ok {
			return int(f), true
		}
	}
	return 0, false
}

func (d *Document) flagParm(parms Dict, k Name) bool {
	v, _ := d.intParm(parms, k)
	return v != 0
}

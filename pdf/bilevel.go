package pdf

import "github.com/samyfodil/avrid/pdf/internal/ccitt"

// bilevel decodes the data of a CCITTFaxDecode image of w by h pixels to
// 1-bit samples, rows of (w+7)/8 bytes, as decodeImage's sample path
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

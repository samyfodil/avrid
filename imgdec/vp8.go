package imgdec

import (
	"errors"

	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/vp8"
)

// webpLossy decodes the key frame of a WebP image's VP8 chunk, as libwebp
// does, into planes in scratch.
func webpLossy(body []byte, d *dst) (vp8.Frame, error) {
	dec := vp8.Decoder{WebP: true, Arena: d.scratch}
	f, _, err := dec.Decode(body)
	switch {
	case err == nil:
		return f, nil
	case errors.Is(err, vp8.ErrTruncated):
		return f, errTruncated
	}
	return f, errFormat
}

// emitVP8 converts the decoded planes to RGBA rows. Each output row's
// chroma matches libwebp's fancy upsampling: 9:3:3:1 from the four nearest
// chroma samples, the nearer row and column weighted thrice.
func emitVP8(f vp8.Frame, d *dst, alpha []byte) {
	w, h := f.W, f.H
	ch := (h + 1) / 2
	ur, vr := d.bytes(w, 0), d.bytes(w, 0)
	for y := range h {
		near, far := y/2, y/2-1
		if y&1 == 1 {
			far = y/2 + 1
		}
		far = max(0, min(far, ch-1))
		kern.FancyUpsample(ur, f.U[near*f.CStride:], f.U[far*f.CStride:])
		kern.FancyUpsample(vr, f.V[near*f.CStride:], f.V[far*f.CStride:])
		out := d.row(y)
		kern.YUVToRGBA(out, f.Y[y*f.YStride:y*f.YStride+w], ur, vr)
		if alpha == nil {
			continue
		}
		for x, a := range alpha[y*w : y*w+w] {
			o := out[4*x : 4*x+4 : 4*x+4]
			d.put(o, o[0], o[1], o[2], a)
		}
	}
}

func clamp255(x int) uint8 { return uint8(max(0, min(x, 255))) }

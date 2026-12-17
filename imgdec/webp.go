package imgdec

import (
	"encoding/binary"

	"github.com/samyfodil/avrid/kern"
)

func isWebP(src []byte) bool {
	return len(src) >= 12 && string(src[:4]) == "RIFF" && string(src[8:12]) == "WEBP"
}

// decodeWebP decodes a still WebP image, lossy (with or without an alpha
// plane) or lossless, to the pixels libwebp gives Chrome: chroma
// upsampled by its "fancy" filter and colors premultiplied as its rgbA
// output modes do. Of an animation, it decodes the first frame on its
// canvas.
func decodeWebP(src []byte, d *dst) (Image, error) {
	if n := int(binary.LittleEndian.Uint32(src[4:])); n < 12 {
		return Image{}, errFormat
	} else if n+8 < len(src) {
		src = src[:n+8]
	}
	return webpChunks(src, 12, d, false, 0, 0)
}

// webpChunks decodes the image of the chunks of src from pos, those of a
// file or of an animation frame, which a VP8X chunk of canvas cw×ch
// precedes if vp8x is set.
func webpChunks(src []byte, pos int, d *dst, vp8x bool, cw, ch int) (Image, error) {
	var alpha []byte
	for {
		if pos+8 > len(src) {
			return Image{}, errTruncated
		}
		at, id := pos, string(src[pos:pos+4])
		n := int(binary.LittleEndian.Uint32(src[pos+4:]))
		pos += 8
		if n < 0 || n > len(src)-pos {
			return Image{}, errTruncated
		}
		body := src[pos : pos+n]
		pos += n + n&1
		switch id {
		case "VP8X":
			if at != 12 {
				continue
			}
			if n != 10 {
				return Image{}, errFormat
			}
			vp8x = true
			cw = 1 + int(body[4]) | int(body[5])<<8 | int(body[6])<<16
			ch = 1 + int(body[7]) | int(body[8])<<8 | int(body[9])<<16
			if body[0]&2 != 0 {
				return webpFirstFrame(src, d, cw, ch)
			}
		case "ALPH":
			if vp8x {
				alpha = body
			}
		case "VP8 ":
			var v vp8Dec
			if err := v.header(body); err != nil {
				return Image{}, err
			}
			if vp8x && (v.w != cw || v.h != ch) {
				return Image{}, errFormat
			}
			if err := d.alloc(v.w, v.h); err != nil {
				return Image{}, err
			}
			if err := v.decode(body, d); err != nil {
				return Image{}, err
			}
			var a []byte
			if alpha != nil {
				var err error
				if a, err = webpAlpha(alpha, v.w, v.h, d); err != nil {
					return Image{}, err
				}
			}
			v.emit(d, a)
			return d.finish()
		case "VP8L":
			if len(body) < 5 || body[0] != 0x2f {
				return Image{}, errFormat
			}
			hdr := binary.LittleEndian.Uint32(body[1:])
			w, h := int(hdr&0x3fff)+1, int(hdr>>14&0x3fff)+1
			if hdr>>29 != 0 || vp8x && (w != cw || h != ch) {
				return Image{}, errFormat
			}
			if err := d.alloc(w, h); err != nil {
				return Image{}, err
			}
			l := vp8lDec{d: d, b: vp8lBits{buf: body[5:]}}
			pix, err := l.decode(w, h)
			if err != nil {
				return Image{}, err
			}
			for y := range h {
				kern.VP8LToRGBA(d.row(y), pix[y*w:y*w+w], d.straight)
			}
			return d.finish()
		}
	}
}

// put stores a pixel, premultiplied as libwebp does unless d keeps
// colors straight.
func (d *dst) put(o []byte, r, g, b, a uint8) {
	if a != 255 && !d.straight {
		m := uint32(a) * 32897
		r = uint8(uint32(r) * m >> 23)
		g = uint8(uint32(g) * m >> 23)
		b = uint8(uint32(b) * m >> 23)
	}
	o[0], o[1], o[2], o[3] = r, g, b, a
}

// webpAlpha decodes an ALPH chunk's w×h alpha plane.
func webpAlpha(c []byte, w, h int, d *dst) ([]byte, error) {
	if len(c) < 1 {
		return nil, errTruncated
	}
	method, filter, pre := c[0]&3, c[0]>>2&3, c[0]>>4&3
	if method > 1 || pre > 1 || c[0]>>6 != 0 {
		return nil, errFormat
	}
	a := d.bytes(w*h, 0)
	if method == 0 {
		if len(c)-1 < w*h {
			return nil, errTruncated
		}
		copy(a, c[1:])
	} else {
		l := vp8lDec{d: d, b: vp8lBits{buf: c[1:]}}
		pix, err := l.decode(w, h)
		if err != nil {
			return nil, err
		}
		for i, p := range pix {
			a[i] = uint8(p >> 8)
		}
	}
	if filter == 0 {
		return a, nil
	}
	for y := range h {
		row := a[y*w : y*w+w]
		if y == 0 || filter == 1 {
			var pred uint8
			if y > 0 {
				pred = a[(y-1)*w]
			}
			for i := range row {
				row[i] += pred
				pred = row[i]
			}
			continue
		}
		prev := a[(y-1)*w : y*w]
		if filter == 2 {
			for i := range row {
				row[i] += prev[i]
			}
			continue
		}
		left, tl := prev[0], prev[0]
		for i := range row {
			t := prev[i]
			left = row[i] + clamp255(int(left)+int(t)-int(tl))
			tl = t
			row[i] = left
		}
	}
	return a, nil
}

// emit converts the decoded planes to RGBA rows. Each output row's
// chroma matches libwebp's fancy upsampling: 9:3:3:1 from the four nearest
// chroma samples, the nearer row and column weighted thrice.
func (v *vp8Dec) emit(d *dst, alpha []byte) {
	w, h := v.w, v.h
	ch := (h + 1) / 2
	ur, vr := d.bytes(w, 0), d.bytes(w, 0)
	for y := range h {
		near, far := y/2, y/2-1
		if y&1 == 1 {
			far = y/2 + 1
		}
		far = max(0, min(far, ch-1))
		kern.FancyUpsample(ur, v.u[near*v.cs:], v.u[far*v.cs:])
		kern.FancyUpsample(vr, v.v[near*v.cs:], v.v[far*v.cs:])
		out := d.row(y)
		kern.YUVToRGBA(out, v.y[y*v.ys:y*v.ys+w], ur, vr)
		if alpha == nil {
			continue
		}
		for x, a := range alpha[y*w : y*w+w] {
			o := out[4*x : 4*x+4 : 4*x+4]
			d.put(o, o[0], o[1], o[2], a)
		}
	}
}

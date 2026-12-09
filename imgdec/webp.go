package imgdec

import "encoding/binary"

func isWebP(src []byte) bool {
	return len(src) >= 12 && string(src[:4]) == "RIFF" && string(src[8:12]) == "WEBP"
}

// decodeWebP decodes a still WebP image, lossy (with or without an alpha
// plane) or lossless, to the pixels libwebp gives Chrome: chroma
// upsampled by its "fancy" filter and colors premultiplied as its rgbA
// output modes do. Animations are not decoded.
func decodeWebP(src []byte, d *dst) (Image, error) {
	if n := int(binary.LittleEndian.Uint32(src[4:])); n < 12 {
		return Image{}, errFormat
	} else if n+8 < len(src) {
		src = src[:n+8]
	}
	var alpha []byte
	vp8x, cw, ch := false, 0, 0
	for pos := 12; ; {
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
			if body[0]&2 != 0 {
				return Image{}, ErrUnsupported
			}
			vp8x = true
			cw = 1 + int(body[4]) | int(body[5])<<8 | int(body[6])<<16
			ch = 1 + int(body[7]) | int(body[8])<<8 | int(body[9])<<16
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
				out := d.row(y)
				for x, p := range pix[y*w : y*w+w] {
					d.put(out[4*x:], uint8(p>>16), uint8(p>>8), uint8(p), uint8(p>>24))
				}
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
		fancyRow(ur, v.u[near*v.cs:], v.u[far*v.cs:], w)
		fancyRow(vr, v.v[near*v.cs:], v.v[far*v.cs:], w)
		yr := v.y[y*v.ys : y*v.ys+w]
		out := d.row(y)
		for x, yy := range yr {
			r, g, b := yuvRGB(yy, ur[x], vr[x])
			a := uint8(255)
			if alpha != nil {
				a = alpha[y*w+x]
			}
			d.put(out[4*x:], r, g, b, a)
		}
	}
}

// fancyRow doubles a chroma row n, with the row f beyond it, to w samples.
func fancyRow(out, n, f []byte, w int) {
	out[0] = uint8((3*int(n[0]) + int(f[0]) + 2) >> 2)
	for k := 1; k <= (w-1)>>1; k++ {
		n0, n1, f0, f1 := int(n[k-1]), int(n[k]), int(f[k-1]), int(f[k])
		avg := n0 + n1 + f0 + f1 + 8
		d12 := (avg + 2*(n1+f0)) >> 3
		d03 := (avg + 2*(n0+f1)) >> 3
		out[2*k-1] = uint8((d12 + n0) >> 1)
		out[2*k] = uint8((d03 + n1) >> 1)
	}
	if w&1 == 0 {
		l := w/2 - 1
		out[w-1] = uint8((3*int(n[l]) + int(f[l]) + 2) >> 2)
	}
}

// yuvRGB matches libwebp's BT.601 conversion in 14-bit fixed point.
func yuvRGB(y, u, v uint8) (r, g, b uint8) {
	yy := int(y) * 19077 >> 8
	r = clipYUV(yy + int(v)*26149>>8 - 14234)
	g = clipYUV(yy - int(u)*6419>>8 - int(v)*13320>>8 + 8708)
	b = clipYUV(yy + int(u)*33050>>8 - 17685)
	return
}

func clipYUV(v int) uint8 {
	if v&^(256<<6-1) == 0 {
		return uint8(v >> 6)
	}
	if v < 0 {
		return 0
	}
	return 255
}

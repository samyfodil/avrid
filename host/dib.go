package host

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
)

// dibPNG is device-independent bitmap b, as Windows' CF_DIB has it, a
// header and its pixels, as PNG, as Chrome's ClipboardWin::ReadPng makes
// one of a bitmap on the clipboard: of 24 or 32 bits a pixel, the 32's
// opaque where none has alpha. It is nil for a bitmap of another kind.
func dibPNG(b []byte) []byte {
	if len(b) < 40 {
		return nil
	}
	le := binary.LittleEndian
	head := int(le.Uint32(b))
	w, h := int(int32(le.Uint32(b[4:]))), int(int32(le.Uint32(b[8:])))
	bits, compression := le.Uint16(b[14:]), le.Uint32(b[16:])
	topDown := h < 0
	if topDown {
		h = -h
	}
	if head < 40 || head > len(b) || w <= 0 || h <= 0 || w > 1<<14 || h > 1<<14 {
		return nil
	}
	pix := head
	switch {
	case bits == 32 && compression == 3 && head == 40:
		// The masks follow the header; only BGRA's are taken.
		if len(b) < 52 || le.Uint32(b[40:]) != 0xff0000 || le.Uint32(b[44:]) != 0xff00 || le.Uint32(b[48:]) != 0xff {
			return nil
		}
		pix += 12
	case bits == 32 && (compression == 0 || compression == 3), bits == 24 && compression == 0:
	default:
		return nil
	}
	n := int(bits) / 8
	stride := (w*n + 3) &^ 3
	if len(b)-pix < stride*h {
		return nil
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	alpha := false
	for y := range h {
		row := b[pix+stride*(h-1-y):]
		if topDown {
			row = b[pix+stride*y:]
		}
		for x := range w {
			p := row[x*n:]
			a := uint8(0xff)
			if n == 4 {
				a = p[3]
				alpha = alpha || a != 0
			}
			img.SetNRGBA(x, y, color.NRGBA{p[2], p[1], p[0], a})
		}
	}
	if n == 4 && !alpha {
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 0xff
		}
	}
	var out bytes.Buffer
	if png.Encode(&out, img) != nil {
		return nil
	}
	return out.Bytes()
}

// pngDIB is PNG image b as a CF_DIB of 32 bits a pixel, bottom up, for
// the programs that take a bitmap and not a PNG; nil if b is not one.
func pngDIB(b []byte) []byte {
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width > 1<<14 || cfg.Height > 1<<14 {
		return nil
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	r := img.Bounds()
	w, h := r.Dx(), r.Dy()
	out := make([]byte, 40+4*w*h)
	le := binary.LittleEndian
	le.PutUint32(out, 40)
	le.PutUint32(out[4:], uint32(w))
	le.PutUint32(out[8:], uint32(h))
	le.PutUint16(out[12:], 1)
	le.PutUint16(out[14:], 32)
	le.PutUint32(out[20:], uint32(4*w*h))
	for y := range h {
		row := out[40+4*w*(h-1-y):]
		for x := range w {
			c := color.NRGBAModel.Convert(img.At(r.Min.X+x, r.Min.Y+y)).(color.NRGBA)
			copy(row[4*x:], []byte{c.B, c.G, c.R, c.A})
		}
	}
	return out
}

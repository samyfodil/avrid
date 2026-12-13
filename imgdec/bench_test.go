package imgdec

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color/palette"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"strings"
	"testing"
)

// benchImage is the plasma photo the JPEG benchmarks decode, as RGBA.
func benchImage(b *testing.B) *image.RGBA {
	src, err := os.ReadFile("../testdata/images/bench/444.jpg")
	if err != nil {
		b.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(src))
	if err != nil {
		b.Fatal(err)
	}
	m := image.NewRGBA(img.Bounds())
	draw.Draw(m, m.Rect, img, image.Point{}, draw.Src)
	return m
}

func benchInputs(b *testing.B) map[string][]byte {
	rgb := benchImage(b)
	in := map[string][]byte{}
	enc := func(img image.Image) []byte {
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			b.Fatal(err)
		}
		return buf.Bytes()
	}
	in["png-rgb"] = enc(rgb)
	rgba := image.NewNRGBA(rgb.Rect)
	for i := range rgb.Pix {
		rgba.Pix[i] = rgb.Pix[i]
		if i%4 == 3 {
			rgba.Pix[i] = byte(i / 4 % 251)
		}
	}
	in["png-rgba"] = enc(rgba)
	pal := image.NewPaletted(rgb.Rect, palette.Plan9)
	draw.Draw(pal, pal.Rect, rgb, image.Point{}, draw.Src)
	in["png-palette"] = enc(pal)
	in["png-interlaced"] = interlacedPNG(b, rgb)
	var g bytes.Buffer
	if err := gif.Encode(&g, pal, nil); err != nil {
		b.Fatal(err)
	}
	in["gif"] = g.Bytes()
	for _, n := range []string{"420", "444", "420-prog", "444-prog"} {
		src, err := os.ReadFile("../testdata/images/bench/" + n + ".jpg")
		if err != nil {
			b.Fatal(err)
		}
		in["jpeg-"+n] = src
	}
	for _, n := range []string{"lossy", "lossless"} {
		src, err := os.ReadFile("../testdata/images/bench/" + n + ".webp")
		if err != nil {
			b.Fatal(err)
		}
		in["webp-"+n] = src
	}
	return in
}

// interlacedPNG writes img as an 8-bit RGB Adam7 PNG with Paeth filtering,
// which the standard encoder cannot.
func interlacedPNG(b *testing.B, img *image.RGBA) []byte {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	var raw bytes.Buffer
	passes := [7][4]int{{0, 0, 8, 8}, {4, 0, 8, 8}, {0, 4, 4, 8}, {2, 0, 4, 4}, {0, 2, 2, 4}, {1, 0, 2, 2}, {0, 1, 1, 2}}
	for _, p := range passes {
		pw := (w - p[0] + p[2] - 1) / p[2]
		if p[0] >= w || p[1] >= h || pw <= 0 {
			continue
		}
		prev := make([]byte, 3*pw)
		for y := p[1]; y < h; y += p[3] {
			cur := make([]byte, 0, 3*pw)
			for x := p[0]; x < w; x += p[2] {
				o := img.PixOffset(x, y)
				cur = append(cur, img.Pix[o], img.Pix[o+1], img.Pix[o+2])
			}
			raw.WriteByte(4)
			for i := range cur {
				var a, c byte
				if i >= 3 {
					a, c = cur[i-3], prev[i-3]
				}
				raw.WriteByte(cur[i] - paeth(a, prev[i], c))
			}
			prev = cur
		}
	}
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	if _, err := zw.Write(raw.Bytes()); err != nil {
		b.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		b.Fatal(err)
	}
	var out bytes.Buffer
	out.WriteString("\x89PNG\r\n\x1a\n")
	chunk := func(typ string, data []byte) {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(data)))
		out.Write(n[:])
		out.WriteString(typ)
		out.Write(data)
		binary.BigEndian.PutUint32(n[:], crc32.ChecksumIEEE(append([]byte(typ), data...)))
		out.Write(n[:])
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(h))
	ihdr[8], ihdr[9], ihdr[12] = 8, 2, 1
	chunk("IHDR", ihdr)
	chunk("IDAT", z.Bytes())
	chunk("IEND", nil)
	return out.Bytes()
}

func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	switch {
	case pa <= pb && pa <= pc:
		return a
	case pb <= pc:
		return b
	}
	return c
}

func abs(x int) int { return max(x, -x) }

var benchOrder = []string{"png-rgb", "png-rgba", "png-palette", "png-interlaced", "jpeg-420", "jpeg-444", "jpeg-420-prog", "jpeg-444-prog", "gif", "webp-lossy", "webp-lossless"}

// BenchmarkDecode reports decode time and output pixel bytes (4 per pixel)
// per second for avrid and, for the formats it has, the standard library.
func BenchmarkDecode(b *testing.B) {
	in := benchInputs(b)
	for _, name := range benchOrder {
		src := in[name]
		var px int64
		cfg, _, err := image.DecodeConfig(bytes.NewReader(src))
		webp := strings.HasPrefix(name, "webp-")
		switch {
		case webp:
			out, scratch, done := newArenas(b, 1<<28)
			img, err := Decode(src, out, scratch, 1<<26)
			done()
			if err != nil {
				b.Fatal(name, err)
			}
			px = int64(4 * img.W * img.H)
		case err != nil:
			b.Fatal(name, err)
		default:
			px = int64(4 * cfg.Width * cfg.Height)
		}
		b.Run(name+"/avrid", func(b *testing.B) {
			out, scratch, done := newArenas(b, 1<<28)
			defer done()
			b.SetBytes(px)
			for b.Loop() {
				out.Reset()
				scratch.Reset()
				if _, err := Decode(src, out, scratch, 1<<26); err != nil {
					b.Fatal(err)
				}
			}
		})
		if webp {
			continue
		}
		b.Run(name+"/std", func(b *testing.B) {
			b.SetBytes(px)
			for b.Loop() {
				if _, _, err := image.Decode(bytes.NewReader(src)); err != nil {
					b.Fatal(err)
				}
			}
		})
		// std+rgba also brings the output to premultiplied RGBA, as
		// avrid's is and as the renderer needs it.
		b.Run(name+"/std+rgba", func(b *testing.B) {
			b.SetBytes(px)
			for b.Loop() {
				img, _, err := image.Decode(bytes.NewReader(src))
				if err != nil {
					b.Fatal(err)
				}
				m := image.NewRGBA(img.Bounds())
				draw.Draw(m, m.Rect, img, image.Point{}, draw.Src)
			}
		})
	}
}

package imgdec

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func addSeeds(f *testing.F, pattern string) {
	files, _ := filepath.Glob(pattern)
	for _, p := range files {
		if b, err := os.ReadFile(p); err == nil && len(b) < 64<<10 {
			f.Add(b)
		}
	}
}

// fuzzDecode decodes with a small memory so huge claimed sizes fail fast.
// Panics are not recovered: any panic is a bug.
func fuzzDecode(t *testing.T, src []byte) (decoded, error) {
	return fuzzDecodeProbe(t, src, nil)
}

// fuzzDecodeProbe decodes a JPEG into probe when that is not nil.
func fuzzDecodeProbe(t *testing.T, src []byte, probe *jpegProbe) (decoded, error) {
	out, scratch, done := newArenas(t, 64<<20)
	defer done()
	var img Image
	var err error
	if probe != nil {
		img, err = decodeJPEGProbe(src, dst{out: out, scratch: scratch, max: 1 << 20}, probe, 8)
	} else {
		img, err = decode(src, out, scratch, 1<<20)
	}
	if err != nil {
		return decoded{}, err
	}
	w, h, s := int(img.W), int(img.H), img.Stride()
	all := out.Memory().Slice(img.Pix, uint32(s*(h+1)))
	pix := make([]byte, 4*w*h)
	for y := range h {
		copy(pix[4*w*y:4*w*(y+1)], all[s*y:])
	}
	return decoded{w, h, pix}, nil
}

// stdSmall reports whether the standard library would decode src at a size
// the fuzz targets accept.
func stdSmall(src []byte) bool {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(src))
	return err == nil && cfg.Width > 0 && cfg.Height > 0 && (cfg.Width+1)*(cfg.Height+1) <= 1<<20
}

func FuzzPNG(f *testing.F) {
	addSeeds(f, "../testdata/images/pngsuite/*.png")
	f.Fuzz(func(t *testing.T, src []byte) {
		got, err := fuzzDecode(t, src)
		// image/png decodes an APNG's IDAT image, which is not the image
		// when it is not one of its frames.
		if err != nil || !stdSmall(src) || bytes.Contains(src, []byte("acTL")) {
			return
		}
		std, err := png.Decode(bytes.NewReader(src))
		if err != nil {
			return
		}
		if d, at := maxDiff(got, oracle(std)); d != 0 {
			t.Fatalf("differs from image/png: %s", at)
		}
	})
}

func FuzzGIF(f *testing.F) {
	addSeeds(f, "../testdata/images/gif/*.gif")
	f.Fuzz(func(t *testing.T, src []byte) {
		got, err := fuzzDecode(t, src)
		if err != nil || !stdSmall(src) {
			return
		}
		want, err := gifOracle(src)
		if err != nil {
			return
		}
		if d, at := maxDiff(got, want); d != 0 {
			t.Fatalf("differs from image/gif: %s", at)
		}
	})
}

// FuzzWebP only checks that corrupt WebP files fail cleanly: TestWebP
// compares decodes with libwebp's.
func FuzzWebP(f *testing.F) {
	addSeeds(f, "testdata/webp/*.webp")
	f.Fuzz(func(t *testing.T, src []byte) {
		fuzzDecode(t, src)
	})
}

func FuzzJPEG(f *testing.F) {
	addSeeds(f, "../testdata/images/jpeg/*.jpg")
	f.Fuzz(func(t *testing.T, src []byte) {
		if len(src) < 3 || src[0] != 0xff || src[1] != 0xd8 || src[2] != 0xff {
			return
		}
		// Streams no encoder produces are decoded differently by every
		// implementation: dequantized coefficients beyond 11 bits (libjpeg-
		// turbo's SIMD wraps them to 16 bits, image/jpeg does not), AC runs
		// past the block's end (libjpeg reads the value into the last
		// coefficient, image/jpeg stops without reading it), end-of-band
		// runs in baseline scans (libjpeg ends the block, image/jpeg reads
		// the run and skips blocks), end-of-band runs past a scan's end
		// (image/jpeg carries them into the next scan), bad codes and data
		// that ends early (libjpeg carries on, image/jpeg gives up or pads
		// differently), progressions that skip or repeat bits, and
		// components no scan codes (libjpeg makes them mid-gray, image/jpeg
		// zero). avrid follows libjpeg-turbo, so those are not compared.
		for shift := 1; shift <= 3; shift++ {
			out, scratch, done := newArenas(t, 64<<20)
			decodeJPEGProbe(src, dst{out: out, scratch: scratch, max: 1 << 20}, nil, 8>>shift)
			done()
		}
		var probe jpegProbe
		got, err := fuzzDecodeProbe(t, src, &probe)
		if err != nil || probe.maxCoef > 2048 || probe.invalid || !stdSmall(src) || stdFlex(probe.sampling) {
			return
		}
		std, err := jpeg.Decode(bytes.NewReader(src))
		if err != nil {
			return
		}
		want, ok := jpegOracle(std)
		if !ok {
			return
		}
		if bad, at := jpegMismatch(got, want); bad {
			t.Fatalf("differs from image/jpeg: %s", at)
		}
	})
}

// stdFlex reports whether image/jpeg expands chroma sampled this way by
// repetition into a 4:4:4 image, which jpegOracle cannot tell apart.
func stdFlex(s [4][2]int) bool {
	if s[1][0] == 0 {
		return false
	}
	if s[1] != s[2] || s[0][0] < s[1][0] || s[0][1] < s[1][1] {
		return true
	}
	switch [2]int{s[0][0] / s[1][0], s[0][1] / s[1][1]} {
	case [2]int{1, 1}, [2]int{1, 2}, [2]int{2, 1}, [2]int{2, 2}, [2]int{4, 1}, [2]int{4, 2}:
		return s[0][0]%s[1][0] != 0 || s[0][1]%s[1][1] != 0
	}
	return true
}

// jpegMismatch allows the two IDCTs to disagree (image/jpeg's is not
// libjpeg's): a few levels per channel, and more on a few pixels where
// out-of-range coefficients clamp differently.
func jpegMismatch(got, want decoded) (bool, string) {
	if got.w != want.w || got.h != want.h {
		_, at := maxDiff(got, want)
		return true, at
	}
	far := 0
	for i := range got.pix {
		d := int(got.pix[i]) - int(want.pix[i])
		if d < -jpegTolerance || d > jpegTolerance {
			far++
		}
	}
	if far*100 > len(got.pix) {
		_, at := maxDiff(got, want)
		return true, at
	}
	return false, ""
}

const jpegTolerance = 6

// jpegOracle reconstructs image/jpeg's planes the way avrid does: libjpeg's
// fancy upsampling for 2x chroma, repetition for other factors, and its
// fixed-point YCbCr to RGB. Only the IDCT then differs.
func jpegOracle(img image.Image) (decoded, bool) {
	switch m := img.(type) {
	case *image.Gray:
		return oracle(m), true
	case *image.YCbCr:
		w, h := m.Rect.Dx(), m.Rect.Dy()
		var rh, rv int
		switch m.SubsampleRatio {
		case image.YCbCrSubsampleRatio444:
			rh, rv = 1, 1
		case image.YCbCrSubsampleRatio422:
			rh, rv = 2, 1
		case image.YCbCrSubsampleRatio420:
			rh, rv = 2, 2
		case image.YCbCrSubsampleRatio440:
			rh, rv = 1, 2
		case image.YCbCrSubsampleRatio411:
			rh, rv = 4, 1
		case image.YCbCrSubsampleRatio410:
			rh, rv = 4, 2
		default:
			return decoded{}, false
		}
		cw, ch := (w+rh-1)/rh, (h+rv-1)/rv
		cb := upsample(m.Cb, m.CStride, cw, ch, w, h, rh, rv)
		cr := upsample(m.Cr, m.CStride, cw, ch, w, h, rh, rv)
		d := decoded{w, h, make([]byte, 4*w*h)}
		for y := range h {
			for x := range w {
				yy := int32(m.Y[y*m.YStride+x])
				b, r := int32(cb[y*w+x])-128, int32(cr[y*w+x])-128
				o := 4 * (y*w + x)
				d.pix[o] = clamp(yy + (91881*r+32768)>>16)
				d.pix[o+1] = clamp(yy + (-22554*b-46802*r+32768)>>16)
				d.pix[o+2] = clamp(yy + (116130*b+32768)>>16)
				d.pix[o+3] = 255
			}
		}
		return d, true
	}
	return decoded{}, false
}

func clamp(v int32) byte { return byte(max(0, min(255, v))) }

// upsample brings a cw x ch chroma plane to w x h as libjpeg does.
func upsample(p []byte, stride, cw, ch, w, h, rh, rv int) []byte {
	at := func(x, y int) int { return int(p[max(0, min(ch-1, y))*stride+max(0, min(cw-1, x))]) }
	out := make([]byte, w*h)
	for y := range h {
		for x := range w {
			var v int
			switch {
			case rh == 2 && rv == 2 && cw > 2:
				sy, sx := y/2, x/2
				fy := sy - 1 + 2*(y&1)
				col := func(cx int) int { return 3*at(cx, sy) + at(cx, fy) }
				if x&1 == 0 {
					v = (3*col(sx) + col(sx-1) + 8) >> 4
				} else {
					v = (3*col(sx) + col(sx+1) + 7) >> 4
				}
			case rh == 1 && rv == 2:
				sy := y / 2
				if y&1 == 0 {
					v = (3*at(x, sy) + at(x, sy-1) + 1) >> 2
				} else {
					v = (3*at(x, sy) + at(x, sy+1) + 2) >> 2
				}
			case rh == 2 && rv == 1 && cw > 2:
				sx := x / 2
				if x&1 == 0 {
					v = (3*at(sx, y) + at(sx-1, y) + 1) >> 2
				} else {
					v = (3*at(sx, y) + at(sx+1, y) + 2) >> 2
				}
			default:
				v = at(x/rh, y/rv)
			}
			out[y*w+x] = byte(v)
		}
	}
	return out
}

// The standard library decodes every corpus JPEG it accepts to within the
// IDCT tolerance of avrid once both upsample chroma the same way.
func TestJPEGAgainstStdlibPlanes(t *testing.T) {
	files, _ := filepath.Glob("../testdata/images/jpeg/*.jpg")
	worst := 0
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		std, err := jpeg.Decode(bytes.NewReader(src))
		if err != nil {
			continue
		}
		want, ok := jpegOracle(std)
		if !ok {
			continue
		}
		got, err := ours(t, src, true)
		if err != nil {
			t.Fatal(err)
		}
		d, at := maxDiff(got, want)
		worst = max(worst, d)
		if d > jpegTolerance {
			t.Errorf("%s: %s", filepath.Base(f), at)
		}
	}
	t.Logf("max difference from image/jpeg's planes, upsampled alike: %d", worst)
}

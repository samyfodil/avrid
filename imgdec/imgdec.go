// Package imgdec decodes PNG, JPEG, GIF and WebP images straight into page memory
// as premultiplied RGBA. All working state (inflate windows, Huffman tables,
// coefficient and sample planes) lives in a scratch arena, so decoding makes
// no Go heap allocations, and the data-parallel loops run in kern's assembly.
//
// Input is untrusted: dimensions are bounded, every error fails the image
// with an error value, and no panic escapes Decode.
package imgdec

import (
	"errors"
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
)

// MaxSide bounds an image's width and height.
const MaxSide = 16384

// Image is a decoded image in page memory: (W+1)*(H+1) premultiplied RGBA
// pixels with a stride of 4*(W+1), whose last column and row repeat the
// image's edge so bilinear sampling never reads past it.
type Image struct {
	Pix  pagemem.Ref
	W, H uint32
	cmyk bool
}

// Stride is the byte distance between rows.
func (m Image) Stride() int { return 4 * (int(m.W) + 1) }

var (
	ErrFormat      = errors.New("imgdec: unknown image format")
	ErrTooLarge    = errors.New("imgdec: image too large")
	ErrUnsupported = errors.New("imgdec: unsupported image feature")
	ErrInternal    = errors.New("imgdec: internal decoder error")
)

// Decode decodes a PNG, JPEG, GIF or WebP image into out. Working state is
// allocated from scratch, which the caller resets afterwards. maxPixels
// bounds (W+1)*(H+1). On error, out is rolled back to where it was.
func Decode(src []byte, out, scratch *pagemem.Arena, maxPixels int) (img Image, err error) {
	defer settle(out, out.Mark(), &img, &err)
	return decode(src, out, scratch, maxPixels)
}

// DecodeStraight decodes as Decode does but leaves the colors of a PNG's
// or WebP's pixels with alpha straight, as createImageBitmap's premultiplyAlpha
// "none" keeps them; a palette's or tRNS's transparent pixels are still
// zero.
func DecodeStraight(src []byte, out, scratch *pagemem.Arena, maxPixels int) (img Image, err error) {
	defer settle(out, out.Mark(), &img, &err)
	d := dst{out: out, scratch: scratch, max: maxPixels, straight: true}
	switch {
	case len(src) >= 8 && string(src[:8]) == pngSig:
		return decodePNG(src, &d)
	case isWebP(src):
		return decodeWebP(src, &d)
	}
	return decode(src, out, scratch, maxPixels)
}

// DecodeScaled decodes a JPEG image into out at 1/2^shift of its size,
// shift 1 to 3, as libjpeg-turbo scales its IDCT: each side is divided
// rounding up. Other images fail with ErrUnsupported, as does a JPEG
// that is not a whole number of MCUs either way, which Blink decodes
// only at its own size (crbug.com/890745).
func DecodeScaled(src []byte, out, scratch *pagemem.Arena, maxPixels, shift int) (img Image, err error) {
	if shift < 1 || shift > 3 || !IsJPEG(src) {
		return Image{}, ErrUnsupported
	}
	defer settle(out, out.Mark(), &img, &err)
	return decodeJPEGProbe(src, dst{out: out, scratch: scratch, max: maxPixels}, nil, 8>>shift)
}

// DecodeJPEGCMYK decodes a JPEG as Decode does, but leaves a
// four-component one's samples as libjpeg gives them to PDFium: C, M, Y
// and K in each pixel's four bytes, an Adobe YCCK image made CMYK and
// still inverted as Adobe stores it; cmyk reports whether it was one.
func DecodeJPEGCMYK(src []byte, out, scratch *pagemem.Arena, maxPixels int) (img Image, cmyk bool, err error) {
	if !IsJPEG(src) {
		return Image{}, false, ErrFormat
	}
	defer settle(out, out.Mark(), &img, &err)
	d := dst{out: out, scratch: scratch, max: maxPixels, cmyk: true}
	img, err = decodeJPEGProbe(src, d, nil, 8)
	return img, img.cmyk, err
}

// Type is the MIME type of image file src, of the formats Decode
// decodes, or "" if it is none of them.
func Type(src []byte) string {
	switch {
	case len(src) >= 8 && string(src[:8]) == pngSig:
		return "image/png"
	case IsJPEG(src):
		return "image/jpeg"
	case len(src) >= 6 && (string(src[:6]) == "GIF87a" || string(src[:6]) == "GIF89a"):
		return "image/gif"
	case isWebP(src):
		return "image/webp"
	}
	return ""
}

// IsJPEG reports whether src looks like a JPEG file.
func IsJPEG(src []byte) bool {
	return len(src) >= 3 && src[0] == 0xff && src[1] == 0xd8 && src[2] == 0xff
}

// settle, deferred by a decode, turns a panic into ErrInternal, or the
// arena's out of memory error, and rolls out back to mark on error.
func settle(out *pagemem.Arena, mark pagemem.Mark, img *Image, err *error) {
	if r := recover(); r != nil {
		*img, *err = Image{}, ErrInternal
		if e, ok := r.(error); ok && errors.Is(e, pagemem.ErrOutOfMemory) {
			*err = e
		}
	}
	if *err != nil {
		out.Release(mark)
	}
}

func decode(src []byte, out, scratch *pagemem.Arena, maxPixels int) (Image, error) {
	d := dst{out: out, scratch: scratch, max: maxPixels}
	switch {
	case len(src) >= 8 && string(src[:8]) == pngSig:
		return decodePNG(src, &d)
	case IsJPEG(src):
		return decodeJPEG(src, d)
	case len(src) >= 6 && (string(src[:6]) == "GIF87a" || string(src[:6]) == "GIF89a"):
		return decodeGIF(src, &d)
	case isWebP(src):
		return decodeWebP(src, &d)
	}
	return Image{}, ErrFormat
}

// dst is where a decoder puts its output and working state.
type dst struct {
	out, scratch *pagemem.Arena
	max          int
	img          Image
	pix          []byte // the output, stride 4*(W+1)
	// straight leaves colors with alpha unpremultiplied.
	straight bool
	// cmyk leaves a four-component JPEG's samples unconverted, and is
	// set when there was one.
	cmyk, wasCMYK bool
}

// alloc checks the size and allocates the zeroed output image.
func (d *dst) alloc(w, h int) error {
	if w <= 0 || h <= 0 {
		return errFormat
	}
	if w > MaxSide || h > MaxSide || (w+1)*(h+1) > d.max {
		return ErrTooLarge
	}
	size := uint32(4 * (w + 1) * (h + 1))
	ref := d.out.Alloc(size, 16)
	d.img = Image{Pix: ref, W: uint32(w), H: uint32(h)}
	d.pix = d.out.Memory().Slice(ref, size)
	return nil
}

// row is output row y's W pixels.
func (d *dst) row(y int) []byte {
	s := d.img.Stride()
	return d.pix[y*s : y*s+4*int(d.img.W)]
}

// finish repeats the last column and row and returns the image.
func (d *dst) finish() (Image, error) {
	w, h, s := int(d.img.W), int(d.img.H), d.img.Stride()
	for y := range h {
		o := y*s + 4*w
		copy(d.pix[o:o+4], d.pix[o-4:o])
	}
	copy(d.pix[h*s:], d.pix[(h-1)*s:h*s])
	return d.img, nil
}

// bytes allocates n bytes of scratch, zeroed, with pad more after them so
// kernels and word-at-a-time loops may run past the end.
func (d *dst) bytes(n, pad int) []byte {
	if n < 0 || int64(n)+int64(pad) > 1<<31 {
		panic(pagemem.ErrOutOfMemory)
	}
	ref := d.scratch.Alloc(uint32(n+pad), 16)
	return d.scratch.Memory().Slice(ref, uint32(n+pad))[:n]
}

// scratchOf allocates a zeroed T in scratch. T must hold no Go pointers.
func scratchOf[T any](d *dst) *T {
	var z T
	ref := d.scratch.Alloc(uint32(unsafe.Sizeof(z)), uint32(unsafe.Alignof(z)))
	return (*T)(d.scratch.Memory().Ptr(ref))
}

var (
	errFormat    = errors.New("imgdec: corrupt image")
	errTruncated = errors.New("imgdec: truncated data")
	errTooLittle = errors.New("imgdec: not enough image data")
)

// scratchSlice allocates n zeroed Ts in scratch.
func scratchSlice[T any](d *dst, n int) []T {
	var z T
	b := d.bytes(n*int(unsafe.Sizeof(z)), 0)
	return unsafe.Slice((*T)(unsafe.Pointer(unsafe.SliceData(b))), n)
}

func unsafeInt16s(b []byte) []int16 {
	return unsafe.Slice((*int16)(unsafe.Pointer(unsafe.SliceData(b))), len(b)/2)
}

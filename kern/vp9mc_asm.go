//go:build amd64 || arm64

package kern

// The VP9 motion compensation kernels take the block's first sample in
// dst and src, rows a stride apart, w 4, 8 or a multiple of 16, the taps a
// byte each, tap 0 lowest, and avg 1 to average into dst. They read up to
// 16 samples past a row's end across, and 8 samples of each row down.

//go:noescape
func vp9ConvH(dst *byte, ds int, src *byte, ss, w, h int, taps uint64, avg int)

//go:noescape
func vp9ConvV(dst *byte, ds int, src *byte, ss, w, h int, taps uint64, avg int)

// vp9LF filters 8 samples along an edge at s, its q0, as VP9LoopFilter
// does, reading and writing the 8 samples on each side of it and the
// 256 bytes at scratch; thr holds lim, mblim and hev in its low three
// halfwords.
//
//go:noescape
func vp9LF(s *byte, across, along, kind int, thr uint64, scratch *byte)

// vp9LF16 is vp9LF on samples of bd bits, thr scaled to them, through
// 512 bytes of scratch.
//
//go:noescape
func vp9LF16(s *uint16, across, along, kind int, thr uint64, scratch *byte, bd int)

// vp9Idct4 and vp9Idct8 are VP9Idct on a 4×4 and an 8×8 block at dst.
//
//go:noescape
func vp9Idct4(dst *byte, stride int, coef *int32)

//go:noescape
func vp9Idct8(dst *byte, stride int, coef *int32)

// vp9IdctHi4 and vp9IdctHi8 are VP9Idct16 on a 4×4 and an 8×8 block at
// dst, its samples at most top.
//
//go:noescape
func vp9IdctHi4(dst *uint16, stride int, coef *int32, top int)

//go:noescape
func vp9IdctHi8(dst *uint16, stride int, coef *int32, top int)

// vp9ConvH16 and vp9ConvV16 are the VP9 motion compensation kernels on
// 16-bit samples, strides in samples, clipping to max. vp9ConvH16 reads
// up to 8 samples past a row's end.
//
//go:noescape
func vp9ConvH16(dst *uint16, ds int, src *uint16, ss, w, h int, f *[8]int16, avg, max int)

//go:noescape
func vp9ConvV16(dst *uint16, ds int, src *uint16, ss, w, h int, f *[8]int16, avg, max int)

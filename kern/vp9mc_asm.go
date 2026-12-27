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

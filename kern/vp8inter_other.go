//go:build !amd64 && !arm64

package kern

import "unsafe"

func vp8InterAsm() bool { return false }

func vp8sixtap(dst *byte, ds int, src *byte, ss, fx, fy, w, h int, tmp *byte) { panic("unreachable") }

func vp8bilinear(dst *byte, ds int, src *byte, ss, fx, fy, w, h int, tmp *byte) { panic("unreachable") }

func vp8copy(dst *byte, ds int, src *byte, ss, w, h int) {
	d, s := unsafe.Slice(dst, (h-1)*ds+w), unsafe.Slice(src, (h-1)*ss+w)
	for j := range h {
		copy(d[j*ds:j*ds+w], s[j*ss:j*ss+w])
	}
}

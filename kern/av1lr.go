package kern

// AV1Wiener is the Wiener filter process of the AV1 specification
// (7.17.4) over a w×h area of an 8-bit plane, as dav1d's wiener_c
// computes it. src holds the area and three samples around it, rows ss
// apart, the area's first sample at src[3*ss+3]; hf and vf are the taps
// across and down (7.17.5). The rows filtered across, h+6 of them,
// rounded by InterRound0 3 and clamped to 13 bits less 2048, go to mid,
// rows w apart; the result, rounded by InterRound1 11, to dst[do:], rows
// ds apart. src may hold up to 8 samples past the area's border.
func AV1Wiener(dst []byte, do, ds int, src []int16, ss, w, h int, hf, vf *[7]int16, mid []int16) {
	if w <= 0 || h <= 0 || ss < w+6 || len(mid) < w*(h+6) || !av1Inside(len(src), 3*ss+3, ss, w, h, 3, 3, 3, 3) ||
		!av1Inside(len(dst), do, ds, w, h, 0, 0, 0, 0) {
		panic("kern: AV1Wiener arguments")
	}
	av1Wiener(dst, do, ds, src, ss, w, h, hf, vf, mid, av1Asm())
}

func av1Wiener(dst []byte, do, ds int, src []int16, ss, w, h int, hf, vf *[7]int16, mid []int16, asm bool) {
	n := 0
	if asm && av1Inside(len(src), 3*ss+3, ss, w, h, 3, 3+8, 3, 3) {
		n = w &^ 7
	}
	if n > 0 {
		rows := av1ChunkRows(w)
		for r := 0; r < h+6; r += rows {
			av1WienerH(&mid[r*w], &src[r*ss], ss, w, n, min(rows, h+6-r), hf)
		}
		rows = av1ChunkRows(7 * w)
		for r := 0; r < h; r += rows {
			av1WienerV(&dst[do+r*ds], ds, &mid[r*w], w, n, min(rows, h-r), vf)
		}
	}
	if n < w {
		av1WienerRef(dst, do, ds, src, ss, mid, w, n, w, h, hf, vf)
	}
}

// av1WienerRef filters columns c0 to c1 of the area.
func av1WienerRef(dst []byte, do, ds int, src []int16, ss int, mid []int16, w, c0, c1, h int, hf, vf *[7]int16) {
	for r := range h + 6 {
		in := src[r*ss:]
		out := mid[r*w:]
		for c := c0; c < c1; c++ {
			v := 0
			for t, f := range hf {
				v += int(f) * int(in[c+t])
			}
			out[c] = int16(min(max((v+4)>>3, -2048), 8191-2048))
		}
	}
	for r := range h {
		out := dst[do+r*ds:]
		for c := c0; c < c1; c++ {
			v := 0
			for t, f := range vf {
				v += int(f) * int(mid[(r+t)*w+c])
			}
			out[c] = av1Clip8((v + 1024) >> 11)
		}
	}
}

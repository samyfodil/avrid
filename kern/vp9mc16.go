package kern

// VP9ConvH16 is VP9ConvH on samples of bd bits, 10 or 12, as
// vpx_highbd_convolve8_horiz_c and vpx_highbd_convolve8_avg_horiz_c do:
// results clip to 0..1<<bd-1. Samples above that give no particular
// result.
func VP9ConvH16(dst []uint16, do, ds int, src []uint16, so, ss int, f *[8]int16, w, h int, avg bool, bd int) {
	if !vp9Inside(len(dst), do, ds, w, h, 0, 0, 0, 0) || !vp9Inside(len(src), so, ss, w, h, 3, 4, 0, 0) || bd < 8 || bd > 12 {
		panic("kern: VP9ConvH16 arguments")
	}
	if vp9MCAsm() && (w == 4 || w == 8 || w%16 == 0) && vp9Inside(len(src), so, ss, w, h, 3, 8, 0, 0) {
		vp9ConvH16(&dst[do], ds, &src[so], ss, w, h, f, vp9Avg(avg), 1<<bd-1)
		return
	}
	vp9ConvH16Ref(dst, do, ds, src, so, ss, f, w, h, avg, bd)
}

// VP9ConvV16 is VP9ConvV on samples of bd bits, as
// vpx_highbd_convolve8_vert_c and vpx_highbd_convolve8_avg_vert_c do.
func VP9ConvV16(dst []uint16, do, ds int, src []uint16, so, ss int, f *[8]int16, w, h int, avg bool, bd int) {
	if !vp9Inside(len(dst), do, ds, w, h, 0, 0, 0, 0) || !vp9Inside(len(src), so, ss, w, h, 0, 0, 3, 4) || bd < 8 || bd > 12 {
		panic("kern: VP9ConvV16 arguments")
	}
	if vp9MCAsm() && (w == 4 || w == 8 || w%16 == 0) {
		vp9ConvV16(&dst[do], ds, &src[so], ss, w, h, f, vp9Avg(avg), 1<<bd-1)
		return
	}
	vp9ConvV16Ref(dst, do, ds, src, so, ss, f, w, h, avg, bd)
}

func vp9ConvH16Ref(dst []uint16, do, ds int, src []uint16, so, ss int, f *[8]int16, w, h int, avg bool, bd int) {
	for r := range h {
		s := src[so+r*ss-3:][:w+7]
		d := dst[do+r*ds:][:w]
		for c := range d {
			sum := 0
			for k, t := range f {
				sum += int(s[c+k]) * int(t)
			}
			d[c] = vp9Put16(d[c], sum, avg, bd)
		}
	}
}

func vp9ConvV16Ref(dst []uint16, do, ds int, src []uint16, so, ss int, f *[8]int16, w, h int, avg bool, bd int) {
	for r := range h {
		d := dst[do+r*ds:][:w]
		for c := range d {
			sum := 0
			for k, t := range f {
				sum += int(src[so+(r+k-3)*ss+c]) * int(t)
			}
			d[c] = vp9Put16(d[c], sum, avg, bd)
		}
	}
}

func vp9Put16(d uint16, sum int, avg bool, bd int) uint16 {
	v := min(max((sum+64)>>7, 0), 1<<bd-1)
	if avg {
		v = (int(d) + v + 1) >> 1
	}
	return uint16(v)
}

package h264

import "github.com/samyfodil/avrid/kern"

type pixel interface{ ~uint8 | ~uint16 }

func clip(v, max int32) int32 {
	if v < 0 {
		return 0
	}
	if v > max {
		return max
	}
	return v
}

// idct4Add adds the inverse 4×4 transform (8.5.12) of c, in raster order,
// to the samples at dst[o:], rows stride apart: rows first, then columns,
// as FFmpeg's ff_h264_idct_add does.
func idct4Add[T pixel](dst []T, o, stride int, c []int32, max int32) {
	if d8, ok := bytesOf(dst); ok {
		kern.H264IDCT4Add(d8, o, stride, (*[16]int32)(c))
		return
	}
	var t [16]int32
	for i := range 4 {
		d0, d1, d2, d3 := c[i*4], c[i*4+1], c[i*4+2], c[i*4+3]
		e, f := d0+d2, d0-d2
		g, h := d1>>1-d3, d1+d3>>1
		t[i*4], t[i*4+1], t[i*4+2], t[i*4+3] = e+h, f+g, f-g, e-h
	}
	for i := range 4 {
		d0, d1, d2, d3 := t[i], t[4+i], t[8+i], t[12+i]
		e, f := d0+d2, d0-d2
		g, h := d1>>1-d3, d1+d3>>1
		p := dst[o+i:]
		p[0] = T(clip(int32(p[0])+(e+h+32)>>6, max))
		p[stride] = T(clip(int32(p[stride])+(f+g+32)>>6, max))
		p[2*stride] = T(clip(int32(p[2*stride])+(f-g+32)>>6, max))
		p[3*stride] = T(clip(int32(p[3*stride])+(e-h+32)>>6, max))
	}
}

// idct4DCAdd is idct4Add of a block with only its DC coefficient.
func idct4DCAdd[T pixel](dst []T, o, stride int, dc, max int32) {
	v := (dc + 32) >> 6
	for y := range 4 {
		p := dst[o+y*stride : o+y*stride+4]
		for x := range p {
			p[x] = T(clip(int32(p[x])+v, max))
		}
	}
}

// idct8Add adds the inverse 8×8 transform (8.5.13) of c to dst.
func idct8Add[T pixel](dst []T, o, stride int, c []int32, max int32) {
	if d8, ok := bytesOf(dst); ok {
		kern.H264IDCT8Add(d8, o, stride, (*[64]int32)(c))
		return
	}
	var t [64]int32
	tr := func(d *[8]int32) {
		e0 := d[0] + d[4]
		e1 := -d[3] + d[5] - d[7] - d[7]>>1
		e2 := d[0] - d[4]
		e3 := d[1] + d[7] - d[3] - d[3]>>1
		e4 := d[2]>>1 - d[6]
		e5 := -d[1] + d[7] + d[5] + d[5]>>1
		e6 := d[2] + d[6]>>1
		e7 := d[3] + d[5] + d[1] + d[1]>>1
		f0 := e0 + e6
		f1 := e1 + e7>>2
		f2 := e2 + e4
		f3 := e3 + e5>>2
		f4 := e2 - e4
		f5 := e3>>2 - e5
		f6 := e0 - e6
		f7 := e7 - e1>>2
		d[0], d[1], d[2], d[3] = f0+f7, f2+f5, f4+f3, f6+f1
		d[4], d[5], d[6], d[7] = f6-f1, f4-f3, f2-f5, f0-f7
	}
	var row [8]int32
	for i := range 8 {
		copy(row[:], c[i*8:i*8+8])
		tr(&row)
		copy(t[i*8:], row[:])
	}
	for i := range 8 {
		for k := range 8 {
			row[k] = t[k*8+i]
		}
		tr(&row)
		for k := range 8 {
			p := &dst[o+k*stride+i]
			*p = T(clip(int32(*p)+(row[k]+32)>>6, max))
		}
	}
}

// lumaDC is the inverse transform and scaling of the DC coefficients of an
// Intra_16x16 macroblock (8.5.10), as FFmpeg's luma_dc_dequant_idct
// does: the DC of the block at (x, y) is out[y*4+x].
func lumaDC(c *[16]int32, qmul int32) {
	var t [16]int32
	for i := range 4 {
		z0 := c[i*4] + c[i*4+1]
		z1 := c[i*4] - c[i*4+1]
		z2 := c[i*4+2] - c[i*4+3]
		z3 := c[i*4+2] + c[i*4+3]
		t[i*4], t[i*4+1], t[i*4+2], t[i*4+3] = z0+z3, z0-z3, z1-z2, z1+z2
	}
	for i := range 4 {
		z0 := t[i] + t[4+i]
		z1 := t[i] - t[4+i]
		z2 := t[8+i] - t[12+i]
		z3 := t[8+i] + t[12+i]
		c[i] = ((z0+z3)*qmul + 128) >> 8
		c[4+i] = ((z0-z3)*qmul + 128) >> 8
		c[8+i] = ((z1-z2)*qmul + 128) >> 8
		c[12+i] = ((z1+z2)*qmul + 128) >> 8
	}
}

// chromaDC420 is the transform and scaling of the 2×2 chroma DC (8.5.11).
func chromaDC420(c *[16]int32, qmul int32) {
	a, b, cc, d := c[0], c[1], c[2], c[3]
	e, f := a-b, cc-d
	a, cc = a+b, cc+d
	c[0] = (a + cc) * qmul >> 7
	c[1] = (e + f) * qmul >> 7
	c[2] = (a - cc) * qmul >> 7
	c[3] = (e - f) * qmul >> 7
}

// chromaDC422 is the transform and scaling of the 2×4 chroma DC of 4:2:2
// (8.5.11), the coefficients raster in 2 columns.
func chromaDC422(c *[16]int32, qmul int32) {
	var t [8]int32
	for i := range 4 {
		t[2*i] = c[2*i] + c[2*i+1]
		t[2*i+1] = c[2*i] - c[2*i+1]
	}
	for i := range 2 {
		z0 := t[i] + t[4+i]
		z1 := t[i] - t[4+i]
		z2 := t[2+i] - t[6+i]
		z3 := t[2+i] + t[6+i]
		c[i] = ((z0+z3)*qmul + 128) >> 8
		c[2+i] = ((z1+z2)*qmul + 128) >> 8
		c[4+i] = ((z1-z2)*qmul + 128) >> 8
		c[6+i] = ((z0-z3)*qmul + 128) >> 8
	}
}

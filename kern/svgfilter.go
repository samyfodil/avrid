package kern

import "math"

// MorphLine erodes or dilates the n pixels of src, step bytes apart, into
// dst, over r pixels either side, as feMorphology does by van Herk's
// method: blocks of 2r+1 pixels from -r, their running extremes forwards
// (g) and backwards (h) in gh, 8n bytes, and each window the extreme of h
// at its start and g at its end. Pixels off the line take no part.
func MorphLine(dst, src []byte, n, step, r int, dilate bool, gh []byte) {
	if n <= 0 {
		return
	}
	if !morphAsm || step < 4 || r < 1 {
		morphLineRef(dst, src, n, step, r, dilate, gh)
		return
	}
	if !fits(n, step, 4, len(src)) || !fits(n, step, 4, len(dst)) || n > len(gh)/8 {
		panic("kern: MorphLine outside its buffers")
	}
	r = min(r, n)
	k := 2*r + 1
	g, h := gh[:4*n], gh[4*n:8*n]
	d := uint32(0)
	if dilate {
		d = 1
	}
	copy(g[:4], src[:4])
	for i := 1; i < n; i += chunk {
		morphRun(&g[4*i], 4, &src[i*step], step, min(chunk, n-i), (k-(i+r)%k)%k, k, d)
	}
	copy(h[4*(n-1):], src[(n-1)*step:(n-1)*step+4])
	for i := n - 2; i >= 0; i -= chunk {
		morphRun(&h[4*i], -4, &src[i*step], -step, min(chunk, i+1), (i+r+1)%k, k, d)
	}
	for i := r; i < n-r; i += chunk {
		morphPick(&dst[i*step], step, &h[4*(i-r)], &g[4*(i+r)], min(chunk, n-r-i), d)
	}
	for i := range min(r, n) {
		morphOut(dst, g, h, i, n, step, r, dilate)
	}
	for i := max(n-r, r); i < n; i++ {
		morphOut(dst, g, h, i, n, step, r, dilate)
	}
}

func morphLineRef(dst, src []byte, n, step, r int, dilate bool, gh []byte) {
	r = min(r, n)
	k := 2*r + 1
	g, h := gh[:4*n], gh[4*n:8*n]
	for i := range n {
		o := i * step
		if i == 0 || (i+r)%k == 0 {
			copy(g[4*i:4*i+4], src[o:o+4])
			continue
		}
		for c := range 4 {
			g[4*i+c] = pick(g[4*i-4+c], src[o+c], dilate)
		}
	}
	for i := n - 1; i >= 0; i-- {
		o := i * step
		if i == n-1 || (i+r+1)%k == 0 {
			copy(h[4*i:4*i+4], src[o:o+4])
			continue
		}
		for c := range 4 {
			h[4*i+c] = pick(h[4*i+4+c], src[o+c], dilate)
		}
	}
	for i := range n {
		morphOut(dst, g, h, i, n, step, r, dilate)
	}
}

// morphOut sets pixel i of dst to the extreme of its window.
func morphOut(dst, g, h []byte, i, n, step, r int, dilate bool) {
	k := 2*r + 1
	lo, hi, o := max(i-r, 0), i+r, i*step
	switch {
	case hi < n:
	case (hi+r)/k == (n-1+r)/k:
		hi = n - 1
	default:
		copy(dst[o:o+4], h[4*lo:4*lo+4])
		return
	}
	for c := range 4 {
		dst[o+c] = pick(h[4*lo+c], g[4*hi+c], dilate)
	}
}

// pick is the larger of a and b if max, else the smaller.
func pick(a, b byte, max bool) byte {
	if max == (a > b) {
		return a
	}
	return b
}

// Arithmetic is feComposite's arithmetic operator on premultiplied a and
// b into out, as Chrome computes it in doubles: each channel
// k1·a·b + k2·a + k3·b + k4 of a and b in 0..1, cut to 0..1, the colors
// then to the alpha, rounded to bytes half away from zero.
func Arithmetic(out, a, b []byte, k *[4]float64) {
	n := len(out) &^ 3
	a, b = a[:n], b[:n]
	finite := true
	for _, v := range k {
		finite = finite && !math.IsInf(v, 0) && !math.IsNaN(v)
	}
	if !finite || !arithAsm {
		arithmeticRef(out[:n], a, b, k)
		return
	}
	px := n / 4
	for i := 0; i < px; i += chunk {
		arithmetic4(&out[4*i], &a[4*i], &b[4*i], min(chunk, px-i), k, &unit255)
	}
}

// unit255 is each byte over 255.
var unit255 = func() (t [256]float64) {
	for i := range t {
		t[i] = float64(i) / 255
	}
	return
}()

func arithmeticRef(out, a, b []byte, k *[4]float64) {
	k1, k2, k3, k4 := k[0], k[1], k[2], k[3]
	for i := 0; i < len(out); i += 4 {
		var v [4]float64
		for ch := range 4 {
			x, y := float64(a[i+ch])/255, float64(b[i+ch])/255
			v[ch] = min(max(float64(k1*x*y)+float64(k2*x)+float64(k3*y)+k4, 0), 1)
		}
		for ch := range 3 {
			v[ch] = min(v[ch], v[3])
		}
		for ch := range 4 {
			out[i+ch] = byte(math.Round(v[ch] * 255))
		}
	}
}

// ConvolveRow sets the n pixels of out to feConvolveMatrix's sums, in
// doubles, of the pixels of src under the ow×oh kernel k: pixel x's sum,
// in k's order, of k[j*ow+i] times the pixel 4(x+i) bytes into src's row
// j, rows stride bytes apart. Each sum is divided by div and bias added.
// If pre is nil, the four channels are premultiplied: each cut to 0..255,
// the colors then to the alpha, rounded half away from zero. Otherwise
// the colors are straight: each cut to 0..255, rounded, premultiplied by
// pre's alpha, which is the pixel's.
func ConvolveRow(out, src []byte, n, stride, ow, oh int, k []float32, div, bias float64, pre []byte) {
	if n <= 0 || ow <= 0 || oh <= 0 {
		return
	}
	if stride < 0 || n > len(out)/4 || ow > len(k) || oh > len(k)/ow || !fits(oh, stride, 4*(n-1+ow), len(src)) || (pre != nil && n > len(pre)/4) {
		panic("kern: ConvolveRow outside its buffers")
	}
	finite := !math.IsInf(div, 0) && !math.IsNaN(div) && div != 0 && !math.IsInf(bias, 0) && !math.IsNaN(bias)
	for _, v := range k[:ow*oh] {
		finite = finite && !math.IsInf(float64(v), 0) && !math.IsNaN(float64(v))
	}
	// A call takes at least one pixel's taps, so larger kernels run here.
	if !convolveAsm || !finite || ow*oh > chunk*4 {
		convolveRowRef(out, src, n, stride, ow, oh, k, div, bias, pre)
		return
	}
	straight := uint32(0)
	if pre != nil {
		straight = 1
	}
	step := max(1, chunk*4/(ow*oh))
	for x := 0; x < n; x += step {
		p := &out[4*x]
		if pre != nil {
			p = &pre[4*x]
		}
		convolve4(&out[4*x], &src[4*x], p, min(step, n-x), stride, ow, oh, &k[0], div, bias, straight)
	}
}

func convolveRowRef(out, src []byte, n, stride, ow, oh int, k []float32, div, bias float64, pre []byte) {
	for x := range n {
		var sum [4]float64
		for j := range oh {
			for i := range ow {
				kv := float64(k[j*ow+i])
				q := src[stride*j+4*(x+i):]
				for c := range 4 {
					sum[c] += float64(float64(q[c]) * kv)
				}
			}
		}
		o := 4 * x
		if pre == nil {
			a := math.Round(min(max(sum[3]/div+bias, 0), 255))
			for c := range 3 {
				out[o+c] = byte(math.Round(min(max(sum[c]/div+bias, 0), a)))
			}
			out[o+3] = byte(a)
			continue
		}
		a := uint32(pre[o+3])
		for c := range 3 {
			v := uint32(math.Round(min(max(sum[c]/div+bias, 0), 255)))
			out[o+c] = byte((v*a + 127) / 255)
		}
		out[o+3] = byte(a)
	}
}

// Turbulence is feTurbulence's lattice and gradients as the reference
// code makes them: each lattice point's gradient, x then y, for the four
// channels.
type Turbulence struct {
	Lattice [2*256 + 2]int32
	Grad    [2*256 + 2][2][4]float64
}

// latticeBytes reports whether every lattice entry is a byte, as the
// kernel's lookups assume; any other table goes to the reference.
func latticeBytes(l *[2*256 + 2]int32) bool {
	for _, v := range l {
		if uint32(v) > 255 {
			return false
		}
	}
	return true
}

// turbN is the reference code's PerlinN.
const turbN = 0x1000

// TurbulenceRow sets the n pixels of out to feTurbulence's noise as the
// reference code computes it, pixel x0+i's at (x0+i-ox, py): octaves of
// noise at frequencies fx, fy, doubling, summed (fractal) or their
// absolute values summed, cut to 0..1, then premultiplied in floats and
// rounded once as Skia does. st, if not nil, is the reference code's
// StitchInfo for the first octave: width, height, wrapX, wrapY.
func TurbulenceRow(out []byte, n, x0 int, ox, py float64, t *Turbulence, fx, fy float64, octaves int, fractal bool, st *[4]int) {
	if n <= 0 {
		return
	}
	if n > len(out)/4 {
		panic("kern: TurbulenceRow outside its buffers")
	}
	finite := true
	for _, v := range [...]float64{ox, py, fx, fy} {
		finite = finite && !math.IsInf(v, 0) && !math.IsNaN(v)
	}
	if !turbAsm || !finite || octaves > 64 || !latticeBytes(&t.Lattice) {
		turbulenceRowRef(out, n, x0, ox, py, t, fx, fy, octaves, fractal, st)
		return
	}
	flags := uint32(0)
	if fractal {
		flags |= 1
	}
	var s [4]int
	if st != nil {
		flags |= 2
		s = *st
	}
	step := max(1, 1024/max(octaves, 1))
	for i := 0; i < n; i += step {
		turbRow(&out[4*i], min(step, n-i), x0+i, ox, py, &t.Lattice[0], &t.Grad[0][0][0], fx, fy, max(octaves, 0), flags, &s)
	}
}

func turbulenceRowRef(out []byte, n, x0 int, ox, py float64, t *Turbulence, fx, fy float64, octaves int, fractal bool, st0 *[4]int) {
	for i := range n {
		px := float64(x0+i) - ox
		var c [4]float64
		for ch := range 4 {
			var st [4]int
			if st0 != nil {
				st = *st0
			}
			vx, vy := float64(px*fx), float64(py*fy)
			sum, ratio := 0.0, 1.0
			for range octaves {
				v := t.noise2(ch, vx, vy, st0 != nil, &st)
				if !fractal {
					v = math.Abs(v)
				}
				sum += v / ratio
				vx, vy, ratio = 2*vx, 2*vy, 2*ratio
				st[0], st[1] = 2*st[0], 2*st[1]
				st[2], st[3] = 2*st[2]-turbN, 2*st[3]-turbN
			}
			if fractal {
				sum = (sum + 1) / 2
			}
			c[ch] = min(max(sum, 0), 1)
		}
		a := float32(c[3])
		for ch := range 3 {
			out[4*i+ch] = byte(float32(float32(float32(c[ch])*a)*255) + 0.5)
		}
		out[4*i+3] = byte(float32(a*255) + 0.5)
	}
}

// noise2 is the reference code's noise2 for channel ch at (x, y),
// stitched by st if stitch.
func (t *Turbulence) noise2(ch int, x, y float64, stitch bool, st *[4]int) float64 {
	// Points too far out for an int to hold are as good as any.
	u := min(max(x, -1e15), 1e15) + turbN
	bx0 := int(math.Floor(u))
	rx0 := u - float64(bx0)
	u = min(max(y, -1e15), 1e15) + turbN
	by0 := int(math.Floor(u))
	ry0 := u - float64(by0)
	bx1, by1 := bx0+1, by0+1
	rx1, ry1 := rx0-1, ry0-1
	if stitch {
		if bx0 >= st[2] {
			bx0 -= st[0]
		}
		if bx1 >= st[2] {
			bx1 -= st[0]
		}
		if by0 >= st[3] {
			by0 -= st[1]
		}
		if by1 >= st[3] {
			by1 -= st[1]
		}
	}
	bx0, bx1, by0, by1 = bx0&255, bx1&255, by0&255, by1&255
	i, j := int(t.Lattice[bx0]), int(t.Lattice[bx1])
	b00, b10 := t.Lattice[i+by0], t.Lattice[j+by0]
	b01, b11 := t.Lattice[i+by1], t.Lattice[j+by1]
	sx, sy := sCurve(rx0), sCurve(ry0)
	dot := func(b int32, p, q float64) float64 {
		g := &t.Grad[b]
		return float64(p*g[0][ch]) + float64(q*g[1][ch])
	}
	a := lerp(sx, dot(b00, rx0, ry0), dot(b10, rx1, ry0))
	b := lerp(sx, dot(b01, rx0, ry1), dot(b11, rx1, ry1))
	return lerp(sy, a, b)
}

func sCurve(t float64) float64 { return float64(float64(t*t) * (3 - 2*t)) }

func lerp(t, a, b float64) float64 { return a + float64(t*(b-a)) }

// Weight is how much of one input a Porter-Duff operator keeps, set by
// the other input's alpha.
type Weight uint8

// Porter-Duff weights, of 255.
const (
	WeightZero     Weight = iota
	WeightOne             // 255
	WeightAlpha           // the other's alpha
	WeightInvAlpha        // 255 less the other's alpha
)

// PorterDuff composites premultiplied a and b into out as feComposite's
// operators do: each channel a·wa + b·wb, wa set by b's alpha and wb by
// a's, over 255, rounded, cut to 255.
func PorterDuff(out, a, b []byte, wa, wb Weight) {
	n := len(out) &^ 3
	a, b = a[:n], b[:n]
	px := n / 4
	if pdAsm && px >= 4 {
		ma, ca := weightMasks(wa)
		mb, cb := weightMasks(wb)
		m := px &^ 3
		for i := 0; i < m; i += chunk {
			porterDuff4(&out[4*i], &a[4*i], &b[4*i], min(chunk, m-i), ma, ca, mb, cb)
		}
		porterDuffRef(out[4*m:n], a[4*m:], b[4*m:], wa, wb)
		return
	}
	porterDuffRef(out[:n], a, b, wa, wb)
}

// weightMasks is w as (alpha & m) ^ c.
func weightMasks(w Weight) (m, c uint32) {
	switch w {
	case WeightOne:
		return 0, 255
	case WeightAlpha:
		return 255, 0
	case WeightInvAlpha:
		return 255, 255
	}
	return 0, 0
}

func weight(w Weight, alpha uint32) uint32 {
	switch w {
	case WeightOne:
		return 255
	case WeightAlpha:
		return alpha
	case WeightInvAlpha:
		return 255 - alpha
	}
	return 0
}

func porterDuffRef(out, a, b []byte, wa, wb Weight) {
	for i := 0; i < len(out); i += 4 {
		fa, fb := weight(wa, uint32(b[i+3])), weight(wb, uint32(a[i+3]))
		for ch := range 4 {
			out[i+ch] = byte(min((uint32(a[i+ch])*fa+uint32(b[i+ch])*fb+127)/255, 255))
		}
	}
}

// Blend sets out to premultiplied a blended with b as feBlend does, by
// layout's mode: 0 normal, 1 multiply, 2 screen, 3 darken, 4 lighten,
// 5 difference, 6 exclusion, any other normal. Each color is a's times
// 255 less b's alpha, plus b's times 255 less a's alpha, plus the mode's
// mix, all of 255², rounded over 255 and cut to 255.
func Blend(out, a, b []byte, mode uint32) {
	n := len(out) &^ 3
	a, b = a[:n], b[:n]
	px := n / 4
	if blendAsm && px >= 4 {
		k := &blendKs[min(mode, 7)]
		m := px &^ 3
		for i := 0; i < m; i += chunk {
			feBlend4(&out[4*i], &a[4*i], &b[4*i], min(chunk, m-i), k)
		}
		feBlendRef(out[4*m:n], a[4*m:], b[4*m:], mode)
		return
	}
	feBlendRef(out[:n], a, b, mode)
}

// blendKs are the modes as the kernels take them. A channel's sum is
// cs·(255 + F·ab + G·cb) + cb·(255 + H·as) + M·max(V·(cs·ab − cb·as), 0),
// which works out to the reference's for each mode: darken's
// min(cs·ab, cb·as), for one, is cs·ab less max(cs·ab − cb·as, 0). The
// sum is never negative, so the uint32 wrap the reference's mixes may go
// through never shows. Each row holds F, G, H, V (as a mask) and M, then
// for amd64 the words (F, H), (G, 0) and (V, -V), M's shift and M's sign.
var blendKs = func() (t [8][10]int32) {
	for mode, c := range [8][5]int32{
		{0, 0, -1, 0, 0},  // normal
		{-1, 1, -1, 0, 0}, // multiply
		{0, -1, 0, 0, 0},  // screen
		{0, 0, -1, 1, -1}, // darken
		{-1, 0, 0, 1, 1},  // lighten
		{-2, 0, 0, 1, 2},  // difference
		{0, -2, 0, 0, 0},  // exclusion
		{0, 0, -1, 0, 0},  // normal
	} {
		f, g, h, v, m := c[0], c[1], c[2], c[3], c[4]
		sh, neg := int32(0), int32(0)
		if m == 2 {
			sh = 1
		}
		if m < 0 {
			neg = -1
		}
		t[mode] = [10]int32{f, g, h, -v, m, f&0xffff | h<<16, g & 0xffff, v | -v<<16, sh, neg}
	}
	return
}()

func feBlendRef(out, a, b []byte, mode uint32) {
	for i := 0; i < len(out); i += 4 {
		as, ab := uint32(a[i+3]), uint32(b[i+3])
		for ch := range 3 {
			cs, cb := uint32(a[i+ch]), uint32(b[i+ch])
			src, dst := cs*(255-ab), cb*(255-as)
			var mix uint32
			switch mode {
			case 1:
				mix = cs * cb
			case 2:
				mix = cs*ab + cb*as - cs*cb
			case 3:
				mix = min(cs*ab, cb*as)
			case 4:
				mix = max(cs*ab, cb*as)
			case 5:
				mix = cs*ab + cb*as - 2*min(cs*ab, cb*as)
			case 6:
				mix = cs*ab + cb*as - 2*cs*cb
			default:
				mix = cs * ab
			}
			out[i+ch] = byte(min((src+dst+mix+127)/255, 255))
		}
		out[i+3] = byte(as + ab - (as*ab+127)/255)
	}
}

// Transfer runs premultiplied pixels' straight colors through lut's four
// tables of 256, red, green, blue, alpha, as feComponentTransfer does:
// colors made straight rounding, looked up, premultiplied by the alpha
// looked up, rounding.
func Transfer(b []byte, lut *[1024]byte) {
	n := len(b) / 4
	if !transferAsm {
		transferRef(b[:4*n], lut)
		return
	}
	for i := 0; i < n; i += chunk {
		transfer1(&b[4*i], min(chunk, n-i), lut, &recip)
	}
}

// recip is 2³²/a rounded up, for colors of alpha a made straight by
// multiplying: exact for dividends under 2¹⁶. recip[0] is 0, which makes
// a pixel of no alpha black, as the reference does.
var recip = func() (t [256]uint64) {
	for a := 1; a < 256; a++ {
		t[a] = (1<<32 + uint64(a) - 1) / uint64(a)
	}
	return
}()

func transferRef(b []byte, lut *[1024]byte) {
	for i := 0; i < len(b); i += 4 {
		a := uint32(b[i+3])
		var c [3]uint32
		if a != 0 {
			for ch := range 3 {
				c[ch] = min((uint32(b[i+ch])*255+a/2)/a, 255)
			}
		}
		na := uint32(lut[768+a])
		for ch := range 3 {
			b[i+ch] = byte((uint32(lut[256*ch+int(c[ch])])*na + 127) / 255)
		}
		b[i+3] = byte(na)
	}
}

// DisplaceRow sets the n pixels of out, pixels x.. of row y, to
// feDisplacementMap's as Skia's displacement shader runs it in floats:
// the pixel of src, w×h, nearest each pixel's center moved by scale
// times its straight channels xc and yc (0 red to 3 alpha) of map m,
// less a half; or transparent black off src.
func DisplaceRow(out, m, src []byte, n, x, y, w, h int, scale float32, xc, yc int) {
	if n <= 0 {
		return
	}
	if n > len(out)/4 || n > len(m)/4 || w > 0 && h > 0 && h > len(src)/4/w || xc&^3 != 0 || yc&^3 != 0 {
		panic("kern: DisplaceRow outside its buffers")
	}
	if !displaceAsm || math.IsNaN(float64(scale)) || math.IsInf(float64(scale), 0) || w <= 0 || h <= 0 || x < 0 || x+n > 1<<24 || y < 0 || y >= 1<<24 {
		displaceRowRef(out, m, src, n, x, y, w, h, scale, xc, yc)
		return
	}
	k := n &^ 3
	for i := 0; i < k; i += chunk {
		displace4(&out[4*i], &m[4*i], &src[0], min(chunk, k-i), x+i, y, w, h, scale, xc, yc)
	}
	displaceRowRef(out[4*k:], m[4*k:], src, n-k, x+k, y, w, h, scale, xc, yc)
}

func displaceRowRef(out, m, src []byte, n, x, y, w, h int, scale float32, xc, yc int) {
	const inv255 = float32(1.0 / 255)
	channel := func(o, c int) float32 {
		a := float32(float32(m[o+3]) * inv255)
		if c == 3 {
			return a
		}
		if a == 0 {
			return 0
		}
		return float32(float32(m[o+c])*inv255) / a
	}
	at := func(x int, v float32) int {
		d := float32(scale * float32(v-0.5))
		f := math.Floor(float64(float32(float32(float32(x)+0.5) + d)))
		return int(min(max(f, -1<<24), 1<<24))
	}
	for i := range n {
		o := 4 * i
		sx, sy := at(x+i, channel(o, xc)), at(y, channel(o, yc))
		if sx >= 0 && sx < w && sy >= 0 && sy < h {
			copy(out[o:o+4], src[4*(w*sy+sx):])
			continue
		}
		clear(out[o : o+4])
	}
}

// DiffuseRow sets the n pixels of out, pixels x.. of row y, to
// feDiffuseLighting's on src's alpha as a height map, for pixels whose
// eight neighbours all count: src starts at the pixel above and left of
// the first, its rows stride bytes apart. The surface normal is the
// spec's Sobel estimate scaled by ss; the light is along l, or if point
// comes from l, with user space's origin at ox, oy; kc is the diffuse
// constant and lc the light's color, each channel rounded half away from
// zero.
func DiffuseRow(out, src []byte, n, stride, x, y int, ss, kc, ox, oy float64, l, lc *[3]float64, point bool) {
	lightRow(out, src, n, stride, x, y, ss, kc, ox, oy, l, lc, point, false, 0)
}

// SpecularRow is DiffuseRow for feSpecularLighting: the normal is taken
// along the half vector between the light and the viewer, the product
// raised to exp, and alpha is the brightest channel.
func SpecularRow(out, src []byte, n, stride, x, y int, ss, kc, ox, oy float64, l, lc *[3]float64, point bool, exp float64) {
	lightRow(out, src, n, stride, x, y, ss, kc, ox, oy, l, lc, point, true, exp)
}

func lightRow(out, src []byte, n, stride, x, y int, ss, kc, ox, oy float64, l, lc *[3]float64, point, specular bool, exp float64) {
	if n <= 0 {
		return
	}
	if n > len(out)/4 || stride < 0 || stride > len(src) || n+2 > len(src)/4 || 2*stride+4*(n+2) > len(src) {
		panic("kern: light row outside its buffers")
	}
	// Inputs within 2⁵⁰⁰ keep every vector finite, so the kernels meet no
	// NaN, and keep a power under 2⁻¹⁰²², which they take as 0, from
	// rounding any channel above 0.
	small := true
	for _, v := range [...]float64{ss, kc, ox, oy, l[0], l[1], l[2], lc[0], lc[1], lc[2]} {
		small = small && math.Abs(v) <= 0x1p500
	}
	// The kernels raise to integer powers only, as math.Pow does by
	// repeated squaring.
	if !lightAsm || !small || specular && (exp != math.Trunc(exp) || exp < 1 || exp > 128) {
		lightRowRef(out, src, n, stride, x, y, ss, kc, ox, oy, l, lc, point, specular, exp)
		return
	}
	flags := uint32(0)
	if point {
		flags |= 1
	}
	if specular {
		flags |= 2
	}
	// A pixel takes tens of nanoseconds, so a call takes a sixteenth of a
	// chunk.
	const step = chunk / 16
	for i := 0; i < n; i += step {
		light1(&out[4*i], &src[4*i], min(step, n-i), stride, x+i, y, ss, kc, ox, oy, l, lc, flags, int(exp))
	}
}

func lightRowRef(out, src []byte, n, stride, x, y int, ss, kc, ox, oy float64, l, lc *[3]float64, point, specular bool, exp float64) {
	for i := range n {
		q := src[4*i:]
		at := func(r, c int) int { return int(q[stride*r+4*c+3]) }
		nx := float64(2*(at(0, 2)-at(0, 0)+2*(at(1, 2)-at(1, 0))+at(2, 2)-at(2, 0))) / 8
		ny := float64(2*(at(2, 0)-at(0, 0)+2*(at(2, 1)-at(0, 1))+at(2, 2)-at(0, 2))) / 8
		nv := unit3(-float64(nx*ss), -float64(ny*ss), 1)
		lv := *l
		if point {
			z := float64(float64(at(1, 1)) * ss)
			lv = unit3(l[0]-(float64(x+i)+0.5-ox), l[1]-(float64(y)+0.5-oy), l[2]-z)
		}
		var d float64
		if specular {
			h := unit3(lv[0], lv[1], lv[2]+1)
			d = float64(kc * math.Pow(max(float64(nv[0]*h[0])+float64(nv[1]*h[1])+float64(nv[2]*h[2]), 0), exp))
		} else {
			d = float64(kc * (float64(nv[0]*lv[0]) + float64(nv[1]*lv[1]) + float64(nv[2]*lv[2])))
		}
		m := byte(0)
		for ch := range 3 {
			v := byte(math.Round(min(max(float64(d*lc[ch]), 0), 255)))
			out[4*i+ch], m = v, max(m, v)
		}
		out[4*i+3] = 255
		if specular {
			out[4*i+3] = m
		}
	}
}

// unit3 is vector (x, y, z) made a unit long, or 0 if it is 0.
func unit3(x, y, z float64) [3]float64 {
	l := math.Sqrt(float64(x*x) + float64(y*y) + float64(z*z))
	if l == 0 {
		return [3]float64{}
	}
	return [3]float64{x / l, y / l, z / l}
}

package paint

import (
	"math"
	"unsafe"

	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
)

// pixRect is rectangle s rounded to whole pixels and cut to the layer:
// x0, y0, x1, y1.
func (r *svgRun) pixRect(s [4]float32) [4]int {
	x0, y0 := clampInt(math.Round(float64(s[0])), r.w), clampInt(math.Round(float64(s[1])), r.h)
	x1, y1 := clampInt(math.Round(float64(s[2])), r.w), clampInt(math.Round(float64(s[3])), r.h)
	return [4]int{x0, y0, max(x1, x0), max(y1, y0)}
}

// area is the pixels subregion s covers in the filter region.
func (r *svgRun) area(s [4]float32) [4]int {
	g := r.f.Region
	return r.pixRect([4]float32{max(s[0], g[0]), max(s[1], g[1]), min(s[2], g[2]), min(s[3], g[3])})
}

// inArea is the pixels input in covers.
func (r *svgRun) inArea(in int32) [4]int {
	if in >= 0 {
		return r.area(r.prims[in].Sub)
	}
	return r.area(r.f.Region)
}

// space is whether input in is in linear RGB; def for one with no colors.
func (r *svgRun) space(in int32, def bool) bool {
	switch {
	case in >= 0:
		return r.linear[in]
	case in == layout.InSource:
		return r.srcIn
	}
	return def
}

func mul32(a, b float32) float32 { return float32(a * b) }

// morph is feMorphology: each channel's minimum (erode) or maximum
// (dilate) over the pixels within the radii, rounded to whole pixels as
// Skia does.
func (r *svgRun) morph(out, src []byte, p *layout.FilterPrim) {
	rx := int(min(math.Round(float64(p.V[0])), float64(r.w)))
	ry := int(min(math.Round(float64(p.V[1])), float64(r.h)))
	dilate := p.Mode == layout.MorphDilate
	tmp, gh := r.blurBuf(), r.tmpBuf(1)
	stride := 4 * r.w
	if rx > 0 {
		for y := range r.h {
			kern.MorphLine(tmp[stride*y:], src[stride*y:], r.w, 4, rx, dilate, gh)
		}
	} else {
		copy(tmp, src)
	}
	if ry > 0 {
		for x := range r.w {
			kern.MorphLine(out[4*x:], tmp[4*x:], r.h, stride, ry, dilate, gh)
		}
	} else {
		copy(out, tmp)
	}
}

// The constants of feTurbulence's reference code.
const (
	perlinB = 0x100
	perlinN = 0x1000
	randM   = 2147483647
	randA   = 16807
	randQ   = 127773
	randR   = 2836
)

func perlinRandom(s int64) int64 {
	s = randA*(s%randQ) - randR*(s/randQ)
	if s <= 0 {
		s += randM
	}
	return s
}

// perlinInit makes z's lattice and gradients as the reference code's
// init does.
func perlinInit(z *kern.Turbulence, seed int64) {
	if seed <= 0 {
		seed = -(seed % (randM - 1)) + 1
	}
	seed = min(seed, randM-1)
	for k := range 4 {
		for i := range perlinB {
			z.Lattice[i] = int32(i)
			var g [2]float64
			for j := range 2 {
				seed = perlinRandom(seed)
				g[j] = float64(seed%(2*perlinB)-perlinB) / perlinB
			}
			if s := math.Sqrt(mul64(g[0], g[0]) + mul64(g[1], g[1])); s != 0 {
				g[0], g[1] = g[0]/s, g[1]/s
			}
			z.Grad[i][0][k], z.Grad[i][1][k] = g[0], g[1]
		}
	}
	for i := perlinB - 1; i > 0; i-- {
		seed = perlinRandom(seed)
		j := seed % perlinB
		z.Lattice[i], z.Lattice[j] = z.Lattice[j], z.Lattice[i]
	}
	for i := range perlinB + 2 {
		z.Lattice[perlinB+i] = z.Lattice[i]
		z.Grad[perlinB+i] = z.Grad[i]
	}
}

// turbulence is feTurbulence over the primitive's subregion, as the
// reference code computes it. Like Skia, which kept WebKit's noise
// coordinates counted from 1, it samples a pixel half a user unit past
// its center.
func (r *svgRun) turbulence(out []byte, p *layout.FilterPrim) {
	var z kern.Turbulence
	perlinInit(&z, int64(min(max(p.V[layout.TurbSeed], -randM), randM)))
	fx, fy := float64(p.V[layout.TurbFX]), float64(p.V[layout.TurbFY])
	octaves := int(p.V[layout.TurbOctaves])
	fractal := p.Mode&layout.TurbFractal != 0
	half := 0.5 + mul64(0.5, float64(p.V[layout.TurbScale]))
	ox, oy := float64(r.f.Origin[0])-half, float64(r.f.Origin[1])-half
	s := r.area(p.Sub)
	// st is the reference code's StitchInfo: width, height, wrapX, wrapY.
	var st *[4]int
	if p.Mode&layout.TurbStitch != 0 {
		// The tile is the subregion; frequencies change for it to hold a
		// whole number of lattice cells.
		tx, ty := float64(p.Sub[0])-ox-half, float64(p.Sub[1])-oy-half
		tw, th := float64(p.Sub[2]-p.Sub[0]), float64(p.Sub[3]-p.Sub[1])
		fit := func(f, size float64) float64 {
			if f == 0 || size <= 0 {
				return f
			}
			lo, hi := math.Floor(mul64(size, f))/size, math.Ceil(mul64(size, f))/size
			if lo == 0 || f/lo >= hi/f {
				return hi
			}
			return lo
		}
		fx, fy = fit(fx, tw), fit(fy, th)
		cell := func(v float64) int { return int(min(max(v, -1e9), 1e9)) }
		w, h := cell(mul64(tw, fx)+0.5), cell(mul64(th, fy)+0.5)
		st = &[4]int{w, h, cell(mul64(tx, fx) + perlinN + float64(w)), cell(mul64(ty, fy) + perlinN + float64(h))}
	}
	stride := 4 * r.w
	for y := s[1]; y < s[3]; y++ {
		kern.TurbulenceRow(out[stride*y+4*s[0]:], s[2]-s[0], s[0], ox, float64(y)-oy, &z, fx, fy, octaves, fractal, st)
	}
}

// convolve is feConvolveMatrix of src into out, with src's pixels
// beyond its area b extended by the edge mode. As in Chrome, the bias is
// added to all four premultiplied channels, or without preserveAlpha's
// alpha, to the straight colors.
func (r *svgRun) convolve(out, src []byte, p *layout.FilterPrim, b [4]int) {
	clear(out)
	if b[0] >= b[2] || b[1] >= b[3] {
		return
	}
	ow, oh := int(p.V[layout.ConvW]), int(p.V[layout.ConvH])
	tx, ty := int(p.V[layout.ConvTX]), int(p.V[layout.ConvTY])
	kv := unsafe.Slice((*float32)(r.mem.Ptr(p.LUT)), ow*oh)
	div := float64(p.V[layout.ConvDivisor])
	bias := mul64(float64(p.V[layout.ConvBias]), 255)
	alpha := p.Mode&layout.ConvAlpha != 0
	edge := p.Mode &^ layout.ConvAlpha
	pre := src
	if !alpha {
		u := r.tmpBuf(1)
		copy(u, src)
		straighten(u)
		src = u
	}
	stride := 4 * r.w
	bw, bh := b[2]-b[0], b[3]-b[1]
	at := func(v, lo, n int) int {
		switch edge {
		case layout.EdgeWrap:
			return lo + ((v-lo)%n+n)%n
		case layout.EdgeNone:
			if v < lo || v >= lo+n {
				return -1
			}
			return v
		}
		return min(max(v, lo), lo+n-1)
	}
	pixel := func(x, y int) {
		var sum [4]float64
		for j := range oh {
			sy := at(y-ty+j, b[1], bh)
			if sy < 0 {
				continue
			}
			for i := range ow {
				sx := at(x-tx+i, b[0], bw)
				if sx < 0 {
					continue
				}
				k := float64(kv[j*ow+i])
				q := src[stride*sy+4*sx:]
				for c := range 4 {
					sum[c] += mul64(float64(q[c]), k)
				}
			}
		}
		o := stride*y + 4*x
		if alpha {
			a := math.Round(min(max(sum[3]/div+bias, 0), 255))
			for c := range 3 {
				out[o+c] = byte(math.Round(min(max(sum[c]/div+bias, 0), a)))
			}
			out[o+3] = byte(a)
			return
		}
		a := uint32(pre[o+3])
		for c := range 3 {
			v := uint32(math.Round(min(max(sum[c]/div+bias, 0), 255)))
			out[o+c] = byte((v*a + 127) / 255)
		}
		out[o+3] = byte(a)
	}
	s := r.area(p.Sub)
	// Pixels whose kernel lies wholly in b read no edges.
	ix0, ix1 := max(s[0], b[0]+tx), min(s[2], b[2]-ow+1+tx)
	iy0, iy1 := b[1]+ty, b[3]-oh+1+ty
	for y := s[1]; y < s[3]; y++ {
		x := s[0]
		if y >= iy0 && y < iy1 && ix0 < ix1 && ow > 0 && oh > 0 {
			for ; x < ix0; x++ {
				pixel(x, y)
			}
			o := stride*y + 4*ix0
			var straight []byte
			if !alpha {
				straight = pre[o:]
			}
			kern.ConvolveRow(out[o:], src[stride*(y-ty)+4*(ix0-tx):], ix1-ix0, stride, ow, oh, kv, div, bias, straight)
			x = ix1
		}
		for ; x < s[2]; x++ {
			pixel(x, y)
		}
	}
}

// straighten makes premultiplied pixels straight.
func straighten(b []byte) {
	for i := 0; i < len(b); i += 4 {
		a := uint32(b[i+3])
		if a == 0 || a == 255 {
			continue
		}
		for ch := range 3 {
			b[i+ch] = byte(min((uint32(b[i+ch])*255+a/2)/a, 255))
		}
	}
}

// displace is feDisplacementMap as Skia's displacement shader runs in
// floats: each pixel of out takes the pixel of src nearest its center
// moved by the scaled straight channels of map m, less a half.
func (r *svgRun) displace(out, src, m []byte, p *layout.FilterPrim) {
	clear(out)
	xc, yc := int(p.Mode&3), int(p.Mode>>2&3)
	stride := 4 * r.w
	s := r.area(p.Sub)
	for y := s[1]; y < s[3]; y++ {
		o := stride*y + 4*s[0]
		kern.DisplaceRow(out[o:], m[o:], src, s[2]-s[0], s[0], y, r.w, r.h, p.V[0], xc, yc)
	}
}

// tile is feTile: src's area t repeated over out's area s.
func (r *svgRun) tile(out, src []byte, t, s [4]int) {
	clear(out)
	tw, th := t[2]-t[0], t[3]-t[1]
	if tw <= 0 || th <= 0 {
		return
	}
	stride := 4 * r.w
	for y := s[1]; y < s[3]; y++ {
		sy := t[1] + ((y-t[1])%th+th)%th
		for x := s[0]; x < s[2]; {
			sx := t[0] + ((x-t[0])%tw+tw)%tw
			n := min(t[2]-sx, s[2]-x)
			copy(out[stride*y+4*x:stride*y+4*(x+n)], src[stride*sy+4*sx:])
			x += n
		}
	}
}

// light is feDiffuseLighting or feSpecularLighting on src's alpha as a
// height map, with the normals of the spec's Sobel kernels over the
// pixels of the subregion. As in Chrome, a specular result's colors are
// taken as premultiplied by their maximum.
func (r *svgRun) light(out, src []byte, p *layout.FilterPrim, lin bool) {
	clear(out)
	s := r.area(p.Sub)
	ss := float64(p.V[layout.LightSurface]) / 255
	kc := float64(p.V[layout.LightConst])
	c := p.Color
	if lin {
		c = linearColor(c)
	}
	lc := [3]float64{float64(c & 0xff), float64(c >> 8 & 0xff), float64(c >> 16 & 0xff)}
	ox, oy := float64(r.f.Origin[0]), float64(r.f.Origin[1])
	lx, ly, lz := float64(p.V[layout.LightX]), float64(p.V[layout.LightY]), float64(p.V[layout.LightZ])
	var sv [3]float64 // a spot light's unit direction
	if p.Mode == layout.LightSpot {
		sv = unit(float64(p.V[layout.LightAtX])-lx, float64(p.V[layout.LightAtY])-ly, float64(p.V[layout.LightAtZ])-lz)
	}
	cone, spotExp := float64(p.V[layout.LightCone]), float64(p.V[layout.LightSpotExp])
	specular := p.Kind == layout.PrimSpecular
	exp := float64(p.V[layout.LightExp])
	stride := 4 * r.w
	alpha := func(x, y int) int { return int(src[stride*y+4*x+3]) }
	pixel := func(x, y int) {
		nx, ny := sobel(alpha, x, y, s, true), sobel(alpha, x, y, s, false)
		n := unit(-mul64(nx, ss), -mul64(ny, ss), 1)
		l, f := [3]float64{lx, ly, lz}, 1.0
		if p.Mode != layout.LightDistant {
			z := mul64(float64(alpha(x, y)), ss)
			l = unit(lx-(float64(x)+0.5-ox), ly-(float64(y)+0.5-oy), lz-z)
		}
		if p.Mode == layout.LightSpot {
			// Skia fades the cone's edge over a cosine of 0.016.
			ca := -(mul64(l[0], sv[0]) + mul64(l[1], sv[1]) + mul64(l[2], sv[2]))
			f = 0
			if ca >= cone {
				f = math.Pow(ca, spotExp)
				if ca < cone+0.016 {
					f = mul64(f, (ca-cone)/0.016)
				}
			}
		}
		var d float64
		if specular {
			h := unit(l[0], l[1], l[2]+1)
			d = mul64(kc, math.Pow(max(mul64(n[0], h[0])+mul64(n[1], h[1])+mul64(n[2], h[2]), 0), exp))
		} else {
			d = mul64(kc, mul64(n[0], l[0])+mul64(n[1], l[1])+mul64(n[2], l[2]))
		}
		d = mul64(d, f)
		o := stride*y + 4*x
		m := byte(0)
		for ch := range 3 {
			v := byte(math.Round(min(max(mul64(d, lc[ch]), 0), 255)))
			out[o+ch], m = v, max(m, v)
		}
		out[o+3] = 255
		if specular {
			out[o+3] = m
		}
	}
	// Light from afar or a point lights the pixels with all eight
	// neighbours in kern; the edges stay here.
	fast := p.Mode != layout.LightSpot && s[2]-s[0] > 2
	l, point := [3]float64{lx, ly, lz}, p.Mode != layout.LightDistant
	for y := s[1]; y < s[3]; y++ {
		x0, x1 := s[2], s[2]
		if fast && y > s[1] && y < s[3]-1 {
			x0, x1 = s[0]+1, s[2]-1
			o, q := out[stride*y+4*x0:], src[stride*(y-1)+4*(x0-1):]
			if specular {
				kern.SpecularRow(o, q, x1-x0, stride, x0, y, ss, kc, ox, oy, &l, &lc, point, exp)
			} else {
				kern.DiffuseRow(o, q, x1-x0, stride, x0, y, ss, kc, ox, oy, &l, &lc, point)
			}
		}
		for x := s[0]; x < x0; x++ {
			pixel(x, y)
		}
		for x := x1; x < s[2]; x++ {
			pixel(x, y)
		}
	}
}

// unit is vector (x, y, z) made a unit long.
func unit(x, y, z float64) [3]float64 {
	l := math.Sqrt(mul64(x, x) + mul64(y, y) + mul64(z, z))
	if l == 0 {
		return [3]float64{}
	}
	return [3]float64{x / l, y / l, z / l}
}

// sobel is the spec's Sobel estimate of the slope of alpha across (or
// down, if not across) at (x, y), over the pixels of area s: a neighbour
// off it is left out, and the factor grows to make up for it.
func sobel(alpha func(x, y int) int, x, y int, s [4]int, across bool) float64 {
	// u runs along the slope, v across it.
	u, v, ulo, uhi, vlo, vhi := x, y, s[0], s[2], s[1], s[3]
	if !across {
		u, v, ulo, uhi, vlo, vhi = y, x, s[1], s[3], s[0], s[2]
	}
	u0, u1 := max(u-1, ulo), min(u+1, uhi-1)
	if u0 == u1 {
		return 0
	}
	at := func(u, v int) int {
		if across {
			return alpha(u, v)
		}
		return alpha(v, u)
	}
	sum, w := 0, 0
	for dv, k := range [3]int{1, 2, 1} {
		vv := v - 1 + dv
		if vv < vlo || vv >= vhi {
			continue
		}
		sum += k * (at(u1, vv) - at(u0, vv))
		w += k
	}
	return float64(2*sum) / float64((u1-u0)*w)
}

// drawImage is feImage: its image drawn, scaled, into its rectangle.
func (r *svgRun) drawImage(out []byte, p *layout.FilterPrim) {
	clear(out)
	x := math.Round(float64(p.Sub[0] + p.V[0]))
	y := math.Round(float64(p.Sub[1] + p.V[1]))
	w, h := math.Round(float64(p.V[2])), math.Round(float64(p.V[3]))
	lim := float64(1 << 24)
	if w < 1 || h < 1 || w > lim || h > lim || math.Abs(x) > lim || math.Abs(y) > lim {
		return
	}
	c := layout.Cmd{X: int32(x), Y: int32(y), W: int32(w), H: int32(h), Mask: p.LUT}
	s := r.area(p.Sub)
	x0, x1 := max(s[0], int(c.X)), min(s[2], int(c.X+c.W))
	y0, y1 := max(s[1], int(c.Y)), min(s[3], int(c.Y+c.H))
	if x0 < x1 && y0 < y1 {
		feImage(&c, r.mem, out, 4*r.w, 0, x0, x1, y0, y1)
	}
}

package gpu

import (
	"math"
	"math/bits"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// SetUnpack sets how scripts' arrays of pixels are laid out, as
// pixelStorei's UNPACK_ parameters have it.
func (g *GL) SetUnpack(align, rowLength, imageHeight, skipPixels, skipRows, skipImages int) {
	g.unpack = unpack{align: align, rowLength: rowLength, imageHeight: imageHeight,
		skipPixels: skipPixels, skipRows: skipRows, skipImages: skipImages}
}

// readLayer reads level l, layer z of t: rows of w texels, first row
// first.
func (g *GL) readLayer(tex *wgpu.Texture, f gputypes.TextureFormat, l, z, w, h int) ([]texel, error) {
	in := texelSize(f)
	stride := uint32(w*in+255) &^ 255
	staging, err := g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: uint64(stride) * uint64(h), Usage: wgpu.BufferUsageCopyDst | wgpu.BufferUsageMapRead})
	if err != nil {
		return nil, err
	}
	defer staging.Release()
	enc, err := g.dev.CreateCommandEncoder(nil)
	if err != nil {
		return nil, err
	}
	px, err := readTextureAt(g.dev, enc, tex, staging, stride, w, h, l, z)
	if err != nil {
		return nil, err
	}
	out := make([]texel, w*h)
	for y := range h {
		for x := range w {
			out[y*w+x] = texelOf(px[y*int(stride)+x*in:], f)
		}
	}
	return out, nil
}

func srgbToLinear(v float32) float32 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return float32(math.Pow((float64(v)+0.055)/1.055, 2.4))
}

func linearToSRGB(v float32) float32 {
	if v <= 0.0031308 {
		return v * 12.92
	}
	return float32(1.055*math.Pow(float64(v), 1/2.4) - 0.055)
}

// GenerateMipmap makes the levels of the texture bound to target after
// its base level, each a box filter of the one before it, in linear
// light for sRGB textures.
func (g *GL) GenerateMipmap(target uint32) {
	t, _ := g.boundTex(target, false)
	if t == nil {
		return
	}
	base := t.base
	if base >= maxLevels || base >= t.mips || t.tex == nil {
		g.fail(InvalidOperation)
		return
	}
	b := t.images[base][0]
	f := texFmts[b.ifmt]
	switch {
	case b.ifmt == 0 || b.ifmt != t.ifmt:
		g.fail(InvalidOperation)
		return
	case f.kind == kindInt || f.kind == kindUint || f.kind == kindDepth, !g.attrs.WebGL2 && (b.w&(b.w-1) != 0 || b.h&(b.h-1) != 0):
		g.fail(InvalidOperation)
		return
	case g.attrs.WebGL2 && (!g.colorRenderable(b.ifmt) || !f.filter && !g.linear[f.tf]):
		g.fail(InvalidOperation)
		return
	}
	for face := range t.faces() {
		im := t.images[base][face]
		if im != b {
			g.fail(InvalidOperation)
			return
		}
	}
	last := min(t.mips-1, t.max)
	if !t.immutable {
		m := max(b.w, b.h)
		if t.target == Texture3D {
			m = max(m, b.d)
		}
		last = min(base+bits.Len(uint(m))-1, last)
	}
	srgb := t.tf == gputypes.TextureFormatRGBA8UnormSrgb
	for face := range t.faces() {
		sw, sh, sd := b.w, b.h, b.d
		// src holds level l's slices, which a 3D texture's next level
		// halves.
		src := make([][]texel, 0, sd)
		for z := range sd {
			layer := z
			if t.cube() {
				layer = face
			}
			px, err := g.readLayer(t.tex, t.tf, base, layer, sw, sh)
			if err != nil {
				return
			}
			if srgb {
				for i := range px {
					for k := range 3 {
						px[i].f[k] = srgbToLinear(px[i].f[k])
					}
				}
			}
			src = append(src, px)
		}
		for l := base + 1; l <= last; l++ {
			dw, dh, dd := max(sw/2, 1), max(sh/2, 1), sd
			if t.target == Texture3D {
				dd = max(sd/2, 1)
			}
			at := func(z, x, y int) texel {
				return src[min(z, sd-1)][min(y, sh-1)*sw+min(x, sw-1)]
			}
			dst := make([][]texel, dd)
			size := texelSize(t.tf)
			for z := range dd {
				out := make([]texel, dw*dh)
				data := make([]byte, dw*dh*size)
				for y := range dh {
					for x := range dw {
						var sum [4]float32
						n := float32(0)
						zs := []int{z}
						if t.target == Texture3D {
							zs = []int{2 * z, 2*z + 1}
						}
						for _, sz := range zs {
							for _, sy := range [2]int{2 * y, 2*y + 1} {
								for _, sx := range [2]int{2 * x, 2*x + 1} {
									v := at(sz, sx, sy)
									for k := range 4 {
										sum[k] += v.f[k]
									}
									n++
								}
							}
						}
						var v texel
						for k := range 4 {
							v.f[k] = sum[k] / n
						}
						out[y*dw+x] = v
						if srgb {
							for k := range 3 {
								v.f[k] = linearToSRGB(v.f[k])
							}
						}
						writeTexel(data[(y*dw+x)*size:], t.tf, v)
					}
				}
				dst[z] = out
				zz := z
				if t.cube() {
					zz = 0
				}
				g.writeTex(t, l, face, 0, 0, zz, dw, dh, 1, data)
			}
			t.images[l][face] = mipImage{dw, dh, dd, b.ifmt}
			src, sw, sh, sd = dst, dw, dh, dd
		}
	}
}

// readRect is the w×h rectangle at x, y of the read buffer, bottom row
// first, with the format it has; texels outside it are 0.
func (g *GL) readRect(x, y, w, h int) ([]texel, gputypes.TextureFormat, bool) {
	out := make([]texel, max(w, 0)*max(h, 0))
	if g.readFB == 0 {
		if g.defaultRead == None {
			g.fail(InvalidOperation)
			return nil, 0, false
		}
		f := gputypes.TextureFormatRGBA8Unorm
		px, err := g.readback()
		if err != nil {
			return out, f, true
		}
		for r := range h {
			sy := g.H - 1 - (y + r)
			for c := range w {
				sx := x + c
				if sy < 0 || sy >= g.H || sx < 0 || sx >= g.W {
					continue
				}
				v := texelOf(px[sy*int(g.stride)+sx*4:], f)
				if !g.attrs.Alpha {
					v.f[3] = 1
				}
				out[r*w+c] = v
			}
		}
		return out, f, true
	}
	c, fw, fh, ok := g.readSource()
	if !ok {
		return nil, 0, false
	}
	all, err := g.readLayer(c.tex, c.format, c.level, c.layer, fw, fh)
	if err != nil {
		return out, c.format, true
	}
	for r := range h {
		for col := range w {
			sx, sy := x+col, y+r
			if sx >= 0 && sx < fw && sy >= 0 && sy < fh {
				out[r*w+col] = all[sy*fw+sx]
			}
		}
	}
	return out, c.format, true
}

// copyable is whether a texture of ifmt may take pixels of a read buffer
// of format f: of the same kind, with no component f lacks.
func copyable(ifmt uint32, f gputypes.TextureFormat) bool {
	k := texFmts[ifmt].kind
	switch {
	case isInt(f):
		return k == kindInt
	case isUint(f):
		return k == kindUint
	case isFloat(f):
		return k == kindFloat
	}
	return k == kindNorm
}

// CopyTexImage gives level of the texture bound to target a w×h image of
// internal format internal from the w×h rectangle at x, y of the read
// buffer.
func (g *GL) CopyTexImage(target uint32, level int, internal uint32, x, y, w, h int) {
	t, face := g.boundTex(target, true)
	if t == nil {
		return
	}
	if target == Texture3D || target == Texture2DArray || target == TextureCubeMap {
		g.fail(InvalidEnum)
		return
	}
	var ifmt uint32
	switch {
	case isUnsized(internal):
		ifmt = unsized(internal, UnsignedByte)
	case g.attrs.WebGL2:
		if _, ok := texFmts[internal]; ok && texFmts[internal].kind != kindDepth {
			ifmt = internal
		}
	}
	if ifmt == 0 {
		g.fail(InvalidEnum)
		return
	}
	if t.immutable {
		g.fail(InvalidOperation)
		return
	}
	if !g.checkLevel(t, level, w, h, 1) {
		return
	}
	if g.Samples(g.readFB) > 0 {
		g.fail(InvalidOperation)
		return
	}
	px, f, ok := g.readRect(x, y, w, h)
	if !ok {
		return
	}
	if !copyable(ifmt, f) && !(isUnsized(internal) && texFmts[ifmt].kind == kindNorm && !isInt(f) && !isUint(f)) || g.copiesItself(t, level, -1) {
		g.fail(InvalidOperation)
		return
	}
	g.TexImage(target, level, internal, w, h, 1, texFmts[ifmt].format, texFmts[ifmt].types[0], Source{})
	g.copyInto(t, level, face, 0, 0, 0, w, h, px)
}

// CopyTexSubImage replaces the w×h texels at x, y, z of level of the
// texture bound to target with those at rx, ry of the read buffer.
func (g *GL) CopyTexSubImage(target uint32, level, x, y, z, rx, ry, w, h int) {
	t, face := g.boundTex(target, true)
	if t == nil {
		return
	}
	if level < 0 || level >= maxLevels {
		g.fail(InvalidValue)
		return
	}
	im := t.images[level][face]
	if im.ifmt == 0 || x < 0 || y < 0 || z < 0 || w < 0 || h < 0 || x+w > im.w || y+h > im.h || z >= im.d {
		g.fail(InvalidValue)
		return
	}
	if g.Samples(g.readFB) > 0 {
		g.fail(InvalidOperation)
		return
	}
	px, f, ok := g.readRect(rx, ry, w, h)
	if !ok {
		return
	}
	layer := -1
	if is3DTarget(t.target) {
		layer = z
	}
	if !copyable(im.ifmt, f) && !(texFmts[im.ifmt].kind == kindNorm && !isInt(f) && !isUint(f)) || g.copiesItself(t, level, layer) {
		g.fail(InvalidOperation)
		return
	}
	g.copyInto(t, level, face, x, y, z, w, h, px)
}

// copiesItself is whether the read buffer is level of t, and layer of it
// unless that is -1, which copies may not write to; any face of a cube
// map at level is, as ANGLE's formsCopyingFeedbackLoopWith has it.
func (g *GL) copiesItself(t *texture, level, layer int) bool {
	f := g.framebuffers[g.readFB]
	if f == nil || f.readBuf == None {
		return false
	}
	a := f.colors[f.readBuf-ColorAttachment0]
	return a.tex != 0 && g.textures[a.tex] == t && a.level == level && (layer < 0 || a.layer == layer)
}

// copyInto writes px, w×h texels, at x, y, z of level of t's face, with
// only the components its format has: luminance from red, alpha alone, and
// the rest 0, alpha 1.
func (g *GL) copyInto(t *texture, level, face, x, y, z, w, h int, px []texel) {
	if t.tex == nil || level >= t.mips || w == 0 || h == 0 {
		return
	}
	size := texelSize(t.tf)
	data := make([]byte, w*h*size)
	format := texFmts[t.images[level][face].ifmt].format
	for i, v := range px {
		switch format {
		case Luminance:
			v.f = [4]float32{v.f[0], v.f[0], v.f[0], 1}
		case LuminanceAlpha:
			v.f = [4]float32{v.f[0], v.f[0], v.f[0], v.f[3]}
		case Alpha:
			v.f = [4]float32{0, 0, 0, v.f[3]}
		case RGB, RGBInteger:
			v.f[3], v.i[3] = 1, 1
		case RG, RGInteger:
			v.f[2], v.f[3], v.i[2], v.i[3] = 0, 1, 0, 1
		case Red, RedInteger:
			v.f[1], v.f[2], v.f[3], v.i[1], v.i[2], v.i[3] = 0, 0, 1, 0, 0, 1
		}
		writeTexel(data[i*size:], t.tf, v)
	}
	g.writeTex(t, level, face, x, y, z, w, h, 1, data)
}

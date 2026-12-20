package gpu

import (
	"math"
	"math/bits"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// WebGL 2's texture targets and parameters.
const (
	Texture3D              = 0x806F
	Texture2DArray         = 0x8C1A
	WrapR                  = 0x8072
	TextureMinLod          = 0x813A
	TextureMaxLod          = 0x813B
	TextureBaseLevel       = 0x813C
	TextureMaxLevel        = 0x813D
	TextureCompareMode     = 0x884C
	TextureCompareFunc     = 0x884D
	CompareRefToTexture    = 0x884E
	TextureImmutableFormat = 0x912F
	TextureImmutableLevels = 0x82DF
	None                   = 0
)

// maxLevels is the number of mip levels of the largest texture.
const maxLevels = 15

// sampling is how a texture or a sampler object says to sample.
type sampling struct {
	min, mag, wrapS, wrapT, wrapR uint32
	compareMode, compareFunc      uint32
	minLod, maxLod                float32
}

func defaultSampling() sampling {
	return sampling{min: NearestMipLin, mag: Linear, wrapS: Repeat, wrapT: Repeat, wrapR: Repeat,
		compareMode: None, compareFunc: LEqual, minLod: -1000, maxLod: 1000}
}

// mipmapped is whether s's minification filter reads mip levels.
func (s sampling) mipmapped() bool { return s.min != Nearest && s.min != Linear }

// filters is whether s filters linearly.
func (s sampling) filters() bool {
	return s.mag != Nearest || s.min != Nearest && s.min != NearestMipNear
}

// A mipImage is what a level of a texture, or a face of a cube map's level,
// was given: its size and internal format, 0 if none.
type mipImage struct {
	w, h, d int
	ifmt    uint32
}

// A viewKey is a view of a texture: its dimension, mip levels and layers.
type viewKey struct {
	dim           gputypes.TextureViewDimension
	base, levels  uint32
	layer, layers uint32
	attach        bool // a view draws go to, of every aspect
}

type texture struct {
	target uint32 // the target first bound to, 0 before
	sampling
	base, max int

	// The images of its levels, each a face of a cube map's.
	images [maxLevels][6]mipImage
	// tex holds the images that fit the one of level 0: w×h, d layers of
	// an array, slices of a 3D texture or faces of a cube map.
	ifmt      uint32
	tf        gputypes.TextureFormat
	w, h, d   int
	mips      int
	tex       *wgpu.Texture
	views     map[viewKey]*wgpu.TextureView
	immutable bool
	// typ is the type its pixels were given in, which WebGL 1 has
	// texSubImage2D give again.
	typ uint32
}

func (t *texture) release() {
	for _, v := range t.views {
		v.Release()
	}
	t.views = nil
	if t.tex != nil {
		t.tex.Release()
		t.tex = nil
	}
}

func (t *texture) cube() bool { return t.target == TextureCubeMap }

// faces is the number of faces each level of t has.
func (t *texture) faces() int {
	if t.cube() {
		return 6
	}
	return 1
}

// layers is the number of layers t's image has.
func (t *texture) layers() int {
	switch t.target {
	case TextureCubeMap:
		return 6
	case Texture2DArray:
		return t.d
	}
	return 1
}

// mipSize is the size of level l of an image of w×h×d, d halving only for
// a 3D texture.
func (t *texture) mipSize(w, h, d, l int) (int, int, int) {
	w, h = max(w>>l, 1), max(h>>l, 1)
	if t.target == Texture3D {
		d = max(d>>l, 1)
	}
	return w, h, d
}

// view is the view of t of key, made on first use.
func (g *GL) view(t *texture, k viewKey) (*wgpu.TextureView, error) {
	if v := t.views[k]; v != nil {
		return v, nil
	}
	desc := &wgpu.TextureViewDescriptor{Dimension: k.dim, BaseMipLevel: k.base, MipLevelCount: k.levels,
		BaseArrayLayer: k.layer, ArrayLayerCount: k.layers}
	if isDepth(t.tf) && !k.attach {
		desc.Aspect = gputypes.TextureAspectDepthOnly
	}
	v, err := g.dev.CreateTextureView(t.tex, desc)
	if err != nil {
		return nil, err
	}
	if t.views == nil {
		t.views = map[viewKey]*wgpu.TextureView{}
	}
	t.views[k] = v
	return v, nil
}

// targetView is the view of level l and layer z of t that draws go to.
func (g *GL) targetView(t *texture, l, z int) (*wgpu.TextureView, error) {
	dim := gputypes.TextureViewDimension2D
	return g.view(t, viewKey{dim: dim, base: uint32(l), levels: 1, layer: uint32(z), layers: 1, attach: true})
}

func (g *GL) CreateTexture() uint32 {
	id := g.id()
	g.textures[id] = &texture{sampling: defaultSampling(), max: 1000}
	return id
}

func (g *GL) DeleteTexture(id uint32) {
	if t := g.textures[id]; t != nil {
		t.release()
		delete(g.textures, id)
		g.detach(id)
		for u := range g.units {
			for s := range g.units[u] {
				if g.units[u][s] == id {
					g.units[u][s] = 0
				}
			}
		}
	}
}

// slot is where target's textures are bound in a unit, -1 for no target
// the context has.
func (g *GL) slot(target uint32) int {
	switch target {
	case Texture2D:
		return 0
	case TextureCubeMap:
		return 1
	case Texture3D:
		if g.attrs.WebGL2 {
			return 2
		}
	case Texture2DArray:
		if g.attrs.WebGL2 {
			return 3
		}
	}
	return -1
}

// BindTexture binds texture id to target in the active unit. A texture
// takes the target it is first bound to.
func (g *GL) BindTexture(target, id uint32) {
	s := g.slot(target)
	if s < 0 {
		g.fail(InvalidEnum)
		return
	}
	if t := g.textures[id]; t != nil {
		if t.target != 0 && t.target != target {
			g.fail(InvalidOperation)
			return
		}
		t.target = target
	}
	g.units[g.unit][s] = id
}

// boundTex is the texture bound in the active unit to target, or for a
// face of a cube map with face, to the cube map, and the face; nil, with
// the error set, for none or another target.
func (g *GL) boundTex(target uint32, face bool) (*texture, int) {
	f := 0
	switch {
	case face && target >= TextureCubeMapPositiveX && target < TextureCubeMapPositiveX+6:
		f, target = int(target-TextureCubeMapPositiveX), TextureCubeMap
	case face && target == TextureCubeMap:
		g.fail(InvalidEnum)
		return nil, 0
	}
	s := g.slot(target)
	if s < 0 {
		g.fail(InvalidEnum)
		return nil, 0
	}
	t := g.textures[g.units[g.unit][s]]
	if t == nil {
		g.fail(InvalidOperation)
	}
	return t, f
}

// TexParameter sets parameter pname of the texture bound to target.
func (g *GL) TexParameter(target, pname uint32, v float32) {
	t, _ := g.boundTex(target, false)
	if t == nil {
		return
	}
	if pname == TextureBaseLevel || pname == TextureMaxLevel {
		if !g.attrs.WebGL2 {
			g.fail(InvalidEnum)
			return
		}
		if v < 0 {
			g.fail(InvalidValue)
			return
		}
		if pname == TextureBaseLevel {
			t.base = int(v)
		} else {
			t.max = int(v)
		}
		return
	}
	g.setSampling(&t.sampling, pname, v)
}

// setSampling sets parameter pname of s, as texParameter and
// samplerParameter do.
func (g *GL) setSampling(s *sampling, pname uint32, v float32) {
	e := uint32(v)
	okWrap := e == Repeat || e == ClampToEdge || e == MirroredRepeat
	switch pname {
	case MinFilter:
		if e < Nearest || e > Linear && (e < NearestMipNear || e > LinearMipLin) {
			g.fail(InvalidEnum)
			return
		}
		s.min = e
	case MagFilter:
		if e != Nearest && e != Linear {
			g.fail(InvalidEnum)
			return
		}
		s.mag = e
	case WrapS, WrapT, WrapR:
		if !okWrap || pname == WrapR && !g.attrs.WebGL2 {
			g.fail(InvalidEnum)
			return
		}
		switch pname {
		case WrapS:
			s.wrapS = e
		case WrapT:
			s.wrapT = e
		default:
			s.wrapR = e
		}
	case TextureMinLod, TextureMaxLod, TextureCompareMode, TextureCompareFunc:
		if !g.attrs.WebGL2 {
			g.fail(InvalidEnum)
			return
		}
		switch pname {
		case TextureMinLod:
			s.minLod = v
		case TextureMaxLod:
			s.maxLod = v
		case TextureCompareMode:
			if e != None && e != CompareRefToTexture {
				g.fail(InvalidEnum)
				return
			}
			s.compareMode = e
		default:
			if e < Never || e > Always {
				g.fail(InvalidEnum)
				return
			}
			s.compareFunc = e
		}
	default:
		g.fail(InvalidEnum)
	}
}

// TexParam is parameter pname of the texture bound to target, as
// getTexParameter has it, false with the error set if there is none.
func (g *GL) TexParam(target, pname uint32) (float32, bool) {
	t, _ := g.boundTex(target, false)
	if t == nil {
		return 0, false
	}
	v, ok := g.samplingParam(t.sampling, pname)
	if ok {
		return v, true
	}
	if g.attrs.WebGL2 {
		switch pname {
		case TextureBaseLevel:
			return float32(t.base), true
		case TextureMaxLevel:
			return float32(t.max), true
		case TextureImmutableFormat:
			return b2f(t.immutable), true
		case TextureImmutableLevels:
			if t.immutable {
				return float32(t.mips), true
			}
			return 0, true
		}
	}
	g.fail(InvalidEnum)
	return 0, false
}

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

func (g *GL) samplingParam(s sampling, pname uint32) (float32, bool) {
	switch pname {
	case MinFilter:
		return float32(s.min), true
	case MagFilter:
		return float32(s.mag), true
	case WrapS:
		return float32(s.wrapS), true
	case WrapT:
		return float32(s.wrapT), true
	}
	if !g.attrs.WebGL2 {
		return 0, false
	}
	switch pname {
	case WrapR:
		return float32(s.wrapR), true
	case TextureMinLod:
		return s.minLod, true
	case TextureMaxLod:
		return s.maxLod, true
	case TextureCompareMode:
		return float32(s.compareMode), true
	case TextureCompareFunc:
		return float32(s.compareFunc), true
	}
	return 0, false
}

// Pixels is what pixels given a texture are.
type Pixels int

const (
	Array              Pixels = iota // a script's array of the format and type given
	Bytes                            // RGBA bytes, as ImageData holds them
	PremultipliedBytes               // RGBA bytes premultiplied, as an element's are
)

// A Source is pixels given a texture: a script's array of the format and
// type given, laid out as the pixel store says, or RGBA bytes, Stride
// bytes a row, from an image, a canvas or ImageData.
type Source struct {
	Pix    []byte
	Kind   Pixels
	Stride int
}

// internalFormat is the sized internal format internal, format and typ
// give a texture, with the error to set if they give none.
func (g *GL) internalFormat(internal, format, typ uint32) (uint32, uint32) {
	if f, ok := texFmts[internal]; ok && g.attrs.WebGL2 && !isUnsized(internal) {
		if f.format != format {
			return 0, InvalidOperation
		}
		for _, t := range f.types {
			if t == typ {
				return internal, NoError
			}
		}
		return 0, InvalidOperation
	}
	if !isUnsized(internal) {
		return 0, InvalidValue
	}
	if internal != format {
		return 0, InvalidOperation
	}
	if g.attrs.WebGL2 {
		switch typ {
		case UnsignedByte, UnsignedShort4444, UnsignedShort5551, UnsignedShort565:
		default:
			return 0, InvalidOperation
		}
		if internal == SRGBExt || internal == SRGBAlphaExt {
			return 0, InvalidValue
		}
	}
	if s := unsized(format, typ); s != 0 {
		return s, NoError
	}
	return 0, InvalidOperation
}

func isUnsized(f uint32) bool {
	switch f {
	case Alpha, Luminance, LuminanceAlpha, RGB, RGBA, SRGBExt, SRGBAlphaExt:
		return true
	}
	return false
}

// texels is src, w×h×d pixels of format and typ, as texels of tf.
func (g *GL) texels(src Source, format, typ uint32, w, h, d int, tf gputypes.TextureFormat) []byte {
	if src.Kind != Array {
		px := g.rgba(src.Pix, w, h, src.Stride, RGBA, src.Kind == PremultipliedBytes)
		if (format == RGBA || format == SRGBAlphaExt) && typ == UnsignedByte &&
			(tf == gputypes.TextureFormatRGBA8Unorm || tf == gputypes.TextureFormatRGBA8UnormSrgb) {
			return px
		}
		return imageTexels(px, w, h, format, typ, tf)
	}
	if src.Pix == nil {
		return make([]byte, w*h*d*texelSize(tf))
	}
	return convert(src.Pix, g.unpack, format, typ, w, h, d, tf, g.flipY, g.premul)
}

// checkSource is whether src holds the w×h×d pixels of format and typ
// the pixel store lays out, failing as WebGL does if not.
func (g *GL) checkSource(src Source, format, typ uint32, w, h, d int) bool {
	if src.Kind != Array || src.Pix == nil {
		return true
	}
	if _, _, _, size := g.unpack.layout(format, typ, w, h, d); len(src.Pix) < size {
		g.fail(InvalidOperation)
		return false
	}
	return true
}

// TexImage gives level of the texture bound to target, or of its face
// target, a w×h×d image of internal format internal from src's pixels of
// format and typ; nil pixels are zeros.
func (g *GL) TexImage(target uint32, level int, internal uint32, w, h, d int, format, typ uint32, src Source) {
	t, face := g.boundTex(target, true)
	if t == nil {
		return
	}
	ifmt, e := g.internalFormat(internal, format, typ)
	if e != NoError {
		g.fail(e)
		return
	}
	if t.immutable {
		g.fail(InvalidOperation)
		return
	}
	if !g.checkLevel(t, level, w, h, d) || !g.checkSource(src, format, typ, w, h, d) {
		return
	}
	tf := texFmts[ifmt].tf
	if level == 0 && (t.tex == nil || w != t.w || h != t.h || d != t.d || ifmt != t.ifmt) {
		// A new base image: the images that fit the old one go with it.
		t.images = [maxLevels][6]mipImage{}
		t.images[0][face] = mipImage{w, h, d, ifmt}
		if !g.allocTexture(t, ifmt, w, h, d, 0) {
			return
		}
	}
	t.images[level][face] = mipImage{w, h, d, ifmt}
	if t.tex == nil || ifmt != t.ifmt || level >= t.mips {
		return
	}
	if ew, eh, ed := t.mipSize(t.w, t.h, t.d, level); ew != w || eh != h || ed != d {
		return
	}
	t.typ = typ
	if w > 0 && h > 0 && d > 0 && !isDepth(tf) {
		g.writeTex(t, level, face, 0, 0, 0, w, h, d, g.texels(src, format, typ, w, h, d, tf))
	}
}

// imageTexels is px, w×h RGBA bytes of an image, a canvas or ImageData,
// as texels of tf given in format and typ: with the components format
// has, and as few bits as a packed type has.
func imageTexels(px []byte, w, h int, format, typ uint32, tf gputypes.TextureFormat) []byte {
	size := texelSize(tf)
	out := make([]byte, w*h*size)
	var depth [4]uint
	switch typ {
	case UnsignedShort4444:
		depth = [4]uint{4, 4, 4, 4}
	case UnsignedShort5551:
		depth = [4]uint{5, 5, 5, 1}
	case UnsignedShort565:
		depth = [4]uint{5, 6, 5, 0}
	}
	for i := range w * h {
		t := readTexel(px[4*i:], RGBA, UnsignedByte)
		f, n := t.f, t.i
		switch format {
		case Red, RedInteger:
			f, n = [4]float32{f[0], 0, 0, 1}, [4]uint32{n[0], 0, 0, 1}
		case RG, RGInteger:
			f, n = [4]float32{f[0], f[1], 0, 1}, [4]uint32{n[0], n[1], 0, 1}
		case RGB, RGBInteger, SRGBExt:
			f[3], n[3] = 1, 1
		case Alpha:
			f = [4]float32{0, 0, 0, f[3]}
		case Luminance:
			f = [4]float32{f[0], f[0], f[0], 1}
		case LuminanceAlpha:
			f = [4]float32{f[0], f[0], f[0], f[3]}
		}
		for k, b := range depth {
			if b > 0 {
				m := float32(uint32(1)<<b - 1)
				f[k] = float32(math.RoundToEven(float64(f[k]*m))) / m
			}
		}
		writeTexel(out[i*size:], tf, texel{f, n})
	}
	return out
}

// checkLevel is whether level and a w×h×d image fit t, failing as GL does
// if not.
func (g *GL) checkLevel(t *texture, level, w, h, d int) bool {
	maxSize := 8192
	if t.target == Texture3D {
		maxSize = 2048
	}
	switch {
	case level < 0 || level >= maxLevels || w < 0 || h < 0 || d < 0:
	case w > maxSize>>level || h > maxSize>>level:
	case t.target == Texture3D && d > maxSize>>level, t.target == Texture2DArray && d > 2048:
	case t.cube() && w != h:
	case !g.attrs.WebGL2 && level > 0 && (w&(w-1) != 0 || h&(h-1) != 0):
	default:
		return true
	}
	g.fail(InvalidValue)
	return false
}

// allocTexture makes t's image w×h×d of ifmt, with levels mip levels, or
// for 0 as many as its size has; the images it had go.
func (g *GL) allocTexture(t *texture, ifmt uint32, w, h, d, levels int) bool {
	t.release()
	t.ifmt, t.tf, t.w, t.h, t.d = ifmt, texFmts[ifmt].tf, w, h, d
	if levels == 0 {
		m := max(w, h)
		if t.target == Texture3D {
			m = max(m, d)
		}
		levels = bits.Len(uint(max(m, 1)))
	}
	t.mips = levels
	if w == 0 || h == 0 || d == 0 || !g.open() {
		return false
	}
	dim, depth := gputypes.TextureDimension2D, uint32(t.layers())
	if t.target == Texture3D {
		dim, depth = gputypes.TextureDimension3D, uint32(d)
	}
	usage := gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopySrc
	if renderable(t.tf) {
		usage |= gputypes.TextureUsageRenderAttachment
	}
	usage |= gputypes.TextureUsageCopyDst
	var err error
	t.tex, err = g.dev.CreateTexture(&wgpu.TextureDescriptor{Size: wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: depth},
		MipLevelCount: uint32(levels), SampleCount: 1, Dimension: dim, Format: t.tf, Usage: usage})
	if err != nil {
		t.tex = nil
		g.fail(OutOfMemory)
		return false
	}
	// WebGL's textures start out zero, which WebGPU's only are on some
	// backends.
	if !isDepth(t.tf) {
		for l := range levels {
			lw, lh, ld := max(w>>l, 1), max(h>>l, 1), int(depth)
			if t.target == Texture3D {
				ld = max(d>>l, 1)
			}
			g.writeTex(t, l, 0, 0, 0, 0, lw, lh, ld, make([]byte, lw*lh*ld*texelSize(t.tf)))
		}
	}
	return true
}

// renderable is whether textures of f can be drawn into.
func renderable(f gputypes.TextureFormat) bool {
	switch f {
	case gputypes.TextureFormatR8Snorm, gputypes.TextureFormatRG8Snorm, gputypes.TextureFormatRGBA8Snorm,
		gputypes.TextureFormatRGB9E5Ufloat, gputypes.TextureFormatRG11B10Ufloat:
		return false
	}
	return true
}

// writeTex writes data, w×h×d texels, at x, y, z of level l of t's face.
func (g *GL) writeTex(t *texture, l, face, x, y, z, w, h, d int, data []byte) {
	if t.cube() {
		z = face
	}
	dst := wgpu.ImageCopyTexture{Texture: t.tex, MipLevel: uint32(l), Origin: wgpu.Origin3D{X: uint32(x), Y: uint32(y), Z: uint32(z)}}
	layout := wgpu.ImageDataLayout{BytesPerRow: uint32(w * texelSize(t.tf)), RowsPerImage: uint32(h)}
	size := wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: uint32(d)}
	if webGLDevice.backend == gputypes.BackendMetal && texFmts[t.ifmt].kind != kindDepth && g.writeStaged(t, dst, data, layout, size) {
		return
	}
	g.dev.Queue().WriteTexture(&dst, data, &layout, &size)
}

// writeStaged writes data into dst through a texture of its own and a
// copy the GPU makes after the work submitted before. gogpu's Metal
// backend writes a texture with the CPU at once, as the work before it
// may still draw into the texture, and on a virtual Apple GPU over what
// that work drew into its other images.
func (g *GL) writeStaged(t *texture, dst wgpu.ImageCopyTexture, data []byte, layout wgpu.ImageDataLayout, size wgpu.Extent3D) bool {
	dim := gputypes.TextureDimension2D
	if t.target == Texture3D {
		dim = gputypes.TextureDimension3D
	}
	tmp, err := g.dev.CreateTexture(&wgpu.TextureDescriptor{Size: size, MipLevelCount: 1, SampleCount: 1, Dimension: dim, Format: t.tf,
		Usage: wgpu.TextureUsageCopyDst | wgpu.TextureUsageCopySrc})
	if err != nil {
		return false
	}
	defer tmp.Release()
	if g.dev.Queue().WriteTexture(&wgpu.ImageCopyTexture{Texture: tmp}, data, &layout, &size) != nil {
		return false
	}
	enc, err := g.dev.CreateCommandEncoder(nil)
	if err != nil {
		return false
	}
	enc.CopyTextureToTexture(tmp, t.tex, []wgpu.TextureCopy{{Source: wgpu.ImageCopyTexture{Texture: tmp}, Destination: dst, Size: size}})
	g.submit(enc)
	return true
}

// TexSubImage replaces the w×h×d pixels at x, y, z of level of the texture
// bound to target, or of its face target, with src's of format and typ.
func (g *GL) TexSubImage(target uint32, level, x, y, z, w, h, d int, format, typ uint32, src Source) {
	t, face := g.boundTex(target, true)
	if t == nil {
		return
	}
	if level < 0 || level >= maxLevels {
		g.fail(InvalidValue)
		return
	}
	im := t.images[level][face]
	if im.ifmt == 0 || x < 0 || y < 0 || z < 0 || w < 0 || h < 0 || d < 0 || x+w > im.w || y+h > im.h || z+d > im.d {
		g.fail(InvalidValue)
		return
	}
	f := texFmts[im.ifmt]
	if g.attrs.WebGL2 {
		ok := f.format == format || isUnsized(format) && unsized(format, typ) == im.ifmt
		if ok {
			ok = false
			for _, ty := range f.types {
				ok = ok || ty == typ
			}
			if isUnsized(format) {
				ok = unsized(format, typ) == im.ifmt || f.format == format && ok
			}
		}
		if !ok {
			g.fail(InvalidOperation)
			return
		}
	} else if typ != t.typ || unsized(format, typ) != im.ifmt {
		g.fail(InvalidOperation)
		return
	}
	if !g.checkSource(src, format, typ, w, h, d) || t.tex == nil || im.ifmt != t.ifmt || level >= t.mips || w == 0 || h == 0 || d == 0 || isDepth(t.tf) {
		return
	}
	g.writeTex(t, level, face, x, y, z, w, h, d, g.texels(src, format, typ, w, h, d, t.tf))
}

// TexStorage gives the texture bound to target levels mip levels of a
// w×h×d image of internal, which its images keep from then on.
func (g *GL) TexStorage(target uint32, levels int, internal uint32, w, h, d int) {
	t, _ := g.boundTex(target, false)
	if t == nil {
		return
	}
	f, ok := texFmts[internal]
	switch {
	case !ok || isUnsized(internal) || internal == Alpha8 || internal == Luminance8 || internal == Luminance8Alpha8 ||
		internal >= Alpha32F && internal <= LuminanceAlpha16F:
		g.fail(InvalidEnum)
		return
	case t.immutable:
		g.fail(InvalidOperation)
		return
	case levels < 1 || w < 1 || h < 1 || d < 1:
		g.fail(InvalidValue)
		return
	}
	m := max(w, h)
	if t.target == Texture3D {
		m = max(m, d)
	}
	if levels > bits.Len(uint(m)) {
		g.fail(InvalidOperation)
		return
	}
	if !g.checkLevel(t, 0, w, h, d) {
		return
	}
	t.images = [maxLevels][6]mipImage{}
	for l := range levels {
		lw, lh, ld := t.mipSize(w, h, d, l)
		for f := range t.faces() {
			t.images[l][f] = mipImage{lw, lh, ld, internal}
		}
	}
	t.immutable = true
	t.typ = f.types[0]
	g.allocTexture(t, internal, w, h, d, levels)
}

// levelRange is the mip levels of t sampling reads with s: its base
// level and the last.
func (t *texture) levelRange(s sampling) (base, last int) {
	if t.immutable {
		base = min(max(t.base, 0), t.mips-1)
		last = min(max(t.max, base), t.mips-1)
	} else {
		base = min(t.base, maxLevels-1)
		im := t.images[base][0]
		m := max(im.w, im.h)
		if t.target == Texture3D {
			m = max(m, im.d)
		}
		last = min(base+bits.Len(uint(max(m, 1)))-1, t.max, maxLevels-1)
	}
	if !s.mipmapped() {
		last = base
	}
	return base, last
}

// complete is whether sampling t with s reads its images, as GL ES 3.0
// §3.8.13 and WebGL 1's rules for textures whose sizes are no power of
// two have it: an incomplete texture reads as none.
func (g *GL) complete(t *texture, s sampling) bool {
	if t == nil || t.tex == nil {
		return false
	}
	base, last := t.levelRange(s)
	if base >= t.mips {
		return false
	}
	b := t.images[base][0]
	if b.ifmt != t.ifmt || b.w == 0 || b.h == 0 || b.d == 0 {
		return false
	}
	for l := base; l <= last; l++ {
		ew, eh, ed := t.mipSize(b.w, b.h, b.d, l-base)
		if l >= t.mips {
			return false
		}
		for f := range t.faces() {
			im := t.images[l][f]
			if im.ifmt != b.ifmt || im.w != ew || im.h != eh || im.d != ed {
				return false
			}
		}
	}
	if !g.attrs.WebGL2 && (b.w&(b.w-1) != 0 || b.h&(b.h-1) != 0) &&
		(s.mipmapped() || s.wrapS != ClampToEdge || s.wrapT != ClampToEdge) {
		return false
	}
	if s.filters() && !g.filterable(t.ifmt, s) {
		return false
	}
	return true
}

// filterable is whether textures of ifmt filter linearly when sampled with
// s: floats once their linear filtering extension is enabled, depth only
// when compared.
func (g *GL) filterable(ifmt uint32, s sampling) bool {
	f := texFmts[ifmt]
	switch f.kind {
	case kindInt, kindUint:
		return false
	case kindDepth:
		return s.compareMode == CompareRefToTexture
	case kindFloat:
		if !g.attrs.WebGL2 || !f.filter {
			return g.linear[f.tf]
		}
	}
	return true
}

// unfilterable is whether t is sampled as a texture the device cannot
// filter: 32-bit floats without float32-filterable, and depth read
// without comparing.
func (g *GL) unfilterable(t *texture, s sampling) bool {
	switch t.tf {
	case gputypes.TextureFormatR32Float, gputypes.TextureFormatRG32Float, gputypes.TextureFormatRGBA32Float:
		return !g.dev.Features().Contains(gputypes.FeatureFloat32Filterable)
	}
	return isDepth(t.tf) && s.compareMode != CompareRefToTexture
}

func filter(f uint32) gputypes.FilterMode {
	if f == Nearest || f == NearestMipNear || f == NearestMipLin {
		return gputypes.FilterModeNearest
	}
	return gputypes.FilterModeLinear
}

func mipFilter(f uint32) gputypes.FilterMode {
	if f == NearestMipLin || f == LinearMipLin {
		return gputypes.FilterModeLinear
	}
	return gputypes.FilterModeNearest
}

func wrap(w uint32) gputypes.AddressMode {
	switch w {
	case ClampToEdge:
		return gputypes.AddressModeClampToEdge
	case MirroredRepeat:
		return gputypes.AddressModeMirrorRepeat
	}
	return gputypes.AddressModeRepeat
}

// samplerFor is the sampler of s, filtering only when filtering is set,
// comparing when compare is.
func (g *GL) samplerFor(s sampling, filtering, compare bool) (*wgpu.Sampler, error) {
	k := samplerKey{s, filtering, compare}
	if sm := g.samplers[k]; sm != nil {
		return sm, nil
	}
	d := &wgpu.SamplerDescriptor{AddressModeU: wrap(s.wrapS), AddressModeV: wrap(s.wrapT), AddressModeW: wrap(s.wrapR),
		MagFilter: filter(s.mag), MinFilter: filter(s.min), MipmapFilter: mipFilter(s.min),
		LodMinClamp: max(s.minLod, 0), LodMaxClamp: min(max(s.maxLod, 0), 32)}
	if !s.mipmapped() {
		d.LodMinClamp, d.LodMaxClamp = 0, 0
		if s.mag == Linear && s.min == Nearest {
			// GL magnifies at a level of detail of 0; with no mip levels
			// that is what a clamp to 0 leaves.
			d.LodMaxClamp = 0
		}
	}
	if !filtering {
		d.MagFilter, d.MinFilter, d.MipmapFilter = gputypes.FilterModeNearest, gputypes.FilterModeNearest, gputypes.FilterModeNearest
	}
	if compare {
		d.Compare = compareFn[s.compareFunc]
	}
	if d.LodMaxClamp < d.LodMinClamp {
		d.LodMaxClamp = d.LodMinClamp
	}
	sm, err := g.dev.CreateSampler(d)
	if err != nil {
		return nil, err
	}
	if g.samplers == nil {
		g.samplers = map[samplerKey]*wgpu.Sampler{}
	}
	g.samplers[k] = sm
	return sm, nil
}

type samplerKey struct {
	sampling
	filtering, compare bool
}

// sampleView is the view of t that sampling with s reads, of dimension dim.
func (g *GL) sampleView(t *texture, s sampling, dim gputypes.TextureViewDimension) (*wgpu.TextureView, error) {
	base, last := t.levelRange(s)
	return g.view(t, viewKey{dim: dim, base: uint32(base), levels: uint32(last - base + 1), layer: 0, layers: uint32(max(t.layers(), 1))})
}

// A blankKey is a texture a sampler of a dimension and kind reads when its
// texture is incomplete or missing.
type blankKey struct {
	target uint32
	kind   fmtKind
}

// blankTex is the texture with one texel of (0, 0, 0, 1) that a sampler of
// target and kind reads when it has no complete texture.
func (g *GL) blankTex(target uint32, kind fmtKind) *texture {
	k := blankKey{target, kind}
	if t := g.blanks[k]; t != nil {
		return t
	}
	t := &texture{target: target, sampling: defaultSampling(), max: 1000}
	t.min = Nearest
	ifmt := map[fmtKind]uint32{kindNorm: RGBA8, kindFloat: RGBA8, kindInt: RGBA32I, kindUint: RGBA32UI, kindDepth: DepthComponent32F}[kind]
	if !g.allocTexture(t, ifmt, 1, 1, 1, 1) {
		return nil
	}
	for f := range t.faces() {
		t.images[0][f] = mipImage{1, 1, 1, ifmt}
		var px []byte
		switch kind {
		case kindDepth:
			continue
		case kindInt, kindUint:
			px = []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0}
		default:
			px = []byte{0, 0, 0, 255}
		}
		g.writeTex(t, 0, f, 0, 0, 0, 1, 1, 1, px)
	}
	if g.blanks == nil {
		g.blanks = map[blankKey]*texture{}
	}
	g.blanks[k] = t
	return t
}

// A samplerObj is a WebGL 2 sampler object: sampling that, bound to a
// unit, replaces that of the textures read through it.
type samplerObj struct {
	sampling sampling
}

// readsAs is whether a sampler reading values of kind may read a texture
// of format f sampled by s: floats from normalized, float and uncompared
// depth textures, integers from integer ones, and compared depth from
// depth textures that compare.
func readsAs(f gputypes.TextureFormat, kind fmtKind, s sampling) bool {
	switch kind {
	case kindInt:
		return isInt(f)
	case kindUint:
		return isUint(f)
	case kindDepth:
		return isDepth(f) && s.compareMode != None
	}
	return !isInt(f) && !isUint(f) && (!isDepth(f) || s.compareMode == None)
}

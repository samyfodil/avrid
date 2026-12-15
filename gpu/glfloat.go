package gpu

import (
	"encoding/binary"
	"math"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

const (
	HalfFloatOES      = 0x8D61
	UnsignedShort4444 = 0x8033
	UnsignedShort5551 = 0x8034
	UnsignedShort565  = 0x8363

	RGBA32F = 0x8814 // WEBGL_color_buffer_float's renderbuffer format
	RGBA16F = 0x881A // EXT_color_buffer_half_float's
)

// texFormat is the format of a texture given pixels of type typ: 32- or
// 16-bit floats for OES_texture_float's and OES_texture_half_float's
// types, else bytes, which the packed 16-bit types unpack to.
func texFormat(typ uint32) gputypes.TextureFormat {
	switch typ {
	case Float:
		return gputypes.TextureFormatRGBA32Float
	case HalfFloatOES:
		return gputypes.TextureFormatRGBA16Float
	}
	return gputypes.TextureFormatRGBA8Unorm
}

// texelSize is the size of a pixel of format.
func texelSize(f gputypes.TextureFormat) int {
	switch f {
	case gputypes.TextureFormatRGBA32Float:
		return 16
	case gputypes.TextureFormatRGBA16Float:
		return 8
	}
	return 4
}

func isFloat(f gputypes.TextureFormat) bool {
	return f == gputypes.TextureFormatRGBA32Float || f == gputypes.TextureFormatRGBA16Float
}

// RowBytes is the size of a row of w pixels of format and type in a
// script's array.
func RowBytes(format, typ uint32, w int) int {
	n := map[uint32]int{Alpha: 1, Luminance: 1, LuminanceAlpha: 2, RGB: 3, RGBA: 4}[linearFormat(format)]
	switch typ {
	case Float:
		return 4 * n * w
	case HalfFloatOES:
		return 2 * n * w
	case UnsignedShort4444, UnsignedShort5551, UnsignedShort565:
		return 2 * w
	}
	return n * w
}

// Pixels is what pixels given a texture are.
type Pixels int

const (
	Array              Pixels = iota // a script's array of the format and type given
	Bytes                            // RGBA bytes, as ImageData holds them
	PremultipliedBytes               // RGBA bytes premultiplied, as an element's are
)

// texels is pix, w×h pixels in rows stride bytes apart, as a texture of
// type typ holds them: unpacked, turned over and premultiplied as the
// pixel store says.
func (g *GL) texels(pix []byte, w, h, stride int, format, typ uint32, kind Pixels) []byte {
	float := typ == Float || typ == HalfFloatOES
	switch {
	case kind != Array && float:
		return widen(g.rgba(pix, w, h, stride, RGBA, kind == PremultipliedBytes), typ)
	case kind != Array:
		return g.rgba(pix, w, h, stride, RGBA, kind == PremultipliedBytes)
	case typ == UnsignedShort4444 || typ == UnsignedShort5551 || typ == UnsignedShort565:
		return g.rgba(unpack16(pix, w, h, stride, typ), w, h, 4*w, RGBA, false)
	case !float:
		return g.rgba(pix, w, h, stride, format, false)
	}
	n := map[uint32]int{Alpha: 1, Luminance: 1, LuminanceAlpha: 2, RGB: 3, RGBA: 4}[format]
	size := 4
	if typ == HalfFloatOES {
		size = 2
	}
	out := make([]byte, w*h*4*size)
	for y := range h {
		sy := y
		if g.flipY {
			sy = h - 1 - y
		}
		row := pix[sy*stride:]
		for x := range w {
			get := func(i int) float32 {
				o := (x*n + i) * size
				if size == 4 {
					return math.Float32frombits(binary.LittleEndian.Uint32(row[o:]))
				}
				return halfToFloat(binary.LittleEndian.Uint16(row[o:]))
			}
			var c [4]float32
			switch format {
			case Alpha:
				c = [4]float32{0, 0, 0, get(0)}
			case Luminance:
				c = [4]float32{get(0), get(0), get(0), 1}
			case LuminanceAlpha:
				c = [4]float32{get(0), get(0), get(0), get(1)}
			case RGB:
				c = [4]float32{get(0), get(1), get(2), 1}
			default:
				c = [4]float32{get(0), get(1), get(2), get(3)}
			}
			if g.premul {
				for k := range 3 {
					c[k] *= c[3]
				}
			}
			putTexel(out[(y*w+x)*4*size:], c, size)
		}
	}
	return out
}

func putTexel(d []byte, c [4]float32, size int) {
	for k, v := range c {
		if size == 4 {
			binary.LittleEndian.PutUint32(d[4*k:], math.Float32bits(v))
		} else {
			binary.LittleEndian.PutUint16(d[2*k:], floatToHalf(v))
		}
	}
}

// unpack16 is w×h pixels of a packed 16-bit type as RGBA bytes.
func unpack16(pix []byte, w, h, stride int, typ uint32) []byte {
	out := make([]byte, w*h*4)
	// bits widens a field of n bits to a byte, as GL maps it to [0, 1].
	bits := func(v uint16, shift, n uint) byte {
		m := uint32(1)<<n - 1
		return byte((uint32(v>>shift)&m*255 + m/2) / m)
	}
	for y := range h {
		for x := range w {
			v := binary.LittleEndian.Uint16(pix[y*stride+2*x:])
			d := out[(y*w+x)*4:]
			switch typ {
			case UnsignedShort565:
				d[0], d[1], d[2], d[3] = bits(v, 11, 5), bits(v, 5, 6), bits(v, 0, 5), 255
			case UnsignedShort4444:
				d[0], d[1], d[2], d[3] = bits(v, 12, 4), bits(v, 8, 4), bits(v, 4, 4), bits(v, 0, 4)
			default:
				d[0], d[1], d[2], d[3] = bits(v, 11, 5), bits(v, 6, 5), bits(v, 1, 5), bits(v, 0, 1)
			}
		}
	}
	return out
}

// widen is RGBA bytes as texels of typ.
func widen(px []byte, typ uint32) []byte {
	size := 4
	if typ == HalfFloatOES {
		size = 2
	}
	out := make([]byte, len(px)*size)
	for i := 0; i < len(px); i += 4 {
		putTexel(out[i*size:], [4]float32{float32(px[i]) / 255, float32(px[i+1]) / 255, float32(px[i+2]) / 255, float32(px[i+3]) / 255}, size)
	}
	return out
}

func halfToFloat(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp, man := uint32(h>>10)&0x1f, uint32(h)&0x3ff
	switch {
	case exp == 0x1f:
		return math.Float32frombits(sign | 0xff<<23 | man<<13)
	case exp != 0:
		return math.Float32frombits(sign | (exp+112)<<23 | man<<13)
	case man == 0:
		return math.Float32frombits(sign)
	}
	v := float32(man) / (1 << 24)
	if sign != 0 {
		return -v
	}
	return v
}

// floatToHalf rounds f to the nearest half float, ties to even.
func floatToHalf(f float32) uint16 {
	b := math.Float32bits(f)
	sign := uint16(b>>16) & 0x8000
	exp, man := int32(b>>23)&0xff, b&0x7fffff
	if exp == 0xff {
		if man != 0 {
			return sign | 0x7e00
		}
		return sign | 0x7c00
	}
	e := exp - 112
	if e >= 0x1f {
		return sign | 0x7c00
	}
	if e <= 0 {
		if e < -10 {
			return sign
		}
		man |= 0x800000
		shift := uint32(14 - e)
		h := man >> shift
		rest := man & (1<<shift - 1)
		if half := uint32(1) << (shift - 1); rest > half || rest == half && h&1 != 0 {
			h++
		}
		return sign | uint16(h)
	}
	h := uint32(e)<<10 | man>>13
	if rest := man & 0x1fff; rest > 0x1000 || rest == 0x1000 && h&1 != 0 {
		h++
	}
	return sign | uint16(h)
}

// complete is whether t samples, as WebGL 1 has it: a float texture that
// filters linearly only once its linear filtering extension is enabled.
func (g *GL) complete(t *texture) bool {
	f := t.format()
	if !isFloat(f) || g.linear[f] {
		return true
	}
	return t.mag == Nearest && (t.min == Nearest || t.min == NearestMipNear)
}

// unfilterable is whether t is bound as a texture the device cannot filter,
// as 32-bit floats are without float32-filterable.
func (g *GL) unfilterable(t *texture) bool {
	return t.format() == gputypes.TextureFormatRGBA32Float && !g.dev.Features().Contains(gputypes.FeatureFloat32Filterable)
}

// LinearFloat is whether OES_texture_float_linear can be offered: whether
// the device filters 32-bit float textures.
func (g *GL) LinearFloat() bool {
	return g.open() && g.dev.Features().Contains(gputypes.FeatureFloat32Filterable)
}

// EnableLinear enables filtering textures of type typ linearly, as
// OES_texture_float_linear and OES_texture_half_float_linear do, false
// if the device cannot.
func (g *GL) EnableLinear(typ uint32) bool {
	if typ == Float && !g.LinearFloat() {
		return false
	}
	g.linear[texFormat(typ)] = true
	return true
}

// A variant is how a program draws with the samplers of a mask, bits of
// its samplers, reading 32-bit float textures the device cannot filter:
// those take unfilterable textures and non-filtering samplers, in a bind
// group of their own, as wgpu refuses one that holds them with any
// filtering sampler.
type variant struct {
	layout [2]*wgpu.BindGroupLayout
	pl     *wgpu.PipelineLayout
	mod    [2]*wgpu.ShaderModule
}

func (v *variant) release() {
	v.pl.Release()
	for i := range 2 {
		if v.layout[i] != nil {
			v.layout[i].Release()
		}
		v.mod[i].Release()
	}
}

func (g *GL) variantFor(l *linked, mask uint64) (*variant, error) {
	if mask == 0 {
		return &variant{layout: [2]*wgpu.BindGroupLayout{l.layout}, pl: l.pl, mod: l.mod}, nil
	}
	if v := l.variants[mask]; v != nil {
		return v, nil
	}
	split := map[uint32]bool{}
	names := map[string]bool{}
	for i, u := range l.samplers {
		if mask&(1<<i) != 0 {
			img, smp := u.bindings()
			split[img.Binding], split[smp.Binding], names[u.name] = true, true, true
		}
	}
	var entries [2][]gputypes.BindGroupLayoutEntry
	for _, e := range l.entries {
		switch {
		case !split[e.Binding]:
			entries[0] = append(entries[0], e)
		case e.Texture != nil:
			tl := *e.Texture
			tl.SampleType = gputypes.TextureSampleTypeUnfilterableFloat
			e.Texture = &tl
			entries[1] = append(entries[1], e)
		default:
			e.Sampler = &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeNonFiltering}
			entries[1] = append(entries[1], e)
		}
	}
	v := &variant{}
	var err error
	if v.mod, err = g.modules(l.program, l.bindings, names); err != nil {
		return nil, err
	}
	for i := range 2 {
		if v.layout[i], err = g.dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: entries[i]}); err != nil {
			return nil, err
		}
	}
	if v.pl, err = g.dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: v.layout[:]}); err != nil {
		return nil, err
	}
	if l.variants == nil {
		l.variants = map[uint64]*variant{}
	}
	l.variants[mask] = v
	return v, nil
}

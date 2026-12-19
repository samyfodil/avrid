package gpu

import (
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
	if typ == Float {
		g.linear[gputypes.TextureFormatRGBA32Float] = true
		g.linear[gputypes.TextureFormatRG32Float] = true
		g.linear[gputypes.TextureFormatR32Float] = true
	} else {
		g.linear[gputypes.TextureFormatRGBA16Float] = true
	}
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

// group1 names the samplers of l a mask puts in bind group 1.
func group1(l *linked, mask uint64) map[string]bool {
	names := map[string]bool{}
	for i, u := range l.samplers {
		if mask&(1<<i) != 0 {
			names[u.name] = true
		}
	}
	return names
}

// A vertexBuf is a buffer a draw reads vertices from, from offset.
type vertexBuf struct {
	buf    *wgpu.Buffer
	offset uint64
}

func (g *GL) variantFor(l *linked, mask uint64) (*variant, error) {
	if mask == 0 {
		return &variant{layout: [2]*wgpu.BindGroupLayout{l.layout}, pl: l.pl, mod: l.mod}, nil
	}
	if v := l.variants[mask]; v != nil {
		return v, nil
	}
	split := map[uint32]bool{}
	for i, u := range l.samplers {
		if mask&(1<<i) != 0 {
			img, smp := u.bindings()
			split[img.Binding], split[smp.Binding] = true, true
		}
	}
	names := group1(l, mask)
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

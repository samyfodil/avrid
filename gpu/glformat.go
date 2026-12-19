package gpu

import (
	"encoding/binary"
	"math"

	"github.com/gogpu/gputypes"
)

// WebGL 2's formats and types.
const (
	Red                      = 0x1903
	RG                       = 0x8227
	RedInteger               = 0x8D94
	RGInteger                = 0x8228
	RGBInteger               = 0x8D98
	RGBAInteger              = 0x8D99
	DepthComponent           = 0x1902
	HalfFloat                = 0x140B
	UnsignedInt2101010Rev    = 0x8368
	Int2101010Rev            = 0x8D9F
	UnsignedInt10F11F11FRev  = 0x8C3B
	UnsignedInt5999Rev       = 0x8C3E
	UnsignedInt248           = 0x84FA
	Float32UnsignedInt248Rev = 0x8DAD

	R8                = 0x8229
	R8Snorm           = 0x8F94
	R16F              = 0x822D
	R32F              = 0x822E
	R8UI              = 0x8232
	R8I               = 0x8231
	R16UI             = 0x8234
	R16I              = 0x8233
	R32UI             = 0x8236
	R32I              = 0x8235
	RG8               = 0x822B
	RG8Snorm          = 0x8F95
	RG16F             = 0x822F
	RG32F             = 0x8230
	RG8UI             = 0x8238
	RG8I              = 0x8237
	RG16UI            = 0x823A
	RG16I             = 0x8239
	RG32UI            = 0x823C
	RG32I             = 0x823B
	RGB8              = 0x8051
	SRGB8             = 0x8C41
	RGB8Snorm         = 0x8F96
	R11FG11FB10F      = 0x8C3A
	RGB9E5            = 0x8C3D
	RGB16F            = 0x881B
	RGB32F            = 0x8815
	RGB8UI            = 0x8D7D
	RGB8I             = 0x8D8F
	RGB16UI           = 0x8D77
	RGB16I            = 0x8D89
	RGB32UI           = 0x8D71
	RGB32I            = 0x8D83
	RGBA8             = 0x8058
	RGBA8Snorm        = 0x8F97
	RGB10A2           = 0x8059
	RGB10A2UI         = 0x906F
	RGBA8UI           = 0x8D7C
	RGBA8I            = 0x8D8E
	RGBA16UI          = 0x8D76
	RGBA16I           = 0x8D88
	RGBA32UI          = 0x8D70
	RGBA32I           = 0x8D82
	DepthComponent24  = 0x81A6
	DepthComponent32F = 0x8CAC
	Depth24Stencil8   = 0x88F0
	Depth32FStencil8  = 0x8CAD

	// The formats EXT_texture_storage gives the unsized luminance and alpha
	// formats, which ES 3.0 calls their effective internal formats.
	Alpha8            = 0x803C
	Luminance8        = 0x8040
	Luminance8Alpha8  = 0x8045
	Alpha32F          = 0x8816
	Luminance32F      = 0x8818
	LuminanceAlpha32F = 0x8819
	Alpha16F          = 0x881C
	Luminance16F      = 0x881E
	LuminanceAlpha16F = 0x881F
)

// A fmtKind is what a format's values are.
type fmtKind int

const (
	kindNorm fmtKind = iota // fixed point, normalized
	kindFloat
	kindInt
	kindUint
	kindDepth
)

// A texFmt is what a sized internal format is: the WebGPU format its
// images are made with, the format pixels come in for it and the types
// they may have, what its values are, and whether filtering reads it and
// drawing writes it.
type texFmt struct {
	tf     gputypes.TextureFormat
	format uint32
	types  []uint32
	kind   fmtKind
	filter bool
	render bool
}

// texFmts are the sized internal formats of GLSL ES 3.0's table 3.13,
// with those that format and type give an unsized internal format. A
// format the device has no image format for is kept in a wider one: the
// RGB formats in RGBA ones, luminance and alpha in RGBA, the packed 16-bit
// ones in bytes, and every depth format in 32-bit floats.
var texFmts = map[uint32]texFmt{
	R8:                {gputypes.TextureFormatR8Unorm, Red, []uint32{UnsignedByte}, kindNorm, true, true},
	R8Snorm:           {gputypes.TextureFormatR8Snorm, Red, []uint32{Byte}, kindNorm, true, false},
	R16F:              {gputypes.TextureFormatR16Float, Red, []uint32{HalfFloat, Float}, kindFloat, true, false},
	R32F:              {gputypes.TextureFormatR32Float, Red, []uint32{Float}, kindFloat, false, false},
	R8UI:              {gputypes.TextureFormatR8Uint, RedInteger, []uint32{UnsignedByte}, kindUint, false, true},
	R8I:               {gputypes.TextureFormatR8Sint, RedInteger, []uint32{Byte}, kindInt, false, true},
	R16UI:             {gputypes.TextureFormatR16Uint, RedInteger, []uint32{UnsignedShort}, kindUint, false, true},
	R16I:              {gputypes.TextureFormatR16Sint, RedInteger, []uint32{Short}, kindInt, false, true},
	R32UI:             {gputypes.TextureFormatR32Uint, RedInteger, []uint32{UnsignedInt}, kindUint, false, true},
	R32I:              {gputypes.TextureFormatR32Sint, RedInteger, []uint32{Int}, kindInt, false, true},
	RG8:               {gputypes.TextureFormatRG8Unorm, RG, []uint32{UnsignedByte}, kindNorm, true, true},
	RG8Snorm:          {gputypes.TextureFormatRG8Snorm, RG, []uint32{Byte}, kindNorm, true, false},
	RG16F:             {gputypes.TextureFormatRG16Float, RG, []uint32{HalfFloat, Float}, kindFloat, true, false},
	RG32F:             {gputypes.TextureFormatRG32Float, RG, []uint32{Float}, kindFloat, false, false},
	RG8UI:             {gputypes.TextureFormatRG8Uint, RGInteger, []uint32{UnsignedByte}, kindUint, false, true},
	RG8I:              {gputypes.TextureFormatRG8Sint, RGInteger, []uint32{Byte}, kindInt, false, true},
	RG16UI:            {gputypes.TextureFormatRG16Uint, RGInteger, []uint32{UnsignedShort}, kindUint, false, true},
	RG16I:             {gputypes.TextureFormatRG16Sint, RGInteger, []uint32{Short}, kindInt, false, true},
	RG32UI:            {gputypes.TextureFormatRG32Uint, RGInteger, []uint32{UnsignedInt}, kindUint, false, true},
	RG32I:             {gputypes.TextureFormatRG32Sint, RGInteger, []uint32{Int}, kindInt, false, true},
	RGB8:              {gputypes.TextureFormatRGBA8Unorm, RGB, []uint32{UnsignedByte}, kindNorm, true, true},
	SRGB8:             {gputypes.TextureFormatRGBA8UnormSrgb, RGB, []uint32{UnsignedByte}, kindNorm, true, false},
	RGB565:            {gputypes.TextureFormatRGBA8Unorm, RGB, []uint32{UnsignedByte, UnsignedShort565}, kindNorm, true, true},
	RGB8Snorm:         {gputypes.TextureFormatRGBA8Snorm, RGB, []uint32{Byte}, kindNorm, true, false},
	R11FG11FB10F:      {gputypes.TextureFormatRG11B10Ufloat, RGB, []uint32{UnsignedInt10F11F11FRev, HalfFloat, Float}, kindFloat, true, false},
	RGB9E5:            {gputypes.TextureFormatRGB9E5Ufloat, RGB, []uint32{UnsignedInt5999Rev, HalfFloat, Float}, kindFloat, true, false},
	RGB16F:            {gputypes.TextureFormatRGBA16Float, RGB, []uint32{HalfFloat, Float}, kindFloat, true, false},
	RGB32F:            {gputypes.TextureFormatRGBA32Float, RGB, []uint32{Float}, kindFloat, false, false},
	RGB8UI:            {gputypes.TextureFormatRGBA8Uint, RGBInteger, []uint32{UnsignedByte}, kindUint, false, false},
	RGB8I:             {gputypes.TextureFormatRGBA8Sint, RGBInteger, []uint32{Byte}, kindInt, false, false},
	RGB16UI:           {gputypes.TextureFormatRGBA16Uint, RGBInteger, []uint32{UnsignedShort}, kindUint, false, false},
	RGB16I:            {gputypes.TextureFormatRGBA16Sint, RGBInteger, []uint32{Short}, kindInt, false, false},
	RGB32UI:           {gputypes.TextureFormatRGBA32Uint, RGBInteger, []uint32{UnsignedInt}, kindUint, false, false},
	RGB32I:            {gputypes.TextureFormatRGBA32Sint, RGBInteger, []uint32{Int}, kindInt, false, false},
	RGBA8:             {gputypes.TextureFormatRGBA8Unorm, RGBA, []uint32{UnsignedByte}, kindNorm, true, true},
	SRGB8Alpha8Ext:    {gputypes.TextureFormatRGBA8UnormSrgb, RGBA, []uint32{UnsignedByte}, kindNorm, true, true},
	RGBA8Snorm:        {gputypes.TextureFormatRGBA8Snorm, RGBA, []uint32{Byte}, kindNorm, true, false},
	RGB5A1:            {gputypes.TextureFormatRGBA8Unorm, RGBA, []uint32{UnsignedByte, UnsignedShort5551, UnsignedInt2101010Rev}, kindNorm, true, true},
	RGBA4:             {gputypes.TextureFormatRGBA8Unorm, RGBA, []uint32{UnsignedByte, UnsignedShort4444}, kindNorm, true, true},
	RGB10A2:           {gputypes.TextureFormatRGB10A2Unorm, RGBA, []uint32{UnsignedInt2101010Rev}, kindNorm, true, true},
	RGBA16F:           {gputypes.TextureFormatRGBA16Float, RGBA, []uint32{HalfFloat, Float}, kindFloat, true, false},
	RGBA32F:           {gputypes.TextureFormatRGBA32Float, RGBA, []uint32{Float}, kindFloat, false, false},
	RGBA8UI:           {gputypes.TextureFormatRGBA8Uint, RGBAInteger, []uint32{UnsignedByte}, kindUint, false, true},
	RGBA8I:            {gputypes.TextureFormatRGBA8Sint, RGBAInteger, []uint32{Byte}, kindInt, false, true},
	RGB10A2UI:         {gputypes.TextureFormatRGB10A2Uint, RGBAInteger, []uint32{UnsignedInt2101010Rev}, kindUint, false, true},
	RGBA16UI:          {gputypes.TextureFormatRGBA16Uint, RGBAInteger, []uint32{UnsignedShort}, kindUint, false, true},
	RGBA16I:           {gputypes.TextureFormatRGBA16Sint, RGBAInteger, []uint32{Short}, kindInt, false, true},
	RGBA32UI:          {gputypes.TextureFormatRGBA32Uint, RGBAInteger, []uint32{UnsignedInt}, kindUint, false, true},
	RGBA32I:           {gputypes.TextureFormatRGBA32Sint, RGBAInteger, []uint32{Int}, kindInt, false, true},
	DepthComponent16:  {gputypes.TextureFormatDepth32Float, DepthComponent, []uint32{UnsignedShort, UnsignedInt}, kindDepth, false, true},
	DepthComponent24:  {gputypes.TextureFormatDepth32Float, DepthComponent, []uint32{UnsignedInt}, kindDepth, false, true},
	DepthComponent32F: {gputypes.TextureFormatDepth32Float, DepthComponent, []uint32{Float}, kindDepth, false, true},
	Depth24Stencil8:   {gputypes.TextureFormatDepth24PlusStencil8, DepthStencil, []uint32{UnsignedInt248}, kindDepth, false, true},
	Depth32FStencil8:  {gputypes.TextureFormatDepth24PlusStencil8, DepthStencil, []uint32{Float32UnsignedInt248Rev}, kindDepth, false, true},

	Alpha8:            {gputypes.TextureFormatRGBA8Unorm, Alpha, []uint32{UnsignedByte}, kindNorm, true, false},
	Luminance8:        {gputypes.TextureFormatRGBA8Unorm, Luminance, []uint32{UnsignedByte}, kindNorm, true, false},
	Luminance8Alpha8:  {gputypes.TextureFormatRGBA8Unorm, LuminanceAlpha, []uint32{UnsignedByte}, kindNorm, true, false},
	Alpha32F:          {gputypes.TextureFormatRGBA32Float, Alpha, []uint32{Float}, kindFloat, false, false},
	Luminance32F:      {gputypes.TextureFormatRGBA32Float, Luminance, []uint32{Float}, kindFloat, false, false},
	LuminanceAlpha32F: {gputypes.TextureFormatRGBA32Float, LuminanceAlpha, []uint32{Float}, kindFloat, false, false},
	Alpha16F:          {gputypes.TextureFormatRGBA16Float, Alpha, []uint32{HalfFloat, HalfFloatOES}, kindFloat, true, false},
	Luminance16F:      {gputypes.TextureFormatRGBA16Float, Luminance, []uint32{HalfFloat, HalfFloatOES}, kindFloat, true, false},
	LuminanceAlpha16F: {gputypes.TextureFormatRGBA16Float, LuminanceAlpha, []uint32{HalfFloat, HalfFloatOES}, kindFloat, true, false},
}

// unsized is the sized internal format an unsized format, as
// texImage2D's internal format, and a type give a texture, 0 if none.
func unsized(format, typ uint32) uint32 {
	switch typ {
	case UnsignedByte:
		switch format {
		case RGBA:
			return RGBA8
		case RGB:
			return RGB8
		case LuminanceAlpha:
			return Luminance8Alpha8
		case Luminance:
			return Luminance8
		case Alpha:
			return Alpha8
		case SRGBAlphaExt:
			return SRGB8Alpha8Ext
		case SRGBExt:
			return SRGB8
		}
	case UnsignedShort4444:
		if format == RGBA {
			return RGBA4
		}
	case UnsignedShort5551:
		if format == RGBA {
			return RGB5A1
		}
	case UnsignedShort565:
		if format == RGB {
			return RGB565
		}
	case Float:
		return map[uint32]uint32{RGBA: RGBA32F, RGB: RGB32F, LuminanceAlpha: LuminanceAlpha32F, Luminance: Luminance32F, Alpha: Alpha32F}[format]
	case HalfFloatOES, HalfFloat:
		return map[uint32]uint32{RGBA: RGBA16F, RGB: RGB16F, LuminanceAlpha: LuminanceAlpha16F, Luminance: Luminance16F, Alpha: Alpha16F}[format]
	}
	return 0
}

// comps is the number of components pixels of format have.
func comps(format uint32) int {
	switch format {
	case Red, RedInteger, Alpha, Luminance, DepthComponent:
		return 1
	case RG, RGInteger, LuminanceAlpha, DepthStencil:
		return 2
	case RGB, RGBInteger, SRGBExt:
		return 3
	}
	return 4
}

// pixelSize is the size of a pixel of format and typ in a script's array.
func pixelSize(format, typ uint32) int {
	switch typ {
	case UnsignedShort4444, UnsignedShort5551, UnsignedShort565:
		return 2
	case UnsignedInt2101010Rev, UnsignedInt10F11F11FRev, UnsignedInt5999Rev, UnsignedInt248:
		return 4
	case Float32UnsignedInt248Rev:
		return 8
	case UnsignedByte, Byte:
		return comps(format)
	case UnsignedShort, Short, HalfFloat, HalfFloatOES:
		return 2 * comps(format)
	}
	return 4 * comps(format)
}

// formatSize is the size of a texel of f, and the number of its
// components.
func formatSize(f gputypes.TextureFormat) (size, n int) {
	switch f {
	case gputypes.TextureFormatR8Unorm, gputypes.TextureFormatR8Snorm, gputypes.TextureFormatR8Uint, gputypes.TextureFormatR8Sint:
		return 1, 1
	case gputypes.TextureFormatR16Float, gputypes.TextureFormatR16Uint, gputypes.TextureFormatR16Sint:
		return 2, 1
	case gputypes.TextureFormatRG8Unorm, gputypes.TextureFormatRG8Snorm, gputypes.TextureFormatRG8Uint, gputypes.TextureFormatRG8Sint:
		return 2, 2
	case gputypes.TextureFormatR32Float, gputypes.TextureFormatR32Uint, gputypes.TextureFormatR32Sint, gputypes.TextureFormatDepth32Float:
		return 4, 1
	case gputypes.TextureFormatRG16Float, gputypes.TextureFormatRG16Uint, gputypes.TextureFormatRG16Sint:
		return 4, 2
	case gputypes.TextureFormatRG11B10Ufloat, gputypes.TextureFormatRGB9E5Ufloat:
		return 4, 3
	case gputypes.TextureFormatRG32Float, gputypes.TextureFormatRG32Uint, gputypes.TextureFormatRG32Sint:
		return 8, 2
	case gputypes.TextureFormatRGBA16Float, gputypes.TextureFormatRGBA16Uint, gputypes.TextureFormatRGBA16Sint:
		return 8, 4
	case gputypes.TextureFormatRGBA32Float, gputypes.TextureFormatRGBA32Uint, gputypes.TextureFormatRGBA32Sint:
		return 16, 4
	case gputypes.TextureFormatDepth32FloatStencil8:
		return 8, 2
	}
	return 4, 4
}

// texelSize is the size of a pixel of format.
func texelSize(f gputypes.TextureFormat) int {
	s, _ := formatSize(f)
	return s
}

// isFloat is whether f holds floats, which readPixels reads as floats.
func isFloat(f gputypes.TextureFormat) bool {
	switch f {
	case gputypes.TextureFormatR16Float, gputypes.TextureFormatR32Float, gputypes.TextureFormatRG16Float, gputypes.TextureFormatRG32Float,
		gputypes.TextureFormatRGBA16Float, gputypes.TextureFormatRGBA32Float, gputypes.TextureFormatRG11B10Ufloat, gputypes.TextureFormatRGB9E5Ufloat:
		return true
	}
	return false
}

// isInt is whether f holds signed integers, isUint unsigned ones.
func isInt(f gputypes.TextureFormat) bool {
	switch f {
	case gputypes.TextureFormatR8Sint, gputypes.TextureFormatR16Sint, gputypes.TextureFormatR32Sint, gputypes.TextureFormatRG8Sint,
		gputypes.TextureFormatRG16Sint, gputypes.TextureFormatRG32Sint, gputypes.TextureFormatRGBA8Sint, gputypes.TextureFormatRGBA16Sint,
		gputypes.TextureFormatRGBA32Sint:
		return true
	}
	return false
}

func isUint(f gputypes.TextureFormat) bool {
	switch f {
	case gputypes.TextureFormatR8Uint, gputypes.TextureFormatR16Uint, gputypes.TextureFormatR32Uint, gputypes.TextureFormatRG8Uint,
		gputypes.TextureFormatRG16Uint, gputypes.TextureFormatRG32Uint, gputypes.TextureFormatRGBA8Uint, gputypes.TextureFormatRGBA16Uint,
		gputypes.TextureFormatRGBA32Uint, gputypes.TextureFormatRGB10A2Uint:
		return true
	}
	return false
}

func isDepth(f gputypes.TextureFormat) bool {
	return f == gputypes.TextureFormatDepth32Float || f == gputypes.TextureFormatDepth32FloatStencil8 ||
		f == gputypes.TextureFormatDepth16Unorm || f == gputypes.TextureFormatDepth24Plus || f == gputypes.TextureFormatDepth24PlusStencil8
}

// unpack is the pixel store's unpacking parameters: the row alignment,
// the row length and image height a script's array has when not 0, and
// the pixels, rows and images skipped.
type unpack struct {
	align, rowLength, imageHeight, skipPixels, skipRows, skipImages int
}

// layout is where a w×h×d image of format and typ is in an array laid out
// as u says: the offset of its first pixel and the strides of its rows and
// images, and the size the array must have.
func (u unpack) layout(format, typ uint32, w, h, d int) (offset, row, image, size int) {
	px := pixelSize(format, typ)
	rl := u.rowLength
	if rl == 0 {
		rl = w
	}
	align := max(u.align, 1)
	row = (rl*px + align - 1) / align * align
	ih := u.imageHeight
	if ih == 0 {
		ih = h
	}
	image = row * ih
	offset = u.skipImages*image + u.skipRows*row + u.skipPixels*px
	if w == 0 || h == 0 || d == 0 {
		return offset, row, image, 0
	}
	return offset, row, image, offset + (d-1)*image + (h-1)*row + w*px
}

// texel is a pixel read for a texture: its RGBA components as floats, or
// for an integer format as the bits of its integers.
type texel struct {
	f [4]float32
	i [4]uint32
}

// readTexel reads the pixel of format and typ at p.
func readTexel(p []byte, format, typ uint32) texel {
	var t texel
	var v [4]float32
	var iv [4]uint32
	n := comps(format)
	switch typ {
	case UnsignedByte:
		for k := range n {
			v[k], iv[k] = float32(p[k])/255, uint32(p[k])
		}
	case Byte:
		for k := range n {
			s := int8(p[k])
			v[k], iv[k] = max(float32(s)/127, -1), uint32(int32(s))
		}
	case UnsignedShort:
		for k := range n {
			s := binary.LittleEndian.Uint16(p[2*k:])
			v[k], iv[k] = float32(s)/65535, uint32(s)
		}
	case Short:
		for k := range n {
			s := int16(binary.LittleEndian.Uint16(p[2*k:]))
			v[k], iv[k] = float32(s), uint32(int32(s))
		}
	case UnsignedInt:
		for k := range n {
			s := binary.LittleEndian.Uint32(p[4*k:])
			v[k], iv[k] = float32(float64(s)/4294967295), s
		}
	case Int:
		for k := range n {
			s := binary.LittleEndian.Uint32(p[4*k:])
			v[k], iv[k] = float32(int32(s)), s
		}
	case HalfFloat, HalfFloatOES:
		for k := range n {
			v[k] = halfToFloat(binary.LittleEndian.Uint16(p[2*k:]))
		}
	case Float:
		for k := range n {
			v[k] = math.Float32frombits(binary.LittleEndian.Uint32(p[4*k:]))
		}
	case UnsignedShort565, UnsignedShort4444, UnsignedShort5551:
		s := binary.LittleEndian.Uint16(p)
		f := func(shift, bits uint) float32 {
			return float32(uint32(s>>shift)&(1<<bits-1)) / float32(uint32(1)<<bits-1)
		}
		switch typ {
		case UnsignedShort565:
			v = [4]float32{f(11, 5), f(5, 6), f(0, 5), 1}
		case UnsignedShort4444:
			v = [4]float32{f(12, 4), f(8, 4), f(4, 4), f(0, 4)}
		default:
			v = [4]float32{f(11, 5), f(6, 5), f(1, 5), f(0, 1)}
		}
		n = 4
	case UnsignedInt2101010Rev:
		s := binary.LittleEndian.Uint32(p)
		iv = [4]uint32{s & 0x3ff, s >> 10 & 0x3ff, s >> 20 & 0x3ff, s >> 30}
		v = [4]float32{float32(iv[0]) / 1023, float32(iv[1]) / 1023, float32(iv[2]) / 1023, float32(iv[3]) / 3}
		n = 4
	case UnsignedInt10F11F11FRev:
		s := binary.LittleEndian.Uint32(p)
		v = [4]float32{smallFloat(s&0x7ff, 6), smallFloat(s>>11&0x7ff, 6), smallFloat(s>>22, 5), 1}
		iv[0] = s
		n = 4
	case UnsignedInt5999Rev:
		s := binary.LittleEndian.Uint32(p)
		e := math.Ldexp(1, int(s>>27)-15-9)
		v = [4]float32{float32(float64(s&0x1ff) * e), float32(float64(s>>9&0x1ff) * e), float32(float64(s>>18&0x1ff) * e), 1}
		iv[0] = s
		n = 4
	}
	switch format {
	case Alpha:
		v = [4]float32{0, 0, 0, v[0]}
	case Luminance:
		v = [4]float32{v[0], v[0], v[0], 1}
	case LuminanceAlpha:
		v = [4]float32{v[0], v[0], v[0], v[1]}
	default:
		for k := n; k < 4; k++ {
			v[k] = 0
			if k == 3 {
				v[k], iv[k] = 1, 1
			}
		}
	}
	t.f, t.i = v, iv
	return t
}

// smallFloat is an unsigned float of 6 or 5 bits of mantissa and 5 of
// exponent, as R11F_G11F_B10F holds them.
func smallFloat(b uint32, man uint) float32 {
	e, m := b>>man, b&(1<<man-1)
	switch {
	case e == 31 && m == 0:
		return float32(math.Inf(1))
	case e == 31:
		return float32(math.NaN())
	case e == 0:
		return float32(math.Ldexp(float64(m), -14-int(man)))
	}
	return float32(math.Ldexp(1+float64(m)/float64(uint32(1)<<man), int(e)-15))
}

// toSmallFloat rounds a non-negative float to the nearest unsigned float of
// man mantissa bits and 5 exponent bits.
func toSmallFloat(f float32, man uint) uint32 {
	switch {
	case f != f:
		return 31<<man | 1
	case f <= 0:
		return 0
	}
	h := uint32(floatToHalf(f))
	if h >= 0x7c00 {
		if h > 0x7c00 {
			return 31<<man | 1
		}
		return 31 << man
	}
	// A half has 10 bits of mantissa: round them to man.
	drop := 10 - man
	r := h >> drop
	rest := h & (1<<drop - 1)
	if half := uint32(1) << (drop - 1); rest > half || rest == half && r&1 != 0 {
		r++
	}
	return min(r, 31<<man)
}

// toRGB9E5 is r, g and b in the shared exponent format of RGB9_E5.
func toRGB9E5(c [3]float32) uint32 {
	const maxV = float64(0x1ff) / 512 * 65536
	var v [3]float64
	m := 0.0
	for k := range 3 {
		x := float64(c[k])
		if !(x > 0) {
			x = 0
		}
		v[k] = min(x, maxV)
		m = max(m, v[k])
	}
	e := max(-16, int(math.Floor(math.Log2(m)))) + 1 + 15
	if m == 0 {
		e = 0
	}
	denom := math.Ldexp(1, e-15-9)
	if int(math.Floor(m/denom+0.5)) == 512 {
		e++
		denom *= 2
	}
	var out uint32
	for k := range 3 {
		out |= uint32(math.Floor(v[k]/denom+0.5)) << (9 * k)
	}
	return out | uint32(e)<<27
}

func clampf(v, lo, hi float32) float32 { return min(max(v, lo), hi) }

// writeTexel writes t into d as a texel of f.
func writeTexel(d []byte, f gputypes.TextureFormat, t texel) {
	unorm8 := func(v float32) byte { return byte(math.RoundToEven(float64(clampf(v, 0, 1) * 255))) }
	snorm8 := func(v float32) byte { return byte(int8(math.RoundToEven(float64(clampf(v, -1, 1) * 127)))) }
	_, n := formatSize(f)
	switch f {
	case gputypes.TextureFormatR8Unorm, gputypes.TextureFormatRG8Unorm, gputypes.TextureFormatRGBA8Unorm, gputypes.TextureFormatRGBA8UnormSrgb:
		for k := range n {
			d[k] = unorm8(t.f[k])
		}
	case gputypes.TextureFormatR8Snorm, gputypes.TextureFormatRG8Snorm, gputypes.TextureFormatRGBA8Snorm:
		for k := range n {
			d[k] = snorm8(t.f[k])
		}
	case gputypes.TextureFormatR16Float, gputypes.TextureFormatRG16Float, gputypes.TextureFormatRGBA16Float:
		for k := range n {
			binary.LittleEndian.PutUint16(d[2*k:], floatToHalf(t.f[k]))
		}
	case gputypes.TextureFormatR32Float, gputypes.TextureFormatRG32Float, gputypes.TextureFormatRGBA32Float, gputypes.TextureFormatDepth32Float:
		for k := range n {
			binary.LittleEndian.PutUint32(d[4*k:], math.Float32bits(t.f[k]))
		}
	case gputypes.TextureFormatR8Uint, gputypes.TextureFormatRG8Uint, gputypes.TextureFormatRGBA8Uint,
		gputypes.TextureFormatR8Sint, gputypes.TextureFormatRG8Sint, gputypes.TextureFormatRGBA8Sint:
		for k := range n {
			d[k] = byte(t.i[k])
		}
	case gputypes.TextureFormatR16Uint, gputypes.TextureFormatRG16Uint, gputypes.TextureFormatRGBA16Uint,
		gputypes.TextureFormatR16Sint, gputypes.TextureFormatRG16Sint, gputypes.TextureFormatRGBA16Sint:
		for k := range n {
			binary.LittleEndian.PutUint16(d[2*k:], uint16(t.i[k]))
		}
	case gputypes.TextureFormatR32Uint, gputypes.TextureFormatRG32Uint, gputypes.TextureFormatRGBA32Uint,
		gputypes.TextureFormatR32Sint, gputypes.TextureFormatRG32Sint, gputypes.TextureFormatRGBA32Sint:
		for k := range n {
			binary.LittleEndian.PutUint32(d[4*k:], t.i[k])
		}
	case gputypes.TextureFormatRGB10A2Unorm:
		q := func(v float32, m float64) uint32 { return uint32(math.RoundToEven(float64(clampf(v, 0, 1)) * m)) }
		binary.LittleEndian.PutUint32(d, q(t.f[0], 1023)|q(t.f[1], 1023)<<10|q(t.f[2], 1023)<<20|q(t.f[3], 3)<<30)
	case gputypes.TextureFormatRGB10A2Uint:
		binary.LittleEndian.PutUint32(d, t.i[0]&0x3ff|t.i[1]&0x3ff<<10|t.i[2]&0x3ff<<20|t.i[3]&3<<30)
	case gputypes.TextureFormatRG11B10Ufloat:
		binary.LittleEndian.PutUint32(d, toSmallFloat(t.f[0], 6)|toSmallFloat(t.f[1], 6)<<11|toSmallFloat(t.f[2], 5)<<22)
	case gputypes.TextureFormatRGB9E5Ufloat:
		binary.LittleEndian.PutUint32(d, toRGB9E5([3]float32{t.f[0], t.f[1], t.f[2]}))
	}
}

// convert is a w×h×d image of format and typ, laid out in pix as u says,
// as texels of tf: turned over and premultiplied as flipY and premul ask.
// Pixels already of tf's layout are copied as they are.
func convert(pix []byte, u unpack, format, typ uint32, w, h, d int, tf gputypes.TextureFormat, flipY, premul bool) []byte {
	size, _ := formatSize(tf)
	out := make([]byte, w*h*d*size)
	off, row, image, _ := u.layout(format, typ, w, h, d)
	px := pixelSize(format, typ)
	packed := (typ == UnsignedInt10F11F11FRev && tf == gputypes.TextureFormatRG11B10Ufloat) ||
		(typ == UnsignedInt5999Rev && tf == gputypes.TextureFormatRGB9E5Ufloat)
	norm := !isInt(tf) && !isUint(tf)
	for z := range d {
		for y := range h {
			sy := y
			if flipY {
				sy = h - 1 - y
			}
			src := pix[off+z*image+sy*row:]
			dst := out[(z*h+y)*w*size:]
			for x := range w {
				p := src[x*px:]
				if packed {
					copy(dst[x*size:x*size+4], p[:4])
					continue
				}
				t := readTexel(p, format, typ)
				if premul && norm {
					for k := range 3 {
						t.f[k] *= t.f[3]
					}
				}
				writeTexel(dst[x*size:], tf, t)
			}
		}
	}
	return out
}

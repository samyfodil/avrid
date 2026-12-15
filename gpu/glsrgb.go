package gpu

import "github.com/gogpu/gputypes"

// EXT_sRGB's formats: textures and renderbuffers holding sRGB-encoded
// bytes, which sampling decodes and drawing encodes.
const (
	SRGBExt        = 0x8C40
	SRGBAlphaExt   = 0x8C42
	SRGB8Alpha8Ext = 0x8C43
)

// IsSRGB is whether format is one of EXT_sRGB's texture formats.
func IsSRGB(format uint32) bool { return format == SRGBExt || format == SRGBAlphaExt }

// SourceFormat is the format an image's or a canvas's RGBA pixels load as
// for a texture of format.
func SourceFormat(format uint32) uint32 {
	if IsSRGB(format) {
		return SRGBAlphaExt
	}
	return RGBA
}

// linearFormat is the format whose layout format's pixels have.
func linearFormat(format uint32) uint32 {
	switch format {
	case SRGBExt:
		return RGB
	case SRGBAlphaExt:
		return RGBA
	}
	return format
}

// format is the texture format t is made with.
func (t *texture) format() gputypes.TextureFormat {
	if t.srgb {
		return gputypes.TextureFormatRGBA8UnormSrgb
	}
	return texFormat(t.typ)
}

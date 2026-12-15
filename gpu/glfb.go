package gpu

import (
	"encoding/binary"
	"math"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// Framebuffers and renderbuffers.
const (
	Framebuffer            = 0x8D40
	Renderbuffer           = 0x8D41
	ColorAttachment0       = 0x8CE0
	DepthAttachment        = 0x8D00
	StencilAttachment      = 0x8D20
	DepthStencilAttachment = 0x821A

	FramebufferComplete                    = 0x8CD5
	FramebufferIncompleteAttachment        = 0x8CD6
	FramebufferIncompleteMissingAttachment = 0x8CD7
	FramebufferIncompleteDimensions        = 0x8CD9
	FramebufferUnsupported                 = 0x8CDD
	InvalidFramebufferOperation            = 0x0506

	RGBA4            = 0x8056
	RGB5A1           = 0x8057
	RGB565           = 0x8D62
	DepthComponent16 = 0x81A5
	StencilIndex8    = 0x8D48
	DepthStencil     = 0x84F9

	RenderbufferWidth          = 0x8D42
	RenderbufferHeight         = 0x8D43
	RenderbufferInternalFormat = 0x8D44
)

// A renderbuffer is the image renderbufferStorage gave one: a depth
// image for depth formats, a color image for color ones, and none for a
// stencil one, stencil tests not being drawn.
type renderbuffer struct {
	w, h   int
	format uint32
	tex    *wgpu.Texture
	view   *wgpu.TextureView
}

func (r *renderbuffer) release() {
	if r.view != nil {
		r.view.Release()
		r.tex.Release()
	}
	r.tex, r.view = nil, nil
}

func (r *renderbuffer) depth() bool { return r.format == DepthComponent16 || r.format == DepthStencil }
func (r *renderbuffer) color() bool {
	return r.format == RGBA4 || r.format == RGB5A1 || r.format == RGB565 || r.format == RGBA32F || r.format == RGBA16F || r.format == SRGB8Alpha8Ext
}

// colorFormat is the format of a color renderbuffer's image.
func (r *renderbuffer) colorFormat() gputypes.TextureFormat {
	switch r.format {
	case RGBA32F:
		return gputypes.TextureFormatRGBA32Float
	case RGBA16F:
		return gputypes.TextureFormatRGBA16Float
	case SRGB8Alpha8Ext:
		return gputypes.TextureFormatRGBA8UnormSrgb
	}
	return gputypes.TextureFormatRGBA8Unorm
}

// An fbAttachment is the texture, its target, or the renderbuffer attached
// at a point of a framebuffer, all 0 for none.
type fbAttachment struct {
	tex, face, rb uint32
}

type framebuffer struct {
	color, depth, stencil fbAttachment
}

// A target is what draws and clears go to: the drawing buffer, or the
// attachments of the framebuffer bound, drawn upside down so that row 0 of
// their images is the bottom one, as GL has it.
type target struct {
	color, depth *wgpu.TextureView
	colorTex     *wgpu.Texture
	colorID      uint32 // the texture drawn into, which draws may not sample
	format       gputypes.TextureFormat
	w, h         int
	fbo          bool
}

func (g *GL) CreateFramebuffer() uint32 {
	id := g.id()
	g.framebuffers[id] = &framebuffer{}
	return id
}

func (g *GL) DeleteFramebuffer(id uint32) {
	delete(g.framebuffers, id)
	if g.fb == id {
		g.fb = 0
	}
}

func (g *GL) BindFramebuffer(target, id uint32) {
	if target != Framebuffer {
		g.fail(InvalidEnum)
		return
	}
	if id != 0 && g.framebuffers[id] == nil {
		g.fail(InvalidOperation)
		return
	}
	g.fb = id
}

// attach sets attachment point at of the framebuffer bound to a.
func (g *GL) attach(at uint32, a fbAttachment) {
	f := g.framebuffers[g.fb]
	if f == nil {
		g.fail(InvalidOperation)
		return
	}
	switch at {
	case ColorAttachment0:
		f.color = a
	case DepthAttachment:
		f.depth = a
	case StencilAttachment:
		f.stencil = a
	case DepthStencilAttachment:
		f.depth, f.stencil = a, a
	default:
		g.fail(InvalidEnum)
	}
}

func (g *GL) FramebufferTexture2D(target, at, face, tex uint32, level int) {
	if target != Framebuffer {
		g.fail(InvalidEnum)
		return
	}
	if tex != 0 && level != 0 {
		g.fail(InvalidValue)
		return
	}
	a := fbAttachment{}
	if tex != 0 {
		if g.textures[tex] == nil {
			g.fail(InvalidOperation)
			return
		}
		a = fbAttachment{tex: tex, face: face}
	}
	g.attach(at, a)
}

func (g *GL) FramebufferRenderbuffer(target, at, rbTarget, rb uint32) {
	if target != Framebuffer || rbTarget != Renderbuffer {
		g.fail(InvalidEnum)
		return
	}
	if rb != 0 && g.renderbuffers[rb] == nil {
		g.fail(InvalidOperation)
		return
	}
	g.attach(at, fbAttachment{rb: rb})
}

func (g *GL) CreateRenderbuffer() uint32 {
	id := g.id()
	g.renderbuffers[id] = &renderbuffer{}
	return id
}

func (g *GL) DeleteRenderbuffer(id uint32) {
	r := g.renderbuffers[id]
	if r == nil {
		return
	}
	r.release()
	delete(g.renderbuffers, id)
	if g.rb == id {
		g.rb = 0
	}
	if f := g.framebuffers[g.fb]; f != nil {
		for _, a := range []*fbAttachment{&f.color, &f.depth, &f.stencil} {
			if a.rb == id {
				*a = fbAttachment{}
			}
		}
	}
}

func (g *GL) BindRenderbuffer(target, id uint32) {
	if target != Renderbuffer {
		g.fail(InvalidEnum)
		return
	}
	if id != 0 && g.renderbuffers[id] == nil {
		g.fail(InvalidOperation)
		return
	}
	g.rb = id
}

// RenderbufferStorage gives the renderbuffer bound a cleared w×h image
// of format.
func (g *GL) RenderbufferStorage(target, format uint32, w, h int) {
	r := g.renderbuffers[g.rb]
	switch {
	case target != Renderbuffer:
		g.fail(InvalidEnum)
		return
	case r == nil:
		g.fail(InvalidOperation)
		return
	case w < 0 || h < 0 || w > 8192 || h > 8192:
		g.fail(InvalidValue)
		return
	}
	switch format {
	case RGBA4, RGB5A1, RGB565, RGBA32F, RGBA16F, SRGB8Alpha8Ext, DepthComponent16, StencilIndex8, DepthStencil:
	default:
		g.fail(InvalidEnum)
		return
	}
	r.release()
	r.w, r.h, r.format = w, h, format
	if w == 0 || h == 0 || format == StencilIndex8 || !g.open() {
		return
	}
	desc := &wgpu.TextureDescriptor{Size: wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
		MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension2D, Format: r.colorFormat(),
		Usage: gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageCopySrc}
	if r.depth() {
		desc.Format, desc.Usage = gputypes.TextureFormatDepth32Float, gputypes.TextureUsageRenderAttachment
	}
	var err error
	if r.tex, err = g.dev.CreateTexture(desc); err != nil {
		g.fail(OutOfMemory)
		return
	}
	if r.view, err = g.dev.CreateTextureView(r.tex, nil); err != nil {
		r.tex.Release()
		r.tex = nil
		g.fail(OutOfMemory)
		return
	}
	if r.depth() {
		// WebGL starts a depth buffer at 1, where a new texture is 0, which
		// no fragment would pass.
		enc, err := g.dev.CreateCommandEncoder(nil)
		if err != nil {
			return
		}
		p, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{DepthStencilAttachment: &wgpu.RenderPassDepthStencilAttachment{View: r.view,
			DepthLoadOp: gputypes.LoadOpClear, DepthStoreOp: gputypes.StoreOpStore, DepthClearValue: 1}})
		if err != nil {
			return
		}
		p.End()
		g.submit(enc)
	}
}

// RenderbufferParam is what getRenderbufferParameter tells of the
// renderbuffer bound.
func (g *GL) RenderbufferParam(pname uint32) (int, bool) {
	r := g.renderbuffers[g.rb]
	if r == nil {
		g.fail(InvalidOperation)
		return 0, false
	}
	switch pname {
	case RenderbufferWidth:
		return r.w, true
	case RenderbufferHeight:
		return r.h, true
	case RenderbufferInternalFormat:
		if r.format == 0 {
			return RGBA4, true
		}
		return int(r.format), true
	}
	g.fail(InvalidEnum)
	return 0, false
}

func (g *GL) CheckFramebufferStatus(target uint32) uint32 {
	if target != Framebuffer {
		g.fail(InvalidEnum)
		return 0
	}
	if g.fb == 0 {
		return FramebufferComplete
	}
	return g.status(g.framebuffers[g.fb])
}

// status is whether f can be drawn to, as checkFramebufferStatus has it
// in WebGL 1: a color texture or renderbuffer, a depth renderbuffer, and
// all of one size.
func (g *GL) status(f *framebuffer) uint32 {
	if f.color == (fbAttachment{}) && f.depth == (fbAttachment{}) && f.stencil == (fbAttachment{}) {
		return FramebufferIncompleteMissingAttachment
	}
	if f.depth != (fbAttachment{}) && f.stencil != (fbAttachment{}) && f.depth != f.stencil {
		return FramebufferUnsupported
	}
	w, h := -1, -1
	size := func(a fbAttachment, ok func(*renderbuffer) bool, tex bool) uint32 {
		var aw, ah int
		switch {
		case a == (fbAttachment{}):
			return 0
		case a.tex != 0:
			t := g.textures[a.tex]
			if !tex || t == nil || t.tex == nil {
				return FramebufferIncompleteAttachment
			}
			if a.face != Texture2D || t.cube {
				return FramebufferUnsupported
			}
			aw, ah = t.w, t.h
		default:
			r := g.renderbuffers[a.rb]
			if r == nil || !ok(r) || r.w == 0 || r.h == 0 {
				return FramebufferIncompleteAttachment
			}
			aw, ah = r.w, r.h
		}
		if w >= 0 && (aw != w || ah != h) {
			return FramebufferIncompleteDimensions
		}
		w, h = aw, ah
		return 0
	}
	if s := size(f.color, (*renderbuffer).color, true); s != 0 {
		return s
	}
	if s := size(f.depth, func(r *renderbuffer) bool {
		return r.depth() && (f.depth != f.stencil || r.format == DepthStencil)
	}, false); s != 0 {
		return s
	}
	if s := size(f.stencil, func(r *renderbuffer) bool { return r.format == StencilIndex8 || r.format == DepthStencil }, false); s != 0 {
		return s
	}
	return FramebufferComplete
}

// target is where draws and clears go now, false, with the error set,
// if that is a framebuffer that cannot be drawn to.
func (g *GL) target() (target, bool) {
	if g.fb == 0 {
		return target{color: g.colorView, colorTex: g.color, depth: g.depthView, format: gputypes.TextureFormatRGBA8Unorm, w: g.W, h: g.H}, true
	}
	f := g.framebuffers[g.fb]
	if f == nil || g.status(f) != FramebufferComplete {
		g.fail(InvalidFramebufferOperation)
		return target{}, false
	}
	t := target{fbo: true, format: gputypes.TextureFormatRGBA8Unorm}
	switch {
	case f.color.tex != 0:
		tx := g.textures[f.color.tex]
		t.color, t.colorTex, t.colorID, t.w, t.h, t.format = tx.view, tx.tex, f.color.tex, tx.w, tx.h, tx.format()
	case f.color.rb != 0:
		r := g.renderbuffers[f.color.rb]
		t.color, t.colorTex, t.w, t.h, t.format = r.view, r.tex, r.w, r.h, r.colorFormat()
	}
	if f.depth.rb != 0 {
		r := g.renderbuffers[f.depth.rb]
		t.depth, t.w, t.h = r.view, r.w, r.h
	} else if f.stencil.rb != 0 {
		r := g.renderbuffers[f.stencil.rb]
		t.w, t.h = r.w, r.h
	}
	return t, true
}

// detach takes texture id off the framebuffer bound, as deleting it does.
func (g *GL) detach(id uint32) {
	if f := g.framebuffers[g.fb]; f != nil {
		for _, a := range []*fbAttachment{&f.color, &f.depth, &f.stencil} {
			if a.tex == id {
				*a = fbAttachment{}
			}
		}
	}
}

// readFramebuffer reads the w×h rectangle at x, y of the color image of
// the framebuffer bound, bottom row first, which is its first: as bytes,
// or for a float image, as typ Float asks, 32-bit floats.
func (g *GL) readFramebuffer(x, y, w, h int, typ uint32) []byte {
	t, ok := g.target()
	if !ok {
		return nil
	}
	if t.colorTex == nil || isFloat(t.format) != (typ == Float) || !isFloat(t.format) && typ != UnsignedByte {
		g.fail(InvalidOperation)
		return nil
	}
	in, size := texelSize(t.format), 4
	if typ == Float {
		size = 16
	}
	out := make([]byte, max(w, 0)*max(h, 0)*size)
	stride := uint32(t.w*in+255) &^ 255
	staging, err := g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: uint64(stride) * uint64(t.h), Usage: wgpu.BufferUsageCopyDst | wgpu.BufferUsageMapRead})
	if err != nil {
		return out
	}
	defer staging.Release()
	enc, err := g.dev.CreateCommandEncoder(nil)
	if err != nil {
		return out
	}
	px, err := readTexture(g.dev, enc, t.colorTex, staging, stride, t.w, t.h)
	if err != nil {
		return out
	}
	for r := range h {
		sy := y + r
		if sy < 0 || sy >= t.h {
			continue
		}
		for c := range w {
			sx := x + c
			if sx < 0 || sx >= t.w {
				continue
			}
			s, d := px[sy*int(stride)+sx*in:], out[(r*w+c)*size:]
			if t.format != gputypes.TextureFormatRGBA16Float {
				copy(d[:size], s)
				continue
			}
			for k := range 4 {
				binary.LittleEndian.PutUint32(d[4*k:], math.Float32bits(halfToFloat(binary.LittleEndian.Uint16(s[2*k:]))))
			}
		}
	}
	return out
}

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
	ReadFramebuffer        = 0x8CA8
	DrawFramebuffer        = 0x8CA9
	ColorAttachment0       = 0x8CE0
	DepthAttachment        = 0x8D00
	StencilAttachment      = 0x8D20
	DepthStencilAttachment = 0x821A
	MaxColorAttachments    = 6

	FramebufferComplete                    = 0x8CD5
	FramebufferIncompleteAttachment        = 0x8CD6
	FramebufferIncompleteMissingAttachment = 0x8CD7
	FramebufferIncompleteDimensions        = 0x8CD9
	FramebufferUnsupported                 = 0x8CDD
	FramebufferIncompleteMultisample       = 0x8D56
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
	RenderbufferSamples        = 0x8CAB
	RenderbufferDepthSize      = 0x8D54
	RenderbufferStencilSize    = 0x8D55
)

// A renderbuffer is the image renderbufferStorage gave one, in its sized
// internal format; a stencil-only one has none, stencil tests not being
// drawn. A multisampled one has 4 samples where the device can make its
// image of 4: a depth one is that image, a color one is resolved into it
// from msaa.
type renderbuffer struct {
	w, h       int
	format     uint32 // as given
	ifmt       uint32 // sized
	samples    int
	ms         bool // drawn with 4 samples
	tex        *wgpu.Texture
	view       *wgpu.TextureView
	msaa       *wgpu.Texture
	msaaView   *wgpu.TextureView
	unresolved bool
}

func (r *renderbuffer) release() {
	if r.msaaView != nil {
		r.msaaView.Release()
		r.msaa.Release()
		r.msaaView, r.msaa = nil, nil
	}
	r.ms, r.unresolved = false, false
	if r.view != nil {
		r.view.Release()
		r.tex.Release()
	}
	r.tex, r.view = nil, nil
}

func (r *renderbuffer) depth() bool {
	return r.ifmt == StencilIndex8 || r.ifmt != 0 && texFmts[r.ifmt].kind == kindDepth
}

// tf is r's texture format: for a stencil alone one with a depth too, as
// every WebGPU backend has.
func (r *renderbuffer) tf() gputypes.TextureFormat {
	if r.ifmt == StencilIndex8 {
		return gputypes.TextureFormatDepth24PlusStencil8
	}
	return texFmts[r.ifmt].tf
}

// An fbAttachment is what is attached at a point of a framebuffer: a
// texture, with its target (a face for a cube map), level and layer, or a
// renderbuffer; all 0 for none.
type fbAttachment struct {
	tex, face, rb uint32
	level, layer  int
}

type framebuffer struct {
	colors         [MaxColorAttachments]fbAttachment
	depth, stencil fbAttachment
	drawBufs       [MaxColorAttachments]uint32
	readBuf        uint32
}

func (f *framebuffer) points() []*fbAttachment {
	out := []*fbAttachment{&f.depth, &f.stencil}
	for i := range f.colors {
		out = append(out, &f.colors[i])
	}
	return out
}

// A colorTarget is an image draws go to or reads come from: its view, its
// texture, the texture object it is of (0 for a renderbuffer or the
// drawing buffer), format, level and layer.
type colorTarget struct {
	view *wgpu.TextureView
	msaa *wgpu.TextureView // the image of 4 samples resolved into view, if any
	// unresolved, if not nil, is whether msaa has been drawn into since it
	// was last resolved into view.
	unresolved *bool
	tex        *wgpu.Texture
	id         uint32
	format     gputypes.TextureFormat
	level      int
	layer      int
}

// A target is what draws and clears go to: the drawing buffer, or the
// attachments of the framebuffer bound, drawn upside down so that row 0 of
// their images is the bottom one, as GL has it. colors holds an image for
// each draw buffer, nil where the draw buffer writes none.
type target struct {
	colors      []*colorTarget
	depth       *wgpu.TextureView
	depthFormat gputypes.TextureFormat
	noDepth     bool // depth holds only a stencil
	w, h        int
	fbo         bool
	samples     uint32 // 4 when drawn multisampled, else 0 or 1
}

func (t target) drawsInto(id uint32) bool {
	for _, c := range t.colors {
		if c != nil && id != 0 && c.id == id {
			return true
		}
	}
	return false
}

func (t target) hasColor() bool {
	for _, c := range t.colors {
		if c != nil {
			return true
		}
	}
	return false
}

func (g *GL) CreateFramebuffer() uint32 {
	id := g.id()
	g.framebuffers[id] = &framebuffer{drawBufs: [MaxColorAttachments]uint32{ColorAttachment0}, readBuf: ColorAttachment0}
	return id
}

func (g *GL) DeleteFramebuffer(id uint32) {
	delete(g.framebuffers, id)
	if g.fb == id {
		g.fb = 0
	}
	if g.readFB == id {
		g.readFB = 0
	}
}

func (g *GL) BindFramebuffer(target, id uint32) {
	if target != Framebuffer && (!g.attrs.WebGL2 || target != ReadFramebuffer && target != DrawFramebuffer) {
		g.fail(InvalidEnum)
		return
	}
	if id != 0 && g.framebuffers[id] == nil {
		g.fail(InvalidOperation)
		return
	}
	if target != ReadFramebuffer {
		g.fb = id
	}
	if target != DrawFramebuffer {
		g.readFB = id
	}
}

// boundFB is the framebuffer bound to target, 0 for the drawing buffer;
// false, with the error set, for a target the context has not.
func (g *GL) boundFB(target uint32) (uint32, bool) {
	switch {
	case target == Framebuffer, g.attrs.WebGL2 && target == DrawFramebuffer:
		return g.fb, true
	case g.attrs.WebGL2 && target == ReadFramebuffer:
		return g.readFB, true
	}
	g.fail(InvalidEnum)
	return 0, false
}

func (g *GL) maxColorAttachments() uint32 {
	if g.attrs.WebGL2 || g.drawBuffersExt {
		return MaxColorAttachments
	}
	return 1
}

// attach sets attachment point at of the framebuffer bound to fbTarget.
func (g *GL) attach(fbTarget, at uint32, a fbAttachment) {
	id, ok := g.boundFB(fbTarget)
	if !ok {
		return
	}
	f := g.framebuffers[id]
	if f == nil {
		g.fail(InvalidOperation)
		return
	}
	switch {
	case at >= ColorAttachment0 && at < ColorAttachment0+g.maxColorAttachments():
		f.colors[at-ColorAttachment0] = a
	case at == DepthAttachment:
		f.depth = a
	case at == StencilAttachment:
		f.stencil = a
	case at == DepthStencilAttachment && (g.attrs.WebGL2 || a.rb != 0 || a.tex == 0):
		f.depth, f.stencil = a, a
	default:
		g.fail(InvalidEnum)
	}
}

func isCubeFace(t uint32) bool {
	return t >= TextureCubeMapPositiveX && t < TextureCubeMapPositiveX+6
}

func (g *GL) FramebufferTexture2D(target, at, face, tex uint32, level int) {
	if face != Texture2D && !isCubeFace(face) {
		g.fail(InvalidEnum)
		return
	}
	a := fbAttachment{}
	if tex != 0 {
		t := g.textures[tex]
		if t == nil || t.target != 0 && (face == Texture2D) != (t.target == Texture2D) {
			g.fail(InvalidOperation)
			return
		}
		if level < 0 || !g.attrs.WebGL2 && level != 0 || level >= maxLevels {
			g.fail(InvalidValue)
			return
		}
		a = fbAttachment{tex: tex, face: face, level: level}
		if isCubeFace(face) {
			a.layer = int(face - TextureCubeMapPositiveX)
		}
	}
	g.attach(target, at, a)
}

// FramebufferTextureLayer attaches layer of level of the 3D or array
// texture tex at at.
func (g *GL) FramebufferTextureLayer(target, at, tex uint32, level, layer int) {
	a := fbAttachment{}
	if tex != 0 {
		t := g.textures[tex]
		if t == nil || t.target != Texture3D && t.target != Texture2DArray {
			g.fail(InvalidOperation)
			return
		}
		if level < 0 || layer < 0 || level >= maxLevels || layer >= 2048 {
			g.fail(InvalidValue)
			return
		}
		a = fbAttachment{tex: tex, face: t.target, level: level, layer: layer}
	}
	g.attach(target, at, a)
}

func (g *GL) FramebufferRenderbuffer(target, at, rbTarget, rb uint32) {
	if rbTarget != Renderbuffer {
		g.fail(InvalidEnum)
		return
	}
	if rb != 0 && g.renderbuffers[rb] == nil {
		g.fail(InvalidOperation)
		return
	}
	g.attach(target, at, fbAttachment{rb: rb})
}

// FramebufferAttachment is the attachment at at of the framebuffer bound
// to target, false if there is none or the target is the drawing buffer.
func (g *GL) FramebufferAttachment(target, at uint32) (texture, rb uint32, level, layer int, face uint32, ok bool) {
	id, bound := g.boundFB(target)
	f := g.framebuffers[id]
	if !bound || f == nil {
		return 0, 0, 0, 0, 0, false
	}
	var a fbAttachment
	switch {
	case at >= ColorAttachment0 && at < ColorAttachment0+g.maxColorAttachments():
		a = f.colors[at-ColorAttachment0]
	case at == DepthAttachment:
		a = f.depth
	case at == StencilAttachment:
		a = f.stencil
	case at == DepthStencilAttachment && g.attrs.WebGL2:
		if f.depth != f.stencil {
			g.fail(InvalidOperation)
			return 0, 0, 0, 0, 0, false
		}
		a = f.depth
	default:
		g.fail(InvalidEnum)
		return 0, 0, 0, 0, 0, false
	}
	return a.tex, a.rb, a.level, a.layer, a.face, a != (fbAttachment{})
}

// DrawBuffers sets which attachments the outputs of fragment shaders go
// to, for the framebuffer bound, or for the drawing buffer BACK or NONE.
func (g *GL) DrawBuffers(bufs []uint32) {
	if len(bufs) > int(g.maxColorAttachments()) {
		g.fail(InvalidValue)
		return
	}
	if g.fb == 0 {
		if len(bufs) != 1 || bufs[0] != Back && bufs[0] != None {
			g.fail(InvalidOperation)
			return
		}
		g.defaultDraw = bufs[0]
		return
	}
	f := g.framebuffers[g.fb]
	for i, b := range bufs {
		if b != None && b != ColorAttachment0+uint32(i) {
			if b == Back || b >= ColorAttachment0 && b < ColorAttachment0+MaxColorAttachments {
				g.fail(InvalidOperation)
			} else {
				g.fail(InvalidEnum)
			}
			return
		}
	}
	f.drawBufs = [MaxColorAttachments]uint32{}
	copy(f.drawBufs[:], bufs)
}

// DrawBuffer is draw buffer i, as getParameter has it.
func (g *GL) DrawBuffer(i int) uint32 {
	if g.fb == 0 {
		if i == 0 {
			return g.defaultDraw
		}
		return None
	}
	return g.framebuffers[g.fb].drawBufs[i]
}

// ReadBuffer sets the attachment readPixels, copies and blits read.
func (g *GL) ReadBuffer(src uint32) {
	if g.readFB == 0 {
		if src != Back && src != None {
			if src >= ColorAttachment0 && src < ColorAttachment0+MaxColorAttachments {
				g.fail(InvalidOperation)
			} else {
				g.fail(InvalidEnum)
			}
			return
		}
		g.defaultRead = src
		return
	}
	if src != None && (src < ColorAttachment0 || src >= ColorAttachment0+MaxColorAttachments) {
		if src == Back {
			g.fail(InvalidOperation)
		} else {
			g.fail(InvalidEnum)
		}
		return
	}
	g.framebuffers[g.readFB].readBuf = src
}

// ReadBufferOf is the read buffer, as getParameter has it.
func (g *GL) ReadBufferOf() uint32 {
	if g.readFB == 0 {
		return g.defaultRead
	}
	return g.framebuffers[g.readFB].readBuf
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
	g.detachWhere(func(a fbAttachment) bool { return a.rb == id })
}

// detach takes texture id off the framebuffers bound, as deleting it
// does.
func (g *GL) detach(id uint32) {
	g.detachWhere(func(a fbAttachment) bool { return a.tex == id })
}

func (g *GL) detachWhere(match func(fbAttachment) bool) {
	for _, fid := range []uint32{g.fb, g.readFB} {
		if f := g.framebuffers[fid]; f != nil {
			for _, a := range f.points() {
				if match(*a) {
					*a = fbAttachment{}
				}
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

// renderbufferFormat is the sized internal format a renderbuffer of
// format has, 0 if the context takes none.
func (g *GL) renderbufferFormat(format uint32) uint32 {
	switch format {
	case RGBA4, RGB5A1, RGB565, DepthComponent16, StencilIndex8:
		return format
	case DepthStencil:
		if !g.attrs.WebGL2 {
			return Depth24Stencil8
		}
		return 0
	case RGBA32F, RGBA16F, SRGB8Alpha8Ext:
		if g.attrs.WebGL2 && format != SRGB8Alpha8Ext && !g.colorBufferFloat {
			return 0
		}
		return format
	}
	if !g.attrs.WebGL2 {
		return 0
	}
	switch format {
	case R8, RG8, RGB8, RGBA8, RGB10A2, R8UI, R8I, R16UI, R16I, R32UI, R32I, RG8UI, RG8I, RG16UI, RG16I, RG32UI, RG32I,
		RGBA8UI, RGBA8I, RGB10A2UI, RGBA16UI, RGBA16I, RGBA32UI, RGBA32I, DepthComponent24, DepthComponent32F, Depth24Stencil8, Depth32FStencil8:
		return format
	case R16F, RG16F, R32F, RG32F, R11FG11FB10F:
		if g.colorBufferFloat {
			return format
		}
	}
	return 0
}

// RenderbufferStorage gives the renderbuffer bound a cleared w×h image
// of format and samples samples, which it draws with one.
func (g *GL) RenderbufferStorage(target, format uint32, w, h, samples int) {
	r := g.renderbuffers[g.rb]
	ifmt := g.renderbufferFormat(format)
	switch {
	case target != Renderbuffer, ifmt == 0:
		g.fail(InvalidEnum)
		return
	case r == nil:
		g.fail(InvalidOperation)
		return
	case w < 0 || h < 0 || w > 8192 || h > 8192 || samples < 0:
		g.fail(InvalidValue)
		return
	case samples > 4 || samples > 0 && (isInt(texFmts[ifmt].tf) || isUint(texFmts[ifmt].tf)):
		g.fail(InvalidOperation)
		return
	}
	r.release()
	if samples > 0 {
		samples = 4
	}
	r.w, r.h, r.format, r.ifmt, r.samples = w, h, format, ifmt, samples
	if w == 0 || h == 0 || !g.open() {
		return
	}
	desc := &wgpu.TextureDescriptor{Size: wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
		MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension2D, Format: r.tf(),
		Usage: gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageCopySrc | gputypes.TextureUsageCopyDst | gputypes.TextureUsageTextureBinding}
	if r.depth() {
		desc.Usage &^= gputypes.TextureUsageTextureBinding
	}
	if samples > 0 && r.depth() && g.msDepth() {
		desc.SampleCount, desc.Usage, r.ms = 4, gputypes.TextureUsageRenderAttachment, true
	} else if samples > 0 && !r.depth() {
		ms := *desc
		ms.SampleCount, ms.Usage = 4, g.msaaUsage()
		if t, err := g.dev.CreateTexture(&ms); err == nil {
			if v, err := g.dev.CreateTextureView(t, nil); err == nil {
				r.msaa, r.msaaView, r.ms = t, v, true
			} else {
				t.Release()
			}
		}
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
		a := &wgpu.RenderPassDepthStencilAttachment{View: r.view, DepthLoadOp: gputypes.LoadOpClear, DepthStoreOp: gputypes.StoreOpStore, DepthClearValue: 1}
		if r.tf().HasStencil() {
			a.StencilLoadOp, a.StencilStoreOp = gputypes.LoadOpClear, gputypes.StoreOpStore
		}
		p, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{DepthStencilAttachment: a})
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
	case RenderbufferSamples:
		if g.attrs.WebGL2 {
			return r.samples, true
		}
	case RenderbufferDepthSize:
		d, _ := formatBits(r.ifmt)
		return d, true
	case RenderbufferStencilSize:
		_, s := formatBits(r.ifmt)
		return s, true
	}
	g.fail(InvalidEnum)
	return 0, false
}

func (g *GL) CheckFramebufferStatus(target uint32) uint32 {
	id, ok := g.boundFB(target)
	if !ok {
		return 0
	}
	if id == 0 {
		return FramebufferComplete
	}
	return g.status(g.framebuffers[id])
}

// attachmentImage is the size and sized format of what a is, false if
// that is no image.
func (g *GL) attachmentImage(a fbAttachment) (w, h int, ifmt uint32, ok bool) {
	if a.tex != 0 {
		t := g.textures[a.tex]
		if t == nil || t.tex == nil || a.level >= t.mips {
			return 0, 0, 0, false
		}
		face := 0
		if t.cube() {
			face = a.layer
		}
		im := t.images[a.level][face]
		if im.ifmt == 0 || is3DTarget(t.target) && a.layer >= im.d {
			return 0, 0, 0, false
		}
		return im.w, im.h, im.ifmt, true
	}
	r := g.renderbuffers[a.rb]
	if r == nil || r.w == 0 || r.h == 0 {
		return 0, 0, 0, false
	}
	return r.w, r.h, r.ifmt, true
}

func is3DTarget(t uint32) bool { return t == Texture3D || t == Texture2DArray }

// colorRenderable is whether images of ifmt can be color attachments.
func (g *GL) colorRenderable(ifmt uint32) bool {
	switch ifmt {
	case RGBA32F, RGBA16F:
		return !g.attrs.WebGL2 || g.colorBufferFloat
	case RGB16F, RGB32F:
		return !g.attrs.WebGL2
	case R16F, RG16F, R32F, RG32F, R11FG11FB10F:
		return g.attrs.WebGL2 && g.colorBufferFloat
	}
	return texFmts[ifmt].render && texFmts[ifmt].kind != kindDepth
}

// status is whether f can be drawn to, as checkFramebufferStatus has it:
// color images that can be drawn into, depth and stencil images, all of
// one size and sample count.
func (g *GL) status(f *framebuffer) uint32 {
	any := false
	for _, a := range f.points() {
		any = any || *a != (fbAttachment{})
	}
	if !any {
		return FramebufferIncompleteMissingAttachment
	}
	if f.depth != (fbAttachment{}) && f.stencil != (fbAttachment{}) && f.depth != f.stencil {
		return FramebufferUnsupported
	}
	w, h, samples := -1, -1, -1
	check := func(a fbAttachment, ok func(ifmt uint32) bool) uint32 {
		if a == (fbAttachment{}) {
			return 0
		}
		aw, ah, ifmt, has := g.attachmentImage(a)
		if !has || !ok(ifmt) {
			return FramebufferIncompleteAttachment
		}
		if w >= 0 && (aw != w || ah != h) {
			return FramebufferIncompleteDimensions
		}
		n := 0
		if a.rb != 0 {
			n = g.renderbuffers[a.rb].samples
		}
		if samples >= 0 && n != samples {
			return FramebufferIncompleteMultisample
		}
		w, h, samples = aw, ah, n
		return 0
	}
	for _, c := range f.colors {
		if s := check(c, g.colorRenderable); s != 0 {
			return s
		}
	}
	stencils := func(ifmt uint32) bool {
		return ifmt == StencilIndex8 || ifmt == Depth24Stencil8 || ifmt == Depth32FStencil8
	}
	if s := check(f.depth, func(ifmt uint32) bool {
		return texFmts[ifmt].kind == kindDepth && (f.depth != f.stencil || stencils(ifmt))
	}); s != 0 {
		return s
	}
	if s := check(f.stencil, stencils); s != 0 {
		return s
	}
	return FramebufferComplete
}

// colorOf is the image a, a color attachment, is.
func (g *GL) colorOf(a fbAttachment) (*colorTarget, error) {
	if a.tex != 0 {
		t := g.textures[a.tex]
		v, err := g.targetView(t, a.level, a.layer)
		if err != nil {
			return nil, err
		}
		return &colorTarget{view: v, tex: t.tex, id: a.tex, format: t.tf, level: a.level, layer: a.layer}, nil
	}
	r := g.renderbuffers[a.rb]
	return &colorTarget{view: r.view, tex: r.tex, format: r.tf(), msaa: r.msaaView, unresolved: &r.unresolved}, nil
}

// defaultColor is the drawing buffer's color image.
func (g *GL) defaultColor() *colorTarget {
	return &colorTarget{view: g.colorView, tex: g.color, format: gputypes.TextureFormatRGBA8Unorm, msaa: g.msaaView, unresolved: &g.unresolved}
}

// msDepth is whether the device can make depth buffers of 4 samples,
// which gogpu's software rasterizer cannot.
func (g *GL) msDepth() bool {
	if g.msDepthKnown {
		return g.msDepthOK
	}
	g.msDepthKnown = true
	t, err := g.dev.CreateTexture(&wgpu.TextureDescriptor{Size: wgpu.Extent3D{Width: 1, Height: 1, DepthOrArrayLayers: 1},
		MipLevelCount: 1, SampleCount: 4, Dimension: gputypes.TextureDimension2D, Format: gputypes.TextureFormatDepth24PlusStencil8,
		Usage: gputypes.TextureUsageRenderAttachment})
	if err == nil {
		t.Release()
		g.msDepthOK = true
	}
	return g.msDepthOK
}

// target is where draws and clears go now, false, with the error set,
// if that is a framebuffer that cannot be drawn to.
func (g *GL) target() (target, bool) {
	if g.fb == 0 {
		t := target{w: g.W, h: g.H}
		if g.defaultDraw != None {
			t.colors = []*colorTarget{g.defaultColor()}
		}
		if g.depthView != nil {
			t.depth, t.depthFormat, t.noDepth = g.depthView, g.depthFmt, !g.attrs.Depth
		}
		t.samples = g.samples
		return t, true
	}
	f := g.framebuffers[g.fb]
	if f == nil || g.status(f) != FramebufferComplete {
		g.fail(InvalidFramebufferOperation)
		return target{}, false
	}
	t := target{fbo: true}
	for _, a := range f.points() {
		if *a != (fbAttachment{}) {
			t.w, t.h, _, _ = g.attachmentImage(*a)
			break
		}
	}
	last := -1
	for i, b := range f.drawBufs {
		if b != None && f.colors[i] != (fbAttachment{}) {
			last = i
		}
	}
	t.colors = make([]*colorTarget, last+1)
	for i := range t.colors {
		if f.drawBufs[i] == None || f.colors[i] == (fbAttachment{}) {
			continue
		}
		c, err := g.colorOf(f.colors[i])
		if err != nil {
			g.fail(OutOfMemory)
			return target{}, false
		}
		t.colors[i] = c
	}
	a := f.depth
	if a == (fbAttachment{}) {
		a, t.noDepth = f.stencil, true
	}
	if a != (fbAttachment{}) {
		if a.tex != 0 {
			tx := g.textures[a.tex]
			v, err := g.targetView(tx, a.level, a.layer)
			if err != nil {
				g.fail(OutOfMemory)
				return target{}, false
			}
			t.depth, t.depthFormat = v, tx.tf
		} else if r := g.renderbuffers[a.rb]; r.view != nil {
			t.depth, t.depthFormat = r.view, r.tf()
		}
	}
	// Multisampled renderbuffers are drawn with their 4 samples when all
	// the attachments have them.
	ms, any := true, false
	for _, c := range t.colors {
		if c != nil {
			ms, any = ms && c.msaa != nil, any || c.msaa != nil
		}
	}
	if a := f.depth; a.rb != 0 {
		r := g.renderbuffers[a.rb]
		ms, any = ms && r.ms, any || r.ms
	} else if a.tex != 0 {
		ms = false
	}
	if ms && any {
		t.samples = 4
	}
	return t, true
}

// readSource is the color image reads come from, the read buffer of the
// framebuffer bound for reading, with its size; false, with the error
// set, if there is none.
func (g *GL) readSource() (*colorTarget, int, int, bool) {
	f := g.framebuffers[g.readFB]
	if f == nil || g.status(f) != FramebufferComplete {
		g.fail(InvalidFramebufferOperation)
		return nil, 0, 0, false
	}
	if f.readBuf == None || f.colors[f.readBuf-ColorAttachment0] == (fbAttachment{}) {
		g.fail(InvalidOperation)
		return nil, 0, 0, false
	}
	a := f.colors[f.readBuf-ColorAttachment0]
	w, h, _, _ := g.attachmentImage(a)
	c, err := g.colorOf(a)
	if err != nil {
		g.fail(OutOfMemory)
		return nil, 0, 0, false
	}
	if g.resolve(c) != nil {
		g.fail(OutOfMemory)
		return nil, 0, 0, false
	}
	return c, w, h, true
}

// DrawFramebuffer is the framebuffer draws go to, 0 for the drawing
// buffer.
func (g *GL) DrawFramebuffer() uint32 { return g.fb }

// Samples is how many samples framebuffer fb, 0 for the drawing buffer,
// has: 0 if it is not multisampled.
func (g *GL) Samples(fb uint32) int {
	if fb == 0 {
		if g.attrs.Antialias {
			return 4
		}
		return 0
	}
	f := g.framebuffers[fb]
	if f == nil {
		return 0
	}
	for _, a := range f.points() {
		if a.rb != 0 {
			if r := g.renderbuffers[a.rb]; r != nil && r.samples > 0 {
				return r.samples
			}
		}
	}
	return 0
}

// readable is whether readPixels reads an image of f as format and typ:
// RGBA bytes from normalized images, RGBA floats from float ones, and
// RGBA_INTEGER integers from integer ones.
func readable(f gputypes.TextureFormat, format, typ uint32) bool {
	switch {
	case isInt(f):
		return format == RGBAInteger && typ == Int
	case isUint(f):
		return format == RGBAInteger && typ == UnsignedInt
	case isFloat(f):
		return format == RGBA && typ == Float
	}
	return format == RGBA && typ == UnsignedByte
}

// readFramebuffer reads the w×h rectangle at x, y of the read buffer of
// the framebuffer bound for reading, bottom row first, which is its
// first, as format and typ ask.
func (g *GL) readFramebuffer(x, y, w, h int, format, typ uint32) []byte {
	if g.Samples(g.readFB) > 0 {
		g.fail(InvalidOperation)
		return nil
	}
	c, fw, fh, ok := g.readSource()
	if !ok {
		return nil
	}
	if !readable(c.format, format, typ) {
		g.fail(InvalidOperation)
		return nil
	}
	n, size := comps(format), pixelSize(format, typ)
	out := make([]byte, max(w, 0)*max(h, 0)*size)
	in := texelSize(c.format)
	stride := uint32(fw*in+255) &^ 255
	staging, err := g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: uint64(stride) * uint64(fh), Usage: wgpu.BufferUsageCopyDst | wgpu.BufferUsageMapRead})
	if err != nil {
		return out
	}
	defer staging.Release()
	enc, err := g.dev.CreateCommandEncoder(nil)
	if err != nil {
		return out
	}
	px, err := readTextureAt(g.dev, enc, c.tex, staging, stride, fw, fh, c.level, c.layer)
	if err != nil {
		return out
	}
	for r := range h {
		sy := y + r
		if sy < 0 || sy >= fh {
			continue
		}
		for col := range w {
			sx := x + col
			if sx < 0 || sx >= fw {
				continue
			}
			v := texelOf(px[sy*int(stride)+sx*in:], c.format)
			d := out[(r*w+col)*size:]
			for k := range n {
				switch typ {
				case UnsignedByte:
					d[k] = byte(math.RoundToEven(float64(clampf(v.f[k], 0, 1) * 255)))
				case Float:
					binary.LittleEndian.PutUint32(d[4*k:], math.Float32bits(v.f[k]))
				default:
					binary.LittleEndian.PutUint32(d[4*k:], v.i[k])
				}
			}
		}
	}
	return out
}

// texelOf reads the texel of f at p, with alpha 1 where f has none.
func texelOf(p []byte, f gputypes.TextureFormat) texel {
	var t texel
	t.f[3], t.i[3] = 1, 1
	_, n := formatSize(f)
	switch f {
	case gputypes.TextureFormatR8Unorm, gputypes.TextureFormatRG8Unorm, gputypes.TextureFormatRGBA8Unorm, gputypes.TextureFormatRGBA8UnormSrgb:
		for k := range n {
			t.f[k] = float32(p[k]) / 255
		}
	case gputypes.TextureFormatR16Float, gputypes.TextureFormatRG16Float, gputypes.TextureFormatRGBA16Float:
		for k := range n {
			t.f[k] = halfToFloat(binary.LittleEndian.Uint16(p[2*k:]))
		}
	case gputypes.TextureFormatR32Float, gputypes.TextureFormatRG32Float, gputypes.TextureFormatRGBA32Float:
		for k := range n {
			t.f[k] = math.Float32frombits(binary.LittleEndian.Uint32(p[4*k:]))
		}
	case gputypes.TextureFormatRGB10A2Unorm:
		v := binary.LittleEndian.Uint32(p)
		t.f = [4]float32{float32(v&0x3ff) / 1023, float32(v>>10&0x3ff) / 1023, float32(v>>20&0x3ff) / 1023, float32(v>>30) / 3}
	case gputypes.TextureFormatRG11B10Ufloat:
		v := binary.LittleEndian.Uint32(p)
		t.f = [4]float32{smallFloat(v&0x7ff, 6), smallFloat(v>>11&0x7ff, 6), smallFloat(v>>22, 5), 1}
	case gputypes.TextureFormatR8Sint, gputypes.TextureFormatRG8Sint, gputypes.TextureFormatRGBA8Sint:
		for k := range n {
			t.i[k] = uint32(int32(int8(p[k])))
		}
	case gputypes.TextureFormatR8Uint, gputypes.TextureFormatRG8Uint, gputypes.TextureFormatRGBA8Uint:
		for k := range n {
			t.i[k] = uint32(p[k])
		}
	case gputypes.TextureFormatR16Sint, gputypes.TextureFormatRG16Sint, gputypes.TextureFormatRGBA16Sint:
		for k := range n {
			t.i[k] = uint32(int32(int16(binary.LittleEndian.Uint16(p[2*k:]))))
		}
	case gputypes.TextureFormatR16Uint, gputypes.TextureFormatRG16Uint, gputypes.TextureFormatRGBA16Uint:
		for k := range n {
			t.i[k] = uint32(binary.LittleEndian.Uint16(p[2*k:]))
		}
	case gputypes.TextureFormatR32Sint, gputypes.TextureFormatRG32Sint, gputypes.TextureFormatRGBA32Sint,
		gputypes.TextureFormatR32Uint, gputypes.TextureFormatRG32Uint, gputypes.TextureFormatRGBA32Uint:
		for k := range n {
			t.i[k] = binary.LittleEndian.Uint32(p[4*k:])
		}
	case gputypes.TextureFormatRGB10A2Uint:
		v := binary.LittleEndian.Uint32(p)
		t.i = [4]uint32{v & 0x3ff, v >> 10 & 0x3ff, v >> 20 & 0x3ff, v >> 30}
	}
	return t
}

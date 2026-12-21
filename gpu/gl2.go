package gpu

import (
	"math"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// WebGL 2's buffer targets beyond the array and element ones, and its
// clearBuffer buffers.
const (
	CopyReadBuffer          = 0x8F36
	CopyWriteBuffer         = 0x8F37
	UniformBuffer           = 0x8A11
	PixelPackBuffer         = 0x88EB
	PixelUnpackBuffer       = 0x88EC
	TransformFeedbackBuffer = 0x8C8E

	Color   = 0x1800
	Depth   = 0x1801
	Stencil = 0x1802
)

func isGL2Buffer(t uint32) bool {
	switch t {
	case CopyReadBuffer, CopyWriteBuffer, UniformBuffer, PixelPackBuffer, PixelUnpackBuffer, TransformFeedbackBuffer:
		return true
	}
	return false
}

// BufferOf is the buffer bound to target, 0 for none.
func (g *GL) BufferOf(target uint32) uint32 {
	switch target {
	case ArrayBuffer:
		return g.arrayBuf
	case ElementArrayBuffer:
		return g.elemBuf
	}
	return g.bufBinds[target]
}

// GetBufferSubData is n bytes at offset of the buffer bound to target.
func (g *GL) GetBufferSubData(target uint32, offset, n int) []byte {
	b := g.bound(target)
	if b != nil && n == -1 {
		n = len(b.data) - offset
	}
	switch {
	case b == nil:
		g.fail(InvalidOperation)
		return nil
	case offset < 0 || n < 0 || offset+n > len(b.data):
		g.fail(InvalidValue)
		return nil
	}
	return append([]byte(nil), b.data[offset:offset+n]...)
}

// CopyBufferSubData copies size bytes at ro of the buffer bound to rt to
// wo of that bound to wt.
func (g *GL) CopyBufferSubData(rt, wt uint32, ro, wo, size int) {
	r, w := g.bound(rt), g.bound(wt)
	switch {
	case r == nil || w == nil:
		g.fail(InvalidOperation)
		return
	case ro < 0 || wo < 0 || size < 0 || ro+size > len(r.data) || wo+size > len(w.data):
		g.fail(InvalidValue)
		return
	case r == w && ro < wo+size && wo < ro+size:
		g.fail(InvalidValue)
		return
	}
	copy(w.data[wo:wo+size], r.data[ro:ro+size])
	w.sync = true
}

// MaxUniformBufferBindings is how many uniform buffer binding points a
// WebGL 2 context has, as Chrome reports.
const MaxUniformBufferBindings = 72

// A bufferRange is what an indexed buffer binding point holds: a buffer
// and the range of it from offset, size bytes, or all of it if size is 0.
type bufferRange struct {
	buf          uint32
	offset, size int
}

// BindBufferRange binds the range of buffer id from offset, size bytes, or
// all of it if size is 0, to binding point i of target, and to target.
func (g *GL) BindBufferRange(target uint32, i int, id uint32, offset, size int) {
	switch target {
	case UniformBuffer:
		if i < 0 || i >= MaxUniformBufferBindings || offset < 0 || size < 0 || offset%256 != 0 {
			g.fail(InvalidValue)
			return
		}
		g.uniformBufs[i] = bufferRange{id, offset, size}
	case TransformFeedbackBuffer:
		if i < 0 || i >= 4 || offset < 0 || size < 0 || offset%4 != 0 {
			g.fail(InvalidValue)
			return
		}
	default:
		g.fail(InvalidEnum)
		return
	}
	g.BindBuffer(target, id)
}

// EnableColorBufferFloat makes the float formats color-renderable, as
// EXT_color_buffer_float does.
func (g *GL) EnableColorBufferFloat() { g.colorBufferFloat = true }

// FragDataLocation is the location of fragment output name of program p,
// -1 if it has none.
func (g *GL) FragDataLocation(p uint32, name string) int {
	l := g.linkedOf(p)
	if l == nil {
		g.fail(InvalidOperation)
		return -1
	}
	for _, o := range l.outputs {
		if o.name == name {
			return o.loc
		}
	}
	return -1
}

// Sampler objects.

func (g *GL) CreateSampler() uint32 {
	id := g.id()
	g.samplerObjs[id] = &samplerObj{sampling: defaultSampling()}
	return id
}

func (g *GL) DeleteSampler(id uint32) {
	delete(g.samplerObjs, id)
	for i, s := range g.samplerUnits {
		if s == id {
			g.samplerUnits[i] = 0
		}
	}
}

func (g *GL) BindSampler(unit int, id uint32) {
	if unit < 0 || unit >= len(g.samplerUnits) {
		g.fail(InvalidValue)
		return
	}
	if id != 0 && g.samplerObjs[id] == nil {
		g.fail(InvalidOperation)
		return
	}
	g.samplerUnits[unit] = id
}

// SamplerOf is the sampler object bound to unit.
func (g *GL) SamplerOf(unit int) uint32 {
	if unit < 0 || unit >= len(g.samplerUnits) {
		return 0
	}
	return g.samplerUnits[unit]
}

func (g *GL) SamplerParameter(id, pname uint32, v float32) {
	s := g.samplerObjs[id]
	if s == nil {
		g.fail(InvalidOperation)
		return
	}
	g.setSampling(&s.sampling, pname, v)
}

func (g *GL) SamplerParam(id, pname uint32) (float32, bool) {
	s := g.samplerObjs[id]
	if s == nil {
		g.fail(InvalidOperation)
		return 0, false
	}
	return g.samplingParam(s.sampling, pname)
}

// settle clears the drawing buffer if it was presented since it was last
// drawn, as the next draw into it would.
func (g *GL) settle() {
	if !g.fresh {
		return
	}
	g.Clear(0)
}

// writeColor writes px, w×h texels bottom row first, at x, y of c, the
// drawing buffer's color image if fbo is false.
func (g *GL) writeColor(c *colorTarget, fbo bool, x, y, w, h int, px []texel) {
	if w <= 0 || h <= 0 {
		return
	}
	size := texelSize(c.format)
	data := make([]byte, w*h*size)
	for r := range h {
		for col := range w {
			writeTexel(data[(r*w+col)*size:], c.format, px[r*w+col])
		}
	}
	g.dev.Queue().WriteTexture(&wgpu.ImageCopyTexture{Texture: c.tex, MipLevel: uint32(c.level), Origin: wgpu.Origin3D{X: uint32(x), Y: uint32(y), Z: uint32(c.layer)}}, data,
		&wgpu.ImageDataLayout{BytesPerRow: uint32(w * size), RowsPerImage: uint32(h)},
		&wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1})
	if c.msaa != nil && g.expand(c, x, y, w, h) != nil {
		g.fail(OutOfMemory)
	}
	if !fbo {
		g.Dirty, g.Stale = true, true
	}
}

// clipRect is x0, y0, x1, y1 inside t and, with the scissor test on, the
// scissor box.
func (g *GL) clipRect(t target, x0, y0, x1, y1 int) (int, int, int, int) {
	x0, y0, x1, y1 = max(x0, 0), max(y0, 0), min(x1, t.w), min(y1, t.h)
	if g.caps[ScissorTest] {
		x0, y0 = max(x0, g.scissor[0]), max(y0, g.scissor[1])
		x1, y1 = min(x1, g.scissor[0]+g.scissor[2]), min(y1, g.scissor[1]+g.scissor[3])
	}
	return x0, y0, x1, y1
}

// BlitFramebuffer copies the rectangle sx0, sy0, sx1, sy1 of the read
// buffer to dx0, dy0, dx1, dy1 of the draw buffers, scaled with filter,
// and of the depth buffer when mask asks and the rectangles are the
// whole of both.
func (g *GL) BlitFramebuffer(sx0, sy0, sx1, sy1, dx0, dy0, dx1, dy1 int, mask, filter uint32) {
	if mask&^(ColorBufferBit|DepthBufferBit|StencilBufferBit) != 0 || filter != Nearest && filter != Linear {
		g.fail(InvalidValue)
		if filter != Nearest && filter != Linear {
			g.err = InvalidEnum
		}
		return
	}
	if filter == Linear && mask&(DepthBufferBit|StencilBufferBit) != 0 {
		g.fail(InvalidOperation)
		return
	}
	if !g.open() {
		return
	}
	t, ok := g.target()
	if !ok {
		return
	}
	if g.readFB != 0 {
		if f := g.framebuffers[g.readFB]; f == nil || g.status(f) != FramebufferComplete {
			g.fail(InvalidFramebufferOperation)
			return
		}
	}
	// An antialiased drawing buffer is multisampled: blits may not draw
	// into it, and those from it must keep its size; and a framebuffer
	// may not blit into itself.
	if g.Samples(g.fb) > 0 || g.Samples(g.readFB) > 0 && (abs(sx1-sx0) != abs(dx1-dx0) || abs(sy1-sy0) != abs(dy1-dy0)) ||
		g.fb == g.readFB && g.fb != 0 {
		g.fail(InvalidOperation)
		return
	}
	if mask&StencilBufferBit != 0 && g.stencilFormat(g.readFB) != g.stencilFormat(g.fb) {
		g.fail(InvalidOperation)
		return
	}
	if mask&ColorBufferBit != 0 && (g.readFB != 0 || g.defaultRead != None) {
		sw, sh := sx1-sx0, sy1-sy0
		x0, y0 := min(sx0, sx1), min(sy0, sy1)
		px, f, ok := g.readRect(x0, y0, abs(sw), abs(sh))
		if !ok {
			return
		}
		for _, c := range t.colors {
			if c == nil {
				continue
			}
			if isInt(f) != isInt(c.format) || isUint(f) != isUint(c.format) || filter == Linear && (isInt(f) || isUint(f)) {
				g.fail(InvalidOperation)
				return
			}
		}
		g.settle()
		bx0, by0, bx1, by1 := g.clipRect(t, min(dx0, dx1), min(dy0, dy1), max(dx0, dx1), max(dy0, dy1))
		w, h := bx1-bx0, by1-by0
		if w > 0 && h > 0 && sw != 0 && sh != 0 {
			out := make([]texel, w*h)
			aw, ah := abs(sw), abs(sh)
			at := func(x, y int) texel {
				x, y = min(max(x, 0), aw-1), min(max(y, 0), ah-1)
				return px[y*aw+x]
			}
			for r := range h {
				for col := range w {
					// Where the center of the pixel falls in the source,
					// from its first corner.
					u := (float64(bx0+col) + 0.5 - float64(dx0)) / float64(dx1-dx0) * float64(sw)
					v := (float64(by0+r) + 0.5 - float64(dy0)) / float64(dy1-dy0) * float64(sh)
					sx, sy := float64(sx0-x0)+u, float64(sy0-y0)+v
					if filter == Nearest {
						out[r*w+col] = at(int(math.Floor(sx)), int(math.Floor(sy)))
						continue
					}
					fx, fy := sx-0.5, sy-0.5
					ix, iy := int(math.Floor(fx)), int(math.Floor(fy))
					ax, ay := float32(fx-float64(ix)), float32(fy-float64(iy))
					a, b, c, d := at(ix, iy), at(ix+1, iy), at(ix, iy+1), at(ix+1, iy+1)
					var o texel
					for k := range 4 {
						o.f[k] = (a.f[k]*(1-ax)+b.f[k]*ax)*(1-ay) + (c.f[k]*(1-ax)+d.f[k]*ax)*ay
					}
					out[r*w+col] = o
				}
			}
			for _, c := range t.colors {
				if c != nil {
					g.writeColor(c, t.fbo, bx0, by0, w, h, out)
				}
			}
		}
	}
	if mask&DepthBufferBit != 0 && t.depth != nil {
		g.blitDepth(t, sx0, sy0, sx1, sy1, dx0, dy0, dx1, dy1)
	}
}

// stencilFormat is the internal format of the stencil of framebuffer fb,
// 0 for none.
func (g *GL) stencilFormat(fb uint32) uint32 {
	if fb == 0 {
		if g.attrs.Stencil {
			return Depth24Stencil8
		}
		return 0
	}
	f := g.framebuffers[fb]
	if f == nil || f.stencil == (fbAttachment{}) {
		return 0
	}
	if f.stencil.tex != 0 {
		return g.textures[f.stencil.tex].ifmt
	}
	return g.renderbuffers[f.stencil.rb].ifmt
}

// blitDepth copies the depth image read to that of t when the blit is a
// copy of the whole of both, which is all WebGPU copies of depth allow.
func (g *GL) blitDepth(t target, sx0, sy0, sx1, sy1, dx0, dy0, dx1, dy1 int) {
	var src *wgpu.Texture
	var level, layer, w, h int
	if g.readFB == 0 {
		src, w, h = g.depth, g.W, g.H
	} else {
		f := g.framebuffers[g.readFB]
		a := f.depth
		if a == (fbAttachment{}) {
			return
		}
		w, h, _, _ = g.attachmentImage(a)
		if a.tex != 0 {
			src, level, layer = g.textures[a.tex].tex, a.level, a.layer
		} else {
			src = g.renderbuffers[a.rb].tex
		}
	}
	dst, dl, dz := g.depthTexture()
	if src == nil || dst == nil || sx0 != 0 || sy0 != 0 || sx1 != w || sy1 != h || dx0 != 0 || dy0 != 0 || dx1 != t.w || dy1 != t.h || w != t.w || h != t.h {
		return
	}
	enc, err := g.dev.CreateCommandEncoder(nil)
	if err != nil {
		return
	}
	enc.CopyTextureToTexture(src, dst, []wgpu.TextureCopy{{
		Source:      wgpu.ImageCopyTexture{Texture: src, MipLevel: uint32(level), Origin: wgpu.Origin3D{Z: uint32(layer)}, Aspect: gputypes.TextureAspectDepthOnly},
		Destination: wgpu.ImageCopyTexture{Texture: dst, MipLevel: uint32(dl), Origin: wgpu.Origin3D{Z: uint32(dz)}, Aspect: gputypes.TextureAspectDepthOnly},
		Size:        wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1}}})
	g.submit(enc)
}

// depthTexture is the depth image draws go to, with its level and layer.
func (g *GL) depthTexture() (*wgpu.Texture, int, int) {
	if g.fb == 0 {
		return g.depth, 0, 0
	}
	a := g.framebuffers[g.fb].depth
	if a.tex != 0 {
		return g.textures[a.tex].tex, a.level, a.layer
	}
	if r := g.renderbuffers[a.rb]; r != nil {
		return r.tex, 0, 0
	}
	return nil, 0, 0
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// A ValueKind is the kind of values a clearBuffer call gives.
type ValueKind = fmtKind

const (
	FloatValues = kindFloat
	IntValues   = kindInt
	UintValues  = kindUint
)

// ClearBuffer clears draw buffer i to f, or to iv for an integer one,
// for buffer Color; or the depth buffer to depth for Depth and
// DepthStencil, and the stencil to stencil for Stencil and DepthStencil,
// inside the scissor box and through the write masks. kind is the kind of
// values the call gave.
func (g *GL) ClearBuffer(buffer uint32, i int, kind fmtKind, f [4]float32, iv [4]uint32, depth float32, stencil int32) {
	switch buffer {
	case Color:
		if i < 0 || i >= MaxColorAttachments {
			g.fail(InvalidValue)
			return
		}
	case Depth, Stencil, DepthStencil:
		if i != 0 {
			g.fail(InvalidValue)
			return
		}
	default:
		g.fail(InvalidEnum)
		return
	}
	if !g.open() {
		return
	}
	t, ok := g.target()
	if !ok {
		return
	}
	if buffer != Color {
		var mask uint32
		if buffer != Stencil && t.depth != nil && !t.noDepth && g.depthMask {
			mask |= DepthBufferBit
		}
		if buffer != Depth && t.depth != nil && t.depthFormat.HasStencil() && g.stencil[0].writeMask&0xFF != 0 {
			mask |= StencilBufferBit
		}
		save, saveStencil := g.clearDepth, g.clearStencil
		g.clearDepth, g.clearStencil = depth, stencil
		t.colors = nil
		g.clearTarget(t, mask)
		g.clearDepth, g.clearStencil = save, saveStencil
		return
	}
	if buffer != Color || i >= len(t.colors) || t.colors[i] == nil {
		return
	}
	c := t.colors[i]
	switch {
	case isInt(c.format) && kind != kindInt, isUint(c.format) && kind != kindUint,
		!isInt(c.format) && !isUint(c.format) && kind != kindFloat:
		g.fail(InvalidOperation)
		return
	}
	if g.colorMask == ([4]bool{}) {
		return
	}
	g.settle()
	x0, y0, x1, y1 := g.clipRect(t, 0, 0, t.w, t.h)
	w, h := x1-x0, y1-y0
	if w <= 0 || h <= 0 {
		return
	}
	v := texel{f: f, i: iv}
	out := make([]texel, w*h)
	var old []texel
	if g.colorMask != [4]bool{true, true, true, true} {
		var err error
		if old, err = g.readColorRect(c, t.fbo, x0, y0, w, h); err != nil {
			return
		}
	}
	for k := range out {
		out[k] = v
		if old != nil {
			for ch, on := range g.colorMask {
				if !on {
					out[k].f[ch], out[k].i[ch] = old[k].f[ch], old[k].i[ch]
				}
			}
		}
	}
	g.writeColor(c, t.fbo, x0, y0, w, h, out)
}

// readColorRect reads w×h texels at x, y of c, bottom row first.
func (g *GL) readColorRect(c *colorTarget, fbo bool, x, y, w, h int) ([]texel, error) {
	if err := g.resolve(c); err != nil {
		return nil, err
	}
	tw, th := g.W, g.H
	if fbo {
		tw, th = g.attachmentSize(c)
	}
	all, err := g.readLayer(c.tex, c.format, c.level, c.layer, tw, th)
	if err != nil {
		return nil, err
	}
	out := make([]texel, w*h)
	for r := range h {
		sy := y + r
		for col := range w {
			out[r*w+col] = all[sy*tw+x+col]
		}
	}
	return out, nil
}

// attachmentSize is the size of the level c is of.
func (g *GL) attachmentSize(c *colorTarget) (int, int) {
	if t := g.textures[c.id]; c.id != 0 && t != nil {
		w, h, _ := t.mipSize(t.w, t.h, t.d, c.level)
		return w, h
	}
	for _, r := range g.renderbuffers {
		if r.tex == c.tex {
			return r.w, r.h
		}
	}
	return g.W, g.H
}

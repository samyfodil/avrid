package gpu

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// clearWGSL draws a triangle over the whole target at the clear depth, in
// the clear color, into as many color attachments as the target has.
func clearWGSL(n int) string {
	var b strings.Builder
	b.WriteString(`struct C { color: vec4<f32>, depth: f32 }
@group(0) @binding(0) var<uniform> c: C;
@vertex fn vs(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> {
	let p = vec2<f32>(f32((i << 1u) & 2u), f32(i & 2u)) * 2.0 - 1.0;
	return vec4<f32>(p, c.depth, 1.0);
}
struct O {
`)
	for i := range max(n, 1) {
		fmt.Fprintf(&b, "@location(%d) o%d: vec4<f32>,\n", i, i)
	}
	b.WriteString("}\n@fragment fn fs() -> O {\nvar o: O;\n")
	for i := range max(n, 1) {
		fmt.Fprintf(&b, "o.o%d = c.color;\n", i)
	}
	b.WriteString("return o;\n}\n")
	return b.String()
}

// A clearer draws the clears a pass's clear cannot make: those the color
// and depth masks or the scissor box limit.
type clearer struct {
	mods   map[int]*wgpu.ShaderModule
	layout *wgpu.BindGroupLayout
	pl     *wgpu.PipelineLayout
	buf    *wgpu.Buffer
	bg     *wgpu.BindGroup
	pipes  map[string]*wgpu.RenderPipeline
}

func (c *clearer) release() {
	if c == nil {
		return
	}
	for _, p := range c.pipes {
		p.Release()
	}
	c.bg.Release()
	c.buf.Release()
	c.pl.Release()
	c.layout.Release()
	for _, m := range c.mods {
		m.Release()
	}
}

func (g *GL) clearerOf() (*clearer, error) {
	if g.clr != nil {
		return g.clr, nil
	}
	c := &clearer{pipes: map[string]*wgpu.RenderPipeline{}, mods: map[int]*wgpu.ShaderModule{}}
	var err error
	if c.layout, err = g.dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: []gputypes.BindGroupLayoutEntry{{Binding: 0,
		Visibility: gputypes.ShaderStageVertex | gputypes.ShaderStageFragment,
		Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}}}}); err != nil {
		return nil, err
	}
	if c.pl, err = g.dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{c.layout}}); err != nil {
		return nil, err
	}
	if c.buf, err = g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: 32, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst}); err != nil {
		return nil, err
	}
	if c.bg, err = g.dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: c.layout,
		Entries: []wgpu.BindGroupEntry{{Binding: 0, Buffer: c.buf, Size: 32}}}); err != nil {
		return nil, err
	}
	g.clr = c
	return c, nil
}

// clearDrawn clears the buffers of mask in t by drawing, through the
// color, depth and stencil masks and inside the scissor box.
func (g *GL) clearDrawn(enc *wgpu.CommandEncoder, t target, mask uint32) error {
	c, err := g.clearerOf()
	if err != nil {
		return err
	}
	var write gputypes.ColorWriteMask
	if mask&ColorBufferBit != 0 {
		for i, bit := range [4]gputypes.ColorWriteMask{gputypes.ColorWriteMaskRed, gputypes.ColorWriteMaskGreen, gputypes.ColorWriteMaskBlue, gputypes.ColorWriteMaskAlpha} {
			if g.colorMask[i] {
				write |= bit
			}
		}
	}
	depth := mask&DepthBufferBit != 0 && t.depth != nil
	stencil := mask&StencilBufferBit != 0 && t.depth != nil && t.depthFormat.HasStencil()
	key := fmt.Sprint(write, t.depth != nil, t.depthFormat, depth, stencil, g.stencil[0].writeMask&0xFF, t.samples)
	for _, ct := range t.colors {
		if ct == nil {
			key += ",-"
		} else {
			key += fmt.Sprint(",", ct.format)
		}
	}
	pipe := c.pipes[key]
	if pipe == nil {
		mod := c.mods[len(t.colors)]
		if mod == nil {
			if mod, err = g.dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{WGSL: clearWGSL(len(t.colors))}); err != nil {
				return err
			}
			c.mods[len(t.colors)] = mod
		}
		desc := &wgpu.RenderPipelineDescriptor{Layout: c.pl, Multisample: multisample(t),
			Primitive: gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeNone},
			Vertex:    wgpu.VertexState{Module: mod, EntryPoint: "vs"}}
		if t.hasColor() {
			var targets []gputypes.ColorTargetState
			for _, ct := range t.colors {
				if ct == nil {
					targets = append(targets, gputypes.ColorTargetState{Format: gputypes.TextureFormatUndefined})
				} else {
					targets = append(targets, gputypes.ColorTargetState{Format: ct.format, WriteMask: write})
				}
			}
			desc.Fragment = &wgpu.FragmentState{Module: mod, EntryPoint: "fs", Targets: targets}
		}
		if t.depth != nil {
			desc.DepthStencil = &wgpu.DepthStencilState{Format: t.depthFormat, DepthWriteEnabled: depth,
				DepthCompare: gputypes.CompareFunctionAlways, StencilReadMask: 0xFFFFFFFF, StencilWriteMask: 0xFFFFFFFF}
			if stencil {
				replace := wgpu.StencilFaceState{Compare: gputypes.CompareFunctionAlways, FailOp: gputypes.StencilOperationReplace,
					DepthFailOp: gputypes.StencilOperationReplace, PassOp: gputypes.StencilOperationReplace}
				desc.DepthStencil.StencilFront, desc.DepthStencil.StencilBack = replace, replace
				desc.DepthStencil.StencilWriteMask = g.stencil[0].writeMask & 0xFF
			}
		}
		if pipe, err = g.dev.CreateRenderPipeline(desc); err != nil {
			return err
		}
		c.pipes[key] = pipe
	}
	var u [32]byte
	clampColor, bytes := false, true
	for _, ct := range t.colors {
		clampColor = clampColor || ct != nil && !isFloat(ct.format)
		bytes = bytes && (ct == nil || bytesFormat(ct.format))
	}
	for i, v := range g.clearColor {
		if clampColor {
			v = min(max(v, 0), 1)
		}
		if bytes {
			v = unorm8(v)
		}
		binary.LittleEndian.PutUint32(u[4*i:], math.Float32bits(v))
	}
	binary.LittleEndian.PutUint32(u[16:], math.Float32bits(min(max(g.clearDepth, 0), 1)))
	if err := g.dev.Queue().WriteBuffer(c.buf, 0, u[:]); err != nil {
		return err
	}
	p, err := g.pass(enc, t, false, false)
	if err != nil {
		return err
	}
	if g.caps[ScissorTest] {
		r, ok := g.scissorRect(t)
		if !ok {
			return p.End()
		}
		p.SetScissorRect(r)
	}
	p.SetPipeline(pipe)
	p.SetBindGroup(0, c.bg, nil)
	if stencil {
		p.SetStencilReference(uint32(g.clearStencil) & 0xFF)
	}
	p.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
	return p.End()
}

// scissorRect is the scissor box in t, false if it holds no pixel. GL
// counts its y up from the bottom row, which is every image's first.
func (g *GL) scissorRect(t target) (gputypes.ScissorRect, bool) {
	sy := g.scissor[1]
	x0, y0 := max(g.scissor[0], 0), max(sy, 0)
	x1, y1 := min(g.scissor[0]+g.scissor[2], t.w), min(sy+g.scissor[3], t.h)
	if x1 <= x0 || y1 <= y0 {
		return gputypes.ScissorRect{}, false
	}
	return gputypes.ScissorRect{X: uint32(x0), Y: uint32(y0), Width: uint32(x1 - x0), Height: uint32(y1 - y0)}, true
}

// multisample is the multisample state of pipelines drawing into t.
func multisample(t target) gputypes.MultisampleState {
	return gputypes.MultisampleState{Count: max(t.samples, 1), Mask: ^uint64(0)}
}

const expandWGSL = `@group(0) @binding(0) var t: texture_2d<f32>;
@vertex fn vs(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> {
	let p = vec2<f32>(f32((i << 1u) & 2u), f32(i & 2u)) * 2.0 - 1.0;
	return vec4<f32>(p, 0.0, 1.0);
}
@fragment fn fs(@builtin(position) p: vec4<f32>) -> @location(0) vec4<f32> {
	return textureLoad(t, vec2<i32>(p.xy), 0);
}
`

// An expander copies what was written into the single-sample image of a
// multisampled color image into each of its samples.
type expander struct {
	mod    *wgpu.ShaderModule
	layout *wgpu.BindGroupLayout
	pl     *wgpu.PipelineLayout
	pipes  map[gputypes.TextureFormat]*wgpu.RenderPipeline
}

func (e *expander) release() {
	if e == nil {
		return
	}
	for _, p := range e.pipes {
		p.Release()
	}
	e.pl.Release()
	e.layout.Release()
	e.mod.Release()
}

// expand copies the w×h texels at x, y, rows counted from the top, of the
// image of c into the samples of its multisampled image.
func (g *GL) expand(c *colorTarget, x, y, w, h int) error {
	e := g.expander
	if e == nil {
		e = &expander{pipes: map[gputypes.TextureFormat]*wgpu.RenderPipeline{}}
		var err error
		if e.mod, err = g.dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{WGSL: expandWGSL}); err != nil {
			return err
		}
		if e.layout, err = g.dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: []gputypes.BindGroupLayoutEntry{{Binding: 0,
			Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeUnfilterableFloat,
				ViewDimension: gputypes.TextureViewDimension2D}}}}); err != nil {
			return err
		}
		if e.pl, err = g.dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{e.layout}}); err != nil {
			return err
		}
		g.expander = e
	}
	pipe := e.pipes[c.format]
	if pipe == nil {
		var err error
		if pipe, err = g.dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{Layout: e.pl,
			Multisample: gputypes.MultisampleState{Count: 4, Mask: ^uint64(0)},
			Primitive:   gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeNone},
			Vertex:      wgpu.VertexState{Module: e.mod, EntryPoint: "vs"},
			Fragment: &wgpu.FragmentState{Module: e.mod, EntryPoint: "fs",
				Targets: []gputypes.ColorTargetState{{Format: c.format, WriteMask: gputypes.ColorWriteMaskAll}}}}); err != nil {
			return err
		}
		e.pipes[c.format] = pipe
	}
	bg, err := g.dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: e.layout, Entries: []wgpu.BindGroupEntry{{Binding: 0, TextureView: c.view}}})
	if err != nil {
		return err
	}
	defer bg.Release()
	enc, err := g.dev.CreateCommandEncoder(nil)
	if err != nil {
		return err
	}
	p, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{ColorAttachments: []wgpu.RenderPassColorAttachment{{View: c.msaa,
		LoadOp: gputypes.LoadOpLoad, StoreOp: gputypes.StoreOpStore}}})
	if err != nil {
		return err
	}
	p.SetPipeline(pipe)
	p.SetBindGroup(0, bg, nil)
	p.SetScissorRect(gputypes.ScissorRect{X: uint32(x), Y: uint32(y), Width: uint32(w), Height: uint32(h)})
	p.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
	p.End()
	g.submit(enc)
	return nil
}

// resolveWGSL averages the 4 samples of a pixel as SwiftShader, which
// Chrome draws WebGL with here, does: two pairs, then the pair of their
// averages, each average of 8-bit values rounded up. Formats of more
// bits are averaged as they are.
func resolveWGSL(bytes bool) string {
	avg := `fn avg(a: vec4<f32>, b: vec4<f32>) -> vec4<f32> { return (a + b) * 0.5; }
fn q(c: vec4<f32>) -> vec4<f32> { return c; }
fn out(c: vec4<f32>) -> vec4<f32> { return c; }
`
	if bytes {
		avg = `fn avg(a: vec4<f32>, b: vec4<f32>) -> vec4<f32> { return floor((a + b + 1.0) * 0.5); }
fn q(c: vec4<f32>) -> vec4<f32> { return round(clamp(c, vec4<f32>(0.0), vec4<f32>(1.0)) * 255.0); }
fn out(c: vec4<f32>) -> vec4<f32> { return c / 255.0; }
`
	}
	return `@group(0) @binding(0) var t: texture_multisampled_2d<f32>;
` + avg + `@vertex fn vs(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> {
	let p = vec2<f32>(f32((i << 1u) & 2u), f32(i & 2u)) * 2.0 - 1.0;
	return vec4<f32>(p, 0.0, 1.0);
}
@fragment fn fs(@builtin(position) p: vec4<f32>) -> @location(0) vec4<f32> {
	let i = vec2<i32>(p.xy);
	let a = avg(q(textureLoad(t, i, 0)), q(textureLoad(t, i, 1)));
	let b = avg(q(textureLoad(t, i, 2)), q(textureLoad(t, i, 3)));
	return out(avg(a, b));
}
`
}

// A resolver resolves multisampled images as Chrome does, on devices
// whose shaders can read their samples: gogpu's software rasterizer
// cannot, and resolves them itself, rounding to nearest.
type resolver struct {
	ok     bool
	mods   [2]*wgpu.ShaderModule
	layout *wgpu.BindGroupLayout
	pl     *wgpu.PipelineLayout
	pipes  map[gputypes.TextureFormat]*wgpu.RenderPipeline
}

func (r *resolver) release() {
	if r == nil || !r.ok {
		return
	}
	for _, p := range r.pipes {
		p.Release()
	}
	r.pl.Release()
	r.layout.Release()
	for _, m := range r.mods {
		m.Release()
	}
}

// unorm8 is v, in [0, 1], as the byte Chrome stores it as: rounded half
// up, where some GPUs round 127.5 down.
func unorm8(v float32) float32 {
	return float32(math.Floor(float64(v)*255+0.5)) / 255
}

// bytesFormat is whether f has 8-bit normalized channels.
func bytesFormat(f gputypes.TextureFormat) bool {
	switch f {
	case gputypes.TextureFormatRGBA8Unorm, gputypes.TextureFormatBGRA8Unorm,
		gputypes.TextureFormatR8Unorm, gputypes.TextureFormatRG8Unorm:
		return true
	}
	return false
}

func (r *resolver) pipe(g *GL, f gputypes.TextureFormat) (*wgpu.RenderPipeline, error) {
	if p := r.pipes[f]; p != nil {
		return p, nil
	}
	mod := r.mods[0]
	if bytesFormat(f) {
		mod = r.mods[1]
	}
	p, err := g.dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{Layout: r.pl,
		Primitive: gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, CullMode: gputypes.CullModeNone},
		Vertex:    wgpu.VertexState{Module: mod, EntryPoint: "vs"},
		Fragment: &wgpu.FragmentState{Module: mod, EntryPoint: "fs",
			Targets: []gputypes.ColorTargetState{{Format: f, WriteMask: gputypes.ColorWriteMaskAll}}}})
	if err != nil {
		return nil, err
	}
	r.pipes[f] = p
	return p, nil
}

// shaderResolve is whether multisampled images are resolved by the
// resolver rather than by the passes drawing into them.
func (g *GL) shaderResolve() bool {
	if g.resolver != nil {
		return g.resolver.ok
	}
	r := &resolver{pipes: map[gputypes.TextureFormat]*wgpu.RenderPipeline{}}
	g.resolver = r
	if webGLDevice.backend == gputypes.BackendSoftware {
		return false
	}
	var err error
	for i, bytes := range [2]bool{false, true} {
		if r.mods[i], err = g.dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{WGSL: resolveWGSL(bytes)}); err != nil {
			return false
		}
	}
	if r.layout, err = g.dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: []gputypes.BindGroupLayoutEntry{{Binding: 0,
		Visibility: wgpu.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeUnfilterableFloat,
			ViewDimension: gputypes.TextureViewDimension2D, Multisampled: true}}}}); err != nil {
		return false
	}
	if r.pl, err = g.dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{r.layout}}); err != nil {
		return false
	}
	if _, err = r.pipe(g, gputypes.TextureFormatRGBA8Unorm); err != nil {
		return false
	}
	r.ok = true
	return true
}

// msaaUsage is the usage of multisampled color images.
func (g *GL) msaaUsage() gputypes.TextureUsage {
	if g.shaderResolve() {
		return gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageTextureBinding
	}
	return gputypes.TextureUsageRenderAttachment
}

// resolve resolves c's multisampled image into its image if drawn into
// since it was last.
func (g *GL) resolve(c *colorTarget) error {
	if c == nil || c.unresolved == nil || !*c.unresolved || c.msaa == nil {
		return nil
	}
	*c.unresolved = false
	pipe, err := g.resolver.pipe(g, c.format)
	if err != nil {
		return err
	}
	bg, err := g.dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: g.resolver.layout, Entries: []wgpu.BindGroupEntry{{Binding: 0, TextureView: c.msaa}}})
	if err != nil {
		return err
	}
	defer bg.Release()
	enc, err := g.dev.CreateCommandEncoder(nil)
	if err != nil {
		return err
	}
	p, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{ColorAttachments: []wgpu.RenderPassColorAttachment{{View: c.view,
		LoadOp: gputypes.LoadOpClear, StoreOp: gputypes.StoreOpStore}}})
	if err != nil {
		return err
	}
	p.SetPipeline(pipe)
	p.SetBindGroup(0, bg, nil)
	p.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
	p.End()
	g.submit(enc)
	return nil
}

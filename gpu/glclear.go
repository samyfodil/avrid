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
// color and depth masks and inside the scissor box.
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
	key := fmt.Sprint(write, t.depth != nil, t.depthFormat, depth)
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
		desc := &wgpu.RenderPipelineDescriptor{Layout: c.pl,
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
		}
		if pipe, err = g.dev.CreateRenderPipeline(desc); err != nil {
			return err
		}
		c.pipes[key] = pipe
	}
	var u [32]byte
	clampColor := false
	for _, ct := range t.colors {
		clampColor = clampColor || ct != nil && !isFloat(ct.format)
	}
	for i, v := range g.clearColor {
		if clampColor {
			v = min(max(v, 0), 1)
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
	p.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
	return p.End()
}

// scissorRect is the scissor box in t, false if it holds no pixel. GL
// counts its y up from the bottom row, the drawing buffer's last row and
// a framebuffer's first.
func (g *GL) scissorRect(t target) (gputypes.ScissorRect, bool) {
	sy := t.h - g.scissor[1] - g.scissor[3]
	if t.fbo {
		sy = g.scissor[1]
	}
	x0, y0 := max(g.scissor[0], 0), max(sy, 0)
	x1, y1 := min(g.scissor[0]+g.scissor[2], t.w), min(sy+g.scissor[3], t.h)
	if x1 <= x0 || y1 <= y0 {
		return gputypes.ScissorRect{}, false
	}
	return gputypes.ScissorRect{X: uint32(x0), Y: uint32(y0), Width: uint32(x1 - x0), Height: uint32(y1 - y0)}, true
}

package gpu

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/naga/ir"
	"github.com/gogpu/wgpu"
)

// A tfVarying is an output of a vertex shader transform feedback
// captures: its name and type, and the expression of each of its
// components as the bits of a uint, columns of a matrix first.
type tfVarying struct {
	name, typ string
	size      int
	comps     []string
}

// TFVarying is the name, GLSL type and array length of output i of the
// transform feedback of program id, false if it has none.
func (g *GL) TFVarying(id uint32, i int) (name, typ string, size int, ok bool) {
	p := g.programs[id]
	if p == nil || p.l == nil || i < 0 || i >= len(p.l.tf) {
		return "", "", 0, false
	}
	v := p.l.tf[i]
	return v.name, v.typ, v.size, true
}

// TFCount is how many outputs program id captures, and whether each goes
// to a buffer of its own.
func (g *GL) TFCount(id uint32) (int, bool) {
	p := g.programs[id]
	if p == nil || p.l == nil {
		return 0, false
	}
	return len(p.l.tf), p.l.tfSeparate
}

// TransformFeedbackVaryings sets the outputs program id captures once
// next linked.
func (g *GL) TransformFeedbackVaryings(id uint32, names []string, separate bool) {
	p := g.programs[id]
	if p == nil {
		g.fail(InvalidValue)
		return
	}
	p.tfNames, p.tfSeparate = append([]string(nil), names...), separate
}

// tfVaryings are the outputs of p names, separate as limits allow.
func tfVaryings(p *program, names []string, separate bool) ([]tfVarying, error) {
	outs := map[string]decl{"gl_Position": {typ: "vec4"}, "gl_PointSize": {typ: "float"}}
	for _, o := range p.outs {
		outs[o.name] = o
	}
	var vs []tfVarying
	total := 0
	seen := map[string]bool{}
	for _, n := range names {
		o, ok := outs[n]
		if !ok || seen[n] {
			return nil, fmt.Errorf("transform feedback varying %s is not an output of the vertex shader", n)
		}
		seen[n] = true
		v := tfVarying{name: n, typ: o.typ, size: arrayLen(o.array)}
		conv := "floatBitsToUint(%s)"
		switch o.typ[0] {
		case 'i':
			conv = "uint(%s)"
		case 'u':
			conv = "%s"
		case 'b':
			conv = "uint(%s)"
		}
		cols, rows := 1, 1
		switch {
		case strings.HasPrefix(o.typ, "mat"):
			s := strings.TrimPrefix(o.typ, "mat")
			cols, _ = strconv.Atoi(s[:1])
			rows = cols
			if len(s) == 3 {
				rows, _ = strconv.Atoi(s[2:])
			}
		case strings.Contains(o.typ, "vec"):
			rows, _ = strconv.Atoi(o.typ[len(o.typ)-1:])
		}
		for e := range v.size {
			base := n
			if o.array != "" {
				base += "[" + strconv.Itoa(e) + "]"
			}
			for c := range cols {
				for r := range rows {
					x := base
					switch {
					case cols > 1:
						x = fmt.Sprintf("%s[%d][%d]", base, c, r)
					case rows > 1:
						x = fmt.Sprintf("%s[%d]", base, r)
					}
					v.comps = append(v.comps, fmt.Sprintf(conv, x))
				}
			}
		}
		if separate && len(v.comps) > 4 {
			return nil, fmt.Errorf("transform feedback varying %s has more than 4 components", n)
		}
		total += len(v.comps)
		vs = append(vs, v)
	}
	if separate && len(vs) > 4 || !separate && total > 128 {
		return nil, errors.New("too many transform feedback varyings")
	}
	return vs, nil
}

// A TFBinding is the range of a buffer transform feedback writes to,
// to its end if Size is 0.
type TFBinding struct {
	Buffer       uint32
	Offset, Size int
}

// Capture draws count vertices from first, instances times, as
// transform feedback does in mode, into binds, the vertices before
// written already holding as many: it is how many it writes, or -1 if
// the draw fails.
func (g *GL) Capture(mode uint32, first, count, instances int, binds []TFBinding, written int) int {
	l := g.linkedOf(g.prog)
	if l == nil || len(l.tf) == 0 {
		g.fail(InvalidOperation)
		return -1
	}
	switch mode {
	case Lines:
		count -= count % 2
	case Triangles:
		count -= count % 3
	}
	inBinds := map[uint32]bool{}
	for _, b := range binds {
		inBinds[b.Buffer] = true
	}
	for i := range g.attribs {
		if at := &g.attribs[i]; at.enabled && inBinds[at.buf] {
			g.fail(InvalidOperation)
			return -1
		}
	}
	k := 0
	strides := make([]int, len(l.tf))
	for i, v := range l.tf {
		strides[i] = len(v.comps)
		k += len(v.comps)
	}
	if !l.tfSeparate {
		strides = []int{k}
	}
	if len(binds) < len(strides) {
		g.fail(InvalidOperation)
		return -1
	}
	n := count * instances
	for i, stride := range strides {
		b := g.buffers[binds[i].Buffer]
		if b == nil {
			g.fail(InvalidOperation)
			return -1
		}
		room := len(b.data) - binds[i].Offset
		if binds[i].Size > 0 {
			room = min(room, binds[i].Size)
		}
		if (written+n)*stride*4 > room {
			g.fail(InvalidOperation)
			return -1
		}
	}
	if n <= 0 || !g.open() {
		return 0
	}
	t, ok := g.target()
	if !ok {
		return -1
	}
	g.capturing = &capture{n: count, k: k}
	err := g.draw(l, t, Points, first, count, false, 0, instances)
	c := g.capturing
	g.capturing = nil
	if err != nil {
		g.fail(InvalidOperation)
		return -1
	}
	at := 0
	for i, stride := range strides {
		b := g.buffers[binds[i].Buffer]
		for v := range n {
			dst := binds[i].Offset + (written+v)*stride*4
			copy(b.data[dst:dst+stride*4], c.out[(v*k+at)*4:(v*k+at+stride)*4])
		}
		b.sync = true
		at += stride
	}
	return n
}

// A capture is a draw transform feedback captures: n vertices of each
// instance of k components, out the bits of each, vertex after vertex.
type capture struct {
	n, k int
	out  []byte
}

// padding is how many vertices of zeros the vertex buffers of c's draw
// have after the vertices drawn: the two that make the last vertex the
// corner of a triangle, on gogpu's software rasterizer.
func (c *capture) padding() int {
	if c == nil || !SoftwareRasterizer() {
		return 0
	}
	return 2
}

// captureWidth is the width of the image the components captured are
// drawn into, a pixel each.
const captureWidth = 1024

// captureFS writes the component a point stands for to its pixel.
const captureFS = "#version 300 es\nflat in highp uint gs_tfv;\nout highp uint gs_o;\nvoid main() { gs_o = gs_tfv; }\n"

// captureVS is l's vertex shader drawing component j of k of each vertex
// at the pixel it goes to: gs_T holds the first vertex, the vertices of
// an instance, and the image's width and height. Each vertex is a point,
// or, where gs_U.y is set, as gogpu's software rasterizer draws no points,
// the first corner of a triangle over only that pixel's center that the
// two vertices after it, gs_U.x vertices into the draw, make the others
// of.
func captureVS(l *linked, j, k int) string {
	return l.capture + fmt.Sprintf(`uniform highp ivec4 gs_T;
uniform highp ivec4 gs_U;
flat out highp uint gs_tfv;
void main() {
 gs_main();
 int gs_v = int(gl_VertexIndex) - gs_T.x;
 int gs_r = gs_U.y == 0 ? 0 : (gs_v - gs_U.x) %% 3;
 int gs_p = (int(gl_InstanceIndex) * gs_T.y + gs_v - gs_r) * %d + %d;
 gs_tfv = %s;
 highp vec2 gs_c = vec2(float(gs_p %% gs_T.z), float(gs_p / gs_T.z));
 gs_c += gs_U.y == 0 ? vec2(0.5) : gs_r == 1 ? vec2(1.9, 0.0) : gs_r == 2 ? vec2(0.0, 1.9) : vec2(0.0);
 gl_Position = vec4(gs_c.x / float(gs_T.z) * 2.0 - 1.0, 1.0 - gs_c.y / float(gs_T.w) * 2.0, 0.0, 1.0);
}
`, k, j, l.capComps()[j])
}

// A capMod is a vertex shader of captureVS compiled, with where its
// gs_T is in its default uniform block and how big that is.
type capMod struct {
	mod        *wgpu.ShaderModule
	tAt, block int
}

func (g *GL) captureModule(l *linked, mask uint64, j int, group1 map[string]bool) (*capMod, error) {
	key := fmt.Sprintf("%d/%d", mask, j)
	if m := l.capMods[key]; m != nil {
		return m, nil
	}
	pc := *l.program
	pc.vs = captureVS(l, j, len(l.capComps()))
	m, info, err := parseStage(&pc, 0, l.bindings, group1)
	if err != nil {
		return nil, err
	}
	cm := &capMod{tAt: -1}
	if b := info.DefaultBlock; b != nil {
		cm.block = int((b.Size + 15) &^ 15)
		for _, mem := range b.Members {
			if mem.Name == "gs_T" {
				cm.tAt = int(mem.Offset)
			}
		}
	}
	if cm.tAt < 0 {
		return nil, errors.New("no gs_T")
	}
	if cm.mod, err = g.module(m); err != nil {
		return nil, err
	}
	if l.capMods == nil {
		l.capMods = map[string]*capMod{}
	}
	l.capMods[key] = cm
	return cm, nil
}

// capComps are the expressions of every component l captures.
func (l *linked) capComps() []string {
	var all []string
	for _, v := range l.tf {
		all = append(all, v.comps...)
	}
	return all
}

func (g *GL) captureFragment() (*wgpu.ShaderModule, error) {
	if g.capFS != nil {
		return g.capFS, nil
	}
	m, _, err := parseStage(&program{fs: captureFS}, 1, map[string]ir.ResourceBinding{}, nil)
	if err != nil {
		return nil, err
	}
	if g.capFS, err = g.module(m); err != nil {
		return nil, err
	}
	return g.capFS, nil
}

// runCapture draws the vertices of g.capturing with l's capture shaders
// and reads what they write back into it.
func (g *GL) runCapture(l *linked, v *variant, mask uint64, group1 map[string]bool, key string, layouts []gputypes.VertexBufferLayout,
	vbs []vertexBuf, entries []wgpu.BindGroupEntry, bg1 *wgpu.BindGroup, first, instances int) error {
	c := g.capturing
	total := c.n * instances * c.k
	w := min(total, captureWidth)
	h := (total + w - 1) / w
	if h > 8192 {
		return errors.New("too many components captured")
	}
	fs, err := g.captureFragment()
	if err != nil {
		return err
	}
	tex, err := g.dev.CreateTexture(&wgpu.TextureDescriptor{Size: wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
		MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension2D, Format: gputypes.TextureFormatR32Uint,
		Usage: gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageCopySrc})
	if err != nil {
		return err
	}
	defer tex.Release()
	view, err := g.dev.CreateTextureView(tex, nil)
	if err != nil {
		return err
	}
	defer view.Release()
	mods := make([]*capMod, c.k)
	for j := range c.k {
		if mods[j], err = g.captureModule(l, mask, j, group1); err != nil {
			return err
		}
	}
	tri := SoftwareRasterizer()
	offs := []int{0}
	if tri {
		offs = []int{0, 1, 2}
	}
	bgs := make([]*wgpu.BindGroup, len(offs))
	for o, off := range offs {
		data := make([]byte, mods[0].block)
		if l.block[0] != nil {
			copy(data, l.block[0].data)
		}
		for i, x := range [8]int{first, c.n, w, h, off, btoi(tri)} {
			binary.LittleEndian.PutUint32(data[mods[0].tAt+4*i:], uint32(int32(x)))
		}
		ub, err := g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: uint64(len(data)), Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst})
		if err != nil {
			return err
		}
		defer ub.Release()
		g.dev.Queue().WriteBuffer(ub, 0, data)
		es := append([]wgpu.BindGroupEntry(nil), entries...)
		for i := range es {
			if es[i].Binding == 0 && es[i].Buffer != nil {
				es[i].Buffer, es[i].Size = ub, uint64(len(data))
			}
		}
		if bgs[o], err = g.dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: v.layout[0], Entries: es}); err != nil {
			return err
		}
		defer bgs[o].Release()
	}
	enc, err := g.dev.CreateCommandEncoder(nil)
	if err != nil {
		return err
	}
	p, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{ColorAttachments: []wgpu.RenderPassColorAttachment{{View: view,
		LoadOp: gputypes.LoadOpClear, StoreOp: gputypes.StoreOpStore}}})
	if err != nil {
		return err
	}
	if bg1 != nil {
		p.SetBindGroup(1, bg1, nil)
	}
	for i, b := range vbs {
		p.SetVertexBuffer(uint32(i), b.buf, b.offset)
	}
	topo := gputypes.PrimitiveTopologyPointList
	if tri {
		topo = gputypes.PrimitiveTopologyTriangleList
	}
	for j := range c.k {
		pk := key + "|capture" + strconv.Itoa(j)
		pipe := l.pipes[pk]
		if pipe == nil {
			pipe, err = g.dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{Layout: v.pl,
				Primitive:   gputypes.PrimitiveState{Topology: topo, CullMode: gputypes.CullModeNone},
				Multisample: gputypes.MultisampleState{Count: 1, Mask: ^uint64(0)},
				Vertex:      wgpu.VertexState{Module: mods[j].mod, EntryPoint: "main", Buffers: layouts},
				Fragment: &wgpu.FragmentState{Module: fs, EntryPoint: "main",
					Targets: []gputypes.ColorTargetState{{Format: gputypes.TextureFormatR32Uint, WriteMask: gputypes.ColorWriteMaskAll}}}})
			if err != nil {
				p.End()
				return err
			}
			l.pipes[pk] = pipe
		}
		p.SetPipeline(pipe)
		for o, off := range offs {
			n := c.n - off
			if tri {
				n = (n + 2) / 3 * 3
			}
			if n > 0 {
				p.SetBindGroup(0, bgs[o], nil)
				p.Draw(gputypes.DrawArgs{VertexCount: uint32(n), InstanceCount: uint32(instances), FirstVertex: uint32(first + off)})
			}
		}
	}
	if err := p.End(); err != nil {
		return err
	}
	stride := uint32(w*4+255) &^ 255
	staging, err := g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: uint64(stride) * uint64(h), Usage: wgpu.BufferUsageCopyDst | wgpu.BufferUsageMapRead})
	if err != nil {
		return err
	}
	defer staging.Release()
	px, err := readTextureAt(g.dev, enc, tex, staging, stride, w, h, 0, 0)
	if err != nil {
		return err
	}
	c.out = make([]byte, total*4)
	for r := range h {
		n := min(w, total-r*w)
		copy(c.out[r*w*4:], px[r*int(stride):r*int(stride)+n*4])
	}
	return nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

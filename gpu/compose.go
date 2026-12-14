package gpu

import (
	"cmp"
	"encoding/binary"
	"image"
	"math"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"

	"github.com/samyfodil/avrid/compose"
)

// tileRows is how many rows of a layer one of its textures holds, a
// multiple of compose.BandRows.
const tileRows = 2048

// uniSize is the bytes of U.
const uniSize = 176

// The backdrop passes run kern's integer arithmetic: unpremultiplying by
// a 16.16 reciprocal, a color matrix in 1<<12 fixed point, Skia's Gauss
// pass of three boxes summed exactly then scaled by a 32-bit reciprocal,
// whose 64-bit product is taken in 16-bit halves, and div255.
const composeWGSL = `
struct U {
	off: vec2<i32>, pad: vec2<i32>, color: vec4<f32>,
	// The frame pixels a backdrop filters, x0, y0, x1, y1.
	rect: vec4<i32>,
	// The Gauss pass's factor and half, and the backdrop's opacity.
	gauss: vec4<u32>,
	// The reach, left and right, of its three boxes, and where the
	// backdrop's mask starts in the frame.
	reach: vec4<i32>, reach2: vec4<i32>,
	m: array<vec4<i32>, 5>,
}
@group(0) @binding(0) var<uniform> u: U;
@group(0) @binding(1) var layer: texture_2d<f32>;
@group(0) @binding(2) var under: texture_2d<f32>;
@group(0) @binding(3) var nearest: sampler;
@group(0) @binding(4) var mask: texture_2d<f32>;

@vertex fn vs(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> {
	let x = f32((i << 1u) & 2u);
	let y = f32(i & 2u);
	return vec4<f32>(x * 2.0 - 1.0, 1.0 - y * 2.0, 0.0, 1.0);
}

fn bytes(v: vec4<f32>) -> vec4<u32> { return vec4<u32>(round(v * 255.0)); }

// texel is t's pixel at, sampled at its centre rather than loaded, as
// naga's GLSL binds a texture to its unit only if it is sampled.
fn texel(t: texture_2d<f32>, at: vec2<i32>) -> vec4<f32> {
	return textureSampleLevel(t, nearest, (vec2<f32>(at) + 0.5) / vec2<f32>(textureDimensions(t)), 0.0);
}

@fragment fn over(@builtin(position) p: vec4<f32>) -> @location(0) vec4<f32> {
	let at = vec2<i32>(p.xy);
	let s = bytes(texel(layer, at + u.off));
	let d = bytes(texel(under, at));
	if s.a == 0u {
		return vec4<f32>(d) / 255.0;
	}
	let fade = u32(round(u.color.a * 255.0));
	if fade != 0u && fade != 255u && u.color.r != 0.0 {
		// As Chrome's compositor draws a surface.
		let inv = 255u - ((s.a * (fade + 1u)) >> 8u);
		return vec4<f32>((((s * (fade + 1u)) >> vec4<u32>(8u)) + div255(d * inv)) & vec4<u32>(255u)) / 255.0;
	}
	if fade != 0u && fade != 255u {
		// As Skia restores a saved layer drawn with an opacity.
		let scale = fade + 1u;
		let prod = 0xffffu - s.a * scale;
		let inv = (prod + (prod >> 8u)) >> 8u;
		return vec4<f32>(((s * scale + d * inv) >> vec4<u32>(8u)) & vec4<u32>(255u)) / 255.0;
	}
	let r = (s + ((d * (256u - s.a)) >> vec4<u32>(8u))) & vec4<u32>(255u);
	return vec4<f32>(r) / 255.0;
}

@fragment fn fill() -> @location(0) vec4<f32> { return u.color; }

fn div255(x: vec4<u32>) -> vec4<u32> {
	let y = x + 128u;
	return (y + (y >> vec4<u32>(8u))) >> vec4<u32>(8u);
}

fn mirror(i: i32, n: i32) -> i32 {
	var k = i % (2 * n);
	if k < 0 {
		k += 2 * n;
	}
	if k >= n {
		k = 2 * n - 1 - k;
	}
	return k;
}

fn tri(m: i32) -> u32 {
	if m < 0 {
		return 0u;
	}
	let a = u32(m);
	return (a + 2u) * (a + 1u) / 2u;
}

// weight is how many ways the three boxes' offsets add up to k.
fn weight(k: i32) -> u32 {
	let n = k + u.reach.x + u.reach.z + u.reach2.x;
	let a = u.reach.x + u.reach.y + 1;
	let b = u.reach.z + u.reach.w + 1;
	let c = u.reach2.x + u.reach2.y + 1;
	return tri(n) + tri(n - a - b) + tri(n - a - c) + tri(n - b - c) - tri(n - a) - tri(n - b) - tri(n - c) - tri(n - a - b - c);
}

fn mulhi(a: u32, b: u32) -> u32 {
	let al = a & 0xffffu;
	let ah = a >> 16u;
	let bl = b & 0xffffu;
	let bh = b >> 16u;
	let lo = al * bl;
	let m1 = ah * bl;
	let m2 = al * bh;
	let carry = ((lo >> 16u) + (m1 & 0xffffu) + (m2 & 0xffffu)) >> 16u;
	return ah * bh + (m1 >> 16u) + (m2 >> 16u) + carry;
}

fn gauss(s: vec4<u32>) -> vec4<f32> {
	let f = u.gauss.x;
	let h = u.gauss.y;
	let o = vec4<u32>(mulhi(s.x + h, f), mulhi(s.y + h, f), mulhi(s.z + h, f), mulhi(s.w + h, f)) & vec4<u32>(255u);
	return vec4<f32>(o) / 255.0;
}

@fragment fn blurRows(@builtin(position) p: vec4<f32>) -> @location(0) vec4<f32> {
	let at = vec2<i32>(p.xy);
	let x0 = u.rect.x;
	let bw = u.rect.z - u.rect.x;
	var s = vec4<u32>(0u);
	for (var k = -(u.reach.x + u.reach.z + u.reach2.x); k <= u.reach.y + u.reach.w + u.reach2.y; k++) {
		s += weight(k) * bytes(texel(layer, vec2<i32>(x0 + mirror(at.x - x0 + k, bw), at.y)));
	}
	return gauss(s);
}

@fragment fn blurCols(@builtin(position) p: vec4<f32>) -> @location(0) vec4<f32> {
	let at = vec2<i32>(p.xy);
	let y0 = u.rect.y;
	let bh = u.rect.w - u.rect.y;
	var s = vec4<u32>(0u);
	for (var k = -(u.reach.x + u.reach.z + u.reach2.x); k <= u.reach.y + u.reach.w + u.reach2.y; k++) {
		s += weight(k) * bytes(texel(layer, vec2<i32>(at.x, y0 + mirror(at.y - y0 + k, bh))));
	}
	return gauss(s);
}

fn coef(i: i32) -> i32 { return u.m[i / 4][i % 4]; }

@fragment fn matrix(@builtin(position) p: vec4<f32>) -> @location(0) vec4<f32> {
	let px = bytes(texel(layer, vec2<i32>(p.xy)));
	let a = px.w;
	var c = vec4<i32>(0, 0, 0, i32(a));
	if a != 0u {
		let inv = ((255u << 16u) + a / 2u) / a;
		let un = min((px * inv + (1u << 15u)) >> vec4<u32>(16u), vec4<u32>(255u));
		c = vec4<i32>(i32(un.x), i32(un.y), i32(un.z), i32(a));
	}
	var o = vec4<u32>(0u);
	for (var k = 0; k < 4; k++) {
		let v = (coef(5 * k) * c.x + coef(5 * k + 1) * c.y + coef(5 * k + 2) * c.z + coef(5 * k + 3) * c.w + coef(5 * k + 4) + 2048) >> 12u;
		o[k] = u32(clamp(v, 0, 255));
	}
	let rgb = div255(o * o.w);
	return vec4<f32>(f32(rgb.x), f32(rgb.y), f32(rgb.z), f32(o.w)) / 255.0;
}

@fragment fn backdrop(@builtin(position) p: vec4<f32>) -> @location(0) vec4<f32> {
	let at = vec2<i32>(p.xy);
	let d = bytes(texel(under, at));
	let v = bytes(texel(mask, at - u.reach2.zw)).x;
	if v == 0u {
		return vec4<f32>(d) / 255.0;
	}
	var s = bytes(texel(layer, at));
	if v < 255u {
		s = (s * v + 127u) / 255u;
	}
	let alpha = u.gauss.z;
	let inv = 255u - div255(vec4<u32>(s.w * alpha)).x;
	return vec4<f32>(min(vec4<u32>(255u), div255(s * alpha) + div255(d * inv))) / 255.0;
}

@fragment fn show(@builtin(position) p: vec4<f32>) -> @location(0) vec4<f32> {
	return vec4<f32>(texel(layer, vec2<i32>(p.xy)).rgb, 1.0);
}
`

// A Compositor draws frames of compose.Layers on the GPU to the pixels
// compose.Draw draws, keeping each layer's pixels from frame to frame and
// uploading only its bands that changed.
type Compositor struct {
	// Backend names the device the compositor draws with, and Hardware
	// is set if it is a GPU rather than a rasterizer on the CPU.
	Backend    string
	Hardware   bool
	dev        *wgpu.Device
	inst       *wgpu.Instance
	W, H       int
	acc, under *wgpu.Texture
	accV       *wgpu.TextureView
	underV     *wgpu.TextureView
	staging    *wgpu.Buffer
	stride     uint32
	bgl        *wgpu.BindGroupLayout
	pl         *wgpu.PipelineLayout
	mod        *wgpu.ShaderModule
	over, fill *wgpu.RenderPipeline
	// The backdrop's passes: a color matrix, the rows and the columns of
	// a blur, and laying it back through its mask.
	matrix, blurRows, blurCols, backdrop *wgpu.RenderPipeline
	// pong are frame-sized textures a backdrop is filtered in.
	pong    [2]*wgpu.Texture
	pongV   [2]*wgpu.TextureView
	masks   map[uint64]*maskTex
	nearest *wgpu.Sampler
	show    map[gputypes.TextureFormat]*wgpu.RenderPipeline
	uni     *wgpu.Buffer
	uniN    int
	uniData []byte
	layers  map[uint64]*layerTex
	frame   uint64

	surface      *wgpu.Surface
	format       gputypes.TextureFormat
	surfW, surfH int

	// kept is set while Kept draws, from the pixels kept alone.
	kept   bool
	enc    *wgpu.CommandEncoder
	pass   *wgpu.RenderPassEncoder
	target *wgpu.TextureView
	trash  []interface{ Release() }
}

type layerTex struct {
	w, h  int
	tiles []tile
	ver   []uint64
	seen  uint64
}

type tile struct {
	t *wgpu.Texture
	v *wgpu.TextureView
}

// maskTex is a backdrop's mask, uploaded, and its bytes.
type maskTex struct {
	tile
	w, h int
	data []byte
	seen uint64
}

// NewCompositor is a compositor of w×h frames.
func NewCompositor(w, h int) (*Compositor, error) { return newCompositor(w, h, false) }

// NewHardwareCompositor is NewCompositor on a GPU: where the device it would
// draw with runs on the CPU, it fails with ErrCPUDevice, having made no
// device.
func NewHardwareCompositor(w, h int) (*Compositor, error) { return newCompositor(w, h, true) }

func newCompositor(w, h int, hardware bool) (*Compositor, error) {
	d := compositorDevice(hardware)
	if d.err != nil {
		return nil, d.err
	}
	c := &Compositor{dev: d.dev, inst: d.inst, Backend: d.name, Hardware: !d.cpu, layers: map[uint64]*layerTex{}, masks: map[uint64]*maskTex{}, show: map[gputypes.TextureFormat]*wgpu.RenderPipeline{}}
	if err := c.pipelines(); err != nil {
		c.Close()
		return nil, err
	}
	if err := c.Resize(w, h); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Compositor) pipelines() error {
	var err error
	if c.mod, err = c.dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{WGSL: composeWGSL}); err != nil {
		return err
	}
	tex := &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}
	if c.bgl, err = c.dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: []gputypes.BindGroupLayoutEntry{
		{Binding: 0, Visibility: gputypes.ShaderStageFragment, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}},
		{Binding: 1, Visibility: gputypes.ShaderStageFragment, Texture: tex},
		{Binding: 2, Visibility: gputypes.ShaderStageFragment, Texture: tex},
		{Binding: 3, Visibility: gputypes.ShaderStageFragment, Sampler: &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering}},
		{Binding: 4, Visibility: gputypes.ShaderStageFragment, Texture: tex},
	}}); err != nil {
		return err
	}
	if c.nearest, err = c.dev.CreateSampler(&wgpu.SamplerDescriptor{AddressModeU: gputypes.AddressModeClampToEdge, AddressModeV: gputypes.AddressModeClampToEdge,
		AddressModeW: gputypes.AddressModeClampToEdge, MagFilter: gputypes.FilterModeNearest, MinFilter: gputypes.FilterModeNearest, MipmapFilter: gputypes.FilterModeNearest}); err != nil {
		return err
	}
	if c.pl, err = c.dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{c.bgl}}); err != nil {
		return err
	}
	for _, p := range []struct {
		to **wgpu.RenderPipeline
		fs string
	}{{&c.over, "over"}, {&c.fill, "fill"}, {&c.matrix, "matrix"}, {&c.blurRows, "blurRows"}, {&c.blurCols, "blurCols"}, {&c.backdrop, "backdrop"}} {
		if *p.to, err = c.pipeline(p.fs, gputypes.TextureFormatRGBA8Unorm); err != nil {
			return err
		}
	}
	return nil
}

func (c *Compositor) pipeline(fs string, f gputypes.TextureFormat) (*wgpu.RenderPipeline, error) {
	return c.dev.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{Layout: c.pl,
		Primitive: gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, FrontFace: gputypes.FrontFaceCCW, CullMode: gputypes.CullModeNone},
		Vertex:    wgpu.VertexState{Module: c.mod, EntryPoint: "vs"},
		Fragment: &wgpu.FragmentState{Module: c.mod, EntryPoint: fs,
			Targets: []gputypes.ColorTargetState{{Format: f, WriteMask: gputypes.ColorWriteMaskAll}}}})
}

// Resize makes frames w×h, their pixels transparent black until drawn.
func (c *Compositor) Resize(w, h int) error {
	w, h = max(w, 1), max(h, 1)
	if c.acc != nil && c.W == w && c.H == h {
		return nil
	}
	c.releaseFrame()
	c.W, c.H = w, h
	var err error
	if c.acc, c.accV, err = c.texture(w, h, gputypes.TextureUsageRenderAttachment|gputypes.TextureUsageCopySrc|gputypes.TextureUsageCopyDst|gputypes.TextureUsageTextureBinding); err != nil {
		return err
	}
	if c.under, c.underV, err = c.texture(w, h, gputypes.TextureUsageCopyDst|gputypes.TextureUsageTextureBinding); err != nil {
		return err
	}
	for i := range c.pong {
		if c.pong[i], c.pongV[i], err = c.texture(w, h, gputypes.TextureUsageRenderAttachment|gputypes.TextureUsageTextureBinding); err != nil {
			return err
		}
	}
	c.stride = uint32(w*4+255) &^ 255
	c.staging, err = c.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: uint64(c.stride) * uint64(h), Usage: wgpu.BufferUsageCopyDst | wgpu.BufferUsageMapRead})
	return err
}

func (c *Compositor) texture(w, h int, usage gputypes.TextureUsage) (*wgpu.Texture, *wgpu.TextureView, error) {
	t, err := c.dev.CreateTexture(&wgpu.TextureDescriptor{Size: wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
		MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension2D, Format: gputypes.TextureFormatRGBA8Unorm, Usage: usage})
	if err != nil {
		return nil, nil, err
	}
	v, err := c.dev.CreateTextureView(t, nil)
	if err != nil {
		t.Release()
		return nil, nil, err
	}
	return t, v, nil
}

// Draw draws layers in turn into the frame, as compose.Draw draws them
// into an image of the frame's pixels.
func (c *Compositor) Draw(layers []compose.Layer) error {
	c.frame++
	enc, err := c.dev.CreateCommandEncoder(nil)
	if err != nil {
		return err
	}
	slots := 0
	for i := range layers {
		l := &layers[i]
		if l.Backdrop != nil {
			slots += 1 + 2*len(l.Backdrop.Ops)
		}
		if l.Pix == nil {
			slots++
		} else if l.Over {
			slots += l.Src.Dy()/tileRows + 2
		} else if c.kept {
			slots += l.Src.Dy()/compose.BandRows + 2
		}
	}
	if err := c.reserve(slots); err != nil {
		enc.Finish()
		return err
	}
	c.enc = enc
	c.uniData = c.uniData[:0]
	frame := image.Rect(0, 0, c.W, c.H)
	for i := range layers {
		l := &layers[i]
		src := l.Src
		if l.Pix != nil {
			src = src.Intersect(image.Rect(0, 0, l.W, l.H))
		}
		r := src.Sub(l.Src.Min).Add(l.At).Intersect(frame)
		if r.Empty() {
			continue
		}
		if l.Pix == nil {
			if err := c.drawFill(r, l.Color); err != nil {
				return c.abort(err)
			}
			continue
		}
		id := l.ID
		if id == 0 {
			id = 1<<63 | uint64(i)
		}
		if l.Backdrop != nil {
			if err := c.filterBackdrop(id, l, r); err != nil {
				return c.abort(err)
			}
		}
		lt, err := c.upload(id, l, r.Sub(l.At).Add(l.Src.Min))
		if err != nil {
			return c.abort(err)
		}
		if lt == nil {
			if !l.Over {
				if err := c.drawFill(r, 0xffffffff); err != nil {
					return c.abort(err)
				}
			}
			continue
		}
		if l.Over {
			err = c.drawOver(lt, l, r)
		} else {
			err = c.copyLayer(lt, l, r)
		}
		if err != nil {
			return c.abort(err)
		}
	}
	c.endPass()
	for id, lt := range c.layers {
		if lt.seen != c.frame {
			lt.release()
			delete(c.layers, id)
		}
	}
	for id, m := range c.masks {
		if m.seen != c.frame {
			m.v.Release()
			m.t.Release()
			delete(c.masks, id)
		}
	}
	if len(c.uniData) > 0 {
		if len(c.uniData)%512 != 0 {
			c.uniData = append(c.uniData, make([]byte, 256)...)
		}
		c.dev.Queue().WriteBuffer(c.uni, 0, c.uniData)
	}
	cmd, err := enc.Finish()
	c.enc = nil
	if err != nil {
		c.emptyTrash()
		return err
	}
	_, err = c.dev.Queue().Submit(cmd)
	c.emptyTrash()
	return err
}

// Kept is Draw from the pixels of the layers the compositor keeps, as the
// frames before uploaded them: it reads none of the layers' pixels, so
// they may be changing as it draws, and draws white where a layer's
// pixels were never uploaded.
func (c *Compositor) Kept(layers []compose.Layer) error {
	c.kept = true
	defer func() { c.kept = false }()
	return c.Draw(layers)
}

// Upload uploads rows y0 up to y1 of layer l, which the last Draw drew,
// as it uploads what it draws, for Kept to draw them later: those of its
// bands whose version is known, the others keeping what was uploaded
// before.
func (c *Compositor) Upload(l *compose.Layer, y0, y1 int) error {
	y0, y1 = max(y0, 0), min(y1, l.H)
	if l.Pix == nil || l.ID == 0 || y0 >= y1 || c.layers[l.ID] == nil || l.Bands == nil {
		return nil
	}
	b0, b1 := y0/compose.BandRows, (y1+compose.BandRows-1)/compose.BandRows
	for b := b0; b < b1; {
		for b < b1 && (b >= len(l.Bands) || l.Bands[b] == 0) {
			b++
		}
		e := b
		for e < b1 && e < len(l.Bands) && l.Bands[e] != 0 {
			e++
		}
		if b < e {
			if _, err := c.upload(l.ID, l, image.Rect(0, max(b*compose.BandRows, y0), l.W, min(e*compose.BandRows, y1))); err != nil {
				return err
			}
		}
		b = e
	}
	return nil
}

func (c *Compositor) abort(err error) error {
	if c.pass != nil {
		c.pass.End()
		c.pass = nil
	}
	c.enc.Finish()
	c.enc = nil
	c.emptyTrash()
	return err
}

func (c *Compositor) emptyTrash() {
	for _, r := range c.trash {
		r.Release()
	}
	c.trash = c.trash[:0]
}

// upload is the layer's textures, made and holding rows want of its
// pixels.
func (c *Compositor) upload(id uint64, l *compose.Layer, want image.Rectangle) (*layerTex, error) {
	lt := c.layers[id]
	if c.kept {
		if lt == nil || lt.w != l.W || lt.h != l.H {
			return nil, nil
		}
		lt.seen = c.frame
		return lt, nil
	}
	if lt != nil && (lt.w != l.W || lt.h != l.H) {
		lt.release()
		lt = nil
	}
	if lt == nil {
		lt = &layerTex{w: l.W, h: l.H, tiles: make([]tile, (l.H+tileRows-1)/tileRows), ver: make([]uint64, (l.H+compose.BandRows-1)/compose.BandRows)}
		c.layers[id] = lt
	}
	lt.seen = c.frame
	for t := want.Min.Y / tileRows; t*tileRows < want.Max.Y; t++ {
		if lt.tiles[t].t != nil {
			continue
		}
		h := min(tileRows, l.H-t*tileRows)
		var err error
		if lt.tiles[t].t, lt.tiles[t].v, err = c.texture(l.W, h, gputypes.TextureUsageCopyDst|gputypes.TextureUsageCopySrc|gputypes.TextureUsageTextureBinding); err != nil {
			return nil, err
		}
		for b := t * tileRows / compose.BandRows; b < len(lt.ver) && b < (t+1)*tileRows/compose.BandRows; b++ {
			lt.ver[b] = 0
		}
	}
	write := func(y0, y1 int) error {
		for y0 < y1 {
			t := y0 / tileRows
			n := min(y1, (t+1)*tileRows) - y0
			err := c.dev.Queue().WriteTexture(&wgpu.ImageCopyTexture{Texture: lt.tiles[t].t, Origin: wgpu.Origin3D{Y: uint32(y0 - t*tileRows)}},
				l.Pix[y0*l.Stride:], &wgpu.ImageDataLayout{BytesPerRow: uint32(l.Stride), RowsPerImage: uploadRows(n)},
				&wgpu.Extent3D{Width: uint32(l.W), Height: uint32(n), DepthOrArrayLayers: 1})
			if err != nil {
				return err
			}
			y0 += n
		}
		return nil
	}
	if l.Bands == nil {
		// Of no version, but uploaded, for Kept.
		for b := want.Min.Y / compose.BandRows; b < len(lt.ver) && b*compose.BandRows < want.Max.Y; b++ {
			lt.ver[b] = unversioned
		}
		return lt, write(want.Min.Y, want.Max.Y)
	}
	y0 := -1
	flush := func(y1 int) error {
		if y0 < 0 {
			return nil
		}
		err := write(y0, min(y1, l.H))
		y0 = -1
		return err
	}
	last := (want.Max.Y - 1) / compose.BandRows
	for b := want.Min.Y / compose.BandRows; b <= last; b++ {
		v := uint64(0)
		if b < len(l.Bands) {
			v = l.Bands[b]
		}
		if v != 0 && lt.ver[b] == v {
			if err := flush(b * compose.BandRows); err != nil {
				return nil, err
			}
			continue
		}
		lt.ver[b] = cmp.Or(v, unversioned)
		if y0 < 0 {
			y0 = b * compose.BandRows
		}
	}
	return lt, flush((last + 1) * compose.BandRows)
}

// unversioned is the version of a band uploaded from a layer without
// band versions.
const unversioned = ^uint64(0)

func (lt *layerTex) release() {
	for _, t := range lt.tiles {
		if t.t != nil {
			t.v.Release()
			t.t.Release()
		}
	}
	lt.tiles = nil
}

// parts calls f with each part of frame rectangle r that one of the
// layer's tiles holds, and where that tile's pixels for r.Min are.
func parts(l *compose.Layer, r image.Rectangle, f func(t int, r image.Rectangle, sx, sy int)) {
	dy := l.Src.Min.Y - l.At.Y
	for y := r.Min.Y; y < r.Max.Y; {
		ly := y + dy
		t := ly / tileRows
		y1 := min(r.Max.Y, (t+1)*tileRows-dy)
		f(t, image.Rect(r.Min.X, y, r.Max.X, y1), r.Min.X-l.At.X+l.Src.Min.X, ly-t*tileRows)
		y = y1
	}
}

func (c *Compositor) copyLayer(lt *layerTex, l *compose.Layer, r image.Rectangle) (err error) {
	parts(l, r, func(t int, r image.Rectangle, sx, sy int) {
		// Kept fills white the rows of bands never uploaded.
		for y := r.Min.Y; y < r.Max.Y && err == nil; {
			ly := t*tileRows + sy + y - r.Min.Y
			have := lt.tiles[t].t != nil && (!c.kept || lt.ver[ly/compose.BandRows] != 0)
			y1 := y + 1
			for y1 < r.Max.Y {
				ly1 := t*tileRows + sy + y1 - r.Min.Y
				if lt.tiles[t].t != nil && (!c.kept || lt.ver[ly1/compose.BandRows] != 0) != have {
					break
				}
				y1++
			}
			if !have {
				err = c.drawFill(image.Rect(r.Min.X, y, r.Max.X, y1), 0xffffffff)
			} else {
				c.endPass()
				c.enc.CopyTextureToTexture(lt.tiles[t].t, c.acc, []wgpu.TextureCopy{{
					Source:      wgpu.ImageCopyTexture{Texture: lt.tiles[t].t, Origin: wgpu.Origin3D{X: uint32(sx), Y: uint32(sy + y - r.Min.Y)}},
					Destination: wgpu.ImageCopyTexture{Texture: c.acc, Origin: wgpu.Origin3D{X: uint32(r.Min.X), Y: uint32(y)}},
					Size:        wgpu.Extent3D{Width: uint32(r.Dx()), Height: uint32(y1 - y), DepthOrArrayLayers: 1}}})
			}
			y = y1
		}
	})
	return err
}

// drawOver lays the layer over the frame in r, reading what is there from
// a copy, as a pass cannot read the texture it draws to.
func (c *Compositor) drawOver(lt *layerTex, l *compose.Layer, r image.Rectangle) error {
	var surface uint32
	if l.Surface {
		surface = 1
	}
	c.endPass()
	c.enc.CopyTextureToTexture(c.acc, c.under, []wgpu.TextureCopy{{
		Source:      wgpu.ImageCopyTexture{Texture: c.acc, Origin: wgpu.Origin3D{X: uint32(r.Min.X), Y: uint32(r.Min.Y)}},
		Destination: wgpu.ImageCopyTexture{Texture: c.under, Origin: wgpu.Origin3D{X: uint32(r.Min.X), Y: uint32(r.Min.Y)}},
		Size:        wgpu.Extent3D{Width: uint32(r.Dx()), Height: uint32(r.Dy()), DepthOrArrayLayers: 1}}})
	var err error
	parts(l, r, func(t int, p image.Rectangle, sx, sy int) {
		if err == nil && lt.tiles[t].v != nil {
			err = c.draw(c.accV, c.over, lt.tiles[t].v, c.underV, nil, p, &uniforms{off: [2]int32{int32(sx - p.Min.X), int32(sy - p.Min.Y)}, color: uint32(l.Fade)<<24 | surface})
		}
	})
	return err
}

func (c *Compositor) drawFill(r image.Rectangle, color uint32) error {
	return c.draw(c.accV, c.fill, c.underV, c.underV, nil, r, &uniforms{color: color})
}

// draw runs pipe into target over frame rectangle r, reading views v,
// under and mask, if not nil, with uniforms u.
func (c *Compositor) draw(target *wgpu.TextureView, pipe *wgpu.RenderPipeline, v, under, mask *wgpu.TextureView, r image.Rectangle, u *uniforms) error {
	if c.pass != nil && c.target != target {
		c.endPass()
	}
	if c.pass == nil {
		p, err := c.enc.BeginRenderPass(&wgpu.RenderPassDescriptor{ColorAttachments: []wgpu.RenderPassColorAttachment{{View: target,
			LoadOp: gputypes.LoadOpLoad, StoreOp: gputypes.StoreOpStore}}})
		if err != nil {
			return err
		}
		c.pass, c.target = p, target
	}
	if mask == nil {
		mask = c.underV
	}
	at := c.uniform(u)
	bg, err := c.dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: c.bgl, Entries: []wgpu.BindGroupEntry{
		{Binding: 0, Buffer: c.uni, Offset: at, Size: uniSize}, {Binding: 1, TextureView: v}, {Binding: 2, TextureView: under}, {Binding: 3, Sampler: c.nearest},
		{Binding: 4, TextureView: mask}}})
	if err != nil {
		return err
	}
	c.trash = append(c.trash, bg)
	c.pass.SetPipeline(pipe)
	c.pass.SetBindGroup(0, bg, nil)
	c.pass.SetScissorRect(gputypes.ScissorRect{X: uint32(r.Min.X), Y: uint32(r.Min.Y), Width: uint32(r.Dx()), Height: uint32(r.Dy())})
	c.pass.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
	return nil
}

// uploadRows is the RowsPerImage of an upload of n rows. wgpu stages
// uploads end to end, 8-byte aligned, and D3D12 drops a copy into a
// texture from an offset it cannot place on a 512-byte boundary: an even
// count of rows of a 256-byte-aligned pitch, and uniforms written in pairs
// of 256-byte slots, keep every upload of the compositor a multiple of 512
// bytes, and so the next one placeable.
func uploadRows(n int) uint32 { return uint32(n + n&1) }

// reserve grows the uniform buffer to hold n slots.
func (c *Compositor) reserve(n int) error {
	if n <= c.uniN {
		return nil
	}
	n = max(64, n+n&1, 2*c.uniN)
	b, err := c.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: uint64(n) * 256, Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst})
	if err != nil {
		return err
	}
	if c.uni != nil {
		c.uni.Release()
	}
	c.uni, c.uniN = b, n
	return nil
}

// uniforms are a draw's U: color is RGBA, r in the low byte.
type uniforms struct {
	off   [2]int32
	color uint32
	rect  [4]int32
	gauss [4]uint32
	reach [8]int32
	m     [20]int32
}

// uniform is the offset in the uniform buffer of a new slot holding u.
func (c *Compositor) uniform(u *uniforms) uint64 {
	at := len(c.uniData)
	c.uniData = append(c.uniData, make([]byte, 256)...)
	s := c.uniData[at:]
	put := func(o int, v uint32) { binary.LittleEndian.PutUint32(s[o:], v) }
	put(0, uint32(u.off[0]))
	put(4, uint32(u.off[1]))
	for k := range 4 {
		put(16+4*k, math.Float32bits(float32(byte(u.color>>(8*k)))/255))
		put(32+4*k, uint32(u.rect[k]))
		put(48+4*k, u.gauss[k])
	}
	for k, v := range u.reach {
		put(64+4*k, uint32(v))
	}
	for k, v := range u.m {
		put(96+4*k, uint32(v))
	}
	return uint64(at)
}

func (c *Compositor) endPass() {
	if c.pass != nil {
		c.pass.End()
		c.pass = nil
	}
}

// Read copies the frame's pixels into dst, from its top left.
func (c *Compositor) Read(dst *image.RGBA) error {
	enc, err := c.dev.CreateCommandEncoder(nil)
	if err != nil {
		return err
	}
	px, err := readTexture(c.dev, enc, c.acc, c.staging, c.stride, c.W, c.H)
	if err != nil {
		return err
	}
	w, h := min(dst.Rect.Dx(), c.W), min(dst.Rect.Dy(), c.H)
	for y := range h {
		copy(dst.Pix[y*dst.Stride:][:4*w], px[y*int(c.stride):])
	}
	return nil
}

func (c *Compositor) releaseFrame() {
	for _, r := range []interface{ Release() }{c.accV, c.acc, c.underV, c.under, c.staging, c.pongV[0], c.pong[0], c.pongV[1], c.pong[1]} {
		if r != nil && !isNil(r) {
			r.Release()
		}
	}
	c.accV, c.acc, c.underV, c.under, c.staging = nil, nil, nil, nil, nil
	c.pong, c.pongV = [2]*wgpu.Texture{}, [2]*wgpu.TextureView{}
}

// Close releases the compositor's textures and pipelines.
func (c *Compositor) Close() {
	c.detach()
	c.releaseFrame()
	for id, lt := range c.layers {
		lt.release()
		delete(c.layers, id)
	}
	for id, m := range c.masks {
		m.v.Release()
		m.t.Release()
		delete(c.masks, id)
	}
	for _, p := range c.show {
		p.Release()
	}
	for _, r := range []interface{ Release() }{c.uni, c.over, c.fill, c.matrix, c.blurRows, c.blurCols, c.backdrop, c.nearest, c.pl, c.bgl, c.mod} {
		if r != nil && !isNil(r) {
			r.Release()
		}
	}
}

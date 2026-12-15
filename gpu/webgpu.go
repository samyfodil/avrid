package gpu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/naga/ir"
	"github.com/gogpu/naga/wgsl"
	"github.com/gogpu/wgpu"
)

// WebGPU is a page's WebGPU objects, which its scripts name by number.
// Descriptors come as the JSON of WebGPU's dictionaries, objects in them
// as their numbers.
type WebGPU struct {
	dev  *wgpu.Device
	objs map[uint32]any
	next uint32
	// drawn holds the results occlusion queries resolve to.
	drawn *wgpu.Buffer
	// epoch is when the timestamps of passes the device cannot time
	// count from.
	epoch time.Time
	// Backend names the device.
	Backend string
	// metal is set on a Metal device, whose queue writes into a texture
	// the CPU can write go in at once, ahead of the work submitted before.
	metal bool
}

type module struct {
	m   *wgpu.ShaderModule
	src string
	ir  *ir.Module
}

type gpuTexture struct {
	t            *wgpu.Texture
	w, h         int
	layers, mips uint32
	dim          gputypes.TextureDimension
	format       gputypes.TextureFormat
	canvas       *Canvas
	// clearing is set while the clear clearZero submitted may not have run.
	clearing bool
}

type gpuView struct {
	v   *wgpu.TextureView
	tex *gpuTexture
}

// pipeline is a render or a compute pipeline, with the bind group layouts
// layout 'auto' made for it.
type pipeline struct {
	render  *wgpu.RenderPipeline
	compute *wgpu.ComputePipeline
	groups  []*wgpu.BindGroupLayout
}

// NewWebGPU gives a page WebGPU, on the device WebGL draws with unless
// that runs on the CPU while Metal or Direct3D 12 has a GPU.
func NewWebGPU() (*WebGPU, error) {
	d, err := webgpuDevice()
	if err != nil {
		return nil, err
	}
	return &WebGPU{dev: d.dev, objs: map[uint32]any{}, epoch: time.Now(), Backend: d.name, metal: d.backend == gputypes.BackendMetal}, nil
}

func (g *WebGPU) add(o any) uint32 {
	g.next++
	g.objs[g.next] = o
	return g.next
}

func get[T any](g *WebGPU, id uint32) (T, error) {
	o, ok := g.objs[id].(T)
	if !ok {
		var zero T
		return zero, fmt.Errorf("webgpu: no %T %d", zero, id)
	}
	return o, nil
}

// Release destroys object id.
func (g *WebGPU) Release(id uint32) {
	switch o := g.objs[id].(type) {
	case *module:
		o.m.Release()
	case *wgpu.Buffer:
		o.Release()
	case *gpuTexture:
		if o.canvas == nil {
			o.t.Release()
		}
	case *gpuView:
		o.v.Release()
	case *wgpu.Sampler:
		o.Release()
	case *wgpu.BindGroup:
		o.Release()
	case *pipeline:
		if o.render != nil {
			o.render.Release()
		}
		if o.compute != nil {
			o.compute.Release()
		}
	case *querySet:
		if o.set != nil {
			o.set.Release()
		}
		if o.stamps != nil {
			o.stamps.Release()
		}
	case *wgpu.RenderBundle:
		o.Release()
	}
	delete(g.objs, id)
}

func (g *WebGPU) Close() {
	for id := range g.objs {
		g.Release(id)
	}
	if g.drawn != nil {
		g.drawn.Release()
		g.drawn = nil
	}
}

// enumOf is the value of enum T WebGPU's name s stands for, the zero value
// if none: gputypes names its values as WebGPU does, in CamelCase.
func enumOf[T interface {
	~uint8 | ~uint16 | ~uint32 | ~uint64
	String() string
}](s string) T {
	key := func(s string) string { return strings.ToLower(strings.ReplaceAll(s, "-", "")) }
	k := key(s)
	for i := range 0x200 {
		if v := T(i); key(v.String()) == k {
			return v
		}
	}
	return 0
}

func blendOperation(s string) gputypes.BlendOperation {
	switch s {
	case "subtract":
		return gputypes.BlendOperationSubtract
	case "reverse-subtract":
		return gputypes.BlendOperationReverseSubtract
	case "min":
		return gputypes.BlendOperationMin
	case "max":
		return gputypes.BlendOperationMax
	}
	return gputypes.BlendOperationAdd
}

// CreateShaderModule compiles WGSL code, and is the module's number with
// the error compiling it gave, if it did.
func (g *WebGPU) CreateShaderModule(code string) (uint32, error) {
	m, _, err := wgsl.Parse(code, wgsl.ParseOptions{})
	if err != nil {
		return 0, err
	}
	sm, err := g.dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{WGSL: code})
	if err != nil {
		return 0, err
	}
	return g.add(&module{m: sm, src: code, ir: m}), nil
}

func (g *WebGPU) CreateBuffer(size uint64, usage uint32) (uint32, error) {
	b, err := g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: (size + 3) &^ 3,
		Usage: gputypes.BufferUsage(usage) | wgpu.BufferUsageCopyDst})
	if err != nil {
		return 0, err
	}
	return g.add(b), nil
}

func (g *WebGPU) WriteBuffer(id uint32, offset uint64, data []byte) error {
	b, err := get[*wgpu.Buffer](g, id)
	if err != nil {
		return err
	}
	if len(data)%4 != 0 {
		data = append(data, make([]byte, 4-len(data)%4)...)
	}
	return g.dev.Queue().WriteBuffer(b, offset, data)
}

type textureDesc struct {
	Size          [3]uint32
	Format        string
	Usage         uint32
	MipLevelCount uint32
	SampleCount   uint32
	Dimension     string
}

func (g *WebGPU) CreateTexture(desc string) (uint32, error) {
	var d textureDesc
	if err := json.Unmarshal([]byte(desc), &d); err != nil {
		return 0, err
	}
	dim := gputypes.TextureDimension2D
	if d.Dimension != "" {
		dim = enumOf[gputypes.TextureDimension](d.Dimension)
	}
	f, usage := enumOf[gputypes.TextureFormat](d.Format), gputypes.TextureUsage(d.Usage)
	written := usage&gputypes.TextureUsageRenderAttachment == 0 && max(d.SampleCount, 1) == 1 && !f.IsDepthStencil() && !f.IsCompressed()
	if written {
		usage |= gputypes.TextureUsageCopyDst
	}
	t, err := g.dev.CreateTexture(&wgpu.TextureDescriptor{Size: wgpu.Extent3D{Width: d.Size[0], Height: max(d.Size[1], 1),
		DepthOrArrayLayers: max(d.Size[2], 1)}, MipLevelCount: max(d.MipLevelCount, 1), SampleCount: max(d.SampleCount, 1),
		Dimension: dim, Format: f, Usage: usage})
	if err != nil {
		return 0, err
	}
	gt := &gpuTexture{t: t, w: int(d.Size[0]), h: int(max(d.Size[1], 1)), layers: max(d.Size[2], 1), mips: max(d.MipLevelCount, 1),
		dim: dim, format: f}
	if written {
		err = g.writeZero(gt)
	} else if usage&gputypes.TextureUsageRenderAttachment != 0 {
		err = g.clearZero(gt)
	}
	if err != nil {
		t.Release()
		return 0, err
	}
	return g.add(gt), nil
}

// A new texture is zero in WebGPU, where wgpu leaves it as its memory
// was: writeZero writes zeros into each level of t, which has COPY_DST
// usage for it, and clearZero clears each layer of each level of t, a
// render attachment.
func (g *WebGPU) writeZero(t *gpuTexture) error {
	size := t.format.BlockCopySize()
	if size == 0 {
		return nil
	}
	var zero []byte
	for m := range t.mips {
		w, h := uint32(max(t.w>>m, 1)), uint32(max(t.h>>m, 1))
		layers := t.layers
		if t.dim == gputypes.TextureDimension3D {
			layers = max(t.layers>>m, 1)
		}
		row := w * size
		// At most about 4MB a write.
		rows := max(min(h, (4<<20)/row), 1)
		if n := int(row * rows); len(zero) < n {
			zero = make([]byte, n)
		}
		for z := range layers {
			for y := uint32(0); y < h; y += rows {
				n := min(rows, h-y)
				if err := g.dev.Queue().WriteTexture(&wgpu.ImageCopyTexture{Texture: t.t, MipLevel: m, Origin: wgpu.Origin3D{Y: y, Z: z}},
					zero[:row*n], &wgpu.ImageDataLayout{BytesPerRow: row, RowsPerImage: n}, &wgpu.Extent3D{Width: w, Height: n, DepthOrArrayLayers: 1}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (g *WebGPU) clearZero(t *gpuTexture) error {
	enc, err := g.dev.CreateCommandEncoder(nil)
	if err != nil {
		return err
	}
	var views []*wgpu.TextureView
	defer func() {
		for _, v := range views {
			v.Release()
		}
	}()
	for m := range t.mips {
		layers, dim := t.layers, gputypes.TextureViewDimension2D
		if t.dim == gputypes.TextureDimension3D {
			layers, dim = max(t.layers>>m, 1), gputypes.TextureViewDimension3D
		}
		for z := range layers {
			vd := &wgpu.TextureViewDescriptor{Format: t.format, Dimension: dim, Aspect: gputypes.TextureAspectAll, BaseMipLevel: m,
				MipLevelCount: 1, BaseArrayLayer: z, ArrayLayerCount: 1}
			if dim == gputypes.TextureViewDimension3D {
				vd.BaseArrayLayer = 0
			}
			v, err := g.dev.CreateTextureView(t.t, vd)
			if err != nil {
				return err
			}
			views = append(views, v)
			desc := &wgpu.RenderPassDescriptor{}
			if t.format.IsDepthStencil() {
				da := &wgpu.RenderPassDepthStencilAttachment{View: v}
				if t.format.HasDepth() {
					da.DepthLoadOp, da.DepthStoreOp = gputypes.LoadOpClear, gputypes.StoreOpStore
				}
				if t.format.HasStencil() {
					da.StencilLoadOp, da.StencilStoreOp = gputypes.LoadOpClear, gputypes.StoreOpStore
				}
				desc.DepthStencilAttachment = da
			} else {
				ca := wgpu.RenderPassColorAttachment{View: v, LoadOp: gputypes.LoadOpClear, StoreOp: gputypes.StoreOpStore}
				if dim == gputypes.TextureViewDimension3D {
					ca.DepthSlice = &z
				}
				desc.ColorAttachments = []wgpu.RenderPassColorAttachment{ca}
			}
			p, err := enc.BeginRenderPass(desc)
			if err != nil {
				return err
			}
			if err := p.End(); err != nil {
				return err
			}
		}
	}
	cmd, err := enc.Finish()
	if err != nil {
		return err
	}
	_, err = g.dev.Queue().Submit(cmd)
	t.clearing = g.metal
	return err
}

// cleared waits, before a queue write into t, for the clear clearZero
// submitted, which Metal would otherwise run after the write.
func (g *WebGPU) cleared(t *gpuTexture) error {
	if !t.clearing {
		return nil
	}
	t.clearing = false
	return g.dev.WaitIdle()
}

func (g *WebGPU) WriteTexture(id uint32, mip uint32, origin [3]uint32, data []byte, offset uint64, bytesPerRow, rowsPerImage uint32, size [3]uint32) error {
	t, err := get[*gpuTexture](g, id)
	if err != nil {
		return err
	}
	if err := g.cleared(t); err != nil {
		return err
	}
	return g.dev.Queue().WriteTexture(&wgpu.ImageCopyTexture{Texture: t.t, MipLevel: mip, Origin: wgpu.Origin3D{X: origin[0], Y: origin[1], Z: origin[2]}},
		data, &wgpu.ImageDataLayout{Offset: offset, BytesPerRow: bytesPerRow, RowsPerImage: rowsPerImage},
		&wgpu.Extent3D{Width: size[0], Height: max(size[1], 1), DepthOrArrayLayers: max(size[2], 1)})
}

type viewDesc struct {
	Format, Dimension, Aspect      string
	BaseMipLevel, BaseArrayLayer   uint32
	MipLevelCount, ArrayLayerCount *uint32
}

// CreateView makes a view of texture tex, desc the JSON of its
// GPUTextureViewDescriptor, its defaults resolved as WebGPU resolves them.
func (g *WebGPU) CreateView(tex uint32, desc string) (uint32, error) {
	t, err := get[*gpuTexture](g, tex)
	if err != nil {
		return 0, err
	}
	var d viewDesc
	if desc != "" {
		if err := json.Unmarshal([]byte(desc), &d); err != nil {
			return 0, err
		}
	}
	vd := &wgpu.TextureViewDescriptor{Format: t.format, Aspect: gputypes.TextureAspectAll, BaseMipLevel: d.BaseMipLevel,
		MipLevelCount: t.mips - min(d.BaseMipLevel, t.mips), BaseArrayLayer: d.BaseArrayLayer, ArrayLayerCount: 1}
	if d.Format != "" {
		vd.Format = enumOf[gputypes.TextureFormat](d.Format)
	}
	if d.Aspect != "" {
		vd.Aspect = enumOf[gputypes.TextureAspect](d.Aspect)
	}
	switch {
	case d.Dimension != "":
		vd.Dimension = enumOf[gputypes.TextureViewDimension](d.Dimension)
	case t.dim == gputypes.TextureDimension1D:
		vd.Dimension = gputypes.TextureViewDimension1D
	case t.dim == gputypes.TextureDimension3D:
		vd.Dimension = gputypes.TextureViewDimension3D
	case t.layers > 1 && d.ArrayLayerCount == nil:
		vd.Dimension = gputypes.TextureViewDimension2DArray
	default:
		vd.Dimension = gputypes.TextureViewDimension2D
	}
	switch vd.Dimension {
	case gputypes.TextureViewDimensionCube:
		vd.ArrayLayerCount = 6
	case gputypes.TextureViewDimension2DArray, gputypes.TextureViewDimensionCubeArray:
		vd.ArrayLayerCount = t.layers - min(d.BaseArrayLayer, t.layers)
	}
	if d.MipLevelCount != nil {
		vd.MipLevelCount = *d.MipLevelCount
	}
	if d.ArrayLayerCount != nil {
		vd.ArrayLayerCount = *d.ArrayLayerCount
	}
	v, err := g.dev.CreateTextureView(t.t, vd)
	if err != nil {
		return 0, err
	}
	id := g.add(&gpuView{v: v, tex: t})
	if t.canvas != nil {
		t.canvas.ids = append(t.canvas.ids, id)
	}
	return id, nil
}

type samplerDesc struct {
	AddressModeU, AddressModeV, AddressModeW string
	MagFilter, MinFilter, MipmapFilter       string
	LodMinClamp, LodMaxClamp                 float32
	Compare                                  string
	MaxAnisotropy                            uint16
}

func (g *WebGPU) CreateSampler(desc string) (uint32, error) {
	var d samplerDesc
	if err := json.Unmarshal([]byte(desc), &d); err != nil {
		return 0, err
	}
	addr := func(s string) gputypes.AddressMode {
		if s == "" {
			s = "clamp-to-edge"
		}
		return enumOf[gputypes.AddressMode](s)
	}
	filt := func(s string) gputypes.FilterMode {
		if s == "" {
			s = "nearest"
		}
		return enumOf[gputypes.FilterMode](s)
	}
	s, err := g.dev.CreateSampler(&wgpu.SamplerDescriptor{AddressModeU: addr(d.AddressModeU), AddressModeV: addr(d.AddressModeV),
		AddressModeW: addr(d.AddressModeW), Compare: enumOf[gputypes.CompareFunction](d.Compare), MagFilter: filt(d.MagFilter), MinFilter: filt(d.MinFilter), MipmapFilter: filt(d.MipmapFilter),
		LodMinClamp: d.LodMinClamp, LodMaxClamp: d.LodMaxClamp, Anisotropy: max(d.MaxAnisotropy, 1)})
	if err != nil {
		return 0, err
	}
	return g.add(s), nil
}

type layoutEntry struct {
	Binding    uint32
	Visibility uint32
	Buffer     *struct {
		Type             string
		HasDynamicOffset bool
		MinBindingSize   uint64
	}
	Sampler *struct{ Type string }
	Texture *struct {
		SampleType, ViewDimension string
		Multisampled              bool
	}
	StorageTexture *struct{ Access, Format, ViewDimension string }
}

func (g *WebGPU) CreateBindGroupLayout(desc string) (uint32, error) {
	var d struct{ Entries []layoutEntry }
	if err := json.Unmarshal([]byte(desc), &d); err != nil {
		return 0, err
	}
	var es []gputypes.BindGroupLayoutEntry
	for _, e := range d.Entries {
		o := gputypes.BindGroupLayoutEntry{Binding: e.Binding, Visibility: gputypes.ShaderStages(e.Visibility)}
		switch {
		case e.Buffer != nil:
			t := gputypes.BufferBindingTypeUniform
			if e.Buffer.Type != "" {
				t = enumOf[gputypes.BufferBindingType](e.Buffer.Type)
			}
			o.Buffer = &gputypes.BufferBindingLayout{Type: t, HasDynamicOffset: e.Buffer.HasDynamicOffset, MinBindingSize: e.Buffer.MinBindingSize}
		case e.Sampler != nil:
			t := gputypes.SamplerBindingTypeFiltering
			if e.Sampler.Type != "" {
				t = enumOf[gputypes.SamplerBindingType](e.Sampler.Type)
			}
			o.Sampler = &gputypes.SamplerBindingLayout{Type: t}
		case e.Texture != nil:
			st, vd := gputypes.TextureSampleTypeFloat, gputypes.TextureViewDimension2D
			if e.Texture.SampleType != "" {
				st = enumOf[gputypes.TextureSampleType](e.Texture.SampleType)
			}
			if e.Texture.ViewDimension != "" {
				vd = enumOf[gputypes.TextureViewDimension](e.Texture.ViewDimension)
			}
			o.Texture = &gputypes.TextureBindingLayout{SampleType: st, ViewDimension: vd, Multisampled: e.Texture.Multisampled}
		case e.StorageTexture != nil:
			a, vd := gputypes.StorageTextureAccessWriteOnly, gputypes.TextureViewDimension2D
			if e.StorageTexture.Access != "" {
				a = enumOf[gputypes.StorageTextureAccess](e.StorageTexture.Access)
			}
			if e.StorageTexture.ViewDimension != "" {
				vd = enumOf[gputypes.TextureViewDimension](e.StorageTexture.ViewDimension)
			}
			o.StorageTexture = &gputypes.StorageTextureBindingLayout{Access: a, Format: enumOf[gputypes.TextureFormat](e.StorageTexture.Format),
				ViewDimension: vd}
		}
		es = append(es, o)
	}
	l, err := g.dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: es})
	if err != nil {
		return 0, err
	}
	return g.add(l), nil
}

func (g *WebGPU) CreatePipelineLayout(desc string) (uint32, error) {
	var d struct{ BindGroupLayouts []uint32 }
	if err := json.Unmarshal([]byte(desc), &d); err != nil {
		return 0, err
	}
	ls := make([]*wgpu.BindGroupLayout, len(d.BindGroupLayouts))
	for i, id := range d.BindGroupLayouts {
		var err error
		if ls[i], err = get[*wgpu.BindGroupLayout](g, id); err != nil {
			return 0, err
		}
	}
	p, err := g.dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: ls})
	if err != nil {
		return 0, err
	}
	return g.add(p), nil
}

func (g *WebGPU) CreateBindGroup(desc string) (uint32, error) {
	var d struct {
		Layout  uint32
		Entries []struct {
			Binding               uint32
			Buffer, Sampler, View uint32
			Offset, Size          uint64
		}
	}
	if err := json.Unmarshal([]byte(desc), &d); err != nil {
		return 0, err
	}
	l, err := get[*wgpu.BindGroupLayout](g, d.Layout)
	if err != nil {
		return 0, err
	}
	var es []wgpu.BindGroupEntry
	for _, e := range d.Entries {
		o := wgpu.BindGroupEntry{Binding: e.Binding, Offset: e.Offset, Size: e.Size}
		switch {
		case e.Buffer != 0:
			if o.Buffer, err = get[*wgpu.Buffer](g, e.Buffer); err != nil {
				return 0, err
			}
		case e.Sampler != 0:
			if o.Sampler, err = get[*wgpu.Sampler](g, e.Sampler); err != nil {
				return 0, err
			}
		case e.View != 0:
			v, err := get[*gpuView](g, e.View)
			if err != nil {
				return 0, err
			}
			o.TextureView = v.v
		}
		es = append(es, o)
	}
	bg, err := g.dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: l, Entries: es})
	if err != nil {
		return 0, err
	}
	return g.add(bg), nil
}

type blendComponent struct{ SrcFactor, DstFactor, Operation string }

func (b blendComponent) state() gputypes.BlendComponent {
	f := func(s, def string) gputypes.BlendFactor {
		if s == "" {
			s = def
		}
		return enumOf[gputypes.BlendFactor](s)
	}
	return gputypes.BlendComponent{SrcFactor: f(b.SrcFactor, "one"), DstFactor: f(b.DstFactor, "zero"), Operation: blendOperation(b.Operation)}
}

type stage struct {
	Module     uint32
	EntryPoint string
	Constants  map[string]float64
	Buffers    []*struct {
		ArrayStride uint64
		StepMode    string
		Attributes  []struct {
			Format         string
			Offset         uint64
			ShaderLocation uint32
		}
	}
	Targets []*struct {
		Format    string
		Blend     *struct{ Color, Alpha blendComponent }
		WriteMask *uint32
	}
}

type pipelineDesc struct {
	Layout       json.RawMessage
	Vertex       stage
	Fragment     *stage
	Primitive    struct{ Topology, CullMode, FrontFace, StripIndexFormat string }
	DepthStencil *struct {
		Format              string
		DepthWriteEnabled   bool
		DepthCompare        string
		DepthBias           int32
		DepthBiasSlopeScale float32
		DepthBiasClamp      float32
	}
	Multisample struct {
		Count                  uint32
		Mask                   *uint64
		AlphaToCoverageEnabled bool
	}
}

// entry is the name of m's one entry point for stage s, as WebGPU takes
// when a stage names none.
func entry(m *module, s ir.ShaderStage) string {
	for _, e := range m.ir.EntryPoints {
		if e.Stage == s {
			return e.Name
		}
	}
	return ""
}

// autoLayout is the bind group layouts of layout 'auto' for a pipeline of
// modules ms: every resource they bind, seen by the stages its module
// has.
func (g *WebGPU) autoLayout(ms map[*module]gputypes.ShaderStages) ([]*wgpu.BindGroupLayout, error) {
	type key struct{ group, binding uint32 }
	entries := map[key]*gputypes.BindGroupLayoutEntry{}
	var groups uint32
	for m, stages := range ms {
		for _, v := range m.ir.GlobalVariables {
			if v.Binding == nil {
				continue
			}
			k := key{v.Binding.Group, v.Binding.Binding}
			if e := entries[k]; e != nil {
				e.Visibility |= stages
				continue
			}
			e := &gputypes.BindGroupLayoutEntry{Binding: k.binding, Visibility: stages}
			switch v.Space {
			case ir.SpaceUniform:
				e.Buffer = &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}
			case ir.SpaceStorage:
				t := gputypes.BufferBindingTypeReadOnlyStorage
				if v.Access&ir.StorageAccessStore != 0 {
					t = gputypes.BufferBindingTypeStorage
				}
				e.Buffer = &gputypes.BufferBindingLayout{Type: t}
			case ir.SpaceHandle:
				switch t := m.ir.Types[v.Type].Inner.(type) {
				case ir.SamplerType:
					st := gputypes.SamplerBindingTypeFiltering
					if t.Comparison {
						st = gputypes.SamplerBindingTypeComparison
					}
					e.Sampler = &gputypes.SamplerBindingLayout{Type: st}
				case ir.ImageType:
					vd := gputypes.TextureViewDimension2D
					switch {
					case t.Dim == ir.Dim1D:
						vd = gputypes.TextureViewDimension1D
					case t.Dim == ir.Dim3D:
						vd = gputypes.TextureViewDimension3D
					case t.Dim == ir.DimCube && t.Arrayed:
						vd = gputypes.TextureViewDimensionCubeArray
					case t.Dim == ir.DimCube:
						vd = gputypes.TextureViewDimensionCube
					case t.Arrayed:
						vd = gputypes.TextureViewDimension2DArray
					}
					if t.Class == ir.ImageClassStorage {
						f, ok := storageFormats[t.StorageFormat]
						if !ok {
							return nil, fmt.Errorf("webgpu: layout 'auto' of %s is not supported yet", v.Name)
						}
						a := gputypes.StorageTextureAccessWriteOnly
						switch {
						case t.StorageAccess&ir.StorageAccessLoad != 0 && t.StorageAccess&ir.StorageAccessStore != 0:
							a = gputypes.StorageTextureAccessReadWrite
						case t.StorageAccess&ir.StorageAccessLoad != 0:
							a = gputypes.StorageTextureAccessReadOnly
						}
						e.StorageTexture = &gputypes.StorageTextureBindingLayout{Access: a, Format: f, ViewDimension: vd}
						break
					}
					st := gputypes.TextureSampleTypeFloat
					switch {
					case t.Class == ir.ImageClassDepth:
						st = gputypes.TextureSampleTypeDepth
					case t.SampledKind == ir.ScalarSint:
						st = gputypes.TextureSampleTypeSint
					case t.SampledKind == ir.ScalarUint:
						st = gputypes.TextureSampleTypeUint
					}
					e.Texture = &gputypes.TextureBindingLayout{SampleType: st, ViewDimension: vd, Multisampled: t.Multisampled}
				default:
					return nil, fmt.Errorf("webgpu: layout 'auto' of %s is not supported yet", v.Name)
				}
			}
			entries[k] = e
			groups = max(groups, k.group+1)
		}
	}
	out := make([]*wgpu.BindGroupLayout, groups)
	for i := range out {
		var es []gputypes.BindGroupLayoutEntry
		for k, e := range entries {
			if k.group == uint32(i) {
				es = append(es, *e)
			}
		}
		l, err := g.dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: es})
		if err != nil {
			return nil, err
		}
		out[i] = l
	}
	return out, nil
}

func (g *WebGPU) CreateRenderPipeline(desc string) (uint32, error) {
	var d pipelineDesc
	if err := json.Unmarshal([]byte(desc), &d); err != nil {
		return 0, err
	}
	vm, err := get[*module](g, d.Vertex.Module)
	if err != nil {
		return 0, err
	}
	ms := map[*module]gputypes.ShaderStages{vm: gputypes.ShaderStageVertex}
	vs := wgpu.VertexState{Module: vm.m, EntryPoint: d.Vertex.EntryPoint, Constants: d.Vertex.Constants}
	if vs.EntryPoint == "" {
		vs.EntryPoint = entry(vm, ir.StageVertex)
	}
	for _, b := range d.Vertex.Buffers {
		if b == nil {
			vs.Buffers = append(vs.Buffers, gputypes.VertexBufferLayout{})
			continue
		}
		l := gputypes.VertexBufferLayout{ArrayStride: b.ArrayStride, StepMode: gputypes.VertexStepModeVertex}
		if b.StepMode == "instance" {
			l.StepMode = gputypes.VertexStepModeInstance
		}
		for _, a := range b.Attributes {
			l.Attributes = append(l.Attributes, gputypes.VertexAttribute{Format: enumOf[gputypes.VertexFormat](a.Format),
				Offset: a.Offset, ShaderLocation: a.ShaderLocation})
		}
		vs.Buffers = append(vs.Buffers, l)
	}
	pd := &wgpu.RenderPipelineDescriptor{Vertex: vs, Multisample: gputypes.MultisampleState{Count: max(d.Multisample.Count, 1),
		AlphaToCoverageEnabled: d.Multisample.AlphaToCoverageEnabled}}
	if d.Multisample.Mask != nil {
		pd.Multisample.Mask = *d.Multisample.Mask
	}
	if f := d.Fragment; f != nil {
		fm, err := get[*module](g, f.Module)
		if err != nil {
			return 0, err
		}
		ms[fm] |= gputypes.ShaderStageFragment
		fs := &wgpu.FragmentState{Module: fm.m, EntryPoint: f.EntryPoint, Constants: f.Constants}
		if fs.EntryPoint == "" {
			fs.EntryPoint = entry(fm, ir.StageFragment)
		}
		for _, t := range f.Targets {
			if t == nil {
				fs.Targets = append(fs.Targets, gputypes.ColorTargetState{})
				continue
			}
			c := gputypes.ColorTargetState{Format: enumOf[gputypes.TextureFormat](t.Format), WriteMask: gputypes.ColorWriteMaskAll}
			if t.WriteMask != nil {
				c.WriteMask = gputypes.ColorWriteMask(*t.WriteMask)
			}
			if t.Blend != nil {
				c.Blend = &gputypes.BlendState{Color: t.Blend.Color.state(), Alpha: t.Blend.Alpha.state()}
			}
			fs.Targets = append(fs.Targets, c)
		}
		pd.Fragment = fs
	}
	p := d.Primitive
	pd.Primitive = gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, FrontFace: gputypes.FrontFaceCCW,
		CullMode: gputypes.CullModeNone}
	if p.Topology != "" {
		pd.Primitive.Topology = enumOf[gputypes.PrimitiveTopology](p.Topology)
	}
	if p.FrontFace != "" {
		pd.Primitive.FrontFace = enumOf[gputypes.FrontFace](p.FrontFace)
	}
	if p.CullMode != "" {
		pd.Primitive.CullMode = enumOf[gputypes.CullMode](p.CullMode)
	}
	if p.StripIndexFormat != "" {
		f := enumOf[gputypes.IndexFormat](p.StripIndexFormat)
		pd.Primitive.StripIndexFormat = &f
	}
	if ds := d.DepthStencil; ds != nil {
		cmp := gputypes.CompareFunctionAlways
		if ds.DepthCompare != "" {
			cmp = enumOf[gputypes.CompareFunction](ds.DepthCompare)
		}
		face := wgpu.StencilFaceState{Compare: gputypes.CompareFunctionAlways, FailOp: gputypes.StencilOperationKeep,
			DepthFailOp: gputypes.StencilOperationKeep, PassOp: gputypes.StencilOperationKeep}
		pd.DepthStencil = &wgpu.DepthStencilState{Format: enumOf[gputypes.TextureFormat](ds.Format), DepthWriteEnabled: ds.DepthWriteEnabled,
			DepthCompare: cmp, StencilFront: face, StencilBack: face, StencilReadMask: 0xFFFFFFFF, StencilWriteMask: 0xFFFFFFFF,
			DepthBias: ds.DepthBias, DepthBiasSlopeScale: ds.DepthBiasSlopeScale, DepthBiasClamp: ds.DepthBiasClamp}
	}
	rp := &pipeline{}
	if pd.Layout, rp.groups, err = g.layout(d.Layout, ms); err != nil {
		return 0, err
	}
	if rp.render, err = g.dev.CreateRenderPipeline(pd); err != nil {
		return 0, err
	}
	return g.add(rp), nil
}

// layout is the pipeline layout desc names, or for 'auto' one made of
// the bind group layouts of modules ms, which it gives too.
func (g *WebGPU) layout(desc json.RawMessage, ms map[*module]gputypes.ShaderStages) (*wgpu.PipelineLayout, []*wgpu.BindGroupLayout, error) {
	var id uint32
	if json.Unmarshal(desc, &id) == nil && id != 0 {
		l, err := get[*wgpu.PipelineLayout](g, id)
		return l, nil, err
	}
	groups, err := g.autoLayout(ms)
	if err != nil {
		return nil, nil, err
	}
	l, err := g.dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: groups})
	return l, groups, err
}

// CreateComputePipeline makes a compute pipeline of desc, the JSON of a
// GPUComputePipelineDescriptor.
func (g *WebGPU) CreateComputePipeline(desc string) (uint32, error) {
	var d struct {
		Layout  json.RawMessage
		Compute stage
	}
	if err := json.Unmarshal([]byte(desc), &d); err != nil {
		return 0, err
	}
	m, err := get[*module](g, d.Compute.Module)
	if err != nil {
		return 0, err
	}
	cd := &wgpu.ComputePipelineDescriptor{Module: m.m, EntryPoint: d.Compute.EntryPoint, Constants: d.Compute.Constants}
	if cd.EntryPoint == "" {
		cd.EntryPoint = entry(m, ir.StageCompute)
	}
	cp := &pipeline{}
	if cd.Layout, cp.groups, err = g.layout(d.Layout, map[*module]gputypes.ShaderStages{m: gputypes.ShaderStageCompute}); err != nil {
		return 0, err
	}
	if cp.compute, err = g.dev.CreateComputePipeline(cd); err != nil {
		return 0, err
	}
	return g.add(cp), nil
}

// BindGroupLayout is the number of the layout of bind group i of pipeline
// p's, made for it by layout 'auto'.
func (g *WebGPU) BindGroupLayout(p uint32, i int) (uint32, error) {
	rp, err := get[*pipeline](g, p)
	if err != nil {
		return 0, err
	}
	if i < 0 || i >= len(rp.groups) {
		return 0, fmt.Errorf("webgpu: pipeline has no bind group %d of layout 'auto'", i)
	}
	return g.add(rp.groups[i]), nil
}

type attachment struct {
	View, ResolveTarget uint32
	ClearValue          [4]float64
	LoadOp, StoreOp     string
}

type timestampWrites struct {
	QuerySet                                       uint32
	BeginningOfPassWriteIndex, EndOfPassWriteIndex *uint32
}

// texelCopy is a GPUTexelCopyBufferInfo or a GPUTexelCopyTextureInfo.
type texelCopy struct {
	Buffer, Texture           uint32
	Offset                    uint64
	BytesPerRow, RowsPerImage uint32
	MipLevel                  uint32
	Origin                    [3]uint32
	Aspect                    string
}

type command struct {
	Op    string
	Color []*attachment
	Depth *struct {
		View                          uint32
		DepthClearValue               float32
		DepthLoadOp, DepthStoreOp     string
		StencilClearValue             uint32
		StencilLoadOp, StencilStoreOp string
		DepthReadOnly                 bool
	}
	TimestampWrites *timestampWrites
	Src, Dst        *texelCopy
	Size            [3]uint32
	Cmds            []args
	Args            []uint64
}

// args are a pass command's name and arguments.
type args []json.RawMessage

func (a args) num(i int) float64 {
	var f float64
	if i < len(a) {
		json.Unmarshal(a[i], &f)
	}
	return f
}

func (a args) u(i int) uint32 { return uint32(a.num(i)) }

func (a args) name() string {
	var s string
	if len(a) > 0 {
		json.Unmarshal(a[0], &s)
	}
	return s
}

func loadOp(s string) gputypes.LoadOp {
	if s == "clear" {
		return gputypes.LoadOpClear
	}
	return gputypes.LoadOpLoad
}

func storeOp(s string) gputypes.StoreOp {
	if s == "discard" {
		return gputypes.StoreOpDiscard
	}
	return gputypes.StoreOpStore
}

// Submit runs command buffers, each the JSON of the commands it has.
func (g *WebGPU) Submit(buffers []string) error {
	var errs []error
	for _, b := range buffers {
		var cmds []command
		if err := json.Unmarshal([]byte(b), &cmds); err != nil {
			return err
		}
		enc, err := g.dev.CreateCommandEncoder(nil)
		if err != nil {
			return err
		}
		for _, c := range cmds {
			if err := g.encode(enc, c); err != nil {
				errs = append(errs, err)
			}
		}
		cmd, err := enc.Finish()
		if err != nil {
			return err
		}
		if _, err := g.dev.Queue().Submit(cmd); err != nil {
			return err
		}
	}
	return errors.Join(errs...)
}

func (g *WebGPU) encode(enc *wgpu.CommandEncoder, c command) error {
	switch c.Op {
	case "copyBufferToBuffer":
		if len(c.Args) != 5 {
			return nil
		}
		src, err := get[*wgpu.Buffer](g, uint32(c.Args[0]))
		if err != nil {
			return err
		}
		dst, err := get[*wgpu.Buffer](g, uint32(c.Args[2]))
		if err != nil {
			return err
		}
		enc.CopyBufferToBuffer(src, c.Args[1], dst, c.Args[3], c.Args[4])
		return nil
	case "clearBuffer":
		if len(c.Args) != 3 {
			return nil
		}
		b, err := get[*wgpu.Buffer](g, uint32(c.Args[0]))
		if err != nil {
			return err
		}
		enc.ClearBuffer(b, c.Args[1], c.Args[2])
		return nil
	case "copyBufferToTexture", "copyTextureToBuffer", "copyTextureToTexture":
		return g.copy(enc, c)
	case "resolveQuerySet":
		return g.resolve(enc, c.Args)
	case "compute":
		return g.computePass(enc, c)
	case "pass":
	default:
		return fmt.Errorf("webgpu: %s is not supported yet", c.Op)
	}
	desc := &wgpu.RenderPassDescriptor{}
	for _, a := range c.Color {
		if a == nil {
			desc.ColorAttachments = append(desc.ColorAttachments, wgpu.RenderPassColorAttachment{})
			continue
		}
		v, err := get[*gpuView](g, a.View)
		if err != nil {
			return err
		}
		if cv := v.tex.canvas; cv != nil {
			cv.Dirty = true
		}
		ca := wgpu.RenderPassColorAttachment{View: v.v, LoadOp: loadOp(a.LoadOp), StoreOp: storeOp(a.StoreOp),
			ClearValue: gputypes.Color{R: a.ClearValue[0], G: a.ClearValue[1], B: a.ClearValue[2], A: a.ClearValue[3]}}
		if a.ResolveTarget != 0 {
			r, err := get[*gpuView](g, a.ResolveTarget)
			if err != nil {
				return err
			}
			if cv := r.tex.canvas; cv != nil {
				cv.Dirty = true
			}
			ca.ResolveTarget = r.v
		}
		desc.ColorAttachments = append(desc.ColorAttachments, ca)
	}
	if d := c.Depth; d != nil {
		v, err := get[*gpuView](g, d.View)
		if err != nil {
			return err
		}
		da := &wgpu.RenderPassDepthStencilAttachment{View: v.v, DepthClearValue: d.DepthClearValue, DepthReadOnly: d.DepthReadOnly,
			StencilClearValue: d.StencilClearValue}
		if d.DepthLoadOp != "" {
			da.DepthLoadOp, da.DepthStoreOp = loadOp(d.DepthLoadOp), storeOp(d.DepthStoreOp)
		}
		if d.StencilLoadOp != "" {
			da.StencilLoadOp, da.StencilStoreOp = loadOp(d.StencilLoadOp), storeOp(d.StencilStoreOp)
		}
		desc.DepthStencilAttachment = da
	}
	set, stamped, err := g.passTimes(c.TimestampWrites)
	if err != nil {
		return err
	}
	if tw := c.TimestampWrites; set != nil {
		desc.TimestampWrites = &wgpu.RenderPassTimestampWrites{QuerySet: set, BeginningOfPassWriteIndex: tw.BeginningOfPassWriteIndex,
			EndOfPassWriteIndex: tw.EndOfPassWriteIndex}
	}
	p, err := enc.BeginRenderPass(desc)
	if err != nil {
		return err
	}
	for _, cmd := range c.Cmds {
		if err := g.drawCommand(p, cmd); err != nil {
			p.End()
			return err
		}
	}
	if err := p.End(); err != nil {
		return err
	}
	return g.passEnds(stamped, c.TimestampWrites)
}

// drawEncoder is what render passes and render bundles both record.
type drawEncoder interface {
	SetPipeline(*wgpu.RenderPipeline)
	SetBindGroup(uint32, *wgpu.BindGroup, []uint32)
	SetVertexBuffer(uint32, *wgpu.Buffer, uint64)
	SetIndexBuffer(*wgpu.Buffer, gputypes.IndexFormat, uint64)
	Draw(gputypes.DrawArgs)
	DrawIndexed(gputypes.DrawIndexedArgs)
}

func (g *WebGPU) drawCommand(e drawEncoder, cmd args) error {
	switch name := cmd.name(); name {
	case "setPipeline":
		rp, err := get[*pipeline](g, cmd.u(1))
		if err != nil {
			return err
		}
		if rp.render == nil {
			return fmt.Errorf("webgpu: %d is a compute pipeline", cmd.u(1))
		}
		e.SetPipeline(rp.render)
	case "setBindGroup":
		bg, offs, err := g.bindGroup(cmd)
		if err != nil {
			return err
		}
		e.SetBindGroup(cmd.u(1), bg, offs)
	case "setVertexBuffer":
		b, err := get[*wgpu.Buffer](g, cmd.u(2))
		if err != nil {
			return err
		}
		e.SetVertexBuffer(cmd.u(1), b, uint64(cmd.num(3)))
	case "setIndexBuffer":
		b, err := get[*wgpu.Buffer](g, cmd.u(1))
		if err != nil {
			return err
		}
		var f string
		json.Unmarshal(cmd[2], &f)
		e.SetIndexBuffer(b, enumOf[gputypes.IndexFormat](f), uint64(cmd.num(3)))
	case "draw":
		e.Draw(gputypes.DrawArgs{VertexCount: cmd.u(1), InstanceCount: cmd.u(2), FirstVertex: cmd.u(3), FirstInstance: cmd.u(4)})
	case "drawIndexed":
		e.DrawIndexed(gputypes.DrawIndexedArgs{IndexCount: cmd.u(1), InstanceCount: cmd.u(2), FirstIndex: cmd.u(3),
			BaseVertex: int32(cmd.num(4)), FirstInstance: cmd.u(5)})
	default:
		p, ok := e.(*wgpu.RenderPassEncoder)
		if !ok {
			return fmt.Errorf("webgpu: %s is not supported yet in a render bundle", name)
		}
		return g.passCommand(p, cmd)
	}
	return nil
}

func (g *WebGPU) passCommand(p *wgpu.RenderPassEncoder, cmd args) error {
	switch name := cmd.name(); name {
	case "setViewport":
		p.SetViewport(gputypes.Viewport{X: float32(cmd.num(1)), Y: float32(cmd.num(2)), Width: float32(cmd.num(3)),
			Height: float32(cmd.num(4)), MinDepth: float32(cmd.num(5)), MaxDepth: float32(cmd.num(6))})
	case "setScissorRect":
		p.SetScissorRect(gputypes.ScissorRect{X: cmd.u(1), Y: cmd.u(2), Width: cmd.u(3), Height: cmd.u(4)})
	case "setBlendConstant":
		p.SetBlendConstant(&gputypes.Color{R: cmd.num(1), G: cmd.num(2), B: cmd.num(3), A: cmd.num(4)})
	case "setStencilReference":
		p.SetStencilReference(cmd.u(1))
	case "drawIndirect", "drawIndexedIndirect":
		b, err := get[*wgpu.Buffer](g, cmd.u(1))
		if err != nil {
			return err
		}
		if name == "drawIndirect" {
			p.DrawIndirect(b, uint64(cmd.num(2)))
		} else {
			p.DrawIndexedIndirect(b, uint64(cmd.num(2)))
		}
	case "executeBundles":
		var ids []uint32
		if len(cmd) > 1 {
			json.Unmarshal(cmd[1], &ids)
		}
		bs := make([]*wgpu.RenderBundle, len(ids))
		for i, id := range ids {
			var err error
			if bs[i], err = get[*wgpu.RenderBundle](g, id); err != nil {
				return err
			}
		}
		p.ExecuteBundles(bs...)
	case "beginOcclusionQuery", "endOcclusionQuery":
		// Every occlusion query resolves as having drawn: see resolve.
	default:
		return fmt.Errorf("webgpu: %s is not supported yet", name)
	}
	return nil
}

func (g *WebGPU) bindGroup(cmd args) (*wgpu.BindGroup, []uint32, error) {
	bg, err := get[*wgpu.BindGroup](g, cmd.u(2))
	if err != nil {
		return nil, nil, err
	}
	var offs []uint32
	if len(cmd) > 3 {
		json.Unmarshal(cmd[3], &offs)
	}
	return bg, offs, nil
}

// Canvas is a canvas's 'webgpu' context: the texture it shows.
type Canvas struct {
	g       *WebGPU
	format  gputypes.TextureFormat
	usage   gputypes.TextureUsage
	tex     *gpuTexture
	staging *wgpu.Buffer
	stride  uint32
	stale   bool
	ids     []uint32 // the numbers of the texture shown next and its views
	// Opaque is alphaMode 'opaque': the canvas shows alpha as 1.
	Opaque bool
	// Dirty is set when the texture has been drawn on since it was shown.
	Dirty bool
}

// Configure gives a canvas a context showing textures of format, made for
// usage.
func (g *WebGPU) Configure(format string, usage uint32, opaque bool) *Canvas {
	return &Canvas{g: g, format: enumOf[gputypes.TextureFormat](format),
		usage: gputypes.TextureUsage(usage) | gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageCopySrc, Opaque: opaque}
}

// forget releases the numbers scripts had for the texture shown last
// and its views.
func (c *Canvas) forget() {
	for _, id := range c.ids {
		c.g.Release(id)
	}
	c.ids = c.ids[:0]
}

func (c *Canvas) release() {
	c.forget()
	if c.tex != nil {
		c.tex.t.Release()
		c.staging.Release()
		c.tex = nil
	}
}

func (c *Canvas) Unconfigure() { c.release() }

// Current is the number of the w×h texture the canvas shows next, cleared
// to transparent black once it has been shown.
func (c *Canvas) Current(w, h int) (uint32, error) {
	w, h = max(w, 1), max(h, 1)
	g := c.g
	if c.tex == nil || c.tex.w != w || c.tex.h != h {
		c.release()
		t, err := g.dev.CreateTexture(&wgpu.TextureDescriptor{Size: wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
			MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension2D, Format: c.format, Usage: c.usage})
		if err != nil {
			return 0, err
		}
		c.stride = uint32(w*4+255) &^ 255
		if c.staging, err = g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: uint64(c.stride) * uint64(h),
			Usage: wgpu.BufferUsageCopyDst | wgpu.BufferUsageMapRead}); err != nil {
			t.Release()
			return 0, err
		}
		c.tex, c.stale = &gpuTexture{t: t, w: w, h: h, layers: 1, mips: 1, dim: gputypes.TextureDimension2D, format: c.format, canvas: c}, false
	}
	if c.stale {
		c.stale = false
		c.forget()
		v, err := g.dev.CreateTextureView(c.tex.t, nil)
		if err != nil {
			return 0, err
		}
		defer v.Release()
		enc, err := g.dev.CreateCommandEncoder(nil)
		if err != nil {
			return 0, err
		}
		p, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{ColorAttachments: []wgpu.RenderPassColorAttachment{{View: v,
			LoadOp: gputypes.LoadOpClear, StoreOp: gputypes.StoreOpStore}}})
		if err != nil {
			return 0, err
		}
		p.End()
		cmd, err := enc.Finish()
		if err != nil {
			return 0, err
		}
		g.dev.Queue().Submit(cmd)
	}
	id := g.add(c.tex)
	c.ids = append(c.ids, id)
	return id, nil
}

// Present copies the texture into dst, premultiplied RGBA rows of stride
// bytes, w×h as it is, the next one cleared.
func (c *Canvas) Present(dst []byte, stride int) error {
	c.Dirty = false
	if err := c.Snapshot(dst, stride); err != nil {
		return err
	}
	c.stale = c.tex != nil
	return nil
}

// Snapshot copies the texture into dst as Present does, leaving it as it
// is, as a canvas drawn from shows it.
func (c *Canvas) Snapshot(dst []byte, stride int) error {
	if c.tex == nil {
		return nil
	}
	enc, err := c.g.dev.CreateCommandEncoder(nil)
	if err != nil {
		return err
	}
	px, err := readTexture(c.g.dev, enc, c.tex.t, c.staging, c.stride, c.tex.w, c.tex.h)
	if err != nil {
		return err
	}
	bgra := c.format == gputypes.TextureFormatBGRA8Unorm || c.format == gputypes.TextureFormatBGRA8UnormSrgb
	for y := range c.tex.h {
		row := dst[y*stride : y*stride+c.tex.w*4]
		copy(row, px[y*int(c.stride):])
		for x := 0; x < len(row); x += 4 {
			if bgra {
				row[x], row[x+2] = row[x+2], row[x]
			}
			if c.Opaque {
				row[x+3] = 255
			} else {
				a := row[x+3]
				row[x], row[x+1], row[x+2] = min(row[x], a), min(row[x+1], a), min(row[x+2], a)
			}
		}
	}
	return nil
}

// Size is the size of the texture the canvas shows.
func (c *Canvas) Size() (int, int) {
	if c.tex == nil {
		return 0, 0
	}
	return c.tex.w, c.tex.h
}

// ReadBuffer is size bytes at offset of buffer id, which has MAP_READ
// usage, as mapAsync(GPUMapMode.READ) maps them.
func (g *WebGPU) ReadBuffer(id uint32, offset, size uint64) ([]byte, error) {
	b, err := get[*wgpu.Buffer](g, id)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := b.Map(ctx, wgpu.MapModeRead, offset, size); err != nil {
		return nil, err
	}
	defer b.Unmap()
	r, err := b.MappedRange(offset, size)
	if err != nil {
		return nil, err
	}
	return append([]byte(nil), r.Bytes()...), nil
}

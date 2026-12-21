// Package gpu draws for WebGL on a WebGPU device of gogpu/wgpu, its
// software rasterizer by default: GLSL ES 1.00 shaders translated to 3.00,
// compiled by naga to SPIR-V and run by the device.
package gpu

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/naga/frontend"
	"github.com/gogpu/naga/glsl"
	"github.com/gogpu/naga/ir"
	"github.com/gogpu/naga/spirv"
	"github.com/gogpu/naga/valid"
	"github.com/gogpu/wgpu"
)

// WebGL 1 enums this package reads.
const (
	DepthBufferBit   = 0x0100
	StencilBufferBit = 0x0400
	ColorBufferBit   = 0x4000

	Points        = 0x0000
	Lines         = 0x0001
	LineLoop      = 0x0002
	LineStrip     = 0x0003
	Triangles     = 0x0004
	TriangleStrip = 0x0005
	TriangleFan   = 0x0006

	ArrayBuffer        = 0x8892
	ElementArrayBuffer = 0x8893

	Byte          = 0x1400
	UnsignedByte  = 0x1401
	Short         = 0x1402
	UnsignedShort = 0x1403
	Int           = 0x1404
	UnsignedInt   = 0x1405
	Float         = 0x1406

	Blend        = 0x0BE2
	CullFace     = 0x0B44
	DepthTest    = 0x0B71
	ScissorTest  = 0x0C11
	StencilTest  = 0x0B90
	Dither       = 0x0BD0
	PolygonOff   = 0x8037
	SampleAlpha  = 0x809E
	SampleCover  = 0x80A0
	Front        = 0x0404
	Back         = 0x0405
	FrontAndBack = 0x0408
	CW           = 0x0900
	CCW          = 0x0901

	Never    = 0x0200
	Less     = 0x0201
	Equal    = 0x0202
	LEqual   = 0x0203
	Greater  = 0x0204
	NotEqual = 0x0205
	GEqual   = 0x0206
	Always   = 0x0207

	Zero                  = 0
	One                   = 1
	SrcColor              = 0x0300
	OneMinusSrcColor      = 0x0301
	SrcAlpha              = 0x0302
	OneMinusSrcAlpha      = 0x0303
	DstAlpha              = 0x0304
	OneMinusDstAlpha      = 0x0305
	DstColor              = 0x0306
	OneMinusDstColor      = 0x0307
	SrcAlphaSaturate      = 0x0308
	ConstantColor         = 0x8001
	OneMinusConstantColor = 0x8002
	ConstantAlpha         = 0x8003
	OneMinusConstantAlpha = 0x8004
	FuncAdd               = 0x8006
	Min                   = 0x8007 // EXT_blend_minmax's
	Max                   = 0x8008
	FuncSubtract          = 0x800A
	FuncReverseSubtract   = 0x800B

	Texture2D      = 0x0DE1
	TextureCubeMap = 0x8513
	Texture0       = 0x84C0
	MagFilter      = 0x2800
	MinFilter      = 0x2801
	WrapS          = 0x2802
	WrapT          = 0x2803
	Nearest        = 0x2600
	Linear         = 0x2601
	NearestMipNear = 0x2700
	LinearMipNear  = 0x2701
	NearestMipLin  = 0x2702
	LinearMipLin   = 0x2703
	Repeat         = 0x2901
	ClampToEdge    = 0x812F
	MirroredRepeat = 0x8370

	// The faces of a cube map, from TextureCubeMapPositiveX to
	// TextureCubeMapPositiveX+5: +X, -X, +Y, -Y, +Z, -Z.
	TextureCubeMapPositiveX = 0x8515

	Alpha          = 0x1906
	RGB            = 0x1907
	RGBA           = 0x1908
	Luminance      = 0x1909
	LuminanceAlpha = 0x190A

	VertexShader   = 0x8B31
	FragmentShader = 0x8B30

	NoError          = 0
	InvalidEnum      = 0x0500
	InvalidValue     = 0x0501
	InvalidOperation = 0x0502
	OutOfMemory      = 0x0505
)

// A gpuDevice is a WebGPU device made on first use.
type gpuDevice struct {
	once sync.Once
	dev  *wgpu.Device
	// inst is the instance dev was made on, which makes the surfaces of
	// windows dev draws to.
	inst *wgpu.Instance
	name string
	// cpu is set for a device that runs on the CPU, as the software
	// rasterizer and lavapipe do.
	cpu     bool
	backend gputypes.Backend
	err     error
}

var webGLDevice, webGPUDevice, composeDevice gpuDevice

// Backend names the device the contexts draw with, once made.
var Backend string

// device is the WebGPU device every context draws with, made on first
// use: a GPU's through Vulkan, Metal, Direct3D 12 or GL if there is one,
// else gogpu's software rasterizer, or the one AVRID_GPU names.
func device() (*wgpu.Device, error) {
	d := &webGLDevice
	d.once.Do(func() {
		d.open(false, gputypes.BackendsVulkan, gputypes.BackendsMetal, gputypes.BackendsDX12, gputypes.BackendsGL, gputypes.BackendsSoftware)
		Backend = d.name
	})
	return d.dev, d.err
}

// SoftwareRasterizer is whether WebGL draws with gogpu's software
// rasterizer.
func SoftwareRasterizer() bool {
	device()
	return webGLDevice.backend == gputypes.BackendSoftware
}

// webgpuDevice is the device a page's WebGPU draws with: WebGL's, unless
// that runs on the CPU while a GPU is there through Metal or Direct3D 12.
func webgpuDevice() (*gpuDevice, error) {
	_, err := device()
	d := &webGPUDevice
	d.once.Do(func() {
		if err != nil || !webGLDevice.cpu || os.Getenv("AVRID_GPU") != "" || !mayHaveGPU() {
			return
		}
		d.open(true, gputypes.BackendsMetal, gputypes.BackendsDX12)
	})
	if d.dev != nil {
		return d, nil
	}
	return &webGLDevice, err
}

// composeMu guards composeDevice, which is made again once lost.
var composeMu sync.Mutex

// ErrCPUDevice is NewHardwareCompositor's error where the device it would
// draw with runs on the CPU.
var ErrCPUDevice = errors.New("gpu: the only device runs on the CPU")

// compositorDevice is the device compositors draw with: a GPU's through
// Vulkan, Metal, Direct3D 12 or GL, else the software rasterizer, or the
// one AVRID_GPU names. If hardware, one that runs on the CPU is not made,
// its error ErrCPUDevice, nor are the drivers loaded where the system has
// no GPU.
func compositorDevice(hardware bool) gpuDevice {
	composeMu.Lock()
	defer composeMu.Unlock()
	d := &composeDevice
	if d.dev != nil {
		if _, lost := d.dev.LostInfo(); lost {
			d.dev = nil
		}
	}
	if d.dev == nil && hardware && (d.err == ErrCPUDevice || os.Getenv("AVRID_GPU") == "" && !mayHaveGPU()) {
		d.cpu, d.err = true, ErrCPUDevice
		return gpuDevice{cpu: true, err: ErrCPUDevice}
	}
	if d.dev == nil {
		d.open(hardware, gputypes.BackendsVulkan, gputypes.BackendsMetal, gputypes.BackendsDX12, gputypes.BackendsGL, gputypes.BackendsSoftware)
	}
	if hardware && d.dev != nil && d.cpu {
		return gpuDevice{cpu: true, err: ErrCPUDevice}
	}
	return gpuDevice{dev: d.dev, inst: d.inst, name: d.name, cpu: d.cpu, err: d.err}
}

// open makes d on the first of tries that has a device, or on the
// backend AVRID_GPU names (vulkan, metal, dx12, gl or software). If
// hardware, it makes none where the first that has one has it run on
// the CPU.
func (d *gpuDevice) open(hardware bool, tries ...gputypes.Backends) {
	names := map[string]gputypes.Backends{"vulkan": gputypes.BackendsVulkan, "metal": gputypes.BackendsMetal,
		"dx12": gputypes.BackendsDX12, "gl": gputypes.BackendsGL, "software": gputypes.BackendsSoftware}
	if b, ok := names[os.Getenv("AVRID_GPU")]; ok {
		tries = []gputypes.Backends{b}
	}
	for _, b := range tries {
		if d.err = d.openOn(b, hardware); d.err == nil || d.err == ErrCPUDevice {
			return
		}
	}
}

func (d *gpuDevice) openOn(b gputypes.Backends, hardware bool) error {
	inst, err := wgpu.CreateInstance(&wgpu.InstanceDescriptor{Backends: b})
	if err != nil {
		return err
	}
	ad := best(inst.EnumerateAdapters(), b == gputypes.BackendsSoftware)
	if ad == nil {
		if ad, err = inst.RequestAdapter(&wgpu.RequestAdapterOptions{PowerPreference: gputypes.PowerPreferenceHighPerformance}); err != nil {
			return err
		}
	}
	info := ad.Info()
	d.cpu = info.DeviceType == gputypes.DeviceTypeCPU
	if hardware && d.cpu {
		ad.Release()
		inst.Release()
		return ErrCPUDevice
	}
	// Timestamp queries are WebGPU's, where the adapter has them.
	desc := &wgpu.DeviceDescriptor{RequiredFeatures: ad.Features() & gputypes.Features(gputypes.FeatureTimestampQuery)}
	if d.dev, err = ad.RequestDevice(desc); err != nil {
		return err
	}
	d.name = info.Name + " (" + info.Backend.String() + ")"
	d.backend = info.Backend
	d.inst = inst
	return nil
}

// best is the adapter to draw with of ads, the rest released: an NVIDIA
// GPU, else another discrete one, else an integrated one; a CPU adapter
// only if cpu, which the software backend's is.
func best(ads []*wgpu.Adapter, cpu bool) *wgpu.Adapter {
	rank := func(a *wgpu.Adapter) int {
		info := a.Info()
		switch {
		case info.DeviceType == gputypes.DeviceTypeCPU:
			if cpu {
				return 1
			}
			return 0
		case info.VendorID == 0x10de:
			return 5
		case info.DeviceType == gputypes.DeviceTypeDiscreteGPU:
			return 4
		case info.DeviceType == gputypes.DeviceTypeIntegratedGPU:
			return 3
		}
		return 2
	}
	var pick *wgpu.Adapter
	for _, a := range ads {
		if rank(a) > 0 && (pick == nil || rank(a) > rank(pick)) {
			pick = a
		}
	}
	for _, a := range ads {
		if a != pick {
			a.Release()
		}
	}
	return pick
}

// Attributes are a context's WebGLContextAttributes.
type Attributes struct {
	Alpha, Depth, Stencil, Antialias, PremultipliedAlpha, PreserveDrawingBuffer bool
	// WebGL2 makes a WebGL 2 context, which takes GLSL ES 3.00 shaders.
	WebGL2 bool
}

type buffer struct {
	data []byte
	gpu  *wgpu.Buffer
	size uint64
	sync bool // data has changed since gpu was written
}

type shader struct {
	kind   uint32
	src    string
	ok     bool
	log    string
	delete bool // deleted while attached, it goes once no program has it
}

type attrib struct {
	enabled        bool
	buf            uint32
	size           int
	typ            uint32
	normalized     bool
	stride, offset int
	value          [4]float32
	divisor        int
	// integer is set by vertexAttribIPointer, whose values integer inputs
	// read as they are.
	integer bool
	// ivalue is the current value vertexAttribI4i or I4ui gave, read
	// while valueKind says so.
	ivalue            [4]uint32
	valueKind         fmtKind
	constBuf          *wgpu.Buffer
	constBufFor       [4]float32
	constBufAvailable bool
}

// A uniform is a uniform of a linked program: where each stage keeps it.
// parseStage parses the translated shader of stage st of p, its samplers
// at bindings, in bind group 1 for those group1 names, else group 0.
func parseStage(p *program, st int, bindings map[string]ir.ResourceBinding, group1 map[string]bool) (*ir.Module, glsl.ParseInfo, error) {
	src := [2]string{p.vs, p.fs}[st]
	rb := map[string]ir.ResourceBinding{frontend.DefaultBlockName: {Group: 0, Binding: uint32(st)}}
	sb := frontend.SamplerBindings{}
	for k, v := range bindings {
		if group1[k] {
			v.Group = 1
		}
		rb[k] = v
		sb[v] = ir.ResourceBinding{Group: v.Group, Binding: v.Binding + 1}
	}
	for _, b := range p.blocks {
		if b.active() && b.decl[st] {
			rb[b.key(st)] = ir.ResourceBinding{Group: 0, Binding: b.binding}
		}
	}
	m, info, err := glsl.Parse(src, glsl.ParseOptions{Stage: [2]ir.ShaderStage{ir.StageVertex, ir.StageFragment}[st], ResourceBindings: rb, SamplerBindings: sb})
	if err == nil {
		coerceLayouts(m)
	}
	if err != nil {
		var pe *glsl.ParseError
		if errors.As(err, &pe) {
			return nil, info, fmt.Errorf("%s\n%s", pe.Format(src, [2]string{"vertex", "fragment"}[st]), src)
		}
	}
	return m, info, err
}

func (g *GL) module(m *ir.Module) (*wgpu.ShaderModule, error) {
	// Metal and DX12 validate the module they get, Vulkan does not: what
	// one backend draws, every one must.
	if _, err := valid.Validate(m, valid.Options{}); err != nil {
		return nil, err
	}
	bin, _, err := spirv.Compile(m, spirv.Options{})
	if err != nil {
		return nil, err
	}
	return g.dev.CreateShaderModule(&wgpu.ShaderModuleDescriptor{SPIRV: toWords(bin)})
}

// modules are the shader modules of p with its samplers at bindings,
// those of group1 in bind group 1.
func (g *GL) modules(p *program, bindings map[string]ir.ResourceBinding, group1 map[string]bool) ([2]*wgpu.ShaderModule, error) {
	var mods [2]*wgpu.ShaderModule
	for st := range 2 {
		m, _, err := parseStage(p, st, bindings, group1)
		if err == nil {
			mods[st], err = g.module(m)
		}
		if err != nil {
			if mods[0] != nil {
				mods[0].Release()
			}
			return mods, err
		}
	}
	return mods, nil
}

// sampledBindings are the bindings of the images the functions of m
// sample, load or query, rather than only declare.
func sampledBindings(m *ir.Module) map[uint32]bool {
	used := map[uint32]bool{}
	mark := func(f *ir.Function) {
		image := func(h ir.ExpressionHandle) {
			if v, ok := f.Expressions[h].Kind.(ir.ExprGlobalVariable); ok {
				if b := m.GlobalVariables[v.Variable].Binding; b != nil {
					used[b.Binding] = true
				}
			}
		}
		for _, e := range f.Expressions {
			switch k := e.Kind.(type) {
			case ir.ExprImageSample:
				image(k.Image)
			case ir.ExprImageLoad:
				image(k.Image)
			case ir.ExprImageQuery:
				image(k.Image)
			}
		}
	}
	for i := range m.Functions {
		mark(&m.Functions[i])
	}
	for i := range m.EntryPoints {
		mark(&m.EntryPoints[i].Function)
	}
	return used
}

// bindings are the texture and sampler bindings of a sampler uniform.
func (u *uniform) bindings() (img, smp ir.ResourceBinding) {
	for st := range 2 {
		if u.has[st] {
			img, smp = u.image[st], u.sampler[st]
		}
	}
	return img, smp
}

type uniform struct {
	decl
	count     int // array length, 1 if not an array
	at        [2]int
	size      [2]int
	isSampler bool
	unit      int
	image     [2]ir.ResourceBinding
	sampler   [2]ir.ResourceBinding
	has       [2]bool
	used      bool // a sampler a shader reads, not only declares

	// of is the array of samplers a sampler is element elem of, ofLen
	// long, as the shaders declare its elements as samplers of their own.
	of          string
	elem, ofLen int
	// rel is where a member of a struct uniform is in it, which WebGL
	// names in full, as "lights[0].color".
	rel int
}

type stageBlock struct {
	size    uint32
	binding uint32
	data    []byte
	buf     *wgpu.Buffer
	dirty   bool
}

type linked struct {
	*program
	mod      [2]*wgpu.ShaderModule
	block    [2]*stageBlock
	uniforms []*uniform
	byName   map[string]int
	layout   *wgpu.BindGroupLayout
	pl       *wgpu.PipelineLayout
	entries  []gputypes.BindGroupLayoutEntry
	bindings map[string]ir.ResourceBinding
	variants map[uint64]*variant
	pipes    map[string]*wgpu.RenderPipeline
	samplers []*uniform
	fragHAt  int
	viewAt   int
	// tf are the outputs transform feedback captures, each to a buffer of
	// its own if tfSeparate, with the shaders that capture them.
	tf         []tfVarying
	tfSeparate bool
	capMods    map[string]*capMod
	// a2cMods are the fragment shaders of each variant with alpha to
	// coverage.
	a2cMods map[uint64]*wgpu.ShaderModule
}

type progObj struct {
	vs, fs     uint32
	bound      map[string]int
	ok         bool
	log        string
	l          *linked
	tfNames    []string
	tfSeparate bool
}

// GL is a WebGL 1 or 2 context: its drawing buffer and state, and the
// objects scripts made, by the numbers they know them by.
type GL struct {
	dev   *wgpu.Device
	attrs Attributes
	W, H  int

	color     *wgpu.Texture
	colorView *wgpu.TextureView
	// msaa is the antialiased drawing buffer's multisampled color image,
	// which every pass resolves into color.
	msaa       *wgpu.Texture
	msaaView   *wgpu.TextureView
	samples    uint32
	unresolved bool
	resolver   *resolver
	// capturing is the draw transform feedback captures, if one is
	// going, and capFS the fragment shader that writes what it captures.
	capturing *capture
	capFS     *wgpu.ShaderModule
	// msDepthOK is whether the device can make depth buffers of 4 samples,
	// once msDepthKnown.
	msDepthOK, msDepthKnown bool
	depth                   *wgpu.Texture
	depthView               *wgpu.TextureView
	staging                 *wgpu.Buffer
	stride                  uint32
	// Dirty is set when the drawing buffer has changed since Present, and
	// Stale when it has changed since Present or Snapshot last copied it.
	Dirty, Stale bool
	fresh        bool

	// Unclamped is set when the last Snapshot had a color above its alpha
	// in a premultiplied drawing buffer (see layout.Image).
	Unclamped bool

	last     uint32
	buffers  map[uint32]*buffer
	shaders  map[uint32]*shader
	programs map[uint32]*progObj
	textures map[uint32]*texture

	framebuffers  map[uint32]*framebuffer
	renderbuffers map[uint32]*renderbuffer
	fb, rb        uint32 // the framebuffer (for drawing) and renderbuffer bound
	readFB        uint32 // the framebuffer bound for reading
	defaultDraw   uint32 // the drawing buffer's draw buffer, BACK or NONE
	defaultRead   uint32 // its read buffer
	// colorBufferFloat is set once EXT_color_buffer_float is enabled.
	colorBufferFloat bool
	// drawBuffersExt is set once WEBGL_draw_buffers is enabled.
	drawBuffersExt bool
	samplerObjs    map[uint32]*samplerObj
	bufBinds       map[uint32]uint32 // WebGL 2's other buffer targets
	uniformBufs    [MaxUniformBufferBindings]bufferRange
	vertexArrays   map[uint32]*vertexArray
	vao            uint32 // the vertex array object bound, 0 for the default one

	arrayBuf, elemBuf uint32
	prog              uint32
	attribs           [16]attrib
	caps              map[uint32]bool
	clearColor        [4]float32
	clearDepth        float32
	depthFunc         uint32
	depthMask         bool
	stencil           [2]stencilFace // of front and back faces
	clearStencil      int32
	depthFmt          gputypes.TextureFormat // of the drawing buffer's depth and stencil
	clearingStencil   bool                   // whether a pass clears the stencil to 0
	colorMask         [4]bool
	blendSrc          [2]uint32
	blendDst          [2]uint32
	blendEq           [2]uint32
	blendColor        [4]float32
	cullFace          uint32
	frontFace         uint32
	viewport          [4]int
	scissor           [4]int
	unit              int
	units             [64][4]uint32 // TEXTURE_2D, TEXTURE_CUBE_MAP, TEXTURE_3D and TEXTURE_2D_ARRAY bound at each of MAX_COMBINED_TEXTURE_IMAGE_UNITS
	samplerUnits      [32]uint32    // the sampler objects bound
	flipY, premul     bool
	unpack            unpack
	err               uint32
	blanks            map[blankKey]*texture
	samplers          map[samplerKey]*wgpu.Sampler
	linear            map[gputypes.TextureFormat]bool
	clr               *clearer
	expander          *expander
	idxScratch        *wgpu.Buffer
	idxScratchSize    uint64
	// vtxScratch hold the attributes a draw converts (repack).
	vtxScratch []scratchBuffer
	repacked   []byte
	// cpu is set where the device runs on the CPU.
	cpu bool
}

type scratchBuffer struct {
	buf  *wgpu.Buffer
	size int
}

// New makes a context with a w×h drawing buffer. The device and the
// buffer are made when the context first draws, clears, uploads a texture
// or links a program, so a page that only asks for a context, as feature
// tests do, starts no GPU driver.
func New(w, h int, attrs Attributes) (*GL, error) {
	g := &GL{attrs: attrs, buffers: map[uint32]*buffer{}, shaders: map[uint32]*shader{},
		programs: map[uint32]*progObj{}, textures: map[uint32]*texture{}, caps: map[uint32]bool{Dither: true},
		framebuffers: map[uint32]*framebuffer{}, renderbuffers: map[uint32]*renderbuffer{},
		vertexArrays: map[uint32]*vertexArray{0: {}}, linear: map[gputypes.TextureFormat]bool{},
		clearDepth: 1, depthFunc: Less, depthMask: true, colorMask: [4]bool{true, true, true, true},
		blendSrc: [2]uint32{One, One}, blendDst: [2]uint32{Zero, Zero}, blendEq: [2]uint32{FuncAdd, FuncAdd},
		cullFace: Back, frontFace: CCW, unpack: unpack{align: 4}, stencil: [2]stencilFace{defaultStencil, defaultStencil},
		defaultDraw: Back, defaultRead: Back, samplerObjs: map[uint32]*samplerObj{}}
	if err := g.Resize(w, h); err != nil {
		return nil, err
	}
	return g, nil
}

// Resize gives the context a new, cleared w×h drawing buffer.
func (g *GL) Resize(w, h int) error {
	w, h = max(w, 1), max(h, 1)
	if g.W == w && g.H == h && (g.dev == nil || g.color != nil) {
		return nil
	}
	g.W, g.H = w, h
	g.stride = uint32(w*4+255) &^ 255
	g.viewport = [4]int{0, 0, w, h}
	g.scissor = [4]int{0, 0, w, h}
	g.fresh = true
	if g.dev == nil {
		return nil
	}
	return g.alloc()
}

// open makes the device and the drawing buffer if they are not made yet,
// and is whether the context has them.
func (g *GL) open() bool {
	if g.dev == nil {
		d, err := device()
		if err != nil {
			g.fail(OutOfMemory)
			return false
		}
		g.dev, g.cpu = d, webGLDevice.cpu
	}
	if g.color == nil {
		if err := g.alloc(); err != nil {
			g.fail(OutOfMemory)
			return false
		}
	}
	return true
}

func (g *GL) alloc() error {
	g.release()
	w, h := g.W, g.H
	var err error
	g.color, err = g.dev.CreateTexture(&wgpu.TextureDescriptor{Size: wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
		MipLevelCount: 1, SampleCount: 1, Dimension: gputypes.TextureDimension2D, Format: gputypes.TextureFormatRGBA8Unorm,
		Usage: gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageCopySrc | gputypes.TextureUsageCopyDst | gputypes.TextureUsageTextureBinding})
	if err != nil {
		return err
	}
	if g.colorView, err = g.dev.CreateTextureView(g.color, nil); err != nil {
		return err
	}
	// Chrome draws an antialiased drawing buffer with 4 samples, which it
	// is here too where the device can have a depth buffer of 4 samples.
	g.samples = 1
	if g.attrs.Antialias && (!g.attrs.Depth && !g.attrs.Stencil || g.msDepth()) {
		if g.msaa, err = g.dev.CreateTexture(&wgpu.TextureDescriptor{Size: wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
			MipLevelCount: 1, SampleCount: 4, Dimension: gputypes.TextureDimension2D, Format: gputypes.TextureFormatRGBA8Unorm,
			Usage: g.msaaUsage()}); err != nil {
			return err
		}
		if g.msaaView, err = g.dev.CreateTextureView(g.msaa, nil); err != nil {
			return err
		}
		g.samples = 4
	}
	if g.attrs.Depth || g.attrs.Stencil {
		usage := gputypes.TextureUsageRenderAttachment
		if g.samples == 1 {
			usage |= gputypes.TextureUsageCopySrc | gputypes.TextureUsageCopyDst
		}
		g.depthFmt = gputypes.TextureFormatDepth32Float
		if g.attrs.Stencil {
			g.depthFmt = gputypes.TextureFormatDepth24PlusStencil8
		}
		g.depth, err = g.dev.CreateTexture(&wgpu.TextureDescriptor{Size: wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1},
			MipLevelCount: 1, SampleCount: g.samples, Dimension: gputypes.TextureDimension2D, Format: g.depthFmt,
			Usage: usage})
		if err != nil {
			return err
		}
		if g.depthView, err = g.dev.CreateTextureView(g.depth, nil); err != nil {
			return err
		}
	}
	g.staging, err = g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: uint64(g.stride) * uint64(h), Usage: wgpu.BufferUsageCopyDst | wgpu.BufferUsageMapRead})
	return err
}

func (g *GL) release() {
	for _, r := range []interface{ Release() }{g.colorView, g.color, g.msaaView, g.msaa, g.depthView, g.depth, g.staging} {
		if r != nil && !isNil(r) {
			r.Release()
		}
	}
	g.msaaView, g.msaa, g.unresolved = nil, nil, false
	g.colorView, g.color, g.depthView, g.depth, g.staging = nil, nil, nil, nil, nil
}

func isNil(r interface{ Release() }) bool {
	switch v := r.(type) {
	case *wgpu.TextureView:
		return v == nil
	case *wgpu.Texture:
		return v == nil
	case *wgpu.Buffer:
		return v == nil
	}
	return false
}

// Close releases what the context holds on the device.
func (g *GL) Close() {
	g.release()
	for _, b := range g.buffers {
		if b.gpu != nil {
			b.gpu.Release()
		}
	}
	for _, t := range g.textures {
		t.release()
	}
	for _, r := range g.renderbuffers {
		r.release()
	}
	for _, b := range g.blanks {
		b.release()
	}
	for _, sm := range g.samplers {
		sm.Release()
	}
	g.blanks, g.samplers = nil, nil
	g.clr.release()
	g.clr = nil
	g.expander.release()
	g.expander = nil
	g.resolver.release()
	g.resolver = nil
	if g.capFS != nil {
		g.capFS.Release()
		g.capFS = nil
	}
	g.framebuffers, g.renderbuffers, g.fb, g.rb, g.readFB = map[uint32]*framebuffer{}, map[uint32]*renderbuffer{}, 0, 0, 0
	g.vertexArrays, g.vao = map[uint32]*vertexArray{0: {}}, 0
	for _, p := range g.programs {
		p.l.release()
	}
	for i := range g.attribs {
		if b := g.attribs[i].constBuf; b != nil {
			b.Release()
		}
	}
	if g.idxScratch != nil {
		g.idxScratch.Release()
	}
	for _, s := range g.vtxScratch {
		s.buf.Release()
	}
	g.buffers, g.textures, g.programs, g.attribs, g.idxScratch, g.vtxScratch = map[uint32]*buffer{}, map[uint32]*texture{}, map[uint32]*progObj{}, [16]attrib{}, nil, nil
}

// release releases what l holds on the device.
func (l *linked) release() {
	if l == nil {
		return
	}
	for _, pipe := range l.pipes {
		pipe.Release()
	}
	for st := range 2 {
		if l.block[st] != nil && l.block[st].buf != nil {
			l.block[st].buf.Release()
		}
		if l.mod[st] != nil {
			l.mod[st].Release()
		}
	}
	if l.pl != nil {
		l.pl.Release()
	}
	if l.layout != nil {
		l.layout.Release()
	}
	for _, v := range l.variants {
		v.release()
	}
	for _, m := range l.capMods {
		m.mod.Release()
	}
	for _, m := range l.a2cMods {
		if m != nil {
			m.Release()
		}
	}
	l.pipes, l.variants, l.capMods, l.a2cMods = nil, nil, nil, nil
}

func (g *GL) fail(code uint32) {
	if g.err == NoError {
		g.err = code
	}
}

// Fail sets error code, as a check the page makes finds it.
func (g *GL) Fail(code uint32) { g.fail(code) }

// Error is getError's answer: the first error since it was last asked.
func (g *GL) Error() uint32 {
	e := g.err
	g.err = NoError
	return e
}

func (g *GL) id() uint32 {
	g.last++
	return g.last
}

// Enable and Disable set capability cap.
func (g *GL) Enable(cap uint32, on bool) { g.caps[cap] = on }

// IsEnabled reports whether cap is on.
func (g *GL) IsEnabled(cap uint32) bool { return g.caps[cap] }

// ClearColor sets the color clears clear to, which a float buffer takes
// as it is and others clamped.
func (g *GL) ClearColor(r, gr, b, a float32)  { g.clearColor = [4]float32{r, gr, b, a} }
func (g *GL) ClearDepth(d float32)            { g.clearDepth = clamp01(d) }
func (g *GL) DepthFunc(f uint32)              { g.depthFunc = f }
func (g *GL) DepthMask(on bool)               { g.depthMask = on }
func (g *GL) ColorMask(r, gr, b, a bool)      { g.colorMask = [4]bool{r, gr, b, a} }
func (g *GL) CullFace(f uint32)               { g.cullFace = f }
func (g *GL) FrontFace(f uint32)              { g.frontFace = f }
func (g *GL) Viewport(x, y, w, h int)         { g.viewport = [4]int{x, y, w, h} }
func (g *GL) Scissor(x, y, w, h int)          { g.scissor = [4]int{x, y, w, h} }
func (g *GL) BlendColor(r, gr, b, a float32)  { g.blendColor = [4]float32{r, gr, b, a} }
func (g *GL) BlendEquation(rgb, alpha uint32) { g.blendEq = [2]uint32{rgb, alpha} }
func (g *GL) BlendFunc(sRGB, dRGB, sA, dA uint32) {
	g.blendSrc, g.blendDst = [2]uint32{sRGB, sA}, [2]uint32{dRGB, dA}
}
func (g *GL) ActiveTexture(unit uint32) {
	n := 32
	if g.attrs.WebGL2 {
		n = len(g.units)
	}
	if u := int(unit) - Texture0; u >= 0 && u < n {
		g.unit = u
	} else {
		g.fail(InvalidEnum)
	}
}
func (g *GL) PixelStore(flipY, premul bool) { g.flipY, g.premul = flipY, premul }

func clamp01(f float32) float32 { return min(max(f, 0), 1) }

// Buffers.

func (g *GL) CreateBuffer() uint32 {
	id := g.id()
	g.buffers[id] = &buffer{}
	return id
}

func (g *GL) DeleteBuffer(id uint32) {
	if b := g.buffers[id]; b != nil {
		if b.gpu != nil {
			b.gpu.Release()
		}
		delete(g.buffers, id)
	}
	if g.arrayBuf == id {
		g.arrayBuf = 0
	}
	if g.elemBuf == id {
		g.elemBuf = 0
	}
	for i, r := range g.uniformBufs {
		if r.buf == id {
			g.uniformBufs[i] = bufferRange{}
		}
	}
	for t, b := range g.bufBinds {
		if b == id {
			delete(g.bufBinds, t)
		}
	}
}

func (g *GL) BindBuffer(target, id uint32) {
	switch {
	case target == ArrayBuffer:
		g.arrayBuf = id
	case target == ElementArrayBuffer:
		g.elemBuf = id
	case g.attrs.WebGL2 && isGL2Buffer(target):
		if g.bufBinds == nil {
			g.bufBinds = map[uint32]uint32{}
		}
		g.bufBinds[target] = id
	default:
		g.fail(InvalidEnum)
	}
}

func (g *GL) bound(target uint32) *buffer {
	switch {
	case target == ArrayBuffer:
		return g.buffers[g.arrayBuf]
	case target == ElementArrayBuffer:
		return g.buffers[g.elemBuf]
	case g.attrs.WebGL2 && isGL2Buffer(target):
		return g.buffers[g.bufBinds[target]]
	}
	return nil
}

// BufferData gives the buffer bound to target data, or size zeros if data
// is nil.
func (g *GL) BufferData(target uint32, data []byte, size int) {
	b := g.bound(target)
	if b == nil {
		g.fail(InvalidOperation)
		return
	}
	if data != nil {
		b.data = append(b.data[:0], data...)
	} else {
		b.data = make([]byte, size)
	}
	b.sync = true
}

func (g *GL) BufferSubData(target uint32, offset int, data []byte) {
	b := g.bound(target)
	if b == nil || offset < 0 || offset+len(data) > len(b.data) {
		g.fail(InvalidValue)
		return
	}
	copy(b.data[offset:], data)
	b.sync = true
}

func (g *GL) gpuBuffer(b *buffer) (*wgpu.Buffer, error) {
	// Rounded up to 16, the data of a uniform block bound in it at a
	// multiple of 256 fits in it as its std140 struct.
	n := (uint64(len(b.data)) + 15) &^ 15
	n = max(n, 16)
	if b.gpu == nil || b.size < n {
		if b.gpu != nil {
			b.gpu.Release()
		}
		var err error
		b.gpu, err = g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: n, Usage: wgpu.BufferUsageVertex | wgpu.BufferUsageIndex | wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst})
		if err != nil {
			return nil, err
		}
		b.size, b.sync = n, true
	}
	if b.sync {
		data := b.data
		if len(data)%4 != 0 {
			data = append(append([]byte(nil), data...), make([]byte, 4-len(data)%4)...)
		}
		if len(data) > 0 {
			if err := g.dev.Queue().WriteBuffer(b.gpu, 0, data); err != nil {
				return nil, err
			}
		}
		b.sync = false
	}
	return b.gpu, nil
}

// Attributes.

func (g *GL) EnableVertexAttrib(i int, on bool) {
	if i < 0 || i >= len(g.attribs) {
		g.fail(InvalidValue)
		return
	}
	g.attribs[i].enabled = on
}

func (g *GL) VertexAttribPointer(i, size int, typ uint32, normalized bool, stride, offset int) {
	if i < 0 || i >= len(g.attribs) || size < 1 || size > 4 || g.arrayBuf == 0 {
		g.fail(InvalidValue)
		return
	}
	a := &g.attribs[i]
	a.buf, a.size, a.typ, a.normalized, a.stride, a.offset, a.integer = g.arrayBuf, size, typ, normalized, stride, offset, false
}

// VertexAttribIPointer is vertexAttribIPointer: attribute i read as
// integers.
func (g *GL) VertexAttribIPointer(i, size int, typ uint32, stride, offset int) {
	switch typ {
	case Byte, UnsignedByte, Short, UnsignedShort, Int, UnsignedInt:
	default:
		g.fail(InvalidEnum)
		return
	}
	g.VertexAttribPointer(i, size, typ, false, stride, offset)
	if i >= 0 && i < len(g.attribs) && g.err == NoError {
		g.attribs[i].integer = true
	}
}

func (g *GL) VertexAttrib(i int, v [4]float32) {
	if i >= 0 && i < len(g.attribs) {
		g.attribs[i].value, g.attribs[i].valueKind = v, kindFloat
	}
}

// VertexAttribI is vertexAttribI4i, or for unsigned vertexAttribI4ui.
func (g *GL) VertexAttribI(i int, v [4]uint32, unsigned bool) {
	if i >= 0 && i < len(g.attribs) {
		g.attribs[i].ivalue, g.attribs[i].valueKind = v, kindInt
		if unsigned {
			g.attribs[i].valueKind = kindUint
		}
	}
}

func (g *GL) VertexAttribDivisor(i, d int) {
	if i >= 0 && i < len(g.attribs) {
		g.attribs[i].divisor = d
	}
}

// Shaders and programs.

func (g *GL) CreateShader(kind uint32) uint32 {
	if kind != VertexShader && kind != FragmentShader {
		g.fail(InvalidEnum)
		return 0
	}
	id := g.id()
	g.shaders[id] = &shader{kind: kind}
	return id
}

func (g *GL) ShaderSource(id uint32, src string) {
	if s := g.shaders[id]; s != nil {
		s.src = src
	}
}

// CompileShader checks shader id on its own: its full check waits for
// the program it is linked into, whose varyings it shares.
func (g *GL) CompileShader(id uint32) {
	s := g.shaders[id]
	if s == nil {
		g.fail(InvalidValue)
		return
	}
	_, err := parse(s.src, s.kind == FragmentShader, g.attrs.WebGL2)
	s.ok, s.log = err == nil, ""
	if err != nil {
		s.log = "ERROR: " + err.Error() + "\n"
	}
}

func (g *GL) Shader(id uint32) (kind uint32, ok bool, log string, exists bool) {
	s := g.shaders[id]
	if s == nil {
		return 0, false, "", false
	}
	return s.kind, s.ok, s.log, true
}

func (g *GL) ShaderSourceOf(id uint32) string {
	if s := g.shaders[id]; s != nil {
		return s.src
	}
	return ""
}

func (g *GL) DeleteShader(id uint32) {
	if s := g.shaders[id]; s != nil {
		s.delete = true
		g.freeShader(id)
	}
}

// freeShader frees shader id if it was deleted and no program has it
// attached any longer.
func (g *GL) freeShader(id uint32) {
	if s := g.shaders[id]; s == nil || !s.delete {
		return
	}
	for _, p := range g.programs {
		if p.vs == id || p.fs == id {
			return
		}
	}
	delete(g.shaders, id)
}

func (g *GL) CreateProgram() uint32 {
	id := g.id()
	g.programs[id] = &progObj{bound: map[string]int{}}
	return id
}

func (g *GL) DeleteProgram(id uint32) {
	p := g.programs[id]
	if p == nil {
		return
	}
	p.l.release()
	delete(g.programs, id)
	if g.prog == id {
		g.prog = 0
	}
	g.freeShader(p.vs)
	g.freeShader(p.fs)
}

func (g *GL) AttachShader(p, s uint32) {
	po, so := g.programs[p], g.shaders[s]
	if po == nil || so == nil || so.delete {
		g.fail(InvalidValue)
		return
	}
	if so.kind == VertexShader {
		po.vs = s
	} else {
		po.fs = s
	}
}

func (g *GL) DetachShader(p, s uint32) {
	po := g.programs[p]
	switch {
	case po == nil || g.shaders[s] == nil:
		g.fail(InvalidValue)
		return
	case po.vs == s:
		po.vs = 0
	case po.fs == s:
		po.fs = 0
	default:
		g.fail(InvalidOperation)
		return
	}
	g.freeShader(s)
}

func (g *GL) BindAttribLocation(p uint32, loc int, name string) {
	if po := g.programs[p]; po != nil {
		po.bound[name] = loc
	}
}

func (g *GL) Program(id uint32) (ok bool, log string, exists bool) {
	p := g.programs[id]
	if p == nil {
		return false, "", false
	}
	return p.ok, p.log, true
}

func (g *GL) UseProgram(id uint32) {
	if id != 0 && (g.programs[id] == nil || !g.programs[id].ok) {
		g.fail(InvalidOperation)
		return
	}
	g.prog = id
}

func (g *GL) LinkProgram(id uint32) {
	p := g.programs[id]
	if p == nil {
		g.fail(InvalidValue)
		return
	}
	vs, fs := g.shaders[p.vs], g.shaders[p.fs]
	p.l.release()
	p.ok, p.log, p.l = false, "", nil
	if vs == nil || fs == nil {
		p.log = "missing shaders"
		return
	}
	if !g.open() {
		p.log = "no device"
		return
	}
	l, err := g.link(vs.src, fs.src, p.bound)
	if err == nil && len(p.tfNames) > 0 {
		if l.tf, err = tfVaryings(l.program, p.tfNames, p.tfSeparate); err != nil {
			l.release()
		}
		l.tfSeparate = p.tfSeparate
	}
	if err != nil {
		p.log = err.Error()
		return
	}
	p.ok, p.l = true, l
}

func toWords(b []byte) []uint32 {
	w := make([]uint32, len(b)/4)
	for i := range w {
		w[i] = binary.LittleEndian.Uint32(b[i*4:])
	}
	return w
}

// std140 strides: the bytes between array elements and matrix columns.
func elemSize(typ string) (size, cols int) {
	switch typ {
	case "float", "int", "uint", "bool":
		return 4, 1
	case "vec2", "ivec2", "uvec2", "bvec2":
		return 8, 1
	case "vec3", "ivec3", "uvec3", "bvec3":
		return 12, 1
	case "vec4", "ivec4", "uvec4", "bvec4":
		return 16, 1
	}
	if m, ok := strings.CutPrefix(typ, "mat"); ok && len(m) >= 1 {
		// matC or matCxR: C columns of R floats.
		c, r := int(m[0]-'0'), int(m[0]-'0')
		if len(m) == 3 && m[1] == 'x' {
			r = int(m[2] - '0')
		}
		if c >= 2 && c <= 4 && r >= 2 && r <= 4 {
			return 4 * r, c
		}
	}
	if isSamplerType(typ) {
		return 4, 1
	}
	return 16, 1
}

// samplerInfo is the target a sampler of GLSL type typ reads textures of
// and the kind of values it reads: floats, integers, or depth compared.
func samplerInfo(typ string) (target uint32, kind fmtKind) {
	kind = kindFloat
	switch typ[0] {
	case 'i':
		kind, typ = kindInt, typ[1:]
	case 'u':
		kind, typ = kindUint, typ[1:]
	}
	rest, shadow := strings.CutSuffix(strings.TrimPrefix(typ, "sampler"), "Shadow")
	if shadow {
		kind = kindDepth
	}
	switch rest {
	case "Cube":
		return TextureCubeMap, kind
	case "3D":
		return Texture3D, kind
	case "2DArray":
		return Texture2DArray, kind
	}
	return Texture2D, kind
}

// samplerLayout is the binding layout of the texture and sampler a
// sampler of GLSL type typ reads.
func samplerLayout(typ string) (gputypes.TextureBindingLayout, gputypes.SamplerBindingLayout) {
	target, kind := samplerInfo(typ)
	dim := map[uint32]gputypes.TextureViewDimension{Texture2D: gputypes.TextureViewDimension2D, TextureCubeMap: gputypes.TextureViewDimensionCube,
		Texture3D: gputypes.TextureViewDimension3D, Texture2DArray: gputypes.TextureViewDimension2DArray}[target]
	tl := gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: dim}
	sl := gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering}
	switch kind {
	case kindInt:
		tl.SampleType, sl.Type = gputypes.TextureSampleTypeSint, gputypes.SamplerBindingTypeNonFiltering
	case kindUint:
		tl.SampleType, sl.Type = gputypes.TextureSampleTypeUint, gputypes.SamplerBindingTypeNonFiltering
	case kindDepth:
		tl.SampleType, sl.Type = gputypes.TextureSampleTypeDepth, gputypes.SamplerBindingTypeComparison
	}
	return tl, sl
}

func (g *GL) link(vsSrc, fsSrc string, bound map[string]int) (*linked, error) {
	p, err := translate(vsSrc, fsSrc, bound, g.attrs.WebGL2)
	if err != nil {
		return nil, err
	}
	l := &linked{program: p, byName: map[string]int{}, pipes: map[string]*wgpu.RenderPipeline{}, fragHAt: -1, viewAt: -1}
	structOf := map[string][]int{}
	for _, d := range p.uniforms {
		if fields, ok := p.structs[d.typ]; ok {
			_, size := std140(d.typ, "", p.structs)
			for e := range arrayLen(d.array) {
				name := d.name
				if d.array != "" {
					name += "[" + strconv.Itoa(e) + "]"
				}
				structLayout(name, fields, p.structs, func(name string, f decl, off int) {
					if strings.Contains(name, "."+padPrefix) {
						return
					}
					f.name = name
					l.byName[name] = len(l.uniforms)
					structOf[d.name] = append(structOf[d.name], len(l.uniforms))
					l.uniforms = append(l.uniforms, &uniform{decl: f, count: arrayLen(f.array), rel: e*size + off})
				})
			}
			continue
		}
		if n := p.samplerArrays[d.name]; n > 0 {
			l.byName[d.name] = len(l.uniforms)
			for k := range n {
				e := d
				e.name, e.array = samplerElem(d.name, k), ""
				l.uniforms = append(l.uniforms, &uniform{decl: e, count: 1, isSampler: true, of: d.name, elem: k, ofLen: n})
			}
			continue
		}
		u := &uniform{decl: d, count: 1, isSampler: isSamplerType(d.typ)}
		l.byName[d.name] = len(l.uniforms)
		l.uniforms = append(l.uniforms, u)
	}
	bindings := map[string]ir.ResourceBinding{}
	nextBinding := uint32(2)
	for _, u := range l.uniforms {
		if u.isSampler {
			bindings[u.name] = ir.ResourceBinding{Group: 0, Binding: nextBinding}
			nextBinding += 2
		}
	}
	for i := range p.blocks {
		if p.blocks[i].active() {
			p.blocks[i].binding = nextBinding
			nextBinding++
		}
	}
	var entries []gputypes.BindGroupLayoutEntry
	vis := [2]gputypes.ShaderStages{wgpu.ShaderStageVertex, wgpu.ShaderStageFragment}
	l.bindings = bindings
	for st := range 2 {
		m, info, err := parseStage(p, st, bindings, nil)
		if err != nil {
			return nil, err
		}
		if l.mod[st], err = g.module(m); err != nil {
			return nil, err
		}
		if b := info.DefaultBlock; b != nil {
			size := (b.Size + 15) &^ 15
			blk := &stageBlock{size: size, binding: uint32(st), data: make([]byte, size), dirty: true}
			if blk.buf, err = g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: uint64(size), Usage: wgpu.BufferUsageUniform | wgpu.BufferUsageCopyDst}); err != nil {
				return nil, err
			}
			l.block[st] = blk
			entries = append(entries, gputypes.BindGroupLayoutEntry{Binding: uint32(st), Visibility: vis[st],
				Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}})
			for _, mem := range b.Members {
				if mem.Name == "gs_H" {
					l.fragHAt = int(mem.Offset)
					continue
				}
				if mem.Name == "gs_V" {
					l.viewAt = int(mem.Offset)
					continue
				}
				if leaves, ok := structOf[mem.Name]; ok {
					for _, i := range leaves {
						u := l.uniforms[i]
						_, size := std140(u.typ, u.array, p.structs)
						u.has[st], u.at[st], u.size[st] = true, int(mem.Offset)+u.rel, size
					}
					continue
				}
				i, ok := l.byName[mem.Name]
				if !ok {
					continue
				}
				u := l.uniforms[i]
				u.has[st], u.at[st], u.size[st] = true, int(mem.Offset), int(mem.Size)
				if u.array != "" {
					_, cols := elemSize(u.typ)
					stride := 16 * cols
					u.count = max(u.count, (int(mem.Size)+stride-1)/stride)
				}
			}
		}
		used := sampledBindings(m)
		for _, cs := range info.CombinedSamplers {
			for _, u := range l.uniforms {
				if u.isSampler && bindings[u.name].Binding == cs.Image.Binding {
					u.has[st], u.image[st], u.sampler[st] = true, cs.Image, cs.Split
					u.used = u.used || used[cs.Image.Binding]
				}
			}
		}
	}
	for _, u := range l.uniforms {
		if !u.isSampler || !(u.has[0] || u.has[1]) {
			continue
		}
		v := gputypes.ShaderStages(0)
		for st := range 2 {
			if u.has[st] {
				v |= vis[st]
			}
		}
		img, smp := u.bindings()
		tl, sl := samplerLayout(u.typ)
		entries = append(entries,
			gputypes.BindGroupLayoutEntry{Binding: img.Binding, Visibility: v, Texture: &tl},
			gputypes.BindGroupLayoutEntry{Binding: smp.Binding, Visibility: v, Sampler: &sl})
		l.samplers = append(l.samplers, u)
	}
	for _, b := range p.blocks {
		if !b.active() {
			continue
		}
		v := gputypes.ShaderStages(0)
		for st := range 2 {
			if b.decl[st] {
				v |= vis[st]
			}
		}
		entries = append(entries, gputypes.BindGroupLayoutEntry{Binding: b.binding, Visibility: v,
			Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}})
	}
	l.entries = entries
	if l.layout, err = g.dev.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: entries}); err != nil {
		return nil, err
	}
	if l.pl, err = g.dev.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{l.layout}}); err != nil {
		return nil, err
	}
	return l, nil
}

func (g *GL) linkedOf(p uint32) *linked {
	if po := g.programs[p]; po != nil && po.ok {
		return po.l
	}
	return nil
}

// AttribLocation is the location of attribute name of program p, -1 if
// it has none.
func (g *GL) AttribLocation(p uint32, name string) int {
	l := g.linkedOf(p)
	if l == nil {
		return -1
	}
	if loc, ok := l.locs[name]; ok {
		return loc
	}
	return -1
}

// Info is what getActiveAttrib and getActiveUniform tell of a variable.
type Info struct {
	Name, Type string
	Size       int
}

// ActiveAttribs are program p's attributes.
func (g *GL) ActiveAttribs(p uint32) []Info {
	l := g.linkedOf(p)
	if l == nil {
		return nil
	}
	out := make([]Info, len(l.attrs))
	for i, a := range l.attrs {
		out[i] = Info{a.name, a.typ, 1}
	}
	return out
}

func (g *GL) ActiveUniforms(p uint32) []Info {
	l := g.linkedOf(p)
	if l == nil {
		return nil
	}
	var out []Info
	for i, u := range l.uniforms {
		if u.of != "" {
			if u.elem > 0 {
				continue
			}
			active := false
			for _, e := range l.uniforms[i : i+u.ofLen] {
				active = active || e.has[0] || e.has[1]
			}
			if active {
				out = append(out, Info{u.of + "[0]", u.typ, u.ofLen})
			}
			continue
		}
		if u.has[0] || u.has[1] {
			n := u.name
			if u.array != "" {
				n += "[0]"
			}
			out = append(out, Info{n, u.typ, u.count})
		}
	}
	for _, b := range l.blocks {
		if b.active() && b.elem <= 0 {
			ms, _ := b.layout(l.structs)
			for _, m := range ms {
				out = append(out, Info{m.name, m.typ, m.size})
			}
		}
	}
	return out
}

// A UniformLayout is where an active uniform is: its uniform block's
// index, -1 for none, its offset, array stride and matrix stride in the
// block's data, -1 for none, and whether it is a row-major matrix. The
// uniforms of an array of blocks are its first element's.
type UniformLayout struct {
	Block, Offset, ArrayStride, MatrixStride int
	RowMajor                                 bool
}

// UniformLayouts are the layouts of program p's active uniforms, in the
// order of ActiveUniforms.
func (g *GL) UniformLayouts(p uint32) []UniformLayout {
	l := g.linkedOf(p)
	if l == nil {
		return nil
	}
	plain := len(g.ActiveUniforms(p))
	var blocks []UniformLayout
	i := 0
	for _, b := range l.blocks {
		if !b.active() {
			continue
		}
		if b.elem <= 0 {
			ms, _ := b.layout(l.structs)
			for _, m := range ms {
				blocks = append(blocks, UniformLayout{i, m.offset, m.arrayStride, m.matrixStride, m.rowMajor})
			}
		}
		i++
	}
	out := make([]UniformLayout, plain-len(blocks), plain)
	for k := range out {
		out[k] = UniformLayout{-1, -1, -1, -1, false}
	}
	return append(out, blocks...)
}

// A BlockInfo is an active uniform block of a program: its name, the
// size of its data, its binding point, whether each stage uses it, and
// the indices of its uniforms among the program's active uniforms.
type BlockInfo struct {
	Name             string
	Size             int
	Binding          int
	Vertex, Fragment bool
	Uniforms         []int
}

// UniformBlocks are program p's active uniform blocks.
func (g *GL) UniformBlocks(p uint32) []BlockInfo {
	l := g.linkedOf(p)
	if l == nil {
		return nil
	}
	at := len(g.ActiveUniforms(p))
	var out []BlockInfo
	for _, b := range l.blocks {
		if b.active() && b.elem <= 0 {
			ms, _ := b.layout(l.structs)
			at -= len(ms)
		}
	}
	var uniforms []int
	for _, b := range l.blocks {
		if !b.active() {
			continue
		}
		ms, size := b.layout(l.structs)
		if b.elem <= 0 {
			uniforms = nil
			for range ms {
				uniforms = append(uniforms, at)
				at++
			}
		}
		out = append(out, BlockInfo{Name: b.name, Size: size, Binding: int(b.point), Vertex: b.refs[0], Fragment: b.refs[1],
			Uniforms: slices.Clone(uniforms)})
	}
	return out
}

// UniformBlockBinding has active uniform block i of program p take its
// data from binding point point.
func (g *GL) UniformBlockBinding(p uint32, i, point int) {
	l := g.linkedOf(p)
	if l == nil {
		g.fail(InvalidOperation)
		return
	}
	if point < 0 || point >= MaxUniformBufferBindings || i < 0 {
		g.fail(InvalidValue)
		return
	}
	for k := range l.blocks {
		if !l.blocks[k].active() {
			continue
		}
		if i == 0 {
			l.blocks[k].point = uint32(point)
			return
		}
		i--
	}
	g.fail(InvalidValue)
}

// UniformLocation is the uniform name of program p names, as its index
// and array element, false if p has no such active uniform.
func (g *GL) UniformLocation(p uint32, name string) (index, elem int, ok bool) {
	l := g.linkedOf(p)
	if l == nil {
		return 0, 0, false
	}
	base := name
	i, found := l.byName[base]
	if b := strings.LastIndexByte(name, '['); !found && b >= 0 && strings.HasSuffix(name, "]") {
		base = name[:b]
		n, err := strconv.Atoi(name[b+1 : len(name)-1])
		if err != nil || n < 0 {
			return 0, 0, false
		}
		elem = n
		i, found = l.byName[base]
	}
	if !found {
		return 0, 0, false
	}
	u := l.uniforms[i]
	if u.of != "" {
		if elem >= u.ofLen {
			return 0, 0, false
		}
		i, elem = i+elem, 0
		u = l.uniforms[i]
	}
	if !(u.has[0] || u.has[1]) || elem >= u.count || elem > 0 && u.array == "" {
		return 0, 0, false
	}
	return i, elem, true
}

// Uniform sets elements of uniform index of the program in use from
// v: floats, or ints for int, bool and sampler uniforms.
func (g *GL) Uniform(p uint32, index, elem int, v []float32, ints []int32, matrix bool) {
	l := g.linkedOf(p)
	if l == nil || p != g.prog || index >= len(l.uniforms) {
		g.fail(InvalidOperation)
		return
	}
	u := l.uniforms[index]
	if u.isSampler {
		// uniform1iv sets the units of the elements of an array of
		// samplers from the one located on.
		for e, n := range ints {
			j := index + e
			if e > 0 && (u.of == "" || j >= len(l.uniforms) || l.uniforms[j].of != u.of) {
				break
			}
			l.uniforms[j].unit = int(n)
		}
		return
	}
	size, cols := elemSize(u.typ)
	colSize := size
	elemStride := 16 * cols
	if u.array == "" {
		elemStride = 0
	}
	comps := colSize / 4 * cols
	for st := range 2 {
		if !u.has[st] {
			continue
		}
		blk := l.block[st]
		blk.dirty = true
		n := max(len(v), len(ints)) / max(comps, 1)
		for e := 0; e < n && elem+e < u.count; e++ {
			base := u.at[st] + (elem+e)*elemStride
			for c := range cols {
				for k := range colSize / 4 {
					src := e*comps + c*(colSize/4) + k
					off := base + c*16 + k*4
					if off+4 > len(blk.data) {
						continue
					}
					var bits uint32
					switch {
					case len(v) > 0 && (u.typ[0] == 'i' || u.typ[0] == 'u' || u.typ[0] == 'b'):
						if u.typ[0] == 'b' {
							bits = b2u(v[src] != 0)
						} else {
							bits = uint32(int32(v[src]))
						}
					case len(v) > 0:
						bits = math.Float32bits(v[src])
					case u.typ[0] == 'b':
						bits = b2u(ints[src] != 0)
					case u.typ[0] == 'i' || u.typ[0] == 'u':
						bits = uint32(ints[src])
					default:
						bits = math.Float32bits(float32(ints[src]))
					}
					binary.LittleEndian.PutUint32(blk.data[off:], bits)
				}
			}
		}
	}
}

func b2u(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

// Textures.

// rgba is pix, w×h in format with rows of stride bytes, as unpremultiplied
// RGBA rows, flipped and premultiplied as the context's pixel store says.
func (g *GL) rgba(pix []byte, w, h, stride int, format uint32, premultipliedIn bool) []byte {
	out := make([]byte, w*h*4)
	n := map[uint32]int{Alpha: 1, Luminance: 1, LuminanceAlpha: 2, RGB: 3, RGBA: 4}[format]
	for y := range h {
		sy := y
		if g.flipY {
			sy = h - 1 - y
		}
		row := pix[sy*stride:]
		for x := range w {
			s, d := row[x*n:], out[(y*w+x)*4:]
			switch format {
			case Alpha:
				d[0], d[1], d[2], d[3] = 0, 0, 0, s[0]
			case Luminance:
				d[0], d[1], d[2], d[3] = s[0], s[0], s[0], 255
			case LuminanceAlpha:
				d[0], d[1], d[2], d[3] = s[0], s[0], s[0], s[1]
			case RGB:
				d[0], d[1], d[2], d[3] = s[0], s[1], s[2], 255
			default:
				copy(d[:4], s[:4])
			}
			switch {
			case premultipliedIn && !g.premul && d[3] != 0 && d[3] != 255:
				for k := range 3 {
					d[k] = byte(min(255, (int(d[k])*255+int(d[3])/2)/int(d[3])))
				}
			case !premultipliedIn && g.premul:
				for k := range 3 {
					d[k] = byte((int(d[k])*int(d[3]) + 127) / 255)
				}
			}
		}
	}
	return out
}

// Drawing.

var compareFn = map[uint32]gputypes.CompareFunction{Never: gputypes.CompareFunctionNever, Less: gputypes.CompareFunctionLess,
	Equal: gputypes.CompareFunctionEqual, LEqual: gputypes.CompareFunctionLessEqual, Greater: gputypes.CompareFunctionGreater,
	NotEqual: gputypes.CompareFunctionNotEqual, GEqual: gputypes.CompareFunctionGreaterEqual, Always: gputypes.CompareFunctionAlways}

var blendFactor = map[uint32]gputypes.BlendFactor{Zero: gputypes.BlendFactorZero, One: gputypes.BlendFactorOne,
	SrcColor: gputypes.BlendFactorSrc, OneMinusSrcColor: gputypes.BlendFactorOneMinusSrc, SrcAlpha: gputypes.BlendFactorSrcAlpha,
	OneMinusSrcAlpha: gputypes.BlendFactorOneMinusSrcAlpha, DstAlpha: gputypes.BlendFactorDstAlpha,
	OneMinusDstAlpha: gputypes.BlendFactorOneMinusDstAlpha, DstColor: gputypes.BlendFactorDst,
	OneMinusDstColor: gputypes.BlendFactorOneMinusDst, SrcAlphaSaturate: gputypes.BlendFactorSrcAlphaSaturated,
	ConstantColor: gputypes.BlendFactorConstant, OneMinusConstantColor: gputypes.BlendFactorOneMinusConstant,
	ConstantAlpha: gputypes.BlendFactorConstant, OneMinusConstantAlpha: gputypes.BlendFactorOneMinusConstant}

// glBlend is how a GL blend equation blends; GL ignores the factors
// of MIN and MAX, which WebGPU takes only as one.
func glBlend(src, dst, eq uint32) gputypes.BlendComponent {
	if eq == Min || eq == Max {
		src, dst = One, One
	}
	return gputypes.BlendComponent{SrcFactor: blendFactor[src], DstFactor: blendFactor[dst], Operation: blendOp[eq]}
}

var blendOp = map[uint32]gputypes.BlendOperation{FuncAdd: gputypes.BlendOperationAdd, FuncSubtract: gputypes.BlendOperationSubtract,
	Min: gputypes.BlendOperationMin, Max: gputypes.BlendOperationMax,
	FuncReverseSubtract: gputypes.BlendOperationReverseSubtract}

// vertexFormat is the vertex format that reads attribute a as it is, and
// the size of an element; false if there is none, as for a byte or short
// one of one or three components, or one not normalized.
func vertexFormat(a *attrib) (gputypes.VertexFormat, int, bool) {
	if a.typ != Float && a.size%2 != 0 {
		return 0, 0, false
	}
	switch a.typ {
	case Float:
		return [...]gputypes.VertexFormat{gputypes.VertexFormatFloat32, gputypes.VertexFormatFloat32x2, gputypes.VertexFormatFloat32x3, gputypes.VertexFormatFloat32x4}[a.size-1], 4 * a.size, true
	case UnsignedByte:
		if a.normalized {
			return [...]gputypes.VertexFormat{gputypes.VertexFormatUnorm8x2, gputypes.VertexFormatUnorm8x2, gputypes.VertexFormatUnorm8x4, gputypes.VertexFormatUnorm8x4}[a.size-1], a.size, true
		}
	case Byte:
		if a.normalized {
			return [...]gputypes.VertexFormat{gputypes.VertexFormatSnorm8x2, gputypes.VertexFormatSnorm8x2, gputypes.VertexFormatSnorm8x4, gputypes.VertexFormatSnorm8x4}[a.size-1], a.size, true
		}
	case UnsignedShort:
		if a.normalized {
			return [...]gputypes.VertexFormat{gputypes.VertexFormatUnorm16x2, gputypes.VertexFormatUnorm16x2, gputypes.VertexFormatUnorm16x4, gputypes.VertexFormatUnorm16x4}[a.size-1], 2 * a.size, true
		}
	case Short:
		if a.normalized {
			return [...]gputypes.VertexFormat{gputypes.VertexFormatSnorm16x2, gputypes.VertexFormatSnorm16x2, gputypes.VertexFormatSnorm16x4, gputypes.VertexFormatSnorm16x4}[a.size-1], 2 * a.size, true
		}
	}
	return 0, 0, false
}

func (g *GL) pass(enc *wgpu.CommandEncoder, t target, clearColor, clearDepth bool) (*wgpu.RenderPassEncoder, error) {
	load := func(clear bool) gputypes.LoadOp {
		if clear {
			return gputypes.LoadOpClear
		}
		return gputypes.LoadOpLoad
	}
	if g.fresh && !t.fbo {
		clearColor, clearDepth = true, true
	}
	desc := &wgpu.RenderPassDescriptor{}
	for _, c := range t.colors {
		if c == nil {
			desc.ColorAttachments = append(desc.ColorAttachments, wgpu.RenderPassColorAttachment{})
			continue
		}
		cc := g.clearColor
		if !isFloat(c.format) {
			for i, v := range cc {
				cc[i] = clamp01(v)
				if bytesFormat(c.format) {
					cc[i] = unorm8(cc[i])
				}
			}
		}
		a := wgpu.RenderPassColorAttachment{View: c.view,
			LoadOp: load(clearColor), StoreOp: gputypes.StoreOpStore,
			ClearValue: gputypes.Color{R: float64(cc[0]), G: float64(cc[1]), B: float64(cc[2]), A: float64(cc[3])}}
		if c.msaa != nil && t.samples > 1 {
			if g.shaderResolve() && c.unresolved != nil {
				a.View, *c.unresolved = c.msaa, true
			} else {
				a.View, a.ResolveTarget = c.msaa, c.view
			}
		}
		desc.ColorAttachments = append(desc.ColorAttachments, a)
	}
	if t.depth != nil {
		a := &wgpu.RenderPassDepthStencilAttachment{View: t.depth,
			DepthLoadOp: load(clearDepth), DepthStoreOp: gputypes.StoreOpStore, DepthClearValue: g.clearDepth}
		if t.depthFormat.HasStencil() {
			a.StencilLoadOp, a.StencilStoreOp = gputypes.LoadOpLoad, gputypes.StoreOpStore
			if g.clearingStencil {
				a.StencilLoadOp = gputypes.LoadOpClear
			}
		}
		desc.DepthStencilAttachment = a
	}
	return enc.BeginRenderPass(desc)
}

// Clear clears the buffers mask names.
func (g *GL) Clear(mask uint32) {
	if !g.open() {
		return
	}
	t, ok := g.target()
	if !ok {
		return
	}
	// GL clears what the color, depth and stencil masks let through,
	// inside the scissor box, where a pass's clear clears all of a buffer.
	mask &= ColorBufferBit | DepthBufferBit | StencilBufferBit
	if !g.depthMask || t.depth == nil || t.noDepth {
		mask &^= DepthBufferBit
	}
	if g.stencil[0].writeMask&0xFF == 0 || t.depth == nil || !t.depthFormat.HasStencil() {
		mask &^= StencilBufferBit
	}
	if g.colorMask == ([4]bool{}) || !t.hasColor() {
		mask &^= ColorBufferBit
	}
	if mask&ColorBufferBit != 0 {
		for _, c := range t.colors {
			if c != nil && (isInt(c.format) || isUint(c.format)) {
				g.fail(InvalidOperation)
				return
			}
		}
	}
	g.clearTarget(t, mask)
}

// clearTarget clears the buffers of mask in t as Clear does.
func (g *GL) clearTarget(t target, mask uint32) {
	fresh := g.fresh && !t.fbo
	if mask == 0 && !fresh {
		return
	}
	r, inside := g.scissorRect(t)
	drawn := g.caps[ScissorTest] && (!inside || r != gputypes.ScissorRect{Width: uint32(t.w), Height: uint32(t.h)}) ||
		mask&ColorBufferBit != 0 && g.colorMask != [4]bool{true, true, true, true} || mask&StencilBufferBit != 0
	enc, err := g.dev.CreateCommandEncoder(nil)
	if err != nil {
		return
	}
	if fresh {
		// The buffer was cleared to transparent black at present.
		g.fresh = false
		save, saveDepth := g.clearColor, g.clearDepth
		g.clearColor, g.clearDepth, g.clearingStencil = [4]float32{}, 1, true
		p, err := g.pass(enc, t, true, true)
		g.clearColor, g.clearDepth, g.clearingStencil = save, saveDepth, false
		if err != nil {
			return
		}
		p.End()
	}
	switch {
	case mask == 0:
	case drawn:
		if g.clearDrawn(enc, t, mask) != nil {
			return
		}
	default:
		p, err := g.pass(enc, t, mask&ColorBufferBit != 0, mask&DepthBufferBit != 0)
		if err != nil {
			return
		}
		p.End()
	}
	g.submit(enc)
	g.Dirty = g.Dirty || !t.fbo
	g.Stale = g.Stale || !t.fbo
}

func (g *GL) submit(enc *wgpu.CommandEncoder) {
	cmd, err := enc.Finish()
	if err != nil {
		return
	}
	g.dev.Queue().Submit(cmd)
}

// Draw draws count vertices from first in mode, through the indices of
// type typ at byte offset first in the element buffer if indexed.
func (g *GL) Draw(mode uint32, first, count int, indexed bool, typ uint32, instances int) {
	l := g.linkedOf(g.prog)
	if l == nil {
		g.fail(InvalidOperation)
		return
	}
	// WebGL draws nothing where the faces' stencil references or masks
	// differ, though the stencil test be off.
	if f, b := g.stencil[0], g.stencil[1]; f.ref != b.ref || f.valueMask != b.valueMask || f.writeMask != b.writeMask {
		g.fail(InvalidOperation)
		return
	}
	if count <= 0 || instances <= 0 || !g.open() {
		return
	}
	t, ok := g.target()
	if !ok {
		return
	}
	if err := g.draw(l, t, mode, first, count, indexed, typ, instances); err != nil {
		g.fail(InvalidOperation)
	}
}

func (g *GL) draw(l *linked, t target, mode uint32, first, count int, indexed bool, typ uint32, instances int) error {
	var blockEntries []wgpu.BindGroupEntry
	for _, b := range l.blocks {
		if !b.active() {
			continue
		}
		r := g.uniformBufs[b.point]
		buf := g.buffers[r.buf]
		_, size := b.layout(l.structs)
		if buf == nil {
			return errors.New("no uniform buffer")
		}
		have := len(buf.data) - r.offset
		if r.size > 0 {
			have = min(have, r.size)
		}
		if have < size {
			return errors.New("uniform buffer too small")
		}
		gb, err := g.gpuBuffer(buf)
		if err != nil {
			return err
		}
		blockEntries = append(blockEntries, wgpu.BindGroupEntry{Binding: b.binding, Buffer: gb, Offset: uint64(r.offset), Size: uint64((size + 15) &^ 15)})
	}
	var indices []byte
	indexFormat := gputypes.IndexFormatUint16
	if indexed {
		eb := g.buffers[g.elemBuf]
		if eb == nil {
			return errors.New("no element buffer")
		}
		size := map[uint32]int{UnsignedByte: 1, UnsignedShort: 2, UnsignedInt: 4}[typ]
		if size == 0 || first%size != 0 || first+count*size > len(eb.data) {
			return errors.New("bad indices")
		}
		raw := eb.data[first : first+count*size]
		switch size {
		case 1:
			indices = make([]byte, 2*count)
			for i, b := range raw {
				binary.LittleEndian.PutUint16(indices[2*i:], uint16(b))
			}
		case 2:
			indices = raw
		case 4:
			indices, indexFormat = raw, gputypes.IndexFormatUint32
		}
	}
	topo := gputypes.PrimitiveTopologyTriangleList
	switch mode {
	case Points:
		topo = gputypes.PrimitiveTopologyPointList
	case Lines:
		topo = gputypes.PrimitiveTopologyLineList
	case LineStrip, LineLoop:
		topo = gputypes.PrimitiveTopologyLineStrip
	case TriangleStrip:
		topo = gputypes.PrimitiveTopologyTriangleStrip
	case TriangleFan:
		// A fan becomes a list.
		idx := func(i int) uint32 {
			if indices == nil {
				return uint32(first + i)
			}
			if indexFormat == gputypes.IndexFormatUint32 {
				return binary.LittleEndian.Uint32(indices[4*i:])
			}
			return uint32(binary.LittleEndian.Uint16(indices[2*i:]))
		}
		var list []byte
		for i := 1; i+1 < count; i++ {
			for _, v := range [3]uint32{idx(0), idx(i), idx(i + 1)} {
				list = binary.LittleEndian.AppendUint32(list, v)
			}
		}
		indices, indexFormat, indexed, first, count = list, gputypes.IndexFormatUint32, true, 0, len(list)/4
	}
	if mode == LineLoop {
		var list []byte
		for i := 0; i < count; i++ {
			list = binary.LittleEndian.AppendUint32(list, uint32(first+i))
		}
		list = binary.LittleEndian.AppendUint32(list, uint32(first))
		if !indexed {
			indices, indexFormat, indexed, first, count = list, gputypes.IndexFormatUint32, true, 0, count+1
		}
	}

	var key strings.Builder
	a2c := g.caps[SampleAlpha] && t.samples > 1
	fmt.Fprintf(&key, "%d|%d|%v|", topo, t.samples, a2c)
	var layouts []gputypes.VertexBufferLayout
	var vbs []vertexBuf
	vertices := -1
	repacked := 0
	type slot struct {
		loc int
		typ string
	}
	var slotList []slot
	for _, a := range l.attrs {
		col := a.typ
		if m, ok := strings.CutPrefix(a.typ, "mat"); ok && len(m) >= 1 {
			col = "vec" + m[len(m)-1:]
		}
		for c := range slots(a.typ) {
			slotList = append(slotList, slot{l.locs[a.name] + c, col})
		}
	}
	for _, sl := range slotList {
		loc := sl.loc
		if loc >= len(g.attribs) {
			return errors.New("attribute location out of range")
		}
		a := decl{typ: sl.typ}
		at := &g.attribs[loc]
		kind := kindFloat
		switch a.typ[0] {
		case 'i':
			kind = kindInt
		case 'u':
			kind = kindUint
		}
		vk := at.valueKind
		if vk == kindNorm {
			vk = kindFloat
		}
		if at.enabled && at.integer != (kind != kindFloat) || !at.enabled && g.attrs.WebGL2 && vk != kind {
			return errors.New("an attribute's type is not its input's")
		}
		if at.enabled && kind != kindFloat {
			b := g.buffers[at.buf]
			if b == nil {
				return errors.New("no attribute buffer")
			}
			n, step := instances, gputypes.VertexStepModeInstance
			if at.divisor == 0 {
				if vertices < 0 {
					vertices = vertexCount(indexed, indices, indexFormat, first, count) + g.capturing.padding()
				}
				n, step = vertices, gputypes.VertexStepModeVertex
			}
			buf, err := g.repack(repacked, b, at, n)
			if err != nil {
				return err
			}
			repacked++
			f := gputypes.VertexFormatSint32x4
			if kind == kindUint {
				f = gputypes.VertexFormatUint32x4
			}
			layouts = append(layouts, gputypes.VertexBufferLayout{ArrayStride: 16, StepMode: step,
				Attributes: []gputypes.VertexAttribute{{Format: f, Offset: 0, ShaderLocation: uint32(loc)}}})
			vbs = append(vbs, vertexBuf{buf, 0})
			fmt.Fprintf(&key, "%d:%d:16:%d,", loc, f, step)
			continue
		}
		if at.enabled {
			b := g.buffers[at.buf]
			if b == nil {
				return errors.New("no attribute buffer")
			}
			format, size, ok := vertexFormat(at)
			// The software rasterizer reads the lanes a format lacks as 0,
			// not from (0, 0, 0, 1).
			if !ok || at.divisor > 1 || g.cpu && at.size < lanes(a.typ) || at.divisor == 0 && g.capturing.padding() > 0 {
				n, step := instances, gputypes.VertexStepModeInstance
				if at.divisor == 0 {
					if vertices < 0 {
						vertices = vertexCount(indexed, indices, indexFormat, first, count) + g.capturing.padding()
					}
					n, step = vertices, gputypes.VertexStepModeVertex
				}
				buf, err := g.repack(repacked, b, at, n)
				if err != nil {
					return err
				}
				repacked++
				layouts = append(layouts, gputypes.VertexBufferLayout{ArrayStride: 16, StepMode: step,
					Attributes: []gputypes.VertexAttribute{{Format: gputypes.VertexFormatFloat32x4, Offset: 0, ShaderLocation: uint32(loc)}}})
				vbs = append(vbs, vertexBuf{buf, 0})
				fmt.Fprintf(&key, "%d:%d:16:%d,", loc, gputypes.VertexFormatFloat32x4, step)
				continue
			}
			gb, err := g.gpuBuffer(b)
			if err != nil {
				return err
			}
			stride := at.stride
			if stride == 0 {
				stride = size
			}
			step := gputypes.VertexStepModeVertex
			if at.divisor > 0 {
				step = gputypes.VertexStepModeInstance
			}
			layouts = append(layouts, gputypes.VertexBufferLayout{ArrayStride: uint64(stride), StepMode: step,
				Attributes: []gputypes.VertexAttribute{{Format: format, Offset: 0, ShaderLocation: uint32(loc)}}})
			vbs = append(vbs, vertexBuf{gb, uint64(at.offset)})
			fmt.Fprintf(&key, "%d:%d:%d:%d,", loc, format, stride, step)
			continue
		}
		if !at.constBufAvailable || at.constBufFor != at.value {
			if at.constBuf == nil {
				var err error
				if at.constBuf, err = g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: 16, Usage: wgpu.BufferUsageVertex | wgpu.BufferUsageCopyDst}); err != nil {
					return err
				}
			}
			var data []byte
			for k, f := range at.value {
				bits := math.Float32bits(f)
				if kind != kindFloat {
					bits = at.ivalue[k]
				}
				data = binary.LittleEndian.AppendUint32(data, bits)
			}
			g.dev.Queue().WriteBuffer(at.constBuf, 0, data)
			at.constBufFor, at.constBufAvailable = at.value, kind == kindFloat
		}
		f := map[fmtKind]gputypes.VertexFormat{kindFloat: gputypes.VertexFormatFloat32x4, kindInt: gputypes.VertexFormatSint32x4, kindUint: gputypes.VertexFormatUint32x4}[kind]
		layouts = append(layouts, gputypes.VertexBufferLayout{ArrayStride: 16, StepMode: gputypes.VertexStepModeInstance,
			Attributes: []gputypes.VertexAttribute{{Format: f, Offset: 0, ShaderLocation: uint32(loc)}}})
		vbs = append(vbs, vertexBuf{at.constBuf, 0})
		fmt.Fprintf(&key, "%d:c%d,", loc, f)
	}
	// The textures the samplers read, an incomplete one as none, and those
	// the device cannot filter, which take layouts of their own.
	texs := make([]*texture, len(l.samplers))
	samps := make([]sampling, len(l.samplers))
	var unfilterable uint64
	for i, u := range l.samplers {
		target, kind := samplerInfo(u.typ)
		tx := g.blankTex(target, kind)
		if tx == nil {
			return errors.New("no texture")
		}
		s := tx.sampling
		if u.unit >= 0 && u.unit < len(g.units) {
			id := g.units[u.unit][g.slot(target)]
			// A sampler the program only declares may hold the texture drawn
			// into, as it reads nothing.
			if bt := g.textures[id]; bt != nil && bt.tex != nil {
				bs := bt.sampling
				if so := g.samplerObjs[g.samplerUnits[u.unit]]; so != nil {
					bs = so.sampling
				}
				switch {
				case t.drawsInto(id):
					if u.used {
						return errors.New("a texture drawn into is sampled")
					}
				case g.complete(bt, bs):
					if !readsAs(bt.tf, kind, bs) {
						return errors.New("a sampler reads a texture of another kind")
					}
					tx, s = bt, bs
				}
			}
		}
		if kind == kindFloat && g.unfilterable(tx, s) {
			unfilterable |= 1 << i
		}
		texs[i], samps[i] = tx, s
	}
	v, err := g.variantFor(l, unfilterable)
	if err != nil {
		return err
	}
	depthOn := g.caps[DepthTest] && t.depth != nil && !t.noDepth
	stencilOn := g.stencilOn(t)
	blendOn := g.caps[Blend]
	fmt.Fprintf(&key, "|d%v%d%v|b%v%v%v%v|m%v|c%v%d%d|t%v%v%d|u%x|o", depthOn, g.depthFunc, g.depthMask, blendOn, g.blendSrc, g.blendDst, g.blendEq,
		g.colorMask, g.caps[CullFace], g.cullFace, g.frontFace, t.fbo, t.depth != nil, t.depthFormat, unfilterable)
	if stencilOn {
		fmt.Fprintf(&key, "|s%v", g.stencil)
	}
	for _, c := range t.colors {
		if c == nil {
			key.WriteString("-,")
		} else {
			fmt.Fprintf(&key, "%d,", c.format)
		}
	}
	pipe := l.pipes[key.String()]
	if pipe == nil && g.capturing == nil {
		var mask gputypes.ColorWriteMask
		for i, bit := range [4]gputypes.ColorWriteMask{gputypes.ColorWriteMaskRed, gputypes.ColorWriteMaskGreen, gputypes.ColorWriteMaskBlue, gputypes.ColorWriteMaskAlpha} {
			if g.colorMask[i] {
				mask |= bit
			}
		}
		// A draw buffer the fragment shader writes nothing to keeps what
		// it holds, as do integer ones from blending.
		var targets []gputypes.ColorTargetState
		for i, c := range t.colors {
			if c == nil {
				targets = append(targets, gputypes.ColorTargetState{Format: gputypes.TextureFormatUndefined})
				continue
			}
			ct := gputypes.ColorTargetState{Format: c.format, WriteMask: mask}
			if l.outMask&(1<<i) == 0 {
				ct.WriteMask = 0
			}
			if blendOn && !isInt(c.format) && !isUint(c.format) {
				ct.Blend = &gputypes.BlendState{
					Color: glBlend(g.blendSrc[0], g.blendDst[0], g.blendEq[0]),
					Alpha: glBlend(g.blendSrc[1], g.blendDst[1], g.blendEq[1]),
				}
			}
			targets = append(targets, ct)
		}
		prim := gputypes.PrimitiveState{Topology: topo, FrontFace: gputypes.FrontFaceCCW, CullMode: gputypes.CullModeNone}
		// Drawn upside down, triangles wind the other way.
		if g.frontFace != CW {
			prim.FrontFace = gputypes.FrontFaceCW
		}
		if g.caps[CullFace] {
			switch g.cullFace {
			case Front:
				prim.CullMode = gputypes.CullModeFront
			case Back:
				prim.CullMode = gputypes.CullModeBack
			}
		}
		if topo == gputypes.PrimitiveTopologyTriangleStrip || topo == gputypes.PrimitiveTopologyLineStrip {
			if indexed {
				f := indexFormat
				prim.StripIndexFormat = &f
			}
		}
		fs := v.mod[1]
		if a2c && !SoftwareRasterizer() {
			m, err := g.coverageModule(l, unfilterable)
			if err != nil {
				return err
			}
			if m != nil {
				fs = m
			}
		}
		desc := &wgpu.RenderPipelineDescriptor{Layout: v.pl, Primitive: prim, Multisample: multisample(t),
			Vertex:   wgpu.VertexState{Module: v.mod[0], EntryPoint: "main", Buffers: layouts},
			Fragment: &wgpu.FragmentState{Module: fs, EntryPoint: "main", Targets: targets}}
		if t.depth != nil {
			desc.DepthStencil = &wgpu.DepthStencilState{Format: t.depthFormat, DepthWriteEnabled: depthOn && g.depthMask,
				DepthCompare: gputypes.CompareFunctionAlways, StencilReadMask: 0xFFFFFFFF, StencilWriteMask: 0xFFFFFFFF}
			if depthOn {
				desc.DepthStencil.DepthCompare = compareFn[g.depthFunc]
			}
			if stencilOn {
				g.stencilState(desc.DepthStencil)
			}
		}
		var err error
		pipe, err = g.dev.CreateRenderPipeline(desc)
		if err != nil {
			return err
		}
		l.pipes[key.String()] = pipe
	}

	fragH := [2]float32{0, 1}
	if l.fragHAt >= 0 && l.block[1] != nil {
		binary.LittleEndian.PutUint32(l.block[1].data[l.fragHAt:], math.Float32bits(fragH[0]))
		binary.LittleEndian.PutUint32(l.block[1].data[l.fragHAt+4:], math.Float32bits(fragH[1]))
		l.block[1].dirty = true
	}
	if l.viewAt >= 0 && l.block[0] != nil {
		binary.LittleEndian.PutUint32(l.block[0].data[l.viewAt:], math.Float32bits(float32(max(g.viewport[2], 1))))
		binary.LittleEndian.PutUint32(l.block[0].data[l.viewAt+4:], math.Float32bits(float32(max(g.viewport[3], 1))))
		l.block[0].dirty = true
	}
	var entries []wgpu.BindGroupEntry
	for st := range 2 {
		if b := l.block[st]; b != nil {
			if b.dirty {
				g.dev.Queue().WriteBuffer(b.buf, 0, b.data)
				b.dirty = false
			}
			entries = append(entries, wgpu.BindGroupEntry{Binding: b.binding, Buffer: b.buf, Size: uint64(b.size)})
		}
	}
	entries = append(entries, blockEntries...)
	var split []wgpu.BindGroupEntry
	for i, u := range l.samplers {
		_, kind := samplerInfo(u.typ)
		smp, err := g.samplerFor(samps[i], kind == kindFloat && unfilterable&(1<<i) == 0, kind == kindDepth)
		if err != nil {
			return err
		}
		tl, _ := samplerLayout(u.typ)
		view, err := g.sampleView(texs[i], samps[i], tl.ViewDimension)
		if err != nil {
			return err
		}
		img, sb := u.bindings()
		e := []wgpu.BindGroupEntry{{Binding: img.Binding, TextureView: view}, {Binding: sb.Binding, Sampler: smp}}
		if unfilterable&(1<<i) != 0 {
			split = append(split, e...)
		} else {
			entries = append(entries, e...)
		}
	}
	var bg1 *wgpu.BindGroup
	if v.layout[1] != nil {
		if bg1, err = g.dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: v.layout[1], Entries: split}); err != nil {
			return err
		}
		defer bg1.Release()
	}
	if g.capturing != nil {
		return g.runCapture(l, v, unfilterable, group1(l, unfilterable), key.String(), layouts, vbs, entries, bg1, first, instances)
	}
	bg, err := g.dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: v.layout[0], Entries: entries})
	if err != nil {
		return err
	}
	defer bg.Release()

	enc, err := g.dev.CreateCommandEncoder(nil)
	if err != nil {
		return err
	}
	if !t.fbo && g.fresh {
		save := g.clearColor
		g.clearColor = [4]float32{}
		p, err := g.pass(enc, t, true, true)
		g.clearColor = save
		if err != nil {
			return err
		}
		p.End()
	}
	if !t.fbo {
		g.fresh = false
	}
	p, err := g.pass(enc, t, false, false)
	if err != nil {
		return err
	}
	// GL counts the viewport's y up from the bottom row, which is every
	// image's first, the drawing buffer's too: drawn upside down, as
	// framebuffers are, it is rasterized as Chrome's is, its samples where
	// Chrome's are.
	vx, vy, vw, vh := g.viewport[0], g.viewport[1], g.viewport[2], g.viewport[3]
	p.SetViewport(gputypes.Viewport{X: float32(vx), Y: float32(vy), Width: float32(max(vw, 1)), Height: float32(max(vh, 1)), MinDepth: 0, MaxDepth: 1})
	if g.caps[ScissorTest] {
		r, ok := g.scissorRect(t)
		if !ok {
			p.End()
			g.submit(enc)
			return nil
		}
		p.SetScissorRect(r)
	}
	p.SetPipeline(pipe)
	if stencilOn {
		p.SetStencilReference(g.stencilRef())
	}
	p.SetBindGroup(0, bg, nil)
	if bg1 != nil {
		p.SetBindGroup(1, bg1, nil)
	}
	for i, v := range vbs {
		p.SetVertexBuffer(uint32(i), v.buf, v.offset)
	}
	if indexed {
		n := (uint64(len(indices)) + 3) &^ 3
		if g.idxScratch == nil || g.idxScratchSize < n {
			if g.idxScratch != nil {
				g.idxScratch.Release()
			}
			if g.idxScratch, err = g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: max(n, 4), Usage: wgpu.BufferUsageIndex | wgpu.BufferUsageCopyDst}); err != nil {
				return err
			}
			g.idxScratchSize = max(n, 4)
		}
		data := indices
		if len(data)%4 != 0 {
			data = append(append([]byte(nil), data...), 0, 0)
		}
		g.dev.Queue().WriteBuffer(g.idxScratch, 0, data)
		p.SetIndexBuffer(g.idxScratch, indexFormat, 0)
		p.DrawIndexed(gputypes.DrawIndexedArgs{IndexCount: uint32(count), InstanceCount: uint32(instances)})
	} else {
		p.Draw(gputypes.DrawArgs{VertexCount: uint32(count), InstanceCount: uint32(instances), FirstVertex: uint32(first)})
	}
	if err := p.End(); err != nil {
		return err
	}
	g.submit(enc)
	g.Dirty = g.Dirty || !t.fbo
	g.Stale = g.Stale || !t.fbo
	return nil
}

// readback copies the drawing buffer to the staging buffer and maps it:
// rows of g.stride bytes, top first.
func (g *GL) readback() ([]byte, error) {
	if g.color == nil {
		return make([]byte, int(g.stride)*g.H), nil
	}
	enc, err := g.dev.CreateCommandEncoder(nil)
	if err != nil {
		return nil, err
	}
	if g.fresh {
		t := target{colors: []*colorTarget{g.defaultColor()}, depth: g.depthView, depthFormat: g.depthFmt, noDepth: !g.attrs.Depth, samples: g.samples}
		p, err := g.pass(enc, t, true, true)
		if err != nil {
			return nil, err
		}
		p.End()
		g.submit(enc)
		if enc, err = g.dev.CreateCommandEncoder(nil); err != nil {
			return nil, err
		}
	}
	if err := g.resolve(g.defaultColor()); err != nil {
		return nil, err
	}
	px, err := readTexture(g.dev, enc, g.color, g.staging, g.stride, g.W, g.H)
	if err != nil {
		return nil, err
	}
	row := make([]byte, g.stride)
	for y := range g.H / 2 {
		a, b := px[y*int(g.stride):(y+1)*int(g.stride)], px[(g.H-1-y)*int(g.stride):(g.H-y)*int(g.stride)]
		copy(row, a)
		copy(a, b)
		copy(b, row)
	}
	return px, nil
}

// readTexture runs enc with a copy of the w×h texture t into staging
// appended, and is staging's rows of stride bytes, top first.
func readTexture(dev *wgpu.Device, enc *wgpu.CommandEncoder, t *wgpu.Texture, staging *wgpu.Buffer, stride uint32, w, h int) ([]byte, error) {
	return readTextureAt(dev, enc, t, staging, stride, w, h, 0, 0)
}

// readTextureAt is readTexture of level and layer of t.
func readTextureAt(dev *wgpu.Device, enc *wgpu.CommandEncoder, t *wgpu.Texture, staging *wgpu.Buffer, stride uint32, w, h, level, layer int) ([]byte, error) {
	enc.CopyTextureToBuffer(t, staging, []wgpu.BufferTextureCopy{{
		BufferLayout: wgpu.ImageDataLayout{BytesPerRow: stride, RowsPerImage: uint32(h)},
		TextureBase:  wgpu.ImageCopyTexture{Texture: t, MipLevel: uint32(level), Origin: wgpu.Origin3D{Z: uint32(layer)}},
		Size:         wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1}}})
	cmd, err := enc.Finish()
	if err != nil {
		return nil, err
	}
	if _, err := dev.Queue().Submit(cmd); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	n := uint64(stride) * uint64(h)
	if err := staging.Map(ctx, wgpu.MapModeRead, 0, n); err != nil {
		return nil, err
	}
	r, err := staging.MappedRange(0, n)
	if err != nil {
		staging.Unmap()
		return nil, err
	}
	out := append([]byte(nil), r.Bytes()...)
	staging.Unmap()
	return out, nil
}

// Present copies the drawing buffer into dst, premultiplied RGBA rows of
// stride bytes, if it is Stale, and, unless the context preserves it,
// clears it.
func (g *GL) Present(dst []byte, stride int) error {
	if g.Stale {
		if err := g.Snapshot(dst, stride); err != nil {
			return err
		}
	}
	g.Dirty = false
	if !g.attrs.PreserveDrawingBuffer {
		g.fresh = true
	}
	return nil
}

// Snapshot copies the drawing buffer into dst as Present does, leaving it
// as it is, as a canvas drawn from shows it.
func (g *GL) Snapshot(dst []byte, stride int) error {
	px, err := g.readback()
	if err != nil {
		return err
	}
	g.Unclamped, g.Stale = false, false
	for y := range g.H {
		row := dst[y*stride : y*stride+g.W*4]
		copy(row, px[y*int(g.stride):])
		switch {
		case !g.attrs.Alpha:
			for x := 3; x < len(row); x += 4 {
				row[x] = 255
			}
		case !g.attrs.PremultipliedAlpha:
			for x := 0; x < len(row); x += 4 {
				a := int(row[x+3])
				for k := range 3 {
					row[x+k] = byte((int(row[x+k])*a + 127) / 255)
				}
			}
		case !g.Unclamped:
			for x := 0; x < len(row); x += 4 {
				if a := row[x+3]; row[x] > a || row[x+1] > a || row[x+2] > a {
					g.Unclamped = true
					break
				}
			}
		}
	}
	return nil
}

// ReadPixels is the w×h RGBA rectangle at x, y, bottom row first, as
// readPixels has it.
func (g *GL) ReadPixels(x, y, w, h int, format, typ uint32) []byte {
	if g.readFB != 0 {
		return g.readFramebuffer(x, y, w, h, format, typ)
	}
	if g.defaultRead == None {
		g.fail(InvalidOperation)
		return nil
	}
	if format != RGBA || typ != UnsignedByte {
		g.fail(InvalidOperation)
		return nil
	}
	out := make([]byte, max(w, 0)*max(h, 0)*4)
	px, err := g.readback()
	if err != nil {
		return out
	}
	for r := range h {
		sy := g.H - 1 - (y + r)
		if sy < 0 || sy >= g.H {
			continue
		}
		for c := range w {
			sx := x + c
			if sx < 0 || sx >= g.W {
				continue
			}
			copy(out[(r*w+c)*4:(r*w+c)*4+4], px[sy*int(g.stride)+sx*4:])
		}
	}
	return out
}

// lanes is how many components an attribute of GLSL type typ has, 0 for a
// matrix.
func lanes(typ string) int {
	switch typ {
	case "float":
		return 1
	case "vec2":
		return 2
	case "vec3":
		return 3
	case "vec4":
		return 4
	}
	return 0
}

// vertexCount is how many vertices a draw reads: up to the largest of its
// indices, or the last of count from first.
func vertexCount(indexed bool, indices []byte, f gputypes.IndexFormat, first, count int) int {
	if !indexed {
		return first + count
	}
	n := 0
	if f == gputypes.IndexFormatUint32 {
		for i := 0; i+4 <= len(indices); i += 4 {
			n = max(n, int(binary.LittleEndian.Uint32(indices[i:]))+1)
		}
		return n
	}
	for i := 0; i+2 <= len(indices); i += 2 {
		n = max(n, int(binary.LittleEndian.Uint16(indices[i:]))+1)
	}
	return n
}

// repack converts the first n elements of attribute at, read from b, to
// four floats each, the lanes its size lacks from (0, 0, 0, 1), as GL
// fills them, into scratch vertex buffer slot of the draw. Element i of
// one with a divisor is the source's i/divisor.
func (g *GL) repack(slot int, b *buffer, at *attrib, n int) (*wgpu.Buffer, error) {
	esize := map[uint32]int{Float: 4, UnsignedByte: 1, Byte: 1, UnsignedShort: 2, Short: 2, Int: 4, UnsignedInt: 4, HalfFloat: 2,
		UnsignedInt2101010Rev: 1, Int2101010Rev: 1}[at.typ]
	if esize == 0 {
		return nil, errors.New("unsupported attribute")
	}
	stride := at.stride
	if stride == 0 {
		stride = esize * at.size
	}
	n = max(n, 1)
	data := g.repacked[:0]
	for i := range n {
		k := i
		if at.divisor > 1 {
			k = i / at.divisor
		}
		off := at.offset + k*stride
		if off < 0 || off+esize*at.size > len(b.data) {
			if i < n-g.capturing.padding() {
				return nil, errors.New("attribute out of range")
			}
			data = append(data, make([]byte, 16)...)
			continue
		}
		v := [4]float32{0, 0, 0, 1}
		iv := [4]uint32{0, 0, 0, 1}
		if at.integer {
			for c := range at.size {
				p := b.data[off+c*esize:]
				switch at.typ {
				case UnsignedByte:
					iv[c] = uint32(p[0])
				case Byte:
					iv[c] = uint32(int32(int8(p[0])))
				case UnsignedShort:
					iv[c] = uint32(binary.LittleEndian.Uint16(p))
				case Short:
					iv[c] = uint32(int32(int16(binary.LittleEndian.Uint16(p))))
				default:
					iv[c] = binary.LittleEndian.Uint32(p)
				}
			}
			for _, x := range iv {
				data = binary.LittleEndian.AppendUint32(data, x)
			}
			continue
		}
		if at.typ == UnsignedInt2101010Rev || at.typ == Int2101010Rev {
			w := binary.LittleEndian.Uint32(b.data[off:])
			for c := range 4 {
				bitsN := uint32(10)
				if c == 3 {
					bitsN = 2
				}
				raw := w >> (10 * c) & (1<<bitsN - 1)
				f := float32(raw)
				if at.typ == Int2101010Rev {
					sh := 32 - bitsN
					f = float32(int32(raw<<sh) >> sh)
				}
				if at.normalized {
					m := float32(uint32(1)<<bitsN - 1)
					if at.typ == Int2101010Rev {
						m = float32(uint32(1)<<(bitsN-1) - 1)
						f = max(f/m, -1)
					} else {
						f /= m
					}
				}
				v[c] = f
			}
			for _, f := range v {
				data = binary.LittleEndian.AppendUint32(data, math.Float32bits(f))
			}
			continue
		}
		for c := range at.size {
			p := b.data[off+c*esize:]
			switch at.typ {
			case Int:
				v[c] = float32(int32(binary.LittleEndian.Uint32(p)))
				if at.normalized {
					v[c] = max(float32(float64(v[c])/2147483647), -1)
				}
			case UnsignedInt:
				v[c] = float32(binary.LittleEndian.Uint32(p))
				if at.normalized {
					v[c] = float32(float64(binary.LittleEndian.Uint32(p)) / 4294967295)
				}
			case HalfFloat:
				v[c] = halfToFloat(binary.LittleEndian.Uint16(p))
			case Float:
				v[c] = math.Float32frombits(binary.LittleEndian.Uint32(p))
			case UnsignedByte:
				v[c] = float32(p[0])
				if at.normalized {
					v[c] /= 255
				}
			case Byte:
				v[c] = float32(int8(p[0]))
				if at.normalized {
					v[c] = max(v[c]/127, -1)
				}
			case UnsignedShort:
				v[c] = float32(binary.LittleEndian.Uint16(p))
				if at.normalized {
					v[c] /= 65535
				}
			case Short:
				v[c] = float32(int16(binary.LittleEndian.Uint16(p)))
				if at.normalized {
					v[c] = max(v[c]/32767, -1)
				}
			}
		}
		for _, f := range v {
			data = binary.LittleEndian.AppendUint32(data, math.Float32bits(f))
		}
	}
	g.repacked = data
	for len(g.vtxScratch) <= slot {
		g.vtxScratch = append(g.vtxScratch, scratchBuffer{})
	}
	s := &g.vtxScratch[slot]
	if s.buf == nil || s.size < len(data) {
		if s.buf != nil {
			s.buf.Release()
		}
		buf, err := g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: uint64(len(data)), Usage: wgpu.BufferUsageVertex | wgpu.BufferUsageCopyDst})
		if err != nil {
			return nil, err
		}
		*s = scratchBuffer{buf, len(data)}
	}
	g.dev.Queue().WriteBuffer(s.buf, 0, data)
	return s.buf, nil
}

package gpu

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/naga/ir"
	"github.com/gogpu/wgpu"
)

// storageFormats are the formats of WebGPU's storage textures, as layout
// 'auto' binds them.
var storageFormats = map[ir.StorageFormat]gputypes.TextureFormat{
	ir.StorageFormatRgba8Unorm: gputypes.TextureFormatRGBA8Unorm, ir.StorageFormatRgba8Snorm: gputypes.TextureFormatRGBA8Snorm,
	ir.StorageFormatRgba8Uint: gputypes.TextureFormatRGBA8Uint, ir.StorageFormatRgba8Sint: gputypes.TextureFormatRGBA8Sint,
	ir.StorageFormatBgra8Unorm: gputypes.TextureFormatBGRA8Unorm,
	ir.StorageFormatRgba16Uint: gputypes.TextureFormatRGBA16Uint, ir.StorageFormatRgba16Sint: gputypes.TextureFormatRGBA16Sint,
	ir.StorageFormatRgba16Float: gputypes.TextureFormatRGBA16Float,
	ir.StorageFormatR32Uint:     gputypes.TextureFormatR32Uint, ir.StorageFormatR32Sint: gputypes.TextureFormatR32Sint,
	ir.StorageFormatR32Float: gputypes.TextureFormatR32Float,
	ir.StorageFormatRg32Uint: gputypes.TextureFormatRG32Uint, ir.StorageFormatRg32Sint: gputypes.TextureFormatRG32Sint,
	ir.StorageFormatRg32Float:  gputypes.TextureFormatRG32Float,
	ir.StorageFormatRgba32Uint: gputypes.TextureFormatRGBA32Uint, ir.StorageFormatRgba32Sint: gputypes.TextureFormatRGBA32Sint,
	ir.StorageFormatRgba32Float: gputypes.TextureFormatRGBA32Float,
}

// maxQueries is the most queries a query set has.
const maxQueries = 4096

// querySet is a GPUQuerySet: of timestamps, which the device takes in set
// or, where it cannot, passes write to stamps as they are recorded; or of
// occlusion queries, both nil, which wgpu does not run, so that each
// resolves as one sample drawn.
type querySet struct {
	set    *wgpu.QuerySet
	stamps *wgpu.Buffer
	count  uint32
}

// timesPasses reports whether the device times passes itself, in
// nanoseconds. Pages have 'timestamp-query' either way, as Chrome offers
// it on every backend.
func (g *WebGPU) timesPasses() bool {
	return g.dev.Features().Contains(gputypes.FeatureTimestampQuery) && g.dev.Queue().GetTimestampPeriod() == 1
}

// CreateQuerySet makes a query set of count queries of type typ.
func (g *WebGPU) CreateQuerySet(typ string, count uint32) (uint32, error) {
	if count > maxQueries {
		return 0, fmt.Errorf("webgpu: a query set has at most %d queries", maxQueries)
	}
	switch typ {
	case "timestamp":
		if !g.timesPasses() {
			b, err := g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: uint64(max(count, 1)) * 8, Usage: wgpu.BufferUsageCopySrc | wgpu.BufferUsageCopyDst})
			if err != nil {
				return 0, err
			}
			return g.add(&querySet{stamps: b, count: count}), nil
		}
		s, err := g.dev.CreateQuerySet(&wgpu.QuerySetDescriptor{Type: wgpu.QueryTypeTimestamp, Count: count})
		if err != nil {
			return 0, err
		}
		return g.add(&querySet{set: s, count: count}), nil
	case "occlusion":
		if g.drawn == nil {
			b, err := g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: maxQueries * 8, Usage: wgpu.BufferUsageCopySrc | wgpu.BufferUsageCopyDst})
			if err != nil {
				return 0, err
			}
			ones := make([]byte, maxQueries*8)
			for i := 0; i < len(ones); i += 8 {
				binary.LittleEndian.PutUint64(ones[i:], 1)
			}
			if err := g.dev.Queue().WriteBuffer(b, 0, ones); err != nil {
				b.Release()
				return 0, err
			}
			g.drawn = b
		}
		return g.add(&querySet{count: count}), nil
	}
	return 0, fmt.Errorf("webgpu: no query type %q", typ)
}

// passTimes is the query set a pass's timestampWrites tw name: set, one
// the device times, or stamped, one it cannot, whose query for the pass's
// beginning it stamps now.
func (g *WebGPU) passTimes(tw *timestampWrites) (set *wgpu.QuerySet, stamped *querySet, err error) {
	if tw == nil {
		return nil, nil, nil
	}
	q, err := get[*querySet](g, tw.QuerySet)
	if err != nil {
		return nil, nil, err
	}
	switch {
	case q.set != nil:
		return q.set, nil, nil
	case q.stamps != nil:
		return nil, q, g.stamp(q, tw.BeginningOfPassWriteIndex)
	}
	return nil, nil, errors.New("webgpu: timestampWrites take a query set of type 'timestamp'")
}

// passEnds stamps the query for the end of a pass that wrote to query set
// q, if the device cannot time it.
func (g *WebGPU) passEnds(q *querySet, tw *timestampWrites) error {
	if q == nil {
		return nil
	}
	return g.stamp(q, tw.EndOfPassWriteIndex)
}

// stamp writes the time now as query i of q: from when the page's WebGPU
// began, in nanoseconds, its low 16 bits cleared as Dawn quantizes
// timestamps for Chrome. The queue writes it before the commands it
// submits next, which resolve it.
func (g *WebGPU) stamp(q *querySet, i *uint32) error {
	if i == nil || *i >= q.count {
		return nil
	}
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(time.Since(g.epoch).Nanoseconds())&^0xffff)
	return g.dev.Queue().WriteBuffer(q.stamps, uint64(*i)*8, b[:])
}

// resolve resolves queries a[1] on of query set a[0], a[2] of them, into
// buffer a[3] at offset a[4].
func (g *WebGPU) resolve(enc *wgpu.CommandEncoder, a []uint64) error {
	if len(a) != 5 {
		return nil
	}
	q, err := get[*querySet](g, uint32(a[0]))
	if err != nil {
		return err
	}
	dst, err := get[*wgpu.Buffer](g, uint32(a[3]))
	if err != nil {
		return err
	}
	first, count := uint32(a[1]), uint32(a[2])
	if uint64(first)+uint64(count) > uint64(q.count) {
		return errors.New("webgpu: resolveQuerySet reads past the end of the query set")
	}
	switch {
	case q.set != nil:
		enc.ResolveQuerySet(q.set, first, count, dst, a[4])
	case q.stamps != nil:
		enc.CopyBufferToBuffer(q.stamps, uint64(first)*8, dst, a[4], uint64(count)*8)
	default:
		enc.CopyBufferToBuffer(g.drawn, 0, dst, a[4], uint64(count)*8)
	}
	return nil
}

func (g *WebGPU) computePass(enc *wgpu.CommandEncoder, c command) error {
	desc := &wgpu.ComputePassDescriptor{}
	set, stamped, err := g.passTimes(c.TimestampWrites)
	if err != nil {
		return err
	}
	if tw := c.TimestampWrites; set != nil {
		desc.TimestampWrites = &wgpu.ComputePassTimestampWrites{QuerySet: set, BeginningOfPassWriteIndex: tw.BeginningOfPassWriteIndex,
			EndOfPassWriteIndex: tw.EndOfPassWriteIndex}
	}
	p, err := enc.BeginComputePass(desc)
	if err != nil {
		return err
	}
	for _, cmd := range c.Cmds {
		if err := g.computeCommand(p, cmd); err != nil {
			p.End()
			return err
		}
	}
	if err := p.End(); err != nil {
		return err
	}
	return g.passEnds(stamped, c.TimestampWrites)
}

func (g *WebGPU) computeCommand(p *wgpu.ComputePassEncoder, cmd args) error {
	switch name := cmd.name(); name {
	case "setPipeline":
		cp, err := get[*pipeline](g, cmd.u(1))
		if err != nil {
			return err
		}
		if cp.compute == nil {
			return fmt.Errorf("webgpu: %d is a render pipeline", cmd.u(1))
		}
		p.SetPipeline(cp.compute)
	case "setBindGroup":
		bg, offs, err := g.bindGroup(cmd)
		if err != nil {
			return err
		}
		p.SetBindGroup(cmd.u(1), bg, offs)
	case "dispatchWorkgroups":
		p.Dispatch(cmd.u(1), cmd.u(2), cmd.u(3))
	case "dispatchWorkgroupsIndirect":
		b, err := get[*wgpu.Buffer](g, cmd.u(1))
		if err != nil {
			return err
		}
		p.DispatchIndirect(b, uint64(cmd.num(2)))
	default:
		return fmt.Errorf("webgpu: %s is not supported yet", name)
	}
	return nil
}

func (g *WebGPU) texelTexture(c *texelCopy, dst bool) (wgpu.ImageCopyTexture, error) {
	t, err := get[*gpuTexture](g, c.Texture)
	if err != nil {
		return wgpu.ImageCopyTexture{}, err
	}
	if dst && t.canvas != nil {
		t.canvas.Dirty = true
	}
	ict := wgpu.ImageCopyTexture{Texture: t.t, MipLevel: c.MipLevel, Origin: wgpu.Origin3D{X: c.Origin[0], Y: c.Origin[1], Z: c.Origin[2]},
		Aspect: gputypes.TextureAspectAll}
	if c.Aspect != "" {
		ict.Aspect = enumOf[gputypes.TextureAspect](c.Aspect)
	}
	return ict, nil
}

func (g *WebGPU) copy(enc *wgpu.CommandEncoder, c command) error {
	if c.Src == nil || c.Dst == nil {
		return fmt.Errorf("webgpu: %s takes a source and a destination", c.Op)
	}
	size := wgpu.Extent3D{Width: c.Size[0], Height: c.Size[1], DepthOrArrayLayers: c.Size[2]}
	layout := func(b *texelCopy) wgpu.ImageDataLayout {
		return wgpu.ImageDataLayout{Offset: b.Offset, BytesPerRow: b.BytesPerRow, RowsPerImage: b.RowsPerImage}
	}
	switch c.Op {
	case "copyBufferToTexture":
		b, err := get[*wgpu.Buffer](g, c.Src.Buffer)
		if err != nil {
			return err
		}
		t, err := g.texelTexture(c.Dst, true)
		if err != nil {
			return err
		}
		enc.CopyBufferToTexture(b, t.Texture, []wgpu.BufferTextureCopy{{BufferLayout: layout(c.Src), TextureBase: t, Size: size}})
	case "copyTextureToBuffer":
		t, err := g.texelTexture(c.Src, false)
		if err != nil {
			return err
		}
		b, err := get[*wgpu.Buffer](g, c.Dst.Buffer)
		if err != nil {
			return err
		}
		enc.CopyTextureToBuffer(t.Texture, b, []wgpu.BufferTextureCopy{{BufferLayout: layout(c.Dst), TextureBase: t, Size: size}})
	default:
		src, err := g.texelTexture(c.Src, false)
		if err != nil {
			return err
		}
		dst, err := g.texelTexture(c.Dst, true)
		if err != nil {
			return err
		}
		enc.CopyTextureToTexture(src.Texture, dst.Texture, []wgpu.TextureCopy{{Source: src, Destination: dst, Size: size}})
	}
	return nil
}

// CreateRenderBundle records a render bundle of desc, the JSON of its
// GPURenderBundleEncoderDescriptor and of the commands its encoder had.
func (g *WebGPU) CreateRenderBundle(desc string) (uint32, error) {
	var d struct {
		ColorFormats                   []string
		DepthStencilFormat             string
		SampleCount                    uint32
		DepthReadOnly, StencilReadOnly bool
		Cmds                           []args
	}
	if err := json.Unmarshal([]byte(desc), &d); err != nil {
		return 0, err
	}
	bd := &wgpu.RenderBundleEncoderDescriptor{SampleCount: max(d.SampleCount, 1), DepthReadOnly: d.DepthReadOnly,
		StencilReadOnly: d.StencilReadOnly}
	for _, f := range d.ColorFormats {
		bd.ColorFormats = append(bd.ColorFormats, enumOf[gputypes.TextureFormat](f))
	}
	if d.DepthStencilFormat != "" {
		bd.DepthStencilFormat = enumOf[gputypes.TextureFormat](d.DepthStencilFormat)
	}
	e, err := g.dev.CreateRenderBundleEncoder(bd)
	if err != nil {
		return 0, err
	}
	for _, cmd := range d.Cmds {
		if err := g.drawCommand(e, cmd); err != nil {
			return 0, err
		}
	}
	b, err := e.Finish(nil)
	if err != nil {
		return 0, err
	}
	return g.add(b), nil
}

// CopyExternal writes the w×h pixels at sx, sy of pix, sw×sh RGBA rows of
// stride bytes, premultiplied if premul, into mip level mip of texture id
// at origin, as copyExternalImageToTexture copies an image: flipped if
// flipY, premultiplied if toPremul, in the texture's format.
func (g *WebGPU) CopyExternal(id, mip uint32, origin [3]uint32, pix []byte, stride, sw, sh int, premul bool, sx, sy, w, h int, flipY, toPremul bool) error {
	t, err := get[*gpuTexture](g, id)
	if err != nil {
		return err
	}
	if sx < 0 || sy < 0 || w < 0 || h < 0 || sx+w > sw || sy+h > sh || len(pix) < (sh-1)*stride+sw*4 {
		return errors.New("webgpu: copyExternalImageToTexture copies past the edge of its source")
	}
	if w == 0 || h == 0 {
		return nil
	}
	var size int
	switch t.format {
	case gputypes.TextureFormatR8Unorm:
		size = 1
	case gputypes.TextureFormatRG8Unorm, gputypes.TextureFormatR16Float:
		size = 2
	case gputypes.TextureFormatRGBA8Unorm, gputypes.TextureFormatRGBA8UnormSrgb, gputypes.TextureFormatBGRA8Unorm,
		gputypes.TextureFormatBGRA8UnormSrgb, gputypes.TextureFormatRG16Float, gputypes.TextureFormatR32Float, gputypes.TextureFormatRGB10A2Unorm:
		size = 4
	case gputypes.TextureFormatRGBA16Float, gputypes.TextureFormatRG32Float:
		size = 8
	case gputypes.TextureFormatRGBA32Float:
		size = 16
	default:
		return fmt.Errorf("webgpu: copyExternalImageToTexture into %v is not supported", t.format)
	}
	out := make([]byte, w*h*size)
	for y := range h {
		sr := sy + y
		if flipY {
			sr = sy + h - 1 - y
		}
		row := pix[sr*stride+sx*4:]
		dst := out[y*w*size:]
		for x := range w {
			c := [4]uint8(row[x*4 : x*4+4])
			switch a := uint32(c[3]); {
			case premul && !toPremul && a > 0:
				for i := range 3 {
					c[i] = uint8(min((uint32(c[i])*255+a/2)/a, 255))
				}
			case !premul && toPremul:
				for i := range 3 {
					c[i] = uint8((uint32(c[i])*a + 127) / 255)
				}
			}
			f := [4]float32{float32(c[0]) / 255, float32(c[1]) / 255, float32(c[2]) / 255, float32(c[3]) / 255}
			d := dst[x*size:]
			switch t.format {
			case gputypes.TextureFormatR8Unorm:
				d[0] = c[0]
			case gputypes.TextureFormatRG8Unorm:
				d[0], d[1] = c[0], c[1]
			case gputypes.TextureFormatRGBA8Unorm, gputypes.TextureFormatRGBA8UnormSrgb:
				copy(d, c[:])
			case gputypes.TextureFormatBGRA8Unorm, gputypes.TextureFormatBGRA8UnormSrgb:
				d[0], d[1], d[2], d[3] = c[2], c[1], c[0], c[3]
			case gputypes.TextureFormatRGB10A2Unorm:
				ten := func(v uint8) uint32 { return (uint32(v)*1023 + 127) / 255 }
				binary.LittleEndian.PutUint32(d, ten(c[0])|ten(c[1])<<10|ten(c[2])<<20|(uint32(c[3])*3+127)/255<<30)
			case gputypes.TextureFormatR16Float, gputypes.TextureFormatRG16Float, gputypes.TextureFormatRGBA16Float:
				for i := range size / 2 {
					binary.LittleEndian.PutUint16(d[i*2:], floatToHalf(f[i]))
				}
			default:
				for i := range size / 4 {
					binary.LittleEndian.PutUint32(d[i*4:], math.Float32bits(f[i]))
				}
			}
		}
	}
	if err := g.cleared(t); err != nil {
		return err
	}
	return g.dev.Queue().WriteTexture(&wgpu.ImageCopyTexture{Texture: t.t, MipLevel: mip, Origin: wgpu.Origin3D{X: origin[0], Y: origin[1], Z: origin[2]}},
		out, &wgpu.ImageDataLayout{BytesPerRow: uint32(w * size), RowsPerImage: uint32(h)}, &wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1})
}

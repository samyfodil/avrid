package gpu

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/gogpu/wgpu"
)

const triangleWGSL = `
struct U { color: vec4f }
@group(0) @binding(0) var<uniform> u: U;
@vertex fn vs(@location(0) p: vec2f) -> @builtin(position) vec4f { return vec4f(p, 0.0, 1.0); }
@fragment fn fs() -> @location(0) vec4f { return u.color; }
`

func TestWebGPUTriangle(t *testing.T) {
	g, err := NewWebGPU()
	if err != nil {
		t.Skip(err)
	}
	defer g.Close()
	mod, err := g.CreateShaderModule(triangleWGSL)
	if err != nil {
		t.Fatal(err)
	}
	vb, err := g.CreateBuffer(24, 0x20)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.WriteBuffer(vb, 0, f32bytes(-1, -1, 1, -1, -1, 1)); err != nil {
		t.Fatal(err)
	}
	ub, err := g.CreateBuffer(16, 0x40)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.WriteBuffer(ub, 0, f32bytes(0, 1, 0, 1)); err != nil {
		t.Fatal(err)
	}
	pipe, err := g.CreateRenderPipeline(fmt.Sprintf(`{"layout":"auto","vertex":{"module":%d,"buffers":[{"arrayStride":8,
		"attributes":[{"format":"float32x2","offset":0,"shaderLocation":0}]}]},
		"fragment":{"module":%d,"targets":[{"format":"bgra8unorm"}]}}`, mod, mod))
	if err != nil {
		t.Fatal(err)
	}
	bgl, err := g.BindGroupLayout(pipe, 0)
	if err != nil {
		t.Fatal(err)
	}
	bg, err := g.CreateBindGroup(fmt.Sprintf(`{"layout":%d,"entries":[{"binding":0,"buffer":%d}]}`, bgl, ub))
	if err != nil {
		t.Fatal(err)
	}
	c := g.Configure("bgra8unorm", 0x10, false)
	tex, err := c.Current(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	view, err := g.CreateView(tex, "")
	if err != nil {
		t.Fatal(err)
	}
	cmds := fmt.Sprintf(`[{"op":"pass","color":[{"view":%d,"clearValue":[1,0,0,1],"loadOp":"clear","storeOp":"store"}],
		"cmds":[["setPipeline",%d],["setBindGroup",0,%d],["setVertexBuffer",0,%d,0],["draw",3,1,0,0]]}]`, view, pipe, bg, vb)
	if err := g.Submit([]string{cmds}); err != nil {
		t.Fatal(err)
	}
	if !c.Dirty {
		t.Fatal("canvas not dirty after a pass drew on it")
	}
	dst := make([]byte, 8*8*4)
	if err := c.Present(dst, 8*4); err != nil {
		t.Fatal(err)
	}
	px := func(x, y int) []byte { return dst[(y*8+x)*4 : (y*8+x)*4+4] }
	// The triangle covers the bottom-left half; y runs down.
	if got := px(0, 7); fmt.Sprint(got) != "[0 255 0 255]" {
		t.Errorf("bottom left = %v, want green", got)
	}
	if got := px(7, 0); fmt.Sprint(got) != "[255 0 0 255]" {
		t.Errorf("top right = %v, want red", got)
	}
	t.Log(Backend)
}

func f32bytes(fs ...float32) []byte {
	out := make([]byte, 0, len(fs)*4)
	for _, f := range fs {
		out = binary.LittleEndian.AppendUint32(out, math.Float32bits(f))
	}
	return out
}

// TestWebGPUStampedTimestamps times a compute pass and an empty render
// pass with a timestamp query set of a device that cannot take them: each
// pass stamps its beginning and end as it is recorded, quantized as Dawn
// does, and resolveQuerySet copies them out in order.
func TestWebGPUStampedTimestamps(t *testing.T) {
	g, err := NewWebGPU()
	if err != nil {
		t.Skip(err)
	}
	defer g.Close()
	b, err := g.dev.CreateBuffer(&wgpu.BufferDescriptor{Size: 32, Usage: wgpu.BufferUsageCopySrc | wgpu.BufferUsageCopyDst})
	if err != nil {
		t.Fatal(err)
	}
	qs := g.add(&querySet{stamps: b, count: 4})
	dst, err := g.CreateBuffer(32, 0x200|0x4)
	if err != nil {
		t.Fatal(err)
	}
	out, err := g.CreateBuffer(32, 0x1|0x8)
	if err != nil {
		t.Fatal(err)
	}
	c := g.Configure("bgra8unorm", 0x10, false)
	tex, err := c.Current(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	view, err := g.CreateView(tex, "")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Microsecond)
	if err := g.Submit([]string{fmt.Sprintf(`[
		{"Op":"compute","TimestampWrites":{"QuerySet":%[1]d,"BeginningOfPassWriteIndex":0,"EndOfPassWriteIndex":1},"Cmds":[]},
		{"Op":"pass","Color":[{"View":%[3]d,"LoadOp":"clear","StoreOp":"store"}],
			"TimestampWrites":{"QuerySet":%[1]d,"BeginningOfPassWriteIndex":2,"EndOfPassWriteIndex":3},"Cmds":[]},
		{"Op":"resolveQuerySet","Args":[%[1]d,0,4,%[2]d,0]},
		{"Op":"copyBufferToBuffer","Args":[%[2]d,0,%[4]d,0,32]}]`, qs, dst, view, out)}); err != nil {
		t.Fatal(err)
	}
	got, err := g.ReadBuffer(out, 0, 32)
	if err != nil {
		t.Fatal(err)
	}
	var last uint64
	for i := range 4 {
		v := binary.LittleEndian.Uint64(got[8*i:])
		if v == 0 || v&0xffff != 0 || v < last {
			t.Fatalf("timestamp %d is %#x after %#x", i, v, last)
		}
		last = v
	}
}

// TestWebGPUWriteAfterClear writes a texture made zero by a clear pass, a
// render attachment, as three.js fills its textures, and reads it back.
func TestWebGPUWriteAfterClear(t *testing.T) {
	g, err := NewWebGPU()
	if err != nil {
		t.Skip(err)
	}
	defer g.Close()
	t.Log(g.Backend)
	tex, err := g.CreateTexture(`{"format":"rgba8unorm","size":[64,64,1],"mipLevelCount":3,"usage":23}`)
	if err != nil {
		t.Fatal(err)
	}
	want := make([]byte, 64*64*4)
	for i := range want {
		want[i] = byte(i*7 + 1)
	}
	if err := g.WriteTexture(tex, 0, [3]uint32{}, want, 0, 256, 64, [3]uint32{64, 64, 1}); err != nil {
		t.Fatal(err)
	}
	out, err := g.CreateBuffer(uint64(len(want)), 0x1|0x8)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Submit([]string{fmt.Sprintf(`[{"Op":"copyTextureToBuffer","Src":{"Texture":%d},
		"Dst":{"Buffer":%d,"BytesPerRow":256,"RowsPerImage":64},"Size":[64,64,1]}]`, tex, out)}); err != nil {
		t.Fatal(err)
	}
	got, err := g.ReadBuffer(out, 0, uint64(len(want)))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("read back %v, want %v", got[:16], want[:16])
	}
}

package gpu

import (
	"encoding/binary"
	"fmt"
	"math"
	"testing"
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

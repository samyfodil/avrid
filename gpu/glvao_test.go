package gpu

import (
	"encoding/binary"
	"testing"
)

// TestVertexArrays checks that each vertex array object keeps its
// attributes' arrays and its element buffer, and the MAX blend.
func TestVertexArrays(t *testing.T) {
	g, err := New(4, 4, Attributes{Alpha: true})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	p := linkTest(t, g, `attribute vec2 pos; attribute vec3 col; varying vec3 c; void main() { c = col; gl_Position = vec4(pos, 0.0, 1.0); }`,
		`precision mediump float; varying vec3 c; void main() { gl_FragColor = vec4(c, 1.0); }`)
	pos, col := g.AttribLocation(p, "pos"), g.AttribLocation(p, "col")
	vao := func(r, gr, b float32) uint32 {
		v := g.CreateVertexArray()
		g.BindVertexArray(v)
		buf := g.CreateBuffer()
		g.BindBuffer(ArrayBuffer, buf)
		g.BufferData(ArrayBuffer, floats(-1, -1, r, gr, b, 3, -1, r, gr, b, -1, 3, r, gr, b), 0)
		g.EnableVertexAttrib(pos, true)
		g.EnableVertexAttrib(col, true)
		g.VertexAttribPointer(pos, 2, Float, false, 20, 0)
		g.VertexAttribPointer(col, 3, Float, false, 20, 8)
		idx := g.CreateBuffer()
		g.BindBuffer(ElementArrayBuffer, idx)
		var ix []byte
		for _, i := range []uint16{0, 1, 2} {
			ix = binary.LittleEndian.AppendUint16(ix, i)
		}
		g.BufferData(ElementArrayBuffer, ix, 0)
		return v
	}
	red, blue := vao(1, 0, 0), vao(0, 0, 1)
	g.BindVertexArray(0)
	draw := func(v uint32) []byte {
		t.Helper()
		g.BindVertexArray(v)
		g.Draw(Triangles, 0, 3, true, UnsignedShort, 1)
		if e := g.Error(); e != NoError {
			t.Fatalf("draw: error %#x", e)
		}
		return g.ReadPixels(1, 1, 1, 1, RGBA, UnsignedByte)
	}
	if c := draw(red); c[0] != 255 || c[2] != 0 {
		t.Errorf("red vertex array drew %v", c)
	}
	if c := draw(blue); c[2] != 255 || c[0] != 0 {
		t.Errorf("blue vertex array drew %v", c)
	}
	g.BindVertexArray(0)
	g.Draw(Triangles, 0, 3, true, UnsignedShort, 1)
	if e := g.Error(); e != InvalidOperation {
		t.Errorf("drawing the default vertex array, with no element buffer: error %#x", e)
	}
	g.ClearColor(0.5, 0.5, 0.5, 1)
	g.Clear(ColorBufferBit)
	g.Enable(Blend, true)
	g.BlendEquation(Max, Max)
	if c := draw(red); c[0] != 255 || c[1] < 127 || c[1] > 128 || c[2] < 127 || c[2] > 128 {
		t.Errorf("MAX blend of red over grey drew %v, want 255,128,128", c)
	}
}

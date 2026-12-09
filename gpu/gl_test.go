package gpu

import (
	"encoding/binary"
	"image"
	"image/png"
	"math"
	"os"
	"testing"
	"time"
)

func floats(v ...float32) []byte {
	b := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(f))
	}
	return b
}

func linkTest(t *testing.T, g *GL, vs, fs string) uint32 {
	t.Helper()
	v, f := g.CreateShader(VertexShader), g.CreateShader(FragmentShader)
	g.ShaderSource(v, vs)
	g.ShaderSource(f, fs)
	g.CompileShader(v)
	g.CompileShader(f)
	p := g.CreateProgram()
	g.AttachShader(p, v)
	g.AttachShader(p, f)
	g.LinkProgram(p)
	if ok, log, _ := g.Program(p); !ok {
		t.Fatalf("link: %s", log)
	}
	g.UseProgram(p)
	return p
}

func TestTriangle(t *testing.T) {
	g, err := New(32, 32, Attributes{Alpha: true, Depth: true, PremultipliedAlpha: true})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	p := linkTest(t, g, `attribute vec2 pos; attribute vec3 col; varying vec3 v; uniform float s;
void main() { v = col; gl_Position = vec4(pos * s, 0.0, 1.0); }`,
		`precision mediump float; varying vec3 v; void main() { gl_FragColor = vec4(v, 1.0); }`)
	b := g.CreateBuffer()
	g.BindBuffer(ArrayBuffer, b)
	g.BufferData(ArrayBuffer, floats(0, 1, 1, 0, 0, -1, -1, 0, 1, 0, 1, -1, 0, 0, 1), 0)
	pos, col := g.AttribLocation(p, "pos"), g.AttribLocation(p, "col")
	g.EnableVertexAttrib(pos, true)
	g.EnableVertexAttrib(col, true)
	g.VertexAttribPointer(pos, 2, Float, false, 20, 0)
	g.VertexAttribPointer(col, 3, Float, false, 20, 8)
	i, e, ok := g.UniformLocation(p, "s")
	if !ok {
		t.Fatal("no uniform s")
	}
	g.Uniform(p, i, e, []float32{0.9}, nil, false)
	g.ClearColor(0, 0, 0, 1)
	g.Clear(ColorBufferBit)
	g.Draw(Triangles, 0, 3, false, 0, 1)
	if e := g.Error(); e != NoError {
		t.Fatalf("error %#x", e)
	}
	px := g.ReadPixels(0, 0, 32, 32)
	at := func(x, y int) []byte { return px[(y*32+x)*4:][:4] }
	// The apex is red and at the top: row 31 of readPixels.
	t.Log("near apex", at(16, 28), "bottom left", at(4, 2), "outside", at(1, 30))
	if c := at(16, 28); c[0] < 150 || c[2] > 100 {
		t.Errorf("apex %v not red", c)
	}
	if c := at(1, 30); c[0]+c[1]+c[2] != 0 || c[3] != 255 {
		t.Errorf("outside %v not the clear color", c)
	}
}

func TestCobe(t *testing.T) {
	vs, err := os.ReadFile("testdata/cobe.vert")
	if err != nil {
		t.Fatal(err)
	}
	fs, err := os.ReadFile("testdata/cobe.frag")
	if err != nil {
		t.Fatal(err)
	}
	const n = 300
	g, err := New(n, n, Attributes{Alpha: true, PremultipliedAlpha: true})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	t0 := time.Now()
	p := linkTest(t, g, string(vs), string(fs))
	t.Log("link", time.Since(t0), Backend)
	b := g.CreateBuffer()
	g.BindBuffer(ArrayBuffer, b)
	g.BufferData(ArrayBuffer, floats(-1, -1, 0, 1, -1, 0, 1, 1, 0, -1, -1, 0, 1, 1, 0, -1, 1, 0), 0)
	loc := g.AttribLocation(p, "aPosition")
	g.EnableVertexAttrib(loc, true)
	g.VertexAttribPointer(loc, 3, Float, false, 0, 0)
	set := func(name string, v ...float32) {
		i, e, ok := g.UniformLocation(p, name)
		if !ok {
			t.Logf("no uniform %s", name)
			return
		}
		g.Uniform(p, i, e, v, nil, false)
	}
	id := []float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
	set("uProjectionMatrix", id...)
	set("uModelMatrix", id...)
	set("uViewMatrix", id...)
	set("t", n, n)          // size
	set("y", 0, 0)          // offset
	set("R", 0.3, 0.3, 0.3) // base color
	set("S", 1, 0.5, 1)     // marker color
	set("z", 1, 1, 1)       // glow color
	set("A", 0)             // phi
	set("B", 0.3)           // theta
	set("m", 16000)         // map samples
	set("C", 1)             // scale
	set("D", 0)             // markers
	set("E", 6)             // diffuse
	set("F", 1.2)           // map brightness
	set("G", 1)             // dark
	set("H", 1)             // opacity
	set("I", 0)             // map base brightness
	g.Uniform(p, func() int { i, _, _ := g.UniformLocation(p, "J"); return i }(), 0, nil, []int32{0}, false)
	t1 := time.Now()
	g.Draw(Triangles, 0, 6, false, 0, 1)
	if e := g.Error(); e != NoError {
		t.Fatalf("error %#x", e)
	}
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	if err := g.Present(img.Pix, img.Stride); err != nil {
		t.Fatal(err)
	}
	t.Logf("draw+present %dx%d: %v", n, n, time.Since(t1))
	if out := os.Getenv("COBE_PNG"); out != "" {
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		png.Encode(f, img)
		f.Close()
	}
	lit := 0
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i+3] > 0 {
			lit++
		}
	}
	t.Logf("%d of %d pixels drawn", lit, n*n)
	if lit < n*n/4 {
		t.Errorf("globe barely drawn: %d pixels", lit)
	}
}

func TestUndrawnContextHasNoDevice(t *testing.T) {
	g, err := New(300, 150, Attributes{Alpha: true, Depth: true, PremultipliedAlpha: true})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	g.Enable(DepthTest, true)
	g.ClearColor(1, 0, 0, 1)
	g.Viewport(0, 0, 10, 10)
	b := g.CreateBuffer()
	g.BindBuffer(ArrayBuffer, b)
	g.BufferData(ArrayBuffer, floats(0, 0, 1), 0)
	if err := g.Resize(64, 32); err != nil {
		t.Fatal(err)
	}
	px := g.ReadPixels(0, 0, 64, 32)
	if g.dev != nil {
		t.Fatal("device made for a context that never drew")
	}
	for i, v := range px {
		if v != 0 {
			t.Fatalf("byte %d = %d, want transparent black", i, v)
		}
	}
	g.Clear(ColorBufferBit)
	if g.dev == nil {
		t.Fatal("clear made no device")
	}
	if px := g.ReadPixels(0, 0, 1, 1); px[0] != 255 || px[3] != 255 {
		t.Fatalf("cleared pixel %v, want red", px)
	}
}

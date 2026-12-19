package gpu

import (
	"encoding/binary"
	"image"
	"image/png"
	"math"
	"os"
	"testing"
	"time"

	"github.com/gogpu/gputypes"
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
	px := g.ReadPixels(0, 0, 32, 32, RGBA, UnsignedByte)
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
	px := g.ReadPixels(0, 0, 64, 32, RGBA, UnsignedByte)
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
	if px := g.ReadPixels(0, 0, 1, 1, RGBA, UnsignedByte); px[0] != 255 || px[3] != 255 {
		t.Fatalf("cleared pixel %v, want red", px)
	}
}

// TestDeleteAttachedShader checks that a shader deleted while attached
// stays until no program has it: the program links, and detaching it or
// deleting the program frees it.
func TestDeleteAttachedShader(t *testing.T) {
	g, err := New(4, 4, Attributes{Alpha: true})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	v, f := g.CreateShader(VertexShader), g.CreateShader(FragmentShader)
	g.ShaderSource(v, `attribute vec2 pos; void main() { gl_Position = vec4(pos, 0.0, 1.0); }`)
	g.ShaderSource(f, `precision mediump float; void main() { gl_FragColor = vec4(1.0); }`)
	g.CompileShader(v)
	g.CompileShader(f)
	p := g.CreateProgram()
	g.AttachShader(p, v)
	g.AttachShader(p, f)
	g.DeleteShader(v)
	g.DeleteShader(f)
	g.LinkProgram(p)
	if ok, log, _ := g.Program(p); !ok {
		t.Fatalf("link with deleted attached shaders: %s", log)
	}
	g.AttachShader(g.CreateProgram(), v)
	if e := g.Error(); e != InvalidValue {
		t.Errorf("attaching a deleted shader: error %#x, want INVALID_VALUE", e)
	}
	g.DetachShader(p, v)
	if g.ShaderSourceOf(v) != "" {
		t.Error("a deleted shader detached from its last program is still there")
	}
	g.LinkProgram(p)
	if ok, _, _ := g.Program(p); ok {
		t.Error("a program without a vertex shader links")
	}
	if g.ShaderSourceOf(f) == "" {
		t.Error("a deleted shader still attached is gone")
	}
	g.DeleteProgram(p)
	if g.ShaderSourceOf(f) != "" {
		t.Error("a deleted shader whose program was deleted is still there")
	}
}

// TestCubeMap draws a cube map's faces through a samplerCube: each
// direction reads its face, a texture keeps the target it was first bound
// to, and a cube map's faces are square.
func TestCubeMap(t *testing.T) {
	g, err := New(6, 1, Attributes{Alpha: true})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	p := linkTest(t, g, `attribute vec2 pos; varying float x; void main() { x = pos.x; gl_Position = vec4(pos, 0.0, 1.0); }`,
		`precision mediump float; varying float x; uniform samplerCube c;
vec3 dir(float i) {
	if (i < 1.0) return vec3(1.0, 0.0, 0.0);
	if (i < 2.0) return vec3(-1.0, 0.0, 0.0);
	if (i < 3.0) return vec3(0.0, 1.0, 0.0);
	if (i < 4.0) return vec3(0.0, -1.0, 0.0);
	if (i < 5.0) return vec3(0.0, 0.0, 1.0);
	return vec3(0.0, 0.0, -1.0);
}
void main() { gl_FragColor = textureCube(c, dir(floor((x * 0.5 + 0.5) * 6.0))); }`)
	cube := g.CreateTexture()
	g.BindTexture(TextureCubeMap, cube)
	g.TexParameter(TextureCubeMap, MinFilter, Nearest)
	if e := g.Error(); e != NoError {
		t.Fatalf("texParameter on a cube map: error %#x", e)
	}
	for face := range 6 {
		px := []byte{byte(face * 40), 255 - byte(face*40), byte(face), 255}
		g.TexImage(uint32(TextureCubeMapPositiveX+face), 0, RGBA, 1, 1, 1, RGBA, UnsignedByte, Source{Pix: px, Stride: 4, Kind: Array})
	}
	if e := g.Error(); e != NoError {
		t.Fatalf("texImage2D on the faces: error %#x", e)
	}
	b := g.CreateBuffer()
	g.BindBuffer(ArrayBuffer, b)
	g.BufferData(ArrayBuffer, floats(-1, -1, 3, -1, -1, 3), 0)
	pos := g.AttribLocation(p, "pos")
	g.EnableVertexAttrib(pos, true)
	g.VertexAttribPointer(pos, 2, Float, false, 8, 0)
	g.Draw(Triangles, 0, 3, false, 0, 1)
	if e := g.Error(); e != NoError {
		t.Fatalf("draw: error %#x", e)
	}
	px := g.ReadPixels(0, 0, 6, 1, RGBA, UnsignedByte)
	for face := range 6 {
		if c := px[face*4 : face*4+3]; c[0] != byte(face*40) || c[1] != 255-byte(face*40) || c[2] != byte(face) {
			t.Errorf("direction %d read %v, want face %d's color", face, c, face)
		}
	}
	g.BindTexture(Texture2D, cube)
	if e := g.Error(); e != InvalidOperation {
		t.Errorf("binding a cube map as a 2D texture: error %#x, want INVALID_OPERATION", e)
	}
	g.TexImage(TextureCubeMapPositiveX, 0, RGBA, 2, 1, 1, RGBA, UnsignedByte, Source{})
	if e := g.Error(); e != InvalidValue {
		t.Errorf("a face 2×1: error %#x, want INVALID_VALUE", e)
	}
	g.TexParameter(TextureCubeMapPositiveX, MinFilter, Nearest)
	if e := g.Error(); e != InvalidEnum {
		t.Errorf("texParameter on a face: error %#x, want INVALID_ENUM", e)
	}
}

// TestMaskedClear checks that clear writes only what the color mask lets
// through, inside the scissor box, and leaves depth with depthMask(false).
func TestMaskedClear(t *testing.T) {
	g, err := New(4, 4, Attributes{Alpha: true, Depth: true})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	px := func(x, y int) []byte { return g.ReadPixels(x, y, 1, 1, RGBA, UnsignedByte) }
	g.ClearColor(1, 0, 0, 1)
	g.Clear(ColorBufferBit)
	g.ColorMask(false, false, false, true)
	g.ClearColor(0, 1, 0, 0.5)
	g.Clear(ColorBufferBit)
	if c := px(1, 1); c[0] != 255 || c[1] != 0 || c[3] < 127 || c[3] > 128 {
		t.Errorf("an alpha-only clear of red gave %v, want 255,0,0,128", c)
	}
	g.ColorMask(true, true, true, true)
	g.ClearColor(0, 1, 0, 1)
	g.Enable(ScissorTest, true)
	g.Scissor(0, 0, 2, 2)
	g.Clear(ColorBufferBit)
	g.Enable(ScissorTest, false)
	if c, d := px(0, 0), px(3, 3); c[1] != 255 || c[0] != 0 || d[0] != 255 || d[1] != 0 {
		t.Errorf("a scissored clear gave %v at the bottom left and %v at the top right, want green and red", c, d)
	}

	p := linkTest(t, g, `attribute vec3 pos; void main() { gl_Position = vec4(pos, 1.0); }`,
		`precision mediump float; uniform vec4 col; void main() { gl_FragColor = col; }`)
	b := g.CreateBuffer()
	g.BindBuffer(ArrayBuffer, b)
	pos := g.AttribLocation(p, "pos")
	g.EnableVertexAttrib(pos, true)
	tri := func(z float32, col ...float32) {
		t.Helper()
		g.BufferData(ArrayBuffer, floats(-1, -1, z, 3, -1, z, -1, 3, z), 0)
		g.VertexAttribPointer(pos, 3, Float, false, 12, 0)
		i, e, _ := g.UniformLocation(p, "col")
		g.Uniform(p, i, e, col, nil, false)
		g.Draw(Triangles, 0, 3, false, 0, 1)
		if e := g.Error(); e != NoError {
			t.Fatalf("draw: error %#x", e)
		}
	}
	g.Enable(DepthTest, true)
	g.Clear(DepthBufferBit)
	tri(0, 0, 0, 1, 1)
	g.DepthMask(false)
	g.Clear(DepthBufferBit)
	g.DepthMask(true)
	tri(0.5, 1, 1, 0, 1)
	if c := px(1, 1); c[2] != 255 || c[0] != 0 {
		t.Errorf("after a depth clear under depthMask(false), a farther triangle drew over: %v", c)
	}
}

// TestNoVaryings checks programs whose vertex shader writes no varying, on
// the device tests draw with and on gogpu's software rasterizer, which runs
// no fragment shader for such a draw from vertex buffers but takes its color
// from the first uniform buffer: a constant color, a uniform and
// gl_FragCoord all reach the drawing buffer.
func TestNoVaryings(t *testing.T) {
	var soft gpuDevice
	if err := soft.openOn(gputypes.BackendsSoftware, false); err != nil {
		t.Fatal(err)
	}
	defer soft.inst.Release()
	defer soft.dev.Release()
	const vs = "attribute vec2 p; void main(){gl_Position=vec4(p,0.,1.);}"
	cases := []struct {
		fs   string
		want [4]byte
	}{
		{"precision mediump float; void main(){gl_FragColor=vec4(0.,0.,1.,1.);}", [4]byte{0, 0, 255, 255}},
		{"precision mediump float; uniform vec4 u; void main(){gl_FragColor=u;}", [4]byte{0, 255, 0, 255}},
		{"precision mediump float; void main(){gl_FragColor=vec4(gl_FragCoord.x/8.,0.,0.,1.);}", [4]byte{143, 0, 0, 255}},
	}
	for _, sw := range []bool{false, true} {
		for _, c := range cases {
			g, err := New(8, 8, Attributes{Alpha: true})
			if err != nil {
				t.Fatal(err)
			}
			if sw {
				g.dev, g.cpu = soft.dev, true
			}
			p := linkTest(t, g, vs, c.fs)
			if i, e, ok := g.UniformLocation(p, "u"); ok {
				g.Uniform(p, i, e, []float32{0, 1, 0, 1}, nil, false)
			}
			g.BindBuffer(ArrayBuffer, g.CreateBuffer())
			g.BufferData(ArrayBuffer, floats(-1, -1, 3, -1, -1, 3), 0)
			g.EnableVertexAttrib(0, true)
			g.VertexAttribPointer(0, 2, Float, false, 0, 0)
			g.ClearColor(1, 0, 0, 1)
			g.Clear(ColorBufferBit)
			g.Draw(Triangles, 0, 3, false, 0, 1)
			if got := [4]byte(g.ReadPixels(4, 4, 1, 1, RGBA, UnsignedByte)); got != c.want {
				t.Errorf("software %v, %s: %v, want %v", sw, c.fs[25:], got, c.want)
			}
			g.Close()
		}
	}
}

// TestAttributeFormats checks attributes no vertex format reads as they
// are, on the device tests draw with and on the software rasterizer: a
// vec4 fed fewer components takes the rest from (0, 0, 0, 1), bytes and
// shorts of one or three components or not normalized convert as GL
// converts them, and an instanced one steps by its divisor.
func TestAttributeFormats(t *testing.T) {
	var soft gpuDevice
	if err := soft.openOn(gputypes.BackendsSoftware, false); err != nil {
		t.Fatal(err)
	}
	defer soft.inst.Release()
	defer soft.dev.Release()
	const fs = "precision mediump float; varying vec4 v; void main(){gl_FragColor=v;}"
	tri := floats(-1, -1, 3, -1, -1, 3)
	// Each color is clear of a tie between two bytes, which GPUs round
	// either way: 306/600 is 130.05 of 255.
	cases := []struct {
		name, vs string
		size     int
		typ      uint32
		norm     bool
		data     []byte
		want     [4]byte
	}{
		{"vec4 from 2 floats", "v=vec4(a.z, a.w, 0., 1.);", 2, Float, false, floats(0.5, 0.5, 0.5, 0.5, 0.5, 0.5), [4]byte{0, 255, 0, 255}},
		{"3 normalized bytes", "v=a;", 3, UnsignedByte, true, []byte{255, 0, 128, 7, 255, 0, 128, 7, 255, 0, 128, 7}, [4]byte{255, 0, 128, 255}},
		{"1 unnormalized short", "v=vec4(a.x/600., a.y, a.z, a.w);", 1, UnsignedShort, false, []byte{50, 1, 50, 1, 50, 1}, [4]byte{130, 0, 0, 255}},
		{"1 normalized byte", "v=vec4(-a.x, a.y, 0., 1.);", 1, Byte, true, []byte{0x81, 0x81, 0x81, 0x81}, [4]byte{255, 0, 0, 255}},
		{"3 unnormalized bytes", "v=vec4(a.xyz/255., a.w);", 3, UnsignedByte, false, []byte{51, 102, 204, 9, 51, 102, 204, 9, 51, 102, 204, 9}, [4]byte{51, 102, 204, 255}},
	}
	for _, sw := range []bool{false, true} {
		for _, c := range cases {
			g, err := New(8, 8, Attributes{Alpha: true})
			if err != nil {
				t.Fatal(err)
			}
			if sw {
				g.dev, g.cpu = soft.dev, true
			}
			p := linkTest(t, g, "attribute vec2 p; attribute vec4 a; varying vec4 v; void main(){"+c.vs+" gl_Position=vec4(p,0.,1.);}", fs)
			pos, al := g.AttribLocation(p, "p"), g.AttribLocation(p, "a")
			g.BindBuffer(ArrayBuffer, g.CreateBuffer())
			g.BufferData(ArrayBuffer, tri, 0)
			g.EnableVertexAttrib(pos, true)
			g.VertexAttribPointer(pos, 2, Float, false, 0, 0)
			g.BindBuffer(ArrayBuffer, g.CreateBuffer())
			g.BufferData(ArrayBuffer, c.data, 0)
			g.EnableVertexAttrib(al, true)
			stride := 0
			if c.typ != Float && c.size == 3 {
				stride = 4
			}
			g.VertexAttribPointer(al, c.size, c.typ, c.norm, stride, 0)
			g.ClearColor(0, 0, 1, 1)
			g.Clear(ColorBufferBit)
			g.Draw(Triangles, 0, 3, false, 0, 1)
			if got := [4]byte(g.ReadPixels(4, 4, 1, 1, RGBA, UnsignedByte)); got != c.want || g.Error() != NoError {
				t.Errorf("software %v, %s: %v, want %v", sw, c.name, got, c.want)
			}
			g.Close()
		}
		// Four instances of a triangle over the target, the color of each
		// from an instanced attribute of divisor 2: the last is the second.
		g, err := New(8, 8, Attributes{Alpha: true})
		if err != nil {
			t.Fatal(err)
		}
		if sw {
			g.dev, g.cpu = soft.dev, true
		}
		p := linkTest(t, g, "attribute vec2 p; attribute vec4 a; varying vec4 v; void main(){v=a; gl_Position=vec4(p,0.,1.);}", fs)
		pos, al := g.AttribLocation(p, "p"), g.AttribLocation(p, "a")
		g.BindBuffer(ArrayBuffer, g.CreateBuffer())
		g.BufferData(ArrayBuffer, tri, 0)
		g.EnableVertexAttrib(pos, true)
		g.VertexAttribPointer(pos, 2, Float, false, 0, 0)
		g.BindBuffer(ArrayBuffer, g.CreateBuffer())
		g.BufferData(ArrayBuffer, floats(1, 0, 0, 1, 0, 1, 0, 1, 0, 0, 1, 1, 1, 1, 1, 1), 0)
		g.EnableVertexAttrib(al, true)
		g.VertexAttribPointer(al, 4, Float, false, 0, 0)
		g.VertexAttribDivisor(al, 2)
		g.Draw(Triangles, 0, 3, false, 0, 4)
		if got := [4]byte(g.ReadPixels(4, 4, 1, 1, RGBA, UnsignedByte)); got != [4]byte{0, 255, 0, 255} {
			t.Errorf("software %v, divisor 2: %v, want green", sw, got)
		}
		g.Close()
	}
}

// TestLastTextureUnit samples a texture bound to the last of the 32 units
// WebGL says there are, as three.js activates it first, and refuses the
// unit past it.
func TestLastTextureUnit(t *testing.T) {
	g, err := New(4, 4, Attributes{Alpha: true})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	g.ActiveTexture(Texture0 + 32)
	if e := g.Error(); e != InvalidEnum {
		t.Errorf("unit 32: error %#x, want INVALID_ENUM", e)
	}
	g.ActiveTexture(Texture0 + 31)
	g.BindTexture(Texture2D, g.CreateTexture())
	g.TexParameter(Texture2D, MinFilter, Nearest)
	g.TexImage(Texture2D, 0, RGBA, 1, 1, 1, RGBA, UnsignedByte, Source{Pix: []byte{255, 0, 0, 255}, Stride: 4, Kind: Array})
	p := linkTest(t, g, `attribute vec2 pos; void main() { gl_Position = vec4(pos, 0.0, 1.0); }`,
		`precision mediump float; uniform sampler2D s; void main() { gl_FragColor = texture2D(s, vec2(0.5)); }`)
	g.UseProgram(p)
	i, e, ok := g.UniformLocation(p, "s")
	if !ok {
		t.Fatal("no location for s")
	}
	g.Uniform(p, i, e, nil, []int32{31}, false)
	b := g.CreateBuffer()
	g.BindBuffer(ArrayBuffer, b)
	g.BufferData(ArrayBuffer, floats(-1, -1, 3, -1, -1, 3), 0)
	pos := g.AttribLocation(p, "pos")
	g.EnableVertexAttrib(pos, true)
	g.VertexAttribPointer(pos, 2, Float, false, 8, 0)
	g.Draw(Triangles, 0, 3, false, 0, 1)
	if e := g.Error(); e != NoError {
		t.Fatalf("error %#x", e)
	}
	if px := g.ReadPixels(0, 0, 1, 1, RGBA, UnsignedByte); px[0] != 255 || px[1] != 0 {
		t.Errorf("drew %v, want unit 31's red", px)
	}
}

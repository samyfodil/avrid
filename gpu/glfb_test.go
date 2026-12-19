package gpu

import "testing"

// TestFramebuffer draws into a texture through a framebuffer with a depth
// renderbuffer, reads it back and draws it on the canvas: its first row
// is the bottom one, as GL has it, the depth test and face culling work
// on it, and incomplete framebuffers are refused.
func TestFramebuffer(t *testing.T) {
	g, err := New(4, 4, Attributes{Alpha: true})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	solid := linkTest(t, g, `attribute vec3 pos; void main() { gl_Position = vec4(pos, 1.0); }`,
		`precision mediump float; uniform vec4 col; void main() { gl_FragColor = col; }`)
	quad := func(prog uint32, v ...float32) {
		t.Helper()
		g.UseProgram(prog)
		b := g.CreateBuffer()
		g.BindBuffer(ArrayBuffer, b)
		g.BufferData(ArrayBuffer, floats(v...), 0)
		pos := g.AttribLocation(prog, "pos")
		g.EnableVertexAttrib(pos, true)
		g.VertexAttribPointer(pos, 3, Float, false, 12, 0)
		g.Draw(Triangles, 0, len(v)/3, false, 0, 1)
		if e := g.Error(); e != NoError {
			t.Fatalf("draw: error %#x", e)
		}
	}
	color := func(r, gr, b float32) {
		g.UseProgram(solid)
		i, e, ok := g.UniformLocation(solid, "col")
		if !ok {
			t.Fatal("no col")
		}
		g.Uniform(solid, i, e, []float32{r, gr, b, 1}, nil, false)
	}
	rows := func(px []byte) (bottom, top []byte) { return px[:4], px[3*16:][:4] }

	tex := g.CreateTexture()
	g.BindTexture(Texture2D, tex)
	g.TexParameter(Texture2D, MinFilter, Nearest)
	g.TexParameter(Texture2D, MagFilter, Nearest)
	g.TexImage(Texture2D, 0, RGBA, 4, 4, 1, RGBA, UnsignedByte, Source{})
	rb := g.CreateRenderbuffer()
	g.BindRenderbuffer(Renderbuffer, rb)
	g.RenderbufferStorage(Renderbuffer, DepthComponent16, 4, 4, 0)
	fb := g.CreateFramebuffer()
	g.BindFramebuffer(Framebuffer, fb)
	if s := g.CheckFramebufferStatus(Framebuffer); s != FramebufferIncompleteMissingAttachment {
		t.Errorf("empty framebuffer status %#x", s)
	}
	g.FramebufferTexture2D(Framebuffer, ColorAttachment0, Texture2D, tex, 0)
	g.FramebufferRenderbuffer(Framebuffer, DepthAttachment, Renderbuffer, rb)
	if s := g.CheckFramebufferStatus(Framebuffer); s != FramebufferComplete {
		t.Fatalf("status %#x", s)
	}

	// Red, with green over the upper half of clip space.
	g.ClearColor(1, 0, 0, 1)
	g.Clear(ColorBufferBit | DepthBufferBit)
	color(0, 1, 0)
	quad(solid, -1, 0, 0, 1, 0, 0, -1, 1, 0, 1, 0, 0, 1, 1, 0, -1, 1, 0)
	if b, tp := rows(g.ReadPixels(0, 0, 4, 4, RGBA, UnsignedByte)); b[0] != 255 || b[1] != 0 || tp[1] != 255 || tp[0] != 0 {
		t.Errorf("framebuffer read back bottom %v top %v, want red below and green above", b, tp)
	}
	if px := g.ReadPixels(0, 0, 1, 1, RGBA, UnsignedByte); px[0] != 255 {
		t.Errorf("framebuffer pixel 0,0 is %v, want the red of the bottom row", px)
	}

	// On the canvas, the texture keeps its rows: red below, green above.
	g.BindFramebuffer(Framebuffer, 0)
	sample := linkTest(t, g, `attribute vec3 pos; varying vec2 uv; void main() { uv = pos.xy * 0.5 + 0.5; gl_Position = vec4(pos, 1.0); }`,
		`precision mediump float; varying vec2 uv; uniform sampler2D s; void main() { gl_FragColor = texture2D(s, uv); }`)
	quad(sample, -1, -1, 0, 3, -1, 0, -1, 3, 0)
	if b, tp := rows(g.ReadPixels(0, 0, 4, 4, RGBA, UnsignedByte)); b[0] != 255 || tp[1] != 255 {
		t.Errorf("canvas bottom %v top %v, want the texture's red below and green above", b, tp)
	}

	// Depth and culling: a near blue triangle stays in front of a far
	// green one, and a counter-clockwise triangle is a front face.
	g.BindFramebuffer(Framebuffer, fb)
	g.Enable(DepthTest, true)
	g.Enable(CullFace, true)
	g.Clear(ColorBufferBit | DepthBufferBit)
	color(0, 0, 1)
	quad(solid, -1, -1, -0.5, 3, -1, -0.5, -1, 3, -0.5)
	color(0, 1, 0)
	quad(solid, -1, -1, 0.5, 3, -1, 0.5, -1, 3, 0.5)
	if px := g.ReadPixels(1, 1, 1, 1, RGBA, UnsignedByte); px[2] != 255 || px[1] != 0 {
		t.Errorf("after a far triangle behind a near one, %v, want the near blue", px)
	}
	g.Enable(DepthTest, false)
	g.Enable(CullFace, false)

	// Sampling the texture drawn into is refused.
	g.UseProgram(sample)
	g.Draw(Triangles, 0, 3, false, 0, 1)
	if e := g.Error(); e != InvalidOperation {
		t.Errorf("sampling the texture drawn into: error %#x, want INVALID_OPERATION", e)
	}

	// Attachments of different sizes, and drawing then.
	rb2 := g.CreateRenderbuffer()
	g.BindRenderbuffer(Renderbuffer, rb2)
	g.RenderbufferStorage(Renderbuffer, DepthComponent16, 8, 8, 0)
	g.FramebufferRenderbuffer(Framebuffer, DepthAttachment, Renderbuffer, rb2)
	if s := g.CheckFramebufferStatus(Framebuffer); s != FramebufferIncompleteDimensions {
		t.Errorf("mismatched sizes: status %#x", s)
	}
	g.Clear(ColorBufferBit)
	if e := g.Error(); e != InvalidFramebufferOperation {
		t.Errorf("clearing an incomplete framebuffer: error %#x", e)
	}
	g.DeleteTexture(tex)
	g.FramebufferRenderbuffer(Framebuffer, DepthAttachment, Renderbuffer, 0)
	if s := g.CheckFramebufferStatus(Framebuffer); s != FramebufferIncompleteMissingAttachment {
		t.Errorf("after deleting its texture: status %#x", s)
	}
}

// TestFreshDepth draws through a framebuffer whose depth renderbuffer no
// clear has touched: WebGL starts it at 1, which a depth-tested draw passes.
func TestFreshDepth(t *testing.T) {
	g, err := New(4, 4, Attributes{Alpha: true})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	p := linkTest(t, g, `attribute vec3 pos; void main() { gl_Position = vec4(pos, 1.0); }`,
		`precision mediump float; void main() { gl_FragColor = vec4(0.0, 1.0, 0.0, 1.0); }`)
	tex := g.CreateTexture()
	g.BindTexture(Texture2D, tex)
	g.TexImage(Texture2D, 0, RGBA, 4, 4, 1, RGBA, UnsignedByte, Source{})
	for _, format := range []uint32{DepthComponent16, DepthStencil} {
		rb := g.CreateRenderbuffer()
		g.BindRenderbuffer(Renderbuffer, rb)
		g.RenderbufferStorage(Renderbuffer, format, 4, 4, 0)
		fb := g.CreateFramebuffer()
		g.BindFramebuffer(Framebuffer, fb)
		g.FramebufferTexture2D(Framebuffer, ColorAttachment0, Texture2D, tex, 0)
		at := uint32(DepthAttachment)
		if format == DepthStencil {
			at = DepthStencilAttachment
		}
		g.FramebufferRenderbuffer(Framebuffer, at, Renderbuffer, rb)
		if s := g.CheckFramebufferStatus(Framebuffer); s != FramebufferComplete {
			t.Fatalf("%#x: status %#x", format, s)
		}
		g.Enable(DepthTest, true)
		g.UseProgram(p)
		b := g.CreateBuffer()
		g.BindBuffer(ArrayBuffer, b)
		g.BufferData(ArrayBuffer, floats(-1, -1, 0.5, 3, -1, 0.5, -1, 3, 0.5), 0)
		pos := g.AttribLocation(p, "pos")
		g.EnableVertexAttrib(pos, true)
		g.VertexAttribPointer(pos, 3, Float, false, 12, 0)
		g.Draw(Triangles, 0, 3, false, 0, 1)
		if e := g.Error(); e != NoError {
			t.Fatalf("%#x: error %#x", format, e)
		}
		if px := g.ReadPixels(1, 1, 1, 1, RGBA, UnsignedByte); px[1] != 255 {
			t.Errorf("%#x: drew %v, want green", format, px)
		}
		g.BindFramebuffer(Framebuffer, 0)
		g.Enable(DepthTest, false)
	}
}

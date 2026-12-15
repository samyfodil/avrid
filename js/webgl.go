package js

import (
	"encoding/binary"
	"math"

	"github.com/samyfodil/avrid/gpu"
	wjs "github.com/samyfodil/warp/js"
)

// glOf is the WebGL context of the canvas with handle ref, if it has one.
func (r *Runtime) glOf(ref uint32) *gpu.GL { return r.gl[ref] }

// presentGL copies each WebGL canvas drawn on since it was last shown into
// its bitmap, for the page to render, as the browser composites a WebGL
// canvas after the task that drew on it.
func (r *Runtime) presentGL() {
	for ref, g := range r.gl {
		if g.Dirty {
			r.copyGL(ref, g, g.Present)
		}
	}
}

func (r *Runtime) copyGL(ref uint32, g *gpu.GL, copy func([]byte, int) error) {
	cx := r.page.NodeOf(ref).Canvas2D()
	if cx == nil {
		return
	}
	s := cx.Surface()
	if s.W != g.W || s.H != g.H || s.Pix() == nil {
		return
	}
	if err := copy(s.Pix(), s.Stride()); err != nil {
		r.report(err)
		return
	}
	s.Changed, s.Unclamped = true, g.Unclamped
}

// snapshot brings the bitmap of the WebGL or WebGPU canvas with handle
// ref up to what was drawn on it, for a script drawing from the canvas.
func (r *Runtime) snapshot(ref uint32) {
	if g := r.gl[ref]; g != nil && g.Dirty {
		r.copyGL(ref, g, g.Snapshot)
	}
	if c := r.gpuCanvas[ref]; c != nil && c.Dirty {
		r.copyGPU(ref, c, c.Snapshot)
	}
}

// dropContexts closes the WebGL and WebGPU contexts of the canvases with
// handles dead, which the page has collected.
func (r *Runtime) dropContexts(dead []uint32) {
	for _, h := range dead {
		if g := r.gl[h]; g != nil {
			g.Close()
			delete(r.gl, h)
		}
		if c := r.gpuCanvas[h]; c != nil {
			c.Unconfigure()
			delete(r.gpuCanvas, h)
		}
	}
}

func (r *Runtime) closeGL() {
	for _, g := range r.gl {
		g.Close()
	}
	r.gl = nil
}

func f32s(b []byte) []float32 {
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}

func i32s(b []byte) []int32 {
	out := make([]int32, len(b)/4)
	for i := range out {
		out[i] = int32(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}

// webglHost adds gl, through which webgl.js's contexts draw: gl(canvas,
// op, ...args).
func (r *Runtime) webglHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	set("gl", func(c wjs.FunctionCall) (wjs.Value, error) {
		num := func(i int) float64 {
			f, err := c.Argument(i).ToNumber()
			if err != nil {
				return math.NaN()
			}
			return f
		}
		u := func(i int) uint32 { return uint32(num(i)) }
		n := func(i int) int { return int(num(i)) }
		f := func(i int) float32 { return float32(num(i)) }
		b := func(i int) bool { return c.Argument(i).ToBoolean() }
		str := func(i int) string { return c.Argument(i).String() }
		bytes := func(i int) []byte {
			v, ok := r.vm.Bytes(c.Argument(i))
			if !ok {
				return nil
			}
			return append([]byte(nil), v...)
		}
		ref, op := u(0), str(1)
		if op == "new" {
			cx := r.page.NodeOf(ref).Canvas2D()
			if cx == nil {
				return r.val(false), nil
			}
			s := cx.Surface()
			g, err := gpu.New(s.W, s.H, gpu.Attributes{Alpha: b(2), Depth: b(3), Stencil: b(4), Antialias: b(5),
				PremultipliedAlpha: b(6), PreserveDrawingBuffer: b(7)})
			if err != nil {
				r.report(err)
				return r.val(false), nil
			}
			if r.gl == nil {
				r.gl = map[uint32]*gpu.GL{}
			}
			r.gl[ref] = g
			return r.val(true), nil
		}
		g := r.glOf(ref)
		if g == nil {
			return undef, nil
		}
		// Arguments from 2 on.
		a := func(i int) int { return 2 + i }
		switch op {
		case "resize":
			if cx := r.page.NodeOf(ref).Canvas2D(); cx != nil {
				s := cx.Surface()
				if err := g.Resize(s.W, s.H); err != nil {
					r.report(err)
				}
			}
		case "size":
			return r.val([]int{g.W, g.H}), nil
		case "error":
			return r.val(g.Error()), nil
		case "fail":
			g.Fail(u(a(0)))
		case "floatLinear":
			return r.val(g.LinearFloat()), nil
		case "enableLinear":
			return r.val(g.EnableLinear(u(a(0)))), nil
		case "enable":
			g.Enable(u(a(0)), b(a(1)))
		case "isEnabled":
			return r.val(g.IsEnabled(u(a(0)))), nil
		case "clearColor":
			g.ClearColor(f(a(0)), f(a(1)), f(a(2)), f(a(3)))
		case "clearDepth":
			g.ClearDepth(f(a(0)))
		case "clear":
			g.Clear(u(a(0)))
		case "depthFunc":
			g.DepthFunc(u(a(0)))
		case "depthMask":
			g.DepthMask(b(a(0)))
		case "colorMask":
			g.ColorMask(b(a(0)), b(a(1)), b(a(2)), b(a(3)))
		case "cullFace":
			g.CullFace(u(a(0)))
		case "frontFace":
			g.FrontFace(u(a(0)))
		case "viewport":
			g.Viewport(n(a(0)), n(a(1)), n(a(2)), n(a(3)))
		case "scissor":
			g.Scissor(n(a(0)), n(a(1)), n(a(2)), n(a(3)))
		case "blendColor":
			g.BlendColor(f(a(0)), f(a(1)), f(a(2)), f(a(3)))
		case "blendEquation":
			g.BlendEquation(u(a(0)), u(a(1)))
		case "blendFunc":
			g.BlendFunc(u(a(0)), u(a(1)), u(a(2)), u(a(3)))
		case "activeTexture":
			g.ActiveTexture(u(a(0)))
		case "pixelStore":
			g.PixelStore(b(a(0)), b(a(1)))

		case "createBuffer":
			return r.val(g.CreateBuffer()), nil
		case "deleteBuffer":
			g.DeleteBuffer(u(a(0)))
		case "bindBuffer":
			g.BindBuffer(u(a(0)), u(a(1)))
		case "bufferData":
			g.BufferData(u(a(0)), bytes(a(1)), n(a(2)))
		case "bufferSubData":
			g.BufferSubData(u(a(0)), n(a(1)), bytes(a(2)))

		case "enableAttrib":
			g.EnableVertexAttrib(n(a(0)), b(a(1)))
		case "attribPointer":
			g.VertexAttribPointer(n(a(0)), n(a(1)), u(a(2)), b(a(3)), n(a(4)), n(a(5)))
		case "attrib":
			g.VertexAttrib(n(a(0)), [4]float32{f(a(1)), f(a(2)), f(a(3)), f(a(4))})
		case "attribDivisor":
			g.VertexAttribDivisor(n(a(0)), n(a(1)))

		case "createShader":
			return r.val(g.CreateShader(u(a(0)))), nil
		case "shaderSource":
			g.ShaderSource(u(a(0)), str(a(1)))
		case "compileShader":
			g.CompileShader(u(a(0)))
		case "shader":
			kind, ok, log, exists := g.Shader(u(a(0)))
			if !exists {
				return r.val(nil), nil
			}
			return r.val([]any{kind, ok, log}), nil
		case "getShaderSource":
			return r.val(g.ShaderSourceOf(u(a(0)))), nil
		case "deleteShader":
			g.DeleteShader(u(a(0)))
		case "createProgram":
			return r.val(g.CreateProgram()), nil
		case "deleteProgram":
			g.DeleteProgram(u(a(0)))
		case "attachShader":
			g.AttachShader(u(a(0)), u(a(1)))
		case "detachShader":
			g.DetachShader(u(a(0)), u(a(1)))
		case "bindAttribLocation":
			g.BindAttribLocation(u(a(0)), n(a(1)), str(a(2)))
		case "linkProgram":
			g.LinkProgram(u(a(0)))
		case "program":
			ok, log, exists := g.Program(u(a(0)))
			if !exists {
				return r.val(nil), nil
			}
			return r.val([]any{ok, log, len(g.ActiveAttribs(u(a(0)))), len(g.ActiveUniforms(u(a(0))))}), nil
		case "useProgram":
			g.UseProgram(u(a(0)))
		case "attribLocation":
			return r.val(g.AttribLocation(u(a(0)), str(a(1)))), nil
		case "activeAttrib":
			as := g.ActiveAttribs(u(a(0)))
			if i := n(a(1)); i >= 0 && i < len(as) {
				return r.val([]any{as[i].Name, as[i].Type, as[i].Size}), nil
			}
			return r.val(nil), nil
		case "activeUniform":
			us := g.ActiveUniforms(u(a(0)))
			if i := n(a(1)); i >= 0 && i < len(us) {
				return r.val([]any{us[i].Name, us[i].Type, us[i].Size}), nil
			}
			return r.val(nil), nil
		case "uniformLocation":
			i, e, ok := g.UniformLocation(u(a(0)), str(a(1)))
			if !ok {
				return r.val(nil), nil
			}
			return r.val([]int{i, e}), nil
		case "uniformf":
			g.Uniform(u(a(0)), n(a(1)), n(a(2)), f32s(bytes(a(3))), nil, false)
		case "uniformi":
			g.Uniform(u(a(0)), n(a(1)), n(a(2)), nil, i32s(bytes(a(3))), false)

		case "createTexture":
			return r.val(g.CreateTexture()), nil
		case "deleteTexture":
			g.DeleteTexture(u(a(0)))
		case "bindTexture":
			g.BindTexture(u(a(0)), u(a(1)))
		case "texParameter":
			g.TexParameter(u(a(0)), u(a(1)), u(a(2)))
		case "texImage", "texSubImage":
			// target, level, x, y, format, type, w, h, source kind, source.
			target, level, x, y, format, typ := u(a(0)), n(a(1)), n(a(2)), n(a(3)), u(a(4)), u(a(5))
			w, h := n(a(6)), n(a(7))
			var pix []byte
			stride, kind := 0, gpu.Array
			switch str(a(8)) {
			case "data", "bytes":
				pix = bytes(a(9))
				stride = gpu.RowBytes(format, typ, w)
				if str(a(8)) == "bytes" {
					stride, kind = 4*w, gpu.Bytes
				}
				if pix != nil && len(pix) < stride*h {
					return undef, nil
				}
			case "image":
				p, iw, ih, s, err := r.page.NodeOf(uint32(num(a(9)))).ImagePixels()
				if err != nil {
					return undef, nil
				}
				pix, w, h, stride, kind, format = p, iw, ih, s, gpu.PremultipliedBytes, gpu.SourceFormat(format)
			case "canvas":
				r.snapshot(uint32(num(a(9))))
				cx := r.page.NodeOf(uint32(num(a(9)))).Canvas2D()
				if cx == nil {
					return undef, nil
				}
				s := cx.Surface()
				pix, w, h, stride, kind, format = s.Pix(), s.W, s.H, s.Stride(), gpu.PremultipliedBytes, gpu.SourceFormat(format)
			}
			if op == "texImage" {
				g.TexImage(target, level, format, typ, w, h, pix, stride, kind)
			} else {
				g.TexSubImage(target, level, x, y, format, typ, w, h, pix, stride, kind)
			}

		case "createVertexArray":
			return r.val(g.CreateVertexArray()), nil
		case "deleteVertexArray":
			g.DeleteVertexArray(u(a(0)))
		case "bindVertexArray":
			g.BindVertexArray(u(a(0)))

		case "createFramebuffer":
			return r.val(g.CreateFramebuffer()), nil
		case "deleteFramebuffer":
			g.DeleteFramebuffer(u(a(0)))
		case "bindFramebuffer":
			g.BindFramebuffer(u(a(0)), u(a(1)))
		case "framebufferTexture2D":
			g.FramebufferTexture2D(u(a(0)), u(a(1)), u(a(2)), u(a(3)), n(a(4)))
		case "framebufferRenderbuffer":
			g.FramebufferRenderbuffer(u(a(0)), u(a(1)), u(a(2)), u(a(3)))
		case "checkFramebufferStatus":
			return r.val(g.CheckFramebufferStatus(u(a(0)))), nil
		case "createRenderbuffer":
			return r.val(g.CreateRenderbuffer()), nil
		case "deleteRenderbuffer":
			g.DeleteRenderbuffer(u(a(0)))
		case "bindRenderbuffer":
			g.BindRenderbuffer(u(a(0)), u(a(1)))
		case "renderbufferStorage":
			g.RenderbufferStorage(u(a(0)), u(a(1)), n(a(2)), n(a(3)))
		case "renderbufferParameter":
			if u(a(0)) != gpu.Renderbuffer {
				return undef, nil
			}
			if v, ok := g.RenderbufferParam(u(a(1))); ok {
				return r.val(v), nil
			}

		case "draw":
			g.Draw(u(a(0)), n(a(1)), n(a(2)), b(a(3)), u(a(4)), max(n(a(5)), 1))
		case "readPixels":
			return r.vm.NewArrayBuffer(g.ReadPixels(n(a(0)), n(a(1)), n(a(2)), n(a(3)), u(a(4))))
		}
		return undef, nil
	})
}

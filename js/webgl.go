package js

import (
	"encoding/binary"
	"math"
	"strings"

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
		switch {
		case g.Stale:
			r.copyGL(ref, g, g.Present)
		case g.Dirty:
			// Its bitmap has what a snapshot copied of it.
			if err := g.Present(nil, 0); err != nil {
				r.report(err)
			}
		}
	}
}

func (r *Runtime) copyGL(ref uint32, g *gpu.GL, copy func([]byte, int) error) {
	cx := r.anyNode(ref).Canvas2D()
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
	s.Drew()
	s.Unclamped = g.Unclamped
}

// snapshot brings the bitmap of the WebGL or WebGPU canvas with handle
// ref up to what was drawn on it, for a script drawing from the canvas.
func (r *Runtime) snapshot(ref uint32) {
	if g := r.gl[ref]; g != nil && g.Stale {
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
			cx := r.anyNode(ref).Canvas2D()
			if cx == nil {
				return r.val(false), nil
			}
			s := cx.Surface()
			g, err := gpu.New(s.W, s.H, gpu.Attributes{Alpha: b(2), Depth: b(3), Stencil: b(4), Antialias: b(5),
				PremultipliedAlpha: b(6), PreserveDrawingBuffer: b(7), WebGL2: b(8)})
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
			if cx := r.anyNode(ref).Canvas2D(); cx != nil {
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
		case "colorBufferFloat":
			g.EnableColorBufferFloat()
		case "fragDataLocation":
			return r.val(g.FragDataLocation(u(a(0)), str(a(1)))), nil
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
		case "stencilFunc":
			g.StencilFunc(u(a(0)), u(a(1)), int32(n(a(2))), u(a(3)))
		case "stencilOp":
			g.StencilOp(u(a(0)), u(a(1)), u(a(2)), u(a(3)))
		case "stencilMask":
			g.StencilMask(u(a(0)), u(a(1)))
		case "clearStencil":
			g.ClearStencil(int32(n(a(0))))
		case "attachmentBits":
			d, s := g.AttachmentBits(u(a(0)), u(a(1)))
			return r.val([]any{d, s}), nil
		case "depthStencilBits":
			d, s := g.DepthStencilBits()
			return r.val([]any{d, s}), nil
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
		case "attribIPointer":
			g.VertexAttribIPointer(n(a(0)), n(a(1)), u(a(2)), n(a(3)), n(a(4)))
		case "attribI":
			g.VertexAttribI(n(a(0)), [4]uint32{uint32(int64(num(a(1)))), uint32(int64(num(a(2)))), uint32(int64(num(a(3)))), uint32(int64(num(a(4))))}, b(a(5)))
		case "getBufferSubData":
			// A length of -1 is the rest of the buffer.
			if v := g.GetBufferSubData(u(a(0)), n(a(1)), n(a(2))); v != nil {
				return r.vm.NewArrayBuffer(v)
			}
			return r.val(nil), nil
		case "copyBufferSubData":
			g.CopyBufferSubData(u(a(0)), u(a(1)), n(a(2)), n(a(3)), n(a(4)))
		case "createSampler":
			return r.val(g.CreateSampler()), nil
		case "deleteSampler":
			g.DeleteSampler(u(a(0)))
		case "bindSampler":
			g.BindSampler(n(a(0)), u(a(1)))
		case "samplerParameter":
			g.SamplerParameter(u(a(0)), u(a(1)), f(a(2)))
		case "samplerParam":
			if v, ok := g.SamplerParam(u(a(0)), u(a(1))); ok {
				return r.val(v), nil
			}
			return r.val(nil), nil
		case "blitFramebuffer":
			g.BlitFramebuffer(n(a(0)), n(a(1)), n(a(2)), n(a(3)), n(a(4)), n(a(5)), n(a(6)), n(a(7)), u(a(8)), u(a(9)))
		case "clearBuffer":
			// buffer, draw buffer, kind ("f", "i", "u"), 4 values, depth.
			var fv [4]float32
			var iv [4]uint32
			for k := range 4 {
				fv[k], iv[k] = f(a(3+k)), uint32(int64(num(a(3+k))))
			}
			kind := map[string]gpu.ValueKind{"f": gpu.FloatValues, "i": gpu.IntValues, "u": gpu.UintValues}[str(a(2))]
			g.ClearBuffer(u(a(0)), n(a(1)), kind, fv, iv, f(a(7)), int32(n(a(8))))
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
		case "samples":
			return r.val(g.Samples(g.DrawFramebuffer())), nil
		case "uniformLayouts":
			var out [][]any
			for _, l := range g.UniformLayouts(u(a(0))) {
				out = append(out, []any{l.Block, l.Offset, l.ArrayStride, l.MatrixStride, l.RowMajor})
			}
			return r.val(out), nil
		case "uniformBlocks":
			var out [][]any
			for _, b := range g.UniformBlocks(u(a(0))) {
				out = append(out, []any{b.Name, b.Size, b.Binding, b.Vertex, b.Fragment, b.Uniforms})
			}
			return r.val(out), nil
		case "uniformBlockBinding":
			g.UniformBlockBinding(u(a(0)), n(a(1)), n(a(2)))
		case "bindBufferRange":
			g.BindBufferRange(u(a(0)), n(a(1)), u(a(2)), n(a(3)), n(a(4)))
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
			g.TexParameter(u(a(0)), u(a(1)), f(a(2)))
		case "texParam":
			if v, ok := g.TexParam(u(a(0)), u(a(1))); ok {
				return r.val(v), nil
			}
			return r.val(nil), nil
		case "texImage", "texSubImage":
			// target, level, internal, x, y, z, w, h, d, format, type,
			// source kind, source.
			target, level, internal := u(a(0)), n(a(1)), u(a(2))
			x, y, z, w, h, d := n(a(3)), n(a(4)), n(a(5)), n(a(6)), n(a(7)), n(a(8))
			format, typ := u(a(9)), u(a(10))
			src := gpu.Source{Kind: gpu.Array}
			switch str(a(11)) {
			case "data":
				src.Pix = bytes(a(12))
			case "bytes":
				src = gpu.Source{Pix: bytes(a(12)), Kind: gpu.Bytes, Stride: 4 * w}
				if len(src.Pix) < src.Stride*h {
					return undef, nil
				}
			case "image":
				p, iw, ih, st, err := r.anyNode(uint32(num(a(12)))).ImagePixels()
				if err != nil {
					return undef, nil
				}
				src, w, h, d = gpu.Source{Pix: p, Kind: gpu.PremultipliedBytes, Stride: st}, iw, ih, 1
			case "video":
				p, iw, ih := r.videoTexture(r.anyNode(uint32(num(a(12)))))
				if p == nil {
					return undef, nil
				}
				src, w, h, d = gpu.Source{Pix: p, Kind: gpu.PremultipliedBytes, Stride: 4 * iw}, iw, ih, 1
			case "canvas":
				r.snapshot(uint32(num(a(12))))
				cx := r.anyNode(uint32(num(a(12)))).Canvas2D()
				if cx == nil {
					return undef, nil
				}
				sf := cx.Surface()
				src, w, h, d = gpu.Source{Pix: sf.Pix(), Kind: gpu.PremultipliedBytes, Stride: sf.Stride()}, sf.W, sf.H, 1
			}
			if op == "texImage" {
				g.TexImage(target, level, internal, w, h, d, format, typ, src)
			} else {
				g.TexSubImage(target, level, x, y, z, w, h, d, format, typ, src)
			}
		case "texStorage":
			g.TexStorage(u(a(0)), n(a(1)), u(a(2)), n(a(3)), n(a(4)), n(a(5)))
		case "generateMipmap":
			g.GenerateMipmap(u(a(0)))
		case "copyTexImage":
			g.CopyTexImage(u(a(0)), n(a(1)), u(a(2)), n(a(3)), n(a(4)), n(a(5)), n(a(6)))
		case "copyTexSubImage":
			g.CopyTexSubImage(u(a(0)), n(a(1)), n(a(2)), n(a(3)), n(a(4)), n(a(5)), n(a(6)), n(a(7)), n(a(8)))
		case "unpack":
			g.SetUnpack(n(a(0)), n(a(1)), n(a(2)), n(a(3)), n(a(4)), n(a(5)))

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
			g.RenderbufferStorage(u(a(0)), u(a(1)), n(a(2)), n(a(3)), n(a(4)))
		case "framebufferTextureLayer":
			g.FramebufferTextureLayer(u(a(0)), u(a(1)), u(a(2)), n(a(3)), n(a(4)))
		case "drawBuffers":
			var bufs []uint32
			for _, v := range i32s(bytes(a(0))) {
				bufs = append(bufs, uint32(v))
			}
			g.DrawBuffers(bufs)
		case "drawBuffer":
			return r.val(g.DrawBuffer(n(a(0)))), nil
		case "readBuffer":
			g.ReadBuffer(u(a(0)))
		case "readBufferOf":
			return r.val(g.ReadBufferOf()), nil
		case "renderbufferParameter":
			if u(a(0)) != gpu.Renderbuffer {
				return undef, nil
			}
			if v, ok := g.RenderbufferParam(u(a(1))); ok {
				return r.val(v), nil
			}

		case "draw":
			g.Draw(u(a(0)), n(a(1)), n(a(2)), b(a(3)), u(a(4)), max(n(a(5)), 1))
		case "tfVaryings":
			var names []string
			if s := str(a(1)); s != "" {
				names = strings.Split(s, "\n")
			}
			g.TransformFeedbackVaryings(u(a(0)), names, b(a(2)))
		case "tfVarying":
			name, typ, size, ok := g.TFVarying(u(a(0)), n(a(1)))
			if !ok {
				return r.val(nil), nil
			}
			return r.val([]any{name, typ, size}), nil
		case "tfCount":
			k, separate := g.TFCount(u(a(0)))
			return r.val([]any{k, separate}), nil
		case "capture":
			var binds []gpu.TFBinding
			v := i32s(bytes(a(4)))
			for i := 0; i+2 < len(v); i += 3 {
				binds = append(binds, gpu.TFBinding{Buffer: uint32(v[i]), Offset: int(v[i+1]), Size: int(v[i+2])})
			}
			return r.val(g.Capture(u(a(0)), n(a(1)), n(a(2)), max(n(a(3)), 1), binds, n(a(5)))), nil
		case "readPixels":
			return r.vm.NewArrayBuffer(g.ReadPixels(n(a(0)), n(a(1)), n(a(2)), n(a(3)), u(a(4)), u(a(5))))
		}
		return undef, nil
	})
}

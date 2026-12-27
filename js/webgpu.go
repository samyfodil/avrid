package js

import (
	"github.com/samyfodil/avrid/gpu"
	wjs "github.com/samyfodil/warp/js"
)

// presentGPU copies each WebGPU canvas drawn on since it was last shown
// into its bitmap, as presentGL does WebGL's.
func (r *Runtime) presentGPU() {
	for ref, c := range r.gpuCanvas {
		if c.Dirty {
			r.copyGPU(ref, c, c.Present)
		}
	}
}

func (r *Runtime) copyGPU(ref uint32, c *gpu.Canvas, copy func([]byte, int) error) {
	cx := r.anyNode(ref).Canvas2D()
	if cx == nil {
		return
	}
	s := cx.Surface()
	if w, h := c.Size(); s.W != w || s.H != h || s.Pix() == nil {
		c.Dirty = false
		return
	}
	if err := copy(s.Pix(), s.Stride()); err != nil {
		r.report(err)
		return
	}
	s.Drew()
}

func (r *Runtime) closeGPU() {
	if r.wgpu != nil {
		r.wgpu.Close()
		r.wgpu = nil
	}
	r.gpuCanvas = nil
}

// webgpuHost adds gpu, through which webgpu.js's objects work: gpu(op,
// ...args), an object's number, or the error's message as a string.
func (r *Runtime) webgpuHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	set("gpu", func(c wjs.FunctionCall) (wjs.Value, error) {
		num := func(i int) float64 {
			f, err := c.Argument(i).ToNumber()
			if err != nil {
				return 0
			}
			return f
		}
		u := func(i int) uint32 { return uint32(num(i)) }
		u64 := func(i int) uint64 { return uint64(num(i)) }
		str := func(i int) string { return c.Argument(i).String() }
		bytes := func(i int) []byte {
			v, ok := r.vm.Bytes(c.Argument(i))
			if !ok {
				return nil
			}
			return append([]byte(nil), v...)
		}
		op := str(0)
		if r.wgpu == nil {
			g, err := gpu.NewWebGPU()
			if err != nil {
				if op == "adapter" {
					return r.val(nil), nil
				}
				return r.val(err.Error()), nil
			}
			r.wgpu = g
		}
		g := r.wgpu
		id := func(id uint32, err error) (wjs.Value, error) {
			if err != nil {
				return r.val(err.Error()), nil
			}
			return r.val(id), nil
		}
		done := func(err error) (wjs.Value, error) {
			if err != nil {
				return r.val(err.Error()), nil
			}
			return undef, nil
		}
		canvas := func() *gpu.Canvas { return r.gpuCanvas[u(1)] }
		switch op {
		case "adapter":
			return r.val(g.Backend), nil
		case "features":
			return r.val([]any{"timestamp-query"}), nil
		case "shader":
			return id(g.CreateShaderModule(str(1)))
		case "buffer":
			return id(g.CreateBuffer(u64(1), u(2)))
		case "writeBuffer":
			return done(g.WriteBuffer(u(1), u64(2), bytes(3)))
		case "readBuffer":
			b, err := g.ReadBuffer(u(1), u64(2), u64(3))
			if err != nil {
				return r.val(err.Error()), nil
			}
			return r.vm.NewArrayBuffer(b)
		case "texture":
			return id(g.CreateTexture(str(1)))
		case "writeTexture":
			return done(g.WriteTexture(u(1), u(2), [3]uint32{u(3), u(4), u(5)}, bytes(6), u64(7), u(8), u(9), [3]uint32{u(10), u(11), u(12)}))
		case "view":
			return id(g.CreateView(u(1), str(2)))
		case "sampler":
			return id(g.CreateSampler(str(1)))
		case "bindGroupLayout":
			return id(g.CreateBindGroupLayout(str(1)))
		case "pipelineLayout":
			return id(g.CreatePipelineLayout(str(1)))
		case "bindGroup":
			return id(g.CreateBindGroup(str(1)))
		case "renderPipeline":
			return id(g.CreateRenderPipeline(str(1)))
		case "computePipeline":
			return id(g.CreateComputePipeline(str(1)))
		case "querySet":
			return id(g.CreateQuerySet(str(1), u(2)))
		case "renderBundle":
			return id(g.CreateRenderBundle(str(1)))
		case "copyExternal":
			// texture, mip, x, y, z, source x, y, w, h, flipY, premultiplied,
			// source kind, source, and for bytes their w, h, premultiplied.
			var pix []byte
			var stride, sw, sh int
			var premul bool
			switch str(12) {
			case "bytes":
				sw, sh, premul = int(num(14)), int(num(15)), c.Argument(16).ToBoolean()
				pix, stride = bytes(13), 4*sw
			case "image":
				p, iw, ih, s, err := r.anyNode(u(13)).ImagePixels()
				if err != nil {
					return r.val(err.Error()), nil
				}
				pix, stride, sw, sh, premul = p, s, iw, ih, true
			case "video":
				p, iw, ih := r.videoTexture(r.anyNode(u(13)))
				if p == nil {
					return r.val("webgpu: the video has no frame"), nil
				}
				pix, stride, sw, sh, premul = p, 4*iw, iw, ih, true
			case "canvas":
				r.snapshot(u(13))
				cx := r.anyNode(u(13)).Canvas2D()
				if cx == nil {
					return r.val("webgpu: the canvas has no pixels"), nil
				}
				s := cx.Surface()
				pix, stride, sw, sh, premul = s.Pix(), s.Stride(), s.W, s.H, true
			}
			return done(g.CopyExternal(u(1), u(2), [3]uint32{u(3), u(4), u(5)}, pix, stride, sw, sh, premul, int(num(6)), int(num(7)),
				int(num(8)), int(num(9)), c.Argument(10).ToBoolean(), c.Argument(11).ToBoolean()))
		case "getBindGroupLayout":
			return id(g.BindGroupLayout(u(1), int(num(2))))
		case "submit":
			var bufs []string
			for i := 1; i < len(c.Arguments); i++ {
				bufs = append(bufs, str(i))
			}
			return done(g.Submit(bufs))
		case "release":
			g.Release(u(1))
		case "configure":
			if old := canvas(); old != nil {
				old.Unconfigure()
			}
			if r.gpuCanvas == nil {
				r.gpuCanvas = map[uint32]*gpu.Canvas{}
			}
			r.gpuCanvas[u(1)] = g.Configure(str(2), u(3), c.Argument(4).ToBoolean())
		case "unconfigure":
			if cv := canvas(); cv != nil {
				cv.Unconfigure()
				delete(r.gpuCanvas, u(1))
			}
		case "current":
			cv := canvas()
			cx := r.anyNode(u(1)).Canvas2D()
			if cv == nil || cx == nil {
				return r.val("webgpu: the context is not configured"), nil
			}
			s := cx.Surface()
			return id(cv.Current(s.W, s.H))
		}
		return undef, nil
	})
}

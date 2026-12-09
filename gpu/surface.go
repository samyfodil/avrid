package gpu

import (
	"errors"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"

	"github.com/samyfodil/avrid/window"
)

// Attach makes Present show the compositor's frames in the window h
// names.
func (c *Compositor) Attach(h window.Handle) error {
	var t wgpu.SurfaceTargetUnsafe
	switch h.Kind {
	case window.Xlib:
		t = wgpu.SurfaceTargetFromXlibWindow(h.Display, h.Window)
	case window.Win32:
		t = wgpu.SurfaceTargetFromWindowsHWND(h.Display, h.Window)
	case window.Metal:
		t = wgpu.SurfaceTargetFromMetalLayer(h.Window)
	default:
		return window.ErrUnsupported
	}
	s, err := c.inst.CreateSurfaceUnsafe(t)
	if err != nil {
		return err
	}
	c.detach()
	c.surface = s
	return nil
}

func (c *Compositor) detach() {
	if c.surface != nil {
		c.surface.Release()
		c.surface, c.surfW, c.surfH = nil, 0, 0
	}
}

// configure sizes the surface to the frame, in the first format of the
// ones windows take that it takes.
func (c *Compositor) configure() error {
	var err error
	for _, f := range []gputypes.TextureFormat{gputypes.TextureFormatBGRA8Unorm, gputypes.TextureFormatRGBA8Unorm} {
		err = c.surface.Configure(c.dev, &wgpu.SurfaceConfiguration{Width: uint32(c.W), Height: uint32(c.H), Format: f,
			Usage: gputypes.TextureUsageRenderAttachment, PresentMode: gputypes.PresentModeFifo, AlphaMode: gputypes.CompositeAlphaModeOpaque})
		if err == nil {
			if c.show[f] == nil {
				if c.show[f], err = c.pipeline("show", f); err != nil {
					return err
				}
			}
			c.format, c.surfW, c.surfH = f, c.W, c.H
			return nil
		}
	}
	return err
}

// Present shows the frame last drawn in the window attached.
func (c *Compositor) Present() error {
	if c.surface == nil {
		return errors.New("gpu: no window attached")
	}
	if c.surfW != c.W || c.surfH != c.H {
		if err := c.configure(); err != nil {
			return err
		}
	}
	if err := c.reserve(1); err != nil {
		return err
	}
	st, _, err := c.surface.GetCurrentTexture()
	if err != nil {
		// The window changed size or went: configure again next time.
		c.surfW = 0
		return err
	}
	v, err := st.CreateView(nil)
	if err != nil {
		c.surface.DiscardTexture()
		return err
	}
	defer v.Release()
	bg, err := c.dev.CreateBindGroup(&wgpu.BindGroupDescriptor{Layout: c.bgl, Entries: []wgpu.BindGroupEntry{
		{Binding: 0, Buffer: c.uni, Size: uniSize}, {Binding: 1, TextureView: c.accV}, {Binding: 2, TextureView: c.underV}, {Binding: 3, Sampler: c.nearest},
		{Binding: 4, TextureView: c.underV}}})
	if err != nil {
		c.surface.DiscardTexture()
		return err
	}
	defer bg.Release()
	enc, err := c.dev.CreateCommandEncoder(nil)
	if err != nil {
		c.surface.DiscardTexture()
		return err
	}
	p, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{ColorAttachments: []wgpu.RenderPassColorAttachment{{View: v,
		LoadOp: gputypes.LoadOpClear, StoreOp: gputypes.StoreOpStore}}})
	if err != nil {
		enc.Finish()
		c.surface.DiscardTexture()
		return err
	}
	p.SetPipeline(c.show[c.format])
	p.SetBindGroup(0, bg, nil)
	p.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
	p.End()
	cmd, err := enc.Finish()
	if err != nil {
		c.surface.DiscardTexture()
		return err
	}
	if _, err := c.dev.Queue().Submit(cmd); err != nil {
		c.surface.DiscardTexture()
		return err
	}
	return c.surface.Present(st)
}

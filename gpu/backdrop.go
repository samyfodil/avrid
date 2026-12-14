package gpu

import (
	"bytes"
	"image"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"

	"github.com/samyfodil/avrid/compose"
	"github.com/samyfodil/avrid/kern"
)

// filterBackdrop filters what the frame holds under the backdrop of
// layer l, id, drawn in frame rectangle r, as compose.Draw does: it is
// copied, filtered in the pong textures, and laid back through its mask.
func (c *Compositor) filterBackdrop(id uint64, l *compose.Layer, r image.Rectangle) error {
	b := l.Backdrop
	fr := l.FrameRect(r)
	mw, mh := b.Rect.Dx(), b.Rect.Dy()
	if fr.Empty() || len(b.Mask) < mw*mh {
		return nil
	}
	m, err := c.mask(id, b)
	if err != nil || m == nil {
		return err
	}
	c.endPass()
	c.enc.CopyTextureToTexture(c.acc, c.under, []wgpu.TextureCopy{{
		Source:      wgpu.ImageCopyTexture{Texture: c.acc, Origin: wgpu.Origin3D{X: uint32(fr.Min.X), Y: uint32(fr.Min.Y)}},
		Destination: wgpu.ImageCopyTexture{Texture: c.under, Origin: wgpu.Origin3D{X: uint32(fr.Min.X), Y: uint32(fr.Min.Y)}},
		Size:        wgpu.Extent3D{Width: uint32(fr.Dx()), Height: uint32(fr.Dy()), DepthOrArrayLayers: 1}}})
	at := b.Rect.Min.Sub(l.Src.Min).Add(l.At)
	u := uniforms{rect: [4]int32{int32(fr.Min.X), int32(fr.Min.Y), int32(fr.Max.X), int32(fr.Max.Y)}}
	u.reach[6], u.reach[7] = int32(at.X), int32(at.Y)
	src, next := c.underV, 0
	pass := func(pipe *wgpu.RenderPipeline) error {
		if err := c.draw(c.pongV[next], pipe, src, c.underV, nil, fr, &u); err != nil {
			return err
		}
		src, next = c.pongV[next], 1-next
		return nil
	}
	for _, op := range b.Ops {
		switch {
		case op.Box == 0:
			for k, v := range op.M {
				u.m[k] = min(max(v, -kern.MatrixMax*kern.MatrixOne), kern.MatrixMax*kern.MatrixOne)
			}
			if err := pass(c.matrix); err != nil {
				return err
			}
		case op.Box >= 2:
			_, factor, half := kern.GaussParams(op.Box)
			u.gauss[0], u.gauss[1] = uint32(factor), half
			for k, bx := range kern.GaussBoxes(op.Box) {
				u.reach[2*k], u.reach[2*k+1] = int32(bx[0]), int32(bx[1])
			}
			if err := pass(c.blurRows); err != nil {
				return err
			}
			if err := pass(c.blurCols); err != nil {
				return err
			}
		}
	}
	u.gauss[2] = uint32(b.Alpha)
	return c.draw(c.accV, c.backdrop, src, c.underV, m.v, fr, &u)
}

// mask is the texture of backdrop b's mask, uploaded unless Kept draws,
// nil if it never was.
func (c *Compositor) mask(id uint64, b *compose.Backdrop) (*maskTex, error) {
	w, h := b.Rect.Dx(), b.Rect.Dy()
	m := c.masks[id]
	if m != nil && (m.w != w || m.h != h) {
		if c.kept {
			return nil, nil
		}
		m.v.Release()
		m.t.Release()
		delete(c.masks, id)
		m = nil
	}
	if c.kept {
		if m != nil {
			m.seen = c.frame
		}
		return m, nil
	}
	if m == nil {
		t, v, err := c.texture(w, h, gputypes.TextureUsageCopyDst|gputypes.TextureUsageTextureBinding)
		if err != nil {
			return nil, err
		}
		m = &maskTex{tile: tile{t, v}, w: w, h: h}
		c.masks[id] = m
	}
	m.seen = c.frame
	if mask := b.Mask[:w*h]; m.data == nil || !bytes.Equal(m.data, mask) {
		m.data = append(m.data[:0], mask...)
		px := make([]byte, 4*w*h)
		for i, v := range mask {
			px[4*i] = v
		}
		err := c.dev.Queue().WriteTexture(&wgpu.ImageCopyTexture{Texture: m.t}, px, &wgpu.ImageDataLayout{BytesPerRow: uint32(4 * w), RowsPerImage: uploadRows(h)},
			&wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1})
		if err != nil {
			return nil, err
		}
	}
	return m, nil
}

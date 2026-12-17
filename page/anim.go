package page

import (
	"time"
	"unsafe"

	"github.com/samyfodil/avrid/imgdec"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
)

const (
	// frameInterval is the interval of the frames Chrome's compositor
	// begins at 60 Hz (viz::BeginFrameArgs::DefaultInterval).
	frameInterval = time.Second / 60
	// resyncCutoff is how far behind an image animation may fall before
	// it starts again from its frame rather than catching up
	// (kAnimationResyncCutoff in cc's ImageAnimationController).
	resyncCutoff = 5 * time.Minute
)

// animImage is an animated image the page decoded, whose record, rec,
// keeps its first frame, as canvases and image bitmaps draw it
// (BitmapImage::ImageForDefaultFrame). Once layout draws it, the frames
// it animates through are drawn on a record of their own, img, from the
// file's bytes, n at data; prev is the canvas saved for a frame that
// disposes to the previous one. The rest is the state of cc's
// ImageAnimationController::AnimationState: the frame shown, cur, the
// frame to show, pending, the plays completed, and when the next frame
// is due and the frame it is snapped to. visible is set while the
// display list draws it in the viewport: cc animates only images on
// screen (PictureLayerImpl::ShouldAnimate), from the first frame that
// shows one.
type animImage struct {
	rec, data, img, prev pagemem.Ref
	n                    uint32
	anim                 imgdec.Anim
	cur, pending         int
	completed            int
	started, visible     bool
	next, tick           time.Duration
}

// addAnimation keeps image record rec, decoded from b, which is kept at
// data, to animate if b is an animated image.
func (c *resCache) addAnimation(rec, data pagemem.Ref, b []byte) {
	a, ok := imgdec.Animation(b, c.a)
	if !ok {
		return
	}
	im := (*layout.Image)(c.a.Memory().Ptr(rec))
	if int(im.W) != a.W || int(im.H) != a.H {
		return
	}
	c.anims = append(c.anims, animImage{rec: rec, data: data, n: uint32(len(b)), anim: a})
}

// shown is the record layout draws image record rec with: if rec is an
// animated image's, that of its animation.
func (c *resCache) shown(rec pagemem.Ref, scratch *pagemem.Arena) pagemem.Ref {
	if rec == 0 {
		return 0
	}
	for i := range c.anims {
		m := &c.anims[i]
		if m.rec != rec {
			continue
		}
		if m.img == 0 {
			c.animate(m, scratch)
		}
		return m.img
	}
	return rec
}

// animate gives m a record of its own, showing its first frame.
func (c *resCache) animate(m *animImage, scratch *pagemem.Arena) {
	mem := c.a.Memory()
	size := uint32(4 * (m.anim.W + 1) * (m.anim.H + 1))
	m.img = c.a.Alloc(uint32(unsafe.Sizeof(layout.Image{})), 8)
	im := (*layout.Image)(mem.Ptr(m.img))
	first := (*layout.Image)(mem.Ptr(m.rec))
	im.W, im.H, im.Pix = first.W, first.H, c.a.AllocUninit(size, 16)
	c.version(im)
	c.sources[m.img] = c.sources[m.rec]
	if m.anim.Previous() {
		m.prev = c.a.AllocUninit(size, 16)
	}
	pix := mem.Slice(im.Pix, size)
	var prev []byte
	if m.prev != 0 {
		prev = mem.Slice(m.prev, size)
	}
	mark := scratch.Mark()
	defer scratch.Release(mark)
	if m.anim.Draw(mem.Slice(m.data, m.n), 0, pix, prev, scratch) != nil {
		copy(pix, mem.Slice(first.Pix, size))
	}
}

// version gives record im a new version, one no canvas's has.
func (c *resCache) version(im *layout.Image) {
	c.vers = (c.vers + 1) &^ (1 << 31)
	im.Ver = 1<<31 | c.vers
}

// imagesShown notes which animated images the page shows in its
// viewport, in its document or in those of its about:blank frames.
func (p *Page) imagesShown() {
	c := p.opt.cache
	for i := range c.anims {
		c.anims[i].visible = false
	}
	cw, ch := p.ClientSize()
	view := [4]float64{float64(p.scrollX), float64(p.scroll), float64(p.scrollX + cw), float64(p.scroll + ch)}
	p.imagesIn(c, view)
	for _, v := range p.frameViews {
		if v == nil {
			continue
		}
		ox, oy, ok := p.docOrigin(v.root)
		if !ok {
			continue
		}
		// The page's viewport where v's content is, in v's viewport.
		x, y := float64(v.scrollX)-ox, float64(v.scroll)-oy
		vw, vh := v.ClientSize()
		in := intersect([4]float64{view[0] + x, view[1] + y, view[2] + x, view[3] + y},
			[4]float64{float64(v.scrollX), float64(v.scroll), float64(v.scrollX + vw), float64(v.scroll + vh)})
		if in[2] > in[0] && in[3] > in[1] {
			v.in(func() { v.imagesIn(c, in) })
		}
	}
}

// imagesIn notes which of c's animated images p's display list draws in
// view inside their clips: by its image commands, or by the elements'
// images it lists, for those it draws scaled down from a copy.
func (p *Page) imagesIn(c *resCache, view [4]float64) {
	if p.list == nil {
		return
	}
	var h *hitter
	for i, x := range p.list.Cmds.Slice() {
		var refs [2]pagemem.Ref
		switch x.Kind {
		case layout.CmdImage:
			refs[0] = x.Mask
		case layout.CmdImageXf:
			refs[0] = (*layout.ImageXf)(p.mem.Ptr(x.Mask)).Img
		case layout.CmdShape:
			if sh := (*layout.Shape)(p.mem.Ptr(x.Mask)); sh.FillImage != 0 {
				refs = [2]pagemem.Ref{sh.Fill, sh.Base}
			}
		}
		if refs[0] == 0 {
			continue
		}
		r := [4]float64{float64(x.X), float64(x.Y), float64(x.X + x.W), float64(x.Y + x.H)}
		if x.Clip != 0 {
			k := p.list.Clips.At(int(x.Clip - 1))
			r = intersect(r, [4]float64{float64(k.X0), float64(k.Y0), float64(k.X1), float64(k.Y1)})
		}
		for _, ref := range refs {
			for j := range c.anims {
				m := &c.anims[j]
				if ref == 0 || m.img != ref || m.visible {
					continue
				}
				if h == nil {
					h = p.placing()
				}
				m.visible = r[2] > r[0] && r[3] > r[1] && overlaps(h.place(uint32(i), r), view)
			}
		}
	}
	cmds := p.list.Cmds.Slice()
	for _, md := range p.list.Media.Slice() {
		for j := range c.anims {
			m := &c.anims[j]
			if m.img != md.Image || m.visible {
				continue
			}
			if h == nil {
				h = p.placing()
			}
			b := &cmds[md.Box]
			x, y := float64(b.X), float64(b.Y)
			r := intersect([4]float64{x + float64(md.Rect[0]), y + float64(md.Rect[1]), x + float64(md.Rect[2]), y + float64(md.Rect[3])},
				[4]float64{x + float64(md.Clip[0]), y + float64(md.Clip[1]), x + float64(md.Clip[2]), y + float64(md.Clip[3])})
			if r[2] > r[0] && r[3] > r[1] {
				r = p.clipBox(h, int(md.Box), h.place(md.Box, r))
				m.visible = r[2] > r[0] && r[3] > r[1] && overlaps(r, view)
			}
		}
	}
}

// animating reports whether an image animation shown will show another
// frame.
func (c *resCache) animating() bool {
	for i := range c.anims {
		if m := &c.anims[i]; m.visible && (!m.started || m.shouldAnimate()) {
			return true
		}
	}
	return false
}

// animateImages moves the animations of the images the page shows to its
// time, starting those not started, drawing the frames they show now,
// and paints them again. It runs after the render a change of time
// brings, if one does, as cc animates images on the tree a frame
// activates.
func (p *Page) animateImages() {
	c := p.opt.cache
	if c != &p.cache || len(c.anims) == 0 {
		return
	}
	p.imagesShown()
	changed := false
	for i := range c.anims {
		m := &c.anims[i]
		if !m.visible || !m.advance(p.now) {
			continue
		}
		if c.draw(m, &p.scratch) {
			changed = true
		}
	}
	if !changed {
		return
	}
	copied := p.list == nil || p.list.Copied
	for _, v := range p.frameViews {
		copied = copied || v != nil && v.list != nil && v.list.Copied
	}
	if copied {
		p.changed()
		return
	}
	p.repaint = true
}

// draw draws m's pending frame on its record, from its current one or
// from the first, and gives the record a new version. It reports false
// if a frame failed to decode, which leaves the frame shown as it was.
func (c *resCache) draw(m *animImage, scratch *pagemem.Arena) bool {
	mem := c.a.Memory()
	im := (*layout.Image)(mem.Ptr(m.img))
	size := uint32(4 * (m.anim.W + 1) * (m.anim.H + 1))
	pix := mem.Slice(im.Pix, size)
	var prev []byte
	if m.prev != 0 {
		prev = mem.Slice(m.prev, size)
	}
	from := m.cur + 1
	if m.pending < m.cur {
		from = 0
	}
	src := mem.Slice(m.data, m.n)
	mark := scratch.Mark()
	for i := from; i <= m.pending; i++ {
		err := m.anim.Draw(src, i, pix, prev, scratch)
		scratch.Release(mark)
		if err != nil {
			m.pending = m.cur
			return false
		}
		m.cur = i
	}
	c.version(im)
	return true
}

// duration is how long frame i shows, as Blink has it: a delay of 10 ms
// or less is taken as 100 ms (DeferredImageDecoder::FrameDurationAtIndex).
func (m *animImage) duration(i int) time.Duration {
	d := time.Duration(m.anim.Frames.At(i).Duration) * time.Millisecond
	if d <= 10*time.Millisecond {
		return 100 * time.Millisecond
	}
	return d
}

// shouldAnimate is cc's AnimationState::ShouldAnimate: whether the
// animation has plays left.
func (m *animImage) shouldAnimate() bool {
	return m.anim.Plays == 0 || m.completed < m.anim.Plays
}

// snap is the time of the frame, of frames frameInterval apart one of
// which begins at t, that a frame due at d shows in: the last to begin
// at d or before (SnappedTickTimeFromFrameTime in cc).
func snap(t, d time.Duration) time.Duration {
	off := (t - d) % frameInterval
	if off > 0 {
		off -= frameInterval
	}
	return d + off
}

// advance moves the animation to the frame that begins at t, as cc's
// AnimationState::AdvanceFrame does: the animation starts at the first
// frame drawn after it is added, each frame is due when the ones before
// it have shown for their durations, and it shows in the frame snapped
// to that time, catching up on the frames it missed. It reports whether
// the frame to show changed.
func (m *animImage) advance(t time.Duration) bool {
	if !m.started {
		m.started = true
		m.next = t + m.duration(0)
		m.tick = snap(t, m.next)
	}
	if !m.shouldAnimate() || t < m.tick {
		return false
	}
	end := t + frameInterval
	if t-m.next > resyncCutoff {
		m.next = t + m.duration(m.pending)
		m.tick = max(snap(t, m.next), end)
		return false
	}
	was := m.pending
	last := m.anim.Frames.Len() - 1
	for at := m.tick; at < end && m.shouldAnimate(); {
		i := (m.pending + 1) % m.anim.Frames.Len()
		at += m.duration(i)
		next := m.next + m.duration(i)
		// Behind at the end of the first play, the animation starts
		// again rather than skip frames to catch up.
		if i == 0 && m.completed == 1 && next <= t {
			m.pending, m.completed = 0, 0
			m.next = t + m.duration(0)
			m.tick = max(snap(t, m.next), end)
			break
		}
		m.pending, m.next = i, next
		m.tick = snap(t, m.next)
		if i == last {
			m.completed++
		}
	}
	return m.pending != was
}

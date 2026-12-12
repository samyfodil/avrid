package browser

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"math"

	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
)

// ImageOptions change how a screenshot is encoded.
type ImageOptions struct {
	// JPEG encodes it as a JPEG of Quality, 1 to 100 (0: 80), rather than
	// a PNG.
	JPEG    bool
	Quality int
	// Caret shows the caret of a focused text field or editable content,
	// which a screenshot hides, as Playwright's does.
	Caret bool
	// Mask covers what these locators find, as Playwright's mask does:
	// with boxes of MaskColor (#F0F unless set) at their bounding client
	// rects, in a pane over the page their documents show.
	Mask      []*Locator
	MaskColor string
	// Style is a style sheet put in the page's documents and their open
	// shadow roots while the screenshot is taken.
	Style string
	// DisableAnimations finishes the animations getAnimations lists that
	// end while the screenshot is taken and cancels the others, playing
	// them again from the start once it is taken, as Playwright's
	// animations "disabled" does. Only those scripts make are listed yet,
	// not CSS animations and transitions.
	DisableAnimations bool
	// OmitBackground takes a PNG transparent where the page has no
	// background of its own, its text then grayscale antialiased, as
	// Chrome draws it with its default background made transparent.
	OmitBackground bool
}

// ScreenshotOptions change what Page.Screenshot takes, as Playwright's
// do.
type ScreenshotOptions struct {
	ImageOptions
	// FullPage takes the whole document rather than the viewport, as far
	// as MaxHeight: as Chrome takes it, the page as it shows it scrolled
	// where it is, its fixed and sticky boxes where the viewport puts
	// them, and no scroll bar.
	FullPage bool
	// Clip takes only this part, in CSS px, of the viewport, or with
	// FullPage of the document.
	Clip *Box
	// MaxHeight is the most px of the document a FullPage screenshot
	// takes (0: 16384).
	MaxHeight int
}

// defaultMaxHeight is ScreenshotOptions.MaxHeight's default.
const defaultMaxHeight = 16384

// Screenshot is the page as it shows it now, its viewport unless the
// options say otherwise, a PNG or a JPEG: drawn again first if it
// changed, as Chrome draws a frame for it.
func (p *Page) Screenshot(ctx context.Context, opts ...ScreenshotOptions) ([]byte, error) {
	o := first(opts)
	if ch := p.c.child; ch != nil {
		res, err := act(ctx, ch, p, ch.client.Screenshot, &browserv1.ScreenshotRequest{PageId: p.id, Options: o.wire()})
		return res.GetImage(), err
	}
	ctx, cancel := bounded(ctx, p.c.opt.ActionTimeout)
	defer cancel()
	var img *image.RGBA
	err := p.do(ctx, func(t *Tab) (func() (bool, error), error) {
		var err error
		img, err = t.shot(o)
		return nil, err
	})
	if err != nil {
		return nil, err
	}
	return encodeShot(img, o.ImageOptions)
}

// Screenshot is the element l finds, as Playwright's locator.screenshot
// takes it: once it is visible, scrolled into view if it is not, the
// part of the page its box covers, widened to whole px, as Page's
// FullPage screenshot would show it.
func (l *Locator) Screenshot(ctx context.Context, opts ...ImageOptions) ([]byte, error) {
	return l.p.elementShot(ctx, l.target(), first(opts))
}

func (p *Page) elementShot(ctx context.Context, tg target, o ImageOptions) ([]byte, error) {
	if ch := p.c.child; ch != nil {
		res, err := act(ctx, ch, p, ch.client.Screenshot, &browserv1.ScreenshotRequest{PageId: p.id,
			Options: ScreenshotOptions{ImageOptions: o}.wire(), Target: tg.wire()})
		return res.GetImage(), err
	}
	var img *image.RGBA
	err := p.act(ctx, "screenshot", tg, visible, nil, func(t *Tab, n page.Node, _, _ float64) (waiting, error) {
		restore, err := t.readyShot(o)
		defer restore()
		if err != nil {
			return "", err
		}
		n.ScrollIntoView(page.ScrollCenterIfNeeded, page.ScrollCenterIfNeeded)
		x, y, w, h, ok := n.Bounds()
		if !ok || w == 0 || h == 0 {
			return "the element has no box", nil
		}
		x, y = topPoint(t.rt, n, x, y)
		const e = 1e-3
		r := image.Rect(int(math.Floor(x+e)), int(math.Floor(y+e)), int(math.Ceil(x+w-e)), int(math.Ceil(y+h-e)))
		defer t.clear(o)()
		if err := t.mask(o); err != nil {
			return "", err
		}
		show := t.hideCaret(o.Caret)
		defer show()
		img = t.document(r)
		return "", nil
	})
	if err != nil {
		return nil, err
	}
	return encodeShot(img, o)
}

// shot is the screenshot o asks for, of the page as it shows it now,
// rendered again if it changed.
func (t *Tab) shot(o ScreenshotOptions) (*image.RGBA, error) {
	restore, err := t.readyShot(o.ImageOptions)
	defer restore()
	if err != nil {
		return nil, err
	}
	show := t.hideCaret(o.Caret)
	defer show()
	pg := t.rt.Page()
	if !o.FullPage {
		defer t.clear(o.ImageOptions)()
		if err := t.mask(o.ImageOptions); err != nil {
			return nil, err
		}
		// Chrome takes it from a frame it draws for it.
		if t.rt.WantsFrame() {
			if err := t.rt.Frame(); err != nil {
				return nil, err
			}
		}
		t.show()
		t.rt.Presented()
		w, h := pg.Viewport()
		r := image.Rect(0, 0, w, h)
		if o.Clip != nil {
			var err error
			if r, err = clip(*o.Clip, r); err != nil {
				return nil, err
			}
		}
		return crop(t.frame, r.Add(image.Pt(0, t.barH()))), nil
	}
	// Playwright measures the document first; Chrome then lays it out
	// with no scroll bars to capture it.
	w, h := pg.ScrollSize()
	defer t.clear(o.ImageOptions)()
	if err := t.mask(o.ImageOptions); err != nil {
		return nil, err
	}
	pg.HideBars(true)
	defer pg.HideBars(false)
	max := o.MaxHeight
	if max <= 0 {
		max = defaultMaxHeight
	}
	r := image.Rect(0, 0, w, min(h, max))
	if o.Clip != nil {
		var err error
		if r, err = clip(*o.Clip, r); err != nil {
			return nil, err
		}
	}
	return t.document(r), nil
}

// readyShot readies the tab's windows for a screenshot of o as Playwright
// readies its frames, returning how to put them back, mask and all.
func (t *Tab) readyShot(o ImageOptions) (restore func(), err error) {
	if o.Style == "" && !o.DisableAnimations && len(o.Mask) == 0 {
		return func() {}, nil
	}
	restore = func() {
		// What a window throws putting itself back leaves it as it is.
		for _, w := range t.windows() {
			w.Runtime.RestoreShot(w.Document)
		}
	}
	if o.Style == "" && !o.DisableAnimations {
		return restore, nil
	}
	for _, w := range t.windows() {
		if err := w.Runtime.PrepareShot(w.Document, o.Style, o.DisableAnimations); err != nil {
			return restore, err
		}
	}
	return restore, nil
}

// clear leaves the page's canvas transparent for a PNG of o that omits
// the background, as Playwright has Chrome's default background made
// transparent, returning how to put it back.
func (t *Tab) clear(o ImageOptions) (restore func()) {
	if !o.OmitBackground || o.JPEG {
		return func() {}
	}
	pg := t.rt.Page()
	pg.SetTransparent(true)
	return func() { pg.SetTransparent(false) }
}

// mask lays o's mask over what its locators find now, in each window
// that holds some of it.
func (t *Tab) mask(o ImageOptions) error {
	if len(o.Mask) == 0 {
		return nil
	}
	color := o.MaskColor
	if color == "" {
		color = "#F0F"
	}
	type win struct {
		rt  *js.Runtime
		doc page.Node
		els []page.Node
	}
	var ws []win
	for _, l := range o.Mask {
		ns, err := l.query(t)
		if err != nil {
			return err
		}
		for _, n := range ns {
			rt, ok := scriptedBy(t.rt, n)
			if !ok {
				continue
			}
			doc, i := docOf(n), 0
			for i < len(ws) && ws[i].doc != doc {
				i++
			}
			if i == len(ws) {
				ws = append(ws, win{rt: rt, doc: doc})
			}
			ws[i].els = append(ws[i].els, n)
		}
	}
	for _, w := range ws {
		if err := w.rt.MaskShot(w.doc, w.els, color); err != nil {
			return err
		}
	}
	return nil
}

// windows are the tab's windows: its own, then those of its frames at
// any depth.
func (t *Tab) windows() []js.Window {
	ws := []js.Window{{Document: t.rt.Page().Document(), Runtime: t.rt}}
	for i := 0; i < len(ws); i++ {
		for _, el := range iframes(ws[i].Document) {
			if w, ok := ws[i].Runtime.FrameWindow(el, false); ok {
				ws = append(ws, w)
			}
		}
	}
	return ws
}

// document is part r of the page's document, as it shows it scrolled
// where it is.
func (t *Tab) document(r image.Rectangle) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	t.rt.Page().DrawDocument(img, image.Point{}, r)
	return img
}

// hideCaret hides the caret of a focused text field or editable content
// unless show is set, returning how to show it again.
func (t *Tab) hideCaret(show bool) (restore func()) {
	if show {
		return func() {}
	}
	pg := t.rt.Page()
	pg.HideCaret(true)
	return func() { pg.HideCaret(false) }
}

// clip is c, CSS px, within r, whole px: trimmed to r as Playwright trims
// a clip, its size cut to whole px as Playwright cuts it, and its corner
// rounded as Chrome rounds it. It is an error if nothing is left of it.
func clip(c Box, r image.Rectangle) (image.Rectangle, error) {
	in := func(v, lo, hi float64) float64 { return math.Max(lo, math.Min(v, hi)) }
	x0, y0 := in(c.X, 0, float64(r.Dx())), in(c.Y, 0, float64(r.Dy()))
	x1, y1 := in(c.X+c.Width, 0, float64(r.Dx())), in(c.Y+c.Height, 0, float64(r.Dy()))
	x, y := int(math.Floor(x0+0.5)), int(math.Floor(y0+0.5))
	w, h := int(math.Floor(x1-x0+1e-3)), int(math.Floor(y1-y0+1e-3))
	out := image.Rect(x, y, x+w, y+h).Intersect(image.Rect(0, 0, r.Dx(), r.Dy()))
	if out.Empty() {
		return image.Rectangle{}, errors.New("browser: the clip is empty or outside the screenshot")
	}
	return out.Add(r.Min), nil
}

// crop is part r of img, a copy.
func crop(img *image.RGBA, r image.Rectangle) *image.RGBA {
	r = r.Intersect(img.Rect)
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(out.Pix[(y-r.Min.Y)*out.Stride:][:4*r.Dx()], img.Pix[img.PixOffset(r.Min.X, y):][:4*r.Dx()])
	}
	return out
}

// encodeShot is img encoded as o says.
func encodeShot(img *image.RGBA, o ImageOptions) ([]byte, error) {
	var b bytes.Buffer
	if o.JPEG {
		q := o.Quality
		if q <= 0 {
			q = 80
		}
		err := jpeg.Encode(&b, img, &jpeg.Options{Quality: min(q, 100)})
		return b.Bytes(), err
	}
	err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, straight(img))
	return b.Bytes(), err
}

// straight is img, or with translucent pixels its colors unpremultiplied
// as Chrome's PNG encoder has Skia's raster pipeline do it, in float32:
// each byte times 1/255, the color times 1/alpha, and back to a byte
// rounded half to even.
func straight(img *image.RGBA) image.Image {
	if img.Opaque() {
		return img
	}
	const byteUnit = float32(1.0 / 255)
	n := image.NewNRGBA(img.Rect)
	w := 4 * img.Rect.Dx()
	for y := range img.Rect.Dy() {
		src, dst := img.Pix[y*img.Stride:][:w], n.Pix[y*n.Stride:][:w]
		copy(dst, src)
		for i := 0; i < w; i += 4 {
			if a := src[i+3]; a != 0 && a != 255 {
				scale := 1 / float32(float32(a)*byteUnit)
				for k := range 3 {
					v := min(float32(float32(float32(src[i+k])*byteUnit)*scale), 1)
					dst[i+k] = byte(math.RoundToEven(float64(float32(v * 255))))
				}
			}
		}
	}
	return n
}

// wire is o as the child process takes it.
func (o ScreenshotOptions) wire() *browserv1.ScreenshotOptions {
	w := &browserv1.ScreenshotOptions{FullPage: o.FullPage, Jpeg: o.JPEG, Quality: int32(o.Quality),
		MaxHeight: int32(o.MaxHeight), Caret: o.Caret, MaskColor: o.MaskColor, Style: o.Style,
		DisableAnimations: o.DisableAnimations, OmitBackground: o.OmitBackground}
	for _, l := range o.Mask {
		w.Mask = append(w.Mask, l.target().wire())
	}
	if c := o.Clip; c != nil {
		w.Clipped, w.X, w.Y, w.Width, w.Height = true, c.X, c.Y, c.Width, c.Height
	}
	return w
}

// screenshotOptions are the ScreenshotOptions w gives, for page p.
func screenshotOptions(p *Page, w *browserv1.ScreenshotOptions) (ScreenshotOptions, error) {
	o := ScreenshotOptions{ImageOptions: ImageOptions{JPEG: w.GetJpeg(), Quality: int(w.GetQuality()), Caret: w.GetCaret(),
		MaskColor: w.GetMaskColor(), Style: w.GetStyle(), DisableAnimations: w.GetDisableAnimations(),
		OmitBackground: w.GetOmitBackground()},
		FullPage: w.GetFullPage(), MaxHeight: int(w.GetMaxHeight())}
	if w.GetClipped() {
		o.Clip = &Box{w.GetX(), w.GetY(), w.GetWidth(), w.GetHeight()}
	}
	for _, m := range w.GetMask() {
		tg, err := fromWire(p, m)
		if err != nil {
			return o, err
		}
		if tg.loc == nil {
			return o, errors.New("browser: a mask is not a locator")
		}
		o.Mask = append(o.Mask, tg.loc)
	}
	return o, nil
}

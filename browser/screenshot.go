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
		n.ScrollIntoView(page.ScrollCenterIfNeeded, page.ScrollCenterIfNeeded)
		x, y, w, h, ok := n.Bounds()
		if !ok || w == 0 || h == 0 {
			return "the element has no box", nil
		}
		x, y = topPoint(t.rt, n, x, y)
		const e = 1e-3
		r := image.Rect(int(math.Floor(x+e)), int(math.Floor(y+e)), int(math.Ceil(x+w-e)), int(math.Ceil(y+h-e)))
		restore := t.hideCaret(o.Caret)
		defer restore()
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
	restore := t.hideCaret(o.Caret)
	defer restore()
	pg := t.rt.Page()
	if !o.FullPage {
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
	err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, img)
	return b.Bytes(), err
}

// wire is o as the child process takes it.
func (o ScreenshotOptions) wire() *browserv1.ScreenshotOptions {
	w := &browserv1.ScreenshotOptions{FullPage: o.FullPage, Jpeg: o.JPEG, Quality: int32(o.Quality),
		MaxHeight: int32(o.MaxHeight), Caret: o.Caret}
	if c := o.Clip; c != nil {
		w.Clipped, w.X, w.Y, w.Width, w.Height = true, c.X, c.Y, c.Width, c.Height
	}
	return w
}

// screenshotOptions are the ScreenshotOptions w gives.
func screenshotOptions(w *browserv1.ScreenshotOptions) ScreenshotOptions {
	o := ScreenshotOptions{ImageOptions: ImageOptions{JPEG: w.GetJpeg(), Quality: int(w.GetQuality()), Caret: w.GetCaret()},
		FullPage: w.GetFullPage(), MaxHeight: int(w.GetMaxHeight())}
	if w.GetClipped() {
		o.Clip = &Box{w.GetX(), w.GetY(), w.GetWidth(), w.GetHeight()}
	}
	return o
}

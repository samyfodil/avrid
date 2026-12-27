package js

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"strings"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/scan"
	wjs "github.com/samyfodil/warp/js"
)

// canvasObjs are the Path2D, CanvasGradient and CanvasPattern objects
// scripts made, by the number their JS object keeps.
type canvasObjs struct {
	last  uint32
	paths map[uint32]*canvas.Path
	grads map[uint32]*canvas.Gradient
	pats  map[uint32]*canvas.Pattern
}

func (o *canvasObjs) id() uint32 {
	o.last++
	return o.last
}

// Context properties scripts set, as canvasSet takes them.
const (
	cvLineWidth = iota
	cvMiterLimit
	cvAlpha
	cvShadowBlur
	cvShadowX
	cvShadowY
	cvDashOffset
	cvCap
	cvJoin
	cvOp
	cvAlign
	cvBaseline
	cvRTL
	cvSmoothing
	cvShadowColor
	cvLetterSpacing
	cvWordSpacing
	cvQuality
)

// canvasHost adds the host functions web.js's canvas calls.
func (r *Runtime) canvasHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	o := &r.cv
	o.paths = map[uint32]*canvas.Path{}
	o.grads = map[uint32]*canvas.Gradient{}
	o.pats = map[uint32]*canvas.Pattern{}
	undef := wjs.Value{}
	num := func(c wjs.FunctionCall, i int) float64 {
		f, err := c.Argument(i).ToNumber()
		if err != nil {
			return math.NaN()
		}
		return f
	}
	u32 := func(c wjs.FunctionCall, i int) uint32 { return uint32(num(c, i)) }
	ctx := func(c wjs.FunctionCall) *canvas.Context { return r.anyNode(u32(c, 0)).Canvas2D() }
	// path is argument i's path: a Path2D's, or for 0 the context's.
	path := func(c wjs.FunctionCall, cx *canvas.Context, i int) *canvas.Path {
		if id := u32(c, i); id != 0 {
			return o.paths[id]
		}
		if cx == nil {
			return nil
		}
		return &cx.Path
	}
	rule := func(c wjs.FunctionCall, i int) scan.FillRule {
		if c.Argument(i).String() == "evenodd" {
			return scan.EvenOdd
		}
		return scan.NonZero
	}
	floats := func(v wjs.Value) []float64 {
		vs, err := r.vm.Iterate(v)
		if err != nil {
			return nil
		}
		out := make([]float64, len(vs))
		for i, x := range vs {
			out[i], _ = x.ToNumber()
		}
		return out
	}
	ok := func(b bool) (wjs.Value, error) { return r.val(b), nil }
	nothing := func() (wjs.Value, error) { return undef, nil }

	set("cvNew", func(c wjs.FunctionCall) (wjs.Value, error) {
		cx := ctx(c)
		if cx != nil && c.Argument(1).ToBoolean() {
			cx.Surface().SetOpaque()
		}
		return ok(cx != nil)
	})
	// cvBitmap makes a canvas's bitmap w×h and transparent, for an image
	// bitmap put into it.
	set("cvBitmap", func(c wjs.FunctionCall) (wjs.Value, error) {
		if cx := ctx(c); cx != nil {
			cx.Surface().Resize(int(num(c, 1)), int(num(c, 2)))
		}
		return nothing()
	})
	// cvDraws is [draws, changed] for a canvas: how many times its bitmap
	// was drawn on, and whether since the page last rendered. A WebGL
	// canvas's bitmap is brought up to what was drawn first, as its frame
	// is taken when the task that drew ends.
	set("cvDraws", func(c wjs.FunctionCall) (wjs.Value, error) {
		if g := r.gl[u32(c, 0)]; g != nil && g.Stale {
			r.copyGL(u32(c, 0), g, g.Snapshot)
		}
		d, changed := r.anyNode(u32(c, 0)).CanvasDraws()
		return r.val([]any{float64(d), changed}), nil
	})
	set("cvResize", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.anyNode(u32(c, 0)).ResetCanvas()
		return nothing()
	})
	set("cvClear", func(c wjs.FunctionCall) (wjs.Value, error) {
		if cx := ctx(c); cx != nil {
			cx.Surface().Clear()
		}
		return nothing()
	})
	set("cvReset", func(c wjs.FunctionCall) (wjs.Value, error) {
		if cx := ctx(c); cx != nil {
			cx.ResetAll()
		}
		return nothing()
	})
	set("cvSave", func(c wjs.FunctionCall) (wjs.Value, error) {
		if cx := ctx(c); cx != nil {
			cx.Save()
		}
		return nothing()
	})
	set("cvRestore", func(c wjs.FunctionCall) (wjs.Value, error) {
		if cx := ctx(c); cx != nil {
			cx.Restore()
		}
		return nothing()
	})
	set("cvTransform", func(c wjs.FunctionCall) (wjs.Value, error) {
		cx := ctx(c)
		if cx == nil {
			return nothing()
		}
		a, b, cc, d, e, f := num(c, 2), num(c, 3), num(c, 4), num(c, 5), num(c, 6), num(c, 7)
		switch c.Argument(1).String() {
		case "set":
			cx.SetTransform(a, b, cc, d, e, f)
		case "translate":
			cx.Translate(a, b)
		case "scale":
			cx.Scale(a, b)
		case "rotate":
			cx.Rotate(a)
		default:
			cx.Transform(a, b, cc, d, e, f)
		}
		return nothing()
	})
	set("cvGetTransform", func(c wjs.FunctionCall) (wjs.Value, error) {
		cx := ctx(c)
		if cx == nil {
			return r.val([]float64{1, 0, 0, 1, 0, 0}), nil
		}
		m := cx.Matrix()
		return r.val(m[:]), nil
	})
	set("cvColor", func(c wjs.FunctionCall) (wjs.Value, error) {
		col, current, valid := r.page.CanvasColor(c.Argument(0).String())
		if !valid {
			return r.val(-1), nil
		}
		if current {
			col = 0xff000000
		}
		return r.val(float64(col)), nil
	})
	set("cvStyle", func(c wjs.FunctionCall) (wjs.Value, error) {
		cx := ctx(c)
		if cx == nil {
			return nothing()
		}
		var p canvas.Paint
		v := c.Argument(3)
		switch c.Argument(2).String() {
		case "color":
			f, _ := v.ToNumber()
			p.Color = uint32(f)
		case "grad":
			f, _ := v.ToNumber()
			p.Grad = o.grads[uint32(f)]
		case "pat":
			f, _ := v.ToNumber()
			p.Pat = o.pats[uint32(f)]
		}
		if c.Argument(1).ToBoolean() {
			cx.SetStroke(p)
		} else {
			cx.SetFill(p)
		}
		return nothing()
	})
	set("cvSet", func(c wjs.FunctionCall) (wjs.Value, error) {
		cx := ctx(c)
		if cx == nil {
			return nothing()
		}
		v := num(c, 2)
		switch int(num(c, 1)) {
		case cvLineWidth:
			cx.SetLineWidth(v)
		case cvMiterLimit:
			cx.SetMiterLimit(v)
		case cvAlpha:
			cx.SetAlpha(v)
		case cvShadowBlur:
			cx.SetShadowBlur(v)
		case cvShadowX:
			cx.SetShadowX(v)
		case cvShadowY:
			cx.SetShadowY(v)
		case cvDashOffset:
			cx.SetDashOffset(v)
		case cvCap:
			cx.SetCap(scan.Cap(v))
		case cvJoin:
			cx.SetJoin(scan.Join(v))
		case cvOp:
			cx.SetOp(canvas.Op(v))
		case cvAlign:
			cx.SetAlign(uint8(v))
		case cvBaseline:
			cx.SetBaseline(uint8(v))
		case cvRTL:
			cx.SetRTL(v != 0)
		case cvSmoothing:
			cx.SetSmoothing(v != 0)
		case cvShadowColor:
			cx.SetShadowColor(uint32(v))
		case cvLetterSpacing:
			cx.SetLetterSpacing(v)
		case cvWordSpacing:
			cx.SetWordSpacing(v)
		case cvQuality:
			cx.SetQuality(uint8(v))
		}
		return nothing()
	})
	set("cvDash", func(c wjs.FunctionCall) (wjs.Value, error) {
		if cx := ctx(c); cx != nil {
			cx.SetDash(floats(c.Argument(1)))
		}
		return nothing()
	})
	set("cvFont", func(c wjs.FunctionCall) (wjs.Value, error) {
		font := r.page.CanvasFont
		if c.Argument(2).ToBoolean() {
			font = r.page.OffscreenCanvasFont
		}
		f, valid := font(c.Argument(1).String())
		if !valid {
			return r.val(nil), nil
		}
		if cx := ctx(c); cx != nil {
			cx.SetFont(f)
		}
		return r.val(f.Name), nil
	})

	// Paths.
	set("cvPathNew", func(c wjs.FunctionCall) (wjs.Value, error) {
		id := o.id()
		p := &canvas.Path{}
		if src := u32(c, 0); src != 0 {
			if q := o.paths[src]; q != nil {
				p.Copy(q)
			}
		}
		o.paths[id] = p
		return r.val(id), nil
	})
	set("cvPathFree", func(c wjs.FunctionCall) (wjs.Value, error) {
		delete(o.paths, u32(c, 0))
		delete(o.grads, u32(c, 0))
		delete(o.pats, u32(c, 0))
		return nothing()
	})
	set("cvPathSVG", func(c wjs.FunctionCall) (wjs.Value, error) {
		if p := o.paths[u32(c, 0)]; p != nil {
			p.AddSVG(c.Argument(1).String())
		}
		return nothing()
	})
	set("cvBegin", func(c wjs.FunctionCall) (wjs.Value, error) {
		if cx := ctx(c); cx != nil {
			cx.Path.Reset()
		}
		return nothing()
	})
	set("cvPath", func(c wjs.FunctionCall) (wjs.Value, error) {
		cx := ctx(c)
		p := path(c, cx, 1)
		if p == nil {
			return ok(true)
		}
		a := func(i int) float64 { return num(c, 3+i) }
		switch c.Argument(2).String() {
		case "moveTo":
			p.MoveTo(a(0), a(1))
		case "lineTo":
			p.LineTo(a(0), a(1))
		case "quadraticCurveTo":
			p.QuadTo(a(0), a(1), a(2), a(3))
		case "bezierCurveTo":
			p.CubicTo(a(0), a(1), a(2), a(3), a(4), a(5))
		case "closePath":
			p.Close()
		case "rect":
			p.Rect(a(0), a(1), a(2), a(3))
		case "arc":
			return ok(p.Arc(a(0), a(1), a(2), a(3), a(4), c.Argument(8).ToBoolean()))
		case "ellipse":
			return ok(p.Ellipse(a(0), a(1), a(2), a(3), a(4), a(5), a(6), c.Argument(10).ToBoolean()))
		case "arcTo":
			return ok(p.ArcTo(a(0), a(1), a(2), a(3), a(4)))
		case "roundRect":
			var rad [4][2]float64
			for i := range 4 {
				rad[i] = [2]float64{a(4 + 2*i), a(5 + 2*i)}
			}
			p.RoundRect(a(0), a(1), a(2), a(3), rad)
		case "addPath":
			if q := o.paths[uint32(a(0))]; q != nil {
				p.AddPath(q, canvas.Matrix{a(1), a(2), a(3), a(4), a(5), a(6)})
			}
		}
		return ok(true)
	})

	// Drawing.
	set("cvDraw", func(c wjs.FunctionCall) (wjs.Value, error) {
		cx := ctx(c)
		if cx == nil {
			return nothing()
		}
		a := func(i int) float64 { return num(c, 2+i) }
		switch c.Argument(1).String() {
		case "fill":
			if p := path(c, cx, 2); p != nil {
				cx.FillPath(p, rule(c, 3))
			}
		case "stroke":
			if p := path(c, cx, 2); p != nil {
				cx.StrokePath(p)
			}
		case "clip":
			if p := path(c, cx, 2); p != nil {
				cx.Clip(p, rule(c, 3))
			}
		case "fillRect":
			cx.FillRect(a(0), a(1), a(2), a(3))
		case "strokeRect":
			cx.StrokeRect(a(0), a(1), a(2), a(3))
		case "clearRect":
			cx.ClearRect(a(0), a(1), a(2), a(3))
		case "fillText", "strokeText":
			mw := -1.0
			if !c.Argument(5).IsUndefined() {
				mw = num(c, 5)
				if mw < 0 {
					return nothing()
				}
			}
			cx.DrawText(c.Argument(2).String(), num(c, 3), num(c, 4), mw, c.Argument(1).String() == "strokeText")
		}
		cx.Drawn(c.Argument(1).String() == "clearRect")
		return nothing()
	})
	set("cvHit", func(c wjs.FunctionCall) (wjs.Value, error) {
		cx := ctx(c)
		if cx == nil {
			return ok(false)
		}
		p := path(c, cx, 2)
		if p == nil {
			return ok(false)
		}
		if c.Argument(1).String() == "stroke" {
			return ok(cx.InStroke(p, num(c, 3), num(c, 4)))
		}
		return ok(cx.InPath(p, rule(c, 5), num(c, 3), num(c, 4)))
	})
	set("cvMeasure", func(c wjs.FunctionCall) (wjs.Value, error) {
		cx := ctx(c)
		if cx == nil {
			return r.val(nil), nil
		}
		m := cx.MeasureText(c.Argument(1).String())
		return r.val([]float64{m.Width, m.Left, m.Right, m.FontAscent, m.FontDescent, m.Ascent, m.Descent,
			m.EmAscent, m.EmDescent, m.Hanging, m.Alphabetic, m.Ideographic}), nil
	})

	// Pixels.
	set("cvGetImageData", func(c wjs.FunctionCall) (wjs.Value, error) {
		cx := ctx(c)
		x, y, w, h := int(num(c, 1)), int(num(c, 2)), int(num(c, 3)), int(num(c, 4))
		buf := make([]byte, 4*w*h)
		if cx != nil {
			cx.GetImageData(buf, x, y, w, h)
		}
		return r.vm.NewArrayBuffer(buf)
	})
	set("cvDecode", func(c wjs.FunctionCall) (wjs.Value, error) {
		data, _ := r.vm.Bytes(c.Argument(0))
		pix, w, h, err := r.page.DecodeImage(data, c.Argument(1).ToBoolean())
		if err != nil {
			return r.val(nil), nil
		}
		buf, err := r.vm.NewArrayBuffer(pix)
		if err != nil {
			return undef, err
		}
		return r.val([]any{w, h, buf}), nil
	})
	set("cvPutImageData", func(c wjs.FunctionCall) (wjs.Value, error) {
		cx := ctx(c)
		if cx == nil {
			return nothing()
		}
		data, _ := r.vm.Bytes(c.Argument(1))
		w, h := int(num(c, 2)), int(num(c, 3))
		if len(data) < 4*w*h {
			return nothing()
		}
		cx.PutImageData(data, w, h, int(num(c, 4)), int(num(c, 5)), int(num(c, 6)), int(num(c, 7)), int(num(c, 8)), int(num(c, 9)))
		return nothing()
	})
	// source is the premultiplied pixels of image source kind, v; pending
	// says an image's file is on its way.
	pending := false
	source := func(kind string, v wjs.Value) (pix []byte, w, h, stride int, ok bool) {
		pending = false
		switch kind {
		case "canvas":
			f, _ := v.ToNumber()
			r.snapshot(uint32(f))
			cx := r.anyNode(uint32(f)).Canvas2D()
			if cx == nil {
				return nil, 0, 0, 0, false
			}
			s := cx.Surface()
			if s.W == 0 {
				return nil, 0, 0, 0, false
			}
			return s.Pix(), s.W, s.H, s.Stride(), true
		case "image":
			f, _ := v.ToNumber()
			pix, w, h, stride, err := r.anyNode(uint32(f)).ImagePixels()
			pending = errors.Is(err, page.ErrPending)
			return pix, w, h, stride, err == nil
		case "video":
			f, _ := v.ToNumber()
			pix, w, h, stride := r.anyNode(uint32(f)).VideoPixels()
			return pix, w, h, stride, pix != nil
		case "data":
			b, _ := r.vm.Bytes(v)
			return b, 0, 0, 0, true
		}
		return nil, 0, 0, 0, false
	}
	set("cvDrawImage", func(c wjs.FunctionCall) (wjs.Value, error) {
		cx := ctx(c)
		if cx == nil {
			return nothing()
		}
		pix, w, h, stride, valid := source(c.Argument(1).String(), c.Argument(2))
		if c.Argument(1).String() == "data" {
			w, h = int(num(c, 11)), int(num(c, 12))
			stride = 4 * w
			pix = premultiplied(pix, w, h)
		}
		if !valid {
			return nothing()
		}
		a := func(i int) float64 { return num(c, 3+i) }
		if c.Argument(1).String() == "canvas" && r.anyNode(u32(c, 2)).Canvas2D() == cx {
			pix = append([]byte(nil), pix...)
		}
		cx.DrawImage(pix, w, h, stride, a(0), a(1), a(2), a(3), a(4), a(5), a(6), a(7))
		cx.Drawn(false)
		return nothing()
	})
	// cvImageSize is the size of an image source, and for an image
	// whether it leaves a canvas origin-clean.
	set("cvImageSize", func(c wjs.FunctionCall) (wjs.Value, error) {
		kind := c.Argument(0).String()
		_, w, h, _, valid := source(kind, c.Argument(1))
		if pending {
			return r.val("pending"), nil
		}
		if !valid {
			return r.val(nil), nil
		}
		clean := kind != "image" || r.anyNode(u32(c, 1)).ImageClean()
		return r.val([]any{w, h, clean}), nil
	})

	// Gradients and patterns.
	set("cvGradient", func(c wjs.FunctionCall) (wjs.Value, error) {
		g := &canvas.Gradient{X0: num(c, 1), Y0: num(c, 2), R0: num(c, 3), X1: num(c, 4), Y1: num(c, 5), R1: num(c, 6)}
		switch c.Argument(0).String() {
		case "linear":
			g.Kind = canvas.Linear
		case "radial":
			g.Kind = canvas.Radial
		default:
			g.Kind = canvas.Conic
		}
		id := o.id()
		o.grads[id] = g
		return r.val(id), nil
	})
	set("cvGradientStop", func(c wjs.FunctionCall) (wjs.Value, error) {
		if g := o.grads[u32(c, 0)]; g != nil {
			col, current, ok := r.page.CanvasColorExact(c.Argument(2).String())
			if current {
				col = [4]float32{0, 0, 0, 1}
			}
			if ok {
				g.AddStop(num(c, 1), col)
			}
		}
		return nothing()
	})
	set("cvPattern", func(c wjs.FunctionCall) (wjs.Value, error) {
		pix, w, h, stride, valid := source(c.Argument(0).String(), c.Argument(1))
		if c.Argument(0).String() == "data" {
			w, h = int(num(c, 3)), int(num(c, 4))
			stride = 4 * w
			pix = premultiplied(pix, w, h)
		}
		if !valid || w == 0 || h == 0 {
			return r.val(0), nil
		}
		p, good := canvas.NewPattern(pix, w, h, stride, c.Argument(2).String())
		if !good {
			return r.val(-1), nil
		}
		id := o.id()
		o.pats[id] = p
		return r.val(id), nil
	})
	set("cvPatternTransform", func(c wjs.FunctionCall) (wjs.Value, error) {
		if p := o.pats[u32(c, 0)]; p != nil {
			m := canvas.Matrix{num(c, 1), num(c, 2), num(c, 3), num(c, 4), num(c, 5), num(c, 6)}
			for _, v := range m {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					return nothing()
				}
			}
			p.M = m
		}
		return nothing()
	})
	set("cvDataURL", func(c wjs.FunctionCall) (wjs.Value, error) {
		cx := ctx(c)
		if cx == nil || cx.Surface().W == 0 {
			return r.val("data:,"), nil
		}
		s := cx.Surface()
		img := image.NewNRGBA(image.Rect(0, 0, s.W, s.H))
		cx.GetImageData(img.Pix, 0, 0, s.W, s.H)
		var b bytes.Buffer
		typ := strings.ToLower(c.Argument(1).String())
		if typ == "image/jpeg" {
			q := 92
			if f, err := c.Argument(2).ToNumber(); err == nil && !c.Argument(2).IsUndefined() && f >= 0 && f <= 1 {
				q = int(f * 100)
			}
			rgb := image.NewRGBA(img.Rect)
			for i := 0; i < len(img.Pix); i += 4 {
				a := uint32(img.Pix[i+3])
				for k := range 3 {
					rgb.Pix[i+k] = uint8(uint32(img.Pix[i+k]) * a / 255)
				}
				rgb.Pix[i+3] = 255
			}
			if err := jpeg.Encode(&b, rgb, &jpeg.Options{Quality: q}); err != nil {
				return r.val("data:,"), nil
			}
			return r.val("data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b.Bytes())), nil
		}
		if err := png.Encode(&b, img); err != nil {
			return r.val("data:,"), nil
		}
		return r.val("data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())), nil
	})
}

// premultiplied is unpremultiplied RGBA pix, w×h, premultiplied.
func premultiplied(pix []byte, w, h int) []byte {
	out := make([]byte, 4*w*h)
	for i := 0; i+3 < len(out) && i+3 < len(pix); i += 4 {
		a := uint32(pix[i+3])
		for k := range 3 {
			v := uint32(pix[i+k])*a + 128
			out[i+k] = uint8((v + v>>8) >> 8)
		}
		out[i+3] = uint8(a)
	}
	return out
}

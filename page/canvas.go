package page

import (
	"bytes"
	"cmp"
	"errors"
	"image"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/html"
	"github.com/samyfodil/avrid/imgdec"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// canvases are a page's canvas bitmaps, by the Handle of their element,
// and what their text is drawn with.
type canvases struct {
	byID   map[uint32]*canvas.Context
	text   *layout.TextShaper
	textA  pagemem.Arena
	fontA  pagemem.Arena
	imgA   pagemem.Arena
	svgs   map[string]svgRaster
	res    layout.Resources
	env    style.Env
	def    canvas.Font
	inited bool
}

// IsCanvas reports whether n is a canvas element.
func (n Node) IsCanvas() bool {
	return n.Type() == ElementNode && n.p.doc.NS(n.ref()) == dom.NSHTML && n.p.doc.Tag(n.ref()) == dom.TagCanvas
}

// canvasSize is canvas element n's bitmap size, from its width and height
// attributes, as the DOM reflects them.
func (n Node) canvasSize() (w, h int) {
	w, h = 300, 150
	if v, ok := n.Attr("width"); ok {
		if x, ok := parseNonNegative(v); ok {
			w = x
		}
	}
	if v, ok := n.Attr("height"); ok {
		if x, ok := parseNonNegative(v); ok {
			h = x
		}
	}
	return w, h
}

// parseNonNegative parses v as HTML's rules for non-negative integers do.
func parseNonNegative(v string) (int, bool) {
	i := 0
	for i < len(v) && (v[i] == ' ' || v[i] == '\t' || v[i] == '\n' || v[i] == '\f' || v[i] == '\r') {
		i++
	}
	if i < len(v) && v[i] == '+' {
		i++
	}
	n, digits := 0, 0
	for ; i < len(v) && v[i] >= '0' && v[i] <= '9'; i++ {
		n = min(n*10+int(v[i]-'0'), 1<<31)
		digits++
	}
	if digits == 0 || n >= 1<<31 {
		return 0, false
	}
	return n, true
}

func (p *Page) canvasInit() {
	cs := &p.canvases
	if cs.inited {
		return
	}
	cs.inited = true
	cs.byID = map[uint32]*canvas.Context{}
	cs.textA.Init(p.mem)
	cs.fontA.Init(p.mem)
	cs.env.Builtin = builtinUnits(p.fc)
	cs.text = layout.NewTextShaper(p.fc, &cs.res, &cs.textA)
	cs.def, _ = canvas.ParseFont(&cs.fontA, "10px sans-serif", &cs.env)
}

// Canvas2D is canvas element n's 2D context, made the first time it is
// asked for; nil if n is not a canvas.
func (n Node) Canvas2D() *canvas.Context {
	if !n.IsCanvas() {
		return nil
	}
	p := n.p
	p.canvasInit()
	id := n.Handle()
	if c := p.canvases.byID[id]; c != nil {
		return c
	}
	w, h := n.canvasSize()
	c := canvas.NewContext(canvas.NewSurface(p.mem, w, h), p.fc)
	c.SetText(p.canvases.text, p.canvases.def)
	p.canvases.byID[id] = c
	p.changed()
	return c
}

// CanvasDraws is how many times canvas element n's bitmap was drawn on,
// and whether it was since the page last rendered.
func (n Node) CanvasDraws() (uint32, bool) {
	if !n.IsCanvas() {
		return 0, false
	}
	c := n.p.canvases.byID[n.Handle()]
	if c == nil {
		return 0, false
	}
	return c.Surface().Draws, c.Surface().Changed
}

// HasCanvas2D reports whether canvas element n has a 2D context, which
// Canvas2D would otherwise make.
func (n Node) HasCanvas2D() bool {
	return n.IsCanvas() && n.p.canvases.byID[n.Handle()] != nil
}

// CanvasFont parses a canvas font for the page's canvases.
func (p *Page) CanvasFont(src string) (canvas.Font, bool) {
	p.canvasInit()
	return canvas.ParseFont(&p.canvases.fontA, src, &p.canvases.env)
}

// OffscreenCanvasFont is CanvasFont for an OffscreenCanvas.
func (p *Page) OffscreenCanvasFont(src string) (canvas.Font, bool) {
	p.canvasInit()
	return canvas.ParseOffscreenFont(&p.canvases.fontA, src, &p.canvases.env)
}

// ResetCanvas gives canvas element n a new transparent bitmap of the size
// its attributes give, and its context the default state, as setting its
// width or height does.
func (n Node) ResetCanvas() {
	if !n.IsCanvas() {
		return
	}
	c := n.p.canvases.byID[n.Handle()]
	if c == nil {
		return
	}
	w, h := n.canvasSize()
	sf := c.Surface()
	w0, h0 := sf.W, sf.H
	sf.Resize(w, h)
	c.Reset()
	if sf.W != w0 || sf.H != h0 {
		n.p.changed()
	}
}

// CanvasChanged marks the page to render again if a canvas was drawn on:
// to paint again only, if layout kept nothing made from canvas pixels.
func (p *Page) CanvasChanged() {
	for _, c := range p.canvases.byID {
		if c.Surface().Changed {
			if p.list == nil || p.list.Copied {
				p.changed()
				return
			}
			p.repaint = true
		}
	}
}

// repaintCanvases brings the bitmaps of the canvases drawn on up to date
// for the display list, which draws them where they are, to paint again.
func (p *Page) repaintCanvases() {
	p.repaint = false
	for _, c := range p.canvases.byID {
		if s := c.Surface(); s.Changed {
			s.Image()
			s.Changed = false
		}
	}
	p.img = image.RGBA{}
	p.unpainted = true
}

// canvasFonts keeps the fonts of a render for the canvases' text.
func (p *Page) canvasFonts(env *style.Env, faces *layout.WebFonts, cjk [2]int, emoji int) {
	if !p.canvases.inited {
		return
	}
	p.canvases.env.Families = slices.Clone(env.Families)
	p.canvases.env.Width, p.canvases.env.Height = env.Width, env.Height
	p.canvases.res.Fonts, p.canvases.res.CJK, p.canvases.res.Emoji = faces, cjk, emoji
}

// canvasImages adds the canvases' bitmaps to res's images.
func (p *Page) canvasImages(res *layout.Resources, a *pagemem.Arena) {
	if len(p.canvases.byID) == 0 || res == nil {
		return
	}
	if res.Images.Cap() == 0 {
		res.Images = pagemem.NewVec[layout.ImageEntry](a, len(p.canvases.byID))
	}
	added := false
	for id, c := range p.canvases.byID {
		// Not n.node(), which would undo the styling this render generated.
		n := p.NodeOf(id)
		if n.p == nil || n.ref() == 0 || n.ref() == windowRef {
			c.Surface().Changed = false
			continue
		}
		img := c.Surface().Image()
		c.Surface().Changed = false
		if img == 0 {
			continue
		}
		res.Images.Push(layout.ImageEntry{Node: n.ref(), Image: img})
		added = true
	}
	if added {
		slices.SortFunc(res.Images.Slice(), func(a, b layout.ImageEntry) int { return cmp.Compare(a.Node, b.Node) })
	}
}

// dropCanvases frees the bitmaps of the canvases of handles dead.
func (p *Page) dropCanvases(dead []uint32) {
	for _, id := range dead {
		if c := p.canvases.byID[id]; c != nil {
			c.Surface().Close()
			delete(p.canvases.byID, id)
		}
	}
}

// CanvasColor parses s as a canvas's fillStyle or strokeStyle color, into
// 0xAABBGGRR unpremultiplied; current reports currentcolor.
func (p *Page) CanvasColor(s string) (c uint32, current, ok bool) {
	p.canvasInit()
	a := &p.canvases.fontA
	m := a.Mark()
	defer a.Release(m)
	return style.ParseColor(a, s)
}

// CanvasColorExact is CanvasColor as a gradient's color stop takes it:
// straight RGBA from 0 to 1, unrounded.
func (p *Page) CanvasColorExact(s string) (c [4]float32, current, ok bool) {
	p.canvasInit()
	a := &p.canvases.fontA
	m := a.Mark()
	defer a.Release(m)
	return style.ParseColorExact(a, s)
}

// ImagePixels are the decoded pixels of img element n, premultiplied
// RGBA, w×h, rows stride apart, as a canvas draws it; an error if it has
// none, ErrPending while its file is on its way. An SVG image is drawn at
// its natural size.
func (n Node) ImagePixels() (pix []byte, w, h, stride int, err error) {
	p := n.p
	defer p.scratch.Reset()
	u, found := n.canvasImageURL()
	if !found {
		return nil, 0, 0, 0, errNoImage
	}
	cs := &p.canvases
	if cs.imgA.Memory() == nil {
		cs.imgA.Init(p.mem)
		cs.svgs = map[string]svgRaster{}
	}
	if r, ok := cs.svgs[u]; ok {
		if r.pix == 0 {
			return nil, 0, 0, 0, errNoImage
		}
		return p.mem.Slice(r.pix, uint32(4*r.w*r.h)), r.w, r.h, 4 * r.w, nil
	}
	by := byElement(p.doc, n.ref(), false)
	b, err := load(&p.opt, &p.scratch, u, KindImage, by)
	if err != nil {
		return nil, 0, 0, 0, err
	}
	if isSVG(b) {
		r := p.svgRaster(b, u)
		cs.svgs[u] = r
		if r.pix == 0 {
			return nil, 0, 0, 0, errNoImage
		}
		return p.mem.Slice(r.pix, uint32(4*r.w*r.h)), r.w, r.h, 4 * r.w, nil
	}
	var ref pagemem.Ref
	if p.opt.cache != nil {
		ref = p.opt.cache.image(&p.opt, &p.scratch, u, by.cors, b)
	} else {
		ref = decode(&cs.imgA, &p.scratch, &p.opt, b)
	}
	if ref == 0 {
		return nil, 0, 0, 0, errNoImage
	}
	img := (*layout.Image)(p.mem.Ptr(ref))
	if img.Pix == 0 || img.W == 0 || img.H == 0 {
		return nil, 0, 0, 0, errNoImage
	}
	w, h = int(img.W), int(img.H)
	stride = 4 * (w + 1)
	return p.mem.Slice(img.Pix, uint32(stride*(h+1))), w, h, stride, nil
}

var errNoImage = errors.New("page: no image to draw")

// canvasImageURL is the URL of the image img element n draws on a canvas,
// in the page's scratch arena, and whether it has one.
func (n Node) canvasImageURL() (string, bool) {
	p := n.p
	if n.Type() != ElementNode || p.opt.Resources == nil || !p.doc.IsHTML(n.ref(), dom.TagImg) {
		return "", false
	}
	md := p.opt.media()
	src, _, found := imageSource(p.doc, n.ref(), &md, &p.scratch)
	if !found {
		return "", false
	}
	base := heldBase(&p.scratch, &p.opt, n.ref(), heldLoad, []byte(p.baseOf(n.ref()).String()))
	return string(resolve(&p.scratch, base, src)), true
}

// ImageClean reports whether the image of img element n, which
// ImagePixels gave, leaves a canvas it is drawn on origin-clean, as
// Blink's CanvasRenderingContext::WouldTaintCanvasOrigin has it: one from
// a data: URL always does; another does not if its response was opaque,
// or if it is an SVG image with a foreignObject, which
// SVGImage::HasSingleSecurityOrigin counts as of more than one origin.
func (n Node) ImageClean() bool {
	p := n.p
	defer p.scratch.Reset()
	u, found := n.canvasImageURL()
	if !found || len(u) >= 5 && strings.EqualFold(u[:5], "data:") {
		return true
	}
	if r, ok := p.canvases.svgs[u]; ok && r.foreign {
		return false
	}
	return p.opt.cache == nil || !p.opt.cache.at(u, byElement(p.doc, n.ref(), false).cors).opaque
}

// DecodeImage decodes image file b, a PNG, JPEG or GIF, into w×h RGBA rows
// of its own, premultiplied if premul says so.
func (p *Page) DecodeImage(b []byte, premul bool) (pix []byte, w, h int, err error) {
	defer p.scratch.Reset()
	dec := imgdec.DecodeStraight
	if premul {
		dec = imgdec.Decode
	}
	img, err := dec(b, &p.scratch, &p.scratch, p.opt.MaxMemory/16)
	if err != nil {
		return nil, 0, 0, err
	}
	w, h = int(img.W), int(img.H)
	src := p.mem.Slice(img.Pix, uint32(img.Stride()*(h+1)))
	pix = make([]byte, 4*w*h)
	for y := range h {
		copy(pix[4*w*y:4*w*(y+1)], src[img.Stride()*y:])
	}
	return pix, w, h, nil
}

// svgRaster is an SVG image drawn for canvases: w×h premultiplied RGBA in
// page memory, or none.
type svgRaster struct {
	pix  pagemem.Ref
	w, h int
	// foreign is set for an SVG image with a foreignObject.
	foreign bool
}

// maxSVGSide bounds the side an SVG image is drawn at for a canvas.
const maxSVGSide = 4096

// svgRaster draws SVG document b, from url, at its natural size on a
// transparent canvas, as a document of a frame of its own.
func (p *Page) svgRaster(b []byte, url string) svgRaster {
	w, h := svgNaturalSize(b)
	if w <= 0 || h <= 0 || w > maxSVGSide || h > maxSVGSide {
		return svgRaster{}
	}
	ctx := frameCtx{kind: layout.FrameLight, depth: maxFrameDepth - 1, same: true}
	opt := p.opt
	opt.Width, opt.Height, opt.MinHeight, opt.MaxHeight = w, h, h, h
	opt.BaseURL, opt.Charset, opt.Scripting, opt.Script = url, "", false, nil
	opt.frame, opt.cache = &ctx, nil
	src := append([]byte("<!DOCTYPE html><style>html,body{margin:0;overflow:hidden}body>svg{display:block;width:100vw;height:100vh}</style>"), b...)
	sp, err := Load(src, opt)
	if err != nil {
		return svgRaster{}
	}
	defer sp.Close()
	ref := p.canvases.imgA.AllocUninit(uint32(4*w*h), 16)
	dst := p.mem.Slice(ref, uint32(4*w*h))
	for y := range h {
		copy(dst[4*w*y:4*w*(y+1)], sp.img.Pix[y*sp.img.Stride:])
	}
	budget := maxSVGImages
	return svgRaster{pix: ref, w: w, h: h, foreign: !singleOrigin(sp.doc, p.mem, &budget)}
}

// singleOrigin reports whether SVG image d is of a single origin, as
// Blink's SVGImage::HasSingleSecurityOrigin has it: it has no
// foreignObject, and no image or feImage shows an SVG image, of a data:
// URL, the one an SVG image loads, that has one. budget bounds the
// images it looks into, an SVG image it cannot look into counting as of
// more than one.
func singleOrigin(d *dom.Document, m *pagemem.Memory, budget *int) bool {
	for n := d.Root; n != 0; n = next(d, n) {
		if d.Is(n, dom.NSSVG, dom.TagForeignObject) {
			return false
		}
		if !svgImage(d, n) {
			continue
		}
		href, _ := useHref(d, n)
		if href = trimSpace(href); len(href) < 5 || !bytes.EqualFold(href[:5], []byte("data:")) {
			continue
		}
		var a, scratch pagemem.Arena
		a.Init(m)
		scratch.Init(m)
		ok := func() bool {
			defer a.Reset()
			defer scratch.Reset()
			b, err := dataURL(&a, string(href[5:]))
			if err != nil || !isSVG(b) {
				return true
			}
			if *budget--; *budget < 0 {
				return false
			}
			var nd dom.Document
			nd.Init(&a)
			html.Parse(&nd, b, &scratch)
			return singleOrigin(&nd, m, budget)
		}()
		if !ok {
			return false
		}
	}
	return true
}

// svgNaturalSize is the size, in whole px, of the SVG document b's root
// element as an image: its width and height, one from the other through
// its viewBox's ratio if missing, else 300×150.
func svgNaturalSize(b []byte) (w, h int) {
	i := bytes.Index(b, []byte("<svg"))
	if i < 0 {
		return 0, 0
	}
	end := bytes.IndexByte(b[i:], '>')
	if end < 0 {
		return 0, 0
	}
	tag := b[i : i+end]
	attr := func(name string) (string, bool) {
		for k := 0; ; {
			j := bytes.Index(tag[k:], []byte(name))
			if j < 0 {
				return "", false
			}
			j += k
			k = j + len(name)
			if j > 0 && tag[j-1] > ' ' {
				continue
			}
			rest := bytes.TrimLeft(tag[k:], " \t\r\n")
			if len(rest) == 0 || rest[0] != '=' {
				continue
			}
			rest = bytes.TrimLeft(rest[1:], " \t\r\n")
			if len(rest) == 0 {
				return "", false
			}
			if q := rest[0]; q == '"' || q == '\'' {
				if e := bytes.IndexByte(rest[1:], q); e >= 0 {
					return string(rest[1 : 1+e]), true
				}
				return "", false
			}
			e := bytes.IndexAny(rest, " \t\r\n/")
			if e < 0 {
				e = len(rest)
			}
			return string(rest[:e]), true
		}
	}
	length := func(v string) (float64, bool) {
		v = strings.TrimSpace(v)
		units := map[string]float64{"px": 1, "mm": 96 / 25.4, "cm": 96 / 2.54, "in": 96, "pt": 96. / 72, "pc": 16, "": 1}
		k := len(v)
		for k > 0 && (v[k-1] >= 'a' && v[k-1] <= 'z' || v[k-1] >= 'A' && v[k-1] <= 'Z') {
			k--
		}
		u, ok := units[strings.ToLower(v[k:])]
		if !ok {
			return 0, false
		}
		f, err := strconv.ParseFloat(v[:k], 64)
		if err != nil || f <= 0 {
			return 0, false
		}
		return f * u, true
	}
	var fw, fh, ratio float64
	if v, ok := attr("viewBox"); ok {
		var vb [4]float64
		parts := strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
		if len(parts) == 4 {
			for k, s := range parts {
				vb[k], _ = strconv.ParseFloat(s, 64)
			}
			if vb[2] > 0 && vb[3] > 0 {
				ratio = vb[2] / vb[3]
			}
		}
	}
	if v, ok := attr("width"); ok {
		fw, _ = length(v)
	}
	if v, ok := attr("height"); ok {
		fh, _ = length(v)
	}
	switch {
	case fw > 0 && fh > 0:
	case fw > 0 && ratio > 0:
		fh = fw / ratio
	case fh > 0 && ratio > 0:
		fw = fh * ratio
	case fw > 0:
		fh = 150
	case fh > 0:
		fw = 300
	case ratio > 0:
		fw, fh = 300, 300/ratio
	default:
		fw, fh = 300, 150
	}
	return int(math.Round(fw)), int(math.Round(fh))
}

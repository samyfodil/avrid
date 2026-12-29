package page

import (
	"bytes"
	"encoding/base64"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/imgdec"
	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// maxFrameDepth is how deep frames nest: a frame deeper is left empty.
const maxFrameDepth = 8

// frameCtx is what a frame's document is loaded with.
type frameCtx struct {
	kind  uint8 // layout.FrameLight or FrameDark
	depth int   // frames around it
	// urls are the hashes of the URLs, without fragments, of the documents
	// around it and its own: a frame of one but its own is not loaded.
	urls [maxFrameDepth + 1]uint64
	// origin is the URL whose origin the document has. A frame whose
	// document has its page's origin (same) is drawn in its page's layer
	// and tiles; one of another origin is drawn apart, as Chrome draws a
	// frame of another site in its own process, and is composited.
	origin []byte
	same   bool
	// base is the page's w×h canvas, painted up to the frame, whose
	// pixel (x, y) is the frame's first; nil for none. lcd is set when
	// text is LCD antialiased there.
	base []byte
	w, h int
	x, y int32
	lcd  bool
}

// framePainter paints the documents of a page's frames.
type framePainter struct {
	doc  *dom.Document
	list *layout.List
	mem  *pagemem.Memory
	opt  *Options
	ctx  frameCtx      // the page's own
	tmp  pagemem.Arena // for URLs
	// live are the pages shown live in frames, by element, and views the
	// views of the documents of about:blank frames, of page.
	live  map[dom.Ref]*Page
	views map[dom.Ref]*Page
	page  *Page
}

// paint paints the document of frame f into its image, over fb, the w×h
// canvas under it, or over nothing if fb is nil.
func (fp *framePainter) paint(f int, x, y int32, fb []byte, w, h int, lcd bool) {
	if fp.ctx.depth >= maxFrameDepth {
		return
	}
	fr := fp.list.Frames.At(f)
	img := (*layout.Image)(fp.mem.Ptr(fr.Image))
	if v, ok := fp.views[fr.Node]; ok {
		if v == nil {
			return
		}
		if int(img.W) != v.opt.Width || int(img.H) != v.opt.Height {
			// Laid out at the frame's last size: lay it out again.
			fp.page.viewsStale = true
		}
		ctx := frameCtx{depth: fp.ctx.depth + 1, urls: fp.ctx.urls, origin: fp.ctx.origin, same: true, base: fb, w: w, h: h, x: x, y: y, lcd: lcd}
		v.paintView(img, fp.mem.Slice(img.Pix, 4*(img.W+1)*(img.H+1)), &ctx)
		return
	}
	if fp.page != nil && fp.page.frameDocShown(fr.Node) {
		// Its document has no view yet, as in the page's first layout.
		fp.page.viewsStale = true
	}
	if c, ok := fp.live[fr.Node]; ok {
		pix := fp.mem.Slice(img.Pix, 4*(img.W+1)*(img.H+1))
		if c == nil {
			clear(pix)
			return
		}
		// One of the page's origin drawn in its layer is painted over the
		// page, as the page's own content is.
		if fb != nil && sameOrigin(fp.ctx.origin, []byte(c.URL())) {
			ctx := frameCtx{depth: fp.ctx.depth + 1, urls: fp.ctx.urls, origin: []byte(c.URL()), same: true, base: fb, w: w, h: h, x: x, y: y, lcd: lcd}
			if c.paintOver(img, pix, &ctx) {
				return
			}
		}
		paintLive(c, img, pix)
		return
	}
	var src, url, base, pdf []byte
	ok := true
	if fr.Placeholder {
		src = []byte(pluginPlaceholder)
	} else {
		src, url, base, pdf, ok = fp.source(fr.Node)
	}
	if !ok {
		return
	}
	ctx := frameCtx{kind: layout.FrameLight, depth: fp.ctx.depth + 1, urls: fp.ctx.urls, base: fb, w: w, h: h, x: x, y: y, lcd: lcd,
		origin: fp.ctx.origin, same: true}
	if url != nil {
		h0 := fnv(withoutFragment(url))
		for _, u := range fp.ctx.urls[:fp.ctx.depth] {
			if u == h0 {
				return
			}
		}
		ctx.urls[ctx.depth] = h0
		ctx.origin, ctx.same = url, sameOrigin(fp.ctx.origin, url)
	}
	if !fr.Placeholder && style.Of(fp.doc, fr.Node).Scheme == style.SchemeDark {
		ctx.kind = layout.FrameDark
	}
	opt := *fp.opt
	opt.Width, opt.Height = int(img.W), int(img.H)
	opt.MinHeight, opt.MaxHeight = int(img.H), int(img.H)
	opt.BaseURL, opt.DocumentURL, opt.Charset, opt.PDFFile, opt.PDFView = string(base), "", "", pdf, nil
	opt.frame = &ctx
	// The live page's cache holds what it decodes in its own memory,
	// which the frame's document does not share.
	opt.cache = nil
	p, err := Load(src, opt)
	if err != nil {
		return
	}
	defer p.Close()
	pix := fp.mem.Slice(img.Pix, 4*(img.W+1)*(img.H+1))
	rb := 4 * int(img.W)
	for y := range int(img.H) {
		copy(pix[y*(rb+4):][:rb], p.img.Pix[y*p.img.Stride:][:rb])
	}
}

// source is the document frame element n shows, its URL and its base
// URL: an iframe's srcdoc, which has no URL of its own and its
// document's base URL, or the document its src, or an object's data or
// an embed's src, loads; for a PDF, Chrome's document for it, and the
// file, or the viewer a PDF document's embed shows.
func (fp *framePainter) source(n dom.Ref) (src, url, base, pdf []byte, ok bool) {
	d := fp.doc
	if d.Tag(n) == dom.TagIframe {
		if s, ok := d.Attr(n, "srcdoc"); ok {
			return s, nil, fp.baseURL(), nil, true
		}
	}
	if fp.opt.PDFFile != nil && pdfEmbed(d, n) {
		at := fp.opt.BaseURL
		if fp.opt.DocumentURL != "" {
			at = fp.opt.DocumentURL
		}
		if fp.opt.offerPDF(at) {
			return nil, nil, nil, nil, false
		}
		return pdfPlaceholder(at, ""), []byte(PDFViewerURL), []byte(PDFViewerURL), nil, true
	}
	name := "src"
	if d.Tag(n) == dom.TagObject {
		name = "data"
	}
	ref, ok := d.Attr(n, name)
	if !ok || isSpace(ref) || fp.opt.Resources == nil && !isDataURL(trimSpace(ref)) {
		return nil, nil, nil, nil, false
	}
	a := &fp.tmp
	defer a.Reset()
	u := resolve(a, fp.baseURL(), ref)
	url = append([]byte(nil), u...)
	b, err := load(fp.opt, a, string(url), KindDocument, byElement(d, n, false))
	if err != nil {
		return nil, nil, nil, nil, false
	}
	if imgdec.Type(b) != "" {
		return imageDocument(b), url, url, nil, true
	}
	if IsPDF("", b) {
		return PDFDocument(d.Tag(n) != dom.TagIframe), url, url, append([]byte(nil), b...), true
	}
	if isDataURL(url) {
		b = append([]byte(nil), b...)
	}
	return b, url, url, nil, true
}

// imageDocument is the document Chrome makes of image file b to show it
// in a frame: the image at the frame's corner, at its own size.
func imageDocument(b []byte) []byte {
	return []byte(`<html style="height: 100%;"><head></head>` +
		`<body style="margin: 0px; height: 100%;"><img style="display: block; -webkit-user-select: none;" src="data:` +
		imgdec.Type(b) + ";base64," + base64.StdEncoding.EncodeToString(b) + `"></body></html>`)
}

// pluginPlaceholder is the document Chrome shows for an object or embed
// of a plugin type it has no plugin for: its puzzle-piece icon and a
// message, centered on a light gray page, the message only when it fits.
var pluginPlaceholder = `<!doctype html><html><head><meta charset="utf-8"><style>
html, body {
  -webkit-user-select: none;
  font-family: sans-serif;
  height: 100%;
  margin: 0;
  overflow: hidden;
  text-align: center;
  width: 100%;
}
h1 {
  display: none;
  font-size: 10pt;
  font-weight: normal;
  padding: 0pt 10pt;
}
#t {
  background-color: #f7f7f7;
  color: #646464;
}
#outer {
  align-items: center;
  box-sizing: border-box;
  display: flex;
  height: 100%;
  justify-content: center;
  position: absolute;
  width: 100%;
  flex-direction: column;
}
.icon {
  max-height: 100%;
  max-width: 100%;
  opacity: .3;
}
@media (orientation: landscape) and (min-height: 2em) and (min-width: 14em) {
  #outer {
    flex-direction: row;
  }
  .icon {
    max-height: 100%;
    max-width: 50%;
  }
  h1 {
    display: block;
  }
}
@media (min-height: 7em) and (min-width: 6em) {
  #outer {
    flex-direction: column;
  }
  .icon {
    max-height: 50%;
    max-width: 100%;
  }
  h1 {
    display: block;
  }
}
</style></head><body id="t"><div id="outer"><img class="icon" src="data:image/svg+xml;base64,` +
	base64.StdEncoding.EncodeToString([]byte(puzzleIcon)) + `"><h1 id="message">This plugin is not supported</h1></div></body></html>`

// puzzleIcon is the icon of Chrome's plugin placeholder.
const puzzleIcon = `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48" fill="#626262"><path d="M0 0h48v48H0z" fill="none"/>` +
	`<path d="M41 22h-3v-8c0-2.21-1.79-4-4-4h-8V7c0-2.76-2.24-5-5-5s-5 2.24-5 5v3H8c-2.21 0-3.98 1.79-3.98 4l-.01 7.6H7c2.98 0 5.4 2.42 5.4 5.4S9.98 32.4 7 32.4H4.01L4 40c0 2.21 1.79 4 4 4h7.6v-3c0-2.98 2.42-5.4 5.4-5.4 2.98 0 5.4 2.42 5.4 5.4v3H34c2.21 0 4-1.79 4-4v-8h3c2.76 0 5-2.24 5-5s-2.24-5-5-5z"/></svg>`

// baseURL is the document's base URL: its first <base href>, resolved
// against the URL it was loaded from.
func (fp *framePainter) baseURL() []byte {
	d := fp.doc
	base := []byte(fp.opt.BaseURL)
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
		if d.IsHTML(n, dom.TagBase) {
			if href, ok := d.Attr(n, "href"); ok {
				u := append([]byte(nil), resolve(&fp.tmp, base, href)...)
				fp.tmp.Reset()
				return u
			}
		}
	}
	return base
}

// frameCanvas fills fb, w×h, with the canvas of list, a frame's document
// laid out at that size: its background over the page's canvas under it
// (ctx.base), or over nothing.
func frameCanvas(ctx *frameCtx, list *layout.List, fb []byte, w, h int) {
	frameCanvasAt(ctx, list, fb, w, h, 0)
}

// frameCanvasAt is frameCanvas for fb whose row off is the frame's first.
func frameCanvasAt(ctx *frameCtx, list *layout.List, fb []byte, w, h, off int) {
	clear(fb)
	if ctx.base != nil {
		for y := range h {
			py := int(ctx.y) + y - off
			if py < 0 || py >= ctx.h {
				continue
			}
			x0, x1 := max(0, -int(ctx.x)), min(w, ctx.w-int(ctx.x))
			if x0 >= x1 {
				continue
			}
			copy(fb[4*(y*w+x0):4*(y*w+x1)], ctx.base[4*(py*ctx.w+int(ctx.x)+x0):])
		}
	}
	bg := list.Background
	if bg>>24 == 0 {
		return
	}
	if bg>>24 == 0xff {
		kern.Fill(fb, bg)
		return
	}
	a := bg >> 24
	var c [4]byte
	for k := range 3 {
		c[k] = byte(((bg>>(8*k))&0xff*a + 127) / 255)
	}
	c[3] = byte(a)
	for i := 0; i < len(fb); i += 4 {
		for k := range 4 {
			fb[i+k] = c[k] + byte((uint32(fb[i+k])*(255-a)+127)/255)
		}
	}
}

// sameOrigin reports whether URLs a and b have the same origin: the same
// scheme, host and port, of a scheme whose URLs have such an origin.
// Others, such as file: and data:, have origins of their own.
func sameOrigin(a, b []byte) bool {
	oa, ok := origin(a)
	if !ok {
		return false
	}
	ob, ok := origin(b)
	return ok && bytes.EqualFold(oa, ob)
}

// origin is the scheme and authority of u, if its scheme is one of a
// host.
func origin(u []byte) ([]byte, bool) {
	i := bytes.Index(u, []byte("://"))
	if i < 0 {
		return nil, false
	}
	switch s := u[:i]; {
	case bytes.EqualFold(s, []byte("http")), bytes.EqualFold(s, []byte("https")),
		bytes.EqualFold(s, []byte("ws")), bytes.EqualFold(s, []byte("wss")):
	default:
		return nil, false
	}
	end := i + 3
	for end < len(u) && u[end] != '/' && u[end] != '?' && u[end] != '#' {
		end++
	}
	return u[:end], true
}

func withoutFragment(u []byte) []byte {
	if i := bytes.IndexByte(u, '#'); i >= 0 {
		return u[:i]
	}
	return u
}

func isDataURL(u []byte) bool {
	return len(u) >= 5 && bytes.EqualFold(u[:5], []byte("data:"))
}

func equalFoldStr(a, b string) bool {
	return len(a) == len(b) && bytes.EqualFold([]byte(a), []byte(b))
}

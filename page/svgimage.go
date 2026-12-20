package page

import (
	"bytes"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/html"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// maxSVGImages is how many SVG images a page parses.
const maxSVGImages = 64

// svgImages makes each SVG image of a page a document of its own, styled
// by its own style sheets alone, in the page's memory. Layout draws it
// from its root element like inline SVG.
type svgImages struct {
	env    style.Env
	styler *style.Computer
	doc    dom.Document // reused for each image
	sheet  css.Sheet
	n      int
	res    *layout.Resources // takes in the raster images they show
}

// isSVG reports whether b looks like an SVG document: markup whose first
// element is <svg>.
func isSVG(b []byte) bool {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	for len(b) > 0 {
		b = bytes.TrimLeft(b, " \t\r\n")
		switch {
		case bytes.HasPrefix(b, []byte("<?")), bytes.HasPrefix(b, []byte("<!--")), bytes.HasPrefix(b, []byte("<!")):
			end := []byte(">")
			if bytes.HasPrefix(b, []byte("<!--")) {
				end = []byte("-->")
			} else if k := bytes.IndexByte(b, '['); k >= 0 && k < bytes.IndexByte(b, '>') {
				end = []byte("]>") // a doctype's internal subset
			}
			i := bytes.Index(b, end)
			if i < 0 {
				return false
			}
			b = b[i+len(end):]
		default:
			return bytes.HasPrefix(b, []byte("<svg")) && len(b) > 4 && (b[4] == '>' || b[4] == '/' || b[4] <= ' ')
		}
	}
	return false
}

// images loads the raster images that the <image> and <feImage> elements
// of SVG image root show. An SVG image loads no resource but a data: URL,
// as Blink's SVGImage does.
func (si *svgImages) images(root dom.Ref, a, scratch *pagemem.Arena, opt *Options) {
	d := &si.doc
	for n := root; n != 0; n = nextNode(d, n, root) {
		if d.Kind(n) != dom.KindElement || d.NS(n) != dom.NSSVG {
			continue
		}
		if name := string(d.Name(n)); name != "image" && name != "feImage" {
			continue
		}
		href, _ := useHref(d, n)
		if href = trimSpace(href); len(href) < 5 || !bytes.EqualFold(href[:5], []byte("data:")) {
			continue
		}
		si.res.Images.Push(layout.ImageEntry{Node: n, Image: fetch(a, scratch, opt, href, Initiator{})})
	}
}

// load parses SVG image b into a document in arena a, styles it there, and
// returns its root <svg> element, or 0. Its working state goes in scratch.
func (si *svgImages) load(b []byte, a, scratch *pagemem.Arena) dom.Ref {
	if si.n >= maxSVGImages {
		return 0
	}
	si.n++
	si.doc.Init(a)
	d := &si.doc
	html.Parse(d, b, scratch)
	var root dom.Ref
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
		if d.Kind(n) == dom.KindElement && d.NS(n) == dom.NSSVG && string(d.Name(n)) == "svg" {
			root = n
			break
		}
	}
	if root == 0 {
		return 0
	}
	copies := svgUses(d, scratch)
	si.sheet.Init(scratch, css.Media{Width: float64(si.env.Width), Height: float64(si.env.Height)}, style.Props)
	for n := root; n != 0; n = nextNode(d, n, root) {
		if d.Kind(n) == dom.KindElement && d.Tag(n) == dom.TagStyle {
			si.sheet.ScopeRoot = d.Parent(n)
			addStyle(d, n, &si.sheet, scratch, "")
		}
	}
	// It sees the page's viewport and time, not what the page keeps of
	// its own elements and styles.
	env := style.Env{Author: &si.sheet, Width: si.env.Width, Height: si.env.Height, Builtin: si.env.Builtin, Time: si.env.Time, Copies: copies}
	si.styler.Compute(d, a, scratch, env)
	si.sheet = css.Sheet{}
	return root
}

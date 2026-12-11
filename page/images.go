package page

import (
	"bytes"
	"cmp"
	"slices"
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/imgdec"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// loadImages fetches the document's images and decodes them into arena a.
// URLs are resolved and images decoded in scratch, which is reset after
// each image.
func loadImages(d *dom.Document, a, scratch *pagemem.Arena, opt *Options, svgs *svgImages) *layout.Resources {
	if opt.Resources == nil {
		return nil
	}
	res := &layout.Resources{Images: pagemem.NewVec[layout.ImageEntry](a, 8), Backgrounds: pagemem.NewVec[layout.BgEntry](a, 4)}
	svgs.res = res
	bgs := bgLoad{seen: map[pagemem.Ref]bool{}, urls: map[uint64]urlEntry{}}
	base := cleanURL(bytesIn(a, 3*len(opt.BaseURL)), unsafe.Slice(unsafe.StringData(opt.BaseURL), len(opt.BaseURL)))
	seenBase := false
	md := opt.media()
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
		if d.IsElement(n) && d.NS(n) == dom.NSSVG && string(d.Name(n)) == "image" {
			if href, ok := useHref(d, n); ok && !isSpace(href) {
				res.Images.Push(layout.ImageEntry{Node: n, Image: fetch(a, scratch, opt, resolve(scratch, heldBase(scratch, opt, n, heldLoad, base), href), byElement(d, n, false))})
				scratch.Reset()
			}
			continue
		}
		if d.IsElement(n) && d.NS(n) == dom.NSSVG && string(d.Name(n)) == "feImage" {
			// Filters draw raster images; element references and SVG
			// images are left out.
			if href, ok := useHref(d, n); ok && !isSpace(href) && trimSpace(href)[0] != '#' {
				res.Images.Push(layout.ImageEntry{Node: n, Image: fetch(a, scratch, opt, resolve(scratch, heldBase(scratch, opt, n, heldLoad, base), href), byElement(d, n, false))})
				scratch.Reset()
			}
			continue
		}
		// Generated boxes, ::before and the like, are elements of no
		// namespace.
		if !d.IsElement(n) || d.NS(n) != dom.NSHTML && d.NS(n) != dom.NSNone {
			continue
		}
		// Elements inside a display: none subtree have no style.
		if d.Aux(n) != 0 {
			if s := style.Of(d, n); s.Display != style.DisplayNone {
				b := heldBase(a, opt, n, heldStyle, base)
				if s.BgImage != 0 {
					backgrounds(d, s.BgImage, res, &bgs, b, a, scratch, opt, svgs)
				}
				if s.ListImage != 0 {
					backgrounds(d, s.ListImage, res, &bgs, b, a, scratch, opt, svgs)
				}
				if s.Ext != 0 && s.X(d.Mem).Mask.Image != 0 {
					backgrounds(d, s.X(d.Mem).Mask.Image, res, &bgs, b, a, scratch, opt, svgs)
				}
			}
		}
		if d.NS(n) != dom.NSHTML {
			continue
		}
		switch t := d.Tag(n); {
		case t == dom.TagBase:
			// Only the first <base href> counts.
			if href, ok := d.Attr(n, "href"); ok && !seenBase {
				seenBase = true
				from := base
				if f := opt.baseFrom(d); f != opt.BaseURL {
					from = cleanURL(bytesIn(scratch, 3*len(f)), unsafe.Slice(unsafe.StringData(f), len(f)))
				}
				// A data: or javascript: URL is no base URL, as in Chrome.
				if u := resolve(scratch, from, href); !hasScheme(u, "data:") && !hasScheme(u, "javascript:") {
					base = append(bytesIn(a, len(u)), u...)
				}
				scratch.Reset()
			}
		case t == dom.TagImg:
			src, density, ok := imageSource(d, n, &md, scratch)
			if !ok {
				scratch.Reset()
				continue
			}
			img, svg := fetchImage(a, scratch, opt, svgs, resolve(scratch, heldBase(scratch, opt, n, heldLoad, base), src), byElement(d, n, false))
			res.Images.Push(layout.ImageEntry{Node: n, Image: img, SVG: svg, Density: density, Loading: loading(opt)})
			scratch.Reset()
		case t == dom.TagInput && style.InputType(d, n) == "image":
			src, ok := d.Attr(n, "src")
			if !ok || isSpace(src) {
				continue
			}
			img, svg := fetchImage(a, scratch, opt, svgs, resolve(scratch, heldBase(scratch, opt, n, heldLoad, base), src), byElement(d, n, false))
			res.Images.Push(layout.ImageEntry{Node: n, Image: img, SVG: svg, Loading: loading(opt)})
			scratch.Reset()
		case t == dom.TagObject || t == dom.TagEmbed:
			// An image is loaded, and a document is shown as a frame, but
			// for an SVG one, loaded as an image that sizes the box;
			// anything else is a plugin, which Chrome has none for.
			src := layout.ObjectURL(d, n)
			if len(src) == 0 {
				continue
			}
			u := resolve(scratch, heldBase(scratch, opt, n, heldLoad, base), src)
			switch layout.ObjectContent(d, n) {
			case layout.ObjectImage:
				img, svg, found := loadImage(a, scratch, opt, svgs, u, byElement(d, n, false))
				res.Images.Push(layout.ImageEntry{Node: n, Image: img, SVG: svg, Failed: !found, Doc: found && img == 0 && svg == 0})
			case layout.ObjectFrame:
				// An object whose document is not found shows its fallback
				// content, an embed the error page.
				var svg dom.Ref
				found := true
				if svgURL(d, n, u) || t == dom.TagObject {
					_, svg, found = loadImage(a, scratch, opt, svgs, u, byElement(d, n, false))
				}
				res.Images.Push(layout.ImageEntry{Node: n, SVG: svg, Doc: svg == 0 && (found || t == dom.TagEmbed), Failed: !found && t == dom.TagObject})
			}
			scratch.Reset()
		case t == dom.TagVideo:
			poster, ok := d.Attr(n, "poster")
			if !ok || isSpace(poster) {
				continue
			}
			res.Images.Push(layout.ImageEntry{Node: n, Image: fetch(a, scratch, opt, resolve(scratch, heldBase(scratch, opt, n, heldLoad, base), poster), byElement(d, n, false))})
			scratch.Reset()
		}
	}
	imgs := res.Images.Slice()
	slices.SortFunc(imgs, func(x, y layout.ImageEntry) int { return int(int64(x.Node) - int64(y.Node)) })
	slices.SortFunc(res.Backgrounds.Slice(), func(x, y layout.BgEntry) int { return cmp.Compare(x.Style, y.Style) })
	return res
}

// loading reports whether the image last fetched is still on its way.
func loading(opt *Options) bool { return opt.cache != nil && opt.cache.pending }

type urlEntry struct {
	image   pagemem.Ref
	svg     dom.Ref
	loading bool
}

// bgLoad is what loading backgrounds has done so far: the image layers
// loaded, and the URLs fetched by hash, so that each loads once.
type bgLoad struct {
	seen map[pagemem.Ref]bool
	urls map[uint64]urlEntry
}

// backgrounds loads the url() layers from top, a background's, a mask's
// or a list-style-image, that are not loaded yet.
func backgrounds(d *dom.Document, top pagemem.Ref, res *layout.Resources, bgs *bgLoad, base []byte, a, scratch *pagemem.Arena, opt *Options, svgs *svgImages) {
	for ref := top; ref != 0; {
		img, _ := style.GetImage(d.Mem, ref)
		next := img.Next
		if img.Kind != style.ImageURL || bgs.seen[ref] {
			ref = next
			continue
		}
		u := resolve(scratch, base, d.Mem.Slice(img.URL, img.URLLen))
		h := fnv(u)
		e, ok := bgs.urls[h]
		if !ok {
			e.image, e.svg = fetchImage(a, scratch, opt, svgs, u, byCSS(false))
			e.loading = loading(opt)
			bgs.urls[h] = e
		}
		scratch.Reset()
		bgs.seen[ref] = true
		res.Backgrounds.Push(layout.BgEntry{Style: ref, Image: e.image, SVG: e.svg, Loading: e.loading})
		ref = next
	}
}

func fnv(b []byte) uint64 {
	h := uint64(14695981039346656037)
	for _, c := range b {
		h = (h ^ uint64(c)) * 1099511628211
	}
	return h
}

// bytesIn is an empty slice with room for n bytes in arena a.
func bytesIn(a *pagemem.Arena, n int) []byte {
	return a.Memory().Slice(a.AllocUninit(uint32(n+1), 1), uint32(n+1))[:0]
}

// resolve resolves ref against base in arena a.
func resolve(a *pagemem.Arena, base, ref []byte) []byte {
	clean := cleanURL(bytesIn(a, 3*len(ref)), ref)
	n := len(base) + len(clean) + 4
	return resolveURL(bytesIn(a, n), bytesIn(a, n), base, clean)
}

func isSpace(b []byte) bool {
	for _, c := range b {
		if c > ' ' {
			return false
		}
	}
	return true
}

// next is the node after n in tree order.
func next(d *dom.Document, n dom.Ref) dom.Ref {
	if c := d.FirstChild(n); c != 0 {
		return c
	}
	for ; n != 0; n = d.Parent(n) {
		if s := d.Next(n); s != 0 {
			return s
		}
	}
	return 0
}

// fetch loads and decodes one image into a and returns the Ref of its
// layout.Image record, or 0 on failure. The URL handed to Options.Resources
// is page memory, valid during the call only.
func fetch(a, scratch *pagemem.Arena, opt *Options, u []byte, by Initiator) pagemem.Ref {
	if len(u) == 0 {
		return 0
	}
	s := unsafe.String(unsafe.SliceData(u), len(u))
	b, err := load(opt, scratch, s, KindImage, by)
	if err != nil {
		return 0
	}
	if opt.cache != nil {
		return opt.cache.image(opt, scratch, s, b)
	}
	return decode(a, scratch, opt, b)
}

// fetchImage is fetch for an element's image, which may be an SVG
// document: its root element is then returned instead.
func fetchImage(a, scratch *pagemem.Arena, opt *Options, svgs *svgImages, u []byte, by Initiator) (pagemem.Ref, dom.Ref) {
	img, svg, _ := loadImage(a, scratch, opt, svgs, u, by)
	return img, svg
}

// svgURL reports whether object or embed n names an SVG document, by its
// type or, without one, URL u's extension.
func svgURL(d *dom.Document, n dom.Ref, u []byte) bool {
	if t, ok := d.Attr(n, "type"); ok && len(t) > 0 {
		return asciiEqualFold(t, "image/svg+xml")
	}
	u = withoutFragment(u)
	if i := bytes.IndexByte(u, '?'); i >= 0 {
		u = u[:i]
	}
	return len(u) > 4 && asciiEqualFold(u[len(u)-4:], ".svg")
}

// loadImage is fetchImage that also reports whether the image's URL was
// found, whatever it holds.
func loadImage(a, scratch *pagemem.Arena, opt *Options, svgs *svgImages, u []byte, by Initiator) (pagemem.Ref, dom.Ref, bool) {
	if len(u) == 0 {
		return 0, 0, false
	}
	s := unsafe.String(unsafe.SliceData(u), len(u))
	b, err := load(opt, scratch, s, KindImage, by)
	if err != nil {
		return 0, 0, false
	}
	if isSVG(b) {
		root := svgs.load(b, a, scratch)
		if root != 0 {
			svgs.images(root, a, scratch, opt)
		}
		return 0, root, true
	}
	if opt.cache != nil {
		return opt.cache.image(opt, scratch, s, b), 0, true
	}
	return decode(a, scratch, opt, b), 0, true
}

// decode decodes image file b into a layout.Image record in a, or 0.
func decode(a, scratch *pagemem.Arena, opt *Options, b []byte) pagemem.Ref {
	img, err := imgdec.Decode(b, a, scratch, opt.MaxMemory/16)
	if err != nil {
		return 0
	}
	im := layout.Image{Pix: img.Pix, W: img.W, H: img.H}
	if imgdec.IsJPEG(b) {
		im.JPEG, im.N = a.AllocUninit(uint32(len(b)), 1), uint32(len(b))
		copy(a.Memory().Slice(im.JPEG, im.N), b)
	}
	rec := a.Alloc(uint32(unsafe.Sizeof(layout.Image{})), 4)
	*(*layout.Image)(a.Memory().Ptr(rec)) = im
	return rec
}

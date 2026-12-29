package layout

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// What an <object> or <embed> loads, as Chrome tells from its type
// attribute or else the extension of its URL: a document, shown in a
// frame, which an unknown type or none is; an image; or something only
// a plugin shows, which Chrome has none for.
const (
	ObjectFrame = iota
	ObjectImage
	ObjectPlugin
)

// ObjectURL is the URL object or embed element n loads, its data or src
// attribute, trimmed; empty for none.
func ObjectURL(d *dom.Document, n dom.Ref) []byte {
	name := "data"
	if d.Tag(n) == dom.TagEmbed {
		name = "src"
	}
	u, _ := d.Attr(n, name)
	return trimSpaces(u)
}

// ObjectContent is what object or embed element n loads: by its type
// attribute, lowercased and without parameters, else by the extension
// of its URL's last path segment.
func ObjectContent(d *dom.Document, n dom.Ref) uint8 {
	t, _ := d.Attr(n, "type")
	for i, c := range t {
		if c == ';' {
			t = t[:i]
			break
		}
	}
	if len(t) == 0 {
		return extContent(ObjectURL(d, n))
	}
	switch {
	case imageType(t):
		return ObjectImage
	case docType(t):
		return ObjectFrame
	}
	return ObjectPlugin
}

// imageType reports whether MIME type t is of an image Chrome decodes
// itself, which an SVG image is not: an object or embed shows that as a
// document.
func imageType(t []byte) bool {
	for _, x := range [...]string{"image/png", "image/x-png", "image/apng", "image/jpeg", "image/jpg", "image/pjpeg",
		"image/gif", "image/webp", "image/bmp", "image/x-icon", "image/vnd.microsoft.icon", "image/x-xbitmap", "image/avif"} {
		if equalFold(t, x) {
			return true
		}
	}
	return false
}

// docType reports whether MIME type t is of a document Chrome shows in a
// frame: text other than the kinds it downloads, XML, JSON, script, SVG
// and PDF, which its viewer shows.
func docType(t []byte) bool {
	if hasPrefixFold(t, "text/") {
		for _, x := range [...]string{"text/calendar", "text/x-calendar", "text/x-vcalendar", "text/vcalendar", "text/vcard",
			"text/x-vcard", "text/directory", "text/ldif", "text/qif", "text/x-qif", "text/x-csv", "text/x-vcf", "text/rtf",
			"text/comma-separated-values", "text/csv", "text/tab-separated-values", "text/tsv", "text/ofx",
			"text/vnd.sun.j2me.app-descriptor"} {
			if equalFold(t, x) {
				return false
			}
		}
		return true
	}
	for _, x := range [...]string{"image/svg+xml", "application/xml", "application/xhtml+xml", "application/json",
		"application/javascript", "application/ecmascript", "application/x-javascript", "message/rfc822",
		"multipart/related", "application/x-mimearchive", "application/pdf"} {
		if equalFold(t, x) {
			return true
		}
	}
	return hasPrefixFold(t, "application/") && (hasSuffixFold(t, "+xml") || hasSuffixFold(t, "+json"))
}

// extContent is what a URL whose type is not given loads, by the type
// Chrome knows for the extension of its last path segment: a document if
// it knows none.
func extContent(u []byte) uint8 {
	for i, b := range u {
		if b == '?' || b == '#' {
			u = u[:i]
			break
		}
	}
	dot := -1
	for i, b := range u {
		switch b {
		case '.':
			dot = i
		case '/':
			dot = -1
		}
	}
	if dot < 0 {
		return ObjectFrame
	}
	ext := u[dot+1:]
	for _, m := range extTypes {
		for _, x := range m[1:] {
			if equalFold(ext, x) {
				switch t := []byte(m[0]); {
				case imageType(t):
					return ObjectImage
				case docType(t):
					return ObjectFrame
				}
				return ObjectPlugin
			}
		}
	}
	return ObjectFrame
}

// extTypes are the MIME types Chrome knows extensions by, each with its
// extensions, in the order it looks them up.
var extTypes = [...][]string{
	{"video/webm", "webm"}, {"audio/mpeg", "mp3"}, {"application/wasm", "wasm"}, {"application/x-chrome-extension", "crx"},
	{"application/xhtml+xml", "xhtml", "xht", "xhtm"}, {"audio/flac", "flac"}, {"audio/matroska", "mka"},
	{"audio/ogg", "ogg", "oga", "opus"}, {"audio/wav", "wav"}, {"audio/x-m4a", "m4a"}, {"image/avif", "avif"},
	{"image/gif", "gif"}, {"image/jpeg", "jpeg", "jpg", "jpe"}, {"image/jxl", "jxl"}, {"image/png", "png"},
	{"image/apng", "apng"}, {"image/svg+xml", "svg", "svgz"}, {"image/webp", "webp"}, {"multipart/related", "mht", "mhtml"},
	{"text/css", "css"}, {"text/html", "html", "htm", "shtml", "shtm"}, {"text/javascript", "js", "mjs"}, {"text/xml", "xml"},
	{"video/matroska", "mkv"}, {"video/mp4", "mp4", "m4v"}, {"video/ogg", "ogv", "ogm"}, {"text/csv", "csv"},
	{"image/x-icon", "ico"}, {"application/epub+zip", "epub"}, {"application/font-woff", "woff"}, {"application/gzip", "gz", "tgz"},
	{"application/json", "json"}, {"application/msword", "doc", "dot"}, {"application/octet-stream", "bin", "exe", "com"},
	{"application/pdf", "pdf"}, {"application/pkcs7-mime", "p7m", "p7c", "p7z"}, {"application/pkcs7-signature", "p7s"},
	{"application/postscript", "ps", "eps", "ai"}, {"application/rdf+xml", "rdf"}, {"application/rss+xml", "rss"},
	{"application/rtf", "rtf"}, {"application/vnd.android.package-archive", "apk"}, {"application/vnd.mozilla.xul+xml", "xul"},
	{"application/vnd.ms-excel", "xls"}, {"application/vnd.ms-powerpoint", "ppt"},
	{"application/vnd.openxmlformats-officedocument.presentationml.presentation", "pptx"},
	{"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "xlsx"},
	{"application/vnd.openxmlformats-officedocument.wordprocessingml.document", "docx"},
	{"application/x-mpegurl", "m3u8"}, {"application/x-pkcs12", "p12", "pfx"}, {"application/x-shockwave-flash", "swf", "swl"},
	{"application/x-tar", "tar"}, {"application/x-x509-ca-cert", "cer", "crt"}, {"application/zip", "zip"}, {"audio/webm", "weba"},
	{"image/bmp", "bmp"}, {"image/jpeg", "jfif", "pjpeg", "pjp"}, {"image/tiff", "tiff", "tif"}, {"image/x-xbitmap", "xbm"},
	{"message/rfc822", "eml"}, {"text/calendar", "ics"}, {"text/html", "ehtml"}, {"text/markdown", "md"},
	{"text/plain", "txt", "text"}, {"text/vtt", "vtt"}, {"text/x-sh", "sh"}, {"text/xml", "xsl", "xbl", "xslt"},
	{"video/mpeg", "mpeg", "mpg", "mpe"},
}

func hasSuffixFold(b []byte, s string) bool {
	return len(b) >= len(s) && equalFold(b[len(b)-len(s):], s)
}

// How an <object> or <embed> shows, as Chrome does.
const (
	objectNone   = iota // no box of its own: an object shows its fallback content
	objectImage         // the image it loaded
	objectPlugin        // a plugin Chrome has none for: its placeholder
	objectEmpty         // an image that did not load, or an image type without a URL: an empty box
	objectDoc           // the document it loaded, as a frame
	objectBlank         // nothing loaded: a blank box
)

func (e *engine) objectKind(n dom.Ref) uint8 {
	d := e.doc
	object := d.Tag(n) == dom.TagObject
	if ie := e.imageEntry(n); ie != nil {
		switch {
		case ie.Image != 0 || ie.SVG != 0:
			return objectImage
		case ie.Doc:
			return objectDoc
		case ie.Failed && object:
			return objectNone
		case ie.Failed:
			return objectEmpty
		}
	}
	u := ObjectURL(d, n)
	switch ObjectContent(d, n) {
	case ObjectImage:
		if object && len(u) > 0 {
			return objectNone
		}
		return objectEmpty
	case ObjectPlugin:
		if object && e.hasFallback(n) {
			return objectNone
		}
		return objectPlugin
	}
	if _, typed := d.Attr(n, "type"); object && len(u) == 0 && !typed && e.hasFallback(n) {
		return objectNone
	}
	return objectBlank
}

// svgDocument draws SVG document root in the content box at (x, y),
// w×h, as Chrome draws an object's or embed's: laid out in the box at
// the size its width and height give, not scaled to the box as an image.
func (e *engine) svgDocument(root dom.Ref, x, y, w, h float32) {
	sw, sh := w, h
	if v, ok := e.svgLenOK(root, "width", w); ok {
		sw = v
	}
	if v, ok := e.svgLenOK(root, "height", h); ok {
		sh = v
	}
	if bg := e.svgStyle(root).Background; bg>>24 != 0 {
		x0, y0 := snap(x), snap(y)
		e.list.add(CmdRect, x0, y0, snap(x+w)-x0, snap(y+h)-y0, bg, 0)
	}
	c0 := e.list.Cmds.Len()
	e.svg(root, x, y, sw, sh, true)
	e.markImage(c0)
	e.clip(c0, x, y, x+w, y+h)
}

// markImage notes the masks the commands from c0 draw as those of one
// SVG image.
func (e *engine) markImage(c0 int) {
	e.images++
	for i := c0; i < e.list.Cmds.Len(); i++ {
		if c := e.list.Cmds.At(i); (c.Kind == CmdMask || c.Kind == CmdMaskTwo) && c.Mask != 0 {
			if e.imageMasks.Cap() == 0 {
				e.imageMasks = pagemem.NewVec[[2]uint32](e.scratch, 8)
			}
			e.imageMasks.Push([2]uint32{c.Mask, e.images})
		}
	}
}

// imageOf is the number of the SVG image that drew mask, or 0.
func (e *engine) imageOf(mask pagemem.Ref) uint32 {
	for _, m := range e.imageMasks.Slice() {
		if m[0] == mask {
			return m[1]
		}
	}
	return 0
}

// noEmbed reports whether n is an embed element that has neither a src
// nor a type attribute, which generates no box.
func (e *engine) noEmbed(n dom.Ref) bool {
	d := e.doc
	if !d.IsHTML(n, dom.TagEmbed) {
		return false
	}
	_, src := d.Attr(n, "src")
	_, typ := d.Attr(n, "type")
	return !src && !typ
}

// hasFallback reports whether object n has fallback content: content
// besides white space and param elements.
func (e *engine) hasFallback(n dom.Ref) bool {
	d := e.doc
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		switch d.Kind(c) {
		case dom.KindElement:
			if !d.IsHTML(c, dom.TagParam) {
				return true
			}
		case dom.KindText:
			for _, b := range d.Data(c) {
				if !isSpace(b) {
					return true
				}
			}
		}
	}
	return false
}

package page

import (
	crand "crypto/rand"
	"encoding/hex"
	"html"
	"net/http"
	"net/url"
	"strings"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
)

// A PDF a page goes to, or a frame, object or embed loads, is shown as
// Chrome shows it: in a document of its own, of type application/pdf,
// whose body holds only an embed of that type (the template
// MimeHandlerViewAttachHelper and PdfViewerStreamManager make), and in
// that embed the viewer, a document of the PDF viewer extension's origin.

// PDFViewerURL is the URL of the document of the viewer a PDF document's
// embed shows, Chrome's PDF viewer extension's.
const PDFViewerURL = "chrome-extension://mhjfbmdgcfjbbpaeojofohoefgiehjai/index.html"

// IsPDF reports whether a document answered with Content-Type typ and
// body is a PDF: of type application/pdf, or of none and sniffed as one,
// as net::SniffMimeType does from its "%PDF-" signature.
func IsPDF(typ string, body []byte) bool {
	if typ == "" {
		typ = http.DetectContentType(body)
	}
	t, _, _ := strings.Cut(typ, ";")
	return strings.EqualFold(strings.TrimSpace(t), "application/pdf")
}

// PDFDocument is the document Chrome makes to show a PDF in: a dark page
// whose embed fills it, named by a random identifier. The embed of an
// object or embed element's document is on a slightly lighter page than
// a frame's or a tab's, as in Chrome 143.
func PDFDocument(plugin bool) []byte {
	var id [16]byte
	crand.Read(id[:])
	name := strings.ToUpper(hex.EncodeToString(id[:]))
	bg := "38, 38, 38"
	if plugin {
		bg = "40, 40, 40"
	}
	return []byte(`<!DOCTYPE html><html><head></head><body style="height: 100%; width: 100%; overflow: hidden; margin:0px; background-color: rgb(` +
		bg + `);"><embed name="` + name + `" style="position:absolute; left: 0; top: 0;" width="100%" height="100%" src="about:blank" type="application/pdf" internalid="` +
		name + `"></body></html>`)
}

// PDF is the file the page's document shows, if it is a PDF document.
func (p *Page) PDF() []byte { return p.opt.PDFFile }

// PDFEmbed reports whether n is the embed of a PDF document that shows
// its viewer.
func (p *Page) PDFEmbed(n Node) bool {
	return n.p == p && p.opt.PDFFile != nil && pdfEmbed(p.doc, n.ref())
}

func pdfEmbed(d *dom.Document, n dom.Ref) bool {
	if !d.IsHTML(n, dom.TagEmbed) {
		return false
	}
	_, ok := d.Attr(n, "internalid")
	t, _ := d.Attr(n, "type")
	return ok && strings.EqualFold(string(t), "application/pdf")
}

// OfferPDF offers the page's PDF, of its document at u, to Options.PDF,
// reporting whether the embedder took it, to show it its own way.
func (p *Page) OfferPDF(u string) bool { return p.opt.offerPDF(u) }

func (o *Options) offerPDF(u string) bool {
	if o.PDFFile == nil || o.PDF == nil || o.pdfOffers == nil {
		return false
	}
	taken, ok := o.pdfOffers[u]
	if !ok {
		taken = o.PDF(u, o.PDFFile)
		o.pdfOffers[u] = taken
	}
	return taken
}

// PDFName is the name the PDF at u is saved under: its URL's last path
// segment, unescaped, as the viewer's getFilenameFromURL has it, with
// ".pdf" added if it has another extension or none.
func PDFName(u string) string {
	name := "document"
	if v, err := url.Parse(u); err == nil {
		p := v.EscapedPath()
		if i := strings.LastIndexAny(p, `/\`); i >= 0 {
			p = p[i+1:]
		}
		if s, err := url.PathUnescape(p); err == nil {
			p = s
		}
		if p != "" {
			name = p
		}
	}
	if !strings.HasSuffix(strings.ToLower(name), ".pdf") {
		name += ".pdf"
	}
	return name
}

// pdfPlaceholder is what a viewer without scripts shows of the PDF at
// u: that it cannot show it, and a link to download it from blob: URL
// save, if any.
func pdfPlaceholder(u, save string) []byte {
	name := html.EscapeString(PDFName(u))
	return []byte(`<!DOCTYPE html><html dir="ltr" lang="en"><head><meta charset="utf-8"><title>` + name + `</title><style>
html, body { height: 100%; margin: 0; }
body { background: rgb(40, 40, 40); color: rgb(227, 227, 227); font: 13px Roboto, Arial, sans-serif; display: flex;
  flex-direction: column; align-items: center; justify-content: center; gap: 16px; -webkit-user-select: none; overflow: hidden; }
#name { font-size: 15px; max-width: 90%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
#download { background: rgb(168, 199, 250); color: rgb(6, 46, 111); border-radius: 18px; padding: 9px 24px;
  font-weight: 500; text-decoration: none; }
</style></head><body><svg width="48" height="48" viewBox="0 0 24 24" fill="rgb(227, 227, 227)" aria-hidden="true">` +
		`<path d="M6 2a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8l-6-6H6zm7 1.5L18.5 9H13V3.5z"/></svg>` +
		`<div id="name">` + name + `</div><div id="message">This PDF can't be shown here.</div>` +
		`<a id="download" href="` + html.EscapeString(save) + `" download="` + name + `">Download</a></body></html>`)
}

// objectPDF is what an object or embed element loaded from the URL its
// attribute attr gave: a PDF, body, or something else, nil.
type objectPDF struct {
	attr, url string
	body      []byte
}

// ProbeObject loads what object or embed element n names, if it loads a
// document, and keeps it if it is a PDF, for ObjectPDF to give the
// page's runtime to show live in a frame of its own, as Chrome shows it.
// It loads it once for each URL the element names, and reports whether
// it found a PDF now.
func (p *Page) ProbeObject(n Node) bool {
	d, r := p.doc, n.ref()
	if n.p != p || r == 0 || d.Tag(r) != dom.TagObject && d.Tag(r) != dom.TagEmbed || p.opt.Resources == nil || pdfEmbed(d, r) ||
		layout.ObjectContent(d, r) != layout.ObjectFrame {
		return false
	}
	attr := string(layout.ObjectURL(d, r))
	if o, ok := p.objPDFs[r]; ok && o.attr == attr || attr == "" {
		return false
	}
	if p.objPDFs == nil {
		p.objPDFs = map[dom.Ref]objectPDF{}
	}
	fp := framePainter{doc: d, mem: p.mem, opt: &p.opt}
	fp.tmp.Init(p.mem)
	defer fp.tmp.Reset()
	u := string(resolve(&fp.tmp, fp.baseURL(), []byte(attr)))
	o := objectPDF{attr: attr, url: u}
	if b, err := load(&p.opt, &fp.tmp, u, KindDocument, byElement(d, r, false)); err == nil && IsPDF("", b) {
		o.body = append([]byte(nil), b...)
	}
	p.objPDFs[r] = o
	return o.body != nil
}

// ObjectPDF is the URL and the file of the PDF object or embed element n
// loaded, while it still names it.
func (p *Page) ObjectPDF(n Node) (url string, body []byte, ok bool) {
	if n.p != p {
		return "", nil, false
	}
	o, ok := p.objPDFs[n.ref()]
	if !ok || o.body == nil {
		return "", nil, false
	}
	if string(layout.ObjectURL(p.doc, n.ref())) != o.attr || !n.IsConnected() {
		delete(p.objPDFs, n.ref())
		return "", nil, false
	}
	return o.url, o.body, true
}

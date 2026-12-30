package js

import (
	"cmp"
	"errors"
	"fmt"
	stdhtml "html"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samyfodil/avrid/html"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/panics"
	wjs "github.com/samyfodil/warp/js"
)

// A frame's document runs its scripts in a runtime of its own, a window
// of the page's group: the page's runtime loads it in the background once
// the frame element is in the document with a URL to show, laid out or
// not, shows its page live in the frame (see page.Page.SetFrame), and
// runs its tasks and
// renders it as it runs and renders its own. Windows message each other
// with postMessage alone: no frame's document is another's to script, as
// one of another origin is not.

// frameDoc is the document of frame element el: the window whose id in
// the group is win, at url, its runtime once it is loaded, and the load
// on its way. src is the URL of el's src attribute it last loaded, which
// its own navigations, and those of links that target it, leave.
type frameDoc struct {
	el    page.Node
	win   int
	url   string
	src   string
	rt    *Runtime
	ready chan frameLoad
	// loaded is set once the element's load event has fired for the
	// document it shows.
	loaded bool
	// srcdoc is the srcdoc the element's document was last loaded from.
	srcdoc string
	// navigated is set once a navigation, not the element's src, loaded
	// its document: it stays without one, as in Chrome.
	navigated bool
	// nav is the navigation automation started that is loading its
	// document, if one is.
	nav *FrameNav
	// how is how the document loading takes its place in the joint
	// session history, travel the entry a traversal of it loads, and path
	// where the frame is in it.
	how    Handling
	travel *frameEntry
	path   string
}

// A FrameNav is a navigation of a frame that automation started, as Goto
// starts one. Done is set once it has come to something: the document it
// loaded, its Runtime, from the response at URL with Status, StatusText
// and Header; Err, why it did not; or neither, for one within the
// frame's document.
type FrameNav struct {
	Done       bool
	Runtime    *Runtime
	Err        error
	URL        string
	Status     int
	StatusText string
	Header     http.Header
	fd         *frameDoc
}

// Gone reports whether the frame shows another document than the one n
// loaded, or none.
func (n *FrameNav) Gone() bool { return n.fd.rt != n.Runtime }

// ErrDownloaded is the error a frame's document fails to load with when
// the browser downloads what came in its place, as Chrome does an
// attachment or a type it does not show: the frame keeps the document it
// had, and fires no load event.
var ErrDownloaded = errors.New("js: the frame's navigation became a download")

// ErrDownloadBlocked is the error a frame's document fails to load with
// when it would be a download, but the Request has NoDownload set: the
// frame keeps the document it had, and Chrome's warning is logged.
var ErrDownloadBlocked = errors.New("js: the sandboxed frame's navigation would be a download")

func (n *FrameNav) fail(err error) {
	if !n.Done {
		n.Done, n.Err = true, err
	}
}

// ErrorPageURL is the URL of the document ErrorPage gives, as Chrome's
// error page has it, where the URL that failed is that of its entry of the
// session history.
const ErrorPageURL = "chrome-error://chromewebdata/"

// ErrorPage is the document shown, in a page or a frame, in place of the
// one at u that could not be fetched, for err, as Chrome shows its error
// page, titled with u's host.
func ErrorPage(u string, err error) []byte {
	title := u
	if v, perr := url.Parse(u); perr == nil && v.Hostname() != "" {
		title = v.Hostname()
	}
	return []byte(`<!doctype html><title>` + stdhtml.EscapeString(title) + `</title>
<body style="font: 15px sans-serif; color: #3c4043; margin: 48px">
<h2 style="font-weight: 500">This page cannot be loaded</h2><p>` + stdhtml.EscapeString(err.Error()) + `</p>`)
}

// ErrFrameDetached is the error of a frame's navigation whose element
// left its document, or whose window closed, before it loaded.
var ErrFrameDetached = errors.New("js: the frame was detached")

// frameLoad is a frame's document src, from url after redirects, or why
// it did not load, and the scripts and style sheets it names in its tags,
// by URL, fetched with it for its parser to have in hand.
type frameLoad struct {
	src []byte
	url string
	err error
	pre map[string]prefetched
	// asked is the URL the document was asked for, and timing how it was
	// fetched.
	asked  string
	timing page.Timing
	// refresh is the response's Refresh header.
	refresh string
	// srcdoc is set for an iframe's srcdoc, shown at about:srcdoc.
	srcdoc bool
	// at, status, statusText and header are those of the response, and
	// user is set for a navigation the user started, not the page.
	at         string
	status     int
	statusText string
	header     http.Header
	user       bool
	// travel is the entry of the session history a traversal loads the
	// document as, and upload what was posted for it, 0 for nothing.
	travel *frameEntry
	upload uint64
	// policy is the referrer policy the document was asked for by, hop
	// its request's referrer after redirects (Response.Referrer), and
	// docPolicy the referrer policy its own header gives it.
	policy, hop, docPolicy string
	// pdf is the PDF a PDF document shows, src then being Chrome's
	// document for it; for the viewer of one, which is src, it is
	// downloaded from blob: URL save.
	pdf  []byte
	save string
}

// prefetched is a resource a frame's document was prefetched with, and
// how it was fetched.
type prefetched struct {
	b []byte
	t page.Timing
}

// srcdocURL is the URL of the document of an iframe's srcdoc.
const srcdocURL = "about:srcdoc"

// frameURL is the URL frame element n shows a document of its own from,
// or "" for none: an iframe's srcdoc, at srcdocURL, or its src, not an
// about: or javascript: URL.
func (r *Runtime) frameURL(n page.Node) string {
	if r.page.PDFEmbed(n) {
		// The viewer, but where the embedder shows the PDF its own way.
		if r.page.OfferPDF(r.page.URL()) {
			return ""
		}
		return page.PDFViewerURL
	}
	if n.LocalName() != "iframe" {
		// An object's or embed's PDF, once it is laid out as a frame.
		if _, _, ok := r.page.FrameSize(n); !ok {
			return ""
		}
		u, _, _ := r.page.ObjectPDF(n)
		return u
	}
	if n.HasAttr("srcdoc") {
		return srcdocURL
	}
	src, ok := n.Attr("src")
	src = strings.TrimSpace(src)
	if !ok || src == "" {
		return ""
	}
	base, ok := parseURL(r.page.URL(), nil, nil, stNone)
	if !ok {
		return ""
	}
	u, ok := parseURL(src, base, nil, stNone)
	if !ok {
		return ""
	}
	switch s := u.String(); {
	case strings.HasPrefix(s, "http:"), strings.HasPrefix(s, "https:"), strings.HasPrefix(s, "data:"):
		return s
	}
	return ""
}

// syncFrames loads the documents of the frame elements with URLs to
// show, laid out or not, as Chrome loads a hidden frame's, again for one
// whose URL changed, and closes those of elements that left the
// document, each time the page is laid out anew.
func (r *Runtime) syncFrames() {
	if r.page.Stats.Laid == r.framesLaid && r.framesLaid != 0 && !r.framesDue {
		return
	}
	r.framesLaid, r.framesDue = r.page.Stats.Laid, false
	if r.opt.Fetch == nil {
		r.renameFrames()
		return
	}
	r.probeObjects()
	// A frame whose element left the document closes, and loads again if
	// the element was only moved, as Chrome loads a moved iframe again.
	kept := r.frames[:0]
	for _, fd := range r.frames {
		if fd.rt != nil && fd.rt.unloaded && fd.ready == nil {
			fd.close(r)
			continue
		}
		kept = append(kept, fd)
	}
	clear(r.frames[len(kept):])
	r.frames = kept
	for _, n := range frameElements(r.page.Document()) {
		u := r.frameURL(n)
		fd := r.frameOf(n)
		switch {
		case u == "" && fd == nil:
		case fd == nil:
			r.openFrame(n, u)
		case u == "" && fd.src != "" && n.LocalName() != "iframe":
			// An object or embed that no longer names its PDF closes.
			fd.src, fd.navigated = "", false
		case u == "" && fd.src != "":
			// An iframe whose src or srcdoc went navigates to about:blank,
			// a window of the page's, whose load event follows in a task,
			// as in Chrome.
			fd.src, fd.navigated = "", false
			el := n
			r.queueTask(func() { r.loadBlank(el) })
		case u != fd.src && fd.rt != nil && fd.ready == nil && sameDocument(fd.rt.page.URL(), u):
			// One that differs from the document's URL only in a fragment
			// goes to the fragment in the document, as in Chrome.
			fd.src = u
			fd.rt.Navigate(u)
		case u != fd.src && u != "", u == srcdocURL && srcdocOf(n) != fd.srcdoc:
			fd.src = u
			r.loadFrame(fd, u, nil, r.framePolicy(n))
		}
	}
	keep := r.frames[:0]
	for _, fd := range r.frames {
		if fd.el.IsConnected() && (fd.src != "" || fd.navigated) {
			keep = append(keep, fd)
			continue
		}
		if fd.rt != nil {
			fd.rt.Unload()
		}
		fd.close(r)
	}
	clear(r.frames[len(keep):])
	r.frames = keep
	r.renameFrames()
}

// framesLeaving fires the unload events of the documents of the frames
// in subtree n as it leaves its parent, as Blink's ChildFrameDisconnector
// does before a node is removed; syncFrames then closes them.
func (r *Runtime) framesLeaving(n page.Node) {
	for _, b := range slices.Clone(r.blanks) {
		if !b.unloaded && (b.el == n || n.Contains(b.el)) {
			r.unloadBlank(b)
		}
	}
	for _, fd := range r.frames {
		if fd.rt != nil && !fd.rt.unloaded && (fd.el == n || n.Contains(fd.el)) {
			fd.rt.Unload()
			r.framesDue = true
		}
	}
}

// frameNavigating fires beforeunload in the document of iframe el as a
// change of its src or srcdoc navigates it, as Chrome does as the
// attribute is set, and reports whether it may go.
func (r *Runtime) frameNavigating(el page.Node) bool {
	fd := r.frameOf(el)
	if fd == nil || fd.rt == nil || fd.ready != nil {
		return true
	}
	u := r.frameURL(el)
	switch {
	case u == srcdocURL && srcdocOf(el) != fd.srcdoc:
	case u == fd.src, u != "" && sameDocument(fd.rt.page.URL(), u):
		return true
	}
	return fd.rt.BeforeUnload()
}

// openFrame starts loading the document at u, which frame element el
// shows, in a window of its own, in place of the about:blank one it had.
func (r *Runtime) openFrame(el page.Node, u string) *frameDoc {
	if b := r.blankFor(el, false); b != nil {
		r.closeBlank(b)
	}
	fd := &frameDoc{el: el, win: r.grp.id(), src: u, path: r.framePath(el)}
	r.grp.parents[fd.win] = r.win
	r.frames = append(r.frames, fd)
	if f := r.restoring(fd); f != nil {
		r.reloadFrame(fd, *f)
		return fd
	}
	r.loadFrame(fd, u, nil, r.framePolicy(el))
	return fd
}

// framePolicy is the referrer policy iframe el loads what its src names
// by: that of its referrerpolicy attribute, else the document's.
func (r *Runtime) framePolicy(el page.Node) string {
	v, _ := el.Attr("referrerpolicy")
	return cmp.Or(page.ReferrerPolicy(v).Policy(), r.page.ReferrerPolicy())
}

// renameFrames gives the window, and those of its about:blank frames, the
// properties of their frames, by number and by name, for the iframes
// their documents have now.
func (r *Runtime) renameFrames() {
	if keys := r.frameKeysOf(r.win); !slices.Equal(keys, r.frameKeys) && !r.renamed.IsUndefined() {
		r.frameKeys = keys
		r.call(r.renamed, r.val(keys))
	}
	for _, b := range r.blanks {
		if keys := r.frameKeysOf(b.win); !slices.Equal(keys, b.frameKeys) && !b.renamed.IsUndefined() {
			b.frameKeys = keys
			r.call(b.renamed, r.val(keys))
		}
	}
}

// frameKeysOf are the properties window id has for its frames.
func (r *Runtime) frameKeysOf(id int) []string {
	keys := []string{}
	for i, el := range r.framesOf(id) {
		keys = append(keys, strconv.Itoa(i))
		if name, _ := el.Attr("name"); name != "" {
			keys = append(keys, name)
		}
	}
	return keys
}

// A Window is the window an iframe shows its document in: the document,
// the runtime its scripts run in, and its URL. A document loaded from a
// URL has a runtime of its own; an about:blank one has a realm of its
// parent's.
type Window struct {
	Document page.Node
	Runtime  *Runtime
	URL      string
}

// FrameWindow is the window of iframe el of a document r scripts, or of
// the embed of a PDF document, its viewer's, made now, with make, if el
// shows about:blank and no script has reached it yet; false while its
// document is on its way.
func (r *Runtime) FrameWindow(el page.Node, make bool) (Window, bool) {
	if !r.isFrame(el) || !el.IsConnected() {
		return Window{}, false
	}
	if fd := r.frameOf(el); fd != nil {
		if fd.rt == nil {
			return Window{}, false
		}
		return Window{Document: fd.rt.page.Document(), Runtime: fd.rt, URL: fd.rt.docURLOf(fd.rt.win)}, true
	}
	if b := r.blankFor(el, make); b != nil {
		return Window{Document: b.doc, Runtime: r, URL: b.docURL()}, true
	}
	return Window{}, false
}

// probeObjects has the page load what the rendered objects and embeds
// name, to show those that are PDFs live once laid out as frames, at the
// size they are laid out at, as Chrome loads a plugin once its element
// is laid out. It reports whether one waits for the page's first layout
// or a PDF for its frame's, which the load event then waits for, as
// Chrome's waits for an object's.
func (r *Runtime) probeObjects() (waiting bool) {
	objs, _ := r.page.Document().QuerySelectorAll("object, embed")
	for _, n := range objs {
		if r.page.PDFEmbed(n) {
			continue
		}
		if r.page.Stats.Laid == 0 {
			waiting = true
			continue
		}
		// One not rendered loads nothing, as a plugin's element without a
		// layout object loads none in Chrome.
		if len(n.Rects()) == 0 {
			continue
		}
		if r.page.ProbeObject(n) {
			r.framesDue = true
		}
		if _, _, ok := r.page.ObjectPDF(n); ok {
			if _, _, laid := r.page.FrameSize(n); !laid {
				waiting = true
			} else if r.frameOf(n) == nil {
				r.framesDue = true
			}
		}
	}
	return waiting
}

// isFrame reports whether el shows a document in a window of its own: an
// iframe, the embed of a PDF document, or an object or embed showing a
// PDF.
func (r *Runtime) isFrame(el page.Node) bool {
	if el.LocalName() == "iframe" || r.page.PDFEmbed(el) {
		return true
	}
	_, _, ok := r.page.ObjectPDF(el)
	return ok
}

// Scripts is the runtime, r or that of one of its frames at any depth,
// whose page is pg; false for none, as for the page of a frame that has
// gone to another document, whose nodes are not to be touched any more.
func (r *Runtime) Scripts(pg *page.Page) (*Runtime, bool) {
	if r.page == pg {
		return r, true
	}
	for _, fd := range r.frames {
		if fd.rt != nil {
			if rt, ok := fd.rt.Scripts(pg); ok {
				return rt, true
			}
		}
	}
	return nil, false
}

// FrameElement is the iframe whose window's document is doc, and the
// runtime that scripts the document it is in, looked for in r's frames
// and theirs; false for none.
func (r *Runtime) FrameElement(doc page.Node) (page.Node, *Runtime, bool) {
	for _, b := range r.blanks {
		if b.doc == doc {
			return b.el, r, true
		}
	}
	for _, fd := range r.frames {
		if fd.rt == nil {
			continue
		}
		if fd.rt.page.Document() == doc {
			return fd.el, r, true
		}
		if el, rt, ok := fd.rt.FrameElement(doc); ok {
			return el, rt, true
		}
	}
	return page.Node{}, nil, false
}

func (r *Runtime) frameOf(n page.Node) *frameDoc {
	for _, fd := range r.frames {
		if fd.el == n {
			return fd
		}
	}
	return nil
}

func (r *Runtime) frameByWin(win int) *frameDoc {
	for _, fd := range r.frames {
		if fd.win == win {
			return fd
		}
	}
	return nil
}

// loadFrame fetches the document at u, or the response to post there,
// for fd in the background, in place of the one it shows, by referrer
// policy policy.
func (r *Runtime) loadFrame(fd *frameDoc, u string, post *posted, policy string) {
	r.loadFrameFor(fd, u, post, nil, policy)
}

// loadFrameFor is loadFrame for nav, if automation started it, which ends
// any other such navigation still loading.
func (r *Runtime) loadFrameFor(fd *frameDoc, u string, post *posted, nav *FrameNav, policy string) {
	if fd.nav != nil && fd.nav != nav {
		fd.nav.fail(fmt.Errorf("js: the navigation to %s was interrupted by another", u))
	}
	fd.nav = nav
	// A frame's navigation makes a step of the joint session history once
	// the load event has fired at its document; before, and for its first
	// document, which takes the place of its initial about:blank one, it
	// replaces its entry, as in Chrome.
	fd.how = Replace
	if fd.rt != nil && fd.rt.Loaded() {
		fd.how = Push
	}
	travel := fd.travel
	fd.travel = nil
	if travel != nil {
		fd.how = Traverse
	}
	r.page.FrameLoading(fd.el)
	ch := make(chan frameLoad, 1)
	fd.ready, fd.loaded = ch, false
	if u == srcdocURL {
		fd.srcdoc = srcdocOf(fd.el)
		ch <- frameLoad{src: []byte(fd.srcdoc), url: u, srcdoc: true, travel: travel, policy: policy}
		return
	}
	if _, b, ok := r.page.ObjectPDF(fd.el); ok && fd.el.LocalName() != "iframe" {
		// The PDF of an object or embed, which the page loaded as it
		// painted it, in Chrome's document for a plugin's.
		ch <- frameLoad{src: page.PDFDocument(true), url: u, asked: u, at: u, status: 200, policy: policy, pdf: b}
		return
	}
	if u == page.PDFViewerURL {
		save := newBlobURL("chrome-extension://mhjfbmdgcfjbbpaeojofohoefgiehjai")
		ch <- frameLoad{src: page.PDFViewer(r.page.URL(), save), url: u, asked: u, at: u, status: 200, policy: policy, pdf: r.page.PDF(), save: save}
		return
	}
	fetch := r.opt.Fetch
	data := len(u) >= 5 && strings.EqualFold(u[:5], "data:")
	if data {
		// A data: URL's document is decoded, as Chrome's DataURLLoader
		// does, with no request.
		fetch = func(req *Request) (*Response, error) {
			b, err := page.DataURL(req.URL)
			if err != nil {
				return nil, err
			}
			return &Response{Header: http.Header{"Content-Type": {dataMIME(req.URL)}}, Body: b}, nil
		}
	}
	iso := r.isolation()
	opaque := data || sandboxedFrame(fd.el, "allow-same-origin")
	req := &Request{Method: http.MethodGet, URL: u, Document: true, Referrer: r.page.URL(), ReferrerPolicy: policy, Dest: "iframe", Mode: "navigate",
		Credentials: "include", Isolation: iso, NoDownload: sandboxedFrame(fd.el, "allow-downloads")}
	if nav != nil {
		req.Referrer, req.User = "", true
	}
	if travel != nil {
		req.Cache = "force-cache"
	}
	var upload uint64
	if post != nil {
		req.Method, req.Body, req.Header = http.MethodPost, post.body, http.Header{"Content-Type": {post.typ}}
		// What it posts is kept for its entry, which going back to loads
		// from the cache alone; a post asks the server again.
		if upload = post.id; upload == 0 && r.opt.Tab != nil {
			upload = r.opt.Tab.Post(post.typ, post.body)
		}
		req.Upload = upload
		if travel == nil {
			req.Cache = "no-cache"
		}
	}
	// The page's goroutine is woken as the document arrives.
	wake := r.opt.Wake
	send := func(l frameLoad) {
		ch <- l
		if wake != nil {
			wake()
		}
	}
	panics.Go(func() {
		resp, err := r.try(fetch, req)
		if err != nil {
			send(frameLoad{err: err, src: ErrorPage(u, err), url: u, asked: u, user: nav != nil, travel: travel, policy: policy})
			return
		}
		at := u
		if resp.URL != "" && resp.URL != u {
			// A redirected document keeps the fragment asked for if it has
			// none of its own, as in Chrome.
			at = resp.URL
			if i := strings.IndexByte(u, '#'); i >= 0 && !strings.Contains(at, "#") {
				at += u[i:]
			}
		}
		respURL := resp.URL
		if respURL == "" {
			respURL = u
		}
		docPolicy := page.HeaderReferrerPolicy(resp.Header.Values("Referrer-Policy"))
		src, pdf := resp.Body, []byte(nil)
		var pre map[string]prefetched
		if page.IsPDF(resp.Header.Get("Content-Type"), resp.Body) {
			src, pdf = page.PDFDocument(false), resp.Body
		} else {
			pre = prefetch(resp.Body, at, docPolicy, iso.frame(at, opaque), fetch)
		}
		send(frameLoad{src: src, url: at, pre: pre, asked: u, timing: resp.Timing, refresh: resp.Header.Get("Refresh"),
			at: respURL, status: cmp.Or(resp.Status, 200), statusText: resp.StatusText, header: resp.Header, user: nav != nil, travel: travel, policy: policy, hop: resp.Referrer, docPolicy: docPolicy,
			upload: upload, pdf: pdf})
	}, func(err error) { send(frameLoad{err: err}) })
}

// prefetch fetches the scripts and style sheets document src, at u, in
// iso, names in its tags, all at once, by their referrer policies or the
// document's, policy until a <meta name=referrer> sets another.
func prefetch(src []byte, u, policy string, iso Isolation, fetch func(*Request) (*Response, error)) map[string]prefetched {
	base, err := url.Parse(u)
	if err != nil {
		return nil
	}
	m, err := pagemem.New(64 << 20)
	if err != nil {
		return nil
	}
	defer m.Close()
	// reqs are the requests for the scripts and style sheets, which fetch
	// with CORS only a module script; those whose crossorigin attribute
	// asks for CORS of another kind the document fetches itself.
	var reqs []Request
	html.Scan(src, pagemem.NewArena(m), func(s string, kind html.Preload, pol string) {
		if kind == html.PreloadReferrer {
			if p, ok := page.MetaReferrerPolicy(s); ok {
				policy = p
			}
			return
		}
		v, err := base.Parse(s)
		if err != nil {
			return
		}
		pol = cmp.Or(page.ReferrerPolicy(pol).Policy(), policy)
		switch {
		case kind == html.PreloadBase:
			base = v
		case v.Scheme != "http" && v.Scheme != "https":
		case kind == html.PreloadScript:
			reqs = append(reqs, Request{URL: v.String(), Dest: "script", Mode: "no-cors", ReferrerPolicy: pol})
		case kind == html.PreloadModule, kind == html.PreloadModule|html.PreloadCORS:
			reqs = append(reqs, Request{URL: v.String(), Dest: "script", Mode: "cors", ReferrerPolicy: pol})
		case kind == html.PreloadStyle:
			reqs = append(reqs, Request{URL: v.String(), Dest: "style", Mode: "no-cors", ReferrerPolicy: pol})
		}
	})
	out := make(map[string]prefetched, len(reqs))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, req := range reqs {
		wg.Go(func() {
			req.Method, req.Referrer, req.Isolation = http.MethodGet, u, iso
			resp, err := fetch(&req)
			if err != nil || resp.Status != 0 && resp.Status/100 != 2 {
				return
			}
			mu.Lock()
			out[req.URL] = prefetched{resp.Body, resp.Timing}
			mu.Unlock()
		})
	}
	wg.Wait()
	return out
}

// stop closes the document fd shows, its element going back to the one
// its attributes name.
func (fd *frameDoc) stop(r *Runtime) {
	fd.ready = nil
	if fd.rt != nil {
		r.frameFullscreenGone(fd)
		r.page.SetFrame(fd.el, nil)
		r.grp.gone(fd.win)
		fd.rt.Close()
		fd.rt = nil
	}
}

func (fd *frameDoc) close(r *Runtime) {
	if fd.nav != nil {
		fd.nav.fail(ErrFrameDetached)
		fd.nav = nil
	}
	fd.stop(r)
	delete(r.grp.parents, fd.win)
}

// arrivedFrames opens the frame documents that arrived, each a live page
// in its frame with its scripts run and its load events fired, then the
// frame element's load event.
func (r *Runtime) arrivedFrames() {
	for _, fd := range r.frames {
		if fd.ready == nil {
			continue
		}
		var l frameLoad
		select {
		case l = <-fd.ready:
		default:
			continue
		}
		nav := fd.nav
		fd.nav = nil
		if errors.Is(l.err, ErrDownloaded) || errors.Is(l.err, ErrDownloadBlocked) {
			fd.ready = nil
			if errors.Is(l.err, ErrDownloadBlocked) && r.opt.Console != nil {
				r.opt.Console("warn", "Download is disallowed. The frame initiating or instantiating the download is sandboxed, but the flag ‘allow-downloads’ is not set. See https://www.chromestatus.com/feature/5706745674465280 for more details.")
			}
			if nav != nil {
				nav.fail(l.err)
			}
			continue
		}
		r.leftFrame(fd)
		if fd.rt != nil {
			fd.rt.Unload()
		}
		fd.stop(r)
		// A document that could not be fetched leaves the frame showing
		// the page that says so, as in Chrome.
		if l.err != nil {
			r.report(l.err)
			if nav != nil {
				nav.fail(l.err)
				nav = nil
			}
			if l.src == nil {
				continue
			}
		}
		if !fd.el.IsConnected() {
			if nav != nil {
				nav.fail(ErrFrameDetached)
			}
			continue
		}
		if l.url != "" {
			fd.url = l.url
		}
		// A srcdoc document has its parent's base URL and origin; the
		// page saying why one failed to load is at Chrome's error page.
		at := fd.url
		switch {
		case l.srcdoc:
			at = r.page.BaseURL()
		case l.err != nil:
			at = ErrorPageURL
		}
		popt := r.page.FrameOptions(fd.el, at)
		// A document has the referrer policy its Referrer-Policy header
		// gives it, a srcdoc one its parent's, whose policy container it
		// has.
		popt.ReferrerPolicy, popt.ReferrerPolicyError = l.docPolicy, page.HeaderReferrerPolicyError(l.header.Values("Referrer-Policy"))
		if l.srcdoc {
			popt.DocumentURL, popt.ReferrerPolicy = srcdocURL, r.page.ReferrerPolicy()
		}
		if l.save == "" {
			popt.PDFFile = l.pdf
		} else {
			popt.PDFView = l.pdf
		}
		if r.opt.FrameResources != nil {
			popt.Resources = r.opt.FrameResources(at, r.isolation().frame(at, sandboxedFrame(fd.el, "allow-same-origin")))
		}
		popt.Referred = nil
		if r.opt.FrameReferred != nil {
			popt.Referred = r.opt.FrameReferred(at, r.isolation().frame(at, sandboxedFrame(fd.el, "allow-same-origin")))
		}
		if r.opt.FrameTiming != nil {
			popt.Timing = r.opt.FrameTiming(at, r.isolation().frame(at, sandboxedFrame(fd.el, "allow-same-origin")))
		}
		if res := popt.Resources; res != nil {
			pre := l.pre
			popt.Resources = func(u string, kind page.Kind) ([]byte, error) {
				if p, ok := pre[u]; ok {
					return p.b, nil
				}
				return res(u, kind)
			}
			timing, told := popt.Timing, map[string]bool{}
			popt.Timing = func(u string, kind page.Kind) (page.Timing, bool) {
				if p, ok := pre[u]; ok {
					if told[u] {
						return page.Timing{}, false
					}
					told[u] = true
					return p.t, !p.t.Start.IsZero()
				}
				if timing == nil {
					return page.Timing{}, false
				}
				return timing(u, kind)
			}
		}
		opt := r.opt
		opt.Preloaded = nil
		if r.opt.FramePreloaded != nil {
			opt.Preloaded = r.opt.FramePreloaded(at, r.isolation().frame(at, sandboxedFrame(fd.el, "allow-same-origin")))
		}
		opt.Referrer = frameReferrer(r.page.URL(), l)
		if !l.srcdoc && l.err == nil && l.save == "" {
			r.timed(page.Timed{URL: l.asked, Initiator: page.Initiator{Type: frameInitiator(fd.el)}, Timing: l.timing})
		}
		opt.Navigation, opt.Refresh = &l.timing, l.refresh
		// The document navigates its frame while the frame shows it, from
		// its parsing on, once beforeunload, which Chrome fires at it as
		// it starts the navigation, lets it; while it is parsed, before
		// its runtime is, it goes at once.
		var child *Runtime
		opt.Navigate = func(to string, how Handling, policy string) {
			if fd.rt == child && (child == nil || child.BeforeUnload()) {
				// A reload of a document a form posted posts it again.
				var post *posted
				if t := r.opt.Tab; how == Reload && child != nil && t != nil {
					if at, own := child.ownHistory(); at < len(own) && own[at].Post != 0 {
						if typ, body, ok := t.Posted(own[at].Post); ok {
							post = &posted{typ: typ, body: body, id: own[at].Post}
						}
					}
				}
				r.loadFrame(fd, to, post, policy)
				if how != Push {
					fd.how = Replace
				}
			}
		}
		opt.Post = func(to, typ string, body []byte) {
			if fd.rt == child && (child == nil || child.BeforeUnload()) {
				r.loadFrame(fd, to, &posted{typ: typ, body: body}, fd.rt.page.ReferrerPolicy())
			}
		}
		opt.URLChanged, opt.Traverse, opt.History, opt.Loaded, opt.parent = nil, nil, History{}, nil, r
		how := fd.how
		if l.travel != nil {
			opt.History, _ = r.leftAs(*l.travel)
			how = Traverse
		} else {
			opt.History.Entry.Post = l.upload
		}
		// The document takes its place in the session history before its
		// scripts run.
		opt.frame, opt.frameDoc = fd.path, r.frameArrived(fd, how, l.travel)
		opt.History.Before, opt.History.After = r.frameSession(fd.path, opt.frameDoc, urlOrigin(l.at))
		opt.Traverse = func(delta int) { child.traverseFrame(delta) }
		var err error
		open := func() error {
			child, err = parse(l.src, popt, opt, r.grp, fd.win)
			return err
		}
		// The initial about:blank window the frame showed while the
		// document was on its way goes; one of its origin takes it over,
		// as the HTML Standard's navigation keeps the Window of a
		// document that is the initial about:blank one.
		opt.adopt, opt.adoptTables = wjs.Value{}, wjs.Value{}
		if b := r.initialOf(fd); b != nil {
			if b.url == "" && b.stream == nil && r.sharesVM(fd, l) {
				opt.adopt, opt.adoptTables = b.g, r.shared
			}
			r.closeBlank(b)
		}
		if r.sharesVM(fd, l) {
			if opt.realm, err = r.guestContext(); err == nil {
				opt.guestOf = r.vmRuntime()
				err = r.vm.InContext(opt.realm, open)
			}
		} else {
			err = open()
		}
		if err != nil {
			r.report(err)
			if nav != nil {
				nav.fail(err)
			}
			continue
		}
		fd.rt = child
		if l.save != "" {
			child.blobs = map[string]blobURL{l.save: {l.pdf, "application/pdf"}}
		}
		if nav != nil {
			nav.Done, nav.Runtime, nav.URL, nav.Status, nav.StatusText, nav.Header = true, child, l.at, l.status, l.statusText, l.header
		}
		r.page.SetFrame(fd.el, child.page)
		// A tab's PDF viewer has the keys, as Chrome gives its plugin
		// focus.
		if l.save != "" && r.parent == nil {
			r.page.FocusFrame(fd.el)
		}
		// The element's load event follows its document's, before the
		// page's next task, as in Chrome.
		// What the document posted before the task its load event fires in
		// comes before the element's load event.
		child.onLoad = func() {
			if fd.rt == child {
				r.receive()
			}
		}
		// A document whose frame navigates before it has loaded gives its
		// element no load event, as in Chrome.
		child.onLoaded = func() {
			if fd.rt == child && fd.ready == nil {
				fd.loaded = true
				fd.el.Dispatch(&page.Event{Type: "load", Trusted: true})
				if r.loaded {
					r.loadWhenReady(true)
				}
			}
		}
		if err := child.Load(); err != nil {
			r.report(err)
		}
	}
}

// sharesVM reports whether the document l that arrived for frame fd runs
// in r's VM, as Chrome runs a frame's document in its parent's process and
// lets each script the other's objects when the two are of one origin.
func (r *Runtime) sharesVM(fd *frameDoc, l frameLoad) bool {
	if l.err != nil || r.isWorker || sandboxedFrame(fd.el, "allow-same-origin") {
		return false
	}
	o := r.origin()
	return o != "null" && (l.srcdoc || urlOrigin(l.at) == o)
}

// loadingFrames reports whether a frame's document is on its way.
func (r *Runtime) loadingFrames() bool {
	for _, fd := range r.frames {
		if fd.ready != nil {
			return true
		}
	}
	return false
}

// ResourcesArrived has the scripts of the page and its frames that wait
// for a resource on its way look again in a task, as the browser has one
// it was fetching for them, rather than at their next poll.
func (r *Runtime) ResourcesArrived() {
	if !r.booted() {
		return
	}
	defer r.guard()
	r.call(r.resourcesArrived)
	for _, fd := range r.frames {
		if fd.rt != nil {
			fd.rt.ResourcesArrived()
		}
	}
}

// runFrames runs the tasks of the frames' documents, by d.
func (r *Runtime) runFrames(d time.Duration) {
	r.arrivedFrames()
	for _, fd := range r.frames {
		if fd.rt != nil {
			fd.rt.Advance(fd.rt.stepOf(d))
		}
	}
}

// renderFrames renders the frames' documents that changed, marking the
// page to paint them again.
func (r *Runtime) renderFrames() error {
	for _, fd := range r.frames {
		if c := fd.rt; c != nil && c.WantsFrame() {
			if err := c.Frame(); err != nil {
				return err
			}
			r.page.FramesChanged()
		}
	}
	return nil
}

// topWin is the id of the window of the page window win is in.
func (g *group) topWin(win int) int {
	for g.parents[win] != 0 {
		win = g.parents[win]
	}
	return win
}

// frameHost adds to web.js's host what windows call of each other.
func (r *Runtime) frameHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	num := func(c wjs.FunctionCall, i int) int {
		f, err := c.Argument(i).ToNumber()
		if err != nil {
			panic(err)
		}
		return int(f)
	}
	set("window", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(r.win), nil })
	// adopting is, once, the initial about:blank window the window's
	// document takes over and the tables of the window it was one of, or
	// undefined.
	set("adopting", func(wjs.FunctionCall) (wjs.Value, error) {
		g, t := r.opt.adopt, r.opt.adoptTables
		r.opt.adopt, r.opt.adoptTables = wjs.Value{}, wjs.Value{}
		if g.IsUndefined() {
			return wjs.Value{}, nil
		}
		return r.vm.NewArray(g, t)
	})
	set("initialWindow", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(false), nil })
	set("frameName", func(wjs.FunctionCall) (wjs.Value, error) {
		if p := r.grp.wins[r.grp.parents[r.win]]; p != nil {
			if fd := p.frameByWin(r.win); fd != nil {
				name, _ := fd.el.Attr("name")
				return r.val(name), nil
			}
		}
		return r.val(""), nil
	})
	set("frameWindow", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(r.frameWindowOf(r.receiver(uint32(num(c, 0)), true))), nil
	})
	// frameDocument is the document of iframe 0's window, if it is of the
	// page's origin: its handle in this page, or the document object of a
	// window that runs in this VM; else 0.
	set("frameDocument", func(c wjs.FunctionCall) (wjs.Value, error) {
		el := r.receiver(uint32(num(c, 0)), true)
		r.frameWindowOf(el)
		if b := r.blankFor(el, false); b != nil && sameOrigin(el) {
			return r.handleOf(b.doc), nil
		}
		if fd := r.frameOf(el); fd != nil && fd.rt != nil && fd.rt.vmRuntime() == r.vmRuntime() {
			return fd.rt.Value(fd.rt.page.Document())
		}
		return r.val(0), nil
	})
	// related is, of window id, its parent's id (0), its top's (1),
	// whether it is open (2), how many frames it has (3), its opener's id
	// (4), or its origin (5), "" if it has no document of its own.
	set("related", func(c wjs.FunctionCall) (wjs.Value, error) {
		id := num(c, 0)
		if w, ok := r.grp.remotes[id]; ok {
			switch num(c, 1) {
			case 5:
				if w.grp != nil {
					return r.val(w.grp.originOf(w.win)), nil
				}
				if shown, _, _ := w.tab.state(); shown != nil {
					return r.val(shown.grp.originOf(shown.win)), nil
				}
				return r.val(""), nil
			case 1:
				return r.val(r.remoteID(winRef{tab: w.tab})), nil
			case 2:
				return r.val(remoteOpen(w)), nil
			case 4:
				if w.grp != nil {
					return r.val(0), nil
				}
				return r.val(r.openerID(w.tab)), nil
			}
			return r.val(0), nil
		}
		b := r.grp.blanks[id]
		if b != nil && !b.el.IsConnected() {
			r.closeBlank(b)
			b = nil
		}
		_, open := r.grp.wins[id]
		switch num(c, 1) {
		case 0:
			return r.val(r.grp.parents[id]), nil
		case 1:
			return r.val(r.grp.topWin(id)), nil
		case 2:
			if open && r.grp.parents[id] == 0 {
				_, closed, _ := r.opt.Tab.state()
				return r.val(!closed), nil
			}
			return r.val(open || b != nil), nil
		case 4:
			if !open || r.grp.parents[id] != 0 {
				return r.val(0), nil
			}
			return r.val(r.openerID(r.opt.Tab)), nil
		case 5:
			return r.val(r.grp.originOf(id)), nil
		}
		return r.val(len(r.framesOf(id))), nil
	})
	// childWindow is the id of the window of window id's frame named key,
	// or numbered key, or 0.
	set("childWindow", func(c wjs.FunctionCall) (wjs.Value, error) {
		id := num(c, 0)
		key := c.Argument(1).String()
		// Any window of the group finds its frames as the window does.
		w := r
		if b := r.grp.blanks[id]; b == nil {
			if w = r.grp.wins[id]; w == nil {
				return r.val(0), nil
			}
		}
		els := w.framesOf(id)
		if i, err := strconv.Atoi(key); err == nil && strconv.Itoa(i) == key {
			if i >= 0 && i < len(els) {
				return r.val(w.frameWindowOf(els[i])), nil
			}
			return r.val(0), nil
		}
		for _, el := range els {
			if name, _ := el.Attr("name"); name == key {
				return r.val(w.frameWindowOf(el)), nil
			}
		}
		return r.val(0), nil
	})
	set("postWindow", func(c wjs.FunctionCall) (wjs.Value, error) {
		if w, ok := r.grp.remotes[num(c, 0)]; ok {
			return undef, r.postRemote(w, c.Argument(1), c.Argument(2).String(), c.Argument(3), c.Argument(4))
		}
		return undef, r.post(r.grp.wins[num(c, 0)], toGlobal, r.win, c.Argument(1), c.Argument(2).String(), c.Argument(3), c.Argument(4))
	})
}

// frameReferrer is the referrer of the document a frame shows from load
// l, as the page at from fetched it by the load's referrer policy, with
// DocumentReferrer.
func frameReferrer(from string, l frameLoad) string {
	if l.user {
		return ""
	}
	asked := l.asked
	if l.srcdoc {
		asked = l.url
	}
	to, err := url.Parse(asked)
	if err != nil {
		return ""
	}
	at, err := url.Parse(l.url)
	if err != nil {
		at = to
	}
	return DocumentReferrer(from, to, at, l.policy, l.hop)
}

// srcdocOf is iframe el's srcdoc.
func srcdocOf(el page.Node) string {
	s, _ := el.Attr("srcdoc")
	return s
}

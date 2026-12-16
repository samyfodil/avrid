package js

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"slices"
	"strconv"
	"strings"

	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/page"
)

// A link the user follows, or a form submitted, navigates the navigable
// its target chooses, as HTML's "rules for choosing a navigable" do: the
// window it is in for no target or _self, that window's parent for
// _parent, the top-level window for _top, and the frame of the page, or
// the top-level window of a tab of its group, that has the name for any
// other. _blank, or a name none has, opens a new top-level window, a
// popup, where the host has tabs to open, and else has the top-level
// window be it; a sandboxed frame may not reach it without allow-popups,
// nor the top-level window without allow-top-navigation.

// navigable is a window to navigate: one with a runtime, rt, or iframe el
// of runtime parent's document, which shows about:blank or has not
// loaded yet; the top-level window of tab, another one; or, for popup, a
// new one.
type navigable struct {
	rt     *Runtime
	parent *Runtime
	el     page.Node
	tab    *Tab
	popup  bool
}

// posted is the body a form posts, of content type typ.
type posted struct {
	typ  string
	body []byte
	// id identifies it in the tab, 0 until it is kept there (Tab.Post).
	id uint64
}

// followFrom navigates the navigable target chooses from element from to
// u, as a link the user follows or a form that gets does, by the link's
// referrer policy or the document's.
func (r *Runtime) followFrom(from page.Node, u, target string) {
	if r.download(from, u) {
		return
	}
	n, ok := r.choose(from, target)
	pol := cmp.Or(linkPolicy(from), r.page.ReferrerPolicy())
	switch {
	case !ok:
	case n.tab != nil:
		r.loadTab(n.tab, TabLoad{URL: u, Policy: pol})
	case n.popup:
		if !strings.HasPrefix(strings.ToLower(u), "javascript:") {
			r.openTab(target, TabLoad{URL: u, Policy: pol}, noOpener(from, target))
		}
	case n.rt != nil:
		// A javascript: URL runs in its target's window only if that is
		// of the origin of the window it is followed from.
		if o := origin(n.rt.page.URL()); strings.HasPrefix(strings.ToLower(u), "javascript:") && n.rt != r && (o == "null" || o != origin(r.page.URL())) {
			return
		}
		was := n.rt.navPolicy
		n.rt.navPolicy = pol
		n.rt.call(n.rt.goTo, n.rt.val(u), n.rt.source(r, from))
		n.rt.navPolicy = was
	default:
		n.parent.navigateFrame(n.el, u, nil, pol)
	}
}

// noOpener reports whether the popup a link or form from opens for
// target has no opener: for a link whose rel has noopener or noreferrer,
// and for _blank, unless a link's rel has opener, as Chrome has them.
func noOpener(from page.Node, target string) bool {
	var rel []string
	if !from.IsZero() && (from.LocalName() == "a" || from.LocalName() == "area") {
		v, _ := from.Attr("rel")
		rel = strings.Fields(strings.ToLower(v))
	}
	if slices.Contains(rel, "noopener") || slices.Contains(rel, "noreferrer") {
		return true
	}
	return strings.EqualFold(target, "_blank") && !slices.Contains(rel, "opener")
}

// A Download is what a link with a download attribute downloads: the
// file at URL, which the attribute names Name, fetched with referrer
// policy Policy; or for a blob: or data: URL, which needs no fetch, Body,
// of MIME type Type, with Local set.
type Download struct {
	URL, Name, Policy string
	Local             bool
	Body              []byte
	Type              string
}

// download downloads u, which link from leads to, if it has a download
// attribute, as HTML's "download the hyperlink" does, reporting whether
// it does. Chrome follows a link with one to another origin as one
// without it, but for a blob: or data: URL (HTMLAnchorElementBase::
// HandleClick).
func (r *Runtime) download(from page.Node, u string) bool {
	if r.opt.Download == nil || from.IsZero() {
		return false
	}
	switch from.LocalName() {
	case "a", "area":
	default:
		return false
	}
	name, ok := from.Attr("download")
	if !ok {
		return false
	}
	if r.sandboxed("allow-downloads") {
		return true
	}
	d := Download{URL: u, Name: name, Policy: cmp.Or(linkPolicy(from), r.page.ReferrerPolicy())}
	switch {
	case isBlobURL(u):
		b, ok := r.blob(u)
		if !ok {
			return true
		}
		d.Local, d.Body, d.Type = true, b.body, b.typ
	case strings.HasPrefix(strings.ToLower(u), "data:"):
		b, err := r.page.Fetch(u, page.KindOther, page.Initiator{})
		if err != nil {
			return true
		}
		d.Local, d.Body, d.Type = true, b, dataMIME(u)
	case origin(u) == "null" || origin(u) != origin(r.page.URL()):
		return false
	}
	r.opt.Download(d)
	return true
}

// linkPolicy is the referrer policy of a navigation link from starts, ""
// for none: no-referrer for a link whose rel has noreferrer, else that
// of its referrerpolicy attribute, as HTML's "follow the hyperlink" has
// them. A form's rel, which HTML's "submit" reads too, Chrome leaves
// alone.
func linkPolicy(from page.Node) string {
	if from.IsZero() {
		return ""
	}
	switch from.LocalName() {
	case "a", "area":
	default:
		return ""
	}
	if rel, _ := from.Attr("rel"); slices.Contains(strings.Fields(strings.ToLower(rel)), "noreferrer") {
		return "no-referrer"
	}
	v, _ := from.Attr("referrerpolicy")
	return page.ReferrerPolicy(v).Policy()
}

// postFrom navigates the navigable target chooses from submitter from to
// the response to a POST of body, of content type typ, to u.
func (r *Runtime) postFrom(from page.Node, u, target, typ string, body []byte) {
	n, ok := r.choose(from, target)
	switch {
	case !ok:
	case n.tab != nil:
		r.loadTab(n.tab, TabLoad{URL: u, Policy: r.page.ReferrerPolicy(), Type: typ, Body: body})
	case n.popup:
		r.openTab(target, TabLoad{URL: u, Policy: r.page.ReferrerPolicy(), Type: typ, Body: body}, noOpener(from, target))
	case n.rt != nil:
		if n.rt.posts == nil {
			n.rt.posts = map[int]posted{}
		}
		n.rt.postID++
		n.rt.posts[n.rt.postID] = posted{typ: typ, body: body}
		n.rt.call(n.rt.goPost, n.rt.val(u), n.rt.val(n.rt.postID), n.rt.val(formEntries(typ, body)), n.rt.source(r, from))
	default:
		n.parent.navigateFrame(n.el, u, &posted{typ: typ, body: body}, r.page.ReferrerPolicy())
	}
}

// source is the handle of element from of window r's document, which
// navigates this window, if that is the same, else null: the navigation
// API's sourceElement.
func (r *Runtime) source(from *Runtime, el page.Node) wjs.Value {
	if from != r {
		return r.val(nil)
	}
	return r.val(r.give(el))
}

// sendPost sends the POST to u of the body of form submission id, unless
// u is empty, which drops it.
func (r *Runtime) sendPost(id int, u string) {
	p, ok := r.posts[id]
	if !ok {
		return
	}
	delete(r.posts, id)
	if u != "" && r.opt.Post != nil {
		r.opt.Post(u, p.typ, p.body)
	}
}

// formEntries is the entry list of a form submission of body, of content
// type typ, as JSON: name and value, and for a file its name and type.
func formEntries(typ string, body []byte) string {
	var es [][]string
	mt, params, _ := mime.ParseMediaType(typ)
	switch mt {
	case "application/x-www-form-urlencoded":
		for _, kv := range strings.Split(string(body), "&") {
			if kv == "" {
				continue
			}
			k, v, _ := strings.Cut(kv, "=")
			k, _ = url.QueryUnescape(k)
			v, _ = url.QueryUnescape(v)
			es = append(es, []string{k, v})
		}
	case "multipart/form-data":
		mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		for {
			part, err := mr.NextPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(part)
			if name := part.FileName(); name != "" {
				es = append(es, []string{part.FormName(), string(b), name, part.Header.Get("Content-Type")})
			} else {
				es = append(es, []string{part.FormName(), string(b)})
			}
		}
	case "text/plain":
		for _, line := range strings.Split(string(body), "\r\n") {
			if k, v, ok := strings.Cut(line, "="); ok {
				es = append(es, []string{k, v})
			}
		}
	}
	b, _ := json.Marshal(es)
	return string(b)
}

// choose is the navigable target names, from element from of the page,
// and whether this window may navigate it.
func (r *Runtime) choose(from page.Node, target string) (navigable, bool) {
	self := navigable{rt: r}
	if b := r.blankIn(from); b != nil {
		self = navigable{parent: r, el: b.el}
	}
	top := navigable{rt: r.top()}
	switch strings.ToLower(target) {
	case "", "_self":
		return self, true
	case "_parent":
		if self.rt == nil || r.parent == nil {
			return navigable{rt: r}, true
		}
		return navigable{rt: r.parent}, true
	case "_top":
		return top, top.rt == r || !r.sandboxed("allow-top-navigation", "allow-top-navigation-by-user-activation")
	case "_blank":
		if r.canOpen() {
			return navigable{popup: true}, !r.sandboxed("allow-popups")
		}
		return top, !r.sandboxed("allow-popups")
	}
	if n, ok := r.top().frameNamed(target); ok {
		return n, true
	}
	if t := r.namedTab(target); t != nil {
		return navigable{tab: t}, true
	}
	if r.canOpen() {
		return navigable{popup: true}, !r.sandboxed("allow-popups")
	}
	return top, !r.sandboxed("allow-popups")
}

// top is the runtime of the top-level window this one is in.
func (r *Runtime) top() *Runtime {
	for r.parent != nil {
		r = r.parent
	}
	return r
}

// sandboxed reports whether this window's frame element is sandboxed
// without any of the keywords allow.
func (r *Runtime) sandboxed(allow ...string) bool {
	if r.parent == nil {
		return false
	}
	for _, fd := range r.parent.frames {
		if fd.win == r.win {
			return sandboxedFrame(fd.el, allow...)
		}
	}
	return false
}

// opaque is why the document is of an opaque origin: "sandbox" for one
// sandboxed without allow-same-origin, "data" for one at a data: URL,
// "denied" for Chrome's error page; "" for one of an origin.
func (r *Runtime) opaque() string {
	switch u := r.page.URL(); {
	case r.sandboxed("allow-same-origin"):
		return "sandbox"
	case len(u) >= 5 && strings.EqualFold(u[:5], "data:"):
		return "data"
	case u == ErrorPageURL:
		return "denied"
	}
	return ""
}

// sandboxedFrame reports whether the frame element el is sandboxed
// without any of the keywords allow.
func sandboxedFrame(el page.Node, allow ...string) bool {
	s, ok := el.Attr("sandbox")
	if !ok {
		return false
	}
	for _, t := range strings.Fields(strings.ToLower(s)) {
		for _, a := range allow {
			if t == a {
				return false
			}
		}
	}
	return true
}

// frameNamed is the navigable of the iframe of the page in this window's
// document or its frames' named name, in tree order.
func (r *Runtime) frameNamed(name string) (navigable, bool) {
	els, _ := r.page.Document().QuerySelectorAll("iframe")
	for _, el := range els {
		if v, ok := el.Attr("name"); ok && v == name {
			if fd := r.frameOf(el); fd != nil && fd.rt != nil {
				return navigable{rt: fd.rt}, true
			}
			return navigable{parent: r, el: el}, true
		}
	}
	for _, fd := range r.frames {
		if fd.rt != nil {
			if n, ok := fd.rt.frameNamed(name); ok {
				return n, true
			}
		}
	}
	return navigable{}, false
}

// navigateFrame loads in iframe el of this window's document the document
// at u, or the response to post there, its src attribute as it was, by
// referrer policy policy.
func (r *Runtime) navigateFrame(el page.Node, u string, post *posted, policy string) {
	if !el.IsConnected() || r.opt.Fetch == nil || !strings.HasPrefix(u, "http:") && !strings.HasPrefix(u, "https:") {
		return
	}
	if b := r.blankFor(el, false); b != nil {
		r.closeBlank(b)
	}
	fd := r.frameOf(el)
	if fd == nil {
		fd = &frameDoc{el: el, win: r.grp.id(), src: r.frameURL(el), path: r.framePath(el)}
		r.grp.parents[fd.win] = r.win
		r.frames = append(r.frames, fd)
	}
	fd.navigated = true
	r.loadFrame(fd, u, post, policy)
}

// GotoFrame navigates iframe el of this window's document to u, as Goto
// navigates a page: as the user's navigation, not the page's, with no
// referrer. One to a URL that differs from the frame's document's only
// in a fragment it has stays in that document.
func (r *Runtime) GotoFrame(el page.Node, u string) *FrameNav {
	defer r.guard()
	fd := r.frameOf(el)
	if fd != nil && fd.rt != nil && fd.ready == nil && sameDocument(fd.rt.page.URL(), u) {
		fd.rt.Navigate(u)
		return &FrameNav{Done: true, fd: fd}
	}
	nav := &FrameNav{}
	if !el.IsConnected() {
		nav.fail(ErrFrameDetached)
		return nav
	}
	if !strings.HasPrefix(u, "http:") && !strings.HasPrefix(u, "https:") || r.opt.Fetch == nil {
		nav.fail(fmt.Errorf("js: a frame goes only to http and https URLs, not %s", u))
		return nav
	}
	if b := r.blankFor(el, false); b != nil {
		r.closeBlank(b)
	}
	if fd = r.frameOf(el); fd == nil {
		fd = &frameDoc{el: el, win: r.grp.id(), src: r.frameURL(el), path: r.framePath(el)}
		r.grp.parents[fd.win] = r.win
		r.frames = append(r.frames, fd)
	}
	nav.fd = fd
	fd.navigated = true
	r.loadFrameFor(fd, u, nil, nav, "")
	return nav
}

// sameDocument reports whether to differs from from only in a fragment
// it has, which a navigation to it scrolls to in the same document.
func sameDocument(from, to string) bool {
	i := strings.IndexByte(to, '#')
	if i < 0 {
		return false
	}
	if j := strings.IndexByte(from, '#'); j >= 0 {
		from = from[:j]
	}
	return from == to[:i]
}

// Navigate navigates the window to u as a link the user follows there
// does: within its document to the fragment if only that differs, as an
// entry of its own session history.
func (r *Runtime) Navigate(u string) {
	if r.outside() {
		r.in(func() error {
			r.Navigate(u)
			return nil
		})
		return
	}
	defer r.guard()
	r.call(r.goTo, r.val(u), r.val(nil))
}

// History is the session history of the window's document, and which
// entry is current: its own entries, those of the history API and of
// navigations to fragments, and for a top-level window's, one for each
// step its frames' navigations made, as the entry of its own it is at.
func (r *Runtime) History() (at int, entries []Entry) {
	defer r.guard()
	at, entries = r.ownHistory()
	if r.parent != nil {
		return at, entries
	}
	return r.history(at, entries)
}

// ownHistory is the window's document's own entries of the session
// history, and which is current.
func (r *Runtime) ownHistory() (at int, entries []Entry) {
	var h struct {
		At      int     `json:"at"`
		Entries []Entry `json:"entries"`
	}
	v := r.call(r.historyAt)
	j, err := v.Get("0")
	if err != nil || json.Unmarshal([]byte(j.String()), &h) != nil {
		return 0, nil
	}
	states, err := v.Get("1")
	if err != nil {
		return h.At, h.Entries
	}
	for i := range h.Entries {
		s, err := states.Get(strconv.Itoa(i))
		if err != nil {
			continue
		}
		h.Entries[i].State, h.Entries[i].NavState = r.serialized(s, "0"), r.serialized(s, "1")
	}
	return h.At, h.Entries
}

// serialized is property k of v serialized, nil if it is undefined or
// null, which a state that is none is.
func (r *Runtime) serialized(v wjs.Value, k string) []byte {
	s, err := v.Get(k)
	if err != nil || s.IsUndefined() || s.IsNull() {
		return nil
	}
	b, _, err := r.serialize(s, wjs.Value{})
	if err != nil {
		return nil
	}
	return b
}

// historyState is web.js's host function that gives the classic state of
// the entry the document loads as, or of its own entry argument 1 of
// those it had, for argument 0 of 0, or its navigation API state, for 1:
// those it kept, for a document a traversal of the session history or a
// reload loads, else undefined.
func (r *Runtime) historyState(c wjs.FunctionCall) (wjs.Value, error) {
	h := r.opt.History
	e := h.Entry
	if k, _ := c.Argument(1).ToNumber(); !c.Argument(1).IsUndefined() && k >= 0 && int(k) < len(h.Own) {
		e = h.Own[int(k)]
	}
	s := e.State
	if n, _ := c.Argument(0).ToNumber(); n == 1 {
		s = e.NavState
	}
	if len(s) == 0 || h.How != Traverse && h.How != Reload {
		return wjs.Value{}, nil
	}
	return r.deserialize(s, nil, wjs.Value{})
}

// FormState is the state of the document's form controls, which the
// session history entry it is at keeps as it is left, as
// page.Page.FormState gives it.
func (r *Runtime) FormState() []byte {
	if r.outside() {
		var b []byte
		r.in(func() error {
			b = r.FormState()
			return nil
		})
		return b
	}
	defer r.guard()
	return r.page.FormState()
}

// restoreHistory has the document restore what the entry of the session
// history it loads as kept, for one a traversal or a reload loads, as
// Chrome restores it: its scroll position, unless its scroll restoration
// is manual, from its first layout that lets it get there; and, for a
// traversal, the state of its form controls in a task once it is parsed,
// or after the load event if that comes first, as Blink's FormController
// has them restored.
func (r *Runtime) restoreHistory(parsed bool) {
	h := r.opt.History
	if h.How != Traverse && h.How != Reload {
		return
	}
	if !parsed {
		if s := h.Entry.Scroll; s != nil && h.Entry.Restoration != "manual" {
			r.page.RestoreScroll(s[0], s[1])
		}
		if h.How == Traverse {
			// For the form-associated custom elements definitions upgrade
			// as it is parsed.
			r.page.SavedFormState(h.Entry.Form)
		}
		return
	}
	if form := h.Entry.Form; h.How == Traverse && len(form) > 0 {
		// In turn with the load events of the images the parser made,
		// which come first, as Chrome posts them.
		r.formState = form
		r.queueTimerTask(r.restoreForms)
	}
}

// restoreForms gives the form controls back the state a traversal kept,
// if it has not yet.
func (r *Runtime) restoreForms() {
	if form := r.formState; form != nil {
		r.formState = nil
		r.page.RestoreFormState(form)
	}
}

// historyJSON is web.js's host function that gives the session history
// the page loads into, as JSON.
func (r *Runtime) historyJSON(wjs.FunctionCall) (wjs.Value, error) {
	h := r.opt.History
	if h.How == "" {
		h.How = Push
	}
	b, err := json.Marshal(h)
	if err != nil {
		return wjs.Value{}, err
	}
	return r.val(string(b)), nil
}

// Traverse goes to entry i of the session history of the window's
// document, as History gives it, as the browser's back and forward
// buttons do, reporting whether the document goes to another entry of
// its own, or none does, rather than only its frames to theirs.
func (r *Runtime) Traverse(i int) bool {
	if r.outside() {
		var b bool
		r.in(func() error {
			b = r.Traverse(i)
			return nil
		})
		return b
	}
	defer r.guard()
	j := r.sess
	if r.parent != nil || j == nil {
		r.call(r.goHistory, r.val(i), r.val(true))
		return true
	}
	if i < 0 || i >= len(j.steps) || i == j.at {
		return false
	}
	own, moved := r.travel(i, r, true)
	if own >= 0 {
		r.call(r.goHistory, r.val(own), r.val(true))
	}
	// A step at which no window goes to another entry, as one of a frame
	// gone, is gone to as Chrome goes to it: by a navigation of the page
	// within its document, to the entry it is at
	// (NavigationControllerImpl::NavigateToExistingPendingEntry).
	return own >= 0 || !moved
}

package page

import (
	"bytes"
	"errors"
	"strings"

	"github.com/samyfodil/avrid/dom"
)

// The link hints, which have a link element fetch a resource ahead of its
// use, as Blink's PreloadHelper reads them.
const (
	HintPreload       = "preload"
	HintModulePreload = "modulepreload"
	HintPrefetch      = "prefetch"
	// HintFailed is a module preload that fails without a fetch.
	HintFailed = "failed"
)

// LinkHint is the hint link element n gives, "" if none or one that
// fetches nothing, and the warning Chrome logs for it, if any: as
// PreloadHelper's PreloadIfNeeded, ModulePreloadIfNeeded and
// PrefetchIfNeeded have them, in that order of its rel's keywords.
func (n Node) LinkHint() (hint, warn string) {
	p, d, r := n.p, n.p.doc, n.ref()
	if n.Type() != ElementNode || !d.IsHTML(r, dom.TagLink) || p.opt.Resources == nil {
		return "", ""
	}
	rel, _ := d.Attr(r, "rel")
	var preload, module, prefetch bool
	for _, w := range strings.Fields(string(rel)) {
		preload = preload || strings.EqualFold(w, "preload")
		module = module || strings.EqualFold(w, "modulepreload")
		prefetch = prefetch || strings.EqualFold(w, "prefetch")
	}
	_, ok := n.hintURL()
	as := attr(d, r, "as")
	media := func() bool {
		defer p.scratch.Reset()
		md := p.opt.media()
		return mediaAttrMatches(d, r, &md, &p.scratch)
	}
	switch {
	case preload:
		switch {
		case !ok:
			return "", "<link rel=preload> has an invalid `href` value"
		case !media():
			return "", ""
		case hintKind(as) < 0:
			if unsupportedAs(as) {
				return "", "<link rel=preload> uses an unsupported `as` value"
			}
			return "", "<link rel=preload> must have a valid `as` value"
		case !hintType(as, attr(d, r, "type")):
			return "", "<link rel=preload> has an unsupported `type` value"
		}
		n.registerHint(HintPreload)
		return HintPreload, ""
	case module:
		href, has := d.Attr(r, "href")
		switch {
		case !has || len(href) == 0:
			return "", "<link rel=modulepreload> has no `href` value"
		case as != "" && as != "script":
			return HintFailed, "<link rel=modulepreload> has an invalid `as` value " + as
		case !ok:
			return "", "<link rel=modulepreload> has an invalid `href` value " + string(href)
		case !media():
			return "", ""
		}
		n.registerHint(HintModulePreload)
		return HintModulePreload, ""
	case prefetch && ok:
		return HintPrefetch, ""
	}
	return "", ""
}

// FetchHint fetches what link element n's hint, hint as LinkHint gave it,
// asks for: nil once it has, ErrPending while it is on its way, and the
// error it failed with otherwise. A fetch that a preload's matches
// already, the preload's or another's, is not made again.
func (n Node) FetchHint(hint string) error {
	p := n.p
	u, kind, by, ok := n.hintTarget(hint)
	if !ok {
		return errFailed
	}
	if hint == HintPrefetch {
		_, err := p.FetchFrom(u, kind, by, "")
		return err
	}
	s := p.preloadsOf()
	s.add(u, kind, by.Type, hint == HintPreload)
	s.own = true
	_, err := p.FetchFrom(u, kind, by, "")
	s.own = false
	return err
}

// hintTarget is the URL link element n's hint, hint as LinkHint gave it,
// fetches, the kind it fetches it as, with the document's referrer policy
// unless it has its own, and as what initiator.
func (n Node) hintTarget(hint string) (string, Kind, Initiator, bool) {
	p, d, r := n.p, n.p.doc, n.ref()
	u, ok := n.hintURL()
	if !ok {
		return "", 0, Initiator{}, false
	}
	cv, has := d.Attr(r, "crossorigin")
	cors := CrossOrigin(string(cv), has)
	kind, by := KindOther, Initiator{Type: "link"}
	switch hint {
	case HintPreload:
		k := hintKind(attr(d, r, "as"))
		if k < 0 {
			return "", 0, Initiator{}, false
		}
		switch k := Kind(k); k {
		case KindImage, KindStyle, KindScript, KindOther, KindTrack:
			kind = k | cors
		default:
			kind = k
		}
	case HintModulePreload:
		kind, by = KindModule, Initiator{Type: "other"}
		if cors&KindCredentials != 0 {
			kind |= KindCORS | KindCredentials
		}
	}
	kind |= ReferrerPolicy(attr(d, r, "referrerpolicy"))
	if kind&KindPolicy == 0 {
		kind |= ReferrerPolicy(p.opt.ReferrerPolicy)
	}
	return u, kind, by, true
}

// preloadsOf is the page's preloads, made if it has none.
func (p *Page) preloadsOf() *preloads {
	if p.opt.preloads == nil {
		p.opt.preloads = new(preloads)
	}
	return p.opt.preloads
}

// registerHint notes the preload link element n's hint makes as the
// element is put in the document, as Chrome starts its fetch then, so that
// a fetch of the same resource the parser starts before it uses it.
func (n Node) registerHint(hint string) {
	if u, kind, by, ok := n.hintTarget(hint); ok {
		n.p.preloadsOf().add(u, kind, by.Type, hint == HintPreload)
	}
}

// hintURL is the URL link element n's href names, resolved.
func (n Node) hintURL() (string, bool) {
	p, d, r := n.p, n.p.doc, n.ref()
	href, has := d.Attr(r, "href")
	base := p.heldURL(r, heldLoad, p.baseOf(r))
	if !has || base == nil {
		return "", false
	}
	u, err := base.Parse(strings.TrimSpace(string(href)))
	if err != nil || u.Scheme == "" {
		return "", false
	}
	return u.String(), true
}

func attr(d *dom.Document, n dom.Ref, name string) string {
	v, _ := d.Attr(n, name)
	return strings.ToLower(string(v))
}

// hintKind is the kind a preload as as fetches, -1 for none
// (PreloadHelper::GetResourceTypeFromAsAttribute).
func hintKind(as string) int {
	switch as {
	case "image":
		return int(KindImage)
	case "script":
		return int(KindScript)
	case "style":
		return int(KindStyle)
	case "font":
		return int(KindFont)
	case "track":
		return int(KindTrack)
	case "fetch":
		return int(KindOther)
	}
	return -1
}

// unsupportedAs reports whether as is a destination Chrome does not
// preload (IsValidButUnsupportedAsAttribute).
func unsupportedAs(as string) bool {
	switch as {
	case "audio", "audioworklet", "document", "embed", "manifest", "object", "paintworklet", "report",
		"sharedworker", "video", "worker", "xslt":
		return true
	}
	return false
}

// hintType reports whether a preload as as may be of MIME type typ, as
// PreloadHelper's IsSupportedType has it.
func hintType(as, typ string) bool {
	if typ == "" {
		return true
	}
	switch as {
	case "image":
		switch typ {
		case "image/jpeg", "image/pjpeg", "image/jpg", "image/webp", "image/png", "image/apng", "image/gif", "image/bmp",
			"image/vnd.microsoft.icon", "image/x-icon", "image/x-xbitmap", "image/x-png", "image/avif", "image/svg+xml":
			return true
		}
		return false
	case "script":
		return JavaScriptMIME(typ)
	case "style":
		return typ == "text/css"
	case "font":
		switch typ {
		case "font/woff2", "font/woff", "font/ttf", "font/otf", "font/sfnt", "font/collection",
			"application/font-woff", "application/font-woff2", "application/font-sfnt", "application/x-font-ttf",
			"application/x-font-opentype", "application/vnd.ms-fontobject":
			return true
		}
		return false
	case "track":
		return typ == "text/vtt"
	}
	return true
}

// JavaScriptMIME reports whether essence, a MIME type's lowercased, is a
// JavaScript MIME type.
func JavaScriptMIME(essence string) bool {
	switch essence {
	case "application/ecmascript", "application/javascript", "application/x-ecmascript", "application/x-javascript",
		"text/ecmascript", "text/javascript", "text/javascript1.0", "text/javascript1.1", "text/javascript1.2",
		"text/javascript1.3", "text/javascript1.4", "text/javascript1.5", "text/jscript", "text/livescript",
		"text/x-ecmascript", "text/x-javascript":
		return true
	}
	return false
}

// preloads are the resources a page's link preloads and module preloads
// fetch ahead of their use, in order.
type preloads struct {
	list []preloaded
	// own is set while a preload fetches.
	own bool
}

// preloaded is a resource a preload fetches at url as kind, its
// initiatorType by. done is set once a fetch of it ended, err what it
// failed with; body is what the preload's fetch got, until a fetch that uses
// it takes it; used is set once a fetch other than the preload's matched
// it, got once one got it, and warn for a link preload, which is warned
// of if unused.
type preloaded struct {
	url                   string
	kind                  Kind
	by                    string
	body                  []byte
	err                   error
	done, used, got, warn bool
}

// add notes a preload of url as kind, by, unless it is noted.
func (s *preloads) add(url string, kind Kind, by string, warn bool) {
	if s.at(url, kind) == nil {
		s.list = append(s.list, preloaded{url: strings.Clone(url), kind: kind, by: by, warn: warn})
	}
}

func (s *preloads) at(url string, kind Kind) *preloaded {
	for i := range s.list {
		if e := &s.list[i]; e.url == url && e.kind == kind {
			return e
		}
	}
	return nil
}

// fetch is fetchURL's fetch of url as kind with fetch, when a preload is
// of it: the preload's own, which is not made again once another got
// what it fetches; or another's, which takes what the preload got, or
// gets it for the preload. A module that failed is not fetched again, as
// the module map holds it once.
func (s *preloads) fetch(e *preloaded, fetch func() ([]byte, error)) ([]byte, error) {
	if s.own {
		if e.done {
			return nil, e.err
		}
	} else {
		e.used = true
		if e.err != nil && e.kind.Base() == KindModule {
			return nil, e.err
		}
		if b := e.body; b != nil {
			e.body, e.got = nil, true
			return b, nil
		}
	}
	b, err := fetch()
	if errors.Is(err, ErrPending) {
		return b, err
	}
	e.done, e.err = true, err
	switch {
	case !s.own:
		e.got = true
	case !e.got && err == nil:
		e.body = bytes.Clone(b)
	}
	return b, err
}

// A FetchMatch is what a script's fetch found among the page's link
// preloads as fetch: whether it uses one, fetched as Kind, and Chrome's
// warning of one of its URL it may not use.
type FetchMatch struct {
	Kind Kind
	Used bool
	Warn string
}

// MatchFetch matches a script's fetch or XHR of url by method, in request
// mode mode and credentials mode credentials, conditional if it carries
// conditional headers, synchronous if sync, to the page's first link
// preload of url as fetch
// no fetch used yet, as Blink's ResourceFetcher::MatchPreload does by
// Resource::CanReuse: one that differs is kept and, but for a module
// preload, warned of.
func (p *Page) MatchFetch(url, method, mode, credentials string, conditional, sync bool) FetchMatch {
	s := p.opt.preloads
	if s == nil {
		return FetchMatch{}
	}
	for i := range s.list {
		e := &s.list[i]
		if e.url != url || e.kind.Base() != KindOther || e.used {
			continue
		}
		pmode, pcred := "no-cors", "include"
		if e.kind&KindCORS != 0 {
			pmode, pcred = "cors", "same-origin"
			if e.kind&KindCredentials != 0 {
				pcred = "include"
			}
		}
		why := ""
		switch {
		case credentials != pcred:
			why = "because the request credentials mode does not match. Consider taking a look at crossorigin attribute."
		case conditional:
			why = "due to an unknown reason."
		case sync:
			why = "because the new request is synchronous."
		case method != "GET":
			why = "because the request HTTP method does not match."
		case mode != pmode:
			why = "because the request mode does not match. Consider taking a look at crossorigin attribute."
		}
		if why == "" {
			e.used = true
			return FetchMatch{Kind: e.kind, Used: true}
		}
		if e.warn {
			return FetchMatch{Warn: "A preload for '" + url + "' is found, but is not used " + why}
		}
		return FetchMatch{}
	}
	return FetchMatch{}
}

// FetchPreloaded is what the preload of url as kind that MatchFetch gave a
// fetch got: done once its fetch ended, failed with err if it did. While
// it is on its way it goes on fetching it, as the link that made it may
// no longer.
func (p *Page) FetchPreloaded(url string, kind Kind) (body []byte, done bool, err error) {
	s := p.opt.preloads
	var e *preloaded
	if s != nil {
		e = s.at(url, kind)
	}
	if e == nil {
		return nil, true, errFailed
	}
	if !e.done {
		s.own = true
		_, err := p.FetchFrom(url, kind, Initiator{Type: e.by}, "")
		s.own = false
		if errors.Is(err, ErrPending) {
			return nil, false, nil
		}
		e = s.at(url, kind)
	}
	b := e.body
	e.body, e.got = nil, true
	return b, true, e.err
}

// UnusedPreloads are the URLs the page's link preloads fetched that no
// fetch has used since, as Blink's ResourceFetcher::WarnUnusedPreloads
// warns of them, each given once.
func (p *Page) UnusedPreloads() []string {
	var out []string
	if s := p.opt.preloads; s != nil {
		for i := range s.list {
			if e := &s.list[i]; !e.used && e.warn {
				out = append(out, e.url)
				e.used = true
			}
		}
	}
	return out
}

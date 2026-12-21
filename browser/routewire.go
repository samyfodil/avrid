package browser

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"

	"connectrpc.com/connect"
	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/panics"
)

// pageID is the id of page p in its context's process, 0 for the context
// itself.
func pageID(p *Page) uint64 {
	if p == nil {
		return 0
	}
	return p.id
}

// route has the child route the requests of page p, or of the context if
// p is nil, that rt matches to rt's handler here.
func (ch *child) route(ctx context.Context, p *Page, rt *route) error {
	req := &browserv1.RouteRequest{PageId: pageID(p), RouteId: rt.id}
	req.Glob, req.Regexp = rt.pattern.wire()
	_, err := act(ctx, ch, p, ch.client.Route, req)
	return err
}

func (ch *child) unroute(ctx context.Context, p *Page, ids []uint64) error {
	_, err := act(ctx, ch, p, ch.client.Unroute, &browserv1.UnrouteRequest{PageId: pageID(p), RouteIds: ids})
	return err
}

func (ch *child) setExtra(ctx context.Context, p *Page, h http.Header) error {
	_, err := act(ctx, ch, p, ch.client.SetExtraHTTPHeaders, &browserv1.SetExtraHTTPHeadersRequest{PageId: pageID(p), Headers: toHeaders(h)})
	return err
}

// watch has the child send the requests of page p, or of the context's
// pages if p is nil, or stop.
func (ch *child) watch(p *Page, on bool) error {
	_, err := act(context.Background(), ch, p, ch.client.WatchRequests, &browserv1.WatchRequestsRequest{PageId: pageID(p), On: on})
	return err
}

// routed answers question id, of the child's, with how the handler of
// the route it names answers its request.
func (ch *child) routed(p *Page, ev *browserv1.EventsResponse, ask *browserv1.RouteAsk) {
	var rt *route
	switch {
	case ev.PageId == 0:
		rt = ch.ctx.routes.byID(ask.RouteId)
	case p != nil:
		rt = p.routes.byID(ask.RouteId)
	}
	a := &browserv1.RouteAnswer{}
	if rt != nil {
		ro := &Route{req: requestFromWire(ask.Request, nil)}
		ro.fetch = func(o ContinueOptions) (*Response, error) { return ch.routeFetch(p, ev.QuestionId, o) }
		if err := panics.Try(func() error { rt.handler(ro); return nil }); err != nil {
			if p != nil {
				p.failed(err)
			}
			a.Kind, a.ErrorCode = int32(routeAbort), "ERR_FAILED"
		} else {
			a = routeAnswerWire(ro.ans)
		}
	}
	ch.answer(&browserv1.EventsRequest{QuestionId: ev.QuestionId, Answer: &browserv1.EventsRequest_Route{Route: a}})
}

// netEvent has page p's watchers, and its context's, told of e, an event
// of one of its requests.
func (ch *child) netEvent(p *Page, e *browserv1.NetEvent) {
	if p == nil {
		return
	}
	ch.mu.Lock()
	r := ch.ids.reqs[e.RequestId]
	if r == nil {
		var from *Request
		if e.Request != nil {
			from = ch.ids.reqs[e.Request.RedirectedFrom]
		}
		r = requestFromWire(e.Request, from)
	}
	ch.ids.seen(r, e.RequestId, netKind(e.Kind), e.GetReply().GetStatus())
	ch.mu.Unlock()
	ev := netEvent{kind: netKind(e.Kind), req: r}
	switch ev.kind {
	case netResponse:
		rep := e.GetReply()
		ev.res = &Response{URL: rep.GetUrl(), Status: int(rep.GetStatus()), StatusText: e.StatusText, Header: fromHeaders(rep.GetHeader()),
			Request: r, Body: e.Body}
	case netFailed:
		ev.err = errors.New(e.Error)
		if e.NetError != "" {
			ev.err = &NetError{Code: e.NetError}
		}
	}
	p.observe(ev)
}

// netIDs number the requests whose events cross between the processes,
// and forget each once it is done with, but for one that was redirected,
// which its redirect names, until it does.
type netIDs struct {
	ids        map[*Request]uint64
	reqs       map[uint64]*Request
	redirected map[*Request]bool
	next       uint64
}

// seen notes event kind of r, numbered id, whose response, if it is one,
// has status.
func (n *netIDs) seen(r *Request, id uint64, kind netKind, status int32) {
	if n.ids == nil {
		n.ids, n.reqs, n.redirected = map[*Request]uint64{}, map[uint64]*Request{}, map[*Request]bool{}
	}
	n.ids[r], n.reqs[id] = id, r
	switch kind {
	case netRequest:
		if f := r.from; f != nil && n.redirected[f] {
			n.forget(f)
		}
	case netResponse:
		if status >= 300 && status < 400 {
			n.redirected[r] = true
		}
	case netFinished, netFailed:
		if !n.redirected[r] {
			n.forget(r)
		}
	}
}

func (n *netIDs) forget(r *Request) {
	delete(n.reqs, n.ids[r])
	delete(n.ids, r)
	delete(n.redirected, r)
}

// id is r's number, a new one if it has none.
func (n *netIDs) id(r *Request) uint64 {
	if id, ok := n.ids[r]; ok {
		return id
	}
	n.next++
	return n.next
}

func requestWire(r *Request, from uint64) *browserv1.FetchRequest {
	w := toFetch(r)
	w.Initiator, w.RedirectedFrom, w.Revalidating = r.initiator, from, r.revalidating
	return w
}

func requestFromWire(w *browserv1.FetchRequest, from *Request) *Request {
	if w == nil {
		return &Request{}
	}
	r := fromFetch(w)
	r.Reply, r.initiator, r.from, r.revalidating = nil, w.Initiator, from, w.Revalidating
	if r.Header == nil {
		r.Header = http.Header{}
	}
	return r
}

func routeAnswerWire(a *routeAnswer) *browserv1.RouteAnswer {
	w := &browserv1.RouteAnswer{}
	if a == nil {
		return w
	}
	w.Kind = int32(a.kind)
	var ne *NetError
	if errors.As(a.err, &ne) {
		w.ErrorCode = ne.Code
	}
	if a.kind == routeFulfill {
		h := http.Header{}
		for k, vs := range a.ful.Header {
			h[http.CanonicalHeaderKey(k)] = slices.Clone(vs)
		}
		if a.ful.ContentType != "" {
			h.Set("Content-Type", a.ful.ContentType)
		}
		w.Status, w.Header, w.Body = int32(a.ful.Status), toHeaders(h), a.ful.Body
	}
	o := a.over
	w.Url, w.Method, w.PostData, w.SetPostData = o.URL, o.Method, o.PostData, o.SetPostData || len(o.PostData) > 0
	if o.Header != nil {
		w.OverrideHeader, w.SetHeader = toHeaders(o.Header), true
	}
	return w
}

// applyRoute answers rt as the parent's handler answered it.
func applyRoute(rt *Route, a *browserv1.RouteAnswer) {
	if a == nil {
		rt.Abort("failed")
		return
	}
	over := ContinueOptions{URL: a.Url, Method: a.Method, PostData: a.PostData, SetPostData: a.SetPostData}
	if a.SetHeader {
		over.Header = fromHeaders(a.OverrideHeader)
		if over.Header == nil {
			over.Header = http.Header{}
		}
	}
	switch routeKind(a.Kind) {
	case routeContinue:
		rt.Continue(over)
	case routeAbort:
		code := a.ErrorCode
		if code == "" {
			code = "ERR_FAILED"
		}
		rt.answer(&routeAnswer{kind: routeAbort, err: &NetError{Code: code}})
	case routeFulfill:
		rt.Fulfill(FulfillOptions{Status: int(a.Status), Header: fromHeaders(a.Header), Body: a.Body})
	default:
		rt.Fallback(over)
	}
}

// serverNet is what the server keeps to route and watch the requests of
// its context's pages for the parent.
type serverNet struct {
	mu sync.Mutex
	// pages and context are whether the parent watches each page's
	// requests, by id, and all of them.
	pages   map[uint64]bool
	context bool
	ids     netIDs
}

func (s *server) Route(ctx context.Context, req *connect.Request[browserv1.RouteRequest]) (*connect.Response[browserv1.RouteResponse], error) {
	m := req.Msg
	err := s.routing(ctx, "Route", req.Header(), m.PageId, func(g *routing) error {
		pattern, err := patternFromWire(m.Glob, m.Regexp)
		if err != nil {
			return err
		}
		g.addID(m.RouteId, pattern, func(rt *Route) {
			a := s.askAbout(m.PageId, &browserv1.EventsResponse{Event: &browserv1.EventsResponse_Route{
				Route: &browserv1.RouteAsk{RouteId: m.RouteId, Request: requestWire(rt.req, 0)}}}, rt)
			applyRoute(rt, a.GetRoute())
		})
		return nil
	})
	return reply(s, &browserv1.RouteResponse{}, err)
}

func (s *server) RouteFetch(ctx context.Context, req *connect.Request[browserv1.RouteFetchRequest]) (*connect.Response[browserv1.RouteFetchResponse], error) {
	m := req.Msg
	_, end := s.begin(ctx, "RouteFetch", req.Header())
	defer end()
	s.mu.Lock()
	rt := s.asking[m.QuestionId]
	s.mu.Unlock()
	if rt == nil {
		return reply(s, &browserv1.RouteFetchResponse{}, failure(errors.New("browser: route is already handled")))
	}
	over := ContinueOptions{URL: m.Url, Method: m.Method, PostData: m.PostData, SetPostData: m.SetPostData}
	if m.SetHeader {
		over.Header = fromHeaders(m.Header)
		if over.Header == nil {
			over.Header = http.Header{}
		}
	}
	out := &browserv1.RouteFetchResponse{}
	res, err := rt.Fetch(over)
	if err != nil {
		out.Error = err.Error()
		var ne *NetError
		if errors.As(err, &ne) {
			out.NetError = ne.Code
		}
		return reply(s, out, nil)
	}
	out.Url, out.Status, out.StatusText, out.Header, out.Body = res.URL, int32(res.Status), res.StatusText, toHeaders(res.Header), res.Body
	return reply(s, out, nil)
}

// routeFetch has the child fetch the request it asked question q about,
// changed as o says, as Route.Fetch does, for page p, nil for one of the
// context's routes.
func (ch *child) routeFetch(p *Page, q uint64, o ContinueOptions) (*Response, error) {
	req := &browserv1.RouteFetchRequest{QuestionId: q, Url: o.URL, Method: o.Method, PostData: o.PostData, SetPostData: o.SetPostData || len(o.PostData) > 0}
	if o.Header != nil {
		req.Header, req.SetHeader = toHeaders(o.Header), true
	}
	res, err := act(context.Background(), ch, p, ch.client.RouteFetch, req)
	if err != nil {
		return nil, err
	}
	if res.NetError != "" {
		return nil, &NetError{Code: res.NetError}
	}
	if res.Error != "" {
		return nil, errors.New(res.Error)
	}
	h := fromHeaders(res.Header)
	if h == nil {
		h = http.Header{}
	}
	return &Response{URL: res.Url, Status: int(res.Status), StatusText: res.StatusText, Header: h, Body: res.Body}, nil
}

func (s *server) Unroute(ctx context.Context, req *connect.Request[browserv1.UnrouteRequest]) (*connect.Response[browserv1.UnrouteResponse], error) {
	m := req.Msg
	err := s.routing(ctx, "Unroute", req.Header(), m.PageId, func(g *routing) error {
		g.removeIDs(m.RouteIds)
		return nil
	})
	return reply(s, &browserv1.UnrouteResponse{}, err)
}

func (s *server) SetExtraHTTPHeaders(ctx context.Context, req *connect.Request[browserv1.SetExtraHTTPHeadersRequest]) (*connect.Response[browserv1.SetExtraHTTPHeadersResponse], error) {
	m := req.Msg
	err := s.routing(ctx, "SetExtraHTTPHeaders", req.Header(), m.PageId, func(g *routing) error {
		g.setExtra(fromHeaders(m.Headers))
		return nil
	})
	return reply(s, &browserv1.SetExtraHTTPHeadersResponse{}, err)
}

// routing runs call name on the routing of the page id names, or of the
// context if id is 0.
func (s *server) routing(ctx context.Context, name string, h http.Header, id uint64, fn func(g *routing) error) error {
	if id == 0 {
		return s.onContext(ctx, name, h, func(_ context.Context, c *Context) error { return fn(&c.routes) })
	}
	return s.on(ctx, name, h, id, func(_ context.Context, p *Page) error { return fn(&p.routes) })
}

func (s *server) WatchRequests(ctx context.Context, req *connect.Request[browserv1.WatchRequestsRequest]) (*connect.Response[browserv1.WatchRequestsResponse], error) {
	m := req.Msg
	var err error
	if m.PageId == 0 {
		err = s.onContext(ctx, "WatchRequests", req.Header(), func(context.Context, *Context) error {
			s.net.mu.Lock()
			s.net.context = m.On
			s.net.mu.Unlock()
			s.mu.Lock()
			pages := make(map[uint64]*Page, len(s.pages))
			for id, p := range s.pages {
				pages[id] = p
			}
			s.mu.Unlock()
			for id, p := range pages {
				s.forward(id, p)
			}
			return nil
		})
	} else {
		err = s.on(ctx, "WatchRequests", req.Header(), m.PageId, func(_ context.Context, p *Page) error {
			s.net.mu.Lock()
			if s.net.pages == nil {
				s.net.pages = map[uint64]bool{}
			}
			s.net.pages[m.PageId] = m.On
			s.net.mu.Unlock()
			s.forward(m.PageId, p)
			return nil
		})
	}
	return reply(s, &browserv1.WatchRequestsResponse{}, err)
}

// forward has the events of page p, numbered id, sent to the parent while
// it watches the page's requests, or the context's.
func (s *server) forward(id uint64, p *Page) {
	s.net.mu.Lock()
	on := s.net.context || s.net.pages[id]
	s.net.mu.Unlock()
	if !on {
		p.net.setInline(nil)
		return
	}
	// The parent hears of each event before the reply of a call that
	// waited on it, as it hears of console messages.
	p.net.setInline(func(e netEvent) {
		s.net.mu.Lock()
		n := &s.net.ids
		var from uint64
		if f := e.req.from; f != nil {
			from = n.ids[f]
		}
		rid := n.id(e.req)
		w := &browserv1.NetEvent{Kind: int32(e.kind), RequestId: rid}
		var status int32
		switch e.kind {
		case netRequest:
			w.Request = requestWire(e.req, from)
		case netResponse:
			status = int32(e.res.Status)
			w.Reply = &browserv1.Reply{Status: status, Header: toHeaders(e.res.Header), Url: e.res.URL}
			w.StatusText, w.Body = e.res.StatusText, e.res.Body
		case netFailed:
			w.Error = e.err.Error()
			var ne *NetError
			if errors.As(e.err, &ne) {
				w.NetError = ne.Code
			}
		}
		n.seen(e.req, rid, e.kind, status)
		s.net.mu.Unlock()
		s.tell(&browserv1.EventsResponse{PageId: id, Event: &browserv1.EventsResponse_Net{Net: w}})
	})
}

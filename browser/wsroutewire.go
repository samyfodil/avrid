package browser

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
)

// socketOp is what a route in the parent does to a socket in the child.
type socketOp int32

const (
	opConnect socketOp = iota + 1
	opEnsureOpened
	opSendToPage
	opSendToServer
	opClosePage
	opCloseServer
)

// routeSocket has the child hand the WebSockets of page p, or of the
// context if p is nil, that route id matches, to the route here.
func (ch *child) routeSocket(ctx context.Context, p *Page, id uint64, pattern URLPattern) error {
	req := &browserv1.RouteWebSocketRequest{PageId: pageID(p), RouteId: id}
	req.Glob, req.Regexp = pattern.wire()
	_, err := act(ctx, ch, p, ch.client.RouteWebSocket, req)
	return err
}

// socketRouted has the route the child names handle its socket, of page
// p, nil if it is closed.
func (ch *child) socketRouted(p *Page, e *browserv1.WebSocketRouted) {
	var rt *socketRoute
	switch {
	case e.Context:
		rt = ch.ctx.routes.socketByID(e.RouteId)
	case p != nil:
		rt = p.routes.socketByID(e.RouteId)
	}
	if rt == nil {
		return
	}
	failed := func(error) {}
	if p != nil {
		failed = p.failed
	}
	w := newSocketRouting(e.Url, &childSocket{ch: ch, p: p, id: e.SocketId}, failed)
	ch.mu.Lock()
	if ch.sockets == nil {
		ch.sockets = map[uint64]*socketRouting{}
	}
	ch.sockets[e.SocketId] = w
	ch.mu.Unlock()
	w.run(rt.handler)
}

// socketEvent hands the route of the child's socket what happened to it.
func (ch *child) socketEvent(e *browserv1.WebSocketRouteEvent) {
	ch.mu.Lock()
	w := ch.sockets[e.SocketId]
	if socketEventKind(e.Kind) == socketEnded {
		delete(ch.sockets, e.SocketId)
	}
	ch.mu.Unlock()
	if w != nil {
		w.event(socketEvent{kind: socketEventKind(e.Kind), msg: messageFromWire(e.Message), code: int(e.Code), reason: e.Reason, wasClean: e.WasClean})
	}
}

func messageWire(m WebSocketMessage) *browserv1.WebSocketMessage {
	return &browserv1.WebSocketMessage{Data: m.Data, Binary: m.Binary}
}

func messageFromWire(m *browserv1.WebSocketMessage) WebSocketMessage {
	return WebSocketMessage{Data: m.GetData(), Binary: m.GetBinary()}
}

// A childSocket is a socket in the child, which a route in the parent
// stands in for.
type childSocket struct {
	ch *child
	p  *Page
	id uint64
}

// do has the child do op to the socket. What fails is let be, as
// Playwright lets it.
func (c *childSocket) do(op socketOp, m WebSocketMessage, code int, reason string, wasClean bool) {
	act(context.Background(), c.ch, c.p, c.ch.client.WebSocketRouteCall, &browserv1.WebSocketRouteCallRequest{
		SocketId: c.id, Op: int32(op), Message: messageWire(m), Code: int32(code), Reason: reason, WasClean: wasClean})
}

func (c *childSocket) connect()                        { c.do(opConnect, WebSocketMessage{}, 0, "", false) }
func (c *childSocket) ensureOpened()                   { c.do(opEnsureOpened, WebSocketMessage{}, 0, "", false) }
func (c *childSocket) sendToPage(m WebSocketMessage)   { c.do(opSendToPage, m, 0, "", false) }
func (c *childSocket) sendToServer(m WebSocketMessage) { c.do(opSendToServer, m, 0, "", false) }
func (c *childSocket) closePage(code int, reason string, wasClean bool) {
	c.do(opClosePage, WebSocketMessage{}, code, reason, wasClean)
}
func (c *childSocket) closeServer(code int, reason string, wasClean bool) {
	c.do(opCloseServer, WebSocketMessage{}, code, reason, wasClean)
}

func (s *server) RouteWebSocket(ctx context.Context, req *connect.Request[browserv1.RouteWebSocketRequest]) (*connect.Response[browserv1.RouteWebSocketResponse], error) {
	m := req.Msg
	err := s.routing(ctx, "RouteWebSocket", req.Header(), m.PageId, func(g *routing) error {
		pattern, err := patternFromWire(m.Glob, m.Regexp)
		if err != nil {
			return err
		}
		g.addSocket(m.RouteId, pattern, nil, func(p *Page, ms *mockSocket) { s.socketRouted(p, m.RouteId, m.PageId == 0, ms) })
		return nil
	})
	return reply(s, &browserv1.RouteWebSocketResponse{}, err)
}

// socketRouted has the parent's route routeID, the context's if context,
// handle socket ms of page p.
func (s *server) socketRouted(p *Page, routeID uint64, context bool, ms *mockSocket) {
	s.mu.Lock()
	s.socket++
	id := s.socket
	if s.sockets == nil {
		s.sockets = map[uint64]*mockSocket{}
	}
	s.sockets[id] = ms
	var pid uint64
	for k, q := range s.pages {
		if q == p {
			pid = k
		}
	}
	s.mu.Unlock()
	ms.emit = func(e socketEvent) {
		if e.kind == socketEnded {
			s.mu.Lock()
			delete(s.sockets, id)
			s.mu.Unlock()
		}
		s.tell(&browserv1.EventsResponse{PageId: pid, Event: &browserv1.EventsResponse_WebSocketEvent{WebSocketEvent: &browserv1.WebSocketRouteEvent{
			SocketId: id, Kind: int32(e.kind), Message: messageWire(e.msg), Code: int32(e.code), Reason: e.reason, WasClean: e.wasClean}}})
	}
	s.tell(&browserv1.EventsResponse{PageId: pid, Event: &browserv1.EventsResponse_WebSocketRouted{WebSocketRouted: &browserv1.WebSocketRouted{
		RouteId: routeID, SocketId: id, Url: ms.req.URL, Context: context}}})
}

func (s *server) WebSocketRouteCall(ctx context.Context, req *connect.Request[browserv1.WebSocketRouteCallRequest]) (*connect.Response[browserv1.WebSocketRouteCallResponse], error) {
	_, end := s.begin(ctx, "WebSocketRouteCall", req.Header())
	defer end()
	m := req.Msg
	s.mu.Lock()
	ms := s.sockets[m.SocketId]
	s.mu.Unlock()
	if ms == nil {
		return reply(s, &browserv1.WebSocketRouteCallResponse{}, failure(errors.New("browser: no such WebSocket")))
	}
	code, reason, msg := int(m.Code), m.Reason, messageFromWire(m.Message)
	switch socketOp(m.Op) {
	case opConnect:
		ms.connect()
	case opEnsureOpened:
		ms.ensureOpened()
	case opSendToPage:
		ms.sendToPage(msg)
	case opSendToServer:
		ms.sendToServer(msg)
	case opClosePage:
		ms.closePage(code, reason, m.WasClean)
	case opCloseServer:
		ms.closeServer(code, reason, m.WasClean)
	}
	return reply(s, &browserv1.WebSocketRouteCallResponse{}, nil)
}

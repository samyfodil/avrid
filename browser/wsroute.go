package browser

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/panics"
	"github.com/samyfodil/avrid/websocket"
)

// A WebSocketMessage is a message of a WebSocket: Data, as UTF-8 text
// unless Binary.
type WebSocketMessage struct {
	Data   []byte
	Binary bool
}

// A WebSocketRoute is a WebSocket a route's handler stands in for, as
// Playwright's WebSocketRoute is: the page's side of it, or, from
// ConnectToServer, the server's. Without connecting to the server the
// page's socket opens once the handler returns, or as the handler first
// sends it a message, with the first subprotocol it asked for. Once
// connected, the messages each side sends go to the other, and a close
// at either end closes the other, unless an OnMessage or OnClose handler
// takes them.
//
// The handlers OnMessage and OnClose set run one at a time, in the order
// what they are told of happened, on a goroutine of the socket's, from
// when the route's handler returns.
type WebSocketRoute struct {
	w      *socketRouting
	server bool
}

// URL is the URL the page's socket is to.
func (r *WebSocketRoute) URL() string { return r.w.url }

var errNotPageSide = errors.New("browser: ConnectToServer must be called on the page's side of a WebSocketRoute")

// ConnectToServer opens the socket to the server that the page asked
// for, as the page would, and is the server's side of the route.
func (r *WebSocketRoute) ConnectToServer() (*WebSocketRoute, error) {
	if r.server {
		return nil, errNotPageSide
	}
	w := r.w
	w.mu.Lock()
	if w.connected {
		w.mu.Unlock()
		return nil, errors.New("browser: already connected to the server")
	}
	w.connected = true
	w.mu.Unlock()
	w.ops.connect()
	return w.srv, nil
}

// Send sends m to the page, or on the server's side, to the server.
func (r *WebSocketRoute) Send(m WebSocketMessage) {
	if r.server {
		r.w.ops.sendToServer(m)
	} else {
		r.w.ops.sendToPage(m)
	}
}

// SendText sends s as a text message, as Send does.
func (r *WebSocketRoute) SendText(s string) { r.Send(WebSocketMessage{Data: []byte(s)}) }

// OnMessage has h take the messages the page sends, or on the server's
// side the server, in place of passing them to the other side.
func (r *WebSocketRoute) OnMessage(h func(WebSocketMessage)) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	if r.server {
		r.w.onServerMessage = h
	} else {
		r.w.onPageMessage = h
	}
}

// OnClose has h told the status code and reason the page, or on the
// server's side the server, closes its socket with, 0 for none, in place
// of closing the other side's. As the page's document goes away, each
// side's handler is told code 0.
func (r *WebSocketRoute) OnClose(h func(code int, reason string)) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	if r.server {
		r.w.onServerClose = h
	} else {
		r.w.onPageClose = h
	}
}

// Close closes the page's socket with status code and reason, code 0 for
// none, or on the server's side the socket to the server.
func (r *WebSocketRoute) Close(code int, reason string) {
	if r.server {
		r.w.ops.closeServer(code, reason, true)
	} else {
		r.w.ops.closePage(code, reason, true)
	}
}

// socketOps are what a route's handler has done to the socket it stands
// in for: the socket itself, a mockSocket, or in a child process the
// calls that reach it.
type socketOps interface {
	connect()
	ensureOpened()
	sendToPage(m WebSocketMessage)
	sendToServer(m WebSocketMessage)
	closePage(code int, reason string, wasClean bool)
	closeServer(code int, reason string, wasClean bool)
}

// socketEventKind is what a routed socket tells its route of.
type socketEventKind uint8

const (
	fromPage socketEventKind = iota + 1
	fromServer
	pageClosed
	serverClosed
	// socketEnded is the last event, as the page's document goes away.
	socketEnded
)

// A socketEvent is a message the page or the server sent, or how one of
// them closed.
type socketEvent struct {
	kind     socketEventKind
	msg      WebSocketMessage
	code     int
	reason   string
	wasClean bool
}

// socketRouting is the route a handler has of a socket, its sides and
// their handlers, and the events it is yet to handle.
type socketRouting struct {
	url       string
	ops       socketOps
	page, srv *WebSocketRoute

	mu                             sync.Mutex
	connected                      bool
	onPageMessage, onServerMessage func(WebSocketMessage)
	onPageClose, onServerClose     func(int, string)
	queue                          []socketEvent
	ready, draining                bool
	failed                         func(error)
}

func newSocketRouting(url string, ops socketOps, failed func(error)) *socketRouting {
	w := &socketRouting{url: url, ops: ops, failed: failed}
	w.page, w.srv = &WebSocketRoute{w: w}, &WebSocketRoute{w: w, server: true}
	return w
}

// run has handler handle the route, then opens the page's socket unless
// it connected to the server, and from then handles the events.
func (w *socketRouting) run(handler func(*WebSocketRoute)) {
	panics.Go(func() {
		if err := panics.Try(func() error { handler(w.page); return nil }); err != nil {
			w.failed(err)
		} else {
			w.mu.Lock()
			connected := w.connected
			w.mu.Unlock()
			if !connected {
				w.ops.ensureOpened()
			}
		}
		w.mu.Lock()
		w.ready = true
		w.mu.Unlock()
		w.drain()
	}, w.failed)
}

// event has e handled once those before it are.
func (w *socketRouting) event(e socketEvent) {
	if e.kind == socketEnded {
		return
	}
	w.mu.Lock()
	w.queue = append(w.queue, e)
	start := w.ready && !w.draining
	w.mu.Unlock()
	if start {
		panics.Go(w.drain, w.failed)
	}
}

// drain handles the events in the queue, unless another goroutine does.
func (w *socketRouting) drain() {
	w.mu.Lock()
	if w.draining {
		w.mu.Unlock()
		return
	}
	w.draining = true
	for len(w.queue) > 0 {
		e := w.queue[0]
		w.queue = w.queue[1:]
		w.mu.Unlock()
		if err := panics.Try(func() error { w.handle(e); return nil }); err != nil {
			w.failed(err)
		}
		w.mu.Lock()
	}
	w.draining = false
	w.mu.Unlock()
}

// handle has e go to the handler that takes it, or else to the other
// side, as Playwright's WebSocketRoute does.
func (w *socketRouting) handle(e socketEvent) {
	w.mu.Lock()
	connected := w.connected
	onPageMessage, onServerMessage, onPageClose, onServerClose := w.onPageMessage, w.onServerMessage, w.onPageClose, w.onServerClose
	w.mu.Unlock()
	switch e.kind {
	case fromPage:
		if onPageMessage != nil {
			onPageMessage(e.msg)
		} else if connected {
			w.ops.sendToServer(e.msg)
		}
	case fromServer:
		if onServerMessage != nil {
			onServerMessage(e.msg)
		} else {
			w.ops.sendToPage(e.msg)
		}
	case pageClosed:
		if onPageClose != nil {
			onPageClose(e.code, e.reason)
		} else {
			w.ops.closeServer(e.code, e.reason, e.wasClean)
		}
	case serverClosed:
		if onServerClose != nil {
			onServerClose(e.code, e.reason)
		} else {
			w.ops.closePage(e.code, e.reason, e.wasClean)
		}
	}
}

// The states of a socket, the page's or the server's.
const (
	sockConnecting = iota
	sockOpen
	sockClosing
	sockClosed
)

// socketItemKind is what a mockSocket has for the page's socket.
type socketItemKind uint8

const (
	itemOpen socketItemKind = iota + 1
	itemMessage
	itemError
	itemClose
)

type socketItem struct {
	kind  socketItemKind
	msg   WebSocketMessage
	close js.SocketClosed
}

// A mockSocket stands in for a WebSocket a page's script opens, which a
// route handles, as Playwright's mock of WebSocket does in Chrome: the
// page's side of it is the js.Socket under the script's WebSocket, and
// the server's, once the route connects to it, a socket the page opens
// as it would have.
type mockSocket struct {
	req *js.SocketRequest
	// dial opens the socket to the server.
	dial func(ctx context.Context) (*websocket.Conn, error)
	// emit tells the route of an event, in order.
	emit func(socketEvent)

	// mu guards the rest: the page's state, whether all passes through
	// as when no route matches, whether the page's document went away,
	// what the page's socket is yet to take, which wake signals, how it
	// opened, and the socket to the server once there is one.
	mu          sync.Mutex
	wake        chan struct{}
	state       int
	passthrough bool
	gone        bool
	items       []socketItem
	protocol    string
	extensions  string
	srv         *serverSocket
	// later are the events to emit once mu is unlocked, or a batch is
	// written, which emu keeps in the order they came.
	later    []socketEvent
	batching bool
	emu      sync.Mutex
}

// A serverSocket is the socket of a mockSocket to the server.
type serverSocket struct {
	state    int
	conn     *websocket.Conn
	cancel   context.CancelFunc
	buffered []WebSocketMessage
}

// serverHandshakeTimeout is how long Chrome waits for a WebSocket to
// open.
const serverHandshakeTimeout = 240 * time.Second

// goingAway is the status a socket to the server closes with as the
// page's document goes away.
const goingAway = 1001

func newMockSocket(req *js.SocketRequest, dial func(ctx context.Context) (*websocket.Conn, error)) *mockSocket {
	return &mockSocket{req: req, dial: dial, emit: func(socketEvent) {}, wake: make(chan struct{}, 1)}
}

// unlock unlocks mu, then emits the events it held, unless a batch is
// being written.
func (m *mockSocket) unlock() {
	if m.batching {
		m.mu.Unlock()
		return
	}
	evs := m.later
	m.later = nil
	m.emu.Lock()
	m.mu.Unlock()
	defer m.emu.Unlock()
	for _, e := range evs {
		m.emit(e)
	}
}

func (m *mockSocket) tell(e socketEvent) { m.later = append(m.later, e) }

func (m *mockSocket) push(it socketItem) {
	m.items = append(m.items, it)
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// wait is the page's socket once it opens, or how it closed before it
// did, or an error once its document went away. From then on the socket
// leaves as its document goes away.
func (m *mockSocket) wait(ctx context.Context) (js.Socket, error) {
	if gone := m.req.Gone; gone != nil {
		panics.Go(func() {
			<-gone
			m.leave()
		}, func(error) {})
	}
	done := ctx.Done()
	for {
		m.mu.Lock()
		errored := false
		for i, it := range m.items {
			switch it.kind {
			case itemError:
				errored = true
			case itemOpen:
				m.items = append(m.items[:0:0], m.items[i+1:]...)
				m.mu.Unlock()
				return m, nil
			case itemClose:
				m.items = nil
				m.mu.Unlock()
				c := it.close
				c.Errored = errored
				return nil, &c
			}
		}
		gone := m.gone
		m.mu.Unlock()
		if gone {
			return nil, errors.New("browser: the socket's document went away")
		}
		select {
		case <-m.wake:
		case <-done:
			// The page closed the socket as it opened, which the route
			// is told of, as Playwright's mock tells it, and the socket
			// waits for it to answer; unless its document went away.
			select {
			case <-m.req.Gone:
				m.leave()
				return nil, ctx.Err()
			default:
			}
			done = nil
			code, reason := websocket.CloseNoStatus, ""
			if m.req.Closed != nil {
				code, reason = m.req.Closed()
			}
			m.WriteClose(code, reason)
		}
	}
}

func (m *mockSocket) Opened() (string, string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.protocol, m.extensions, true
}

func (m *mockSocket) OnClosing(func()) {}

func (m *mockSocket) ReadMessage() (int, []byte, error) {
	for {
		m.mu.Lock()
		if len(m.items) > 0 {
			it := m.items[0]
			m.items = m.items[1:]
			m.mu.Unlock()
			switch it.kind {
			case itemMessage:
				if it.msg.Binary {
					return websocket.Binary, it.msg.Data, nil
				}
				return websocket.Text, it.msg.Data, nil
			case itemError:
				return 0, nil, js.SocketError
			case itemClose:
				c := it.close
				return 0, nil, &c
			}
			continue
		}
		gone := m.gone
		m.mu.Unlock()
		if gone {
			return 0, nil, errors.New("browser: the socket's document went away")
		}
		<-m.wake
	}
}

// Batch has f write what the page's script sent in one task, which the
// route is then told of at once.
func (m *mockSocket) Batch(f func()) {
	m.mu.Lock()
	m.batching = true
	m.mu.Unlock()
	f()
	m.mu.Lock()
	m.batching = false
	m.unlock()
}

// WriteMessage is the page's send.
func (m *mockSocket) WriteMessage(op int, data []byte) error {
	m.mu.Lock()
	defer m.unlock()
	if m.gone {
		return nil
	}
	msg := WebSocketMessage{Data: data, Binary: op == websocket.Binary}
	if m.passthrough {
		if m.srv != nil {
			m.toServer(msg)
		}
		return nil
	}
	m.tell(socketEvent{kind: fromPage, msg: msg})
	return nil
}

// WriteClose is the page's close.
func (m *mockSocket) WriteClose(code int, reason string) error {
	if code == websocket.CloseNoStatus {
		code = 0
	}
	m.mu.Lock()
	defer m.unlock()
	if m.gone {
		return nil
	}
	if m.state == sockOpen || m.state == sockConnecting {
		m.state = sockClosing
	}
	if m.passthrough {
		m.closeSrv(code, reason, true)
	} else {
		m.tell(socketEvent{kind: pageClosed, code: code, reason: reason, wasClean: true})
	}
	return nil
}

func (m *mockSocket) Close() error {
	m.leave()
	return nil
}

func (m *mockSocket) Leave() {
	m.mu.Lock()
	closed := m.state == sockClosed
	m.mu.Unlock()
	if !closed {
		m.leave()
	}
}

// leave is the page's document going away, which the route is told of as
// both sides closing, as Playwright's dispatcher tells it, while the
// socket to the server goes away as the page's would.
func (m *mockSocket) leave() {
	m.mu.Lock()
	defer m.unlock()
	if m.gone {
		return
	}
	m.gone = true
	select {
	case m.wake <- struct{}{}:
	default:
	}
	m.tell(socketEvent{kind: pageClosed, wasClean: true})
	m.tell(socketEvent{kind: serverClosed, wasClean: true})
	m.tell(socketEvent{kind: socketEnded})
	if s := m.srv; s != nil {
		m.srv = nil
		if s.cancel != nil {
			s.cancel()
		}
		if c := s.conn; c != nil {
			c.WriteClose(goingAway, "")
			c.Close()
		}
	}
}

// dead reports whether what the route does to the socket is lost, as it
// is once the page's document went away, or once both sides closed, when
// Playwright's mock forgets the socket; mu is held.
func (m *mockSocket) dead() bool { return m.gone || m.state == sockClosed && m.srv == nil }

func (m *mockSocket) connect() {
	m.mu.Lock()
	defer m.unlock()
	if m.dead() || m.srv != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), serverHandshakeTimeout)
	s := &serverSocket{cancel: cancel}
	m.srv = s
	panics.Go(func() { m.runServer(ctx, s) }, func(error) {})
}

// passThrough connects to the server and passes all that goes between
// it and the page through, as if no route stood in for the socket.
func (m *mockSocket) passThrough() {
	m.mu.Lock()
	m.passthrough = true
	m.mu.Unlock()
	m.connect()
}

// runServer opens s, then reads what the server sends on it until it
// closes.
func (m *mockSocket) runServer(ctx context.Context, s *serverSocket) {
	c, err := m.dial(ctx)
	s.cancel()
	m.mu.Lock()
	if m.srv != s {
		m.mu.Unlock()
		if c != nil {
			c.WriteClose(goingAway, "")
			c.Close()
		}
		return
	}
	if err != nil {
		s.state = sockClosed
		m.push(socketItem{kind: itemError})
		m.serverGone(websocket.CloseAbnormal, "", false)
		m.unlock()
		return
	}
	s.conn, s.state = c, sockOpen
	for _, b := range s.buffered {
		c.WriteMessage(opOf(b), b.Data)
	}
	s.buffered = nil
	m.opened()
	m.unlock()
	for {
		op, data, err := c.ReadMessage()
		m.mu.Lock()
		if m.srv != s {
			m.mu.Unlock()
			return
		}
		if err != nil {
			e := &websocket.CloseError{Code: websocket.CloseAbnormal}
			errors.As(err, &e)
			if e.Failed {
				m.push(socketItem{kind: itemError})
			}
			s.state = sockClosed
			m.serverGone(e.Code, e.Reason, e.Clean)
			m.unlock()
			c.Close()
			return
		}
		msg := WebSocketMessage{Data: data, Binary: op == websocket.Binary}
		if m.passthrough {
			m.toPage(msg)
		} else {
			m.tell(socketEvent{kind: fromServer, msg: msg})
		}
		m.unlock()
	}
}

func opOf(msg WebSocketMessage) int {
	if msg.Binary {
		return websocket.Binary
	}
	return websocket.Text
}

// serverGone is the socket to the server closing with code, reason and
// wasClean; mu is held.
func (m *mockSocket) serverGone(code int, reason string, wasClean bool) {
	if m.passthrough {
		m.closePageLocked(code, reason, wasClean)
	} else {
		m.tell(socketEvent{kind: serverClosed, code: code, reason: reason, wasClean: wasClean})
	}
	m.srv = nil
}

// opened opens the page's socket, with the server's subprotocol and
// extensions once it is connected to it; mu is held.
func (m *mockSocket) opened() {
	if m.state != sockConnecting {
		return
	}
	switch s := m.srv; {
	case s != nil && s.conn != nil:
		m.protocol, m.extensions = s.conn.Protocol, s.conn.Extensions
	case s == nil && len(m.req.Protocols) > 0:
		m.protocol = m.req.Protocols[0]
	}
	m.state = sockOpen
	m.push(socketItem{kind: itemOpen})
}

func (m *mockSocket) ensureOpened() {
	m.mu.Lock()
	defer m.unlock()
	if !m.dead() && m.srv == nil {
		m.opened()
	}
}

func (m *mockSocket) sendToPage(msg WebSocketMessage) {
	m.mu.Lock()
	defer m.unlock()
	if !m.dead() {
		m.toPage(msg)
	}
}

// toPage has the page's socket, opened if it is not yet, take msg; mu is
// held.
func (m *mockSocket) toPage(msg WebSocketMessage) {
	m.opened()
	if m.state == sockOpen {
		m.push(socketItem{kind: itemMessage, msg: msg})
	}
}

func (m *mockSocket) sendToServer(msg WebSocketMessage) {
	m.mu.Lock()
	defer m.unlock()
	if !m.dead() && m.srv != nil {
		m.toServer(msg)
	}
}

// toServer sends msg to the server once its socket is open; mu is held.
func (m *mockSocket) toServer(msg WebSocketMessage) {
	switch s := m.srv; s.state {
	case sockConnecting:
		s.buffered = append(s.buffered, msg)
	case sockOpen:
		s.conn.WriteMessage(opOf(msg), msg.Data)
	}
}

func (m *mockSocket) closePage(code int, reason string, wasClean bool) {
	m.mu.Lock()
	defer m.unlock()
	if !m.dead() {
		m.closePageLocked(code, reason, wasClean)
	}
}

func (m *mockSocket) closePageLocked(code int, reason string, wasClean bool) {
	if m.state == sockClosed {
		return
	}
	m.state = sockClosed
	m.push(socketItem{kind: itemClose, close: js.SocketClosed{Code: code, Reason: reason, WasClean: wasClean}})
	if m.passthrough {
		m.closeSrv(code, reason, wasClean)
	} else {
		m.tell(socketEvent{kind: pageClosed, code: code, reason: reason, wasClean: wasClean})
	}
}

func (m *mockSocket) closeServer(code int, reason string, wasClean bool) {
	m.mu.Lock()
	defer m.unlock()
	if !m.dead() {
		m.closeSrv(code, reason, wasClean)
	}
}

// closeSrv closes the socket to the server as the page's close would,
// or, not connected, has it closed as it was told; mu is held.
func (m *mockSocket) closeSrv(code int, reason string, wasClean bool) {
	s := m.srv
	if s == nil {
		m.serverGone(code, reason, wasClean)
		return
	}
	// WebSocket.close throws for these, which Playwright's mock lets be.
	if code != 0 && code != 1000 && (code < 3000 || code > 4999) || len(reason) > 123 || !utf8.ValidString(reason) {
		return
	}
	switch s.state {
	case sockConnecting:
		s.state = sockClosing
		s.cancel()
	case sockOpen:
		s.state = sockClosing
		if code == 0 {
			code = websocket.CloseNoStatus
		}
		s.conn.WriteClose(code, reason)
	}
}

// A socketRoute is a pattern and the handler of the WebSockets it
// matches; in a child process, attach hands those of a page to the
// parent's.
type socketRoute struct {
	id      uint64
	pattern URLPattern
	handler func(*WebSocketRoute)
	attach  func(*Page, *mockSocket)
}

// addSocket adds a socketRoute, numbered id, or the next number if 0,
// and is its number.
func (g *routing) addSocket(id uint64, pattern URLPattern, handler func(*WebSocketRoute), attach func(*Page, *mockSocket)) uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	if id == 0 {
		g.nextID++
		id = g.nextID
	}
	g.sockets = append(g.sockets, &socketRoute{id: id, pattern: pattern, handler: handler, attach: attach})
	return id
}

func (g *routing) socketByID(id uint64) *socketRoute {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, rt := range g.sockets {
		if rt.id == id {
			return rt
		}
	}
	return nil
}

// socketFor is the newest route that matches WebSockets to u, nil if
// none does.
func (g *routing) socketFor(u string) *socketRoute {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, rt := range slices.Backward(g.sockets) {
		if rt.pattern.Match(u) {
			return rt
		}
	}
	return nil
}

// RouteWebSocket has handler stand in for the WebSockets the page's
// scripts open to URLs that match pattern, as Playwright's
// page.routeWebSocket does: the route added last that matches, a page's
// before its context's, handles the socket, and only it. As under
// Playwright, only the documents loaded once a route of the page or its
// context is set up have their sockets routed.
func (p *Page) RouteWebSocket(ctx context.Context, pattern URLPattern, handler func(*WebSocketRoute)) error {
	if ch := p.c.child; ch != nil {
		return ch.routeSocket(ctx, p, p.routes.addSocket(0, pattern, handler, nil), pattern)
	}
	p.routes.addSocket(0, pattern, handler, nil)
	return nil
}

// RouteWebSocket has handler stand in for the WebSockets the scripts of
// the context's pages open to URLs that match pattern, after their
// pages' own routes, as Page.RouteWebSocket has it.
func (c *Context) RouteWebSocket(ctx context.Context, pattern URLPattern, handler func(*WebSocketRoute)) error {
	if ch := c.child; ch != nil {
		return ch.routeSocket(ctx, nil, c.routes.addSocket(0, pattern, handler, nil), pattern)
	}
	c.routes.addSocket(0, pattern, handler, nil)
	return nil
}

// socketsRouted reports whether a route of the page or its context
// stands in for WebSockets.
func (p *Page) socketsRouted() bool { return p.routes.anySockets() || p.c.routes.anySockets() }

func (g *routing) anySockets() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.sockets) > 0
}

// socketRoute is what hands a WebSocket of the page to u to the route
// that stands in for it, nil if none does.
func (p *Page) socketRoute(u string) func(*mockSocket) {
	rt := p.routes.socketFor(u)
	if rt == nil {
		rt = p.c.routes.socketFor(u)
	}
	switch {
	case rt == nil:
		return nil
	case rt.attach != nil:
		return func(m *mockSocket) { rt.attach(p, m) }
	}
	return func(m *mockSocket) {
		w := newSocketRouting(m.req.URL, m, p.failed)
		m.emit = w.event
		w.run(rt.handler)
	}
}

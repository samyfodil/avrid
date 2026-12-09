package js

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/panics"
	"github.com/samyfodil/avrid/websocket"
)

// A SocketRequest is a WebSocket a script opens: to URL, ws: or wss:,
// asking for Protocols, from a document or worker at Referrer whose
// origin is Origin, in Isolation.
type SocketRequest struct {
	URL       string
	Protocols []string
	Origin    string
	Referrer  string
	Isolation Isolation
}

// handshakeTimeout is how long Chrome waits for a WebSocket to open.
const handshakeTimeout = 240 * time.Second

// A socket is a WebSocket of the runtime's scripts.
type socket struct {
	id     int
	cancel context.CancelFunc
	// fire tells the scripts of the socket's realm what happens to it:
	// fire(kind, sent, ...), sent the bytes of their messages that went
	// since it last told them, kind one of sent, open(protocol,
	// extensions), message(data), closing and close(code, reason, clean,
	// failed).
	fire wjs.Value
	// mu guards out, the messages and closing frame the scripts sent
	// that are yet to go, which more signals.
	mu   sync.Mutex
	out  []outgoing
	more chan struct{}
	// sent is how many bytes of messages went since the scripts were
	// last told.
	sent atomic.Int64
}

// outgoing is a message to send, of op Text or Binary, or for op 0 the
// closing frame of code and reason.
type outgoing struct {
	op     int
	data   []byte
	code   int
	reason string
}

func (s *socket) push(o outgoing) {
	s.mu.Lock()
	s.out = append(s.out, o)
	s.mu.Unlock()
	select {
	case s.more <- struct{}{}:
	default:
	}
}

func (s *socket) take() []outgoing {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.out
	s.out = nil
	return out
}

func (r *Runtime) socketHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	// wsOpen(url, protocols, fire) opens a WebSocket, which fire tells
	// the scripts of, and is its number.
	set("wsOpen", func(c wjs.FunctionCall) (wjs.Value, error) {
		var protocols []string
		if err := r.vm.ExportTo(c.Argument(1), &protocols); err != nil {
			return undef, err
		}
		iso := r.isolation()
		req := &SocketRequest{URL: c.Argument(0).String(), Protocols: protocols, Origin: iso.Origin, Referrer: r.page.URL(), Isolation: iso}
		ctx, cancel := context.WithCancel(context.Background())
		r.socketNext++
		s := &socket{id: r.socketNext, cancel: cancel, fire: c.Argument(2).Keep(), more: make(chan struct{}, 1)}
		if r.sockets == nil {
			r.sockets = map[int]*socket{}
		}
		r.sockets[s.id] = s
		panics.Go(func() { r.runSocket(ctx, s, req) }, func(err error) {
			r.socketEvent(s, "close", websocket.CloseAbnormal, "", false, true)
			r.failLater(err)
		})
		return r.val(s.id), nil
	})
	// wsSend(id, data) sends data, a string as a text message, else the
	// bytes of an ArrayBuffer as a binary one.
	set("wsSend", func(c wjs.FunctionCall) (wjs.Value, error) {
		s := r.socketOf(c.Argument(0))
		if s == nil {
			return undef, nil
		}
		if b, ok := r.vm.Bytes(c.Argument(1)); ok {
			s.push(outgoing{op: websocket.Binary, data: append([]byte(nil), b...)})
		} else {
			s.push(outgoing{op: websocket.Text, data: []byte(c.Argument(1).String())})
		}
		return undef, nil
	})
	// wsClose(id, code, reason) starts the closing handshake, with no
	// status for code 1005, and wsAbort(id) fails a socket opening.
	set("wsClose", func(c wjs.FunctionCall) (wjs.Value, error) {
		if s := r.socketOf(c.Argument(0)); s != nil {
			code, _ := c.Argument(1).ToNumber()
			s.push(outgoing{code: int(code), reason: c.Argument(2).String()})
		}
		return undef, nil
	})
	set("wsAbort", func(c wjs.FunctionCall) (wjs.Value, error) {
		if s := r.socketOf(c.Argument(0)); s != nil {
			s.cancel()
		}
		return undef, nil
	})
}

func (r *Runtime) socketOf(id wjs.Value) *socket {
	n, _ := id.ToNumber()
	return r.sockets[int(n)]
}

// runSocket opens s as req asks, then sends what the scripts send on it
// while another goroutine reads what comes, until it closes or ctx is
// done: as the scripts fail it opening, or the runtime closes, when it
// goes away as Chrome's sockets do.
func (r *Runtime) runSocket(ctx context.Context, s *socket, req *SocketRequest) {
	open := r.opt.Socket
	if open == nil {
		open = dialSocket
	}
	dial, stop := context.WithTimeout(ctx, handshakeTimeout)
	conn, err := open(dial, req)
	stop()
	if err == nil && ctx.Err() != nil {
		conn.Close()
		err = ctx.Err()
	}
	if err != nil {
		r.socketEvent(s, "close", websocket.CloseAbnormal, "", false, true)
		return
	}
	r.socketEvent(s, "open", conn.Protocol, conn.Extensions)
	conn.Closing = func() { r.socketEvent(s, "closing") }
	done := make(chan struct{})
	panics.Go(func() {
		defer close(done)
		for {
			op, b, err := conn.ReadMessage()
			if err != nil {
				e := &websocket.CloseError{Code: websocket.CloseAbnormal}
				errors.As(err, &e)
				r.socketEvent(s, "close", e.Code, e.Reason, e.Clean, e.Failed)
				return
			}
			if op == websocket.Text {
				r.socketEvent(s, "message", string(b))
			} else {
				r.socketEvent(s, "message", b)
			}
		}
	}, func(err error) {
		r.socketEvent(s, "close", websocket.CloseAbnormal, "", false, true)
		r.failLater(err)
	})
	for {
		select {
		case <-s.more:
		case <-done:
			return
		case <-ctx.Done():
			conn.WriteClose(goingAway, "")
			conn.Close()
			<-done
			return
		}
		for _, o := range s.take() {
			if o.op == 0 {
				conn.WriteClose(o.code, o.reason)
				continue
			}
			if conn.WriteMessage(o.op, o.data) == nil {
				s.sent.Add(int64(len(o.data)))
				r.socketEvent(s, "sent")
			}
		}
	}
}

// goingAway is the status a page's sockets close with as it goes away.
const goingAway = 1001

// socketEvent tells the scripts of kind, which happened to s, with args.
func (r *Runtime) socketEvent(s *socket, kind string, args ...any) {
	r.toMail(func() {
		if r.sockets[s.id] != s {
			return
		}
		vals := []wjs.Value{r.val(kind), r.val(s.sent.Swap(0))}
		for _, a := range args {
			if b, ok := a.([]byte); ok {
				ab, err := r.vm.NewArrayBuffer(b)
				if err != nil {
					r.report(err)
					return
				}
				vals = append(vals, ab)
				continue
			}
			vals = append(vals, r.val(a))
		}
		if kind == "close" {
			delete(r.sockets, s.id)
			s.cancel()
		}
		r.call(s.fire, vals...)
	})
}

// socketClose closes the runtime's sockets, as it goes away.
func (r *Runtime) socketClose() {
	for _, s := range r.sockets {
		s.cancel()
	}
	r.sockets = nil
}

// dialSocket opens the WebSocket req asks for with the least of a
// handshake, without the browser's headers or cookies.
func dialSocket(ctx context.Context, req *SocketRequest) (*websocket.Conn, error) {
	u, err := url.Parse(req.URL)
	if err != nil {
		return nil, err
	}
	key := websocket.NewKey()
	h := [][2]string{{"Host", u.Host}, {"Connection", "Upgrade"}, {"Upgrade", "websocket"}, {"Origin", req.Origin},
		{"Sec-WebSocket-Version", "13"}, {"Sec-WebSocket-Key", key}, {"Sec-WebSocket-Extensions", websocket.Extensions}}
	if len(req.Protocols) > 0 {
		h = append(h, [2]string{"Sec-WebSocket-Protocol", strings.Join(req.Protocols, ", ")})
	}
	c, _, err := websocket.Dial(ctx, &websocket.Handshake{URL: u, Header: h, Key: key, Protocols: req.Protocols})
	return c, err
}

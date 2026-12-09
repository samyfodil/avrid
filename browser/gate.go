package browser

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
	"github.com/samyfodil/avrid/websocket"
)

// The gate is the one place every request of the browser's pages passes:
// their documents, subresources, fetches, streams and WebSockets, and each
// redirect they follow. It holds the file: rule, counts the requests in
// flight, and fails a request whose fetch or decoding panics rather than
// let the panic end the process.
type gate struct {
	opt *Options
	// net is the network, nil when Options.Fetch answers requests.
	net *network

	mu       sync.Mutex
	inFlight int
	// quiet is when the last request in flight ended.
	quiet time.Time
}

// newGate is the gate of a browser with options opt, whose requests go
// over net, nil if Options.Fetch answers them.
func newGate(opt *Options, net *network) *gate {
	g := &gate{opt: opt, net: net, quiet: time.Now()}
	if net != nil {
		net.allow = g.allow
	}
	return g
}

// allow reports why request r may not go to u, which it asks for or a
// redirect sends it to, or nil if it may. A page loads file: URLs only if
// it is at one itself, and scripts fetch none, as CORS, which Chrome holds
// them to, takes only web schemes; Options.Files changes that. A redirect
// of the document of a navigation goes where Options.Navigation lets it.
func (g *gate) allow(r *Request, u string) error {
	if u != r.URL && r.Kind == page.KindDocument && r.Dest == "" && g.opt.Navigation != nil {
		if err := g.opt.Navigation(Navigation{URL: u, From: r.Referrer, Redirect: true}); err != nil {
			return &refusal{err}
		}
	}
	if !strings.HasPrefix(strings.ToLower(u), "file:") {
		return nil
	}
	if !g.opt.localAllowed(u, r.Referrer) || r.script && r.Kind != page.KindDocument && g.opt.Files != FilesAll {
		return errLocal(u)
	}
	return nil
}

// fetch loads what r asks for.
func (g *gate) fetch(r *Request) (body []byte, err error) {
	if r.URL == "about:blank" {
		return nil, nil
	}
	if err := g.allow(r, r.URL); err != nil {
		return nil, err
	}
	defer g.begin()()
	defer panics.Catch(&err)
	return g.opt.Fetch(r)
}

// stream sends r, a script's, and is its response, read as it comes, until
// ctx is done. It is in flight until its body is closed.
func (g *gate) stream(ctx context.Context, r *Request) (s *js.Stream, err error) {
	if g.net == nil {
		return nil, errors.New("cannot stream " + r.URL)
	}
	if err := g.allow(r, r.URL); err != nil {
		return nil, err
	}
	end := g.begin()
	err = panics.Try(func() (err error) {
		s, err = g.net.stream(ctx, r)
		return err
	})
	if err != nil {
		end()
		return nil, err
	}
	s.Body = &ending{ReadCloser: s.Body, end: end}
	return s, nil
}

// socket opens the WebSocket req asks for. It is in flight while its
// handshake is, as only requests count.
func (g *gate) socket(ctx context.Context, req *js.SocketRequest) (c *websocket.Conn, err error) {
	if g.net == nil {
		return nil, errors.New("cannot open " + req.URL)
	}
	defer g.begin()()
	defer panics.Catch(&err)
	return g.net.socket(ctx, req)
}

// begin counts a request in flight, until the func it gives is called.
func (g *gate) begin() func() {
	g.mu.Lock()
	g.inFlight++
	g.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			if g.inFlight--; g.inFlight == 0 {
				g.quiet = time.Now()
			}
			g.mu.Unlock()
		})
	}
}

// idle is how long no request has been in flight, 0 while one is.
func (g *gate) idle() time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.inFlight > 0 {
		return 0
	}
	return max(time.Since(g.quiet), 1)
}

// An ending is a response body that ends its request when it is closed,
// and fails a read that panics decoding it.
type ending struct {
	io.ReadCloser
	end func()
}

func (e *ending) Read(p []byte) (n int, err error) {
	defer panics.Catch(&err)
	return e.ReadCloser.Read(p)
}

func (e *ending) Close() error {
	e.end()
	return e.ReadCloser.Close()
}

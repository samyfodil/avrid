package js

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
	wjs "github.com/samyfodil/warp/js"
)

// A Stream is the response to a Request whose body is read as it comes.
type Stream struct {
	// Status is the HTTP status, 200 if 0.
	Status int
	Header http.Header
	// URL is where the response came from, after redirects, and Type the
	// response's type: basic, cors or opaque.
	URL, Type string
	Body      io.ReadCloser
	// Timing, if set, is how the request went, once its body was read to
	// its end if whole, else once it was given up.
	Timing func(whole bool) page.Timing
}

// A stream is an event stream of an EventSource of the runtime's
// scripts, being read.
type stream struct {
	id     int
	cancel context.CancelFunc
	// fire tells the scripts of the stream's realm what comes of it:
	// fire(kind, ...), kind one of response(status, content type, URL),
	// chunk(bytes) and end(failed).
	fire wjs.Value
}

func (r *Runtime) streamHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	// esOpen(url, credentials, lastEventID, fire) asks for the event
	// stream at url, with the credentials mode and, unless empty, the
	// Last-Event-ID header, which fire tells the scripts of, and is its
	// number.
	set("esOpen", func(c wjs.FunctionCall) (wjs.Value, error) {
		u := c.Argument(0).String()
		if i := strings.IndexByte(u, '#'); i >= 0 {
			u = u[:i]
		}
		req := &Request{Method: http.MethodGet, URL: u, Mode: "cors", Credentials: c.Argument(1).String(), Referrer: r.page.URL(),
			ReferrerPolicy: r.page.ReferrerPolicy(), Isolation: r.isolation(), Header: http.Header{"Accept": {"text/event-stream"}, "Cache-Control": {"no-cache"}}}
		if id := c.Argument(2).String(); id != "" {
			req.Header.Set("Last-Event-ID", id)
		}
		ctx, cancel := context.WithCancel(context.Background())
		r.streamNext++
		s := &stream{id: r.streamNext, cancel: cancel, fire: c.Argument(3).Keep()}
		if r.streams == nil {
			r.streams = map[int]*stream{}
		}
		r.streams[s.id] = s
		lower := strings.ToLower(u)
		if r.opt.Stream == nil || !strings.HasPrefix(lower, "http:") && !strings.HasPrefix(lower, "https:") {
			r.queueTask(func() { r.fetchStream(s, req) })
		} else {
			panics.Go(func() { r.readStream(ctx, s, req) }, func(err error) {
				r.streamEvent(s, "end", true)
				r.failLater(err)
			})
		}
		return r.val(s.id), nil
	})
	// esAbort(id) stops reading a stream.
	set("esAbort", func(c wjs.FunctionCall) (wjs.Value, error) {
		n, _ := c.Argument(0).ToNumber()
		if s := r.streams[int(n)]; s != nil {
			s.cancel()
		}
		return undef, nil
	})
}

// readStream reads the stream req asks for, as it comes.
func (r *Runtime) readStream(ctx context.Context, s *stream, req *Request) {
	resp, err := r.opt.Stream(ctx, req)
	if b := (*Blocked)(nil); errors.As(err, &b) {
		// A stream CORS blocks is not asked for again, as in Chrome.
		r.toMail(func() { LogBlocked(r.opt.Console, err) })
		r.streamEvent(s, "fail")
		return
	}
	if err != nil {
		r.streamEvent(s, "end", true)
		return
	}
	defer resp.Body.Close()
	r.streamEvent(s, "response", cmpStatus(resp.Status), resp.Header.Get("Content-Type"), resp.URL)
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			r.streamEvent(s, "chunk", bytes.Clone(buf[:n]))
		}
		if err != nil {
			r.streamEvent(s, "end", err != io.EOF)
			return
		}
	}
}

// fetchStream fetches the stream req asks for whole, as fetch does: one
// the runtime answers itself, or all there is without Options.Stream.
func (r *Runtime) fetchStream(s *stream, req *Request) {
	resp, err := r.fetch(req)
	if err != nil {
		r.streamEvent(s, "end", true)
		return
	}
	u := resp.URL
	if u == "" {
		u = req.URL
	}
	r.streamEvent(s, "response", cmpStatus(resp.Status), resp.Header.Get("Content-Type"), u)
	r.streamEvent(s, "chunk", resp.Body)
	r.streamEvent(s, "end", false)
}

func cmpStatus(status int) int {
	if status == 0 {
		return http.StatusOK
	}
	return status
}

// streamEvent tells the scripts of kind, which came of s, with args.
func (r *Runtime) streamEvent(s *stream, kind string, args ...any) {
	r.toMail(func() {
		if r.streams[s.id] != s {
			return
		}
		vals := []wjs.Value{r.val(kind)}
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
		if kind == "end" {
			delete(r.streams, s.id)
			s.cancel()
		}
		r.call(s.fire, vals...)
	})
}

// streamClose stops reading the runtime's streams, as it goes away.
func (r *Runtime) streamClose() {
	for _, s := range r.streams {
		s.cancel()
	}
	r.streams = nil
}

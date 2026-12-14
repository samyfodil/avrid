package browser

import (
	"crypto/tls"
	"net/http"
	"net/http/httptrace"
	"net/textproto"
	"strings"
	"sync"
	"time"

	"github.com/samyfodil/avrid/internal/mono"
	"github.com/samyfodil/avrid/page"
)

// clock times a flight's fetch, phase by phase, as its trace sees them
// come, each redirect starting the phases of its fetch again.
type clock struct {
	mu sync.Mutex
	t  page.Timing
	// got is whether the fetch has its connection, after which the
	// lookups and dials its trace sees are of others the transport makes.
	got bool
}

// newClock is the clock of a fetch starting now, or at start if the
// fetch is a navigation that began then.
func newClock(start time.Time) *clock {
	now := mono.Now()
	if start.IsZero() {
		start = now
	}
	return &clock{t: page.Timing{Start: start, FetchStart: now}}
}

func (c *clock) set(p *time.Time) {
	c.mu.Lock()
	*p = mono.Now()
	c.mu.Unlock()
}

func (c *clock) first(p *time.Time) {
	c.mu.Lock()
	if p.IsZero() {
		*p = mono.Now()
	}
	c.mu.Unlock()
}

// dialing sets p, a time of the lookup or connection of the fetch's own
// dial, now, or if once only the first time, unless it has a connection.
func (c *clock) dialing(p *time.Time, once bool) {
	c.mu.Lock()
	if !c.got && (!once || p.IsZero()) {
		*p = mono.Now()
	}
	c.mu.Unlock()
}

// gotConn notes the fetch got its connection, which, if one kept alive or
// another fetch's dial rather than its own, it neither looked up nor
// connected for.
func (c *clock) gotConn(info httptrace.GotConnInfo) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &c.t
	c.got, t.RequestStart = true, mono.Now()
	if info.Reused || info.WasIdle || t.ConnectEnd.IsZero() {
		t.DNSStart, t.DNSEnd, t.ConnectStart, t.SecureStart, t.ConnectEnd = time.Time{}, time.Time{}, time.Time{}, time.Time{}, time.Time{}
	}
}

func (c *clock) trace() *httptrace.ClientTrace {
	t := &c.t
	return &httptrace.ClientTrace{
		DNSStart:          func(httptrace.DNSStartInfo) { c.dialing(&t.DNSStart, false) },
		DNSDone:           func(httptrace.DNSDoneInfo) { c.dialing(&t.DNSEnd, false) },
		ConnectStart:      func(string, string) { c.dialing(&t.ConnectStart, true) },
		ConnectDone:       func(string, string, error) { c.dialing(&t.ConnectEnd, false) },
		TLSHandshakeStart: func() { c.dialing(&t.SecureStart, false) },
		TLSHandshakeDone:  func(tls.ConnectionState, error) { c.dialing(&t.ConnectEnd, false) },
		GotConn:           c.gotConn,
		Got1xxResponse: func(code int, _ textproto.MIMEHeader) error {
			if code != http.StatusSwitchingProtocols {
				c.first(&t.InterimStart)
			}
			return nil
		},
		GotFirstResponseByte: func() { c.set(&t.ResponseStart) },
	}
}

// again starts the phases of a fetch again, as a redirect does, which it
// is if redirect.
func (c *clock) again(redirect bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := mono.Now()
	t := &c.t
	if redirect {
		if t.RedirectStart.IsZero() {
			t.RedirectStart = t.FetchStart
		}
		t.RedirectEnd = now
	}
	t.FetchStart, c.got = now, false
	t.DNSStart, t.DNSEnd, t.ConnectStart, t.SecureStart, t.ConnectEnd = time.Time{}, time.Time{}, time.Time{}, time.Time{}, time.Time{}
	t.RequestStart, t.InterimStart, t.ResponseStart = time.Time{}, time.Time{}, time.Time{}
}

// done is the fetch's timing, ended now, of response resp, whose body was
// encoded bytes on the wire and decoded once decoded, for f: all of it if
// its server shares it with the document that asked for it, else when it
// started and ended alone, and its status only if the response is not
// opaque to that document.
func (c *clock) done(f *flight, resp *http.Response, encoded, decoded int) page.Timing {
	c.mu.Lock()
	t := c.t
	c.mu.Unlock()
	t.End = mono.Now()
	// The phases a fetch skips, such as a lookup and a connection on one
	// kept alive, are where the phase before ended.
	or := func(p *time.Time, v time.Time) {
		if p.IsZero() {
			*p = v
		}
	}
	or(&t.DNSStart, t.FetchStart)
	or(&t.DNSEnd, t.DNSStart)
	or(&t.ConnectStart, t.DNSEnd)
	or(&t.ConnectEnd, t.ConnectStart)
	or(&t.RequestStart, t.ConnectEnd)
	or(&t.ResponseStart, t.RequestStart)
	t.Status = resp.StatusCode
	u := resp.Request.URL
	same := f.initiator == "" || webOrigin(u) == f.initiator && !f.crossed
	if !same && mode(f.r) != "cors" {
		t.Status = 0
	}
	if !same && !timingAllowed(resp.Header, f.initiator) {
		return page.Timing{Start: t.Start, FetchStart: t.Start, End: t.End, Status: t.Status}
	}
	t.Protocol = protocol(resp.Proto)
	t.Encoded, t.Decoded, t.Transfer = int64(encoded), int64(decoded), int64(encoded)+transferHeader
	// What the cache answered came over no network, what a server said
	// the cache keeps is good, as only its headers.
	switch {
	case f.fromCache:
		t.Transfer = 0
	case f.revalidated:
		t.Transfer = transferHeader
	}
	if cs := headerTokens(resp.Header.Values("Content-Encoding")); len(cs) > 0 {
		switch e := cs[len(cs)-1]; e {
		case "gzip", "deflate", "br", "zstd":
			t.Encoding = e
		}
	}
	return t
}

// transferHeader is what Resource Timing counts a response's headers as in
// its transferSize, whatever their size.
const transferHeader = 300

// timingAllowed reports whether a response's Timing-Allow-Origin shares
// its timing with origin.
func timingAllowed(h http.Header, origin string) bool {
	for _, v := range h.Values("Timing-Allow-Origin") {
		for _, o := range strings.Split(v, ",") {
			if o = strings.TrimSpace(o); o == "*" || o == origin {
				return true
			}
		}
	}
	return false
}

// protocol is the ALPN name of an HTTP version, as nextHopProtocol gives it.
func protocol(proto string) string {
	switch proto {
	case "HTTP/2.0":
		return "h2"
	case "HTTP/3.0":
		return "h3"
	}
	return strings.ToLower(proto)
}

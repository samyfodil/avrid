package browser

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"

	"github.com/samyfodil/avrid/brotli"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/zstd"
)

// stream sends r and is its response, its body decoded as it is read,
// until ctx is done.
func (n *network) stream(ctx context.Context, r *Request) (*js.Stream, error) {
	p, err := url.Parse(r.URL)
	if err != nil {
		return nil, err
	}
	if p.Scheme != "http" && p.Scheme != "https" {
		return nil, errors.New("cannot stream " + r.URL)
	}
	if unsafePort(p) {
		return nil, errUnsafePort
	}
	f := newFlight(r, p)
	if r.Timing != nil {
		f.clock = newClock(r.Timing.Start)
	}
	req, _, err := n.request(f, p)
	if err != nil {
		return nil, err
	}
	c := context.WithValue(ctx, requestKey{}, f)
	if f.clock != nil {
		c = httptrace.WithClientTrace(c, f.clock.trace())
	}
	resp, err := n.streams.Do(req.WithContext(c))
	if err != nil {
		return nil, err
	}
	n.takeCookies(f, resp)
	raw := &counted{r: resp.Body}
	resp.Body = struct {
		io.Reader
		io.Closer
	}{raw, resp.Body}
	body, err := n.decoding(resp)
	if err != nil {
		resp.Body.Close()
		return nil, err
	}
	s := &js.Stream{Status: resp.StatusCode, Header: resp.Header, URL: resp.Request.URL.String()}
	if f.clock == nil {
		s.Body = body
		return s, nil
	}
	dec := &countedCloser{ReadCloser: body}
	s.Body = dec
	s.Timing = func(whole bool) page.Timing {
		if !whole {
			// A load given up has a status of 0 and none of its body.
			t := f.clock.done(f, resp, 0, 0)
			t.Status = 0
			return t
		}
		return f.clock.done(f, resp, raw.n, dec.n)
	}
	return s, nil
}

type countedCloser struct {
	io.ReadCloser
	n int
}

func (c *countedCloser) Read(p []byte) (int, error) {
	n, err := c.ReadCloser.Read(p)
	c.n += n
	return n, err
}

// decoding is resp's body, undoing the content codings it names as it is
// read: gzip and deflate as they come, brotli and zstd once all is there.
func (n *network) decoding(resp *http.Response) (io.ReadCloser, error) {
	var body io.Reader = resp.Body
	codings := headerTokens(resp.Header.Values("Content-Encoding"))
	for i := len(codings) - 1; i >= 0; i-- {
		var err error
		switch codings[i] {
		case "gzip", "x-gzip":
			body, err = gzip.NewReader(body)
		case "deflate":
			// Deflate is zlib's format, though some servers send it raw.
			b := bufio.NewReader(body)
			if h, perr := b.Peek(2); perr == nil && h[0]&0x0f == 8 && (uint(h[0])<<8|uint(h[1]))%31 == 0 {
				body, err = zlib.NewReader(b)
			} else {
				body = flate.NewReader(b)
			}
		case "br", "zstd":
			var all []byte
			if all, err = io.ReadAll(capRead(body, n.maxBody)); err == nil {
				if codings[i] == "br" {
					all, err = brotli.DecodeAll(all, n.maxBody)
				} else {
					all, err = zstd.DecodeAll(all, n.maxBody, zstdWindow)
				}
			}
			body = bytes.NewReader(all)
		case "identity":
		default:
			err = errors.New("unknown content coding")
		}
		if err != nil {
			return nil, err
		}
	}
	return struct {
		io.Reader
		io.Closer
	}{capRead(body, n.maxBody), resp.Body}, nil
}

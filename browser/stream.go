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
	"net/url"

	"github.com/samyfodil/avrid/brotli"
	"github.com/samyfodil/avrid/js"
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
	req, _, err := n.request(f, p)
	if err != nil {
		return nil, err
	}
	resp, err := n.streams.Do(req.WithContext(context.WithValue(ctx, requestKey{}, f)))
	if err != nil {
		return nil, err
	}
	n.takeCookies(f, resp)
	body, err := n.decoding(resp)
	if err != nil {
		resp.Body.Close()
		return nil, err
	}
	return &js.Stream{Status: resp.StatusCode, Header: resp.Header, URL: resp.Request.URL.String(), Body: body}, nil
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
			if all, err = io.ReadAll(io.LimitReader(body, int64(n.maxDecoded))); err == nil {
				if codings[i] == "br" {
					all, err = brotli.DecodeAll(all, n.maxDecoded)
				} else {
					all, err = zstd.DecodeAll(all, n.maxDecoded, zstdWindow)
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
	}{io.LimitReader(body, int64(n.maxDecoded)), resp.Body}, nil
}

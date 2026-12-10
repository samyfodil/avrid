package websocket

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// A Handshake is the opening handshake a client sends.
type Handshake struct {
	// URL is the WebSocket's, ws: or wss:.
	URL *url.URL
	// Header is the lines after the request line, in order, which name
	// Key as the Sec-WebSocket-Key and Protocols, if any, as the
	// Sec-WebSocket-Protocol.
	Header    [][2]string
	Key       string
	Protocols []string
	// TLS is how a wss: WebSocket's connection is secured; nil for the
	// defaults.
	TLS *tls.Config
	// Dial, if set, connects to the server's address, host:port, in place
	// of a direct TCP connection: through a proxy.
	Dial func(ctx context.Context, addr string) (net.Conn, error)
}

// Dial sends h and is the WebSocket it opens, until ctx is done, and the
// server's answer, which it may give though it failed.
func Dial(ctx context.Context, h *Handshake) (*Conn, *http.Response, error) {
	secure := h.URL.Scheme == "wss"
	port := h.URL.Port()
	if port == "" {
		port = "80"
		if secure {
			port = "443"
		}
	}
	addr := net.JoinHostPort(h.URL.Hostname(), port)
	var conn net.Conn
	var err error
	if h.Dial != nil {
		conn, err = h.Dial(ctx, addr)
	} else {
		var d net.Dialer
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	c, resp, err := handshake(conn, h, secure)
	if !stop() && err == nil {
		err = ctx.Err()
	}
	if err != nil {
		conn.Close()
		return nil, resp, err
	}
	return c, resp, nil
}

func handshake(conn net.Conn, h *Handshake, secure bool) (*Conn, *http.Response, error) {
	if secure {
		cfg := &tls.Config{}
		if h.TLS != nil {
			cfg = h.TLS.Clone()
		}
		if cfg.ServerName == "" {
			cfg.ServerName = h.URL.Hostname()
		}
		cfg.NextProtos = []string{"http/1.1"}
		tc := tls.Client(conn, cfg)
		if err := tc.Handshake(); err != nil {
			return nil, nil, err
		}
		conn = tc
	}
	var b strings.Builder
	b.WriteString("GET " + h.URL.RequestURI() + " HTTP/1.1\r\n")
	for _, kv := range h.Header {
		b.WriteString(kv[0] + ": " + kv[1] + "\r\n")
	}
	b.WriteString("\r\n")
	if _, err := io.WriteString(conn, b.String()); err != nil {
		return nil, nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet, URL: h.URL})
	if err != nil {
		return nil, nil, err
	}
	c, err := Client(conn, br, resp, h.Key, h.Protocols)
	return c, resp, err
}

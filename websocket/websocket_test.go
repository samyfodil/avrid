package websocket

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// dial opens a WebSocket to the server at addr, path, as a client asking
// for protocols and, if deflate, permessage-deflate.
func dial(t *testing.T, addr, path string, protocols []string, deflate bool) (*Conn, error) {
	t.Helper()
	key := NewKey()
	h := [][2]string{{"Host", addr}, {"Connection", "Upgrade"}, {"Upgrade", "websocket"}, {"Sec-WebSocket-Version", "13"}, {"Sec-WebSocket-Key", key}}
	if deflate {
		h = append(h, [2]string{"Sec-WebSocket-Extensions", Extensions})
	}
	if len(protocols) > 0 {
		h = append(h, [2]string{"Sec-WebSocket-Protocol", strings.Join(protocols, ", ")})
	}
	c, _, err := Dial(context.Background(), &Handshake{URL: &url.URL{Scheme: "ws", Host: addr, Path: path}, Header: h, Key: key, Protocols: protocols})
	return c, err
}

// server serves WebSockets that run fn, choosing the protocol "chat".
func server(t *testing.T, deflate bool, fn func(*Conn, *http.Request)) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Server(w, r, func(p string) bool { return p == "chat" }, deflate)
		if err != nil {
			return
		}
		defer c.Close()
		fn(c, r)
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

// echo sends back each message, until the WebSocket closes.
func echo(c *Conn, _ *http.Request) {
	for {
		op, b, err := c.ReadMessage()
		if err != nil {
			return
		}
		c.WriteMessage(op, b)
	}
}

func closeOf(err error) string {
	var e *CloseError
	if !errors.As(err, &e) {
		return fmt.Sprint("not closed: ", err)
	}
	s := fmt.Sprintf("%d %q %v", e.Code, e.Reason, e.Clean)
	if e.Failed {
		s += " failed"
	}
	return s
}

// TestEcho checks messages both ways, compressed and not, the window a
// compressed message refers back into, and a clean close.
func TestEcho(t *testing.T) {
	for _, deflate := range []bool{false, true} {
		addr := server(t, deflate, echo)
		c, err := dial(t, addr, "/", []string{"other", "chat"}, true)
		if err != nil {
			t.Fatal(err)
		}
		want := "permessage-deflate"
		if !deflate {
			want = ""
		}
		if c.Protocol != "chat" || c.Extensions != want {
			t.Errorf("deflate %v: protocol %q, extensions %q", deflate, c.Protocol, c.Extensions)
		}
		big := strings.Repeat("the same words again and again ", 4000)
		for i, m := range []struct {
			op int
			b  string
		}{{Text, "hello"}, {Binary, "\x00\x01\xff"}, {Text, ""}, {Text, big}, {Text, big}, {Text, "é€😀"}} {
			if err := c.WriteMessage(m.op, []byte(m.b)); err != nil {
				t.Fatal(err)
			}
			op, b, err := c.ReadMessage()
			if err != nil || op != m.op || string(b) != m.b {
				t.Errorf("deflate %v: message %d came back %d %d bytes, %v", deflate, i, op, len(b), err)
			}
		}
		c.WriteClose(CloseNormal, "bye")
		_, _, err = c.ReadMessage()
		if got := closeOf(err); got != `1000 "" true` {
			t.Errorf("deflate %v: closed %s", deflate, got)
		}
	}
}

// raw sends a short frame of a server, final or not.
func raw(c *Conn, fin bool, op int, data string) {
	b0 := byte(op)
	if fin {
		b0 |= 0x80
	}
	c.conn.Write(append([]byte{b0, byte(len(data))}, data...))
}

// TestServerFrames checks what a client makes of the frames a server
// sends: fragments, pings among them, closing frames with and without a
// status, and frames it fails the connection for.
func TestServerFrames(t *testing.T) {
	for _, tc := range []struct {
		name   string
		send   func(c *Conn)
		want   []string
		closed string
	}{
		{"fragments", func(c *Conn) {
			raw(c, false, Text, "he")
			raw(c, true, ping, "p")
			raw(c, false, 0, "ll")
			raw(c, true, 0, "o")
			c.WriteClose(4000, "done")
		}, []string{"1 hello"}, `4000 "done" true`},
		{"no status", func(c *Conn) { c.WriteClose(CloseNoStatus, "") }, nil, `1005 "" true`},
		{"dropped", func(c *Conn) { c.writeFrame(Text, false, []byte("x")) }, []string{"1 x"}, `1006 "" false`},
		{"bad utf-8", func(c *Conn) { c.writeFrame(Text, false, []byte{0xff}) }, nil, `1006 "" false failed`},
		{"masked", func(c *Conn) {
			c.client = true
			c.writeFrame(Text, false, []byte("x"))
		}, nil, `1006 "" false failed`},
		{"reserved bit", func(c *Conn) { c.writeFrame(Text, true, []byte("x")) }, nil, `1006 "" false failed`},
		{"bad code", func(c *Conn) { c.conn.Write([]byte{0x88, 2, 0x03, 0xed}) }, nil, `1006 "" false failed`},
	} {
		addr := server(t, false, func(c *Conn, _ *http.Request) {
			tc.send(c)
			if tc.name != "dropped" {
				c.ReadMessage()
			}
		})
		c, err := dial(t, addr, "/", nil, false)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for {
			op, b, err := c.ReadMessage()
			if err != nil {
				if s := closeOf(err); s != tc.closed {
					t.Errorf("%s: closed %s, want %s", tc.name, s, tc.closed)
				}
				break
			}
			got = append(got, fmt.Sprintf("%d %s", op, b))
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestHandshake checks the answers to a handshake a client refuses.
func TestHandshake(t *testing.T) {
	for _, tc := range []struct {
		name      string
		h         func(http.Header, string)
		status    int
		protocols []string
		want      string
	}{
		{"not upgraded", nil, 200, nil, "Unexpected response code: 200"},
		{"wrong accept", func(h http.Header, key string) { h.Set("Sec-WebSocket-Accept", "x") }, 101, nil, "Incorrect 'Sec-WebSocket-Accept' header value"},
		{"no protocol", nil, 101, []string{"a"}, "Sent non-empty 'Sec-WebSocket-Protocol' header but no response was received"},
		{"other protocol", func(h http.Header, _ string) { h.Set("Sec-WebSocket-Protocol", "b") }, 101, []string{"a"},
			"'Sec-WebSocket-Protocol' header value 'b' in response does not match any of sent values"},
		{"other extension", func(h http.Header, _ string) { h.Set("Sec-WebSocket-Extensions", "x-other") }, 101, nil,
			"'Sec-WebSocket-Extensions' header value is rejected by the parser: x-other"},
		{"bad window", func(h http.Header, _ string) {
			h.Set("Sec-WebSocket-Extensions", "permessage-deflate; server_max_window_bits=16")
		}, 101, nil, "Error in permessage-deflate: Received invalid server_max_window_bits parameter"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.Header.Get("Sec-WebSocket-Key")
			if tc.status == 101 {
				w.Header().Set("Upgrade", "websocket")
				w.Header().Set("Connection", "Upgrade")
				w.Header().Set("Sec-WebSocket-Accept", AcceptKey(key))
			}
			if tc.h != nil {
				tc.h(w.Header(), key)
			}
			w.WriteHeader(tc.status)
		}))
		_, err := dial(t, strings.TrimPrefix(srv.URL, "http://"), "/", tc.protocols, true)
		if want := "Error during WebSocket handshake: " + tc.want; err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %s", tc.name, err, want)
		}
		srv.Close()
	}
}

// TestDeflateWindow checks a client's messages compressed against the
// window of those before them, and a server that asks for none.
func TestDeflateWindow(t *testing.T) {
	var sizes []int
	var got [][]byte
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		c, err := Server(w, r, nil, true)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			f, err := c.readFrame()
			if err != nil || f.op == close_ {
				return
			}
			sizes = append(sizes, len(f.data))
			b, err := c.inflate(f.data)
			if err != nil {
				t.Error(err)
			}
			got = append(got, b)
		}
	}))
	defer srv.Close()
	c, err := dial(t, strings.TrimPrefix(srv.URL, "http://"), "/", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	var sent [][]byte
	m := bytes.Repeat([]byte("abcdefghijklmnopqrstuvwxyz0123456789"), 50)
	for range 2 {
		m = append(m[:0:0], m...)
		m[0]++
		sent = append(sent, m)
		c.WriteMessage(Binary, m)
	}
	c.WriteClose(CloseNormal, "")
	c.ReadMessage()
	<-done
	if len(sizes) != 2 || sizes[1] > sizes[0]/2 {
		t.Errorf("compressed sizes %v: the second should refer back to the first", sizes)
	}
	for i := range got {
		if !bytes.Equal(got[i], sent[i]) {
			t.Errorf("message %d inflated to %d bytes, not what was sent", i, len(got[i]))
		}
	}
}

// TestLingering checks a client that closes a connection the server
// keeps open after the closing handshake, abnormally, as Chrome does.
func TestLingering(t *testing.T) {
	addr := server(t, false, func(c *Conn, _ *http.Request) {
		c.WriteClose(4000, "bye")
		time.Sleep(3 * time.Second)
	})
	c, err := dial(t, addr, "/", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	closing := false
	c.Closing = func() { closing = true }
	start := time.Now()
	_, _, err = c.ReadMessage()
	if got := closeOf(err); got != `1006 "" false` || !closing || time.Since(start) < closeWait {
		t.Errorf("closed %s after %v, closing %v", got, time.Since(start), closing)
	}
}

// Package websocket speaks the WebSocket protocol of RFC 6455, with the
// permessage-deflate extension of RFC 7692, as Chrome speaks it: the keys
// and checks of a client's handshake and a server's, and the frames of
// the messages each end sends, which the browser's sockets and its tests'
// servers use.
package websocket

import (
	"bufio"
	"bytes"
	"compress/flate"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Extensions is the Sec-WebSocket-Extensions a client asks for, Chrome's.
const Extensions = "permessage-deflate; client_max_window_bits"

// The opcodes of the frames of messages.
const (
	Text   = 1
	Binary = 2
	close_ = 8
	ping   = 9
	pong   = 10
)

// The status codes of closing frames that mean something to an end.
const (
	CloseNormal   = 1000
	CloseProtocol = 1002
	CloseNoStatus = 1005
	CloseAbnormal = 1006
	CloseBadData  = 1007
	CloseTooBig   = 1009
	CloseInternal = 1011
	maxControl    = 125
	// closeWait is how long a client waits for the server to close the
	// connection once both closing frames went, and closeTimeout for the
	// server's closing frame once its own went, as Chrome waits.
	closeWait    = 2 * time.Second
	closeTimeout = 60 * time.Second
	maxMessage   = 1 << 30
	// deflateTail ends each compressed message, which leaves it off;
	// deflateFinal, an empty final block, ends what is decompressed.
	deflateTail  = "\x00\x00\xff\xff"
	deflateFinal = "\x01\x00\x00\xff\xff"
)

// NewKey is a Sec-WebSocket-Key, 16 random bytes in base64.
func NewKey() string {
	var b [16]byte
	rand.Read(b[:])
	return base64.StdEncoding.EncodeToString(b[:])
}

// AcceptKey is the Sec-WebSocket-Accept that answers key.
func AcceptKey(key string) string {
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(h[:])
}

// A HandshakeError is why a server's answer to a handshake does not open
// a WebSocket, as Chrome words it.
type HandshakeError string

func (e HandshakeError) Error() string { return "Error during WebSocket handshake: " + string(e) }

// A CloseError is how a WebSocket closed: the status and reason of the
// closing frame the other end sent, CloseNoStatus with none, or
// CloseAbnormal if it ended without the closing handshake; Clean if it
// ended with it, Failed if this end failed it for an error.
type CloseError struct {
	Code   int
	Reason string
	Clean  bool
	Failed bool
}

func (e *CloseError) Error() string { return fmt.Sprintf("websocket: closed %d %q", e.Code, e.Reason) }

// tokens is the comma-separated tokens of header k in h, lower case.
func tokens(h http.Header, k string) []string {
	var out []string
	for _, v := range h.Values(k) {
		for _, t := range strings.Split(v, ",") {
			if t = strings.TrimSpace(t); t != "" {
				out = append(out, strings.ToLower(t))
			}
		}
	}
	return out
}

// deflate is what permessage-deflate an end has agreed to: whether its
// compressor and decompressor keep their windows from one message to the
// next, and whether it may compress at all, which a window smaller than
// flate's it cannot keep to.
type deflate struct {
	compress, keepOut, keepIn bool
}

// parseDeflate reads the permessage-deflate parameters a server agreed
// to, as a client that asked for Extensions, or reports them wrong.
func parseDeflate(params []string) (deflate, error) {
	d := deflate{compress: true, keepOut: true, keepIn: true}
	seen := map[string]bool{}
	for _, p := range params {
		k, v, hasV := strings.Cut(strings.TrimSpace(p), "=")
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.Trim(strings.TrimSpace(v), `"`)
		if seen[k] {
			return d, HandshakeError("'Sec-WebSocket-Extensions' header value is rejected by the parser: " + strings.Join(params, ";"))
		}
		seen[k] = true
		switch k {
		case "server_no_context_takeover", "client_no_context_takeover":
			if hasV {
				return d, HandshakeError("Error in permessage-deflate: Received an unexpected value for parameter " + k)
			}
			if k == "server_no_context_takeover" {
				d.keepIn = false
			} else {
				d.keepOut = false
			}
		case "server_max_window_bits", "client_max_window_bits":
			n, err := strconv.Atoi(v)
			if !hasV || err != nil || n < 8 || n > 15 || strconv.Itoa(n) != v {
				return d, HandshakeError("Error in permessage-deflate: Received invalid " + k + " parameter")
			}
			if k == "client_max_window_bits" && n < 15 {
				d.compress = false
			}
		default:
			return d, HandshakeError("Error in permessage-deflate: Received an unexpected permessage-deflate extension parameter")
		}
	}
	return d, nil
}

// Client checks resp, a server's answer to a client's handshake with key,
// asking for protocols and Extensions, and is the WebSocket it opens on
// conn, read through br, which holds what came after the answer.
func Client(conn net.Conn, br *bufio.Reader, resp *http.Response, key string, protocols []string) (*Conn, error) {
	if resp.StatusCode != http.StatusSwitchingProtocols {
		return nil, HandshakeError(fmt.Sprintf("Unexpected response code: %d", resp.StatusCode))
	}
	if !strings.EqualFold(strings.TrimSpace(resp.Header.Get("Upgrade")), "websocket") {
		return nil, HandshakeError("'Upgrade' header value is not 'WebSocket': " + resp.Header.Get("Upgrade"))
	}
	upgrade := false
	for _, t := range tokens(resp.Header, "Connection") {
		upgrade = upgrade || t == "upgrade"
	}
	if !upgrade {
		return nil, HandshakeError("'Connection' header value must contain 'Upgrade'")
	}
	if got := resp.Header.Get("Sec-WebSocket-Accept"); got != AcceptKey(key) {
		if got == "" {
			return nil, HandshakeError("'Sec-WebSocket-Accept' header is missing")
		}
		return nil, HandshakeError("Incorrect 'Sec-WebSocket-Accept' header value")
	}
	c := &Conn{conn: conn, br: br, client: true}
	if ps := resp.Header.Values("Sec-WebSocket-Protocol"); len(ps) > 0 {
		if len(ps) > 1 || !containsString(protocols, ps[0]) {
			return nil, HandshakeError("'Sec-WebSocket-Protocol' header value '" + strings.Join(ps, ", ") + "' in response does not match any of sent values")
		}
		c.Protocol = ps[0]
	} else if len(protocols) > 0 {
		return nil, HandshakeError("Sent non-empty 'Sec-WebSocket-Protocol' header but no response was received")
	}
	if exts := resp.Header.Values("Sec-WebSocket-Extensions"); len(exts) > 0 {
		all := strings.Join(exts, ", ")
		parts := strings.Split(all, ";")
		if len(exts) > 1 || strings.Contains(all, ",") || strings.TrimSpace(strings.ToLower(parts[0])) != "permessage-deflate" {
			return nil, HandshakeError("'Sec-WebSocket-Extensions' header value is rejected by the parser: " + all)
		}
		d, err := parseDeflate(parts[1:])
		if err != nil {
			return nil, err
		}
		c.deflate, c.Extensions = &d, canonicalExtensions(parts)
	}
	return c, nil
}

func containsString(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// canonicalExtensions is the extensions a server agreed to as Chrome
// shows them to scripts: its parameters joined by "; ".
func canonicalExtensions(parts []string) string {
	out := make([]string, len(parts))
	for i, p := range parts {
		k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
		out[i] = strings.TrimSpace(k)
		if ok {
			out[i] += "=" + strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return strings.Join(out, "; ")
}

// Server answers r, a client's handshake, through w, which must be able
// to hijack its connection, choosing the first of the protocols it asks
// for that choose takes, if any, and permessage-deflate if compress and
// it asks for it: the WebSocket it opens.
func Server(w http.ResponseWriter, r *http.Request, choose func(string) bool, compress bool) (*Conn, error) {
	upgrade := false
	for _, t := range tokens(r.Header, "Connection") {
		upgrade = upgrade || t == "upgrade"
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if !upgrade || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || key == "" || r.Header.Get("Sec-WebSocket-Version") != "13" {
		http.Error(w, "not a WebSocket handshake", http.StatusBadRequest)
		return nil, errors.New("websocket: not a handshake")
	}
	h := w.Header()
	h.Set("Upgrade", "websocket")
	h.Set("Connection", "Upgrade")
	h.Set("Sec-WebSocket-Accept", AcceptKey(key))
	c := &Conn{}
	for _, p := range tokens(r.Header, "Sec-WebSocket-Protocol") {
		if choose != nil && choose(p) {
			h.Set("Sec-WebSocket-Protocol", p)
			c.Protocol = p
			break
		}
	}
	if compress {
		for _, e := range r.Header.Values("Sec-WebSocket-Extensions") {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(e)), "permessage-deflate") {
				h.Set("Sec-WebSocket-Extensions", "permessage-deflate")
				c.deflate = &deflate{compress: true, keepOut: true, keepIn: true}
				c.Extensions = "permessage-deflate"
				break
			}
		}
	}
	w.WriteHeader(http.StatusSwitchingProtocols)
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return nil, err
	}
	if err := rw.Flush(); err != nil {
		conn.Close()
		return nil, err
	}
	c.conn, c.br = conn, rw.Reader
	return c, nil
}

// A Conn is an open WebSocket. One goroutine may read its messages while
// others write theirs.
type Conn struct {
	// Protocol and Extensions are the subprotocol and extensions the
	// server chose.
	Protocol, Extensions string
	// Closing, if set, is called as a client takes the server's closing
	// frame, before it waits for the server to close the connection.
	Closing func()

	conn    net.Conn
	br      *bufio.Reader
	client  bool
	deflate *deflate

	// The reader's state: the message being read, the decompressor and
	// the window it keeps.
	inflater io.ReadCloser
	window   []byte

	wmu sync.Mutex
	// The writer's: the compressor and where it writes.
	compressor *flate.Writer
	out        bytes.Buffer
	closeSent  bool
}

// NetConn is the connection c runs on.
func (c *Conn) NetConn() net.Conn { return c.conn }

// frame is one frame as read.
type frame struct {
	fin, rsv1 bool
	op        int
	data      []byte
}

// fail is a protocol error the reading end fails the connection for,
// with the status it closes with.
type fail struct {
	code int
	msg  string
}

func (f *fail) Error() string { return "websocket: " + f.msg }

func (c *Conn) readFrame() (frame, error) {
	var h [2]byte
	if _, err := io.ReadFull(c.br, h[:]); err != nil {
		return frame{}, err
	}
	f := frame{fin: h[0]&0x80 != 0, rsv1: h[0]&0x40 != 0, op: int(h[0] & 0x0f)}
	if h[0]&0x30 != 0 {
		return f, &fail{CloseProtocol, "One or more reserved bits are on: reserved2 = 1, reserved3 = 1"}
	}
	masked := h[1]&0x80 != 0
	if masked == c.client {
		if c.client {
			return f, &fail{CloseProtocol, "A server must not mask any frames that it sends to the client."}
		}
		return f, &fail{CloseProtocol, "A client must mask the frames it sends."}
	}
	n := uint64(h[1] & 0x7f)
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(c.br, b[:]); err != nil {
			return f, err
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(c.br, b[:]); err != nil {
			return f, err
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if f.op >= close_ && (n > maxControl || !f.fin) {
		return f, &fail{CloseProtocol, "Received fragmented control frame or one too long."}
	}
	if n > maxMessage {
		return f, &fail{CloseTooBig, "WebSocket frame length too large"}
	}
	var key [4]byte
	if masked {
		if _, err := io.ReadFull(c.br, key[:]); err != nil {
			return f, err
		}
	}
	f.data = make([]byte, n)
	if _, err := io.ReadFull(c.br, f.data); err != nil {
		return f, err
	}
	if masked {
		mask(f.data, key)
	}
	return f, nil
}

func mask(b []byte, key [4]byte) {
	for i := range b {
		b[i] ^= key[i&3]
	}
}

// ReadMessage is the next message the other end sends, Text or Binary,
// answering its pings and its closing frame on the way. Once the
// WebSocket closes it gives a *CloseError.
func (c *Conn) ReadMessage() (op int, data []byte, err error) {
	var msg []byte
	compressed := false
	op = 0
	for {
		f, err := c.readFrame()
		if err != nil {
			return 0, nil, c.failed(err)
		}
		switch f.op {
		case ping:
			c.writeControl(pong, f.data)
			continue
		case pong:
			continue
		case close_:
			return 0, nil, c.closing(f.data)
		case 0:
			if op == 0 {
				return 0, nil, c.failed(&fail{CloseProtocol, "Received unexpected continuation frame."})
			}
			if f.rsv1 {
				return 0, nil, c.failed(&fail{CloseProtocol, "One or more reserved bits are on: reserved1 = 1"})
			}
		case Text, Binary:
			if op != 0 {
				return 0, nil, c.failed(&fail{CloseProtocol, "Received start of new message but previous message is unfinished."})
			}
			op = f.op
			if f.rsv1 && c.deflate == nil {
				return 0, nil, c.failed(&fail{CloseProtocol, "One or more reserved bits are on: reserved1 = 1"})
			}
			compressed = f.rsv1
		default:
			return 0, nil, c.failed(&fail{CloseProtocol, fmt.Sprintf("Unrecognized frame opcode: %d", f.op)})
		}
		if len(msg)+len(f.data) > maxMessage {
			return 0, nil, c.failed(&fail{CloseTooBig, "Message too big"})
		}
		msg = append(msg, f.data...)
		if !f.fin {
			continue
		}
		if compressed {
			if msg, err = c.inflate(msg); err != nil {
				return 0, nil, c.failed(&fail{CloseProtocol, "Failed to decompress a message."})
			}
		} else if c.deflate != nil && c.deflate.keepIn {
			c.keep(msg)
		}
		if op == Text && !utf8.Valid(msg) {
			return 0, nil, c.failed(&fail{CloseBadData, "Could not decode a text frame as UTF-8."})
		}
		return op, msg, nil
	}
}

// keep adds b to the window of what the other end sent, which its next
// compressed message may refer back into.
func (c *Conn) keep(b []byte) {
	c.window = append(c.window, b...)
	if n := len(c.window) - 32<<10; n > 0 {
		c.window = append(c.window[:0], c.window[n:]...)
	}
}

func (c *Conn) inflate(b []byte) ([]byte, error) {
	in := io.MultiReader(bytes.NewReader(b), strings.NewReader(deflateTail+deflateFinal))
	var dict []byte
	if c.deflate.keepIn {
		dict = c.window
	}
	if c.inflater == nil {
		c.inflater = flate.NewReaderDict(in, dict)
	} else if err := c.inflater.(flate.Resetter).Reset(in, dict); err != nil {
		return nil, err
	}
	out, err := io.ReadAll(io.LimitReader(c.inflater, maxMessage+1))
	if err != nil {
		return nil, err
	}
	if len(out) > maxMessage {
		return nil, errors.New("websocket: message too big")
	}
	if c.deflate.keepIn {
		c.keep(out)
	}
	return out, nil
}

// failed fails the connection for err: a protocol error closes it with
// its status, any other has ended it.
func (c *Conn) failed(err error) error {
	var f *fail
	failed := errors.As(err, &f)
	if failed {
		c.WriteClose(f.code, "")
	}
	c.conn.Close()
	return &CloseError{Code: CloseAbnormal, Failed: failed}
}

// closing answers the closing frame the other end sent, with data, and
// is how the WebSocket closed.
func (c *Conn) closing(data []byte) error {
	e := &CloseError{Code: CloseNoStatus, Clean: true}
	if len(data) == 1 {
		return c.failed(&fail{CloseProtocol, "Received a broken close frame containing an invalid size body."})
	}
	if len(data) >= 2 {
		e.Code = int(binary.BigEndian.Uint16(data))
		if !validCode(e.Code) {
			return c.failed(&fail{CloseProtocol, "Received a broken close frame containing an invalid close code."})
		}
		if !utf8.Valid(data[2:]) {
			return c.failed(&fail{CloseProtocol, "Received a broken close frame containing invalid UTF-8."})
		}
		e.Reason = string(data[2:])
	}
	c.wmu.Lock()
	sent := c.closeSent
	c.wmu.Unlock()
	if !sent {
		// A client's answer echoes the status and reason, as Chrome's
		// WebSocketChannel::RespondToClosingHandshake does; a server's
		// only the status.
		reason := ""
		if c.client {
			reason = e.Reason
		}
		c.WriteClose(e.Code, reason)
	}
	if !c.client {
		c.conn.Close()
		return e
	}
	if c.Closing != nil {
		c.Closing()
	}
	// The server closes the connection first; a client waits a while for
	// it to, and if it does not, closes it as Chrome does, abnormally.
	c.conn.SetReadDeadline(time.Now().Add(closeWait))
	_, err := io.Copy(io.Discard, c.br)
	c.conn.Close()
	if err != nil {
		return &CloseError{Code: CloseAbnormal}
	}
	return e
}

// validCode reports whether code may be a closing frame's status.
func validCode(code int) bool {
	switch {
	case code >= 3000 && code <= 4999:
		return true
	case code < 1000 || code > 1014:
		return false
	}
	return code != 1004 && code != 1005 && code != 1006
}

// WriteMessage sends data as a message of op, Text or Binary, compressed
// if the WebSocket agreed to permessage-deflate.
func (c *Conn) WriteMessage(op int, data []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.closeSent {
		return errors.New("websocket: closing")
	}
	rsv1 := false
	if d := c.deflate; d != nil && d.compress && len(data) > 0 {
		c.out.Reset()
		if c.compressor == nil {
			c.compressor, _ = flate.NewWriter(&c.out, flate.DefaultCompression)
		} else if !d.keepOut {
			c.compressor.Reset(&c.out)
		}
		c.compressor.Write(data)
		c.compressor.Flush()
		data = bytes.TrimSuffix(c.out.Bytes(), []byte(deflateTail))
		rsv1 = true
	}
	return c.writeFrame(op, rsv1, data)
}

// WriteClose sends the closing frame of status code with reason, one
// with no status for CloseNoStatus, unless one went already. A client
// then waits for the server's closing frame no longer than Chrome does.
func (c *Conn) WriteClose(code int, reason string) error {
	var b []byte
	if code != CloseNoStatus {
		b = append(binary.BigEndian.AppendUint16(nil, uint16(code)), reason...)
	}
	if c.client {
		c.conn.SetReadDeadline(time.Now().Add(closeTimeout))
	}
	return c.writeControl(close_, b)
}

func (c *Conn) writeControl(op int, data []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.closeSent {
		return nil
	}
	if op == close_ {
		c.closeSent = true
	}
	return c.writeFrame(op, false, data)
}

// writeFrame sends data as one frame, masked if from a client; the
// writer's lock is held.
func (c *Conn) writeFrame(op int, rsv1 bool, data []byte) error {
	h := make([]byte, 0, 14+len(data))
	b0 := byte(0x80 | op)
	if rsv1 {
		b0 |= 0x40
	}
	h = append(h, b0)
	var m byte
	if c.client {
		m = 0x80
	}
	switch n := len(data); {
	case n < 126:
		h = append(h, m|byte(n))
	case n <= 0xffff:
		h = append(h, m|126)
		h = binary.BigEndian.AppendUint16(h, uint16(n))
	default:
		h = append(h, m|127)
		h = binary.BigEndian.AppendUint64(h, uint64(n))
	}
	start := len(h)
	if c.client {
		var key [4]byte
		rand.Read(key[:])
		h = append(h, key[:]...)
		start = len(h)
		h = append(h, data...)
		mask(h[start:], key)
	} else {
		h = append(h, data...)
	}
	_, err := c.conn.Write(h)
	return err
}

// Close ends the connection at once.
func (c *Conn) Close() error { return c.conn.Close() }

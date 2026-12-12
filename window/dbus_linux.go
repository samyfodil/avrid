package window

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A dbusConn is a connection to the session's D-Bus bus, the little of
// the protocol the tray needs: calls, their replies, and signals, the
// values as dbusEncode and dbusDecode have them.
type dbusConn struct {
	conn net.Conn
	r    *bufio.Reader
	// name is the connection's unique name on the bus.
	name string

	wmu    sync.Mutex
	serial uint32

	mu      sync.Mutex
	replies map[uint32]chan *dbusMsg
	closed  bool
	// jobs are the calls and signals to the connection, which a goroutine
	// of its own has handle take in turn.
	jobs   chan *dbusMsg
	handle func(*dbusMsg)
}

// A dbusMsg is a message: a method call (1), its return (2) or error
// (3), or a signal (4).
type dbusMsg struct {
	typ, flags                                      byte
	serial, replyTo                                 uint32
	path, iface, member, errName, dest, sender, sig string
	body                                            []any
}

// A dbusVariant is a value of type v: its signature and value.
type dbusVariant struct {
	sig string
	v   any
}

// A dbusPath is a value of type o.
type dbusPath string

const (
	busName  = "org.freedesktop.DBus"
	busPath  = "/org/freedesktop/DBus"
	busIface = "org.freedesktop.DBus"
)

// dialSessionBus connects to the session's bus, as
// DBUS_SESSION_BUS_ADDRESS has it, and has handle take the calls and
// signals that come.
func dialSessionBus(handle func(*dbusMsg)) (*dbusConn, error) {
	addrs := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if addrs == "" {
		if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
			addrs = "unix:path=" + dir + "/bus"
		}
	}
	var conn net.Conn
	err := errors.New("window: no D-Bus session bus")
	for _, addr := range strings.Split(addrs, ";") {
		kind, params, ok := strings.Cut(addr, ":")
		if !ok || kind != "unix" {
			continue
		}
		for _, p := range strings.Split(params, ",") {
			k, v, _ := strings.Cut(p, "=")
			switch k {
			case "path":
				conn, err = net.DialTimeout("unix", unescapeBusAddr(v), 5*time.Second)
			case "abstract":
				conn, err = net.DialTimeout("unix", "@"+unescapeBusAddr(v), 5*time.Second)
			}
			if conn != nil {
				break
			}
		}
		if conn != nil {
			break
		}
	}
	if conn == nil {
		return nil, err
	}
	c := &dbusConn{conn: conn, r: bufio.NewReader(conn), replies: map[uint32]chan *dbusMsg{},
		jobs: make(chan *dbusMsg, 64), handle: handle}
	if err := c.auth(); err != nil {
		conn.Close()
		return nil, err
	}
	go c.read()
	go c.work()
	r, err := c.call(busName, busPath, busIface, "Hello", "")
	if err != nil {
		c.close()
		return nil, err
	}
	c.name, _ = r.body[0].(string)
	return c, nil
}

// unescapeBusAddr undoes the %xx escapes of an address's value.
func unescapeBusAddr(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// auth authenticates as the user the process runs as.
func (c *dbusConn) auth() error {
	c.conn.SetDeadline(time.Now().Add(5 * time.Second))
	defer c.conn.SetDeadline(time.Time{})
	uid := hex.EncodeToString([]byte(strconv.Itoa(os.Getuid())))
	if _, err := io.WriteString(c.conn, "\x00AUTH EXTERNAL "+uid+"\r\n"); err != nil {
		return err
	}
	line, err := c.r.ReadString('\n')
	if err != nil {
		return err
	}
	if !strings.HasPrefix(line, "OK ") {
		return fmt.Errorf("window: D-Bus refused to authenticate: %q", strings.TrimSpace(line))
	}
	_, err = io.WriteString(c.conn, "BEGIN\r\n")
	return err
}

func (c *dbusConn) close() error {
	c.mu.Lock()
	closed := c.closed
	c.closed = true
	c.mu.Unlock()
	if closed {
		return nil
	}
	return c.conn.Close()
}

// read reads the messages that come until the connection closes.
func (c *dbusConn) read() {
	defer func() {
		c.mu.Lock()
		c.closed = true
		for s, ch := range c.replies {
			close(ch)
			delete(c.replies, s)
		}
		c.mu.Unlock()
		close(c.jobs)
		c.conn.Close()
	}()
	for {
		m, err := c.readMsg()
		if err != nil {
			return
		}
		if m == nil {
			continue
		}
		switch m.typ {
		case 2, 3:
			c.mu.Lock()
			ch := c.replies[m.replyTo]
			delete(c.replies, m.replyTo)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		case 1, 4:
			c.jobs <- m
		}
	}
}

func (c *dbusConn) work() {
	for m := range c.jobs {
		if c.handle != nil {
			c.handle(m)
		} else if m.typ == 1 {
			c.replyError(m, "org.freedesktop.DBus.Error.UnknownMethod", "")
		}
	}
}

// call calls a method and waits for its reply.
func (c *dbusConn) call(dest, path, iface, member, sig string, args ...any) (*dbusMsg, error) {
	ch := make(chan *dbusMsg, 1)
	m := &dbusMsg{typ: 1, dest: dest, path: path, iface: iface, member: member, sig: sig, body: args}
	err := c.send(m, func(serial uint32) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.closed {
			return net.ErrClosed
		}
		c.replies[serial] = ch
		return nil
	})
	if err != nil {
		return nil, err
	}
	select {
	case r, ok := <-ch:
		if !ok {
			return nil, net.ErrClosed
		}
		if r.typ == 3 {
			text := ""
			if len(r.body) > 0 {
				text, _ = r.body[0].(string)
			}
			return nil, fmt.Errorf("window: D-Bus %s.%s: %s: %s", iface, member, r.errName, text)
		}
		return r, nil
	case <-time.After(10 * time.Second):
		c.mu.Lock()
		delete(c.replies, m.serial)
		c.mu.Unlock()
		return nil, fmt.Errorf("window: D-Bus %s.%s: no reply", iface, member)
	}
}

// reply returns from the method call to.
func (c *dbusConn) reply(to *dbusMsg, sig string, args ...any) error {
	if to.flags&1 != 0 {
		return nil
	}
	return c.send(&dbusMsg{typ: 2, replyTo: to.serial, dest: to.sender, sig: sig, body: args}, nil)
}

func (c *dbusConn) replyError(to *dbusMsg, name, text string) error {
	if to.flags&1 != 0 {
		return nil
	}
	return c.send(&dbusMsg{typ: 3, replyTo: to.serial, dest: to.sender, errName: name, sig: "s", body: []any{text}}, nil)
}

func (c *dbusConn) signal(path, iface, member, sig string, args ...any) error {
	return c.send(&dbusMsg{typ: 4, path: path, iface: iface, member: member, sig: sig, body: args}, nil)
}

// send writes m, its serial the next, calling sent with it first.
func (c *dbusConn) send(m *dbusMsg, sent func(uint32) error) error {
	body := dbusEnc{}
	if err := body.values(m.sig, m.body); err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.serial++
	m.serial = c.serial
	if sent != nil {
		if err := sent(m.serial); err != nil {
			return err
		}
	}
	e := dbusEnc{b: []byte{'l', m.typ, m.flags, 1}}
	e.u32(uint32(len(body.b)))
	e.u32(m.serial)
	var fields []any
	field := func(code byte, sig string, v any) {
		fields = append(fields, []any{code, dbusVariant{sig, v}})
	}
	if m.path != "" {
		field(1, "o", dbusPath(m.path))
	}
	if m.iface != "" {
		field(2, "s", m.iface)
	}
	if m.member != "" {
		field(3, "s", m.member)
	}
	if m.errName != "" {
		field(4, "s", m.errName)
	}
	if m.replyTo != 0 {
		field(5, "u", m.replyTo)
	}
	if m.dest != "" {
		field(6, "s", m.dest)
	}
	if m.sig != "" {
		field(8, "g", m.sig)
	}
	if err := e.value("a(yv)", fields); err != nil {
		return err
	}
	e.align(8)
	_, err := c.conn.Write(append(e.b, body.b...))
	return err
}

// readMsg reads a message, nil for one it cannot make out.
func (c *dbusConn) readMsg() (*dbusMsg, error) {
	head := make([]byte, 16)
	if _, err := io.ReadFull(c.r, head); err != nil {
		return nil, err
	}
	var order binary.ByteOrder = binary.LittleEndian
	if head[0] == 'B' {
		order = binary.BigEndian
	}
	bodyLen, fieldsLen := order.Uint32(head[4:]), order.Uint32(head[12:])
	if bodyLen > 1<<27 || fieldsLen > 1<<26 {
		return nil, errors.New("window: D-Bus message too long")
	}
	headLen := (16 + int(fieldsLen) + 7) &^ 7
	b := make([]byte, headLen+int(bodyLen))
	copy(b, head)
	if _, err := io.ReadFull(c.r, b[16:]); err != nil {
		return nil, err
	}
	m := &dbusMsg{typ: head[1], flags: head[2], serial: order.Uint32(head[8:])}
	ok := func() (ok bool) {
		defer func() {
			if recover() != nil {
				ok = false
			}
		}()
		d := dbusDec{b: b[:16+int(fieldsLen)], p: 12, order: order}
		fields, _ := d.value("a(yv)").([]any)
		for _, f := range fields {
			f := f.([]any)
			v := f[1].(dbusVariant).v
			switch f[0].(byte) {
			case 1:
				m.path = string(v.(dbusPath))
			case 2:
				m.iface = v.(string)
			case 3:
				m.member = v.(string)
			case 4:
				m.errName = v.(string)
			case 5:
				m.replyTo = v.(uint32)
			case 6:
				m.dest = v.(string)
			case 7:
				m.sender = v.(string)
			case 8:
				m.sig = v.(string)
			}
		}
		d = dbusDec{b: b[headLen:], order: order}
		for rest := m.sig; rest != ""; {
			var t string
			t, rest = dbusNext(rest)
			m.body = append(m.body, d.value(t))
		}
		return true
	}()
	if !ok {
		return nil, nil
	}
	return m, nil
}

// dbusNext splits the first complete type off sig.
func dbusNext(sig string) (string, string) {
	switch sig[0] {
	case 'a':
		t, rest := dbusNext(sig[1:])
		return "a" + t, rest
	case '(', '{':
		depth := 0
		for i := 0; i < len(sig); i++ {
			switch sig[i] {
			case '(', '{':
				depth++
			case ')', '}':
				if depth--; depth == 0 {
					return sig[:i+1], sig[i+1:]
				}
			}
		}
		panic("window: bad D-Bus signature " + sig)
	}
	return sig[:1], sig[1:]
}

// dbusAlign is the alignment of values of type t.
func dbusAlign(t byte) int {
	switch t {
	case 'y', 'g', 'v':
		return 1
	case 'n', 'q':
		return 2
	case 'x', 't', 'd', '(', '{':
		return 8
	}
	return 4
}

// dbusEnc encodes values, little-endian: y as byte, b bool, n int16, q
// uint16, i int32, u uint32, x int64, t uint64, d float64, s and g string,
// o dbusPath, v dbusVariant, ay []byte, other arrays, structs and dict
// entries []any.
type dbusEnc struct{ b []byte }

func (e *dbusEnc) align(n int) {
	for len(e.b)%n != 0 {
		e.b = append(e.b, 0)
	}
}

func (e *dbusEnc) u32(v uint32) {
	e.align(4)
	e.b = binary.LittleEndian.AppendUint32(e.b, v)
}

func (e *dbusEnc) values(sig string, vs []any) error {
	for _, v := range vs {
		if sig == "" {
			return errors.New("window: more D-Bus values than the signature has")
		}
		var t string
		t, sig = dbusNext(sig)
		if err := e.value(t, v); err != nil {
			return err
		}
	}
	return nil
}

func (e *dbusEnc) value(t string, v any) (err error) {
	bad := func() error { return fmt.Errorf("window: D-Bus value %T is not of type %s", v, t) }
	e.align(dbusAlign(t[0]))
	switch t[0] {
	case 'y':
		x, ok := v.(byte)
		if !ok {
			return bad()
		}
		e.b = append(e.b, x)
	case 'b':
		x, ok := v.(bool)
		if !ok {
			return bad()
		}
		n := uint32(0)
		if x {
			n = 1
		}
		e.u32(n)
	case 'n':
		x, ok := v.(int16)
		if !ok {
			return bad()
		}
		e.b = binary.LittleEndian.AppendUint16(e.b, uint16(x))
	case 'q':
		x, ok := v.(uint16)
		if !ok {
			return bad()
		}
		e.b = binary.LittleEndian.AppendUint16(e.b, x)
	case 'i':
		x, ok := v.(int32)
		if !ok {
			return bad()
		}
		e.u32(uint32(x))
	case 'u':
		x, ok := v.(uint32)
		if !ok {
			return bad()
		}
		e.u32(x)
	case 'x':
		x, ok := v.(int64)
		if !ok {
			return bad()
		}
		e.b = binary.LittleEndian.AppendUint64(e.b, uint64(x))
	case 't':
		x, ok := v.(uint64)
		if !ok {
			return bad()
		}
		e.b = binary.LittleEndian.AppendUint64(e.b, x)
	case 'd':
		x, ok := v.(float64)
		if !ok {
			return bad()
		}
		e.b = binary.LittleEndian.AppendUint64(e.b, math.Float64bits(x))
	case 's', 'o':
		var s string
		switch x := v.(type) {
		case string:
			s = x
		case dbusPath:
			s = string(x)
		default:
			return bad()
		}
		e.u32(uint32(len(s)))
		e.b = append(append(e.b, s...), 0)
	case 'g':
		s, ok := v.(string)
		if !ok || len(s) > 255 {
			return bad()
		}
		e.b = append(append(append(e.b, byte(len(s))), s...), 0)
	case 'v':
		x, ok := v.(dbusVariant)
		if !ok {
			return bad()
		}
		if err := e.value("g", x.sig); err != nil {
			return err
		}
		return e.value(x.sig, x.v)
	case 'a':
		e.u32(0)
		at := len(e.b) - 4
		elem := t[1:]
		e.align(dbusAlign(elem[0]))
		start := len(e.b)
		if elem == "y" {
			x, ok := v.([]byte)
			if !ok {
				return bad()
			}
			e.b = append(e.b, x...)
		} else {
			xs, ok := v.([]any)
			if !ok && v != nil {
				return bad()
			}
			for _, x := range xs {
				if err := e.value(elem, x); err != nil {
					return err
				}
			}
		}
		binary.LittleEndian.PutUint32(e.b[at:], uint32(len(e.b)-start))
	case '(', '{':
		xs, ok := v.([]any)
		if !ok {
			return bad()
		}
		return e.values(t[1:len(t)-1], xs)
	default:
		return bad()
	}
	return nil
}

// dbusDec decodes values as dbusEnc encodes them, panicking on ones it
// cannot.
type dbusDec struct {
	b     []byte
	p     int
	order binary.ByteOrder
}

func (d *dbusDec) align(n int) { d.p = (d.p + n - 1) &^ (n - 1) }

func (d *dbusDec) take(n int) []byte {
	if n < 0 || d.p+n > len(d.b) {
		panic("window: short D-Bus message")
	}
	b := d.b[d.p : d.p+n]
	d.p += n
	return b
}

func (d *dbusDec) u32() uint32 {
	d.align(4)
	return d.order.Uint32(d.take(4))
}

func (d *dbusDec) value(t string) any {
	d.align(dbusAlign(t[0]))
	switch t[0] {
	case 'y':
		return d.take(1)[0]
	case 'b':
		return d.u32() != 0
	case 'n':
		return int16(d.order.Uint16(d.take(2)))
	case 'q':
		return d.order.Uint16(d.take(2))
	case 'i':
		return int32(d.u32())
	case 'u':
		return d.u32()
	case 'x':
		return int64(d.order.Uint64(d.take(8)))
	case 't':
		return d.order.Uint64(d.take(8))
	case 'd':
		return math.Float64frombits(d.order.Uint64(d.take(8)))
	case 's', 'o':
		n := int(d.u32())
		s := string(d.take(n + 1)[:n])
		if t[0] == 'o' {
			return dbusPath(s)
		}
		return s
	case 'g':
		n := int(d.take(1)[0])
		return string(d.take(n + 1)[:n])
	case 'v':
		sig := d.value("g").(string)
		return dbusVariant{sig, d.value(sig)}
	case 'a':
		n := int(d.u32())
		elem := t[1:]
		d.align(dbusAlign(elem[0]))
		if elem == "y" {
			return append([]byte(nil), d.take(n)...)
		}
		end := d.p + n
		if n < 0 || end > len(d.b) {
			panic("window: short D-Bus message")
		}
		xs := []any{}
		for d.p < end {
			xs = append(xs, d.value(elem))
		}
		return xs
	case '(', '{':
		var xs []any
		for rest := t[1 : len(t)-1]; rest != ""; {
			var f string
			f, rest = dbusNext(rest)
			xs = append(xs, d.value(f))
		}
		return xs
	}
	panic("window: bad D-Bus type " + t)
}

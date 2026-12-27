package host

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The PulseAudio native protocol (pulsecore/native-common.h, tagstruct.h,
// pstream.c), which PulseAudio and PipeWire's pipewire-pulse serve on a unix
// socket. Chrome speaks it through libpulse; this client speaks it itself,
// without shared memory, as libpulse does over a connection that has none.
const (
	paProtocolVersion = 35
	paVersionMask     = 0x0000ffff
	paCookieLength    = 256
	paDescriptorSize  = 20
	paFrameSizeMax    = 16 << 20
	paTagSizeMax      = 64 << 10
	paInvalidIndex    = 0xffffffff
	paControlChannel  = 0xffffffff
	paDefaultPort     = "4713"
	paReplyTimeout    = 30 * time.Second
	paMaxCorrections  = 32
	paVolumeNorm      = 0x10000
	paSampleFloat32LE = 5
	paChannelsMax     = 32
	paRateMax         = 48000 * 8
	paMempoolBlockMax = 64<<10 - 64
)

const (
	paCmdError                   = 0
	paCmdReply                   = 2
	paCmdCreatePlaybackStream    = 3
	paCmdDeletePlaybackStream    = 4
	paCmdAuth                    = 8
	paCmdSetClientName           = 9
	paCmdGetPlaybackLatency      = 14
	paCmdGetServerInfo           = 20
	paCmdGetSinkInfoList         = 22
	paCmdKillSinkInput           = 49
	paCmdCorkPlaybackStream      = 41
	paCmdFlushPlaybackStream     = 42
	paCmdRequest                 = 61
	paCmdOverflow                = 62
	paCmdUnderflow               = 63
	paCmdPlaybackStreamKilled    = 64
	paCmdPlaybackStreamSuspended = 76
	paCmdPlaybackStreamMoved     = 78
	paCmdStarted                 = 86
	paCmdPlaybackBufferAttr      = 94
)

const (
	paTagString     = 't'
	paTagStringNull = 'N'
	paTagU32        = 'L'
	paTagU8         = 'B'
	paTagU64        = 'R'
	paTagS64        = 'r'
	paTagSampleSpec = 'a'
	paTagArbitrary  = 'x'
	paTagTrue       = '1'
	paTagFalse      = '0'
	paTagTimeval    = 'T'
	paTagUsec       = 'U'
	paTagChannelMap = 'm'
	paTagCVolume    = 'v'
	paTagProplist   = 'P'
	paTagFormatInfo = 'f'
)

var paErrorNames = [...]string{
	"OK", "Access denied", "Unknown command", "Invalid argument", "Entity exists",
	"No such entity", "Connection refused", "Protocol error", "Timeout",
	"No authentication key", "Internal error", "Connection terminated", "Entity killed",
	"Invalid server", "Module initialization failed", "Bad state", "No data",
	"Incompatible protocol version", "Too large", "Not supported", "Unknown error code",
	"No such extension", "Obsolete functionality", "Missing implementation",
	"Client forked", "Input/Output error", "Device or resource busy",
}

// paError is an error code a server replied with (pa_strerror).
type paError uint32

func (e paError) Error() string {
	if int(e) < len(paErrorNames) {
		return "pulse: " + paErrorNames[e]
	}
	return "pulse: error " + strconv.Itoa(int(e))
}

const (
	paErrTimeout = paError(8)
	paErrKilled  = paError(12)
	paErrVersion = paError(17)
)

var errPulseProtocol = errors.New("pulse: protocol error")

// paTagWriter builds a control packet: a descriptor, then a tagstruct.
type paTagWriter struct{ b []byte }

func (w *paTagWriter) begin(cmd, tag uint32) {
	w.b = append(w.b[:0], make([]byte, paDescriptorSize)...)
	w.u32(cmd)
	w.u32(tag)
}

func (w *paTagWriter) packet() []byte {
	b := w.b
	binary.BigEndian.PutUint32(b[0:], uint32(len(b)-paDescriptorSize))
	binary.BigEndian.PutUint32(b[4:], paControlChannel)
	clear(b[8:paDescriptorSize])
	return b
}

func (w *paTagWriter) raw32(v uint32) { w.b = binary.BigEndian.AppendUint32(w.b, v) }

func (w *paTagWriter) u32(v uint32) { w.b = append(w.b, paTagU32); w.raw32(v) }

func (w *paTagWriter) u8(v uint8) { w.b = append(w.b, paTagU8, v) }

func (w *paTagWriter) u64(v uint64) {
	w.b = append(w.b, paTagU64)
	w.b = binary.BigEndian.AppendUint64(w.b, v)
}

func (w *paTagWriter) s64(v int64) {
	w.b = append(w.b, paTagS64)
	w.b = binary.BigEndian.AppendUint64(w.b, uint64(v))
}

func (w *paTagWriter) usec(v uint64) {
	w.b = append(w.b, paTagUsec)
	w.b = binary.BigEndian.AppendUint64(w.b, v)
}

func (w *paTagWriter) boolean(v bool) {
	if v {
		w.b = append(w.b, paTagTrue)
	} else {
		w.b = append(w.b, paTagFalse)
	}
}

func (w *paTagWriter) str(s string) {
	w.b = append(w.b, paTagString)
	w.b = append(w.b, s...)
	w.b = append(w.b, 0)
}

func (w *paTagWriter) null() { w.b = append(w.b, paTagStringNull) }

func (w *paTagWriter) arbitrary(p []byte) {
	w.b = append(w.b, paTagArbitrary)
	w.raw32(uint32(len(p)))
	w.b = append(w.b, p...)
}

func (w *paTagWriter) sampleSpec(format, channels uint8, rate uint32) {
	w.b = append(w.b, paTagSampleSpec, format, channels)
	w.raw32(rate)
}

func (w *paTagWriter) channelMap(m []uint8) {
	w.b = append(w.b, paTagChannelMap, uint8(len(m)))
	w.b = append(w.b, m...)
}

func (w *paTagWriter) cvolume(channels int, v uint32) {
	w.b = append(w.b, paTagCVolume, uint8(channels))
	for range channels {
		w.raw32(v)
	}
}

func (w *paTagWriter) timeval(t time.Time) {
	us := t.UnixMicro()
	w.b = append(w.b, paTagTimeval)
	w.raw32(uint32(us / 1e6))
	w.raw32(uint32(us % 1e6))
}

// proplist writes kv's keys and values as strings, each value with its
// terminating NUL as pa_proplist_sets stores it.
func (w *paTagWriter) proplist(kv ...string) {
	w.b = append(w.b, paTagProplist)
	for i := 0; i+1 < len(kv); i += 2 {
		w.str(kv[i])
		w.u32(uint32(len(kv[i+1]) + 1))
		w.b = append(w.b, paTagArbitrary)
		w.raw32(uint32(len(kv[i+1]) + 1))
		w.b = append(w.b, kv[i+1]...)
		w.b = append(w.b, 0)
	}
	w.null()
}

// paTagReader reads a tagstruct; the first mismatch sticks in ok.
type paTagReader struct {
	b   []byte
	bad bool
}

func (r *paTagReader) take(tag byte, n int) []byte {
	if r.bad || len(r.b) < 1+n || r.b[0] != tag {
		r.bad = true
		return nil
	}
	p := r.b[1 : 1+n]
	r.b = r.b[1+n:]
	return p
}

func (r *paTagReader) u32() uint32 {
	if p := r.take(paTagU32, 4); p != nil {
		return binary.BigEndian.Uint32(p)
	}
	return 0
}

func (r *paTagReader) u8() uint8 {
	if p := r.take(paTagU8, 1); p != nil {
		return p[0]
	}
	return 0
}

func (r *paTagReader) u64tag(tag byte) uint64 {
	if p := r.take(tag, 8); p != nil {
		return binary.BigEndian.Uint64(p)
	}
	return 0
}

func (r *paTagReader) u64() uint64  { return r.u64tag(paTagU64) }
func (r *paTagReader) s64() int64   { return int64(r.u64tag(paTagS64)) }
func (r *paTagReader) usec() uint64 { return r.u64tag(paTagUsec) }

func (r *paTagReader) boolean() bool {
	if !r.bad && len(r.b) > 0 {
		switch r.b[0] {
		case paTagTrue:
			r.b = r.b[1:]
			return true
		case paTagFalse:
			r.b = r.b[1:]
			return false
		}
	}
	r.bad = true
	return false
}

// str returns a string's bytes, still in the packet, or nil for a null one.
func (r *paTagReader) str() []byte {
	if !r.bad && len(r.b) > 0 && r.b[0] == paTagStringNull {
		r.b = r.b[1:]
		return nil
	}
	if r.bad || len(r.b) < 2 || r.b[0] != paTagString {
		r.bad = true
		return nil
	}
	n := bytes.IndexByte(r.b[1:], 0)
	if n < 0 {
		r.bad = true
		return nil
	}
	s := r.b[1 : 1+n]
	r.b = r.b[2+n:]
	return s
}

func (r *paTagReader) arbitrary(n uint32) []byte {
	if n > paTagSizeMax {
		r.bad = true
		return nil
	}
	p := r.take(paTagArbitrary, 4)
	if p == nil || binary.BigEndian.Uint32(p) != n || uint32(len(r.b)) < n {
		r.bad = true
		return nil
	}
	d := r.b[:n]
	r.b = r.b[n:]
	return d
}

func (r *paTagReader) sampleSpec() (format, channels uint8, rate uint32) {
	if p := r.take(paTagSampleSpec, 6); p != nil {
		return p[0], p[1], binary.BigEndian.Uint32(p[2:])
	}
	return 0, 0, 0
}

func (r *paTagReader) channelMap() []uint8 {
	if r.bad || len(r.b) < 2 || r.b[0] != paTagChannelMap || len(r.b) < 2+int(r.b[1]) {
		r.bad = true
		return nil
	}
	n := int(r.b[1])
	m := r.b[2 : 2+n]
	r.b = r.b[2+n:]
	return m
}

func (r *paTagReader) cvolume() int {
	if r.bad || len(r.b) < 2 || r.b[0] != paTagCVolume || len(r.b) < 2+4*int(r.b[1]) {
		r.bad = true
		return 0
	}
	n := int(r.b[1])
	r.b = r.b[2+4*n:]
	return n
}

func (r *paTagReader) timeval() time.Time {
	if p := r.take(paTagTimeval, 8); p != nil {
		return time.Unix(int64(binary.BigEndian.Uint32(p)), int64(binary.BigEndian.Uint32(p[4:]))*1000)
	}
	return time.Time{}
}

// proplist calls f, if not nil, with each key and value.
func (r *paTagReader) proplist(f func(k, v []byte)) {
	if r.take(paTagProplist, 0) == nil {
		return
	}
	for !r.bad {
		k := r.str()
		if k == nil {
			return
		}
		v := r.arbitrary(r.u32())
		if f != nil && !r.bad {
			f(k, v)
		}
	}
}

func (r *paTagReader) formatInfo() {
	if r.take(paTagFormatInfo, 0) != nil {
		r.u8()
		r.proplist(nil)
	}
}

func (r *paTagReader) eof() bool { return !r.bad && len(r.b) == 0 }

// paServers is the servers libpulse's pa_context_connect tries, in order:
// $PULSE_SERVER's, else the user's socket in its runtime directory
// (pa_runtime_path), then the system-wide one.
func paServers() []string {
	if s, ok := os.LookupEnv("PULSE_SERVER"); ok {
		return strings.Fields(s)
	}
	var l []string
	if d := os.Getenv("PULSE_RUNTIME_PATH"); d != "" {
		l = append(l, filepath.Join(d, "native"))
	} else if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		var st syscall.Stat_t
		if syscall.Stat(d, &st) != nil || st.Uid == uint32(os.Getuid()) {
			l = append(l, filepath.Join(d, "pulse", "native"))
		}
	} else {
		l = append(l, fmt.Sprintf("/run/user/%d/pulse/native", os.Getuid()))
	}
	return append(l, "/var/run/pulse/native")
}

// paDial connects to one server string as pa_parse_address reads it: an
// optional {machine-id} that must be this machine's, then a path or unix:
// path, or tcp:, tcp4: or tcp6: and a host with an optional port.
func paDial(s string) (net.Conn, error) {
	if strings.HasPrefix(s, "{") {
		pfx := "{" + paMachineID() + "}"
		if !strings.HasPrefix(s, pfx) {
			return nil, fmt.Errorf("pulse: %s is not on this machine", s)
		}
		s = s[len(pfx):]
	}
	network := "tcp"
	switch {
	case strings.HasPrefix(s, "/"):
		return net.Dial("unix", s)
	case strings.HasPrefix(s, "unix:"):
		return net.Dial("unix", s[len("unix:"):])
	case strings.HasPrefix(s, "tcp:"), strings.HasPrefix(s, "tcp4:"):
		network, s = "tcp4", s[strings.IndexByte(s, ':')+1:]
	case strings.HasPrefix(s, "tcp6:"):
		network, s = "tcp6", s[len("tcp6:"):]
	}
	host, port := s, paDefaultPort
	if strings.HasPrefix(s, "[") {
		e := strings.IndexByte(s, ']')
		if e < 0 || (e+1 < len(s) && s[e+1] != ':') {
			return nil, fmt.Errorf("pulse: bad server %q", s)
		}
		host = s[1:e]
		if e+1 < len(s) {
			port = s[e+2:]
		}
	} else if i := strings.LastIndexByte(s, ':'); i >= 0 {
		host, port = s[:i], s[i+1:]
	}
	return net.DialTimeout(network, net.JoinHostPort(host, port), 5*time.Second)
}

// paMachineID is pa_machine_id.
func paMachineID() string {
	for _, f := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		if b, err := os.ReadFile(f); err == nil {
			if s := strings.TrimSpace(string(b)); s != "" {
				return s
			}
		}
	}
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return h
}

func paHome() string {
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	if u, err := user.Current(); err == nil {
		return u.HomeDir
	}
	return ""
}

// paConfigHome is pa_get_config_home_dir.
func paConfigHome() string {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "pulse")
	}
	return filepath.Join(paHome(), ".config", "pulse")
}

// paCookie is the cookie pa_client_conf_load_cookie loads: from
// $PULSE_COOKIE, ~/.config/pulse/cookie or ~/.pulse-cookie, else zeros. It
// never makes a cookie file, as libpulse's last resort does.
func paCookie() []byte {
	var files []string
	if f := os.Getenv("PULSE_COOKIE"); f != "" {
		if !filepath.IsAbs(f) {
			f = filepath.Join(paConfigHome(), f)
		}
		files = append(files, f)
	}
	files = append(files, filepath.Join(paConfigHome(), "cookie"), filepath.Join(paHome(), ".pulse-cookie"))
	cookie := make([]byte, paCookieLength)
	for _, f := range files {
		fd, err := os.Open(f)
		if err != nil {
			continue
		}
		n, err := io.ReadFull(fd, cookie)
		fd.Close()
		if err == nil && n == paCookieLength {
			return cookie
		}
	}
	clear(cookie)
	return cookie
}

// paClientProps is the client's proplist, as pa_init_proplist fills it.
func paClientProps() []string {
	kv := []string{"application.name", "avrid", "application.process.id", strconv.Itoa(os.Getpid())}
	if u, err := user.Current(); err == nil {
		kv = append(kv, "application.process.user", u.Username)
	}
	if h, err := os.Hostname(); err == nil {
		kv = append(kv, "application.process.host", h)
	}
	if exe, err := os.Executable(); err == nil {
		kv = append(kv, "application.process.binary", filepath.Base(exe))
	}
	lang := "C"
	for _, e := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(e); v != "" {
			lang = v
			break
		}
	}
	kv = append(kv, "application.language", lang)
	if d := os.Getenv("DISPLAY"); d != "" {
		kv = append(kv, "window.x11.display", d)
	}
	if id := paMachineID(); id != "" {
		kv = append(kv, "application.process.machine_id", id)
	}
	if id := os.Getenv("XDG_SESSION_ID"); id != "" {
		kv = append(kv, "application.process.session_id", id)
	}
	return kv
}

// paReplyFunc reads a reply, or an error reply, to a call; it runs on the
// reading goroutine with the connection locked.
type paReplyFunc func(cmd uint32, r *paTagReader) error

type paCall struct {
	tag   uint32
	parse paReplyFunc
	done  chan error
}

// paConn is one connection, a pa_context: a goroutine reads and dispatches
// its packets with mu held, as pa_threaded_mainloop runs libpulse's
// callbacks with its lock held, and callers lock mu to send.
type paConn struct {
	conn    net.Conn
	rd      *bufio.Reader
	mu      sync.Mutex
	version uint32
	ctag    uint32
	err     error
	done    chan struct{}
	w       paTagWriter
	hdr     [paDescriptorSize]byte
	rbuf    []byte
	r       paTagReader
	call    *paCall
	stream  *paStream
	client  uint32
}

// paConnect connects to the first server that answers, authenticates and
// names the client, as pa_context_connect does with PA_CONTEXT_NOAUTOSPAWN.
func paConnect() (*paConn, error) {
	err := errors.New("pulse: no server")
	for _, s := range paServers() {
		var nc net.Conn
		if nc, err = paDial(s); err != nil {
			continue
		}
		c := &paConn{conn: nc, rd: bufio.NewReaderSize(nc, 64<<10), done: make(chan struct{})}
		go c.readLoop()
		if err = c.handshake(); err != nil {
			c.close()
			return nil, err
		}
		return c, nil
	}
	return nil, err
}

func (c *paConn) handshake() error {
	var version uint32
	err := c.do(paCmdAuth, func(w *paTagWriter) {
		w.u32(paProtocolVersion)
		w.arbitrary(paCookie())
	}, func(cmd uint32, r *paTagReader) error {
		if cmd != paCmdReply {
			return paReplyError(r)
		}
		version = r.u32()
		if !r.eof() {
			return errPulseProtocol
		}
		return nil
	})
	if err != nil {
		return err
	}
	version &= paVersionMask
	if version < 13 {
		return paErrVersion
	}
	c.mu.Lock()
	c.version = min(version, paProtocolVersion)
	c.mu.Unlock()
	return c.do(paCmdSetClientName, func(w *paTagWriter) {
		w.proplist(paClientProps()...)
	}, func(cmd uint32, r *paTagReader) error {
		if cmd != paCmdReply {
			return paReplyError(r)
		}
		c.client = r.u32()
		if !r.eof() || c.client == paInvalidIndex {
			return errPulseProtocol
		}
		return nil
	})
}

func paReplyError(r *paTagReader) error {
	code := r.u32()
	if r.bad {
		return errPulseProtocol
	}
	return paError(code)
}

// begin starts a control packet in c.w and gives its tag.
func (c *paConn) begin(cmd uint32) uint32 {
	tag := c.ctag
	c.ctag++
	c.w.begin(cmd, tag)
	return tag
}

// send writes c.w's packet; an AUTH goes with the process's credentials,
// as pa_pstream_send_tagstruct_with_creds sends it.
func (c *paConn) send() error {
	if c.err != nil {
		return c.err
	}
	p := c.w.packet()
	var err error
	if uc, ok := c.conn.(*net.UnixConn); ok && binary.BigEndian.Uint32(p[paDescriptorSize+1:]) == paCmdAuth {
		oob := syscall.UnixCredentials(&syscall.Ucred{Pid: int32(os.Getpid()), Uid: uint32(os.Getuid()), Gid: uint32(os.Getgid())})
		_, _, err = uc.WriteMsgUnix(p, oob, nil)
	} else {
		_, err = c.conn.Write(p)
	}
	if err != nil {
		c.fail(err)
	}
	return err
}

func (c *paConn) write(p []byte) error {
	if c.err != nil {
		return c.err
	}
	_, err := c.conn.Write(p)
	if err != nil {
		c.fail(err)
	}
	return err
}

// startCall sends a command whose reply parse reads; c.mu is held.
func (c *paConn) startCall(cmd uint32, build func(*paTagWriter), parse paReplyFunc) *paCall {
	call := &paCall{parse: parse, done: make(chan error, 1)}
	if c.err != nil {
		call.done <- c.err
		return call
	}
	call.tag = c.begin(cmd)
	if build != nil {
		build(&c.w)
	}
	c.call = call
	c.send()
	return call
}

// wait waits for call's reply, for as long as libpulse waits for one.
func (c *paConn) wait(call *paCall) error {
	t := time.NewTimer(paReplyTimeout)
	defer t.Stop()
	select {
	case err := <-call.done:
		return err
	case <-t.C:
		c.mu.Lock()
		if c.call == call {
			c.call = nil
		}
		c.mu.Unlock()
		return paErrTimeout
	}
}

func (c *paConn) do(cmd uint32, build func(*paTagWriter), parse paReplyFunc) error {
	c.mu.Lock()
	call := c.startCall(cmd, build, parse)
	c.mu.Unlock()
	return c.wait(call)
}

// fail ends the connection with err, as pa_context_fail does; c.mu is held.
func (c *paConn) fail(err error) {
	if c.err != nil {
		return
	}
	c.err = err
	c.conn.Close()
	if c.call != nil {
		c.call.done <- err
		c.call = nil
	}
	if c.stream != nil {
		c.stream.died(err)
	}
}

func (c *paConn) close() {
	c.mu.Lock()
	c.fail(net.ErrClosed)
	c.mu.Unlock()
}

func (c *paConn) readLoop() {
	defer close(c.done)
	for {
		ch, p, err := c.readFrame()
		c.mu.Lock()
		if err == nil && ch == paControlChannel {
			err = c.dispatch(p)
		}
		if err != nil {
			c.fail(err)
		}
		s := c.stream
		report := s != nil && s.reportPending
		dead := c.err != nil
		c.mu.Unlock()
		if report {
			s.reportFailure()
		}
		if dead {
			return
		}
	}
}

// readFrame reads a frame: a control packet, or a memblock this playback
// client has no use for.
func (c *paConn) readFrame() (uint32, []byte, error) {
	if _, err := io.ReadFull(c.rd, c.hdr[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(c.hdr[0:])
	if n == 0 || n > paFrameSizeMax {
		return 0, nil, errPulseProtocol
	}
	if cap(c.rbuf) < int(n) {
		c.rbuf = make([]byte, n)
	}
	p := c.rbuf[:n]
	if _, err := io.ReadFull(c.rd, p); err != nil {
		return 0, nil, err
	}
	return binary.BigEndian.Uint32(c.hdr[4:]), p, nil
}

// dispatch handles a control packet, as pa_pdispatch_run does.
func (c *paConn) dispatch(p []byte) error {
	c.r = paTagReader{b: p}
	r := &c.r
	cmd, tag := r.u32(), r.u32()
	if r.bad {
		return errPulseProtocol
	}
	s := c.stream
	switch cmd {
	case paCmdReply, paCmdError:
		if call := c.call; call != nil && call.tag == tag {
			c.call = nil
			call.done <- call.parse(cmd, r)
			return nil
		}
		if s != nil && s.isTimingTag(tag) {
			return s.timingReply(cmd, tag, r)
		}
		return nil
	}
	if s == nil {
		return nil
	}
	switch cmd {
	case paCmdRequest:
		return s.request(r)
	case paCmdStarted, paCmdUnderflow, paCmdOverflow, paCmdPlaybackStreamKilled,
		paCmdPlaybackStreamSuspended, paCmdPlaybackStreamMoved, paCmdPlaybackBufferAttr:
		return s.event(cmd, r)
	}
	return nil
}

package host

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// fakePulse is enough of a PulseAudio server, on a unix socket, to play
// streams to: it parses requests as protocol-native.c does, and plays what
// it is sent in real time, asking for more as a memblockq does.
type fakePulse struct {
	t        *testing.T
	ln       net.Listener
	path     string
	rate     uint32
	channels uint8
	sinks    bool
	cookie   []byte

	mu      sync.Mutex
	conns   []*fakePulseConn
	streams []*fakePulseStream
	created chan *fakePulseStream
	nextIdx uint32
	done    chan struct{}
}

type fakePulseConn struct {
	f       *fakePulse
	c       net.Conn
	wmu     sync.Mutex
	version uint32
	streams []*fakePulseStream
}

type fakePulseStream struct {
	conn      *fakePulseConn
	index     uint32
	format    uint8
	channels  uint8
	rate      uint32
	cmap      []byte
	frameSize int64
	props     map[string]string
	corkedReq bool
	adjust    bool

	maxlength, tlength, prebuf, minreq uint32

	corked     bool
	playing    bool
	deleted    bool
	writeIndex int64
	readIndex  int64
	missing    int64
	last       time.Time
	frac       float64
	commands   []uint32
	bad        string
}

func newFakePulse(t *testing.T) *fakePulse {
	// A unix socket's path is short; the test's temporary directory may not be.
	dir, err := os.MkdirTemp("/tmp", "avrid-pa")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "native")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakePulse{t: t, ln: ln, path: path, rate: 44100, channels: 2, sinks: true, created: make(chan *fakePulseStream, 16), nextIdx: 7, done: make(chan struct{})}
	t.Cleanup(f.close)
	t.Setenv("PULSE_SERVER", "unix:"+path)
	go f.accept()
	go f.play()
	return f
}

func (f *fakePulse) close() {
	f.ln.Close()
	close(f.done)
	f.dropAll()
}

// dropAll closes every connection, as a server that dies does.
func (f *fakePulse) dropAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.conns {
		c.c.Close()
	}
	f.conns = nil
}

func (f *fakePulse) accept() {
	for {
		nc, err := f.ln.Accept()
		if err != nil {
			return
		}
		c := &fakePulseConn{f: f, c: nc}
		f.mu.Lock()
		f.conns = append(f.conns, c)
		f.mu.Unlock()
		go c.serve()
	}
}

func (c *fakePulseConn) send(w *paTagWriter) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.c.Write(w.packet())
}

func (c *fakePulseConn) reply(tag uint32, build func(w *paTagWriter)) {
	var w paTagWriter
	w.begin(paCmdReply, tag)
	if build != nil {
		build(&w)
	}
	c.send(&w)
}

func (c *fakePulseConn) error(tag, code uint32) {
	var w paTagWriter
	w.begin(paCmdError, tag)
	w.u32(code)
	c.send(&w)
}

// notify sends a command the server starts, with the tag -1.
func (c *fakePulseConn) notify(cmd uint32, build func(w *paTagWriter)) {
	var w paTagWriter
	w.begin(cmd, paInvalidIndex)
	build(&w)
	c.send(&w)
}

func (c *fakePulseConn) serve() {
	defer c.c.Close()
	rd := bufio.NewReader(c.c)
	var hdr [paDescriptorSize]byte
	for {
		if _, err := io.ReadFull(rd, hdr[:]); err != nil {
			return
		}
		p := make([]byte, binary.BigEndian.Uint32(hdr[:]))
		if _, err := io.ReadFull(rd, p); err != nil {
			return
		}
		ch := binary.BigEndian.Uint32(hdr[4:])
		if ch != paControlChannel {
			c.memblock(ch, binary.BigEndian.Uint64(hdr[8:]), binary.BigEndian.Uint32(hdr[16:]), p)
			continue
		}
		r := &paTagReader{b: p}
		cmd, tag := r.u32(), r.u32()
		if !c.command(cmd, tag, r) {
			c.f.t.Errorf("fake pulse: bad command %d", cmd)
			return
		}
	}
}

func (c *fakePulseConn) memblock(ch uint32, offset uint64, flags uint32, p []byte) {
	f := c.f
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range c.streams {
		if s.index == ch && !s.deleted {
			if offset != 0 || flags != 0 || int64(len(p))%s.frameSize != 0 || len(p) > paMempoolBlockMax {
				s.bad = "bad memblock"
			}
			s.writeIndex += int64(len(p))
			for i := 0; i+4 <= len(p); i += 4 {
				if binary.LittleEndian.Uint32(p[i:]) != 0 {
					s.bad = "a sample that is not silence"
				}
			}
			return
		}
	}
}

func (c *fakePulseConn) stream(idx uint32) *fakePulseStream {
	for _, s := range c.streams {
		if s.index == idx && !s.deleted {
			return s
		}
	}
	return nil
}

// command handles a request; false is a protocol error.
func (c *fakePulseConn) command(cmd, tag uint32, r *paTagReader) bool {
	f := c.f
	switch cmd {
	case paCmdAuth:
		v := r.u32()
		cookie := r.arbitrary(paCookieLength)
		if !r.eof() {
			return false
		}
		c.version = min(v&paVersionMask, paProtocolVersion)
		if f.cookie != nil && string(cookie) != string(f.cookie) {
			c.error(tag, 1)
			return true
		}
		c.reply(tag, func(w *paTagWriter) { w.u32(paProtocolVersion) })
	case paCmdSetClientName:
		props := map[string]string{}
		r.proplist(func(k, v []byte) { props[string(k)] = string(v) })
		if !r.eof() || props["application.name"] != "avrid\x00" {
			return false
		}
		c.reply(tag, func(w *paTagWriter) { w.u32(3) })
	case paCmdGetServerInfo:
		c.reply(tag, func(w *paTagWriter) {
			w.str("pulseaudio")
			w.str("16.1")
			w.str("user")
			w.str("host")
			w.sampleSpec(3, f.channels, f.rate)
			w.str("null")
			w.str("null.monitor")
			w.u32(1)
			w.channelMap([]uint8{1, 2})
		})
	case paCmdGetSinkInfoList:
		c.reply(tag, func(w *paTagWriter) {
			if f.sinks {
				w.u32(0)
				w.str("null")
			}
		})
	case paCmdCreatePlaybackStream:
		return c.create(tag, r)
	case paCmdGetPlaybackLatency:
		idx := r.u32()
		local := r.timeval()
		if !r.eof() {
			return false
		}
		f.mu.Lock()
		s := c.stream(idx)
		if s == nil {
			f.mu.Unlock()
			c.error(tag, 5)
			return true
		}
		s.advance(time.Now())
		wi, ri, playing := s.writeIndex, s.readIndex, s.playing
		f.mu.Unlock()
		c.reply(tag, func(w *paTagWriter) {
			w.usec(10000)
			w.usec(0)
			w.boolean(playing)
			w.timeval(local)
			w.timeval(time.Now())
			w.s64(wi)
			w.s64(ri)
			w.u64(0)
			w.u64(1 << 20)
		})
	case paCmdCorkPlaybackStream, paCmdFlushPlaybackStream, paCmdDeletePlaybackStream:
		idx := r.u32()
		b := false
		if cmd == paCmdCorkPlaybackStream {
			b = r.boolean()
		}
		if !r.eof() {
			return false
		}
		f.mu.Lock()
		s := c.stream(idx)
		if s != nil {
			s.advance(time.Now())
			s.commands = append(s.commands, cmd)
			switch cmd {
			case paCmdCorkPlaybackStream:
				s.corked = b
				s.playing = s.playing && !b
			case paCmdFlushPlaybackStream:
				s.missing += s.writeIndex - s.readIndex
				s.writeIndex = s.readIndex
				s.playing = false
			case paCmdDeletePlaybackStream:
				s.deleted = true
			}
		}
		f.mu.Unlock()
		if s == nil {
			c.error(tag, 5)
		} else {
			c.reply(tag, nil)
		}
	case paCmdKillSinkInput:
		idx := r.u32()
		if !r.eof() {
			return false
		}
		f.mu.Lock()
		var victim *fakePulseStream
		for _, s := range f.streams {
			if s.index+100 == idx && !s.deleted {
				victim = s
				s.deleted = true
			}
		}
		f.mu.Unlock()
		if victim == nil {
			c.error(tag, 5)
			return true
		}
		victim.conn.notify(paCmdPlaybackStreamKilled, func(w *paTagWriter) { w.u32(victim.index) })
		c.reply(tag, nil)
	default:
		return false
	}
	return true
}

// create parses CREATE_PLAYBACK_STREAM as command_create_playback_stream
// does for protocol version 35, and replies with the buffer attributes a
// server picks.
func (c *fakePulseConn) create(tag uint32, r *paTagReader) bool {
	s := &fakePulseStream{conn: c, props: map[string]string{}}
	s.format, s.channels, s.rate = r.sampleSpec()
	s.cmap = append([]byte(nil), r.channelMap()...)
	if r.u32() != paInvalidIndex || r.str() != nil {
		return false
	}
	s.maxlength = r.u32()
	s.corkedReq = r.boolean()
	s.tlength, s.prebuf, s.minreq = r.u32(), r.u32(), r.u32()
	if r.u32() != 0 || r.cvolume() != int(s.channels) {
		return false
	}
	for range 8 {
		if r.boolean() {
			return false
		}
	}
	s.adjust = r.boolean()
	r.proplist(func(k, v []byte) { s.props[string(k)] = string(v) })
	for range 7 {
		if r.boolean() {
			return false
		}
	}
	if r.u8() != 0 || !r.eof() {
		return false
	}
	s.frameSize = 4 * int64(s.channels)
	if s.prebuf == paInvalidIndex {
		s.prebuf = s.tlength - s.minreq + uint32(s.frameSize)
	}
	s.corked = s.corkedReq
	s.last = time.Now()
	f := c.f
	f.mu.Lock()
	s.index = f.nextIdx
	f.nextIdx++
	c.streams = append(c.streams, s)
	f.streams = append(f.streams, s)
	f.mu.Unlock()
	f.created <- s
	c.reply(tag, func(w *paTagWriter) {
		w.u32(s.index)
		w.u32(s.index + 100)
		w.u32(s.tlength)
		w.u32(4 << 20)
		w.u32(s.tlength)
		w.u32(s.prebuf)
		w.u32(s.minreq)
		w.sampleSpec(s.format, s.channels, s.rate)
		w.channelMap(s.cmap)
		w.u32(0)
		w.str("null")
		w.boolean(false)
		w.usec(10000)
		w.b = append(w.b, paTagFormatInfo)
		w.u8(1)
		w.proplist("format.rate", "48000")
	})
	return true
}

// advance plays what is queued up to now, as the sink would.
func (s *fakePulseStream) advance(now time.Time) (started, underflow bool) {
	dt := now.Sub(s.last)
	s.last = now
	if s.deleted {
		return
	}
	if !s.corked {
		if !s.playing && s.writeIndex-s.readIndex >= int64(s.prebuf) {
			s.playing, started = true, true
			s.frac = 0
		}
		if s.playing {
			s.frac += dt.Seconds() * float64(s.rate)
			frames := int64(s.frac)
			s.frac -= float64(frames)
			n := min(frames*s.frameSize, s.writeIndex-s.readIndex)
			s.readIndex += n
			s.missing += n
			if n < frames*s.frameSize {
				s.playing, underflow = false, true
			}
		}
	}
	return
}

// popMissing is pa_memblockq_pop_missing: what is missing, at least minreq
// of it while playing, anything while prebuffering.
func (s *fakePulseStream) popMissing() (request int64) {
	if !s.deleted && s.missing > 0 && (s.missing >= int64(s.minreq) || !s.playing) {
		request, s.missing = s.missing, 0
	}
	return
}

func (f *fakePulse) play() {
	t := time.NewTicker(2 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-t.C:
		case <-f.done:
			return
		}
		f.mu.Lock()
		type note struct {
			s                  *fakePulseStream
			started, underflow bool
			request            int64
		}
		var notes []note
		for _, s := range f.streams {
			st, uf := s.advance(time.Now())
			req := s.popMissing()
			if st || uf || req > 0 {
				notes = append(notes, note{s, st, uf, req})
			}
		}
		f.mu.Unlock()
		for _, n := range notes {
			idx := n.s.index
			if n.started {
				n.s.conn.notify(paCmdStarted, func(w *paTagWriter) { w.u32(idx) })
			}
			if n.underflow {
				n.s.conn.notify(paCmdUnderflow, func(w *paTagWriter) { w.u32(idx); w.s64(0) })
			}
			if n.request > 0 {
				n.s.conn.notify(paCmdRequest, func(w *paTagWriter) { w.u32(idx); w.u32(uint32(n.request)) })
			}
		}
	}
}

// snapshot copies a stream's state.
func (f *fakePulse) snapshot(s *fakePulseStream) fakePulseStream {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := *s
	c.commands = append([]uint32(nil), s.commands...)
	return c
}

// kill kills a sink input from a client of its own, as pactl kill-sink-input.
func (f *fakePulse) kill(t *testing.T, sinkInput uint32) {
	c, err := paConnect()
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	if err := c.do(paCmdKillSinkInput, func(w *paTagWriter) { w.u32(sinkInput) }, paAck); err != nil {
		t.Fatal(err)
	}
}

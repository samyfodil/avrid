package webrtc

import (
	"crypto/rand"
	"encoding/binary"
	"hash/crc32"
	"slices"
	"time"
)

// SCTP (RFC 9260) over DTLS (RFC 8261), with partial reliability (RFC
// 3758) and stream resets (RFC 6525), as data channels need it.

const (
	ctData         = 0
	ctInit         = 1
	ctInitAck      = 2
	ctSack         = 3
	ctHeartbeat    = 4
	ctHeartbeatAck = 5
	ctAbort        = 6
	ctShutdown     = 7
	ctShutdownAck  = 8
	ctError        = 9
	ctCookieEcho   = 10
	ctCookieAck    = 11
	ctShutdownDone = 14
	ctReconfig     = 130
	ctForwardTSN   = 192

	paramStateCookie     = 7
	paramSupportedExt    = 0x8008
	paramForwardTSNOK    = 0xc000
	paramOutgoingReset   = 13
	paramReconfigResults = 16

	reconfigDone       = 1
	reconfigInProgress = 6

	sctpPort        = 5000
	sctpMaxPayload  = 1100
	sctpWindow      = 1 << 20
	sctpStreams     = 65535
	sctpRTOInitial  = time.Second
	sctpRTOMin      = 200 * time.Millisecond
	sctpRTOMax      = 60 * time.Second
	sctpInitRetries = 8
	sctpMaxBurst    = 4 << 20
)

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

func tsnLess(a, b uint32) bool { return int32(a-b) < 0 }

// outChunk is a DATA chunk sent and not yet acknowledged.
type outChunk struct {
	tsn       uint32
	sid, ssn  uint16
	ppid      uint32
	flags     byte
	data      []byte
	sent      time.Time
	first     time.Time
	sends     int
	acked     bool
	abandoned bool
	missed    int
	// msg is the message's chunks, which are abandoned together.
	msg *outMsg
}

type outMsg struct {
	chunks    []*outChunk
	maxRetx   int
	lifetime  time.Duration
	created   time.Time
	size      int
	announced bool
}

type inChunk struct {
	sid, ssn uint16
	ppid     uint32
	flags    byte
	data     []byte
}

type inStream struct {
	next    uint16
	pending map[uint16]inMsg
}

type inMsg struct {
	ppid uint32
	data []byte
}

// sctp is an association, which its link's goroutine runs.
type sctp struct {
	send    func([]byte)
	deliver func(sid uint16, ppid uint32, data []byte)
	// sent is called as the whole of a message has gone out once.
	sent    func(sid uint16, size int)
	reset   func(sid uint16)
	resetOK func(sid uint16)
	up      func()
	// down is called as the association ends, with why if the peer
	// aborted it: dcsctp's message and the cause's code.
	down func(msg string, cause int)
	now  func() time.Time

	state          int // 0 closed, 1 cookie-wait, 2 cookie-echoed, 3 established, 4 gone
	myTag, peerTag uint32
	myTSN          uint32 // next TSN to send
	peerTSN        uint32 // the peer's initial TSN
	cookie         []byte
	peerCookie     []byte
	initSent       time.Time
	initTries      int
	initPacket     []byte
	peerWindow     uint32
	peerStreams    int
	forwardOK      bool

	outSSN    map[uint16]uint16
	queue     []*outChunk // not yet sent
	inflight  []*outChunk
	rto       time.Duration
	srtt      time.Duration
	rttvar    time.Duration
	t3        time.Time
	advanced  uint32 // the advanced peer ack point, for FORWARD-TSN
	forwardTo bool

	cumTSN   uint32 // the last in order
	gotFirst bool
	above    map[uint32]bool
	frags    map[uint32]inChunk
	buffered int
	streams  map[uint16]*inStream
	dups     []uint32
	ackNow   bool

	reqSeq     uint32 // our next reset request's sequence number
	peerReqSeq uint32
	resetting  []uint16 // streams to reset once their data is out
	resetSent  map[uint32][]uint16
	resetAt    time.Time
	peerResets []peerReset
}

type peerReset struct {
	seq     uint32
	lastTSN uint32
	sids    []uint16
}

func newSCTP(now func() time.Time) *sctp {
	s := &sctp{now: now, outSSN: map[uint16]uint16{}, above: map[uint32]bool{}, frags: map[uint32]inChunk{},
		streams: map[uint16]*inStream{}, resetSent: map[uint32][]uint16{}, rto: sctpRTOInitial}
	var b [12]byte
	rand.Read(b[:])
	s.myTag = binary.BigEndian.Uint32(b[:]) | 1
	s.myTSN = binary.BigEndian.Uint32(b[4:])
	s.reqSeq = s.myTSN
	return s
}

func (s *sctp) packet(tag uint32, chunks ...[]byte) []byte {
	b := make([]byte, 12, 1200)
	binary.BigEndian.PutUint16(b, sctpPort)
	binary.BigEndian.PutUint16(b[2:], sctpPort)
	binary.BigEndian.PutUint32(b[4:], tag)
	for _, c := range chunks {
		b = append(b, c...)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
	}
	binary.LittleEndian.PutUint32(b[8:], crc32.Checksum(b, castagnoli))
	return b
}

func chunk(typ, flags byte, value []byte) []byte {
	c := []byte{typ, flags, 0, 0}
	binary.BigEndian.PutUint16(c[2:], uint16(4+len(value)))
	return append(c, value...)
}

func param(typ uint16, v []byte) []byte {
	p := binary.BigEndian.AppendUint16(nil, typ)
	p = binary.BigEndian.AppendUint16(p, uint16(4+len(v)))
	p = append(p, v...)
	for len(p)%4 != 0 {
		p = append(p, 0)
	}
	return p
}

func (s *sctp) initBody() []byte {
	b := binary.BigEndian.AppendUint32(nil, s.myTag)
	b = binary.BigEndian.AppendUint32(b, sctpWindow)
	b = binary.BigEndian.AppendUint16(b, sctpStreams)
	b = binary.BigEndian.AppendUint16(b, sctpStreams)
	b = binary.BigEndian.AppendUint32(b, s.myTSN)
	b = append(b, param(paramSupportedExt, []byte{ctReconfig, ctForwardTSN})...)
	return append(b, param(paramForwardTSNOK, nil)...)
}

// connect starts the association; the peer does too, and the two INITs
// meet as RFC 9260's section 5.2.1 has it.
func (s *sctp) connect() {
	if s.state != 0 {
		return
	}
	s.state = 1
	s.initPacket = s.packet(0, chunk(ctInit, 0, s.initBody()))
	s.initSent = s.now()
	s.initTries = 1
	s.send(s.initPacket)
}

// abort aborts the association, with the User-Initiated Abort cause
// dcsctp gives as its connection closes.
func (s *sctp) abort() {
	if s.state == 3 || s.state == 2 {
		reason := "Close called"
		v := binary.BigEndian.AppendUint16(nil, causeUserAbort)
		v = binary.BigEndian.AppendUint16(v, uint16(4+len(reason)))
		s.send(s.packet(s.peerTag, chunk(ctAbort, 0, append(v, reason...))))
	}
	s.gone("", 0)
}

const causeUserAbort = 12

func (s *sctp) gone(msg string, cause int) {
	if s.state == 4 {
		return
	}
	was := s.state
	s.state = 4
	if was == 3 && s.down != nil {
		s.down(msg, cause)
	}
}

// abortMessage is what dcsctp says of an ABORT's first cause.
func abortMessage(v []byte) (string, int) {
	if len(v) < 4 {
		return "", 0
	}
	code := int(binary.BigEndian.Uint16(v))
	n := int(binary.BigEndian.Uint16(v[2:]))
	if n < 4 || n > len(v) {
		return "", code
	}
	if code == causeUserAbort {
		return "User-Initiated Abort, reason=" + string(v[4:n]), code
	}
	return "", code
}

// handle takes an SCTP packet.
func (s *sctp) handle(b []byte) {
	if len(b) < 12 || s.state == 4 {
		return
	}
	sum := binary.LittleEndian.Uint32(b[8:])
	c := append([]byte(nil), b...)
	binary.LittleEndian.PutUint32(c[8:], 0)
	if crc32.Checksum(c, castagnoli) != sum {
		return
	}
	tag := binary.BigEndian.Uint32(b[4:])
	hadData := false
	for at := 12; at+4 <= len(b); {
		typ, flags := b[at], b[at+1]
		n := int(binary.BigEndian.Uint16(b[at+2:]))
		if n < 4 || at+n > len(b) {
			return
		}
		v := b[at+4 : at+n]
		at += (n + 3) &^ 3
		if typ == ctInit {
			if tag != 0 {
				return
			}
		} else if tag != s.myTag && !(typ == ctAbort && flags&1 != 0 && tag == s.peerTag) {
			return
		}
		switch typ {
		case ctInit:
			s.gotInit(v)
		case ctInitAck:
			s.gotInitAck(v)
		case ctCookieEcho:
			s.gotCookieEcho(v)
		case ctCookieAck:
			if s.state == 2 {
				s.established()
			}
		case ctData:
			if s.state == 3 {
				s.gotData(flags, v)
				hadData = true
			}
		case ctSack:
			s.gotSack(v)
		case ctHeartbeat:
			s.send(s.packet(s.peerTag, chunk(ctHeartbeatAck, 0, v)))
		case ctAbort:
			s.gone(abortMessage(v))
			return
		case ctShutdown:
			s.send(s.packet(s.peerTag, chunk(ctShutdownAck, 0, nil)))
		case ctShutdownAck:
			s.send(s.packet(s.peerTag, chunk(ctShutdownDone, 0, nil)))
			s.gone("", 0)
		case ctShutdownDone:
			s.gone("", 0)
		case ctForwardTSN:
			s.gotForwardTSN(v)
			hadData = true
		case ctReconfig:
			s.gotReconfig(v)
		default:
			// Unknown chunks: the high bits say whether to go on.
			if typ&0x80 == 0 {
				return
			}
		}
		if s.state == 4 {
			return
		}
	}
	if hadData || s.ackNow {
		s.ackNow = false
		s.send(s.packet(s.peerTag, s.sack()))
	}
	s.flush()
}

type initParams struct {
	tag, window uint32
	out, in     uint16
	tsn         uint32
	cookie      []byte
	forward     bool
}

func parseInit(v []byte) (initParams, bool) {
	var p initParams
	if len(v) < 16 {
		return p, false
	}
	p.tag = binary.BigEndian.Uint32(v)
	p.window = binary.BigEndian.Uint32(v[4:])
	p.out = binary.BigEndian.Uint16(v[8:])
	p.in = binary.BigEndian.Uint16(v[10:])
	p.tsn = binary.BigEndian.Uint32(v[12:])
	for at := 16; at+4 <= len(v); {
		t := binary.BigEndian.Uint16(v[at:])
		n := int(binary.BigEndian.Uint16(v[at+2:]))
		if n < 4 || at+n > len(v) {
			break
		}
		val := v[at+4 : at+n]
		switch t {
		case paramStateCookie:
			p.cookie = val
		case paramForwardTSNOK:
			p.forward = true
		case paramSupportedExt:
			if slices.Contains(val, ctForwardTSN) {
				p.forward = true
			}
		}
		at += (n + 3) &^ 3
	}
	return p, p.tag != 0
}

func (s *sctp) adopt(p initParams) {
	s.peerTag, s.peerTSN, s.peerWindow = p.tag, p.tsn, p.window
	s.peerStreams = int(min(p.out, p.in))
	s.forwardOK = p.forward
	s.cumTSN = p.tsn - 1
	s.advanced = s.myTSN - 1
}

// gotInit answers an INIT with an INIT ACK, with the same tag and TSN an
// INIT of ours had, and a cookie that names the peer's.
func (s *sctp) gotInit(v []byte) {
	p, ok := parseInit(v)
	if !ok {
		return
	}
	s.cookie = make([]byte, 32)
	rand.Read(s.cookie)
	if s.state < 2 {
		s.adopt(p)
	}
	body := s.initBody()
	body = append(body, param(paramStateCookie, s.cookie)...)
	s.send(s.packet(p.tag, chunk(ctInitAck, 0, body)))
}

func (s *sctp) gotInitAck(v []byte) {
	if s.state != 1 {
		return
	}
	p, ok := parseInit(v)
	if !ok || p.cookie == nil {
		return
	}
	s.adopt(p)
	s.peerCookie = append([]byte(nil), p.cookie...)
	s.state = 2
	s.initSent = s.now()
	s.initTries = 1
	s.initPacket = s.packet(s.peerTag, chunk(ctCookieEcho, 0, s.peerCookie))
	s.send(s.initPacket)
}

func (s *sctp) gotCookieEcho(v []byte) {
	if s.cookie == nil || string(v) != string(s.cookie) {
		return
	}
	s.send(s.packet(s.peerTag, chunk(ctCookieAck, 0, nil)))
	if s.state != 3 {
		s.established()
	}
}

func (s *sctp) established() {
	s.state = 3
	s.initPacket = nil
	if s.up != nil {
		s.up()
	}
}

// ── sending ───────────────────────────────────────────────────────────

// Send queues a message on stream sid. maxRetx < 0 and lifetime 0 make it
// reliable; size is what sent reports once it is out, -1 for nothing.
func (s *sctp) Send(sid uint16, ppid uint32, data []byte, unordered bool, maxRetx int, lifetime time.Duration, size int) {
	if s.state == 4 {
		return
	}
	m := &outMsg{maxRetx: maxRetx, lifetime: lifetime, created: s.now(), size: size}
	var ssn uint16
	if !unordered {
		ssn = s.outSSN[sid]
		s.outSSN[sid] = ssn + 1
	}
	for off := 0; off == 0 || off < len(data); {
		n := min(len(data)-off, sctpMaxPayload)
		var flags byte
		if unordered {
			flags |= 4
		}
		if off == 0 {
			flags |= 2
		}
		if off+n == len(data) {
			flags |= 1
		}
		c := &outChunk{sid: sid, ssn: ssn, ppid: ppid, flags: flags, data: data[off : off+n], msg: m}
		m.chunks = append(m.chunks, c)
		s.queue = append(s.queue, c)
		off += n
		if n == 0 {
			break
		}
	}
	s.flush()
}

func (s *sctp) outstanding() int {
	n := 0
	for _, c := range s.inflight {
		if !c.acked && !c.abandoned {
			n += len(c.data)
		}
	}
	return n
}

func (c *outChunk) encode() []byte {
	v := binary.BigEndian.AppendUint32(nil, c.tsn)
	v = binary.BigEndian.AppendUint16(v, c.sid)
	v = binary.BigEndian.AppendUint16(v, c.ssn)
	v = binary.BigEndian.AppendUint32(v, c.ppid)
	return chunk(ctData, c.flags, append(v, c.data...))
}

// flush sends what the peer's window takes of the queue, and the resets
// whose streams have sent all they had.
func (s *sctp) flush() {
	if s.state != 3 {
		return
	}
	s.abandonExpired()
	room := int(s.peerWindow) - s.outstanding()
	room = min(room, sctpMaxBurst)
	var pkt [][]byte
	size := 12
	out := func() {
		if len(pkt) > 0 {
			s.send(s.packet(s.peerTag, pkt...))
			pkt, size = nil, 12
		}
	}
	now := s.now()
	for len(s.queue) > 0 && (room > 0 || s.outstanding() == 0) {
		c := s.queue[0]
		s.queue = s.queue[1:]
		if c.msg.abandonedNow(now) {
			continue
		}
		c.tsn = s.myTSN
		s.myTSN++
		c.sent, c.first, c.sends = now, now, 1
		s.inflight = append(s.inflight, c)
		e := c.encode()
		if size+len(e) > 1200-13-24 {
			out()
		}
		pkt = append(pkt, e)
		size += (len(e) + 3) &^ 3
		room -= len(c.data)
		if c.flags&1 != 0 && !c.msg.announced {
			c.msg.announced = true
			if s.sent != nil {
				s.sent(c.sid, c.msg.size)
			}
		}
	}
	out()
	if len(s.inflight) > 0 && s.t3.IsZero() {
		s.t3 = now.Add(s.rto)
	}
	s.sendForwardTSN()
	s.sendResets()
}

func (m *outMsg) abandonedNow(now time.Time) bool {
	if m.lifetime > 0 && now.Sub(m.created) > m.lifetime {
		for _, c := range m.chunks {
			c.abandoned = true
		}
		return true
	}
	return slices.ContainsFunc(m.chunks, func(c *outChunk) bool { return c.abandoned })
}

func (s *sctp) abandonExpired() {
	now := s.now()
	for _, c := range s.inflight {
		if !c.acked && !c.abandoned {
			c.msg.abandonedNow(now)
		}
	}
}

func (s *sctp) gotSack(v []byte) {
	if len(v) < 12 || s.state != 3 {
		return
	}
	cum := binary.BigEndian.Uint32(v)
	s.peerWindow = binary.BigEndian.Uint32(v[4:])
	gaps := int(binary.BigEndian.Uint16(v[8:]))
	now := s.now()
	progressed := false
	var newest *outChunk
	for _, c := range s.inflight {
		if !c.acked && !tsnLess(cum, c.tsn) {
			c.acked = true
			progressed = true
			if c.sends == 1 && (newest == nil || tsnLess(newest.tsn, c.tsn)) {
				newest = c
			}
		}
	}
	var highest uint32 = cum
	for i := range gaps {
		at := 12 + 4*i
		if at+4 > len(v) {
			break
		}
		start, end := cum+uint32(binary.BigEndian.Uint16(v[at:])), cum+uint32(binary.BigEndian.Uint16(v[at+2:]))
		for _, c := range s.inflight {
			if !c.acked && !tsnLess(c.tsn, start) && !tsnLess(end, c.tsn) {
				c.acked = true
				progressed = true
			}
		}
		if tsnLess(highest, end) {
			highest = end
		}
	}
	if newest != nil {
		s.measure(now.Sub(newest.sent))
	}
	// Fast retransmit: a chunk reported missing three times.
	var again []*outChunk
	for _, c := range s.inflight {
		if !c.acked && !c.abandoned && tsnLess(c.tsn, highest) {
			c.missed++
			if c.missed == 3 {
				again = append(again, c)
			}
		}
	}
	s.inflight = slices.DeleteFunc(s.inflight, func(c *outChunk) bool { return c.acked && !tsnLess(cum, c.tsn) })
	if tsnLess(s.advanced, cum) {
		s.advanced = cum
	}
	if progressed {
		if len(s.inflight) == 0 {
			s.t3 = time.Time{}
		} else {
			s.t3 = now.Add(s.rto)
		}
	}
	s.retransmit(again)
	s.sendResets()
}

func (s *sctp) measure(r time.Duration) {
	if s.srtt == 0 {
		s.srtt, s.rttvar = r, r/2
	} else {
		d := s.srtt - r
		if d < 0 {
			d = -d
		}
		s.rttvar = (3*s.rttvar + d) / 4
		s.srtt = (7*s.srtt + r) / 8
	}
	s.rto = min(max(s.srtt+4*s.rttvar, sctpRTOMin), sctpRTOMax)
}

// retransmit sends chunks again, abandoning those of messages out of
// retransmissions.
func (s *sctp) retransmit(cs []*outChunk) {
	now := s.now()
	var pkt [][]byte
	size := 12
	for _, c := range cs {
		if c.acked || c.abandoned {
			continue
		}
		if c.msg.maxRetx >= 0 && c.sends > c.msg.maxRetx || c.msg.abandonedNow(now) {
			for _, x := range c.msg.chunks {
				x.abandoned = true
			}
			continue
		}
		c.sends++
		c.sent = now
		c.missed = 0
		e := c.encode()
		if size+len(e) > 1200-13-24 {
			s.send(s.packet(s.peerTag, pkt...))
			pkt, size = nil, 12
		}
		pkt = append(pkt, e)
		size += (len(e) + 3) &^ 3
	}
	if len(pkt) > 0 {
		s.send(s.packet(s.peerTag, pkt...))
	}
	s.sendForwardTSN()
}

// sendForwardTSN moves the peer past abandoned chunks.
func (s *sctp) sendForwardTSN() {
	if !s.forwardOK {
		return
	}
	adv := s.advanced
	type ss struct{ sid, ssn uint16 }
	var skip []ss
	for _, c := range s.inflight {
		if c.tsn != adv+1 {
			break
		}
		if !c.abandoned && !c.acked {
			break
		}
		adv = c.tsn
		if c.abandoned && c.flags&4 == 0 {
			skip = append(skip, ss{c.sid, c.ssn})
		}
	}
	if adv == s.advanced {
		return
	}
	for _, c := range s.inflight {
		if !tsnLess(adv, c.tsn) {
			c.acked = true
		}
	}
	s.inflight = slices.DeleteFunc(s.inflight, func(c *outChunk) bool { return !tsnLess(adv, c.tsn) })
	s.advanced = adv
	v := binary.BigEndian.AppendUint32(nil, adv)
	seen := map[uint16]uint16{}
	for _, x := range skip {
		seen[x.sid] = x.ssn
	}
	for sid, ssn := range seen {
		v = binary.BigEndian.AppendUint16(v, sid)
		v = binary.BigEndian.AppendUint16(v, ssn)
	}
	s.send(s.packet(s.peerTag, chunk(ctForwardTSN, 0, v)))
	if len(s.inflight) == 0 {
		s.t3 = time.Time{}
	}
}

// tick runs the timers, and is when it next has something to do.
func (s *sctp) tick() time.Time {
	now := s.now()
	switch s.state {
	case 1, 2:
		wait := min(sctpRTOInitial<<(s.initTries-1), sctpRTOMax)
		if now.Sub(s.initSent) >= wait {
			if s.initTries >= sctpInitRetries {
				s.gone("", 0)
				return time.Time{}
			}
			s.initTries++
			s.initSent = now
			s.send(s.initPacket)
			wait = min(sctpRTOInitial<<(s.initTries-1), sctpRTOMax)
		}
		return s.initSent.Add(wait)
	case 3:
		if !s.t3.IsZero() && !now.Before(s.t3) {
			s.rto = min(2*s.rto, sctpRTOMax)
			var all []*outChunk
			for _, c := range s.inflight {
				if !c.acked {
					all = append(all, c)
				}
			}
			s.retransmit(all)
			s.t3 = time.Time{}
			if len(s.inflight) > 0 {
				s.t3 = now.Add(s.rto)
			}
			s.flush()
		}
		next := s.t3
		if len(s.resetting) > 0 || len(s.resetSent) > 0 {
			if !s.resetAt.IsZero() && !now.Before(s.resetAt.Add(s.rto)) {
				s.resendResets()
			}
			if !s.resetAt.IsZero() && (next.IsZero() || s.resetAt.Add(s.rto).Before(next)) {
				next = s.resetAt.Add(s.rto)
			}
		}
		return next
	}
	return time.Time{}
}

// ── receiving ─────────────────────────────────────────────────────────

func (s *sctp) gotData(flags byte, v []byte) {
	if len(v) < 12 {
		return
	}
	tsn := binary.BigEndian.Uint32(v)
	c := inChunk{sid: binary.BigEndian.Uint16(v[4:]), ssn: binary.BigEndian.Uint16(v[6:]), ppid: binary.BigEndian.Uint32(v[8:]),
		flags: flags, data: append([]byte(nil), v[12:]...)}
	if !tsnLess(s.cumTSN, tsn) || s.above[tsn] {
		s.dups = append(s.dups, tsn)
		return
	}
	if s.buffered+len(c.data) > sctpWindow || tsn-s.cumTSN > 1<<16 {
		return
	}
	if tsn != s.cumTSN+1 {
		s.ackNow = true
	}
	s.above[tsn] = true
	s.frags[tsn] = c
	s.buffered += len(c.data)
	for s.above[s.cumTSN+1] {
		s.cumTSN++
		delete(s.above, s.cumTSN)
	}
	s.assemble(tsn)
	s.checkPeerResets()
}

// assemble delivers the message chunk tsn completes, if any, and the
// ordered ones it lets through.
func (s *sctp) assemble(tsn uint32) {
	c, ok := s.frags[tsn]
	if !ok {
		return
	}
	first := tsn
	for s.frags[first].flags&2 == 0 {
		p, ok := s.frags[first-1]
		if !ok || p.sid != c.sid || p.flags&4 != c.flags&4 || p.flags&4 == 0 && p.ssn != c.ssn {
			return
		}
		first--
	}
	last := tsn
	for s.frags[last].flags&1 == 0 {
		n, ok := s.frags[last+1]
		if !ok || n.sid != c.sid || n.flags&4 != c.flags&4 || n.flags&4 == 0 && n.ssn != c.ssn {
			return
		}
		last++
	}
	var data []byte
	for t := first; ; t++ {
		f := s.frags[t]
		data = append(data, f.data...)
		s.buffered -= len(f.data)
		delete(s.frags, t)
		if t == last {
			break
		}
	}
	if c.flags&4 != 0 {
		s.deliver(c.sid, c.ppid, data)
		return
	}
	st := s.stream(c.sid)
	if c.ssn != st.next && int16(c.ssn-st.next) < 0 {
		return
	}
	st.pending[c.ssn] = inMsg{c.ppid, data}
	s.drain(c.sid, st)
}

func (s *sctp) stream(sid uint16) *inStream {
	st := s.streams[sid]
	if st == nil {
		st = &inStream{pending: map[uint16]inMsg{}}
		s.streams[sid] = st
	}
	return st
}

func (s *sctp) drain(sid uint16, st *inStream) {
	for {
		m, ok := st.pending[st.next]
		if !ok {
			return
		}
		delete(st.pending, st.next)
		st.next++
		s.deliver(sid, m.ppid, m.data)
	}
}

func (s *sctp) sack() []byte {
	v := binary.BigEndian.AppendUint32(nil, s.cumTSN)
	v = binary.BigEndian.AppendUint32(v, uint32(max(sctpWindow-s.buffered, 0)))
	var tsns []uint32
	for t := range s.above {
		tsns = append(tsns, t)
	}
	slices.SortFunc(tsns, func(a, b uint32) int { return int(int32(a - b)) })
	type gap struct{ start, end uint16 }
	var gaps []gap
	for _, t := range tsns {
		off := uint16(t - s.cumTSN)
		if n := len(gaps); n > 0 && gaps[n-1].end+1 == off {
			gaps[n-1].end = off
		} else if len(gaps) < 64 {
			gaps = append(gaps, gap{off, off})
		}
	}
	dups := s.dups
	if len(dups) > 32 {
		dups = dups[:32]
	}
	s.dups = nil
	v = binary.BigEndian.AppendUint16(v, uint16(len(gaps)))
	v = binary.BigEndian.AppendUint16(v, uint16(len(dups)))
	for _, g := range gaps {
		v = binary.BigEndian.AppendUint16(v, g.start)
		v = binary.BigEndian.AppendUint16(v, g.end)
	}
	for _, d := range dups {
		v = binary.BigEndian.AppendUint32(v, d)
	}
	return chunk(ctSack, 0, v)
}

func (s *sctp) gotForwardTSN(v []byte) {
	if len(v) < 4 {
		return
	}
	to := binary.BigEndian.Uint32(v)
	if !tsnLess(s.cumTSN, to) {
		s.ackNow = true
		return
	}
	for t := range s.frags {
		if !tsnLess(to, t) {
			s.buffered -= len(s.frags[t].data)
			delete(s.frags, t)
		}
	}
	for t := range s.above {
		if !tsnLess(to, t) {
			delete(s.above, t)
		}
	}
	s.cumTSN = to
	for s.above[s.cumTSN+1] {
		s.cumTSN++
		delete(s.above, s.cumTSN)
	}
	for at := 4; at+4 <= len(v); at += 4 {
		sid, ssn := binary.BigEndian.Uint16(v[at:]), binary.BigEndian.Uint16(v[at+2:])
		st := s.stream(sid)
		for k := range st.pending {
			if int16(k-ssn) <= 0 {
				delete(st.pending, k)
			}
		}
		if int16(ssn-st.next) >= 0 {
			st.next = ssn + 1
		}
		s.drain(sid, st)
	}
	// Chunks past the new point may now make messages.
	for t := range s.frags {
		s.assemble(t)
	}
	s.checkPeerResets()
}

// ── stream resets ─────────────────────────────────────────────────────

// ResetStream resets stream sid's outgoing direction once what it has
// queued is out, as a data channel closes.
func (s *sctp) ResetStream(sid uint16) {
	if !slices.Contains(s.resetting, sid) {
		s.resetting = append(s.resetting, sid)
	}
	s.flush()
}

func (s *sctp) sendResets() {
	if s.state != 3 || len(s.resetting) == 0 || len(s.resetSent) > 0 {
		return
	}
	var ready []uint16
	for _, sid := range s.resetting {
		busy := slices.ContainsFunc(s.queue, func(c *outChunk) bool { return c.sid == sid }) ||
			slices.ContainsFunc(s.inflight, func(c *outChunk) bool { return c.sid == sid && !c.acked && !c.abandoned })
		if !busy {
			ready = append(ready, sid)
		}
	}
	if len(ready) == 0 {
		return
	}
	s.resetting = slices.DeleteFunc(s.resetting, func(x uint16) bool { return slices.Contains(ready, x) })
	seq := s.reqSeq
	s.reqSeq++
	s.resetSent[seq] = ready
	s.resetAt = s.now()
	s.send(s.packet(s.peerTag, s.resetRequest(seq, ready)))
}

func (s *sctp) resetRequest(seq uint32, sids []uint16) []byte {
	v := binary.BigEndian.AppendUint32(nil, seq)
	v = binary.BigEndian.AppendUint32(v, s.peerReqSeq-1)
	v = binary.BigEndian.AppendUint32(v, s.myTSN-1)
	for _, sid := range sids {
		v = binary.BigEndian.AppendUint16(v, sid)
	}
	return chunk(ctReconfig, 0, param(paramOutgoingReset, v))
}

func (s *sctp) resendResets() {
	s.resetAt = s.now()
	for seq, sids := range s.resetSent {
		s.send(s.packet(s.peerTag, s.resetRequest(seq, sids)))
	}
}

func (s *sctp) gotReconfig(v []byte) {
	for at := 0; at+4 <= len(v); {
		t := binary.BigEndian.Uint16(v[at:])
		n := int(binary.BigEndian.Uint16(v[at+2:]))
		if n < 4 || at+n > len(v) {
			return
		}
		p := v[at+4 : at+n]
		at += (n + 3) &^ 3
		switch t {
		case paramOutgoingReset:
			if len(p) < 12 {
				continue
			}
			r := peerReset{seq: binary.BigEndian.Uint32(p), lastTSN: binary.BigEndian.Uint32(p[8:])}
			for i := 12; i+2 <= len(p); i += 2 {
				r.sids = append(r.sids, binary.BigEndian.Uint16(p[i:]))
			}
			if r.seq != s.peerReqSeq && s.peerReqSeq != 0 && tsnLess(r.seq, s.peerReqSeq) {
				// A request we answered already.
				s.respond(r.seq, reconfigDone)
				continue
			}
			s.peerReqSeq = r.seq + 1
			s.peerResets = append(s.peerResets, r)
			s.checkPeerResets()
			if len(s.peerResets) > 0 {
				s.respond(r.seq, reconfigInProgress)
			}
		case paramReconfigResults:
			if len(p) < 8 {
				continue
			}
			seq, result := binary.BigEndian.Uint32(p), binary.BigEndian.Uint32(p[4:])
			sids, ok := s.resetSent[seq]
			if !ok {
				continue
			}
			if result == reconfigInProgress {
				continue
			}
			delete(s.resetSent, seq)
			if result == reconfigDone {
				for _, sid := range sids {
					s.outSSN[sid] = 0
					if s.resetOK != nil {
						s.resetOK(sid)
					}
				}
			}
			s.sendResets()
		}
	}
}

func (s *sctp) respond(seq, result uint32) {
	v := binary.BigEndian.AppendUint32(nil, seq)
	v = binary.BigEndian.AppendUint32(v, result)
	s.send(s.packet(s.peerTag, chunk(ctReconfig, 0, param(paramReconfigResults, v))))
}

// checkPeerResets performs the peer's resets whose data has all come.
func (s *sctp) checkPeerResets() {
	for len(s.peerResets) > 0 {
		r := s.peerResets[0]
		if tsnLess(s.cumTSN, r.lastTSN) {
			return
		}
		s.peerResets = s.peerResets[1:]
		for _, sid := range r.sids {
			delete(s.streams, sid)
			if s.reset != nil {
				s.reset(sid)
			}
		}
		s.respond(r.seq, reconfigDone)
	}
}

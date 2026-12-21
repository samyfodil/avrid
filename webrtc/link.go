package webrtc

import (
	"encoding/binary"
	"net"
	"net/netip"
	"time"
	"unicode/utf8"
)

// Event is what a link tells its connection, from the link's goroutine.
type Event struct {
	Kind  int
	State string
	// Channel is the handle of the data channel it is about.
	Channel int
	ID      int
	Data    []byte
	Binary  bool
	Size    int
	// Open is the remote channel an EvRemoteChannel announces.
	Open *ChannelParams
	Err  bool
	// Detail is the RTCErrorDetailType of a channel's error, or "update" on
	// an EvSelectedPair whose remote the signaled candidate replaced.
	Detail string
	// Local and Remote are the selected pair's candidates, as
	// RTCIceCandidate.candidate has them.
	Local, Remote string
	// Candidate is the candidate an EvCandidate gathered, whose State is
	// the URL of the server it came from. An EvCandidateError's State is
	// the server's URL, ID its error code, Detail its text and Size the
	// host candidate's port.
	Candidate *Candidate
}

// Event kinds.
const (
	EvIceState = iota
	EvSelectedPair
	EvDtlsState
	EvSctpState
	EvChannelID
	EvChannelOpen
	EvRemoteChannel
	EvMessage
	EvSent
	EvChannelClosing
	EvChannelClosed
	EvCandidate
	EvCandidateError
	// EvGatherDone tells that no binding request Gather started is left.
	EvGatherDone
)

// ChannelParams are a data channel's parameters, as createDataChannel
// gives them or a DATA_CHANNEL_OPEN does.
type ChannelParams struct {
	Label, Protocol string
	Ordered         bool
	// MaxRetransmits and MaxLifetime (in ms) are -1 where unset.
	MaxRetransmits int
	MaxLifetime    int
	Priority       uint16
	Negotiated     bool
	// ID is the stream id, -1 to pick one once the DTLS role is known.
	ID int
}

type channel struct {
	handle int
	p      ChannelParams
	sid    int
	state  string // connecting, open, closing, closed
	acked  bool
	// localReset and remoteReset are set as each direction's stream is
	// reset.
	localReset, remoteReset bool
	closing                 bool
}

// LinkParams are what the descriptions give a link once both are set.
type LinkParams struct {
	LocalUfrag, LocalPwd   string
	RemoteUfrag, RemotePwd string
	Controlling            bool
	DTLSClient             bool
	RemoteFingerprint      *Fingerprint
	SCTP                   bool
	// MaxMessageSize is the largest message the peer takes, 0 for any.
	MaxMessageSize int
	Candidates     []*Candidate
}

type packet struct {
	s    *hostSocket
	from netip.AddrPort
	b    []byte
}

// Link is a connection's network side: its sockets, ICE, DTLS, SCTP and
// data channels, which one goroutine of its own runs. Its methods may be
// called from any goroutine; OnEvent is called from the link's.
type Link struct {
	OnEvent func(Event)

	cmds chan func()
	pkts chan packet
	quit chan struct{}
	done chan struct{}

	now       time.Time
	tieBreak  uint64
	sockets   []*hostSocket
	ice       ice
	dtls      *dtls
	sctp      *sctp
	cert      *Certificate
	lastCheck time.Time
	params    *LinkParams
	channels  []*channel
	nextID    int
	running   bool
	closed    bool
	remotes   int
	early     []*Candidate
	held      [][]byte
	sctpState string
	// bindings are the STUN binding requests under way, and gathering
	// how many requests Gather started have not ended.
	bindings  []*binding
	gathering int
}

func newLink(cert *Certificate) *Link {
	l := &Link{cert: cert, tieBreak: RandomUint64(), cmds: make(chan func(), 256), pkts: make(chan packet, 256),
		quit: make(chan struct{}), done: make(chan struct{}), sctpState: "new"}
	l.ice = ice{t: l, tieBreaker: l.tieBreak, pending: map[[12]byte]icePing{}, state: IceNew}
	return l
}

func (l *Link) event(e Event) {
	if l.OnEvent != nil {
		l.OnEvent(e)
	}
}

// do runs f on the link's goroutine.
func (l *Link) do(f func()) {
	l.ensure()
	select {
	case l.cmds <- f:
	case <-l.done:
	}
}

func (l *Link) ensure() {
	if !l.running {
		l.running = true
		go l.run()
	}
}

func (l *Link) run() {
	defer close(l.done)
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		select {
		case f := <-l.cmds:
			l.now = time.Now()
			f()
		case p := <-l.pkts:
			l.now = time.Now()
			l.packet(p)
		case <-timer.C:
			l.now = time.Now()
		case <-l.quit:
			return
		}
		if l.closed {
			return
		}
		next := l.tick()
		timer.Reset(max(time.Until(next), time.Millisecond))
	}
}

func (l *Link) tick() time.Time {
	next := l.tickBindings()
	if l.params != nil {
		next = minTime(next, l.ice.tick())
	}
	if l.dtls != nil {
		if t := l.dtls.tick(); !t.IsZero() {
			next = minTime(next, t)
		}
	}
	if l.sctp != nil {
		if t := l.sctp.tick(); !t.IsZero() {
			next = minTime(next, t)
		}
	}
	return next
}

func (l *Link) clock() time.Time { return l.now }

// addSocket starts reading s, pairing it with the remote candidates.
func (l *Link) addSocket(s *hostSocket) {
	l.sockets = append(l.sockets, s)
	for _, r := range l.ice.remotes {
		l.ice.pair(s, r)
	}
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := s.conn.ReadFromUDPAddrPort(buf)
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					continue
				}
				return
			}
			p := packet{s, netip.AddrPortFrom(from.Addr().Unmap(), from.Port()), append([]byte(nil), buf[:n]...)}
			select {
			case l.pkts <- p:
			case <-l.done:
				return
			}
		}
	}()
}

func (l *Link) write(p *icePair, b []byte) { p.local.conn.WriteToUDPAddrPort(b, p.remote.addr) }

func (l *Link) writeTo(s *hostSocket, to netip.AddrPort, b []byte) { s.conn.WriteToUDPAddrPort(b, to) }

func (l *Link) roleChanged() {}

// resolveMDNS resolves a .local name another process gave: not yet, so
// such a candidate pairs only once its checks come.
func (l *Link) resolveMDNS(string) (netip.Addr, bool) { return netip.Addr{}, false }

func (l *Link) packet(p packet) {
	b := p.b
	switch {
	case isStun(b):
		if m, err := parseStun(b); err == nil && l.bindingResponse(p.s, m) {
			break
		}
		l.ice.stun(p.s, p.from, b)
	case len(b) > 0 && b[0] >= 20 && b[0] <= 63:
		if !l.ice.received(p.s, p.from, len(b)) || l.dtls == nil {
			break
		}
		if !l.dtls.started {
			// DTLS starts once ICE is writable; what comes before waits.
			if len(l.held) < 8 {
				l.held = append(l.held, b)
			}
			break
		}
		l.dtls.handle(b)
	}
	l.connect()
}

// Start starts connecting with what both descriptions give.
func (l *Link) Start(p LinkParams) {
	l.do(func() {
		if l.params != nil {
			// Descriptions after the first may restart ICE with new
			// credentials, which the new candidates' checks use.
			l.ice.localUfrag, l.ice.localPwd = p.LocalUfrag, p.LocalPwd
			l.ice.setRemoteCreds(p.RemoteUfrag, p.RemotePwd)
			for _, c := range p.Candidates {
				l.ice.addRemote(c)
			}
			l.ice.update()
			return
		}
		l.params = &p
		l.ice.localUfrag, l.ice.localPwd = p.LocalUfrag, p.LocalPwd
		l.ice.setRemoteCreds(p.RemoteUfrag, p.RemotePwd)
		l.ice.setRole(p.Controlling)
		for _, c := range append(p.Candidates, l.early...) {
			l.ice.addRemote(c)
		}
		l.early = nil
		d := newDTLS(p.DTLSClient, l.cert, l.clock)
		d.remoteFP = p.RemoteFingerprint
		d.send = func(b []byte) {
			if s := l.ice.selected; s != nil {
				s.bytesSent += int64(len(b))
				s.pktsSent++
				s.lastSent = l.now
				l.write(s, b)
			}
		}
		d.changed = func(st string) {
			e := Event{Kind: EvDtlsState, State: st}
			if st == DtlsConnected {
				e.Data = d.peerCertDER
			}
			l.event(e)
			if st == DtlsConnected {
				l.dtlsUp()
			} else if st == DtlsClosed || st == DtlsFailed {
				l.sctpGone(st == DtlsFailed, "", 0)
			}
		}
		l.dtls = d
		l.assignIDs()
		l.ice.update()
	})
}

// AddRemoteCandidate adds a candidate addIceCandidate gives.
func (l *Link) AddRemoteCandidate(c *Candidate) {
	l.do(func() {
		if l.params != nil {
			l.ice.addRemote(c)
			l.ice.update()
		} else {
			l.early = append(l.early, c)
		}
	})
}

// connect starts DTLS once ICE has a pair: a client says hello, a server
// waits for one.
func (l *Link) connect() {
	if l.dtls != nil && !l.dtls.started && l.ice.selected != nil {
		l.dtls.start()
		held := l.held
		l.held = nil
		for _, b := range held {
			l.dtls.handle(b)
		}
	}
}

func (l *Link) dtlsUp() {
	if !l.params.SCTP || l.sctp != nil {
		return
	}
	s := newSCTP(l.clock)
	s.send = func(b []byte) { l.dtls.Write(b) }
	s.deliver = l.deliver
	s.sent = func(sid uint16, size int) {
		if c := l.bySid(int(sid)); c != nil && size >= 0 {
			l.event(Event{Kind: EvSent, Channel: c.handle, Size: size})
		}
	}
	s.reset = l.remoteReset
	s.resetOK = l.localResetDone
	s.up = l.sctpUp
	s.down = func(msg string, cause int) { l.sctpGone(cause != 0, msg, cause) }
	l.sctp = s
	l.dtls.deliver = s.handle
	s.connect()
}

// sctpUp opens the channels, then says the association is up, as Chrome
// tells them in that order.
func (l *Link) sctpUp() {
	l.sctpState = "connected"
	for _, c := range l.channels {
		if c.state == "connecting" && c.sid >= 0 {
			l.openChannel(c, true)
		}
	}
	l.event(Event{Kind: EvSctpState, State: "connected"})
}

// sctpGone closes the channels, then says the association is gone; an
// abort's message and cause go with the channels' errors.
func (l *Link) sctpGone(failed bool, msg string, cause int) {
	if l.sctpState == "closed" {
		return
	}
	l.sctpState = "closed"
	for _, c := range l.channels {
		if c.state != "closed" {
			if c.state == "open" || c.state == "connecting" {
				l.event(Event{Kind: EvChannelClosing, Channel: c.handle})
			}
			c.state = "closed"
			l.event(Event{Kind: EvChannelClosed, Channel: c.handle, Err: failed, State: msg, Size: cause, Detail: "sctp-failure"})
		}
	}
	l.event(Event{Kind: EvSctpState, State: "closed"})
}

// ── data channels ─────────────────────────────────────────────────────

func (l *Link) bySid(sid int) *channel {
	for _, c := range l.channels {
		if c.sid == sid && c.state != "closed" {
			return c
		}
	}
	return nil
}

// assignIDs gives the channels created without one a stream id: even
// for the DTLS client, odd for the server, the lowest free.
func (l *Link) assignIDs() {
	if l.params == nil || l.dtls == nil {
		return
	}
	for _, c := range l.channels {
		if c.sid >= 0 {
			continue
		}
		id := 1
		if l.dtls.client {
			id = 0
		}
		for ; id < 65535; id += 2 {
			if l.bySid(id) == nil {
				break
			}
		}
		if id >= 65535 {
			c.state = "closed"
			l.event(Event{Kind: EvChannelClosed, Channel: c.handle, Err: true})
			continue
		}
		c.sid = id
		l.event(Event{Kind: EvChannelID, Channel: c.handle, ID: id})
	}
}

// CreateChannel makes a data channel, which opens once the association
// is up; handle names it in the link's events.
//
// It reports whether the channel opened at once, on an association
// already up: then no EvChannelOpen comes for it, and the caller tells of
// its opening in turn with what else it does, as Chrome queues it.
func (l *Link) CreateChannel(handle int, p ChannelParams) bool {
	opened := make(chan bool, 1)
	l.do(func() {
		c := &channel{handle: handle, p: p, sid: p.ID, state: "connecting"}
		l.channels = append(l.channels, c)
		if c.sid < 0 {
			l.assignIDs()
		}
		up := l.sctpState == "connected" && c.sid >= 0
		if up {
			l.openChannel(c, false)
		}
		opened <- up
	})
	select {
	case up := <-opened:
		return up
	case <-l.done:
		return false
	}
}

func (l *Link) openChannel(c *channel, tell bool) {
	if c.p.Negotiated {
		c.acked = true
	} else {
		l.sctp.Send(uint16(c.sid), ppidDCEP, dcepOpen(c.p), false, -1, 0, -1)
	}
	c.state = "open"
	if tell {
		l.event(Event{Kind: EvChannelOpen, Channel: c.handle})
	}
}

const (
	ppidDCEP        = 50
	ppidString      = 51
	ppidBinary      = 53
	ppidStringEmpty = 56
	ppidBinaryEmpty = 57

	dcepAck   = 2
	dcepOpen_ = 3
)

func channelType(p ChannelParams) (byte, uint32) {
	var t byte
	var v uint32
	switch {
	case p.MaxRetransmits >= 0:
		t, v = 1, uint32(p.MaxRetransmits)
	case p.MaxLifetime >= 0:
		t, v = 2, uint32(p.MaxLifetime)
	}
	if !p.Ordered {
		t |= 0x80
	}
	return t, v
}

func dcepOpen(p ChannelParams) []byte {
	t, v := channelType(p)
	b := []byte{dcepOpen_, t}
	b = binary.BigEndian.AppendUint16(b, p.Priority)
	b = binary.BigEndian.AppendUint32(b, v)
	b = binary.BigEndian.AppendUint16(b, uint16(len(p.Label)))
	b = binary.BigEndian.AppendUint16(b, uint16(len(p.Protocol)))
	return append(append(b, p.Label...), p.Protocol...)
}

func parseDcepOpen(b []byte) (ChannelParams, bool) {
	var p ChannelParams
	if len(b) < 12 || b[0] != dcepOpen_ {
		return p, false
	}
	t := b[1]
	p.Priority = binary.BigEndian.Uint16(b[2:])
	v := binary.BigEndian.Uint32(b[4:])
	ll, pl := int(binary.BigEndian.Uint16(b[8:])), int(binary.BigEndian.Uint16(b[10:]))
	if 12+ll+pl > len(b) {
		return p, false
	}
	p.Label, p.Protocol = string(b[12:12+ll]), string(b[12+ll:12+ll+pl])
	p.Ordered = t&0x80 == 0
	p.MaxRetransmits, p.MaxLifetime = -1, -1
	switch t & 0x7f {
	case 1:
		p.MaxRetransmits = int(min(v, 65535))
	case 2:
		p.MaxLifetime = int(min(v, 65535))
	}
	return p, true
}

func (l *Link) deliver(sid uint16, ppid uint32, data []byte) {
	c := l.bySid(int(sid))
	switch ppid {
	case ppidDCEP:
		if len(data) == 0 {
			return
		}
		switch data[0] {
		case dcepOpen_:
			p, ok := parseDcepOpen(data)
			if !ok || c != nil {
				return
			}
			p.ID = int(sid)
			l.remotes--
			nc := &channel{handle: l.remotes, p: p, sid: int(sid), state: "open", acked: true}
			l.channels = append(l.channels, nc)
			l.sctp.Send(sid, ppidDCEP, []byte{dcepAck}, false, -1, 0, 1)
			l.event(Event{Kind: EvRemoteChannel, Channel: nc.handle, ID: int(sid), Open: &p})
		case dcepAck:
			if c != nil {
				c.acked = true
			}
		}
		return
	}
	if c == nil || c.state != "open" {
		return
	}
	switch ppid {
	case ppidString:
		if !utf8.Valid(data) {
			data = []byte(string([]rune(string(data))))
		}
		l.event(Event{Kind: EvMessage, Channel: c.handle, ID: c.sid, Data: data})
	case ppidStringEmpty:
		l.event(Event{Kind: EvMessage, Channel: c.handle, ID: c.sid})
	case ppidBinary:
		l.event(Event{Kind: EvMessage, Channel: c.handle, ID: c.sid, Data: data, Binary: true})
	case ppidBinaryEmpty:
		l.event(Event{Kind: EvMessage, Channel: c.handle, ID: c.sid, Binary: true})
	}
}

// Send sends a message on a channel.
func (l *Link) Send(handle int, data []byte, binary bool) {
	l.do(func() {
		c := l.byHandle(handle)
		if c == nil || c.state != "open" || l.sctp == nil {
			return
		}
		if max := l.params.MaxMessageSize; max > 0 && len(data) > max {
			// dcsctp refuses it, and the channel closes at once, as
			// SctpDataChannel does on a failure to send.
			c.state, c.closing = "closed", true
			l.event(Event{Kind: EvChannelClosing, Channel: c.handle})
			l.event(Event{Kind: EvChannelClosed, Channel: c.handle, Err: true, State: "Failure to send data", Detail: "data-channel-failure"})
			return
		}
		ppid, size := uint32(ppidString), len(data)
		switch {
		case binary && len(data) == 0:
			ppid, data = ppidBinaryEmpty, []byte{0}
		case binary:
			ppid = ppidBinary
		case len(data) == 0:
			ppid, data = ppidStringEmpty, []byte{0}
		}
		ordered := c.p.Ordered || !c.acked
		lifetime := time.Duration(0)
		if c.p.MaxLifetime >= 0 {
			lifetime = time.Duration(c.p.MaxLifetime) * time.Millisecond
		}
		l.sctp.Send(uint16(c.sid), ppid, data, !ordered, c.p.MaxRetransmits, lifetime, size)
	})
}

func (l *Link) byHandle(h int) *channel {
	for _, c := range l.channels {
		if c.handle == h {
			return c
		}
	}
	return nil
}

// CloseChannel closes a channel: its stream is reset each way, once what
// it queued is out.
func (l *Link) CloseChannel(handle int) {
	l.do(func() {
		c := l.byHandle(handle)
		if c == nil || c.state == "closed" || c.closing {
			return
		}
		c.closing = true
		if c.sid < 0 || l.sctp == nil || l.sctpState != "connected" {
			c.state = "closed"
			l.event(Event{Kind: EvChannelClosed, Channel: c.handle})
			return
		}
		c.state = "closing"
		l.sctp.ResetStream(uint16(c.sid))
	})
}

func (l *Link) remoteReset(sid uint16) {
	c := l.bySid(int(sid))
	if c == nil {
		return
	}
	c.remoteReset = true
	if !c.closing {
		c.closing = true
		c.state = "closing"
		l.event(Event{Kind: EvChannelClosing, Channel: c.handle})
		l.sctp.ResetStream(sid)
	}
	l.closedIfDone(c)
}

func (l *Link) localResetDone(sid uint16) {
	for _, c := range l.channels {
		if c.sid == int(sid) && c.closing && !c.localReset {
			c.localReset = true
			l.closedIfDone(c)
			return
		}
	}
}

func (l *Link) closedIfDone(c *channel) {
	if c.localReset && c.remoteReset && c.state != "closed" {
		c.state = "closed"
		l.event(Event{Kind: EvChannelClosed, Channel: c.handle})
	}
}

// Close stops the link: the association aborts, DTLS says goodbye and
// the sockets close.
func (l *Link) Close() {
	if !l.running {
		l.closed = true
		for _, s := range l.sockets {
			s.conn.Close()
		}
		return
	}
	l.do(func() {
		if l.sctp != nil {
			l.sctp.abort()
		}
		if l.dtls != nil {
			l.dtls.close()
		}
		for _, s := range l.sockets {
			s.conn.Close()
			unregisterName(s.name)
		}
		l.closed = true
		l.OnEvent = nil
	})
}

// Stats are what getStats reports of a link.
type Stats struct {
	IceState, DtlsState      string
	Controlling, DTLSClient  bool
	LocalUfrag               string
	SelectedChanges          int
	RemoteCert               []byte
	TLSVersion               string
	Cipher, SRTPCipher       string
	Local                    []*Candidate
	Pair                     *PairStats
	BytesSent, BytesReceived int64
	PacketsSent, PacketsRecv int64
}

// PairStats are a candidate pair's.
type PairStats struct {
	Local, Remote                    *Candidate
	BytesSent, BytesReceived         int64
	PacketsSent, PacketsReceived     int64
	RequestsSent, RequestsReceived   int64
	ResponsesSent, ResponsesReceived int64
	RTT, TotalRTT                    time.Duration
	LastSent, LastReceived           time.Time
	Nominated, Writable              bool
	Priority                         uint64
}

// Stats gathers the link's statistics, waiting for its goroutine.
func (l *Link) Stats() *Stats {
	if !l.running {
		return nil
	}
	out := make(chan *Stats, 1)
	l.do(func() {
		st := &Stats{IceState: l.ice.state, Controlling: l.ice.controlling, LocalUfrag: l.ice.localUfrag,
			SelectedChanges: l.ice.selectedChanges}
		for _, s := range l.sockets {
			st.Local = append(st.Local, s.cand)
			st.Local = append(st.Local, s.srflx...)
		}
		if d := l.dtls; d != nil {
			st.DtlsState, st.DTLSClient, st.RemoteCert = d.state, d.client, d.peerCertDER
			if d.state == DtlsConnected {
				st.TLSVersion = "FEFD"
				st.Cipher = map[uint16]string{suiteECDSA: "TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256",
					suiteRSA: "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256"}[d.suite]
				st.SRTPCipher = map[uint16]string{SRTPAES128CMSHA180: "AES_CM_128_HMAC_SHA1_80",
					SRTPAEADAES128GCM: "AEAD_AES_128_GCM", SRTPAEADAES256GCM: "AEAD_AES_256_GCM"}[d.srtpProfile]
			}
		}
		if p := l.ice.selected; p != nil {
			st.Pair = &PairStats{Local: p.local.cand, Remote: p.remote.c, BytesSent: p.bytesSent, BytesReceived: p.bytesRecv,
				PacketsSent: p.pktsSent, PacketsReceived: p.pktsRecv, RequestsSent: p.reqSent, RequestsReceived: p.reqRecv,
				ResponsesSent: p.resSent, ResponsesReceived: p.resRecv, RTT: p.rtt, TotalRTT: p.totalRTT,
				LastSent: p.lastSent, LastReceived: p.lastRecv, Nominated: p.nominated, Writable: p.writable, Priority: p.priority}
			st.BytesSent, st.BytesReceived, st.PacketsSent, st.PacketsRecv = p.bytesSent, p.bytesRecv, p.pktsSent, p.pktsRecv
		}
		out <- st
	})
	select {
	case st := <-out:
		return st
	case <-l.done:
		return nil
	}
}

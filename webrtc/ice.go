package webrtc

import (
	"crypto/rand"
	"encoding/binary"
	"net/netip"
	"slices"
	"time"
)

// ICE timing, as P2PTransportChannel and Connection have it.
const (
	icePingInterval      = 48 * time.Millisecond
	iceWeakPingInterval  = 900 * time.Millisecond
	iceStablePing        = 2500 * time.Millisecond
	iceUnwritableTimeout = 5 * time.Second
	iceUnwritableChecks  = 5
	iceWriteTimeout      = 15 * time.Second
	iceDeadTimeout       = 30 * time.Second
	iceStablePings       = 3
)

// ICE transport states, as RTCIceTransportState names them.
const (
	IceNew          = "new"
	IceChecking     = "checking"
	IceConnected    = "connected"
	IceDisconnected = "disconnected"
	IceFailed       = "failed"
	IceClosed       = "closed"
)

type remoteCand struct {
	c    *Candidate
	addr netip.AddrPort
}

// icePair is a candidate pair: a Connection.
type icePair struct {
	local    *hostSocket
	remote   *remoteCand
	priority uint64
	writable bool
	timedOut bool
	// unreliable is set when a pair that was writable stops getting
	// answers: Connection's STATE_WRITE_UNRELIABLE.
	unreliable bool
	nominated  bool
	pings      int
	sent       time.Time
	recv       time.Time
	answered   time.Time
	created    time.Time
	// unanswered are when the pings since the last response went.
	unanswered []time.Time

	bytesSent, bytesRecv, pktsSent, pktsRecv int64
	reqSent, reqRecv, resSent, resRecv       int64
	rtt, totalRTT                            time.Duration
	lastSent, lastRecv                       time.Time
}

type icePing struct {
	pair *icePair
	sent time.Time
	use  bool
}

// ice is a connection's ICE agent, which its transport's goroutine runs.
type ice struct {
	t                      *Link
	localUfrag, localPwd   string
	remoteUfrag, remotePwd string
	controlling            bool
	tieBreaker             uint64
	remotes                []*remoteCand
	pairs                  []*icePair
	selected               *icePair
	hadPair, beenWritable  bool
	state                  string
	pending                map[[12]byte]icePing
	selectedChanges        int
}

func (a *ice) pairPriority(p *icePair) uint64 {
	g, d := uint64(p.local.cand.Priority), uint64(p.remote.c.Priority)
	if !a.controlling {
		g, d = d, g
	}
	x := min(g, d)<<32 + 2*max(g, d)
	if g > d {
		x++
	}
	return x
}

// addRemote adds a remote candidate, pairing it with each local one of
// its family.
func (a *ice) addRemote(c *Candidate) {
	if c.Protocol != "udp" || c.Component != 1 {
		return
	}
	ip, ok := Resolve(c.Address)
	if !ok {
		ip, ok = a.t.resolveMDNS(c.Address)
		if !ok {
			return
		}
	}
	addr := netip.AddrPortFrom(ip, uint16(c.Port))
	for _, r := range a.remotes {
		if r.addr == addr {
			if r.c.Type == "prflx" {
				r.c = c
				if a.selected != nil && a.selected.remote == r {
					a.t.event(Event{Kind: EvSelectedPair, Local: a.selected.local.cand.Attribute(true), Remote: c.Attribute(true), Detail: "update"})
				}
			}
			return
		}
	}
	r := &remoteCand{c: c, addr: addr}
	a.remotes = append(a.remotes, r)
	for _, s := range a.t.sockets {
		a.pair(s, r)
	}
}

func (a *ice) pair(s *hostSocket, r *remoteCand) *icePair {
	if s.ip.Is4() != r.addr.Addr().Is4() {
		return nil
	}
	for _, p := range a.pairs {
		if p.local == s && p.remote == r {
			return p
		}
	}
	p := &icePair{local: s, remote: r, created: a.t.now}
	p.priority = a.pairPriority(p)
	a.pairs = append(a.pairs, p)
	a.hadPair = true
	return p
}

func (a *ice) setRole(controlling bool) {
	a.controlling = controlling
	for _, p := range a.pairs {
		p.priority = a.pairPriority(p)
	}
}

// ping sends a connectivity check on p.
func (a *ice) ping(p *icePair) {
	if a.remoteUfrag == "" {
		return
	}
	m := &stunMsg{typ: stunBindingRequest}
	rand.Read(m.txid[:])
	m.add(attrUsername, []byte(a.remoteUfrag+":"+a.localUfrag))
	if a.controlling {
		m.addUint64(attrIceControlling, a.tieBreaker)
	} else {
		m.addUint64(attrIceControlled, a.tieBreaker)
	}
	use := a.controlling && p == a.selected && p.writable
	if use {
		m.add(attrUseCandidate, nil)
	}
	prflx := (uint32(110)<<24 | p.local.cand.Priority&0xffffff)
	m.addUint32(attrPriority, prflx)
	a.pending[m.txid] = icePing{p, a.t.now, use}
	p.sent = a.t.now
	p.pings++
	p.reqSent++
	p.unanswered = append(p.unanswered, a.t.now)
	a.t.write(p, m.encode([]byte(a.remotePwd)))
}

// stun handles a STUN message that came to s from from.
func (a *ice) stun(s *hostSocket, from netip.AddrPort, b []byte) {
	m, err := parseStun(b)
	if err != nil || !m.fingerprintOK() {
		return
	}
	switch m.typ {
	case stunBindingRequest:
		a.request(s, from, m)
	case stunBindingSuccess, stunBindingError:
		a.response(m)
	}
}

func (a *ice) request(s *hostSocket, from netip.AddrPort, m *stunMsg) {
	user, _ := m.get(attrUsername)
	local, remote, ok := cut(string(user), ':')
	if !ok || local != a.localUfrag || !m.integrityOK([]byte(a.localPwd)) {
		return
	}
	if a.remoteUfrag != "" && remote != a.remoteUfrag {
		return
	}
	if v, ok := m.get(attrIceControlling); ok && a.controlling && len(v) == 8 {
		if a.tieBreaker >= binary.BigEndian.Uint64(v) {
			a.errorResponse(s, from, m, 487, "Role Conflict")
			return
		}
		a.setRole(false)
		a.t.roleChanged()
	} else if v, ok := m.get(attrIceControlled); ok && !a.controlling && len(v) == 8 {
		if a.tieBreaker >= binary.BigEndian.Uint64(v) {
			a.setRole(true)
			a.t.roleChanged()
		} else {
			a.errorResponse(s, from, m, 487, "Role Conflict")
			return
		}
	}
	res := &stunMsg{typ: stunBindingSuccess, txid: m.txid}
	res.add(attrXorMappedAddress, xorAddress(m.txid, from))
	a.t.writeTo(s, from, res.encode([]byte(a.localPwd)))

	r := a.remoteAt(from)
	if r == nil {
		var prio uint32
		if v, ok := m.get(attrPriority); ok && len(v) == 4 {
			prio = binary.BigEndian.Uint32(v)
		}
		c := &Candidate{Component: 1, Protocol: "udp", Priority: prio, Address: from.Addr().String(), Port: int(from.Port()),
			Type: "prflx", Ufrag: remote}
		c.Foundation = Foundation("prflx", c.Address, "udp", "", a.tieBreaker)
		r = &remoteCand{c: c, addr: from}
		a.remotes = append(a.remotes, r)
	}
	p := a.pair(s, r)
	if p == nil {
		return
	}
	p.recv = a.t.now
	p.reqRecv++
	p.resSent++
	if _, use := m.get(attrUseCandidate); use && !a.controlling {
		p.nominated = true
	}
	if !p.writable {
		a.ping(p)
	}
	a.update()
}

func (a *ice) errorResponse(s *hostSocket, from netip.AddrPort, m *stunMsg, code int, reason string) {
	res := &stunMsg{typ: stunBindingError, txid: m.txid}
	res.add(attrErrorCode, append([]byte{0, 0, byte(code / 100), byte(code % 100)}, reason...))
	a.t.writeTo(s, from, res.encode([]byte(a.localPwd)))
}

func (a *ice) response(m *stunMsg) {
	ping, ok := a.pending[m.txid]
	if !ok || !m.integrityOK([]byte(a.remotePwd)) {
		return
	}
	delete(a.pending, m.txid)
	p := ping.pair
	if m.typ == stunBindingError {
		if v, ok := m.get(attrErrorCode); ok && len(v) >= 4 && int(v[2])*100+int(v[3]) == 487 {
			a.setRole(!a.controlling)
			a.t.roleChanged()
		}
		return
	}
	p.recv, p.answered = a.t.now, a.t.now
	p.unanswered = nil
	p.resRecv++
	p.rtt = a.t.now.Sub(ping.sent)
	p.totalRTT += p.rtt
	p.writable, p.unreliable, p.timedOut = true, false, false
	if ping.use {
		p.nominated = true
	}
	a.update()
}

func (a *ice) remoteAt(addr netip.AddrPort) *remoteCand {
	for _, r := range a.remotes {
		if r.addr == addr {
			return r
		}
	}
	return nil
}

// received notes a packet other than STUN from a pair's remote address.
func (a *ice) received(s *hostSocket, from netip.AddrPort, n int) bool {
	for _, p := range a.pairs {
		if p.local == s && p.remote.addr == from {
			p.recv, p.lastRecv = a.t.now, a.t.now
			p.bytesRecv += int64(n)
			p.pktsRecv++
			return true
		}
	}
	return false
}

// tick sends the checks that are due and ages the pairs, and is when it
// next has something to do.
func (a *ice) tick() time.Time {
	now := a.t.now
	next := now.Add(time.Hour)
	for _, p := range a.pairs {
		if len(p.unanswered) >= iceUnwritableChecks && now.Sub(p.unanswered[0]) >= iceUnwritableTimeout {
			if p.writable {
				p.writable, p.unreliable = false, true
			}
		}
		last := p.answered
		if last.IsZero() {
			last = p.created
		}
		if !p.writable && len(p.unanswered) > 0 && now.Sub(last) >= iceWriteTimeout {
			p.timedOut = true
		}
		if !p.recv.IsZero() && now.Sub(p.recv) >= iceDeadTimeout {
			p.timedOut = true
		}
	}
	// One check on the pair that most needs it, each interval: an
	// unwritable one first, by priority.
	var best *icePair
	for _, p := range a.pairs {
		if p.timedOut || a.remoteUfrag == "" {
			continue
		}
		due := p.sent.Add(a.interval(p))
		if p.pings == 0 {
			due = p.created
		}
		if due.After(now) {
			next = minTime(next, due)
			continue
		}
		if best == nil || !p.writable && best.writable || p.writable == best.writable && (p.sent.Before(best.sent) || p.sent.Equal(best.sent) && p.priority > best.priority) {
			best = p
		}
	}
	if best != nil && !now.Before(a.t.lastCheck.Add(icePingInterval)) {
		a.t.lastCheck = now
		a.ping(best)
		next = minTime(next, now.Add(icePingInterval))
	} else if best != nil {
		next = minTime(next, a.t.lastCheck.Add(icePingInterval))
	}
	for _, p := range a.pairs {
		if len(p.unanswered) > 0 {
			next = minTime(next, p.unanswered[0].Add(iceUnwritableTimeout))
		}
	}
	a.update()
	return next
}

func (a *ice) interval(p *icePair) time.Duration {
	switch {
	case !p.writable:
		return icePingInterval
	case p.pings < iceStablePings || a.selected != p:
		return iceWeakPingInterval
	}
	return iceStablePing
}

// update selects the best pair and works out the transport's state.
func (a *ice) update() {
	var best *icePair
	for _, p := range a.pairs {
		if !p.writable || p.timedOut {
			continue
		}
		if best == nil || a.better(p, best) {
			best = p
		}
	}
	if !a.controlling && a.selected != nil && a.selected.writable && a.selected.nominated && (best == nil || !best.nominated) {
		best = a.selected
	}
	if best != nil && best != a.selected {
		a.selected = best
		a.selectedChanges++
		a.t.event(Event{Kind: EvSelectedPair, Local: best.local.cand.Attribute(true), Remote: best.remote.c.Attribute(true)})
		if a.controlling {
			a.ping(best)
		}
		a.t.connect()
	}
	has := slices.ContainsFunc(a.pairs, func(p *icePair) bool { return !p.timedOut })
	writable := a.selected != nil && a.selected.writable && !a.selected.timedOut
	st := IceConnected
	switch {
	case a.hadPair && !has:
		st = IceFailed
	case !writable && a.beenWritable:
		st = IceDisconnected
	case !a.hadPair:
		st = IceNew
	case !writable:
		st = IceChecking
	}
	if writable {
		a.beenWritable = true
	}
	if st != a.state {
		a.state = st
		a.t.event(Event{Kind: EvIceState, State: st})
	}
}

func (a *ice) better(p, q *icePair) bool {
	if !a.controlling && p.nominated != q.nominated {
		return p.nominated
	}
	return p.priority > q.priority
}

func cut(s string, sep byte) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == sep {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

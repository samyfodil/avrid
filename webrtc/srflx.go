package webrtc

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"time"
)

// A STUNServer is a server Gather asks for the address a host candidate's
// socket has outside its NAT: Host, an IP address or a name, and Port.
type STUNServer struct {
	Host string
	Port int
}

// Retransmission of a STUN binding request, as StunRequest has it: sent
// again after 250 ms, doubling to 8 s, nine times in all, timed out 8 s
// after the last.
const stunMaxSends = 9

// Tests may change these.
var (
	stunInitialRTO = 250 * time.Millisecond
	stunMaxRTO     = 8 * time.Second
)

// The error of a binding that timed out or whose server's name did not
// resolve, as UDPPort gives it in icecandidateerror.
const stunNotReachable = 701

// A binding is a STUN binding request of a host socket to a server, as
// UDPPort's StunBindingRequest is.
type binding struct {
	s    *hostSocket
	addr netip.AddrPort
	// name is the server's host as given, which the srflx candidate's URL
	// has.
	name  string
	txid  [12]byte
	sends int
	next  time.Time
}

// stunServers is how to start the binding requests of s to servers, on
// the link's goroutine, in the order of their addresses as UDPPort's
// server set has them, a name resolved first, each told of as it ends,
// and how many there are.
func (l *Link) stunServers(s *hostSocket, servers []STUNServer) (start func(), n int) {
	type server struct {
		addr netip.AddrPort
		name string
	}
	var ips []server
	var names []STUNServer
	for _, v := range servers {
		if a, err := netip.ParseAddr(v.Host); err == nil {
			ips = append(ips, server{netip.AddrPortFrom(a.Unmap(), uint16(v.Port)), v.Host})
		} else if !slices.Contains(names, v) {
			names = append(names, v)
		}
	}
	slices.SortFunc(ips, func(a, b server) int { return a.addr.Compare(b.addr) })
	ips = slices.CompactFunc(ips, func(a, b server) bool { return a.addr == b.addr })
	start = func() {
		for _, v := range ips {
			l.bind(s, v.addr, v.name)
		}
		l.resolve(s, names)
	}
	return start, len(ips) + len(names)
}

// resolve looks up the addresses of servers, then starts their binding
// requests from s.
func (l *Link) resolve(s *hostSocket, servers []STUNServer) {
	for _, v := range servers {
		go func() {
			var addr netip.AddrPort
			as, err := net.DefaultResolver.LookupNetIP(context.Background(), "ip", v.Host)
			for _, a := range as {
				if a.Unmap().Is4() == s.ip.Is4() {
					addr = netip.AddrPortFrom(a.Unmap(), uint16(v.Port))
					break
				}
			}
			l.do(func() {
				if err != nil || !addr.IsValid() {
					l.bindFailed(s, "stun:"+net.JoinHostPort(v.Host, strconv.Itoa(v.Port)), stunNotReachable, "STUN host lookup received error.")
					return
				}
				l.bind(s, addr, v.Host)
			})
		}()
	}
}

// bind sends the first binding request of s to the server at addr, named
// name.
func (l *Link) bind(s *hostSocket, addr netip.AddrPort, name string) {
	if addr.Addr().Is4() != s.ip.Is4() {
		// UDPPort counts a server of another family as done, without error.
		l.bindDone()
		return
	}
	b := &binding{s: s, addr: addr, name: name}
	rand.Read(b.txid[:])
	l.bindings = append(l.bindings, b)
	l.sendBinding(b)
}

// sendBinding sends b's request, a Binding request with no attributes, as
// Chrome's is.
func (l *Link) sendBinding(b *binding) {
	m := make([]byte, 20)
	binary.BigEndian.PutUint16(m, stunBindingRequest)
	binary.BigEndian.PutUint32(m[4:], stunMagic)
	copy(m[8:], b.txid[:])
	b.s.conn.WriteToUDPAddrPort(m, b.addr)
	b.sends++
	b.next = l.now.Add(min(stunInitialRTO<<(b.sends-1), stunMaxRTO))
}

// tickBindings sends again the binding requests due, and ends those that
// timed out; it is when it is next due.
func (l *Link) tickBindings() time.Time {
	next := l.now.Add(time.Hour)
	for i := 0; i < len(l.bindings); i++ {
		b := l.bindings[i]
		if !l.now.Before(b.next) {
			if b.sends == stunMaxSends {
				l.bindings = slices.Delete(l.bindings, i, i+1)
				i--
				l.bindFailed(b.s, "stun:"+b.addr.String(), stunNotReachable, "STUN binding request timed out.")
				continue
			}
			l.sendBinding(b)
		}
		next = minTime(next, b.next)
	}
	return next
}

// bindingResponse takes STUN message m, which came to s, if it answers one
// of its binding requests, and reports whether it did.
func (l *Link) bindingResponse(s *hostSocket, m *stunMsg) bool {
	if m.typ != stunBindingSuccess && m.typ != stunBindingError {
		return false
	}
	i := slices.IndexFunc(l.bindings, func(b *binding) bool { return b.s == s && b.txid == m.txid })
	if i < 0 {
		return false
	}
	b := l.bindings[i]
	l.bindings = slices.Delete(l.bindings, i, i+1)
	if m.typ == stunBindingError {
		// UDPPort fails the server, but Chrome fires no icecandidateerror
		// for an error response.
		l.bindDone()
		return true
	}
	mapped, ok := netip.AddrPort{}, false
	if v, has := m.get(attrXorMappedAddress); has {
		mapped, ok = parseXorAddress(m.txid, v)
	} else if v, has := m.get(attrMappedAddress); has {
		mapped, ok = parseMappedAddress(v)
	}
	if !ok {
		// UDPPort logs a response of no address, and tells of nothing.
		l.bindDone()
		return true
	}
	mapped = netip.AddrPortFrom(mapped.Addr().Unmap(), mapped.Port())
	// A second server that sees the same address adds nothing.
	if !slices.ContainsFunc(s.srflx, func(c *Candidate) bool { return c.Address == mapped.Addr().String() && c.Port == int(mapped.Port()) }) {
		c := &Candidate{
			Foundation:  Foundation("srflx", s.ip.String(), "udp", "", l.tieBreak),
			Component:   1,
			Protocol:    "udp",
			Priority:    Priority(100, s.ip, 0, 1),
			Address:     mapped.Addr().String(),
			Port:        int(mapped.Port()),
			Type:        "srflx",
			RelAddress:  "0.0.0.0",
			hasRel:      true,
			Ufrag:       s.cand.Ufrag,
			NetworkCost: networkCostMax,
			URL:         "stun:" + net.JoinHostPort(b.name, strconv.Itoa(int(b.addr.Port()))),
		}
		s.srflx = append(s.srflx, c)
		l.event(Event{Kind: EvCandidate, Candidate: c, State: c.URL})
	}
	l.bindDone()
	return true
}

// bindFailed tells of a binding request of s to the server at url that
// failed with code and reason, as icecandidateerror has it, the host's
// address hidden.
func (l *Link) bindFailed(s *hostSocket, url string, code int, reason string) {
	l.event(Event{Kind: EvCandidateError, State: url, ID: code, Detail: reason, Size: int(s.cand.Port)})
	l.bindDone()
}

func (l *Link) bindDone() {
	l.gathering--
	if l.gathering == 0 {
		l.event(Event{Kind: EvGatherDone})
	}
}

func parseMappedAddress(v []byte) (netip.AddrPort, bool) {
	if len(v) < 8 {
		return netip.AddrPort{}, false
	}
	n := 4
	switch v[1] {
	case 1:
	case 2:
		n = 16
	default:
		return netip.AddrPort{}, false
	}
	if len(v) < 4+n {
		return netip.AddrPort{}, false
	}
	a, _ := netip.AddrFromSlice(v[4 : 4+n])
	return netip.AddrPortFrom(a, binary.BigEndian.Uint16(v[2:])), true
}

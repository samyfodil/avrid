package webrtc

import (
	"net"
	"net/netip"
	"sync"
)

// mdns holds the host names this process gave its candidates, which its
// own connections resolve without asking the network.
var mdns struct {
	sync.Mutex
	names map[string]netip.Addr
}

func registerName(name string, ip netip.Addr) {
	mdns.Lock()
	defer mdns.Unlock()
	if mdns.names == nil {
		mdns.names = map[string]netip.Addr{}
	}
	mdns.names[name] = ip
}

func unregisterName(name string) {
	mdns.Lock()
	defer mdns.Unlock()
	delete(mdns.names, name)
}

// Resolve is the address of a candidate's host: an IP address as it is, or
// a .local name this process gave.
func Resolve(host string) (netip.Addr, bool) {
	if a, err := netip.ParseAddr(host); err == nil {
		return a.Unmap(), true
	}
	mdns.Lock()
	defer mdns.Unlock()
	a, ok := mdns.names[host]
	return a, ok
}

// defaultAddrs are the local addresses of the default routes, as
// BasicNetworkManager's GetDefaultLocalAddress finds them: the source a
// datagram to a public address would have, which connecting a UDP socket
// picks without sending anything.
func defaultAddrs() []netip.Addr {
	var out []netip.Addr
	for _, p := range [][2]string{{"udp4", "8.8.8.8:53"}, {"udp6", "[2001:4860:4860::8888]:53"}} {
		c, err := net.Dial(p[0], p[1])
		if err != nil {
			continue
		}
		a := c.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
		c.Close()
		if a.IsValid() && !a.IsUnspecified() && !a.IsLoopback() {
			out = append(out, a)
		}
	}
	return out
}

// hostSocket is a host candidate's socket.
type hostSocket struct {
	conn *net.UDPConn
	ip   netip.Addr
	name string
	cand *Candidate
	// ufrag and pwd are the ICE credentials its checks answer to, and gen
	// the generation of them: one more for each restart.
	ufrag, pwd string
	gen        int
	// srflx are the server reflexive candidates its binding requests
	// gave.
	srflx []*Candidate
}

// Link is the connection's link, made as it first needs one.
func (pc *PeerConnection) Link() *Link {
	if pc.link == nil {
		pc.link = newLink(pc.Cert)
	}
	return pc.link
}

// Gather gathers the connection's host candidates, as Chrome does without
// media permission: one UDP candidate on each default route's address,
// named by a random .local host name in place of the address.
func (pc *PeerConnection) Gather() []*Candidate {
	cands, _ := pc.GatherWith(nil)
	return cands
}

// GatherWith is Gather, each host candidate then asking servers for its
// address outside, which comes as an EvCandidate of a server reflexive
// candidate, or an EvCandidateError; pending is how many such requests it
// started, after which EvGatherDone comes. It gathers once for each set of
// local ICE credentials, again as ICE restarts.
func (pc *PeerConnection) GatherWith(servers []STUNServer) (cands []*Candidate, pending int) {
	l := pc.Link()
	if l.closed || pc.gathered == pc.Ufrag {
		return nil, 0
	}
	pc.gathered = pc.Ufrag
	gen := pc.gens
	pc.gens++
	var out []*Candidate
	var starts []func()
	for _, ip := range gatherAddrs() {
		conn, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, 0)))
		if err != nil {
			continue
		}
		port := int(conn.LocalAddr().(*net.UDPAddr).Port)
		name := UUID() + ".local"
		registerName(name, ip)
		c := &Candidate{
			Foundation:  Foundation("host", ip.String(), "udp", "", l.tieBreak),
			Component:   1,
			Protocol:    "udp",
			Priority:    Priority(126, ip, 0, 1),
			Address:     name,
			Port:        port,
			Type:        "host",
			Ufrag:       pc.Ufrag,
			NetworkCost: networkCostMax,
		}
		s := &hostSocket{conn: conn, ip: ip, name: name, cand: c, ufrag: pc.Ufrag, pwd: pc.Pwd, gen: gen}
		l.do(func() { l.addSocket(s) })
		out = append(out, c)
		start, n := l.stunServers(s, servers)
		starts, pending = append(starts, start), pending+n
	}
	if pending > 0 {
		l.do(func() {
			l.gathering += pending
			for _, f := range starts {
				f()
			}
		})
	}
	return out, pending
}

// gatherAddrs are the addresses Gather gathers on; tests may change it.
var gatherAddrs = defaultAddrs

// AddLocalCandidate puts a gathered candidate in the local description, in
// the m= section of the transport it is for.
func (pc *PeerConnection) AddLocalCandidate(c *Candidate) (mid string, index int) {
	d := pc.LocalDescription()
	if d == nil {
		return "", -1
	}
	first := bundleFirst(d.S)
	for i, k := range d.S.Contents {
		if k.Rejected {
			continue
		}
		if f, ok := first[k.Mid]; ok && f != k.Mid {
			continue
		}
		k.Candidates = append(k.Candidates, c)
		return k.Mid, i
	}
	return "", -1
}

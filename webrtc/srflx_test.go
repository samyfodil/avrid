package webrtc

import (
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// stunServer answers each binding request that comes to it with answer,
// counting them.
func stunServer(t *testing.T, answer func(m *stunMsg, from netip.AddrPort) []byte) (port int, count func() int) {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	var mu sync.Mutex
	n := 0
	go func() {
		buf := make([]byte, 1500)
		for {
			k, from, err := conn.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			m, err := parseStun(append([]byte(nil), buf[:k]...))
			if err != nil || m.typ != stunBindingRequest || len(m.attrs) > 0 {
				continue
			}
			mu.Lock()
			n++
			mu.Unlock()
			if b := answer(m, from); b != nil {
				conn.WriteToUDPAddrPort(b, from)
			}
		}
	}()
	return conn.LocalAddr().(*net.UDPAddr).Port, func() int {
		mu.Lock()
		defer mu.Unlock()
		return n
	}
}

// TestGatherSrflx gathers a host candidate that asks a server that answers
// with its address, one that answers with an error and one that never
// answers: a server reflexive candidate of the address, as Chrome's is,
// and an error for the last once its requests timed out, then the end of
// gathering.
func TestGatherSrflx(t *testing.T) {
	gatherAddrs = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("127.0.0.1")} }
	defer func(a, b time.Duration) { stunInitialRTO, stunMaxRTO, gatherAddrs = a, b, defaultAddrs }(stunInitialRTO, stunMaxRTO)
	stunInitialRTO, stunMaxRTO = 5*time.Millisecond, 40*time.Millisecond
	ok, _ := stunServer(t, func(m *stunMsg, from netip.AddrPort) []byte {
		r := &stunMsg{typ: stunBindingSuccess, txid: m.txid}
		r.add(attrXorMappedAddress, xorAddress(m.txid, from))
		return r.encode(nil)
	})
	bad, _ := stunServer(t, func(m *stunMsg, from netip.AddrPort) []byte {
		r := &stunMsg{typ: stunBindingError, txid: m.txid}
		r.add(attrErrorCode, append([]byte{0, 0, 4, 0}, "Bad Request"...))
		return r.encode(nil)
	})
	dead, sent := stunServer(t, func(*stunMsg, netip.AddrPort) []byte { return nil })
	cert, err := NewCertificate(0, DefaultCertLifetime, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	pc := NewPeerConnection(cert)
	evs := make(chan Event, 16)
	pc.Link().OnEvent = func(e Event) {
		switch e.Kind {
		case EvCandidate, EvCandidateError, EvGatherDone:
			evs <- e
		}
	}
	defer pc.Close()
	pc.SetLocal(Offer, pc.CreateOffer(false))
	hosts, pending := pc.GatherWith([]STUNServer{{"127.0.0.1", dead}, {"127.0.0.1", ok}, {"127.0.0.1", bad}, {"127.0.0.1", ok}, {"::1", ok}})
	if len(hosts) != 1 || pending != 4 {
		t.Fatalf("%d hosts, %d pending", len(hosts), pending)
	}
	var got []string
wait:
	for e := range evs {
		switch e.Kind {
		case EvCandidate:
			c := e.Candidate
			got = append(got, "srflx "+c.Attribute(true)+" url="+e.State)
			if c.Port != hosts[0].Port || c.Priority>>24 != 100 {
				t.Errorf("srflx %+v of host %+v", c, hosts[0])
			}
		case EvCandidateError:
			got = append(got, "error "+e.State+" "+strconv.Itoa(e.ID)+" "+e.Detail)
		case EvGatherDone:
			break wait
		}
	}
	srflx := (&Candidate{Foundation: Foundation("srflx", "127.0.0.1", "udp", "", pc.Link().tieBreak), Component: 1, Protocol: "udp",
		Priority: Priority(100, netip.MustParseAddr("127.0.0.1"), 0, 1), Address: "127.0.0.1", Port: hosts[0].Port, Type: "srflx",
		RelAddress: "0.0.0.0", hasRel: true, Ufrag: hosts[0].Ufrag, NetworkCost: networkCostMax}).Attribute(true)
	// An error response is told of by nothing.
	want := []string{
		"srflx " + srflx + " url=stun:127.0.0.1:" + strconv.Itoa(ok),
		"error stun:127.0.0.1:" + strconv.Itoa(dead) + " 701 STUN binding request timed out.",
	}
	if g, w := strings.Join(got, "\n"), strings.Join(want, "\n"); g != w {
		t.Errorf("got\n%s\nwant\n%s", g, w)
	}
	if n := sent(); n != stunMaxSends {
		t.Errorf("the silent server was sent %d requests, want %d", n, stunMaxSends)
	}
}

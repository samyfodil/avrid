package webrtc

import (
	"bytes"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"
)

type linkEnd struct {
	pc  *PeerConnection
	evs chan Event
}

func newEnd(t *testing.T) *linkEnd {
	cert, err := NewCertificate(0, DefaultCertLifetime, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	e := &linkEnd{pc: NewPeerConnection(cert), evs: make(chan Event, 1024)}
	e.pc.Link().OnEvent = func(ev Event) { e.evs <- ev }
	e.pc.WantData = true
	return e
}

func (e *linkEnd) wait(t *testing.T, ok func(Event) bool) Event {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case ev := <-e.evs:
			if ok(ev) {
				return ev
			}
		case <-timeout:
			t.Fatal("timed out")
		}
	}
}

// connect negotiates a and b over loopback and gives each the other's
// candidates.
func connect(t *testing.T, a, b *linkEnd) {
	gatherAddrs = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("127.0.0.1")} }
	t.Cleanup(func() { gatherAddrs = defaultAddrs })
	offer := a.pc.CreateOffer(false)
	if e := a.pc.SetLocal(Offer, offer); e != nil {
		t.Fatal(e)
	}
	ca := a.pc.Gather()
	if _, e := b.pc.SetRemote(Offer, offer); e != nil {
		t.Fatal(e)
	}
	answer := b.pc.CreateAnswer()
	if e := b.pc.SetLocal(Answer, answer); e != nil {
		t.Fatal(e)
	}
	cb := b.pc.Gather()
	if _, e := a.pc.SetRemote(Answer, answer); e != nil {
		t.Fatal(e)
	}
	for _, c := range ca {
		b.pc.Link().AddRemoteCandidate(c)
	}
	for _, c := range cb {
		a.pc.Link().AddRemoteCandidate(c)
	}
}

func kind(k int) func(Event) bool { return func(e Event) bool { return e.Kind == k } }

func TestLinkDataChannel(t *testing.T) {
	a, b := newEnd(t), newEnd(t)
	defer a.pc.Close()
	defer b.pc.Close()
	a.pc.Link().CreateChannel(1, ChannelParams{Label: "chat", Protocol: "p", Ordered: true, MaxRetransmits: -1, MaxLifetime: -1, ID: -1, Priority: 256})
	connect(t, a, b)
	id := a.wait(t, kind(EvChannelID))
	if id.ID != 1 {
		t.Fatalf("id %d, want 1 (the offerer is the DTLS server)", id.ID)
	}
	a.wait(t, func(e Event) bool { return e.Kind == EvIceState && e.State == IceConnected })
	a.wait(t, func(e Event) bool { return e.Kind == EvDtlsState && e.State == DtlsConnected })
	a.wait(t, kind(EvChannelOpen))
	rc := b.wait(t, kind(EvRemoteChannel))
	if p := rc.Open; p.Label != "chat" || p.Protocol != "p" || !p.Ordered || p.MaxRetransmits != -1 || rc.ID != 1 {
		t.Fatalf("remote channel %+v", p)
	}

	big := bytes.Repeat([]byte("0123456789"), 20000)
	a.pc.Link().Send(1, []byte("hi"), false)
	a.pc.Link().Send(1, nil, true)
	a.pc.Link().Send(1, big, true)
	a.pc.Link().Send(1, nil, false)
	for i, want := range []struct {
		data   []byte
		binary bool
	}{{[]byte("hi"), false}, {nil, true}, {big, true}, {nil, false}} {
		m := b.wait(t, kind(EvMessage))
		if m.Channel != rc.Channel || !bytes.Equal(m.Data, want.data) || m.Binary != want.binary {
			t.Fatalf("message %d: %d bytes, binary %v", i, len(m.Data), m.Binary)
		}
	}
	b.pc.Link().Send(rc.Channel, []byte("back"), false)
	if m := a.wait(t, kind(EvMessage)); string(m.Data) != "back" || m.Channel != 1 {
		t.Fatalf("back: %q", m.Data)
	}

	a.pc.Link().CloseChannel(1)
	b.wait(t, kind(EvChannelClosing))
	b.wait(t, kind(EvChannelClosed))
	a.wait(t, kind(EvChannelClosed))
}

func TestLinkNegotiatedAndAbort(t *testing.T) {
	a, b := newEnd(t), newEnd(t)
	defer b.pc.Close()
	p := ChannelParams{Label: "n", Ordered: false, MaxRetransmits: 0, MaxLifetime: -1, Negotiated: true, ID: 7}
	a.pc.Link().CreateChannel(1, p)
	b.pc.Link().CreateChannel(2, p)
	connect(t, a, b)
	a.wait(t, kind(EvChannelOpen))
	b.wait(t, kind(EvChannelOpen))
	a.pc.Link().Send(1, []byte("n1"), false)
	if m := b.wait(t, kind(EvMessage)); string(m.Data) != "n1" || m.Channel != 2 {
		t.Fatalf("n1: %q", m.Data)
	}
	a.pc.Close()
	b.wait(t, kind(EvChannelClosing))
	if c := b.wait(t, kind(EvChannelClosed)); !c.Err || c.State != "User-Initiated Abort, reason=Close called" || c.Size != 12 {
		t.Fatalf("closed with %v %q %d after the peer went", c.Err, c.State, c.Size)
	}
}

// TestIceRestart restarts ICE on a connected link: both sides gather
// again with new credentials and move to the pair of the new candidates,
// as Chrome does, the data channel open throughout.
func TestIceRestart(t *testing.T) { iceRestart(t, false) }

// TestIceRestartPeerReflexive has the answerer's checks reach the offerer
// before its candidates do, which the offerer learns as peer-reflexive
// ones first.
func TestIceRestartPeerReflexive(t *testing.T) { iceRestart(t, true) }

// iceRestart restarts ICE from the offerer, which with late gets the
// answerer's new candidates once its checks came.
func iceRestart(t *testing.T, late bool) {
	a, b := newEnd(t), newEnd(t)
	defer a.pc.Close()
	defer b.pc.Close()
	a.pc.Link().CreateChannel(1, ChannelParams{Label: "x", Ordered: true, MaxRetransmits: -1, MaxLifetime: -1, ID: -1})
	connect(t, a, b)
	a.wait(t, kind(EvChannelOpen))
	rc := b.wait(t, kind(EvRemoteChannel))
	oldA, oldB := a.pc.Ufrag, b.pc.Ufrag

	a.pc.RestartIce()
	offer := a.pc.CreateOffer(false)
	if e := a.pc.SetLocal(Offer, offer); e != nil {
		t.Fatal(e)
	}
	ca := a.pc.Gather()
	if _, e := b.pc.SetRemote(Offer, offer); e != nil {
		t.Fatal(e)
	}
	answer := b.pc.CreateAnswer()
	if e := b.pc.SetLocal(Answer, answer); e != nil {
		t.Fatal(e)
	}
	cb := b.pc.Gather()
	if _, e := a.pc.SetRemote(Answer, answer); e != nil {
		t.Fatal(e)
	}
	if len(ca) != 1 || len(cb) != 1 || a.pc.Ufrag == oldA || b.pc.Ufrag == oldB || ca[0].Ufrag != a.pc.Ufrag || cb[0].Ufrag != b.pc.Ufrag {
		t.Fatalf("restart gathered %d and %d candidates, ufrags %s→%s, %s→%s", len(ca), len(cb), oldA, a.pc.Ufrag, oldB, b.pc.Ufrag)
	}
	for _, c := range ca {
		b.pc.Link().AddRemoteCandidate(c)
	}
	if late {
		time.Sleep(300 * time.Millisecond)
	}
	for _, c := range cb {
		a.pc.Link().AddRemoteCandidate(c)
	}
	newPair := func(e Event) bool {
		return e.Kind == EvSelectedPair && e.Detail == "" && strings.Contains(e.Local, " "+strconv.Itoa(ca[0].Port)+" ") || e.Kind == EvSelectedPair && strings.Contains(e.Local, " "+strconv.Itoa(cb[0].Port)+" ")
	}
	a.wait(t, newPair)
	b.wait(t, newPair)
	a.pc.Link().Send(1, []byte("after"), false)
	if m := b.wait(t, kind(EvMessage)); string(m.Data) != "after" || m.Channel != rc.Channel {
		t.Fatalf("after the restart: %q", m.Data)
	}
	if st := a.pc.Link().Stats(); st.LocalUfrag != a.pc.Ufrag || st.SelectedChanges != 2 {
		t.Fatalf("stats ufrag %s, %d selected pair changes", st.LocalUfrag, st.SelectedChanges)
	}
}

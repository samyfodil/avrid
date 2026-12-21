package webrtc

import "slices"

// Error is an RTCError, named by the DOMException Blink turns it into.
type Error struct {
	Name, Message string
}

func (e *Error) Error() string { return e.Message }

func invalidParam(msg string) *Error { return &Error{"InvalidAccessError", msg} }

// SDP types.
const (
	Offer    = "offer"
	Pranswer = "pranswer"
	Answer   = "answer"
	Rollback = "rollback"
)

func setError(local bool, typ string, e *Error) *Error {
	side := "remote"
	if local {
		side = "local"
	}
	return &Error{e.Name, "Failed to set " + side + " " + typ + " sdp: " + e.Message}
}

func bundleFirst(s *Session) map[string]string {
	m := map[string]string{}
	for _, g := range s.Bundles {
		for _, mid := range g {
			if _, ok := m[mid]; !ok && len(g) > 0 {
				m[mid] = g[0]
			}
		}
	}
	return m
}

// validate is ValidateSessionDescription.
func (pc *PeerConnection) validate(local bool, typ string, s *Session) *Error {
	st := pc.Signaling
	var ok bool
	if typ == Offer {
		ok = st == Stable || local && st == HaveLocalOffer || !local && st == HaveRemoteOffer
	} else if local {
		ok = st == HaveRemoteOffer || st == HaveLocalPranswer
	} else {
		ok = st == HaveLocalOffer || st == HaveRemotePranswer
	}
	if !ok {
		return &Error{"InvalidStateError", "Called in wrong state: " + st}
	}
	mids := map[string]bool{}
	for _, c := range s.Contents {
		switch {
		case c.Mid == "":
			return invalidParam("A media section is missing a MID attribute.")
		case len(c.Mid) > 16:
			return invalidParam("The MID attribute exceeds the maximum supported length of 16 characters.")
		case mids[c.Mid]:
			return invalidParam("Duplicate a=mid value '" + c.Mid + "'.")
		}
		mids[c.Mid] = true
	}
	first := bundleFirst(s)
	transportOf := func(c *Content) bool {
		f, ok := first[c.Mid]
		return !c.Rejected && (!ok || f == c.Mid)
	}
	for _, c := range s.Contents {
		if transportOf(c) && c.Transport.Fingerprint == nil {
			return invalidParam("Called with SDP without DTLS fingerprint.")
		}
	}
	for _, c := range s.Contents {
		if transportOf(c) && (c.Transport.Ufrag == "" || c.Transport.Pwd == "") {
			return invalidParam("Called with SDP without ice-ufrag and ice-pwd.")
		}
	}
	for _, c := range s.Contents {
		if _, ok := first[c.Mid]; ok && !c.Rejected && !c.BundleOnly && IsRTP(c.Protocol) && !c.RtcpMux {
			return invalidParam("rtcp-mux must be enabled when BUNDLE is enabled.")
		}
	}
	if typ == Answer || typ == Pranswer {
		offer := pc.RemoteDescription()
		if local {
			offer = pc.RemoteDescription()
		} else {
			offer = pc.LocalDescription()
		}
		if offer == nil || !sameSections(offer.S, s) {
			return invalidParam("The order of m-lines in answer doesn't match order in offer. Rejecting answer.")
		}
	} else {
		var cur *Description
		if pc.LocalDescription() != nil {
			cur = pc.LocalDescription()
		} else {
			cur = pc.RemoteDescription()
		}
		if cur != nil && !prefixSections(cur.S, s) {
			return invalidParam("The order of m-lines in subsequent offer doesn't match order from previous offer/answer.")
		}
	}
	return nil
}

func sameSections(a, b *Session) bool {
	return len(a.Contents) == len(b.Contents) && prefixSections(a, b)
}

// prefixSections is MediaSectionsInSameOrder: the m-lines of a keep their
// kinds in b, except where a rejected one is recycled.
func prefixSections(a, b *Session) bool {
	if len(b.Contents) < len(a.Contents) {
		return false
	}
	for i, c := range a.Contents {
		n := b.Contents[i]
		if c.Rejected && n.Mid != c.Mid {
			continue
		}
		if c.Mid != n.Mid || c.Kind != n.Kind {
			return false
		}
	}
	return true
}

func reverseDirection(d int) int {
	switch d {
	case SendOnly:
		return RecvOnly
	case RecvOnly:
		return SendOnly
	}
	return d
}

// snapshot is what a rollback restores.
type snapshot struct {
	mids    map[*Transceiver][2]any
	created []*Transceiver
	sctp    string
	hasSctp bool
}

func (pc *PeerConnection) save() {
	if pc.stable != nil {
		return
	}
	s := &snapshot{mids: map[*Transceiver][2]any{}, sctp: pc.SctpMid, hasSctp: pc.HasSctp}
	for _, t := range pc.Transceivers {
		s.mids[t] = [2]any{t.Mid, t.HasMid}
	}
	pc.stable = s
}

// SetLocal is SetLocalDescription of a parsed description.
func (pc *PeerConnection) SetLocal(typ string, s *Session) *Error {
	if typ == Rollback {
		return pc.rollback()
	}
	if e := pc.validate(true, typ, s); e != nil {
		return setError(true, typ, e)
	}
	if typ == Offer {
		pc.save()
	}
	if c := transportContent(s); c != nil {
		pc.Ufrag, pc.Pwd = c.Transport.Ufrag, c.Transport.Pwd
	}
	for i, c := range s.Contents {
		switch c.Kind {
		case Audio, Video:
			t := pc.byMid(c.Mid)
			if t == nil {
				for _, x := range pc.Transceivers {
					if x.mline == i && !x.Stopped {
						t = x
						break
					}
				}
			}
			if t == nil {
				return setError(true, typ, invalidParam("Transceiver not found based on m-line index"))
			}
			t.Mid, t.HasMid, t.mline = c.Mid, true, i
			pc.usedMids[c.Mid] = true
			t.localStreams(c)
			if typ != Offer {
				t.Current = c.Direction
				t.EverSent = t.EverSent || t.Current == SendRecv || t.Current == SendOnly
				if c.Rejected {
					t.Current = Inactive
					t.Stopped = true
				}
			}
		case Data:
			pc.usedMids[c.Mid] = true
			if !c.Rejected {
				pc.SctpMid, pc.HasSctp = c.Mid, true
			}
		}
	}
	d := &Description{typ, s}
	switch typ {
	case Offer:
		pc.PendingLocal, pc.Signaling = d, HaveLocalOffer
		pc.restartPending = false
	case Pranswer:
		pc.PendingLocal, pc.Signaling = d, HaveLocalPranswer
	default:
		pc.CurrentLocal, pc.CurrentRemote = d, pc.PendingRemote
		pc.PendingLocal, pc.PendingRemote, pc.Signaling, pc.stable = nil, nil, Stable, nil
		pc.isCaller = 2
		pc.startLink()
	}
	return nil
}

// SetRemote is SetRemoteDescription of a parsed description. It returns
// the transceivers the description made.
func (pc *PeerConnection) SetRemote(typ string, s *Session) ([]*Transceiver, *Error) {
	if typ == Rollback {
		return nil, pc.rollback()
	}
	if typ == Offer && pc.Signaling == HaveLocalOffer {
		pc.rollback()
	}
	if e := pc.validate(false, typ, s); e != nil {
		return nil, setError(false, typ, e)
	}
	if typ == Offer {
		pc.save()
	}
	var made []*Transceiver
	for i, c := range s.Contents {
		switch c.Kind {
		case Audio, Video:
			t := pc.byMid(c.Mid)
			if t == nil && (c.Direction == SendRecv || c.Direction == SendOnly) && c.Simulcast == "" {
				for _, x := range pc.Transceivers {
					if x.Kind == c.Kind && !x.HasMid && !x.Stopped && x.addedByTrack {
						t = x
						break
					}
				}
			}
			if t == nil {
				if c.Rejected {
					continue
				}
				t = NewTransceiver(c.Kind, RecvOnly)
				if len(c.Streams) > 0 && c.Streams[0].ID != "" {
					t.RecvTrackID = c.Streams[0].ID
				}
				pc.Transceivers = append(pc.Transceivers, t)
				made = append(made, t)
				if pc.stable != nil && typ == Offer {
					pc.stable.created = append(pc.stable.created, t)
				}
			}
			if t.Kind != c.Kind {
				return nil, setError(false, typ, invalidParam("Transceiver type does not match media description type."))
			}
			t.Mid, t.HasMid, t.mline = c.Mid, true, i
			pc.usedMids[c.Mid] = true
			sends := c.Direction == SendRecv || c.Direction == SendOnly
			switch {
			case !sends:
				t.RemoteStreams = nil
			case len(c.Streams) > 0 && s.Msid&(MsidMediaSection|MsidSsrc) != 0:
				t.RemoteStreams = c.Streams[0].StreamIDs
			case s.Msid&(MsidMediaSection|MsidSsrc) == 0:
				// A description of no msid sends its tracks in one
				// stream, kDefaultStreamId.
				t.RemoteStreams = []string{"default"}
			default:
				t.RemoteStreams = nil
			}
			t.RemoteSends = !c.Rejected && (c.Direction == SendRecv || c.Direction == SendOnly)
			if typ != Offer {
				t.Current = reverseDirection(c.Direction)
				t.EverSent = t.EverSent || t.Current == SendRecv || t.Current == SendOnly
				if c.Rejected {
					t.Current = Inactive
					t.Stopped = true
				}
			}
		case Data:
			pc.usedMids[c.Mid] = true
			if !c.Rejected && (!pc.HasSctp || pc.SctpMid == c.Mid) {
				pc.SctpMid, pc.HasSctp = c.Mid, true
			}
		}
	}
	d := &Description{typ, s}
	switch typ {
	case Offer:
		pc.PendingRemote, pc.Signaling = d, HaveRemoteOffer
	case Pranswer:
		pc.PendingRemote, pc.Signaling = d, HaveRemotePranswer
	default:
		pc.CurrentRemote, pc.CurrentLocal = d, pc.PendingLocal
		pc.PendingLocal, pc.PendingRemote, pc.Signaling, pc.stable = nil, nil, Stable, nil
		pc.isCaller = 1
		pc.startLink()
	}
	return made, nil
}

// rollback is Rollback, which either side may do of either side's offer.
func (pc *PeerConnection) rollback() *Error {
	if st := pc.Signaling; st != HaveLocalOffer && st != HaveRemoteOffer {
		return &Error{"InvalidStateError", "Called in wrong signalingState: " + st}
	}
	if s := pc.stable; s != nil {
		pc.Transceivers = slices.DeleteFunc(pc.Transceivers, func(t *Transceiver) bool { return slices.Contains(s.created, t) })
		for t, m := range s.mids {
			t.Mid, t.HasMid = m[0].(string), m[1].(bool)
		}
		pc.SctpMid, pc.HasSctp = s.sctp, s.hasSctp
	}
	pc.PendingLocal, pc.PendingRemote, pc.Signaling, pc.stable = nil, nil, Stable, nil
	return nil
}

// RestartIce is restartIce: the next offer has new ICE credentials.
func (pc *PeerConnection) RestartIce() { pc.restartPending = true }

// NegotiationNeeded is CheckIfNegotiationIsNeeded, for a connection in the
// stable state.
func (pc *PeerConnection) NegotiationNeeded() bool {
	if pc.restartPending {
		return true
	}
	local, remote := pc.CurrentLocal, pc.CurrentRemote
	find := func(d *Description, mid string) *Content {
		if d == nil {
			return nil
		}
		for _, c := range d.S.Contents {
			if c.Mid == mid {
				return c
			}
		}
		return nil
	}
	if pc.WantData {
		ok := false
		if local != nil {
			for _, c := range local.S.Contents {
				ok = ok || c.Kind == Data && !c.Rejected
			}
		}
		if !ok {
			return true
		}
	}
	for _, t := range pc.Transceivers {
		if t.Stopped {
			continue
		}
		if t.Stopping {
			if t.HasMid {
				lc, rc := find(local, t.Mid), find(remote, t.Mid)
				if lc != nil && !lc.Rejected || rc != nil && !rc.Rejected {
					return true
				}
			}
			continue
		}
		if !t.HasMid {
			return true
		}
		lc := find(local, t.Mid)
		if lc == nil {
			return true
		}
		want := t.Direction
		if local.Type == Answer {
			if rc := find(remote, t.Mid); rc != nil {
				want = negotiateDirection(rc.Direction, t.Direction)
			}
		}
		if lc.Direction != want {
			return true
		}
		if (t.Direction == SendRecv || t.Direction == SendOnly) && !sameStreams(lc, t.StreamIDs) {
			return true
		}
	}
	return false
}

// sameStreams reports whether m= section c has an msid of the streams of
// ids.
func sameStreams(c *Content, ids []string) bool {
	if len(c.Streams) == 0 {
		return false
	}
	have := c.Streams[0].StreamIDs
	if len(have) != len(ids) {
		return false
	}
	for _, id := range ids {
		if !slices.Contains(have, id) {
			return false
		}
	}
	return true
}

// Close is close: the connection stops its transceivers and its agent.
func (pc *PeerConnection) Close() {
	pc.Signaling = Closed
	for _, t := range pc.Transceivers {
		t.Stopping, t.Stopped, t.Current = true, true, -1
	}
	if pc.link != nil {
		pc.link.Close()
	}
}

// transportContent is the m= section whose transport the session uses:
// its BUNDLE group's first, or else its first not rejected.
func transportContent(s *Session) *Content {
	first := bundleFirst(s)
	for _, c := range s.Contents {
		if c.Rejected {
			continue
		}
		if f, ok := first[c.Mid]; ok && f != c.Mid {
			continue
		}
		return c
	}
	return nil
}

// startLink starts the link once the connection has both its current
// descriptions.
func (pc *PeerConnection) startLink() {
	l, r := pc.CurrentLocal, pc.CurrentRemote
	if l == nil || r == nil || pc.Signaling != Stable {
		return
	}
	lc, rc := transportContent(l.S), transportContent(r.S)
	if lc == nil || rc == nil {
		return
	}
	sctp, maxMessage := false, 65536
	for _, c := range l.S.Contents {
		sctp = sctp || c.Kind == Data && !c.Rejected
	}
	for _, c := range r.S.Contents {
		if c.Kind == Data && !c.Rejected && c.MaxMessageSize >= 0 {
			maxMessage = c.MaxMessageSize
		}
	}
	p := LinkParams{
		LocalUfrag: lc.Transport.Ufrag, LocalPwd: lc.Transport.Pwd,
		RemoteUfrag: rc.Transport.Ufrag, RemotePwd: rc.Transport.Pwd,
		Controlling:       pc.isCaller == 1 || rc.Transport.Lite,
		DTLSClient:        lc.Transport.Role == "active",
		RemoteFingerprint: rc.Transport.Fingerprint,
		SCTP:              sctp,
		MaxMessageSize:    maxMessage,
		Candidates:        rc.Candidates,
	}
	pc.Link().Start(p)
}

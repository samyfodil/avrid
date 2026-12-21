package webrtc

import (
	"slices"
	"strconv"
	"strings"
)

// Signaling states.
const (
	Stable             = "stable"
	HaveLocalOffer     = "have-local-offer"
	HaveRemoteOffer    = "have-remote-offer"
	HaveLocalPranswer  = "have-local-pranswer"
	HaveRemotePranswer = "have-remote-pranswer"
	Closed             = "closed"
)

// sctpSendBuffer is kSctpSendBufferSize, the max-message-size Chrome offers.
const sctpSendBuffer = 262144

// Transceiver is an RTCRtpTransceiver's negotiation state.
type Transceiver struct {
	Kind        int
	Mid         string
	HasMid      bool
	Direction   int
	Current     int
	Stopping    bool
	Stopped     bool
	TrackID     string
	StreamIDs   []string
	Ssrc        uint32
	RtxSsrc     uint32
	Rids        []string
	Preferred   []Codec
	mline       int
	RecvTrackID string
	// RemoteStreams are the stream ids the remote side sends on it, and
	// RemoteSends whether it sends.
	RemoteStreams []string
	RemoteSends   bool
	// addedByTrack is whether addTrack made it, so a remote offer may
	// take it over.
	addedByTrack bool
	// EverSent is whether a description had it send, after which its
	// m= section keeps its sender's msid, as has_ever_been_used_to_send
	// has it.
	EverSent bool
	// sentStreams are the stream ids of the send stream its channel has,
	// if it has one: a local description sets the sender's to them, as
	// the channel never changes a stream it has.
	sentStreams []string
	hasSent     bool
}

// localStreams takes the send stream of t's m= section c of a local
// description: a channel's first stays, its stream ids the sender's, as
// SdpOfferAnswerHandler::ApplyLocalDescription has them from
// BaseChannel::UpdateLocalStreams_w.
func (t *Transceiver) localStreams(c *Content) {
	if c.Rejected || len(c.Streams) == 0 {
		t.sentStreams, t.hasSent = nil, false
		return
	}
	if !t.hasSent {
		t.sentStreams, t.hasSent = slices.Clone(c.Streams[0].StreamIDs), true
	}
	t.StreamIDs = slices.Clone(t.sentStreams)
}

// sends reports whether t's m= section carries its sender's msid: while
// its direction sends, or once it has sent, until it is stopping.
func (t *Transceiver) sends() bool {
	return !t.Stopping && (t.Direction == SendRecv || t.Direction == SendOnly || t.EverSent)
}

// AddedByTrack marks t as addTrack's, which a remote offer may take over.
func (t *Transceiver) AddedByTrack() { t.addedByTrack = true }

// NewTransceiver is a transceiver of kind with a fresh sender.
func NewTransceiver(kind, dir int) *Transceiver {
	t := &Transceiver{Kind: kind, Direction: dir, Current: -1, mline: -1, TrackID: UUID(), RecvTrackID: UUID()}
	t.Ssrc = randomSsrc()
	if kind == Video {
		t.RtxSsrc = randomSsrc()
	}
	return t
}

func randomSsrc() uint32 {
	for {
		if s := uint32(RandomUint64()); s != 0 {
			return s
		}
	}
}

// Description is a session description set on a connection.
type Description struct {
	Type string
	S    *Session
}

// PeerConnection is the offer/answer state of an RTCPeerConnection.
type PeerConnection struct {
	SessionID    string
	version      uint64
	Ufrag, Pwd   string
	Cert         *Certificate
	Cname        string
	Transceivers []*Transceiver
	Signaling    string
	BundlePolicy string

	PendingLocal, CurrentLocal, PendingRemote, CurrentRemote *Description

	WantData bool
	SctpMid  string
	HasSctp  bool

	usedMids       map[string]bool
	nextMid        int
	isCaller       int
	stable         *snapshot
	restartPending bool
	link           *Link
	// gathered is the ufrag the connection last gathered candidates for,
	// gens how many times it has.
	gathered string
	gens     int
}

// NewPeerConnection is a connection with fresh ICE credentials.
func NewPeerConnection(cert *Certificate) *PeerConnection {
	return &PeerConnection{
		SessionID:    strconv.FormatUint(RandomUint64()&(1<<63-1), 10),
		version:      2,
		Ufrag:        RandomString(4),
		Pwd:          RandomString(24),
		Cert:         cert,
		Cname:        RandomString(16),
		Signaling:    Stable,
		BundlePolicy: "balanced",
		usedMids:     map[string]bool{},
	}
}

// LocalDescription is the pending or else current local description.
func (pc *PeerConnection) LocalDescription() *Description {
	if pc.PendingLocal != nil {
		return pc.PendingLocal
	}
	return pc.CurrentLocal
}

// RemoteDescription is the pending or else current remote description.
func (pc *PeerConnection) RemoteDescription() *Description {
	if pc.PendingRemote != nil {
		return pc.PendingRemote
	}
	return pc.CurrentRemote
}

func (pc *PeerConnection) genMid() string {
	for {
		m := strconv.Itoa(pc.nextMid)
		pc.nextMid++
		if !pc.usedMids[m] {
			pc.usedMids[m] = true
			return m
		}
	}
}

func (pc *PeerConnection) byMid(mid string) *Transceiver {
	for _, t := range pc.Transceivers {
		if t.HasMid && t.Mid == mid {
			return t
		}
	}
	return nil
}

type section struct {
	kind      int
	mid       string
	t         *Transceiver
	stopped   bool
	data      bool
	mediaType string
	protocol  string
}

func contentAt(d *Description, i int) *Content {
	if d == nil || i >= len(d.S.Contents) {
		return nil
	}
	return d.S.Contents[i]
}

// offerSections is GetOptionsForUnifiedPlanOffer.
func (pc *PeerConnection) offerSections() []section {
	local, remote := pc.LocalDescription(), pc.RemoteDescription()
	var lc, rc []*Content
	if local != nil {
		lc = local.S.Contents
	}
	if remote != nil {
		rc = remote.S.Contents
	}
	var out []section
	var recycle []int
	for i := range max(len(lc), len(rc)) {
		var c *Content
		if i < len(lc) {
			c = lc[i]
		} else {
			c = rc[i]
		}
		cl, cr := contentAt(pc.CurrentLocal, i), contentAt(pc.CurrentRemote, i)
		rejected := cl != nil && cl.Rejected || cr != nil && cr.Rejected
		switch c.Kind {
		case Audio, Video:
			t := pc.byMid(c.Mid)
			if t == nil || rejected && t.Stopping {
				recycle = append(recycle, i)
				out = append(out, section{kind: c.Kind, mid: c.Mid, stopped: true})
				continue
			}
			out = append(out, section{kind: t.Kind, mid: c.Mid, t: t})
			t.mline = i
		case Unsupported:
			out = append(out, section{kind: Unsupported, mid: c.Mid, stopped: true, mediaType: c.MediaType, protocol: c.Protocol})
		default:
			out = append(out, section{kind: Data, mid: c.Mid, data: true, stopped: rejected || !pc.HasSctp || c.Mid != pc.SctpMid})
		}
	}
	for _, t := range pc.Transceivers {
		if t.HasMid || t.Stopping {
			continue
		}
		s := section{kind: t.Kind, mid: pc.genMid(), t: t}
		if len(recycle) > 0 {
			i := recycle[0]
			recycle = recycle[1:]
			out[i] = s
			t.mline = i
		} else {
			t.mline = len(out)
			out = append(out, s)
		}
	}
	if !pc.HasSctp && pc.WantData {
		out = append(out, section{kind: Data, mid: pc.genMid(), data: true})
	}
	return out
}

func (pc *PeerConnection) transport(role string) Transport {
	return Transport{Ufrag: pc.Ufrag, Pwd: pc.Pwd, Options: []string{"trickle"}, Fingerprint: pc.Cert.Fingerprint(), Role: role}
}

// CreateOffer is CreateOffer: an offer from the transceivers and data
// channels.
func (pc *PeerConnection) CreateOffer(iceRestart bool) *Session {
	if iceRestart || pc.restartPending {
		pc.Ufrag, pc.Pwd = RandomString(4), RandomString(24)
	}
	s := &Session{ID: pc.SessionID, Version: strconv.FormatUint(pc.version, 10), AllowMixed: true,
		Msid: MsidSemantic | MsidMediaSection | MsidSsrc}
	pc.version++
	role := "actpass"
	if cur := pc.CurrentLocal; cur != nil && len(cur.S.Contents) > 0 && pc.isCaller == 2 {
		role = cur.S.Contents[0].Transport.Role
	}
	secs := pc.offerSections()
	audioExt, videoExt := pc.offerExtensions(secs)
	for _, sec := range secs {
		c := &Content{Mid: sec.mid, Kind: sec.kind, Transport: pc.transport(role)}
		switch {
		case sec.data:
			c.Protocol, c.SctpPort, c.MaxMessageSize = "UDP/DTLS/SCTP", 5000, sctpSendBuffer
			c.Rejected = sec.stopped
		case sec.kind == Unsupported:
			c.MediaType, c.Protocol, c.Rejected = sec.mediaType, sec.protocol, true
		default:
			c.Protocol = "UDP/TLS/RTP/SAVPF"
			c.RtcpMux, c.RtcpRsize = true, true
			dir := Inactive
			if sec.t != nil && !sec.stopped {
				dir = sec.t.Direction
				if sec.t.Stopping {
					dir = Inactive
				}
			}
			c.Direction = dir
			c.Codecs = offerCodecs(sec, dir)
			c.Extensions = slices.Clone(videoExt)
			if sec.kind == Audio {
				c.Extensions = slices.Clone(audioExt)
			}
			if sec.t != nil && !sec.stopped && sec.t.sends() {
				c.Streams = []Stream{sec.t.stream(pc.Cname)}
				if len(sec.t.Rids) > 0 {
					c.Simulcast = "send " + strings.Join(ridIDs(sec.t.Rids), ";")
				}
			}
			c.Rejected = sec.stopped || sec.t == nil || sec.t.Stopping || len(c.Codecs) == 0
		}
		s.Contents = append(s.Contents, c)
	}
	var bundle []string
	for _, c := range s.Contents {
		if !c.Rejected {
			bundle = append(bundle, c.Mid)
		}
	}
	if len(bundle) > 0 {
		s.Bundles = [][]string{bundle}
	}
	return s
}

func ridIDs(rids []string) []string {
	out := make([]string, len(rids))
	for i, r := range rids {
		out[i], _, _ = strings.Cut(r, " ")
	}
	return out
}

func (t *Transceiver) stream(cname string) Stream {
	st := Stream{ID: t.TrackID, StreamIDs: t.StreamIDs, Cname: cname}
	if len(t.Rids) > 0 {
		st.Rids = t.Rids
		return st
	}
	st.Ssrcs = []uint32{t.Ssrc}
	if t.RtxSsrc != 0 {
		st.Ssrcs = append(st.Ssrcs, t.RtxSsrc)
		st.Groups = []SsrcGroup{{"FID", []uint32{t.Ssrc, t.RtxSsrc}}}
	}
	return st
}

func offerCodecs(sec section, dir int) []Codec {
	cs := Codecs(sec.kind, dir == RecvOnly)
	if sec.t != nil && len(sec.t.Preferred) > 0 {
		cs = preferred(cs, sec.t.Preferred)
	}
	return cs
}

// preferred keeps the codecs of prefs, in their order, with the payload
// types of cs.
func preferred(cs, prefs []Codec) []Codec {
	var out []Codec
	for _, p := range prefs {
		for _, k := range cs {
			if CodecsMatch(&k, &p) && !slices.ContainsFunc(out, func(o Codec) bool { return o.ID == k.ID }) {
				out = append(out, k.clone())
				break
			}
		}
	}
	return out
}

func extensionsFor(kind int) []Extension {
	if kind == Audio {
		return audioExtensions
	}
	return videoExtensions
}

// extIDs is UsedRtpHeaderExtensionIds with two-byte ids allowed.
type extIDs struct {
	used map[int]bool
	next int
	seen []Extension
}

func (u *extIDs) take(id int) int {
	if u.used[id] {
		if u.next <= 14 {
			for u.used[u.next] && u.next >= 1 {
				u.next--
			}
		}
		if u.next < 1 {
			u.next = 16
		}
		if u.next > 14 {
			for u.used[u.next] && u.next <= 255 {
				u.next++
			}
		}
		id = u.next
	}
	u.used[id] = true
	return id
}

// merge is MergeRtpHdrExts: the extensions of ref not yet in into, each
// under the id it already has in the offer or else a free one.
func (u *extIDs) merge(ref []Extension, into []Extension) []Extension {
	for _, r := range ref {
		if slices.ContainsFunc(into, func(e Extension) bool { return e.URI == r.URI && e.Encrypt == r.Encrypt }) {
			continue
		}
		if i := slices.IndexFunc(u.seen, func(e Extension) bool { return e.URI == r.URI && e.Encrypt == r.Encrypt }); i >= 0 {
			into = append(into, u.seen[i])
			continue
		}
		r.ID = u.take(r.ID)
		u.seen = append(u.seen, r)
		into = append(into, r)
	}
	return into
}

// offerExtensions is GetOfferedRtpHeaderExtensionsWithIds: ids already
// negotiated stay, new ones are given in m-line order.
func (pc *PeerConnection) offerExtensions(secs []section) (audio, video []Extension) {
	u := &extIDs{used: map[int]bool{}, next: 14}
	if d := pc.CurrentLocal; d != nil {
		for i, c := range d.S.Contents {
			if c.Rejected || i < len(secs) && secs[i].stopped {
				continue
			}
			switch c.Kind {
			case Audio:
				audio = u.merge(c.Extensions, audio)
			case Video:
				video = u.merge(c.Extensions, video)
			}
		}
	}
	for _, s := range secs {
		switch s.kind {
		case Audio:
			audio = u.merge(audioExtensions, audio)
		case Video:
			video = u.merge(videoExtensions, video)
		}
	}
	return audio, video
}

// CodecsMatch is whether two codecs are the same format, as MatchCodec
// judges it.
func CodecsMatch(a, b *Codec) bool {
	if !strings.EqualFold(a.Name, b.Name) || a.Clock != b.Clock {
		return false
	}
	if a.Channels != b.Channels && !(max(a.Channels, 1) == max(b.Channels, 1)) {
		return false
	}
	switch strings.ToLower(a.Name) {
	case "h264":
		pa, pb := a.Params["profile-level-id"], b.Params["profile-level-id"]
		if len(pa) >= 4 && len(pb) >= 4 && !strings.EqualFold(h264Profile(pa), h264Profile(pb)) {
			return false
		}
		return pmode(a) == pmode(b)
	case "vp9":
		return paramOr(a, "profile-id", "0") == paramOr(b, "profile-id", "0")
	case "av1":
		return paramOr(a, "profile", "0") == paramOr(b, "profile", "0")
	case "rtx", "red":
		return true
	}
	return true
}

func h264Profile(id string) string {
	p := strings.ToLower(id)
	switch {
	case strings.HasPrefix(p, "42e0"), strings.HasPrefix(p, "4de0"), strings.HasPrefix(p, "58f0"):
		return "cb"
	case strings.HasPrefix(p, "4200"), strings.HasPrefix(p, "5800"):
		return "b"
	case strings.HasPrefix(p, "4d00"):
		return "m"
	case strings.HasPrefix(p, "6400"):
		return "h"
	case strings.HasPrefix(p, "640c"):
		return "ch"
	case strings.HasPrefix(p, "f400"):
		return "p444"
	}
	return p[:4]
}

func pmode(c *Codec) string { return paramOr(c, "packetization-mode", "0") }

func paramOr(c *Codec, k, d string) string {
	if v, ok := c.Params[k]; ok {
		return v
	}
	return d
}

// negotiateCodecs is NegotiateCodecs with the offer's order: the local
// codecs the offer also has, under the offer's payload types.
func negotiateCodecs(local, offered []Codec) []Codec {
	var out []Codec
	ptMap := map[int]int{}
	for _, o := range offered {
		if strings.EqualFold(o.Name, "rtx") {
			continue
		}
		for _, l := range local {
			if strings.EqualFold(l.Name, "rtx") || !CodecsMatch(&l, &o) {
				continue
			}
			n := l.clone()
			n.ID, n.Name = o.ID, o.Name
			n.Feedback = nil
			for _, f := range l.Feedback {
				if slices.Contains(o.Feedback, f) {
					n.Feedback = append(n.Feedback, f)
				}
			}
			if strings.EqualFold(n.Name, "red") && o.Params != nil {
				n.Params = map[string]string{}
				for k, v := range o.Params {
					n.Params[k] = v
				}
			}
			ptMap[l.ID] = o.ID
			out = append(out, n)
			break
		}
	}
	for _, o := range offered {
		if !strings.EqualFold(o.Name, "rtx") {
			continue
		}
		apt, err := strconv.Atoi(o.Params["apt"])
		if err != nil || !slices.ContainsFunc(out, func(k Codec) bool { return k.ID == apt }) {
			continue
		}
		n := o.clone()
		n.Feedback = nil
		out = insertAfterApt(out, n, apt)
	}
	return out
}

func insertAfterApt(cs []Codec, rtx Codec, apt int) []Codec {
	for i, k := range cs {
		if k.ID == apt {
			return slices.Insert(cs, i+1, rtx)
		}
	}
	return append(cs, rtx)
}

// negotiateDirection is NegotiateRtpTransceiverDirection.
func negotiateDirection(offer, wants int) int {
	send := (offer == SendRecv || offer == RecvOnly) && (wants == SendRecv || wants == SendOnly)
	recv := (offer == SendRecv || offer == SendOnly) && (wants == SendRecv || wants == RecvOnly)
	switch {
	case send && recv:
		return SendRecv
	case send:
		return SendOnly
	case recv:
		return RecvOnly
	}
	return Inactive
}

func answerRole(offer string) string {
	if offer == "active" {
		return "passive"
	}
	return "active"
}

// CreateAnswer is CreateAnswer against the remote offer.
func (pc *PeerConnection) CreateAnswer() *Session {
	offer := pc.RemoteDescription().S
	// An offer with new ICE credentials restarts ICE: the answer has new
	// ones too, as JsepTransportController's IceRestartPending has it.
	if cur := pc.CurrentRemote; cur != nil {
		if was, now := transportContent(cur.S), transportContent(offer); was != nil && now != nil && was.Transport.Ufrag != now.Transport.Ufrag {
			pc.Ufrag, pc.Pwd = RandomString(4), RandomString(24)
		}
	}
	s := &Session{ID: pc.SessionID, Version: strconv.FormatUint(pc.version, 10), AllowMixed: offer.AllowMixed}
	pc.version++
	switch offer.Msid {
	case MsidSemantic | MsidMediaSection | MsidSsrc:
		s.Msid = MsidSemantic | MsidMediaSection
	case MsidSemantic | MsidSsrc, MsidSsrc:
		s.Msid = MsidSemantic | MsidSsrc
	default:
		s.Msid = MsidSemantic | MsidMediaSection
	}
	bundled := map[string]bool{}
	if len(offer.Bundles) > 0 {
		for _, m := range offer.Bundles[0] {
			bundled[m] = true
		}
	}
	var bundle []string
	for _, oc := range offer.Contents {
		c := &Content{Mid: oc.Mid, Kind: oc.Kind, Protocol: oc.Protocol, Transport: pc.transport(answerRole(oc.Transport.Role))}
		switch oc.Kind {
		case Data:
			c.SctpPort, c.Sctpmap = 5000, oc.Sctpmap
			c.MaxMessageSize = sctpSendBuffer
			if oc.MaxMessageSize > 0 {
				c.MaxMessageSize = min(oc.MaxMessageSize, sctpSendBuffer)
			}
			c.Rejected = oc.Rejected || pc.SctpMid != oc.Mid
		case Unsupported:
			c.MediaType, c.Rejected = oc.MediaType, true
		default:
			t := pc.byMid(oc.Mid)
			wants := Inactive
			if t != nil && !t.Stopping {
				wants = t.Direction
			}
			dir := negotiateDirection(oc.Direction, wants)
			c.Direction = dir
			local := Codecs(oc.Kind, dir == RecvOnly)
			if oc.Kind == Video && dir == RecvOnly {
				local = Codecs(Video, true)
			}
			if t != nil && len(t.Preferred) > 0 {
				local = preferred(local, t.Preferred)
			}
			c.Codecs = negotiateCodecs(local, oc.Codecs)
			c.Extensions = negotiateExtensions(oc.Extensions, extensionsFor(oc.Kind))
			c.RtcpMux = oc.RtcpMux
			c.RtcpRsize = oc.RtcpRsize
			if t != nil && t.sends() {
				c.Streams = []Stream{t.stream(pc.Cname)}
			}
			usable := slices.ContainsFunc(c.Codecs, func(k Codec) bool {
				n := strings.ToLower(k.Name)
				return n != "rtx" && n != "red" && n != "ulpfec" && n != "flexfec-03" && n != "cn" && n != "telephone-event"
			})
			c.Rejected = t == nil || t.Stopping || oc.Rejected || !usable
		}
		if !c.Rejected && bundled[oc.Mid] {
			bundle = append(bundle, c.Mid)
		}
		s.Contents = append(s.Contents, c)
	}
	if len(offer.Bundles) > 0 {
		s.Bundles = [][]string{bundle}
	}
	return s
}

// negotiateExtensions is NegotiateRtpHeaderExtensions: the offered ones
// supported locally, with the offer's ids.
func negotiateExtensions(offered, local []Extension) []Extension {
	var out []Extension
	for _, l := range local {
		for _, o := range offered {
			if o.URI == l.URI && !o.Encrypt {
				out = append(out, o)
				break
			}
		}
	}
	return out
}

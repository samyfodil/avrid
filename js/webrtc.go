package js

import (
	"slices"
	"time"

	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/webrtc"
)

// rtcHandles are what js/web/webrtc.js holds by id: peer connections,
// their transceivers and certificates.
type rtcHandles struct {
	objs map[int]any
	next int
}

func (h *rtcHandles) keep(x any) int {
	if h.objs == nil {
		h.objs = map[int]any{}
	}
	h.next++
	h.objs[h.next] = x
	return h.next
}

// close closes the connections, as their page goes away.
func (h *rtcHandles) close() {
	for _, v := range h.objs {
		if pc, ok := v.(*webrtc.PeerConnection); ok {
			pc.Close()
		}
	}
	h.objs = nil
}

func (h *rtcHandles) id(x any) int {
	for k, v := range h.objs {
		if v == x {
			return k
		}
	}
	return h.keep(x)
}

var directions = []string{"sendrecv", "sendonly", "recvonly", "inactive", "stopped"}

func direction(s string) int {
	for i, d := range directions {
		if d == s {
			return i
		}
	}
	return webrtc.Inactive
}

// webRTCHost gives js/web/webrtc.js the webrtc package's offer/answer
// machinery. A call that fails returns ["!", name, message].
func (r *Runtime) webRTCHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	h := &r.rtc
	none := wjs.Value{}
	num := func(c wjs.FunctionCall, i int) float64 {
		f, _ := c.Argument(i).ToNumber()
		return f
	}
	integer := func(c wjs.FunctionCall, i int) int { return int(num(c, i)) }
	str := func(c wjs.FunctionCall, i int) string { return c.Argument(i).String() }
	pcOf := func(c wjs.FunctionCall) *webrtc.PeerConnection {
		pc, _ := h.objs[integer(c, 0)].(*webrtc.PeerConnection)
		return pc
	}
	fail := func(e *webrtc.Error) wjs.Value { return r.val([]any{"!", e.Name, e.Message}) }
	transceiver := func(t *webrtc.Transceiver) []any {
		var mid, cur any
		if t.HasMid {
			mid = t.Mid
		}
		if t.Current >= 0 {
			cur = directions[t.Current]
		}
		dir := directions[t.Direction]
		if t.Stopped {
			dir = "stopped"
		}
		kind := "audio"
		if t.Kind == webrtc.Video {
			kind = "video"
		}
		return []any{h.id(t), mid, dir, cur, t.Stopped, t.Stopping, t.TrackID, t.RecvTrackID, t.RemoteStreams, kind, t.RemoteSends}
	}

	// rtcCert(bits, lifetime ms) is a new certificate's id, its expiry and
	// its fingerprint.
	set("rtcCert", func(c wjs.FunctionCall) (wjs.Value, error) {
		cert, err := webrtc.NewCertificate(integer(c, 0), time.Duration(num(c, 1))*time.Millisecond, time.Now())
		if err != nil {
			return fail(&webrtc.Error{Name: "OperationError", Message: err.Error()}), nil
		}
		fp := cert.Fingerprint()
		return r.val([]any{h.keep(cert), float64(cert.Expires.UnixMilli()), fp.Algorithm, fp.String()}), nil
	})
	// rtcIceURL(url, username, credential) checks an ICE server's URL.
	set("rtcIceURL", func(c wjs.FunctionCall) (wjs.Value, error) {
		if _, e := webrtc.ParseICEServerURL(str(c, 0), str(c, 1), str(c, 2)); e != nil {
			return fail(e), nil
		}
		return none, nil
	})
	// rtcCandidate(line) is the fields of an a=candidate line, or null.
	set("rtcCandidate", func(c wjs.FunctionCall) (wjs.Value, error) {
		k, err := webrtc.ParseCandidate(str(c, 0))
		if err != nil {
			return r.val(nil), nil
		}
		var tcp, raddr, rport any
		if k.TCPType != "" {
			tcp = k.TCPType
		}
		if k.HasRelated() {
			raddr, rport = k.RelAddress, k.RelPort
		}
		return r.val([]any{k.Foundation, k.Component, k.Protocol, float64(k.Priority), k.Address, k.Port, k.Type, tcp, raddr, rport}), nil
	})
	// rtcCaps(kind, receiver) is getCapabilities' JSON, or "".
	set("rtcCaps", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(webrtc.Capabilities(str(c, 0), c.Argument(1).ToBoolean())), nil
	})
	// rtcNew(certificate id) is a new connection's id; without a
	// certificate it makes one.
	set("rtcNew", func(c wjs.FunctionCall) (wjs.Value, error) {
		cert, _ := h.objs[integer(c, 0)].(*webrtc.Certificate)
		if cert == nil {
			var err error
			if cert, err = webrtc.NewCertificate(0, webrtc.DefaultCertLifetime, time.Now()); err != nil {
				return none, err
			}
		}
		return r.val(h.keep(webrtc.NewPeerConnection(cert))), nil
	})
	set("rtcFree", func(c wjs.FunctionCall) (wjs.Value, error) {
		if pc, ok := h.objs[integer(c, 0)].(*webrtc.PeerConnection); ok {
			pc.Close()
			for k, v := range h.objs {
				if t, ok := v.(*webrtc.Transceiver); ok && slices.Contains(pc.Transceivers, t) {
					delete(h.objs, k)
				}
			}
		}
		delete(h.objs, integer(c, 0))
		return none, nil
	})
	// rtcAddTransceiver(pc, kind, direction, rids, byTrack) is the new
	// transceiver's state.
	set("rtcAddTransceiver", func(c wjs.FunctionCall) (wjs.Value, error) {
		pc := pcOf(c)
		kind := webrtc.Audio
		if str(c, 1) == "video" {
			kind = webrtc.Video
		}
		t := webrtc.NewTransceiver(kind, direction(str(c, 2)))
		for _, rid := range r.strings(c.Argument(3)) {
			t.Rids = append(t.Rids, rid+" send")
		}
		pc.Transceivers = append(pc.Transceivers, t)
		return r.val(transceiver(t)), nil
	})
	// rtcTransceivers(pc) is the state of each of its transceivers.
	set("rtcTransceivers", func(c wjs.FunctionCall) (wjs.Value, error) {
		pc := pcOf(c)
		out := make([]any, len(pc.Transceivers))
		for i, t := range pc.Transceivers {
			out[i] = transceiver(t)
		}
		return r.val(out), nil
	})
	tOf := func(c wjs.FunctionCall) *webrtc.Transceiver {
		t, _ := h.objs[integer(c, 1)].(*webrtc.Transceiver)
		return t
	}
	set("rtcSetDirection", func(c wjs.FunctionCall) (wjs.Value, error) {
		if t := tOf(c); t != nil {
			t.Direction = direction(str(c, 2))
		}
		return none, nil
	})
	// rtcStop(pc, transceiver) stops it: at once if it was never
	// negotiated, else once the next offer/answer is.
	set("rtcStop", func(c wjs.FunctionCall) (wjs.Value, error) {
		if t := tOf(c); t != nil {
			t.Stopping = true
			if !t.HasMid {
				t.Stopped = true
			}
		}
		return none, nil
	})
	set("rtcWantData", func(c wjs.FunctionCall) (wjs.Value, error) {
		pcOf(c).WantData = true
		return none, nil
	})
	set("rtcRestartIce", func(c wjs.FunctionCall) (wjs.Value, error) {
		pcOf(c).RestartIce()
		return none, nil
	})
	set("rtcNeeded", func(c wjs.FunctionCall) (wjs.Value, error) {
		pc := pcOf(c)
		return r.val(pc.Signaling == webrtc.Stable && pc.NegotiationNeeded()), nil
	})
	// rtcOffer(pc, iceRestart) is a new offer's SDP.
	set("rtcOffer", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(pcOf(c).CreateOffer(c.Argument(1).ToBoolean()).Serialize()), nil
	})
	set("rtcAnswer", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(pcOf(c).CreateAnswer().Serialize()), nil
	})
	// rtcSet(pc, local, type, sdp) sets a description and is the
	// signaling state it left, or fails.
	set("rtcSet", func(c wjs.FunctionCall) (wjs.Value, error) {
		pc := pcOf(c)
		local, typ := c.Argument(1).ToBoolean(), str(c, 2)
		var s *webrtc.Session
		if typ != webrtc.Rollback {
			var perr *webrtc.ParseError
			if s, _, perr = webrtc.Parse(str(c, 3)); perr != nil {
				return fail(&webrtc.Error{Name: "OperationError", Message: "Failed to parse SessionDescription. " + perr.Error()}), nil
			}
		}
		var e *webrtc.Error
		if local {
			e = pc.SetLocal(typ, s)
		} else {
			_, e = pc.SetRemote(typ, s)
		}
		if e != nil {
			return fail(e), nil
		}
		return r.val(pc.Signaling), nil
	})
	// rtcSignaling(pc) is its signaling state.
	set("rtcSignaling", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(pcOf(c).Signaling), nil
	})
	// rtcDescriptions(pc) is the SDP and type of its pending and current,
	// local and remote descriptions, null where it has none.
	set("rtcDescriptions", func(c wjs.FunctionCall) (wjs.Value, error) {
		pc := pcOf(c)
		out := make([]any, 4)
		for i, d := range []*webrtc.Description{pc.PendingLocal, pc.CurrentLocal, pc.PendingRemote, pc.CurrentRemote} {
			if d != nil {
				out[i] = []any{d.Type, d.S.Serialize()}
			}
		}
		return r.val(out), nil
	})
	// rtcAddCandidate(pc, candidate, mid, index) applies a remote
	// candidate; an empty one ends them.
	set("rtcAddCandidate", func(c wjs.FunctionCall) (wjs.Value, error) {
		pc := pcOf(c)
		d := pc.RemoteDescription()
		if d == nil {
			return fail(&webrtc.Error{Name: "InvalidStateError", Message: "The remote description was null"}), nil
		}
		mid, idx := c.Argument(2), c.Argument(3)
		var content *webrtc.Content
		if !mid.IsNull() && !mid.IsUndefined() {
			for _, k := range d.S.Contents {
				if k.Mid == mid.String() {
					content = k
				}
			}
		} else if i := int(num(c, 3)); !idx.IsNull() && i >= 0 && i < len(d.S.Contents) {
			content = d.S.Contents[i]
		}
		cand := str(c, 1)
		bad := fail(&webrtc.Error{Name: "OperationError", Message: "Error processing ICE candidate"})
		if content == nil {
			return bad, nil
		}
		if cand == "" {
			return none, nil
		}
		k, err := webrtc.ParseCandidate(cand)
		if err != nil {
			return bad, nil
		}
		content.Candidates = append(content.Candidates, k)
		return none, nil
	})
	set("rtcClose", func(c wjs.FunctionCall) (wjs.Value, error) {
		pcOf(c).Close()
		return none, nil
	})
	// rtcGather(pc) gathers its candidates, which are the a=candidate
	// lines rtcLocalCandidate puts in its local description, one by one.
	set("rtcGather", func(c wjs.FunctionCall) (wjs.Value, error) {
		pc := pcOf(c)
		cands := pc.Gather()
		out := make([]any, len(cands))
		for i, k := range cands {
			out[i] = h.keep(k)
		}
		return r.val(out), nil
	})
	// rtcLocalCandidate(pc, candidate) adds a gathered candidate to the
	// local description and is its line, mid and m= index.
	set("rtcLocalCandidate", func(c wjs.FunctionCall) (wjs.Value, error) {
		pc := pcOf(c)
		k, _ := h.objs[integer(c, 1)].(*webrtc.Candidate)
		delete(h.objs, integer(c, 1))
		if k == nil {
			return r.val(nil), nil
		}
		mid, idx := pc.AddLocalCandidate(k)
		if idx < 0 {
			return r.val(nil), nil
		}
		return r.val([]any{k.Attribute(true), mid, idx, k.Ufrag}), nil
	})
}

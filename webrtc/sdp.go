// Package webrtc is the WebRTC of Chrome 143: session descriptions, offers
// and answers, ICE candidates and their gathering, as libwebrtc writes and
// reads them.
package webrtc

import (
	"encoding/base64"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
)

// Media kinds of a content.
const (
	Audio = iota
	Video
	Data
	Unsupported
)

// Directions of an RTP content or transceiver.
const (
	SendRecv = iota
	SendOnly
	RecvOnly
	Inactive
	Stopped
)

// DirectionName is the name of a direction as SDP and RTCRtpTransceiver
// write it.
func DirectionName(d int) string {
	return [...]string{"sendrecv", "sendonly", "recvonly", "inactive", "stopped"}[d]
}

// Msid signaling bits.
const (
	MsidNotUsed      = 0
	MsidSemantic     = 1
	MsidMediaSection = 2
	MsidSsrc         = 4
)

const (
	defaultSctpMaxMessage = 65536
	maxAudioChannels      = 24
	wildcardPT            = -1
)

// Codec is one payload type of an RTP content.
type Codec struct {
	ID            int
	Name          string
	Clock         int
	Channels      int
	Params        map[string]string
	Feedback      []Feedback
	Packetization string
}

// Feedback is an a=rtcp-fb value.
type Feedback struct{ ID, Param string }

func (c *Codec) addFeedback(f Feedback) {
	if !slices.Contains(c.Feedback, f) {
		c.Feedback = append(c.Feedback, f)
	}
}

func (c *Codec) setParam(k, v string) {
	if c.Params == nil {
		c.Params = map[string]string{}
	}
	c.Params[k] = v
}

// Extension is an RTP header extension.
type Extension struct {
	ID      int
	URI     string
	Encrypt bool
}

// SsrcGroup is an a=ssrc-group.
type SsrcGroup struct {
	Semantics string
	Ssrcs     []uint32
}

// Stream is a track sent in an RTP content.
type Stream struct {
	ID        string
	StreamIDs []string
	Cname     string
	Ssrcs     []uint32
	Groups    []SsrcGroup
	Rids      []string
}

// Fingerprint is a DTLS certificate's digest.
type Fingerprint struct {
	Algorithm string
	Digest    []byte
}

// String is the fingerprint as a=fingerprint writes it.
func (f *Fingerprint) String() string {
	var b strings.Builder
	for i, c := range f.Digest {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(strings.ToUpper(hex.EncodeToString([]byte{c})))
	}
	return b.String()
}

// Transport is a content's ICE and DTLS parameters.
type Transport struct {
	Ufrag, Pwd  string
	Options     []string
	Lite        bool
	Fingerprint *Fingerprint
	Role        string
}

// Content is one m= section.
type Content struct {
	Mid        string
	Kind       int
	MediaType  string
	Protocol   string
	Rejected   bool
	BundleOnly bool
	Port       int
	Addr       string
	IPv6       bool
	Bandwidth  int
	BwType     string
	Transport  Transport
	Candidates []*Candidate

	SctpPort       int
	MaxMessageSize int
	Sctpmap        bool
	SctpInit       []byte

	Codecs        []Codec
	Extensions    []Extension
	Direction     int
	Streams       []Stream
	RtcpMux       bool
	RtcpRsize     bool
	Remote        bool
	Conference    bool
	AllowMixed    bool
	AckCcfb       bool
	RecvRids      []string
	Simulcast     string
	payloadTypes  []int
	hasSctpPortAt bool
}

// Session is a session description.
type Session struct {
	ID, Version string
	Bundles     [][]string
	AllowMixed  bool
	Msid        int
	Contents    []*Content
}

func isTokenChar(c byte) bool {
	return c == 0x21 || c >= 0x23 && c <= 0x27 || c == 0x2a || c == 0x2b || c == 0x2d || c == 0x2e ||
		c >= 0x30 && c <= 0x39 || c >= 0x41 && c <= 0x5a || c >= 0x5e && c <= 0x7e
}

func allToken(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isTokenChar(s[i]) {
			return false
		}
	}
	return true
}

// IsRTP is IsRtpProtocol.
func IsRTP(p string) bool {
	if p == "" {
		return true
	}
	i := strings.Index(p, "RTP/")
	if i < 0 {
		return false
	}
	return i == 0 || !isAlpha(p[i-1])
}

func isAlpha(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// IsDtlsSctp is whether p carries data channels over DTLS.
func IsDtlsSctp(p string) bool {
	return p == "UDP/DTLS/SCTP" || p == "TCP/DTLS/SCTP" || p == "DTLS/SCTP"
}

// Serialize writes s as SdpSerialize does.
func (s *Session) Serialize() string {
	var b strings.Builder
	line := func(l string) { b.WriteString(l); b.WriteString("\r\n") }
	line("v=0")
	id, ver := s.ID, s.Version
	if id == "" {
		id = "0"
	}
	if ver == "" {
		ver = "0"
	}
	line("o=- " + id + " " + ver + " IN IP4 127.0.0.1")
	line("s=-")
	line("t=0 0")
	for _, g := range s.Bundles {
		line("a=group:BUNDLE" + joinPrefixed(g))
	}
	if s.AllowMixed {
		line("a=extmap-allow-mixed")
	}
	if s.Msid != MsidNotUsed {
		ids := map[string]bool{}
		for _, k := range []int{Audio, Video} {
			for _, c := range s.Contents {
				if c.Kind == k {
					for _, st := range c.Streams {
						for _, i := range st.StreamIDs {
							ids[i] = true
						}
					}
					break
				}
			}
		}
		keys := make([]string, 0, len(ids))
		for k := range ids {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		line("a=msid-semantic: WMS" + joinPrefixed(keys))
	}
	for _, c := range s.Contents {
		if c.Transport.Lite {
			line("a=ice-lite")
			break
		}
	}
	for _, c := range s.Contents {
		c.serialize(line, s.Msid)
	}
	return b.String()
}

func joinPrefixed(xs []string) string {
	var b strings.Builder
	for _, x := range xs {
		b.WriteByte(' ')
		b.WriteString(x)
	}
	return b.String()
}

func itoa(i int) string { return strconv.Itoa(i) }

func (c *Content) serialize(line func(string), msid int) {
	typ, fmt := c.MediaType, ""
	switch c.Kind {
	case Audio, Video:
		typ = [...]string{"audio", "video"}[c.Kind]
		for _, k := range c.Codecs {
			fmt += " " + itoa(k.ID)
		}
	case Data:
		typ = "application"
		if c.Sctpmap {
			fmt = " " + itoa(c.SctpPort)
		} else {
			fmt = " webrtc-datachannel"
		}
	}
	if fmt == "" {
		fmt = " 0"
	}
	port := "9"
	if c.Rejected || c.BundleOnly {
		port = "0"
	} else if c.Addr != "" {
		port = itoa(c.Port)
	}
	line("m=" + typ + " " + port + " " + c.Protocol + fmt)
	switch {
	case c.Addr == "":
		line("c=IN IP4 0.0.0.0")
	case c.IPv6:
		line("c=IN IP6 " + c.Addr)
	default:
		line("c=IN IP4 " + c.Addr)
	}
	if c.BwType == "AS" && c.Bandwidth >= 1000 {
		line("b=AS:" + itoa(c.Bandwidth/1000))
	} else if c.BwType == "TIAS" && c.Bandwidth > 0 {
		line("b=TIAS:" + itoa(c.Bandwidth))
	}
	if c.BundleOnly {
		line("a=bundle-only")
	}
	if IsRTP(c.Protocol) {
		if l := rtcpLine(c.Candidates); l != "" {
			line(l)
		}
	}
	for _, k := range c.Candidates {
		line("a=" + k.Attribute(false))
	}
	t := &c.Transport
	if t.Ufrag != "" {
		line("a=ice-ufrag:" + t.Ufrag)
	}
	if t.Pwd != "" {
		line("a=ice-pwd:" + t.Pwd)
	}
	if len(t.Options) > 0 {
		line("a=ice-options:" + strings.Join(t.Options, " "))
	}
	if t.Fingerprint != nil {
		line("a=fingerprint:" + t.Fingerprint.Algorithm + " " + t.Fingerprint.String())
		if t.Role != "" {
			line("a=setup:" + t.Role)
		}
	}
	line("a=mid:" + c.Mid)
	if IsDtlsSctp(c.Protocol) {
		if c.Kind != Data {
			return
		}
		if c.Sctpmap {
			line("a=sctpmap:" + itoa(c.SctpPort) + " webrtc-datachannel 1024")
			return
		}
		line("a=sctp-port:" + itoa(c.SctpPort))
		if c.MaxMessageSize != defaultSctpMaxMessage {
			line("a=max-message-size:" + itoa(c.MaxMessageSize))
		}
		if c.SctpInit != nil {
			line("a=sctp-init:" + base64.StdEncoding.EncodeToString(c.SctpInit))
		}
		return
	}
	if IsRTP(c.Protocol) && c.Kind <= Video {
		c.serializeRTP(line, msid)
	}
}

// rtcpLine is GetRtcpLine.
func rtcpLine(cands []*Candidate) string {
	port, ip, v6 := DefaultDestination(cands, 2)
	if v6 {
		return "a=rtcp:" + port + " IN IP6 " + ip
	}
	return "a=rtcp:" + port + " IN IP4 " + ip
}

// DefaultDestination is GetDefaultDestination: the address of the most
// preferred UDP candidate of a component, IPv4 before IPv6.
func DefaultDestination(cands []*Candidate, component int) (port, ip string, v6 bool) {
	port, ip = "9", "0.0.0.0"
	pref, fam := uint32(0), 0
	for _, k := range cands {
		if k.Component != component || k.Protocol != "udp" {
			continue
		}
		p, f := k.Priority>>24, k.family()
		if p <= pref && fam == f || fam == 4 && f == 6 {
			continue
		}
		pref, fam = p, f
		port, ip, v6 = itoa(k.Port), k.ip(), f == 6
	}
	return port, ip, v6
}

func (c *Content) serializeRTP(line func(string), msid int) {
	if c.AllowMixed {
		line("a=extmap-allow-mixed")
	}
	for _, e := range c.Extensions {
		l := "a=extmap:" + itoa(e.ID)
		if e.Encrypt {
			l += " urn:ietf:params:rtp-hdrext:encrypt"
		}
		line(l + " " + e.URI)
	}
	switch c.Direction {
	case Stopped, Inactive:
		line("a=inactive")
	case SendOnly:
		line("a=sendonly")
	case RecvOnly:
		line("a=recvonly")
	default:
		line("a=sendrecv")
	}
	if msid&MsidMediaSection != 0 && len(c.Streams) == 1 {
		st := c.Streams[0]
		ids := st.StreamIDs
		if len(ids) == 0 {
			ids = []string{"-"}
		}
		for _, id := range ids {
			line("a=msid:" + id + " " + st.ID)
		}
	}
	if c.RtcpMux {
		line("a=rtcp-mux")
	}
	if c.RtcpRsize {
		line("a=rtcp-rsize")
	}
	if c.Conference {
		line("a=x-google-flag:conference")
	}
	if c.Remote {
		line("a=remote-net-estimate")
	}
	c.serializeRtpmap(line)
	for _, st := range c.Streams {
		for _, g := range st.Groups {
			if len(g.Ssrcs) == 0 {
				continue
			}
			l := "a=ssrc-group:" + g.Semantics
			for _, s := range g.Ssrcs {
				l += " " + strconv.FormatUint(uint64(s), 10)
			}
			line(l)
		}
		for _, s := range st.Ssrcs {
			ss := strconv.FormatUint(uint64(s), 10)
			line("a=ssrc:" + ss + " cname:" + st.Cname)
			if msid&MsidSsrc != 0 {
				id := "-"
				if len(st.StreamIDs) > 0 && st.StreamIDs[0] != "" {
					id = st.StreamIDs[0]
				}
				line("a=ssrc:" + ss + " msid:" + id + " " + st.ID)
			}
		}
		for _, r := range st.Rids {
			line("a=rid:" + r)
		}
	}
	for _, r := range c.RecvRids {
		line("a=rid:" + r)
	}
	if c.Simulcast != "" {
		line("a=simulcast:" + c.Simulcast)
	}
}

// FmtpLine is WriteFmtpParameters: the parameters but ptime and maxptime,
// in key order.
func FmtpLine(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k != "ptime" && k != "maxptime" {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(';')
		}
		if k != "" {
			b.WriteString(k)
			b.WriteByte('=')
		}
		b.WriteString(params[k])
	}
	return b.String()
}

func (c *Content) serializeRtpmap(line func(string)) {
	extras := func(k *Codec) {
		for _, f := range k.Feedback {
			pt := itoa(k.ID)
			if k.ID == wildcardPT {
				pt = "*"
			}
			l := "a=rtcp-fb:" + pt + " " + f.ID
			if f.Param != "" {
				l += " " + f.Param
			}
			line(l)
		}
		if f := FmtpLine(k.Params); f != "" {
			line("a=fmtp:" + itoa(k.ID) + " " + f)
		}
	}
	if c.Kind == Video {
		for i := range c.Codecs {
			k := &c.Codecs[i]
			if k.ID != wildcardPT {
				line("a=rtpmap:" + itoa(k.ID) + " " + k.Name + "/90000")
			}
			if k.Packetization != "" {
				line("a=packetization:" + itoa(k.ID) + " " + k.Packetization)
			}
			extras(k)
		}
	} else {
		var ptimes, maxptimes []int
		maxMin := 0
		for i := range c.Codecs {
			k := &c.Codecs[i]
			l := "a=rtpmap:" + itoa(k.ID) + " " + k.Name + "/" + itoa(k.Clock)
			if k.Channels != 1 {
				l += "/" + itoa(k.Channels)
			}
			line(l)
			extras(k)
			if v, ok := intParam(k.Params, "minptime"); ok {
				maxMin = max(maxMin, v)
			}
			if v, ok := intParam(k.Params, "ptime"); ok {
				ptimes = append(ptimes, v)
			}
			if v, ok := intParam(k.Params, "maxptime"); ok {
				maxptimes = append(maxptimes, v)
			}
		}
		minMax := int(^uint32(0) >> 1)
		if len(maxptimes) > 0 {
			minMax = slices.Min(maxptimes)
			line("a=maxptime:" + itoa(minMax))
		}
		if len(ptimes) > 0 {
			p := max(min(slices.Min(ptimes), minMax), maxMin)
			line("a=ptime:" + itoa(p))
		}
	}
	if c.AckCcfb {
		line("a=rtcp-fb:* ack ccfb")
	}
}

func intParam(p map[string]string, k string) (int, bool) {
	v, ok := p[k]
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	return n, err == nil
}

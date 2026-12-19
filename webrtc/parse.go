package webrtc

import (
	"encoding/base64"
	"encoding/hex"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// ParseError is an SdpParseError: the line that failed and why.
type ParseError struct{ Line, Description string }

func (e *ParseError) Error() string { return e.Line + " " + e.Description }

type parser struct {
	msg string
	pos int
	err *ParseError
}

func (p *parser) failAt(at int, desc string) bool {
	line := p.msg[at:]
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = strings.TrimSuffix(line[:i], "\r")
	}
	p.err = &ParseError{line, desc}
	return false
}

func (p *parser) fail(line, desc string) bool {
	p.err = &ParseError{line, desc}
	return false
}

func (p *parser) isType(t byte, at int) bool {
	return len(p.msg) >= at+2 && p.msg[at] == t && p.msg[at+1] == '='
}

// line is GetLine.
func (p *parser) line() (string, bool) {
	end := strings.IndexByte(p.msg[p.pos:], '\n')
	if end < 0 {
		return "", false
	}
	end += p.pos
	l := strings.TrimSuffix(p.msg[p.pos:end], "\r")
	if len(l) < 3 || l[0] < 'a' || l[0] > 'z' || l[1] != '=' || l[0] != 's' && l[2] == ' ' {
		return "", false
	}
	p.pos = end + 1
	return l, true
}

func (p *parser) lineOf(t byte) (string, bool) {
	if p.isType(t, p.pos) {
		return p.line()
	}
	return "", false
}

func (p *parser) expect(t byte) bool {
	return p.failAt(p.pos, "Expect line: "+string(t)+"=")
}

func hasAttr(line, attr string) bool {
	if !strings.HasPrefix(line[2:], attr) {
		return false
	}
	n := 2 + len(attr)
	return n == len(line) || line[n] == ':' || line[n] == ' '
}

// value is GetValue.
func (p *parser) value(line, attr string) (string, bool) {
	left, v, ok := tokenizeFirst(line, ':')
	if !ok || !strings.HasSuffix(left, attr) {
		return "", p.fail(line, "Failed to get the value of attribute: "+attr)
	}
	return v, true
}

func (p *parser) token(line, attr string) (string, bool) {
	v, ok := p.value(line, attr)
	if !ok {
		return "", false
	}
	if !allToken(v) {
		return "", p.fail(line, "Illegal character found in the value of "+attr)
	}
	return v, true
}

func (p *parser) intOf(line, s string) (int, bool) {
	n, ok := fromString(s)
	if !ok {
		return 0, p.fail(line, "Invalid value: "+s+".")
	}
	return n, true
}

// fromString is libwebrtc's FromString for int: a whole decimal number,
// sign allowed.
func fromString(s string) (int, bool) {
	n, err := strconv.ParseInt(s, 10, 32)
	return int(n), err == nil
}

func (p *parser) payloadType(line, s string) (int, bool) {
	n, ok := p.intOf(line, s)
	return n, ok && n >= 0 && n <= 127
}

// Parse is SdpDeserialize.
func Parse(msg string) (*Session, []*Candidate, *ParseError) {
	p := &parser{msg: msg}
	s := &Session{}
	var td Transport
	var exts []Extension
	conn := connAddr{}
	if !p.session(s, &td, &exts, &conn) || !p.media(s, &td, exts, conn) {
		return nil, nil, p.err
	}
	var cands []*Candidate
	for _, c := range s.Contents {
		cands = append(cands, c.Candidates...)
	}
	return s, cands, nil
}

type connAddr struct {
	addr string
	v6   bool
}

func (p *parser) session(s *Session, td *Transport, exts *[]Extension, conn *connAddr) bool {
	if _, ok := p.lineOf('v'); !ok {
		return p.expect('v')
	}
	l, ok := p.lineOf('o')
	if !ok {
		return p.expect('o')
	}
	f := splitSpace(l[2:])
	if len(f) != 6 {
		return p.fail(l, "Expects 6 fields.")
	}
	s.ID, s.Version = f[1], f[2]
	if _, ok := p.lineOf('s'); !ok {
		return p.expect('s')
	}
	for _, t := range "iuep" {
		p.lineOf(byte(t))
	}
	if l, ok := p.lineOf('c'); ok && !p.connection(l, conn) {
		return false
	}
	for {
		if _, ok := p.lineOf('b'); !ok {
			break
		}
	}
	if _, ok := p.lineOf('t'); !ok {
		return p.expect('t')
	}
	for {
		if _, ok := p.lineOf('r'); !ok {
			break
		}
	}
	for {
		if _, ok := p.lineOf('t'); !ok {
			break
		}
		for {
			if _, ok := p.lineOf('r'); !ok {
				break
			}
		}
	}
	p.lineOf('z')
	p.lineOf('k')
	for {
		l, ok := p.lineOf('a')
		if !ok {
			break
		}
		switch {
		case hasAttr(l, "group"):
			if !p.group(l, s) {
				return false
			}
		case hasAttr(l, "ice-ufrag"):
			if td.Ufrag, ok = p.value(l, "ice-ufrag"); !ok {
				return false
			}
		case hasAttr(l, "ice-pwd"):
			if td.Pwd, ok = p.value(l, "ice-pwd"); !ok {
				return false
			}
		case hasAttr(l, "ice-lite"):
			td.Lite = true
		case hasAttr(l, "ice-options"):
			if !p.iceOptions(l, &td.Options) {
				return false
			}
		case hasAttr(l, "fingerprint"):
			if td.Fingerprint != nil {
				return p.fail(l, "Can't have multiple fingerprint attributes at the same level.")
			}
			if td.Fingerprint, ok = p.fingerprint(l); !ok {
				return false
			}
		case hasAttr(l, "setup"):
			if td.Role, ok = p.setup(l); !ok {
				return false
			}
		case hasAttr(l, "msid-semantic"):
			v, ok := p.value(l, "msid-semantic")
			if !ok {
				return false
			}
			if strings.Contains(strings.ToLower(v), "wms") {
				s.Msid = MsidSemantic
			}
		case hasAttr(l, "extmap-allow-mixed"):
			s.AllowMixed = true
		case hasAttr(l, "extmap"):
			e, ok := p.extmap(l)
			if !ok {
				return false
			}
			*exts = append(*exts, e)
		}
	}
	return true
}

func (p *parser) connection(l string, c *connAddr) bool {
	_, right, ok := tokenizeFirst(l, '=')
	if !ok {
		return p.fail(l, "Failed to parse the network type.")
	}
	tok, right, ok := tokenizeFirst(right, ' ')
	if !ok || tok != "IN" {
		return p.fail(l, "Failed to parse the connection data. The network type is not currently supported.")
	}
	tok, right, ok = tokenizeFirst(right, ' ')
	if !ok {
		return p.fail(l, "Failed to parse the address type.")
	}
	if strings.Contains(right, "/") {
		return p.fail(l, "Failed to parse the connection data. Multicast is not currently supported.")
	}
	if a, err := netip.ParseAddr(right); err == nil {
		if a.Is4() && tok != "IP4" || a.Is6() && tok != "IP6" {
			return p.fail(l, "Failed to parse the connection data. The address type is mismatching.")
		}
		c.addr, c.v6 = a.String(), a.Is6()
	}
	return true
}

func (p *parser) group(l string, s *Session) bool {
	f := splitSpace(l[2:])
	sem, ok := p.value(f[0], "group")
	if !ok {
		return p.fail(l, "Failed to parse group attribute.")
	}
	for _, t := range f[1:] {
		if !allToken(t) {
			return p.fail(l, "Failed to parse group tag.")
		}
	}
	if sem == "BUNDLE" {
		s.Bundles = append(s.Bundles, slices.Clone(f[1:]))
	}
	return true
}

func (p *parser) iceOptions(l string, opts *[]string) bool {
	v, ok := p.value(l, "ice-options")
	if !ok {
		return false
	}
	*opts = append(*opts, splitSpace(v)...)
	return true
}

var digestSizes = map[string]int{"sha-1": 20, "sha-224": 28, "sha-256": 32, "sha-384": 48, "sha-512": 64}

func (p *parser) fingerprint(l string) (*Fingerprint, bool) {
	f := splitSpace(l[2:])
	if len(f) != 2 {
		return nil, p.fail(l, "Expects 2 fields.")
	}
	alg, ok := p.value(f[0], "fingerprint")
	if !ok {
		return nil, false
	}
	alg = strings.ToLower(alg)
	d, ok := decodeFingerprint(f[1])
	if _, known := digestSizes[alg]; !known || !ok {
		return nil, p.fail(l, "Failed to create fingerprint from the digest.")
	}
	return &Fingerprint{alg, d}, true
}

// decodeFingerprint is hex_decode_with_delimiter with ':'.
func decodeFingerprint(s string) ([]byte, bool) {
	if s == "" || (len(s)+1)%3 != 0 || (len(s)+1)/3 > 64 {
		return nil, false
	}
	out := make([]byte, 0, (len(s)+1)/3)
	for i := 0; i < len(s); i += 3 {
		b, err := hex.DecodeString(s[i : i+2])
		if err != nil || i+2 < len(s) && s[i+2] != ':' {
			return nil, false
		}
		out = append(out, b[0])
	}
	return out, true
}

func (p *parser) setup(l string) (string, bool) {
	f := strings.Split(l[2:], ":")
	if len(f) != 2 {
		return "", p.fail(l, "Expects 2 fields.")
	}
	switch f[1] {
	case "active", "passive", "actpass", "holdconn":
		return f[1], true
	}
	return "", p.fail(l, "Invalid attribute value.")
}

func (p *parser) extmap(l string) (Extension, bool) {
	f := splitSpace(l[2:])
	if len(f) < 2 {
		return Extension{}, p.fail(l, "Expects at least 2 fields.")
	}
	uri := f[1]
	vd, ok := p.value(f[0], "extmap")
	if !ok {
		return Extension{}, false
	}
	id, ok := p.intOf(l, strings.Split(vd, "/")[0])
	if !ok {
		return Extension{}, false
	}
	enc := false
	const encURI = "urn:ietf:params:rtp-hdrext:encrypt"
	if uri == encURI {
		if len(f) < 3 {
			return Extension{}, p.fail(l, "Expects at least 3 fields.")
		}
		enc, uri = true, f[2]
		if uri == encURI {
			return Extension{}, p.fail(l, "Recursive encrypted header.")
		}
	}
	return Extension{id, uri, enc}, true
}

func (p *parser) media(s *Session, td *Transport, exts []Extension, conn connAddr) bool {
	index := -1
	msid := s.Msid
	for {
		ml, ok := p.lineOf('m')
		if !ok {
			break
		}
		index++
		f := splitSpace(ml[2:])
		if len(f) < 4 {
			return p.fail(ml, "Expects at least 4 fields.")
		}
		rejected := f[1] == "0"
		port, ok := fromString(f[1])
		if !ok || port < 0 || port > 65535 {
			return p.fail(ml, "The port number is invalid")
		}
		proto := f[2]
		var pts []int
		if IsRTP(proto) {
			for _, x := range f[3:] {
				pt, ok := p.payloadType(ml, x)
				if !ok {
					return false
				}
				pts = append(pts, pt)
			}
		}
		c := &Content{Protocol: proto, Transport: *td, payloadTypes: pts}
		c.Transport.Options = slices.Clone(td.Options)
		mt := f[0]
		if (mt == "video" || mt == "audio") && !IsRTP(proto) {
			return p.fail(ml, "Unsupported protocol for media type")
		}
		switch {
		case mt == "video":
			c.Kind = Video
		case mt == "audio":
			c.Kind = Audio
		case mt == "application" && IsDtlsSctp(proto):
			c.Kind = Data
			c.MaxMessageSize = defaultSctpMaxMessage
			if n, ok := fromString(f[3]); ok {
				c.SctpPort, c.Sctpmap = n, true
			}
		default:
			c.Kind, c.MediaType = Unsupported, mt
		}
		sectionMsid := 0
		if !p.content(c, index, &sectionMsid) {
			return false
		}
		if c.Kind == Audio || c.Kind == Video {
			pref := map[int]int{}
			for i, pt := range pts {
				pref[pt] = len(pts) + 1 - i
			}
			slices.SortStableFunc(c.Codecs, func(a, b Codec) int { return pref[b.ID] - pref[a.ID] })
			backfill(c.Codecs)
		}
		msid |= sectionMsid
		if c.BundleOnly {
			if !rejected {
				c.BundleOnly = false
			}
		} else {
			c.Rejected = rejected
		}
		switch {
		case c.Kind == Unsupported:
			c.Rejected = true
		case c.Kind != Data:
			if len(exts) > 0 && len(c.Extensions) > 0 {
				return p.fail("", "The a=extmap MUST be either all session level or all media level.")
			}
			c.Extensions = append(c.Extensions, exts...)
		}
		if c.Addr == "" {
			c.Addr, c.IPv6 = conn.addr, conn.v6
		}
		c.Port = port
		s.Contents = append(s.Contents, c)
	}
	if dupMsid(s) {
		return p.failAt(p.pos, "Duplicate a=msid lines detected")
	}
	s.Msid = msid
	if index == -1 && p.pos != len(p.msg) {
		return p.failAt(p.pos, "Expects m line.")
	}
	return true
}

func dupMsid(s *Session) bool {
	seen := map[string]bool{}
	for _, c := range s.Contents {
		for _, st := range c.Streams {
			for _, id := range st.StreamIDs {
				k := id + " " + st.ID
				if seen[k] {
					return true
				}
				seen[k] = true
			}
		}
	}
	return false
}

type ssrcInfo struct {
	ssrc                   uint32
	cname, stream, trackID string
}

var staticAudio = []struct {
	name     string
	clock    int
	channels int
}{
	{"PCMU", 8000, 1}, {"reserved", 0, 0}, {"reserved", 0, 0}, {"GSM", 8000, 1}, {"G723", 8000, 1},
	{"DVI4", 8000, 1}, {"DVI4", 16000, 1}, {"LPC", 8000, 1}, {"PCMA", 8000, 1}, {"G722", 8000, 1},
	{"L16", 44100, 2}, {"L16", 44100, 1}, {"QCELP", 8000, 1}, {"CN", 8000, 1}, {"MPA", 90000, 1},
	{"G728", 8000, 1}, {"DVI4", 11025, 1}, {"DVI4", 22050, 1}, {"G729", 8000, 1},
}

func (p *parser) content(c *Content, index int, msid *int) bool {
	if c.Kind == Audio {
		for _, pt := range c.payloadTypes {
			if c.codec(pt) == nil && pt < len(staticAudio) {
				a := staticAudio[pt]
				c.Codecs = append(c.Codecs, Codec{ID: pt, Name: a.name, Clock: a.clock, Channels: a.channels})
			}
		}
	}
	var (
		mid             string
		infos           []ssrcInfo
		groups          []SsrcGroup
		maxptime, ptime string
		streamIDs       []string
		trackID         string
		rids            []string
		simulcast       string
		cands           []*Candidate
		rtp             = IsRTP(c.Protocol)
		sctp            = IsDtlsSctp(c.Protocol) && c.Kind == Data
		ok              bool
	)
	for !p.isType('m', p.pos) {
		l, got := p.line()
		if !got {
			if p.pos >= len(p.msg) {
				break
			}
			return p.failAt(p.pos, "Invalid SDP line.")
		}
		switch l[0] {
		case 'b':
			typ, bw, ok := tokenizeFirst(l[2:], ':')
			if !ok {
				return p.fail(l, "b= syntax error, does not match b=<modifier>:<bandwidth-value>.")
			}
			if typ != "AS" && typ != "TIAS" {
				continue
			}
			b, ok := p.intOf(l, bw)
			if !ok {
				return false
			}
			if typ == "AS" && b == -1 {
				continue
			}
			if b < 0 {
				return p.fail(l, "b="+typ+" value can't be negative.")
			}
			if typ == "AS" {
				b = min(b, (1<<31-1)/1000) * 1000
			}
			c.Bandwidth, c.BwType = b, typ
			continue
		case 'c':
			var ca connAddr
			if !p.connection(l, &ca) {
				return false
			}
			c.Addr, c.IPv6 = ca.addr, ca.v6
			continue
		case 'a':
		default:
			continue
		}
		switch {
		case hasAttr(l, "mid"):
			if mid, ok = p.token(l, "mid"); !ok {
				return false
			}
			c.Mid = mid
		case hasAttr(l, "bundle-only"):
			c.BundleOnly = true
		case hasAttr(l, "candidate"):
			k, err := ParseCandidate(l)
			if err != nil {
				return p.fail(l, err.Error())
			}
			cands = append(cands, k)
		case hasAttr(l, "ice-ufrag"):
			if c.Transport.Ufrag, ok = p.value(l, "ice-ufrag"); !ok {
				return false
			}
		case hasAttr(l, "ice-pwd"):
			if c.Transport.Pwd, ok = p.value(l, "ice-pwd"); !ok {
				return false
			}
		case hasAttr(l, "ice-options"):
			if !p.iceOptions(l, &c.Transport.Options) {
				return false
			}
		case hasAttr(l, "fmtp"):
			if !p.fmtp(l, c) {
				return false
			}
		case hasAttr(l, "fingerprint"):
			if c.Transport.Fingerprint, ok = p.fingerprint(l); !ok {
				return false
			}
		case hasAttr(l, "setup"):
			if c.Transport.Role, ok = p.setup(l); !ok {
				return false
			}
		case sctp:
			switch {
			case hasAttr(l, "sctp-port"):
				if c.Sctpmap {
					return p.fail(l, "sctp-port attribute can't be used with sctpmap.")
				}
				f := strings.Split(l[2:], ":")
				if len(f) < 2 {
					f = splitSpace(l[2:])
				}
				if len(f) < 2 {
					return p.fail(l, "Expects at least 2 fields.")
				}
				n, ok := fromString(f[1])
				if !ok {
					return p.fail(l, "Invalid sctp port value.")
				}
				c.SctpPort = n
			case hasAttr(l, "max-message-size"):
				f := strings.Split(l[2:], ":")
				if len(f) < 2 {
					return p.fail(l, "Expects at least 2 fields.")
				}
				n, ok := fromString(f[1])
				if !ok {
					return p.fail(l, "Invalid SCTP max message size.")
				}
				c.MaxMessageSize = n
			case hasAttr(l, "sctp-init"):
				v, ok := p.value(l, "sctp-init")
				if !ok {
					return false
				}
				b, err := base64.StdEncoding.DecodeString(v)
				if err != nil {
					return p.fail(l, "Base64 decoding of sctp-init failed.")
				}
				c.SctpInit = b
			}
		case rtp:
			if !p.rtpAttr(l, c, &infos, &groups, &maxptime, &ptime, &streamIDs, &trackID, &rids, &simulcast, msid) {
				return false
			}
		}
	}
	var sendRids []string
	if simulcast != "" {
		c.Simulcast = simulcast
		seen := map[string]bool{}
		for _, r := range rids {
			id, rest, _ := strings.Cut(r, " ")
			if seen[id] {
				continue
			}
			seen[id] = true
			if strings.HasPrefix(rest, "send") {
				sendRids = append(sendRids, r)
			} else {
				c.RecvRids = append(c.RecvRids, r)
			}
		}
	}
	if len(infos) > 0 {
		c.Streams = tracksFromSsrcs(infos, streamIDs, trackID, *msid)
	} else if c.Kind != Data && *msid&MsidMediaSection != 0 {
		if trackID == "" {
			trackID = RandomString(8)
		}
		c.Streams = []Stream{{ID: trackID, StreamIDs: streamIDs, Rids: sendRids}}
	}
	for _, g := range groups {
		if len(g.Ssrcs) == 0 {
			continue
		}
		for i := range c.Streams {
			if slices.Contains(c.Streams[i].Ssrcs, g.Ssrcs[0]) {
				c.Streams[i].Groups = append(c.Streams[i].Groups, g)
			}
		}
	}
	c.fromWildcard()
	for _, k := range c.Codecs {
		if k.Name == "" {
			return p.fail("", "Failed to parse codecs correctly.")
		}
	}
	if c.Kind == Audio {
		for _, kv := range [][2]string{{"maxptime", maxptime}, {"ptime", ptime}} {
			if kv[1] != "" {
				for i := range c.Codecs {
					c.Codecs[i].setParam(kv[0], kv[1])
				}
			}
		}
	}
	for _, k := range cands {
		k.Ufrag, k.Pwd = c.Transport.Ufrag, c.Transport.Pwd
	}
	c.Candidates = cands
	return true
}

func (p *parser) rtpAttr(l string, c *Content, infos *[]ssrcInfo, groups *[]SsrcGroup, maxptime, ptime *string,
	streamIDs *[]string, trackID *string, rids *[]string, simulcast *string, msid *int) bool {
	var ok bool
	switch {
	case hasAttr(l, "rtcp-mux"):
		c.RtcpMux = true
	case hasAttr(l, "rtcp-rsize"):
		c.RtcpRsize = true
	case hasAttr(l, "remote-net-estimate"):
		c.Remote = true
	case hasAttr(l, "ssrc-group"):
		f := splitSpace(l[2:])
		if len(f) < 2 {
			return p.fail(l, "Expects at least 2 fields.")
		}
		sem, ok := p.value(f[0], "ssrc-group")
		if !ok {
			return false
		}
		var ss []uint32
		for _, x := range f[1:] {
			n, err := strconv.ParseUint(x, 10, 32)
			if err != nil {
				return p.fail(l, "Invalid value: "+x+".")
			}
			if slices.Contains(ss, uint32(n)) {
				return p.fail(l, "Duplicate SSRC in ssrc-group")
			}
			ss = append(ss, uint32(n))
		}
		*groups = append(*groups, SsrcGroup{sem, ss})
	case hasAttr(l, "ssrc"):
		f1, f2, ok := tokenizeFirst(l[2:], ' ')
		if !ok {
			return p.fail(l, "Expects 2 fields.")
		}
		id, ok := p.value(f1, "ssrc")
		if !ok {
			return false
		}
		n, err := strconv.ParseUint(id, 10, 32)
		if err != nil {
			return p.fail(l, "Invalid value: "+id+".")
		}
		attr, v, ok := tokenizeFirst(f2, ':')
		if !ok {
			return p.fail(l, "Failed to get the ssrc attribute value from "+f2+". Expected format <attribute>:<value>.")
		}
		i := slices.IndexFunc(*infos, func(s ssrcInfo) bool { return s.ssrc == uint32(n) })
		if i < 0 {
			*infos = append(*infos, ssrcInfo{ssrc: uint32(n)})
			i = len(*infos) - 1
		}
		info := &(*infos)[i]
		switch attr {
		case "cname":
			info.cname = v
		case "msid":
			f := splitSpace(v)
			if len(f) == 0 || len(f) > 2 {
				return p.fail(l, "Expected format \"msid:<identifier>[ <appdata>]\".")
			}
			info.stream = f[0]
			if len(f) == 2 {
				info.trackID = f[1]
			}
			*msid |= MsidSsrc
		}
	case hasAttr(l, "rtpmap"):
		return p.rtpmap(l, c)
	case hasAttr(l, "maxptime"):
		if *maxptime, ok = p.value(l, "maxptime"); !ok {
			return false
		}
	case hasAttr(l, "packetization"):
		if c.Kind != Video {
			return true
		}
		f := splitSpace(l)
		if len(f) < 2 {
			return p.fail(l, "Failed to get the value of attribute: packetization")
		}
		v, ok := p.value(f[0], "packetization")
		if !ok {
			return false
		}
		pt, ok := p.payloadType(l, v)
		if !ok {
			return false
		}
		if f[1] == "raw" {
			c.update(pt).Packetization = "raw"
		}
	case hasAttr(l, "rtcp-fb"):
		f := splitSpace(l)
		if len(f) < 2 {
			return p.fail(l, "Failed to get the value of attribute: rtcp-fb")
		}
		v, ok := p.value(f[0], "rtcp-fb")
		if !ok {
			return false
		}
		pt := wildcardPT
		if v != "*" {
			if pt, ok = p.payloadType(l, v); !ok {
				return false
			}
		}
		c.update(pt).addFeedback(Feedback{f[1], strings.Join(f[2:], "")})
	case hasAttr(l, "ptime"):
		if *ptime, ok = p.value(l, "ptime"); !ok {
			return false
		}
	case hasAttr(l, "sendonly"):
		c.Direction = SendOnly
	case hasAttr(l, "recvonly"):
		c.Direction = RecvOnly
	case hasAttr(l, "inactive"):
		c.Direction = Inactive
	case hasAttr(l, "sendrecv"):
		c.Direction = SendRecv
	case hasAttr(l, "extmap-allow-mixed"):
		c.AllowMixed = true
	case hasAttr(l, "extmap"):
		e, ok := p.extmap(l)
		if !ok {
			return false
		}
		c.Extensions = append(c.Extensions, e)
	case hasAttr(l, "x-google-flag"):
		v, ok := p.value(l, "x-google-flag")
		if !ok {
			return false
		}
		if v == "conference" {
			c.Conference = true
		}
	case hasAttr(l, "msid"):
		if !p.msidAttr(l, streamIDs, trackID) {
			return false
		}
		*msid |= MsidMediaSection
	case hasAttr(l, "rid"):
		if len(l) > len("a=rid:") {
			*rids = append(*rids, l[len("a=rid:"):])
		}
	case hasAttr(l, "simulcast"):
		if len(l) <= len("a=simulcast:") {
			return p.fail(l, "Simulcast attribute is empty.")
		}
		if *simulcast != "" {
			return p.fail(l, "Multiple Simulcast attributes specified.")
		}
		*simulcast = l[len("a=simulcast:"):]
	}
	return true
}

func (p *parser) msidAttr(l string, streamIDs *[]string, trackID *string) bool {
	var f []string
	for _, x := range strings.Split(l[2:], " ") {
		if x != "" {
			f = append(f, x)
		}
	}
	if len(f) < 1 || len(f) > 2 {
		return p.fail(l, "Expected a stream ID and optionally a track ID")
	}
	if len(f) == 1 {
		if strings.HasSuffix(l, " ") {
			return p.fail(l, "Missing track ID in msid attribute.")
		}
		f = append(f, *trackID)
	}
	if *trackID != "" && *trackID != f[1] {
		return p.fail(l, "Two different track IDs in msid attribute in one m= section")
	}
	*trackID = f[1]
	id, ok := p.value(f[0], "msid")
	if !ok {
		return false
	}
	if id == "" {
		return p.fail(l, "Missing stream ID in msid attribute.")
	}
	if id != "-" && !slices.Contains(*streamIDs, id) {
		*streamIDs = append(*streamIDs, id)
	}
	return true
}

func (p *parser) rtpmap(l string, c *Content) bool {
	f := splitSpace(l[2:])
	if len(f) < 2 {
		return p.fail(l, "Expects at least 2 fields.")
	}
	v, ok := p.value(f[0], "rtpmap")
	if !ok {
		return false
	}
	pt, ok := p.payloadType(l, v)
	if !ok {
		return false
	}
	if !slices.Contains(c.payloadTypes, pt) {
		return true
	}
	cp := strings.Split(f[1], "/")
	if len(cp) < 2 || len(cp) > 3 {
		return p.fail(l, "Expected format \"<encoding name>/<clock rate>[/<encodingparameters>]\".")
	}
	clock, ok := p.intOf(l, cp[1])
	if !ok {
		return false
	}
	dup := func() bool {
		d := "Duplicate "
		if pt < 35 {
			d += "statically assigned"
		}
		return p.fail(l, d+" payload type with conflicting codec name or clock rate.")
	}
	if c.Kind == Video {
		for _, k := range c.Codecs {
			if k.Name != "" && k.ID == pt && (!strings.EqualFold(cp[0], k.Name) || clock != k.Clock) {
				return dup()
			}
		}
		k := c.update(pt)
		k.Name = cp[0]
		return true
	}
	ch := 1
	if len(cp) == 3 {
		n, err := strconv.ParseUint(cp[2], 10, 64)
		if err != nil {
			return p.fail(l, "Invalid value: "+cp[2]+".")
		}
		if n > maxAudioChannels {
			return p.fail(l, "At most 24 channels are supported.")
		}
		ch = int(n)
	}
	for _, k := range c.Codecs {
		if k.Name != "" && k.ID == pt && !strings.EqualFold(cp[0], k.Name) {
			return dup()
		}
	}
	k := c.update(pt)
	k.Name, k.Clock, k.Channels = cp[0], clock, ch
	return true
}

func (p *parser) fmtp(l string, c *Content) bool {
	if c.Kind != Audio && c.Kind != Video {
		return true
	}
	payload, params, ok := tokenizeFirst(l[2:], ' ')
	if !ok {
		return p.fail(l, "Expects at least 2 fields.")
	}
	v, ok := p.value(payload, "fmtp")
	if !ok {
		return false
	}
	pt, ok := p.payloadType(payload, v)
	if !ok {
		return false
	}
	k := c.update(pt)
	for _, x := range strings.Split(params, ";") {
		name, val, ok := tokenizeFirst(strings.TrimSpace(x), '=')
		if !ok {
			name, val = "", strings.TrimSpace(x)
		}
		k.setParam(name, val)
	}
	return true
}

func (c *Content) codec(pt int) *Codec {
	for i := range c.Codecs {
		if c.Codecs[i].ID == pt {
			return &c.Codecs[i]
		}
	}
	return nil
}

// update is GetCodecWithPayloadType followed by AddOrReplaceCodec: the
// codec of pt, added if missing.
func (c *Content) update(pt int) *Codec {
	if k := c.codec(pt); k != nil {
		return k
	}
	k := Codec{ID: pt}
	if c.Kind == Audio {
		k.Clock = 48000
	}
	c.Codecs = append(c.Codecs, k)
	return &c.Codecs[len(c.Codecs)-1]
}

func (c *Content) fromWildcard() {
	i := slices.IndexFunc(c.Codecs, func(k Codec) bool { return k.ID == wildcardPT })
	if i < 0 {
		return
	}
	w := c.Codecs[i]
	c.Codecs = slices.Delete(c.Codecs, i, i+1)
	for j := range c.Codecs {
		for _, f := range w.Feedback {
			c.Codecs[j].addFeedback(f)
		}
	}
	if slices.Contains(w.Feedback, Feedback{"ack", "ccfb"}) {
		c.AckCcfb = true
	}
}

// tracksFromSsrcs is CreateTracksFromSsrcInfos.
func tracksFromSsrcs(infos []ssrcInfo, streamIDs []string, trackID string, msid int) []Stream {
	var out []Stream
	for _, info := range infos {
		var ids []string
		var track string
		switch {
		case msid&MsidMediaSection != 0:
			ids, track = streamIDs, trackID
		case msid&MsidSsrc != 0:
			ids, track = []string{info.stream}, info.trackID
		case msid == MsidNotUsed:
			ids = []string{"default"}
		}
		i := slices.IndexFunc(out, func(s Stream) bool { return s.ID == track })
		if i < 0 {
			out = append(out, Stream{})
			i = len(out) - 1
		}
		st := &out[i]
		st.Ssrcs = append(st.Ssrcs, info.ssrc)
		st.Cname, st.StreamIDs, st.ID = info.cname, ids, track
	}
	for i := range out {
		if out[i].ID == "" {
			out[i].ID = RandomString(8)
		}
	}
	return out
}

// backfill is BackfillCodecParameters.
func backfill(cs []Codec) {
	def := func(k *Codec, name, v string) {
		if _, ok := k.Params[name]; !ok {
			k.setParam(name, v)
		}
	}
	for i := range cs {
		k := &cs[i]
		switch strings.ToLower(k.Name) {
		case "vp9":
			def(k, "profile-id", "0")
		case "h264":
			def(k, "packetization-mode", "0")
		case "av1":
			def(k, "profile", "0")
			def(k, "level-idx", "5")
			def(k, "tier", "0")
		case "h265":
			def(k, "level-id", "93")
			def(k, "tx-mode", "SRST")
		}
	}
}

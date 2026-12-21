package webrtc

import (
	"errors"
	"hash/crc32"
	"net/netip"
	"strconv"
	"strings"
)

// Candidate is an ICE candidate.
type Candidate struct {
	Foundation  string
	Component   int
	Protocol    string
	Priority    uint32
	Address     string
	Port        int
	Type        string
	RelAddress  string
	RelPort     int
	hasRel      bool
	TCPType     string
	Generation  uint32
	Ufrag       string
	Pwd         string
	NetworkID   uint16
	NetworkCost uint16
	// URL is the STUN server's that gave a server reflexive candidate.
	URL string
}

const networkCostMax = 999

// ParseCandidate is Candidate::ParseCandidateString, with its errors.
func ParseCandidate(msg string) (*Candidate, error) {
	first := msg
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		if i+1 != len(msg) {
			return nil, errors.New("Expect one line only")
		}
		first = msg[:i]
	}
	if len(first) > 2 && first[0] == 'a' && first[1] == '=' {
		first = first[2:]
	}
	first = strings.TrimSuffix(first, "\r")
	attr, value, ok := tokenizeFirst(first, ':')
	if !ok || attr != "candidate" {
		return nil, errors.New("Expected candidate got " + attr)
	}
	f := splitSpace(value)
	if len(f) < 8 || f[6] != "typ" {
		return nil, errors.New("Expect at least 8 fields.")
	}
	c := &Candidate{Foundation: f[0]}
	var err error
	if c.Component, err = strconv.Atoi(f[1]); err != nil {
		return nil, errors.New("Invalid component id")
	}
	p, err := strconv.ParseUint(f[3], 10, 32)
	if err != nil {
		return nil, errors.New("Invalid priority")
	}
	c.Priority = uint32(p)
	if c.Port, err = strconv.Atoi(f[5]); err != nil || c.Port < 0 || c.Port > 65535 {
		return nil, errors.New("Invalid port")
	}
	c.Address = f[4]
	tcp := false
	switch strings.ToLower(f[2]) {
	case "udp":
		c.Protocol = "udp"
	case "tcp":
		c.Protocol, tcp = "tcp", true
	case "ssltcp":
		c.Protocol, tcp = "ssltcp", true
	default:
		return nil, errors.New("Unsupported transport type")
	}
	switch f[7] {
	case "host", "srflx", "relay", "prflx":
		c.Type = f[7]
	default:
		return nil, errors.New("Unsupported candidate type")
	}
	i := 8
	if len(f) >= i+2 && f[i] == "raddr" {
		c.RelAddress, c.hasRel = f[i+1], true
		i += 2
	}
	if len(f) >= i+2 && f[i] == "rport" {
		if c.RelPort, err = strconv.Atoi(f[i+1]); err != nil || c.RelPort < 0 || c.RelPort > 65535 {
			return nil, errors.New("Invalid port")
		}
		c.hasRel = true
		i += 2
	}
	if len(f) >= i+2 && f[i] == "tcptype" {
		c.TCPType = f[i+1]
		i += 2
		if c.TCPType != "active" && c.TCPType != "passive" && c.TCPType != "so" {
			return nil, errors.New("Invalid TCP candidate type")
		}
		if !tcp {
			return nil, errors.New("Invalid non-TCP candidate")
		}
	} else if tcp {
		c.TCPType = "passive"
	}
	for ; i+1 < len(f); i++ {
		switch f[i] {
		case "generation":
			i++
			g, err := strconv.ParseUint(f[i], 10, 32)
			if err != nil {
				return nil, errors.New("Invalid generation")
			}
			c.Generation = uint32(g)
		case "ufrag":
			i++
			c.Ufrag = f[i]
		case "pwd":
			i++
			c.Pwd = f[i]
		case "network-id":
			i++
			n, err := strconv.ParseUint(f[i], 10, 16)
			if err != nil {
				return nil, errors.New("Invalid network-id")
			}
			c.NetworkID = uint16(n)
		case "network-cost":
			i++
			n, err := strconv.ParseUint(f[i], 10, 16)
			if err != nil {
				return nil, errors.New("Invalid network-cost")
			}
			c.NetworkCost = min(uint16(n), networkCostMax)
		default:
			i++
		}
	}
	return c, nil
}

// tokenizeFirst is libwebrtc's tokenize_first: the text before the first
// delim and after the run of delims that starts there.
func tokenizeFirst(s string, delim byte) (string, string, bool) {
	i := strings.IndexByte(s, delim)
	if i < 0 {
		return "", "", false
	}
	j := i + 1
	for j < len(s) && s[j] == delim {
		j++
	}
	return s[:i], s[j:], true
}

// splitSpace is libwebrtc's split on ' ', which keeps empty fields.
func splitSpace(s string) []string { return strings.Split(s, " ") }

// Attribute is the candidate's a=candidate value, as BuildCandidate
// writes it.
func (c *Candidate) Attribute(ufrag bool) string {
	var b strings.Builder
	b.WriteString("candidate:")
	b.WriteString(c.Foundation)
	b.WriteString(" " + itoa(c.Component) + " " + c.Protocol + " " + strconv.FormatUint(uint64(c.Priority), 10) + " ")
	b.WriteString(c.Address)
	b.WriteString(" " + itoa(c.Port) + " typ " + c.Type + " ")
	if c.hasRel {
		b.WriteString("raddr " + c.RelAddress + " rport " + itoa(c.RelPort) + " ")
	}
	if c.Protocol == "tcp" && c.TCPType != "" {
		b.WriteString("tcptype " + c.TCPType + " ")
	}
	b.WriteString("generation " + strconv.FormatUint(uint64(c.Generation), 10))
	if ufrag && c.Ufrag != "" {
		b.WriteString(" ufrag " + c.Ufrag)
	}
	if c.NetworkID > 0 {
		b.WriteString(" network-id " + itoa(int(c.NetworkID)))
	}
	if c.NetworkCost > 0 {
		b.WriteString(" network-cost " + itoa(int(c.NetworkCost)))
	}
	return b.String()
}

// HasRelated is whether the candidate names a related address.
func (c *Candidate) HasRelated() bool { return c.hasRel }

// SetRelated sets the related address.
func (c *Candidate) SetRelated(addr string, port int) {
	c.RelAddress, c.RelPort, c.hasRel = addr, port, true
}

// family is 4 or 6 for an IP address, 0 for a host name.
func (c *Candidate) family() int {
	a, err := netip.ParseAddr(c.Address)
	if err != nil {
		return 0
	}
	if a.Is4() {
		return 4
	}
	return 6
}

func (c *Candidate) ip() string {
	if c.family() == 0 {
		return ""
	}
	return c.Address
}

// HostURI is SocketAddress::HostAsURIString: an IPv6 address in brackets.
func HostURI(addr string) string {
	if a, err := netip.ParseAddr(addr); err == nil && a.Is6() && !a.Is4In6() {
		return "[" + addr + "]"
	}
	return addr
}

// Foundation is Candidate::ComputeFoundation.
func Foundation(typ, baseIP, protocol, relayProtocol string, tieBreaker uint64) string {
	s := typ + baseIP + protocol + relayProtocol + strconv.FormatUint(tieBreaker, 10)
	return strconv.FormatUint(uint64(crc32.ChecksumIEEE([]byte(s))), 10)
}

// Priority is Candidate::GetPriority with no relay or adapter preference.
func Priority(typePref uint32, ip netip.Addr, adapterPref, component int) uint32 {
	local := uint32(adapterPref<<8 | precedence(ip))
	return typePref<<24 | local<<8 | uint32(256-component)
}

// precedence is IPAddressPrecedence.
func precedence(a netip.Addr) int {
	if a.Is4() {
		return 30
	}
	if !a.Is6() {
		return 0
	}
	b := a.As16()
	zero := func(n int) bool {
		for _, x := range b[:n] {
			if x != 0 {
				return false
			}
		}
		return true
	}
	switch {
	case a == netip.IPv6Loopback():
		return 60
	case b[0]&0xfe == 0xfc:
		return 50
	case a.Is4In6():
		return 30
	case b[0] == 0x20 && b[1] == 0x02:
		return 20
	case b[0] == 0x20 && b[1] == 0x01 && b[2] == 0 && b[3] == 0:
		return 10
	case zero(12), b[0] == 0xfe && b[1]&0xc0 == 0xc0, b[0] == 0x3f && b[1] == 0xfe:
		return 1
	}
	return 40
}

package webrtc

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"net/netip"
)

// STUN message types and attributes ICE uses (RFC 8489, RFC 8445).
const (
	stunBindingRequest  = 0x0001
	stunBindingSuccess  = 0x0101
	stunBindingError    = 0x0111
	stunBindingIndicate = 0x0011

	stunMagic = 0x2112A442

	attrUsername         = 0x0006
	attrMessageIntegrity = 0x0008
	attrErrorCode        = 0x0009
	attrMappedAddress    = 0x0001
	attrXorMappedAddress = 0x0020
	attrPriority         = 0x0024
	attrUseCandidate     = 0x0025
	attrFingerprint      = 0x8028
	attrIceControlled    = 0x8029
	attrIceControlling   = 0x802A

	fingerprintXor = 0x5354554e
)

var errStun = errors.New("webrtc: malformed STUN message")

// stunMsg is a STUN message: its type, transaction id and attributes in
// order.
type stunMsg struct {
	typ   uint16
	txid  [12]byte
	attrs []stunAttr
	// raw is the message as received, for checking its integrity.
	raw []byte
	// miAt and fpAt are the offsets of MESSAGE-INTEGRITY and FINGERPRINT
	// in raw, 0 where there is none.
	miAt, fpAt int
}

type stunAttr struct {
	typ uint16
	val []byte
}

// isStun reports whether a datagram is STUN, as RFC 7983 tells them from
// DTLS and RTP.
func isStun(b []byte) bool {
	return len(b) >= 20 && b[0] < 4 && binary.BigEndian.Uint32(b[4:]) == stunMagic
}

func parseStun(b []byte) (*stunMsg, error) {
	if !isStun(b) || len(b)%4 != 0 {
		return nil, errStun
	}
	n := int(binary.BigEndian.Uint16(b[2:]))
	if n+20 != len(b) {
		return nil, errStun
	}
	m := &stunMsg{typ: binary.BigEndian.Uint16(b), raw: b}
	copy(m.txid[:], b[8:20])
	for at := 20; at < len(b); {
		if at+4 > len(b) {
			return nil, errStun
		}
		t, l := binary.BigEndian.Uint16(b[at:]), int(binary.BigEndian.Uint16(b[at+2:]))
		end := at + 4 + l
		if end > len(b) {
			return nil, errStun
		}
		switch t {
		case attrMessageIntegrity:
			if m.miAt == 0 && m.fpAt == 0 {
				m.miAt = at
			}
		case attrFingerprint:
			if m.fpAt == 0 {
				m.fpAt = at
			}
		}
		m.attrs = append(m.attrs, stunAttr{t, b[at+4 : end]})
		at = end + (4-l%4)%4
	}
	return m, nil
}

func (m *stunMsg) get(t uint16) ([]byte, bool) {
	for _, a := range m.attrs {
		if a.typ == t {
			return a.val, true
		}
	}
	return nil, false
}

func (m *stunMsg) add(t uint16, v []byte) { m.attrs = append(m.attrs, stunAttr{t, v}) }

func (m *stunMsg) addUint32(t uint16, v uint32) {
	m.add(t, binary.BigEndian.AppendUint32(nil, v))
}

func (m *stunMsg) addUint64(t uint16, v uint64) {
	m.add(t, binary.BigEndian.AppendUint64(nil, v))
}

// encode is the message with MESSAGE-INTEGRITY keyed by key, if any, and
// FINGERPRINT.
func (m *stunMsg) encode(key []byte) []byte {
	b := make([]byte, 20, 128)
	binary.BigEndian.PutUint16(b, m.typ)
	binary.BigEndian.PutUint32(b[4:], stunMagic)
	copy(b[8:], m.txid[:])
	for _, a := range m.attrs {
		b = appendAttr(b, a.typ, a.val)
	}
	if key != nil {
		binary.BigEndian.PutUint16(b[2:], uint16(len(b)-20+24))
		mac := hmac.New(sha1.New, key)
		mac.Write(b)
		b = appendAttr(b, attrMessageIntegrity, mac.Sum(nil))
	}
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)-20+8))
	return appendAttr(b, attrFingerprint, binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE(b)^fingerprintXor))
}

func appendAttr(b []byte, t uint16, v []byte) []byte {
	b = binary.BigEndian.AppendUint16(b, t)
	b = binary.BigEndian.AppendUint16(b, uint16(len(v)))
	b = append(b, v...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

// fingerprintOK reports whether the message has a FINGERPRINT, and it is
// right, as ICE requires of each.
func (m *stunMsg) fingerprintOK() bool {
	if m.fpAt == 0 || m.fpAt+8 != len(m.raw) {
		return false
	}
	b := append([]byte(nil), m.raw[:m.fpAt]...)
	binary.BigEndian.PutUint16(b[2:], uint16(m.fpAt-20+8))
	return binary.BigEndian.Uint32(m.raw[m.fpAt+4:]) == crc32.ChecksumIEEE(b)^fingerprintXor
}

// integrityOK reports whether the MESSAGE-INTEGRITY is the HMAC of key.
func (m *stunMsg) integrityOK(key []byte) bool {
	if m.miAt == 0 || m.miAt+24 > len(m.raw) {
		return false
	}
	b := append([]byte(nil), m.raw[:m.miAt]...)
	binary.BigEndian.PutUint16(b[2:], uint16(m.miAt-20+24))
	mac := hmac.New(sha1.New, key)
	mac.Write(b)
	return hmac.Equal(mac.Sum(nil), m.raw[m.miAt+4:m.miAt+24])
}

func xorAddress(txid [12]byte, a netip.AddrPort) []byte {
	ip := a.Addr().Unmap()
	b := []byte{0, 1}
	if ip.Is6() {
		b[1] = 2
	}
	b = binary.BigEndian.AppendUint16(b, a.Port()^uint16(stunMagic>>16))
	key := binary.BigEndian.AppendUint32(nil, stunMagic)
	key = append(key, txid[:]...)
	for i, x := range ip.AsSlice() {
		b = append(b, x^key[i])
	}
	return b
}

func parseXorAddress(txid [12]byte, v []byte) (netip.AddrPort, bool) {
	if len(v) < 8 {
		return netip.AddrPort{}, false
	}
	port := binary.BigEndian.Uint16(v[2:]) ^ uint16(stunMagic>>16)
	key := binary.BigEndian.AppendUint32(nil, stunMagic)
	key = append(key, txid[:]...)
	n := 4
	if v[1] == 2 {
		n = 16
	}
	if len(v) < 4+n {
		return netip.AddrPort{}, false
	}
	ip := make([]byte, n)
	for i := range ip {
		ip[i] = v[4+i] ^ key[i]
	}
	a, _ := netip.AddrFromSlice(ip)
	return netip.AddrPortFrom(a, port), true
}

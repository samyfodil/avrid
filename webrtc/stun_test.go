package webrtc

import (
	"bytes"
	"encoding/hex"
	"net/netip"
	"strings"
	"testing"
)

// The sample request and IPv4 response of RFC 5769, section 2.
const (
	rfc5769Request = `
00 01 00 58 21 12 a4 42 b7 e7 a7 01 bc 34 d6 86 fa 87 df ae
80 22 00 10 53 54 55 4e 20 74 65 73 74 20 63 6c 69 65 6e 74
00 24 00 04 6e 00 01 ff 80 29 00 08 93 2f f9 b1 51 26 3b 36
00 06 00 09 65 76 74 6a 3a 68 36 76 59 20 20 20 00 08 00 14
9a ea a7 0c bf d8 cb 56 78 1e f2 b5 b2 d3 f2 49 c1 b5 71 a2
80 28 00 04 e5 7a 3b cf`
	rfc5769Response = `
01 01 00 3c 21 12 a4 42 b7 e7 a7 01 bc 34 d6 86 fa 87 df ae
80 22 00 0b 74 65 73 74 20 76 65 63 74 6f 72 20 00 20 00 08
00 01 a1 47 e1 12 a6 43 00 08 00 14 2b 91 f5 99 fd 9e 90 c3
8c 74 89 f9 2a f9 ba 53 f0 6b e7 d7 80 28 00 04 c0 7d 4c 96`
)

func unhex(s string) []byte {
	b, err := hex.DecodeString(strings.Join(strings.Fields(s), ""))
	if err != nil {
		panic(err)
	}
	return b
}

func TestStunRFC5769(t *testing.T) {
	key := []byte("VOkJxbRl1RmTxUk/WvJxBt")
	req, err := parseStun(unhex(rfc5769Request))
	if err != nil {
		t.Fatal(err)
	}
	if !req.fingerprintOK() || !req.integrityOK(key) {
		t.Fatal("request: integrity or fingerprint")
	}
	if u, _ := req.get(attrUsername); string(u) != "evtj:h6vY" {
		t.Fatalf("username %q", u)
	}
	res, err := parseStun(unhex(rfc5769Response))
	if err != nil {
		t.Fatal(err)
	}
	if !res.fingerprintOK() || !res.integrityOK(key) {
		t.Fatal("response: integrity or fingerprint")
	}
	v, _ := res.get(attrXorMappedAddress)
	if a, _ := parseXorAddress(res.txid, v); a != netip.MustParseAddrPort("192.0.2.1:32853") {
		t.Fatalf("mapped %v", a)
	}
	// Encoding the response's attributes again gives its bytes up to its
	// MESSAGE-INTEGRITY, as the sample pads SOFTWARE with spaces where
	// this pads with zeros, and a message that checks out.
	m := &stunMsg{typ: res.typ, txid: res.txid}
	m.add(0x8022, []byte("test vector"))
	m.add(attrXorMappedAddress, xorAddress(res.txid, netip.MustParseAddrPort("192.0.2.1:32853")))
	got := m.encode(key)
	want := unhex(rfc5769Response)
	got[20+4+11] = 0x20
	if !bytes.Equal(got[:res.miAt], want[:res.miAt]) {
		t.Fatalf("encode\n%x\n%x", got, want)
	}
	back, err := parseStun(m.encode(key))
	if err != nil || !back.fingerprintOK() || !back.integrityOK(key) || back.integrityOK([]byte("x")) {
		t.Fatal("encoded message does not check out")
	}
}

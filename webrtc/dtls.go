package webrtc

import (
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"hash"
	"time"
)

// DTLS 1.2 (RFC 6347) as WebRTC uses it: each side authenticates with a
// self-signed certificate whose digest the SDP carries, over ECDHE with
// AES-128-GCM, and the handshake also gives the DTLS-SRTP keys.

const (
	recCCS       = 20
	recAlert     = 21
	recHandshake = 22
	recAppData   = 23

	hsHelloRequest       = 0
	hsClientHello        = 1
	hsServerHello        = 2
	hsHelloVerifyRequest = 3
	hsCertificate        = 11
	hsServerKeyExchange  = 12
	hsCertificateRequest = 13
	hsServerHelloDone    = 14
	hsCertificateVerify  = 15
	hsClientKeyExchange  = 16
	hsFinished           = 20

	dtls12 = 0xfefd
	dtls10 = 0xfeff

	suiteECDSA = 0xc02b // TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256
	suiteRSA   = 0xc02f // TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256

	groupX25519 = 29
	groupP256   = 23

	extSupportedGroups = 10
	extPointFormats    = 11
	extSigAlgs         = 13
	extUseSRTP         = 14
	extEMS             = 23
	extRenegotiation   = 0xff01

	sigECDSAP256 = 0x0403
	sigECDSAP384 = 0x0503
	sigRSAPKCS1  = 0x0401
	sigRSAPKCS1b = 0x0501
	sigRSAPSS    = 0x0804
	sigRSAPSSb   = 0x0805

	// SRTP protection profiles.
	SRTPAES128CMSHA180 = 0x0001
	SRTPAEADAES128GCM  = 0x0007
	SRTPAEADAES256GCM  = 0x0008

	dtlsMTU         = 1200
	dtlsFirstWait   = 400 * time.Millisecond
	dtlsMaxWait     = 60 * time.Second
	dtlsMaxMessage  = 1 << 16
	dtlsGiveUpAfter = 30 * time.Second
)

// DTLS states, as RTCDtlsTransportState names them.
const (
	DtlsNew        = "new"
	DtlsConnecting = "connecting"
	DtlsConnected  = "connected"
	DtlsClosed     = "closed"
	DtlsFailed     = "failed"
)

var errDTLS = errors.New("webrtc: DTLS handshake failed")

type flightMsg struct {
	rec   byte
	epoch uint16
	// body is a handshake message with its header, or a record's payload.
	body []byte
}

type hsFrag struct {
	typ  byte
	body []byte
	have []bool
	left int
}

// dtls is one side of a DTLS association, which its link's goroutine runs.
type dtls struct {
	client   bool
	cert     *Certificate
	remoteFP *Fingerprint
	send     func([]byte)
	deliver  func([]byte)
	changed  func(state string)
	now      func() time.Time

	state      string
	clientRand []byte
	serverRand []byte
	cookie     []byte
	transcript []byte
	sendSeq    uint16
	recvSeq    uint16
	started    bool
	frags      map[uint16]*hsFrag
	flight     []flightMsg
	deadline   time.Time
	wait       time.Duration
	begun      time.Time

	suite       uint16
	group       uint16
	ems         bool
	srtpProfile uint16
	peerSigAlgs []uint16
	ecdhKey     *ecdh.PrivateKey
	peerKey     []byte
	certAsked   bool
	peerCert    *x509.Certificate
	peerCertDER []byte
	master      []byte

	writeAEAD, readAEAD cipher.AEAD
	writeSalt, readSalt []byte
	pendingRead         cipher.AEAD
	pendingSalt         []byte
	writeEpoch          uint16
	readEpoch           uint16
	writeSeq            [2]uint64
	replayTop           uint64
	replayMask          uint64
	early               [][]byte
	finished            bool
	resent              time.Time
}

func newDTLS(client bool, cert *Certificate, now func() time.Time) *dtls {
	return &dtls{client: client, cert: cert, state: DtlsNew, frags: map[uint16]*hsFrag{}, now: now}
}

func (d *dtls) setState(s string) {
	if d.state == s {
		return
	}
	d.state = s
	if d.changed != nil {
		d.changed(s)
	}
}

func (d *dtls) fail() {
	if d.state != DtlsFailed && d.state != DtlsClosed {
		d.alert(2, 40)
		d.flight, d.deadline = nil, time.Time{}
		d.setState(DtlsFailed)
	}
}

// start begins the handshake: a client sends its hello, a server waits for
// one.
func (d *dtls) start() {
	if d.started {
		return
	}
	d.started = true
	d.begun = d.now()
	d.setState(DtlsConnecting)
	if d.client {
		d.clientRand = random(32)
		d.sendFlight([]flightMsg{d.hsMsg(hsClientHello, d.clientHello())})
	}
}

func random(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

// ── records ───────────────────────────────────────────────────────────

func (d *dtls) record(typ byte, payload []byte) []byte {
	epoch := d.writeEpoch
	seq := d.writeSeq[epoch&1]
	d.writeSeq[epoch&1]++
	h := make([]byte, 13, 13+len(payload)+24)
	h[0] = typ
	binary.BigEndian.PutUint16(h[1:], dtls12)
	binary.BigEndian.PutUint16(h[3:], epoch)
	putUint48(h[5:], seq)
	if epoch == 0 {
		binary.BigEndian.PutUint16(h[11:], uint16(len(payload)))
		return append(h, payload...)
	}
	explicit := h[3:11]
	nonce := append(append([]byte(nil), d.writeSalt...), explicit...)
	ad := make([]byte, 13)
	copy(ad, h[3:11])
	ad[8] = typ
	binary.BigEndian.PutUint16(ad[9:], dtls12)
	binary.BigEndian.PutUint16(ad[11:], uint16(len(payload)))
	out := append(h, explicit...)
	out = d.writeAEAD.Seal(out, nonce, payload, ad)
	binary.BigEndian.PutUint16(out[11:], uint16(len(out)-13))
	return out
}

func putUint48(b []byte, v uint64) {
	b[0], b[1] = byte(v>>40), byte(v>>32)
	binary.BigEndian.PutUint32(b[2:], uint32(v))
}

func uint48(b []byte) uint64 {
	return uint64(b[0])<<40 | uint64(b[1])<<32 | uint64(binary.BigEndian.Uint32(b[2:]))
}

func uint24(b []byte) int { return int(b[0])<<16 | int(b[1])<<8 | int(b[2]) }

func putUint24(b []byte, v int) { b[0], b[1], b[2] = byte(v>>16), byte(v>>8), byte(v) }

// Write sends application data.
func (d *dtls) Write(b []byte) bool {
	if d.state != DtlsConnected {
		return false
	}
	d.send(d.record(recAppData, b))
	return true
}

func (d *dtls) alert(level, desc byte) {
	if d.started && d.state != DtlsFailed && d.state != DtlsClosed {
		d.send(d.record(recAlert, []byte{level, desc}))
	}
}

// close sends close_notify.
func (d *dtls) close() {
	if d.state == DtlsConnected {
		d.alert(1, 0)
	}
	d.flight, d.deadline = nil, time.Time{}
	if d.state != DtlsFailed {
		d.setState(DtlsClosed)
	}
}

// handle takes a datagram of DTLS records.
func (d *dtls) handle(b []byte) {
	if d.state == DtlsClosed || d.state == DtlsFailed {
		return
	}
	if !d.started && !d.client {
		d.start()
	}
	for len(b) >= 13 {
		n := int(binary.BigEndian.Uint16(b[11:]))
		if 13+n > len(b) {
			return
		}
		rec := b[:13+n]
		b = b[13+n:]
		d.handleRecord(rec)
		if d.state == DtlsClosed || d.state == DtlsFailed {
			return
		}
	}
}

func (d *dtls) handleRecord(rec []byte) {
	typ := rec[0]
	epoch := binary.BigEndian.Uint16(rec[3:])
	seq := uint48(rec[5:])
	payload := rec[13:]
	if epoch != d.readEpoch {
		switch {
		case epoch == d.readEpoch+1 && len(d.early) < 8:
			d.early = append(d.early, append([]byte(nil), rec...))
		case epoch < d.readEpoch && typ == recHandshake && d.finished && d.flight != nil:
			// The client sent its last flight again: our last did not
			// arrive.
			if now := d.now(); now.Sub(d.resent) > 100*time.Millisecond {
				d.resent = now
				d.transmit()
			}
		}
		return
	}
	if epoch > 0 {
		if !d.replayOK(seq) {
			return
		}
		if len(payload) < 8+16 {
			return
		}
		nonce := append(append([]byte(nil), d.readSalt...), payload[:8]...)
		ad := make([]byte, 13)
		copy(ad, rec[3:11])
		ad[8] = typ
		binary.BigEndian.PutUint16(ad[9:], dtls12)
		binary.BigEndian.PutUint16(ad[11:], uint16(len(payload)-8-16))
		plain, err := d.readAEAD.Open(nil, nonce, payload[8:], ad)
		if err != nil {
			return
		}
		d.replaySeen(seq)
		payload = plain
	}
	switch typ {
	case recHandshake:
		d.handshakeRecord(payload)
	case recCCS:
		if len(payload) != 1 || payload[0] != 1 || d.pendingRead == nil {
			return
		}
		d.readAEAD, d.readSalt, d.pendingRead = d.pendingRead, d.pendingSalt, nil
		d.readEpoch++
		d.replayTop, d.replayMask = 0, 0
		early := d.early
		d.early = nil
		for _, r := range early {
			d.handleRecord(r)
		}
	case recAlert:
		if len(payload) < 2 {
			return
		}
		if payload[1] == 0 {
			d.flight, d.deadline = nil, time.Time{}
			d.setState(DtlsClosed)
		} else if payload[0] == 2 {
			d.flight, d.deadline = nil, time.Time{}
			d.setState(DtlsFailed)
		}
	case recAppData:
		if epoch > 0 && d.state == DtlsConnected && d.deliver != nil {
			d.deliver(payload)
		}
	}
}

func (d *dtls) replayOK(seq uint64) bool {
	if seq > d.replayTop || d.replayTop == 0 && d.replayMask == 0 {
		return true
	}
	off := d.replayTop - seq
	return off < 64 && d.replayMask&(1<<off) == 0
}

func (d *dtls) replaySeen(seq uint64) {
	if seq > d.replayTop || d.replayTop == 0 && d.replayMask == 0 {
		shift := seq - d.replayTop
		if shift >= 64 {
			d.replayMask = 0
		} else {
			d.replayMask <<= shift
		}
		d.replayMask |= 1
		d.replayTop = seq
		return
	}
	d.replayMask |= 1 << (d.replayTop - seq)
}

// ── handshake messages ────────────────────────────────────────────────

func (d *dtls) hsMsg(typ byte, body []byte) flightMsg {
	m := make([]byte, 12, 12+len(body))
	m[0] = typ
	putUint24(m[1:], len(body))
	binary.BigEndian.PutUint16(m[4:], d.sendSeq)
	putUint24(m[9:], len(body))
	d.sendSeq++
	m = append(m, body...)
	return flightMsg{rec: recHandshake, epoch: d.writeEpoch, body: m}
}

// sendFlight sends a flight, keeping it to send again until the peer's
// next one shows it arrived; a last flight is kept only to answer the
// peer's resending its own.
func (d *dtls) sendFlight(f []flightMsg) {
	for _, m := range f {
		if m.rec == recHandshake {
			d.transcript = append(d.transcript, m.body...)
		}
	}
	d.flight = f
	d.wait = dtlsFirstWait
	d.transmit()
}

// transmit sends the flight, its records packed into datagrams of at
// most an MTU, its handshake messages cut into fragments to fit.
func (d *dtls) transmit() {
	var dgram []byte
	flush := func() {
		if len(dgram) > 0 {
			d.send(dgram)
			dgram = nil
		}
	}
	saved := d.writeEpoch
	for _, m := range d.flight {
		d.writeEpoch = m.epoch
		if m.rec != recHandshake {
			r := d.record(m.rec, m.body)
			if len(dgram)+len(r) > dtlsMTU {
				flush()
			}
			dgram = append(dgram, r...)
			d.writeEpoch = m.epoch + 1
			continue
		}
		body := m.body[12:]
		const most = dtlsMTU - 13 - 12 - 8 - 16 - 8
		for off := 0; off == 0 || off < len(body); {
			n := min(len(body)-off, most)
			frag := make([]byte, 12, 12+n)
			copy(frag, m.body[:12])
			putUint24(frag[6:], off)
			putUint24(frag[9:], n)
			frag = append(frag, body[off:off+n]...)
			r := d.record(recHandshake, frag)
			if len(dgram)+len(r) > dtlsMTU {
				flush()
			}
			dgram = append(dgram, r...)
			off += n
			if n == 0 {
				break
			}
		}
	}
	d.writeEpoch = saved
	flush()
	if d.flight != nil && !d.finished {
		d.deadline = d.now().Add(d.wait)
	} else {
		d.deadline = time.Time{}
	}
}

// tick resends the flight once its timer runs out, and is when it next
// has something to do.
func (d *dtls) tick() time.Time {
	if d.deadline.IsZero() {
		return time.Time{}
	}
	now := d.now()
	if now.Before(d.deadline) {
		return d.deadline
	}
	if now.Sub(d.begun) > dtlsGiveUpAfter && d.state == DtlsConnecting {
		d.fail()
		return time.Time{}
	}
	d.wait = min(2*d.wait, dtlsMaxWait)
	d.transmit()
	return d.deadline
}

func (d *dtls) handshakeRecord(b []byte) {
	for len(b) >= 12 {
		typ := b[0]
		total := uint24(b[1:])
		seq := binary.BigEndian.Uint16(b[4:])
		off, n := uint24(b[6:]), uint24(b[9:])
		if 12+n > len(b) || off+n > total || total > dtlsMaxMessage {
			return
		}
		frag := b[12 : 12+n]
		b = b[12+n:]
		// Each side numbers its first flight after the hellos it got.
		if d.client && d.serverRand == nil && typ == hsServerHello || !d.client && d.clientRand == nil && typ == hsClientHello {
			if seq != d.recvSeq {
				d.recvSeq = seq
				clear(d.frags)
			}
		}
		if seq < d.recvSeq {
			// The peer sent its last flight again: ours did not arrive.
			if d.flight != nil && off == 0 {
				d.transmit()
			}
			continue
		}
		if seq > d.recvSeq+16 {
			continue
		}
		f := d.frags[seq]
		if f == nil {
			f = &hsFrag{typ: typ, body: make([]byte, total), have: make([]bool, total), left: total}
			d.frags[seq] = f
		}
		if f.typ != typ || len(f.body) != total {
			continue
		}
		for i := range n {
			if !f.have[off+i] {
				f.have[off+i] = true
				f.body[off+i] = frag[i]
				f.left--
			}
		}
		for {
			f := d.frags[d.recvSeq]
			if f == nil || f.left > 0 {
				break
			}
			delete(d.frags, d.recvSeq)
			seq := d.recvSeq
			d.recvSeq++
			if !d.message(f.typ, seq, f.body) {
				d.fail()
				return
			}
			if d.state != DtlsConnecting {
				return
			}
		}
	}
}

func (d *dtls) addTranscript(typ byte, seq uint16, body []byte) {
	h := make([]byte, 12)
	h[0] = typ
	putUint24(h[1:], len(body))
	binary.BigEndian.PutUint16(h[4:], seq)
	putUint24(h[9:], len(body))
	d.transcript = append(append(d.transcript, h...), body...)
}

func (d *dtls) message(typ byte, seq uint16, body []byte) bool {
	if d.client {
		return d.clientMessage(typ, seq, body)
	}
	return d.serverMessage(typ, seq, body)
}

type reader struct {
	b  []byte
	ok bool
}

func (r *reader) take(n int) []byte {
	if !r.ok || n < 0 || n > len(r.b) {
		r.ok = false
		return nil
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}

func (r *reader) u8() int {
	v := r.take(1)
	if v == nil {
		return 0
	}
	return int(v[0])
}

func (r *reader) u16() int {
	v := r.take(2)
	if v == nil {
		return 0
	}
	return int(binary.BigEndian.Uint16(v))
}

func (r *reader) u24() int {
	v := r.take(3)
	if v == nil {
		return 0
	}
	return uint24(v)
}

func (r *reader) vec8() []byte  { return r.take(r.u8()) }
func (r *reader) vec16() []byte { return r.take(r.u16()) }
func (r *reader) vec24() []byte { return r.take(r.u24()) }

func u16s(b []byte) []uint16 {
	out := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		out = append(out, binary.BigEndian.Uint16(b[i:]))
	}
	return out
}

func appendVec8(b, v []byte) []byte { return append(append(b, byte(len(v))), v...) }
func appendVec16(b, v []byte) []byte {
	return append(binary.BigEndian.AppendUint16(b, uint16(len(v))), v...)
}
func appendVec24(b, v []byte) []byte {
	return append(append(b, byte(len(v)>>16), byte(len(v)>>8), byte(len(v))), v...)
}

func appendExt(b []byte, typ uint16, v []byte) []byte {
	return appendVec16(binary.BigEndian.AppendUint16(b, typ), v)
}

func (d *dtls) ownSuite() uint16 {
	if _, ok := d.cert.Key.(*rsa.PrivateKey); ok {
		return suiteRSA
	}
	return suiteECDSA
}

var ownSigAlgs = []uint16{sigECDSAP256, sigRSAPSS, sigRSAPKCS1, sigECDSAP384, sigRSAPSSb, sigRSAPKCS1b}

func sigAlgList() []byte {
	var b []byte
	for _, a := range ownSigAlgs {
		b = binary.BigEndian.AppendUint16(b, a)
	}
	return b
}

func (d *dtls) clientHello() []byte {
	b := binary.BigEndian.AppendUint16(nil, dtls12)
	b = append(b, d.clientRand...)
	b = appendVec8(b, nil)
	b = appendVec8(b, d.cookie)
	b = appendVec16(b, []byte{suiteECDSA >> 8, suiteECDSA & 0xff, suiteRSA >> 8, suiteRSA & 0xff})
	b = appendVec8(b, []byte{0})
	var ext []byte
	ext = appendExt(ext, extSupportedGroups, appendVec16(nil, []byte{0, groupX25519, 0, groupP256}))
	ext = appendExt(ext, extPointFormats, appendVec8(nil, []byte{0}))
	ext = appendExt(ext, extSigAlgs, appendVec16(nil, sigAlgList()))
	ext = appendExt(ext, extUseSRTP, appendVec8(appendVec16(nil, []byte{0, SRTPAES128CMSHA180, 0, SRTPAEADAES256GCM, 0, SRTPAEADAES128GCM}), nil))
	ext = appendExt(ext, extEMS, nil)
	ext = appendExt(ext, extRenegotiation, []byte{0})
	return appendVec16(b, ext)
}

func parseExtensions(b []byte) (map[uint16][]byte, bool) {
	out := map[uint16][]byte{}
	r := &reader{b: b, ok: true}
	for len(r.b) > 0 {
		t := r.u16()
		v := r.vec16()
		if !r.ok {
			return nil, false
		}
		out[uint16(t)] = v
	}
	return out, true
}

var srtpOrder = []uint16{SRTPAES128CMSHA180, SRTPAEADAES256GCM, SRTPAEADAES128GCM}

func srtpProfiles(v []byte) []uint16 {
	r := &reader{b: v, ok: true}
	return u16s(r.vec16())
}

// ── client ────────────────────────────────────────────────────────────

func (d *dtls) clientMessage(typ byte, seq uint16, body []byte) bool {
	r := &reader{b: body, ok: true}
	switch typ {
	case hsHelloVerifyRequest:
		if d.serverRand != nil {
			return false
		}
		r.u16()
		cookie := r.vec8()
		if !r.ok || len(cookie) > 255 {
			return false
		}
		d.cookie = append([]byte(nil), cookie...)
		// The transcript starts again with the hello that has the cookie.
		d.transcript = nil
		d.sendFlight([]flightMsg{d.hsMsg(hsClientHello, d.clientHello())})
		return true
	case hsServerHello:
		d.addTranscript(typ, seq, body)
		if r.u16() != dtls12 {
			return false
		}
		d.serverRand = append([]byte(nil), r.take(32)...)
		r.vec8()
		d.suite = uint16(r.u16())
		if r.u8() != 0 || !r.ok || d.suite != suiteECDSA && d.suite != suiteRSA {
			return false
		}
		if len(r.b) > 0 {
			ext, ok := parseExtensions(r.vec16())
			if !ok || !r.ok {
				return false
			}
			if v, ok := ext[extUseSRTP]; ok {
				if p := srtpProfiles(v); len(p) == 1 {
					d.srtpProfile = p[0]
				}
			}
			_, d.ems = ext[extEMS]
		}
		return true
	case hsCertificate:
		d.addTranscript(typ, seq, body)
		return d.peerCertificate(r)
	case hsServerKeyExchange:
		d.addTranscript(typ, seq, body)
		params := body
		if r.u8() != 3 {
			return false
		}
		d.group = uint16(r.u16())
		d.peerKey = append([]byte(nil), r.vec8()...)
		params = params[:len(params)-len(r.b)]
		alg := uint16(r.u16())
		sig := r.vec16()
		if !r.ok || d.peerCert == nil {
			return false
		}
		signed := append(append(append([]byte(nil), d.clientRand...), d.serverRand...), params...)
		return verifySig(d.peerCert, alg, signed, sig)
	case hsCertificateRequest:
		d.addTranscript(typ, seq, body)
		r.vec8()
		d.peerSigAlgs = u16s(r.vec16())
		d.certAsked = r.ok
		return r.ok
	case hsServerHelloDone:
		d.addTranscript(typ, seq, body)
		return d.clientKeyExchange()
	case hsFinished:
		if d.readEpoch != 1 || d.master == nil {
			return false
		}
		want := prf(d.master, "server finished", hashOf(d.transcript), 12)
		if !hmac.Equal(want, body) {
			return false
		}
		d.addTranscript(typ, seq, body)
		d.flight, d.deadline = nil, time.Time{}
		d.setState(DtlsConnected)
		return true
	}
	return false
}

func (d *dtls) peerCertificate(r *reader) bool {
	list := &reader{b: r.vec24(), ok: true}
	der := list.vec24()
	if !r.ok || !list.ok || len(der) == 0 {
		return false
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		return false
	}
	d.peerCert, d.peerCertDER = c, append([]byte(nil), der...)
	return d.remoteFP == nil || fingerprintMatches(d.remoteFP, der)
}

// fingerprintMatches reports whether der has the digest fp gives.
func fingerprintMatches(fp *Fingerprint, der []byte) bool {
	var h hash.Hash
	switch fp.Algorithm {
	case "sha-1":
		h = sha1.New()
	case "sha-224":
		h = sha256.New224()
	case "sha-256":
		h = sha256.New()
	case "sha-384":
		h = sha512.New384()
	case "sha-512":
		h = sha512.New()
	default:
		return false
	}
	h.Write(der)
	return hmac.Equal(h.Sum(nil), fp.Digest)
}

func (d *dtls) newKey() bool {
	var curve ecdh.Curve
	switch d.group {
	case groupX25519:
		curve = ecdh.X25519()
	case groupP256:
		curve = ecdh.P256()
	default:
		return false
	}
	k, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		return false
	}
	d.ecdhKey = k
	return true
}

func (d *dtls) premaster() []byte {
	pub, err := d.ecdhKey.Curve().NewPublicKey(d.peerKey)
	if err != nil {
		return nil
	}
	s, err := d.ecdhKey.ECDH(pub)
	if err != nil {
		return nil
	}
	return s
}

func (d *dtls) clientKeyExchange() bool {
	if d.peerKey == nil || !d.newKey() {
		return false
	}
	pre := d.premaster()
	if pre == nil {
		return false
	}
	var f []flightMsg
	if d.certAsked {
		f = append(f, d.hsMsg(hsCertificate, d.certificateBody()))
		d.transcript = append(d.transcript, f[0].body...)
	}
	cke := d.hsMsg(hsClientKeyExchange, appendVec8(nil, d.ecdhKey.PublicKey().Bytes()))
	d.transcript = append(d.transcript, cke.body...)
	f = append(f, cke)
	d.deriveKeys(pre)
	if d.certAsked {
		alg, sig, ok := d.sign(d.transcript)
		if !ok {
			return false
		}
		cv := d.hsMsg(hsCertificateVerify, appendVec16(binary.BigEndian.AppendUint16(nil, alg), sig))
		d.transcript = append(d.transcript, cv.body...)
		f = append(f, cv)
	}
	f = append(f, flightMsg{rec: recCCS, epoch: 0, body: []byte{1}})
	d.writeEpoch = 1
	fin := d.hsMsg(hsFinished, prf(d.master, "client finished", hashOf(d.transcript), 12))
	d.transcript = append(d.transcript, fin.body...)
	f = append(f, fin)
	d.flight = f
	d.wait = dtlsFirstWait
	d.transmit()
	return true
}

func (d *dtls) certificateBody() []byte {
	return appendVec24(nil, appendVec24(nil, d.cert.DER))
}

// sign signs msg with the certificate's key, by an algorithm the peer
// takes.
func (d *dtls) sign(msg []byte) (uint16, []byte, bool) {
	takes := func(a uint16) bool {
		for _, x := range d.peerSigAlgs {
			if x == a {
				return true
			}
		}
		return len(d.peerSigAlgs) == 0
	}
	digest := sha256.Sum256(msg)
	switch k := d.cert.Key.(type) {
	case *ecdsa.PrivateKey:
		sig, err := ecdsa.SignASN1(rand.Reader, k, digest[:])
		return sigECDSAP256, sig, err == nil
	case *rsa.PrivateKey:
		if takes(sigRSAPSS) {
			sig, err := rsa.SignPSS(rand.Reader, k, crypto.SHA256, digest[:], &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
			return sigRSAPSS, sig, err == nil
		}
		sig, err := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, digest[:])
		return sigRSAPKCS1, sig, err == nil
	}
	return 0, nil, false
}

func verifySig(c *x509.Certificate, alg uint16, msg, sig []byte) bool {
	var h crypto.Hash
	switch alg {
	case sigECDSAP256, sigRSAPKCS1, sigRSAPSS:
		h = crypto.SHA256
	case sigECDSAP384, sigRSAPKCS1b, sigRSAPSSb:
		h = crypto.SHA384
	default:
		return false
	}
	hh := h.New()
	hh.Write(msg)
	digest := hh.Sum(nil)
	switch k := c.PublicKey.(type) {
	case *ecdsa.PublicKey:
		return (alg == sigECDSAP256 || alg == sigECDSAP384) && ecdsa.VerifyASN1(k, digest, sig)
	case *rsa.PublicKey:
		if alg == sigRSAPSS || alg == sigRSAPSSb {
			return rsa.VerifyPSS(k, h, digest, sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash}) == nil
		}
		return (alg == sigRSAPKCS1 || alg == sigRSAPKCS1b) && rsa.VerifyPKCS1v15(k, h, digest, sig) == nil
	}
	return false
}

// deriveKeys makes the master secret and the record keys of epoch 1.
func (d *dtls) deriveKeys(pre []byte) {
	if d.ems {
		d.master = prf(pre, "extended master secret", hashOf(d.transcript), 48)
	} else {
		d.master = prf(pre, "master secret", append(append([]byte(nil), d.clientRand...), d.serverRand...), 48)
	}
	kb := prf(d.master, "key expansion", append(append([]byte(nil), d.serverRand...), d.clientRand...), 40)
	cKey, sKey, cSalt, sSalt := kb[:16], kb[16:32], kb[32:36], kb[36:40]
	if !d.client {
		cKey, sKey, cSalt, sSalt = sKey, cKey, sSalt, cSalt
	}
	d.writeAEAD, d.writeSalt = gcm(cKey), cSalt
	d.pendingRead, d.pendingSalt = gcm(sKey), sSalt
}

func gcm(key []byte) cipher.AEAD {
	b, _ := aes.NewCipher(key)
	a, _ := cipher.NewGCM(b)
	return a
}

func hashOf(b []byte) []byte {
	s := sha256.Sum256(b)
	return s[:]
}

// prf is TLS 1.2's PRF with SHA-256.
func prf(secret []byte, label string, seed []byte, n int) []byte {
	s := append([]byte(label), seed...)
	mac := hmac.New(sha256.New, secret)
	a := s
	var out []byte
	for len(out) < n {
		mac.Reset()
		mac.Write(a)
		a = mac.Sum(nil)
		mac.Reset()
		mac.Write(a)
		mac.Write(s)
		out = mac.Sum(out)
	}
	return out[:n]
}

// ExportKeyingMaterial is the keying material exporter of RFC 5705, for
// DTLS-SRTP's keys.
func (d *dtls) ExportKeyingMaterial(label string, n int) []byte {
	if d.master == nil {
		return nil
	}
	return prf(d.master, label, append(append([]byte(nil), d.clientRand...), d.serverRand...), n)
}

// ── server ────────────────────────────────────────────────────────────

func (d *dtls) serverMessage(typ byte, seq uint16, body []byte) bool {
	r := &reader{b: body, ok: true}
	switch typ {
	case hsClientHello:
		if d.clientRand != nil {
			// Another hello, as the client did not get our flight.
			d.transmit()
			return true
		}
		ver := r.u16()
		d.clientRand = append([]byte(nil), r.take(32)...)
		r.vec8()
		r.vec8()
		suites := u16s(r.vec16())
		r.vec8()
		if !r.ok || ver != dtls12 && ver != dtls10 {
			return false
		}
		var ext map[uint16][]byte
		if len(r.b) > 0 {
			var ok bool
			if ext, ok = parseExtensions(r.vec16()); !ok {
				return false
			}
		}
		own := d.ownSuite()
		for _, s := range suites {
			if s == own {
				d.suite = s
			}
		}
		if d.suite == 0 {
			return false
		}
		for _, g := range u16s((&reader{b: ext[extSupportedGroups], ok: true}).vec16()) {
			if g == groupX25519 || g == groupP256 && d.group != groupX25519 {
				d.group = g
			}
		}
		if d.group == 0 {
			d.group = groupP256
		}
		d.peerSigAlgs = u16s((&reader{b: ext[extSigAlgs], ok: true}).vec16())
		_, d.ems = ext[extEMS]
		if v, ok := ext[extUseSRTP]; ok {
			// BoringSSL picks the server's first profile the client has,
			// and CryptoOptions::GetSupportedDtlsSrtpCryptoSuites lists
			// SHA1_80 before the GCM ones.
			for _, want := range srtpOrder {
				for _, p := range srtpProfiles(v) {
					if p == want && d.srtpProfile == 0 {
						d.srtpProfile = p
					}
				}
			}
		}
		d.sendSeq = seq
		d.transcript = nil
		d.addTranscript(typ, seq, body)
		return d.serverFlight(ext)
	case hsCertificate:
		d.addTranscript(typ, seq, body)
		return d.peerCertificate(r)
	case hsClientKeyExchange:
		d.addTranscript(typ, seq, body)
		d.peerKey = append([]byte(nil), r.vec8()...)
		if !r.ok {
			return false
		}
		pre := d.premaster()
		if pre == nil {
			return false
		}
		d.deriveKeys(pre)
		return true
	case hsCertificateVerify:
		alg := uint16(r.u16())
		sig := r.vec16()
		if !r.ok || d.peerCert == nil || !verifySig(d.peerCert, alg, d.transcript, sig) {
			return false
		}
		d.addTranscript(typ, seq, body)
		return true
	case hsFinished:
		if d.readEpoch != 1 || d.peerCert == nil {
			return false
		}
		want := prf(d.master, "client finished", hashOf(d.transcript), 12)
		if !hmac.Equal(want, body) {
			return false
		}
		d.addTranscript(typ, seq, body)
		f := []flightMsg{{rec: recCCS, epoch: 0, body: []byte{1}}}
		d.writeEpoch = 1
		f = append(f, d.hsMsg(hsFinished, prf(d.master, "server finished", hashOf(d.transcript), 12)))
		d.finished = true
		d.flight = f
		d.transmit()
		d.setState(DtlsConnected)
		return true
	}
	return false
}

func (d *dtls) serverFlight(ext map[uint16][]byte) bool {
	d.serverRand = random(32)
	sh := binary.BigEndian.AppendUint16(nil, dtls12)
	sh = append(sh, d.serverRand...)
	sh = appendVec8(sh, nil)
	sh = binary.BigEndian.AppendUint16(sh, d.suite)
	sh = append(sh, 0)
	var e []byte
	if d.srtpProfile != 0 {
		e = appendExt(e, extUseSRTP, appendVec8(appendVec16(nil, binary.BigEndian.AppendUint16(nil, d.srtpProfile)), nil))
	}
	if d.ems {
		e = appendExt(e, extEMS, nil)
	}
	if _, ok := ext[extRenegotiation]; ok {
		e = appendExt(e, extRenegotiation, []byte{0})
	}
	e = appendExt(e, extPointFormats, appendVec8(nil, []byte{0}))
	sh = appendVec16(sh, e)
	if !d.newKey() {
		return false
	}
	params := append([]byte{3}, byte(d.group>>8), byte(d.group))
	params = appendVec8(params, d.ecdhKey.PublicKey().Bytes())
	alg, sig, ok := d.sign(append(append(append([]byte(nil), d.clientRand...), d.serverRand...), params...))
	if !ok {
		return false
	}
	ske := appendVec16(binary.BigEndian.AppendUint16(params, alg), sig)
	creq := appendVec8(nil, []byte{64, 1})
	creq = appendVec16(creq, sigAlgList())
	creq = appendVec16(creq, nil)
	f := []flightMsg{
		d.hsMsg(hsServerHello, sh),
		d.hsMsg(hsCertificate, d.certificateBody()),
		d.hsMsg(hsServerKeyExchange, ske),
		d.hsMsg(hsCertificateRequest, creq),
		d.hsMsg(hsServerHelloDone, nil),
	}
	for _, m := range f {
		d.transcript = append(d.transcript, m.body...)
	}
	d.flight = f
	d.wait = dtlsFirstWait
	d.transmit()
	return true
}

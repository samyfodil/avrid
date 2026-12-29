package pdf

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rc4"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"hash"
)

// crypt decrypts the strings and streams of a file encrypted by the
// standard security handler (§7.6.3) whose user password is empty, as
// most encrypted files that open without asking are.
type crypt struct {
	key       []byte
	strAES    bool
	stmAES    bool
	strNone   bool
	stmNone   bool
	v         int
	encMeta   bool
	aes256Key bool
}

var pad = []byte{0x28, 0xBF, 0x4E, 0x5E, 0x4E, 0x75, 0x8A, 0x41, 0x64, 0x00, 0x4E, 0x56, 0xFF, 0xFA, 0x01, 0x08,
	0x2E, 0x2E, 0x00, 0xB6, 0xD0, 0x68, 0x3E, 0x80, 0x2F, 0x0C, 0xA9, 0xFE, 0x64, 0x53, 0x69, 0x7A}

func (d *Document) decrypt(enc Dict) error {
	if f, _ := d.resolve(enc["Filter"]).(Name); f != "Standard" {
		return ErrEncrypted
	}
	vf, _ := num(d.resolve(enc["V"]))
	rf, _ := num(d.resolve(enc["R"]))
	v, r := int(vf), int(rf)
	o, _ := d.resolve(enc["O"]).(String)
	u, _ := d.resolve(enc["U"]).(String)
	pf, _ := num(d.resolve(enc["P"]))
	c := &crypt{v: v, encMeta: true}
	if b, ok := d.resolve(enc["EncryptMetadata"]).(bool); ok {
		c.encMeta = b
	}
	var id0 []byte
	if ids, ok := d.resolve(d.trailer["ID"]).(Array); ok && len(ids) > 0 {
		s, _ := d.resolve(ids[0]).(String)
		id0 = s
	}
	if v == 4 || v == 5 {
		cf, _ := d.resolve(enc["CF"]).(Dict)
		method := func(name Object) (aes, none bool) {
			n, _ := d.resolve(name).(Name)
			if n == "Identity" || n == "" {
				return false, true
			}
			f, _ := d.resolve(cf[n]).(Dict)
			m, _ := d.resolve(f["CFM"]).(Name)
			return m == "AESV2" || m == "AESV3", m == "None"
		}
		c.strAES, c.strNone = method(enc["StrF"])
		c.stmAES, c.stmNone = method(enc["StmF"])
	}
	switch {
	case r >= 5:
		if len(u) < 48 {
			return ErrEncrypted
		}
		ue, _ := d.resolve(enc["UE"]).(String)
		check := hash2B(nil, u[32:40], nil, r)
		if !bytes.Equal(check, u[:32]) || len(ue) < 32 {
			return ErrEncrypted
		}
		k := hash2B(nil, u[40:48], nil, r)
		blk, err := aes.NewCipher(k)
		if err != nil {
			return ErrEncrypted
		}
		key := make([]byte, 32)
		cipher.NewCBCDecrypter(blk, make([]byte, 16)).CryptBlocks(key, ue[:32])
		c.key, c.aes256Key = key, true
	default:
		n := 5
		if r >= 3 {
			lf, ok := num(d.resolve(enc["Length"]))
			if !ok {
				lf = 128
			}
			n = max(5, min(16, int(lf)/8))
		}
		h := md5.New()
		h.Write(pad)
		h.Write(o)
		var p [4]byte
		binary.LittleEndian.PutUint32(p[:], uint32(int32(pf)))
		h.Write(p[:])
		h.Write(id0)
		if r >= 4 && !c.encMeta {
			h.Write([]byte{0xff, 0xff, 0xff, 0xff})
		}
		key := h.Sum(nil)
		if r >= 3 {
			for range 50 {
				s := md5.Sum(key[:n])
				key = s[:]
			}
		}
		key = key[:n]
		// Algorithm 6: the empty password is the user's if it makes U.
		if len(u) >= 16 {
			var want []byte
			if r == 2 {
				want = rc4Bytes(key, pad)
			} else {
				hh := md5.New()
				hh.Write(pad)
				hh.Write(id0)
				want = hh.Sum(nil)
				for i := range 20 {
					k := make([]byte, len(key))
					for j := range key {
						k[j] = key[j] ^ byte(i)
					}
					want = rc4Bytes(k, want)
				}
			}
			m := 32
			if r >= 3 {
				m = 16
			}
			if !bytes.Equal(want[:min(m, len(want))], u[:min(m, len(u))]) {
				return ErrEncrypted
			}
		}
		c.key = key
	}
	d.crypt = c
	return nil
}

func rc4Bytes(key, b []byte) []byte {
	c, err := rc4.NewCipher(key)
	if err != nil {
		return nil
	}
	out := make([]byte, len(b))
	c.XORKeyStream(out, b)
	return out
}

// hash2B is algorithm 2.B (§7.6.4.3.4) for revision 6, SHA-256 for 5, of
// password, salt and the user key udata.
func hash2B(password, salt, udata []byte, r int) []byte {
	h := sha256.New()
	h.Write(password)
	h.Write(salt)
	h.Write(udata)
	k := h.Sum(nil)
	if r < 6 {
		return k
	}
	for i := 0; ; i++ {
		k1 := make([]byte, 0, 64*(len(password)+len(k)+len(udata)))
		for range 64 {
			k1 = append(k1, password...)
			k1 = append(k1, k...)
			k1 = append(k1, udata...)
		}
		blk, err := aes.NewCipher(k[:16])
		if err != nil {
			return nil
		}
		e := make([]byte, len(k1))
		cipher.NewCBCEncrypter(blk, k[16:32]).CryptBlocks(e, k1)
		sum := 0
		for _, b := range e[:16] {
			sum += int(b)
		}
		var hh hash.Hash
		switch sum % 3 {
		case 0:
			hh = sha256.New()
		case 1:
			hh = sha512.New384()
		default:
			hh = sha512.New()
		}
		hh.Write(e)
		k = hh.Sum(nil)
		if i >= 63 && int(e[len(e)-1]) <= i-32 {
			break
		}
	}
	return k[:32]
}

// objKey is the key of object r (algorithm 1).
func (c *crypt) objKey(r Ref, aesMode bool) []byte {
	if c.aes256Key {
		return c.key
	}
	h := md5.New()
	h.Write(c.key)
	h.Write([]byte{byte(r.Num), byte(r.Num >> 8), byte(r.Num >> 16), byte(r.Gen), byte(r.Gen >> 8)})
	if aesMode {
		h.Write([]byte("sAlT"))
	}
	return h.Sum(nil)[:min(len(c.key)+5, 16)]
}

func (c *crypt) bytes(b []byte, r Ref, aesMode bool) []byte {
	k := c.objKey(r, aesMode)
	if !aesMode {
		return rc4Bytes(k, b)
	}
	if len(b) < 32 || len(b)%16 != 0 {
		if len(b) >= 32 {
			b = b[:len(b)/16*16]
		} else {
			return nil
		}
	}
	blk, err := aes.NewCipher(k)
	if err != nil {
		return nil
	}
	out := make([]byte, len(b)-16)
	cipher.NewCBCDecrypter(blk, b[:16]).CryptBlocks(out, b[16:])
	if n := int(out[len(out)-1]); n >= 1 && n <= 16 && n <= len(out) {
		out = out[:len(out)-n]
	}
	return out
}

// object decrypts the strings of object o, number r, and notes it on
// its stream, whose data stream decrypts.
func (c *crypt) object(o Object, r Ref) Object {
	switch v := o.(type) {
	case String:
		if c.strNone {
			return v
		}
		return String(c.bytes(v, r, c.strAES))
	case Array:
		for i := range v {
			v[i] = c.object(v[i], r)
		}
	case Dict:
		for k, x := range v {
			v[k] = c.object(x, r)
		}
	case *Stream:
		v.ref = r
		c.object(v.Dict, r)
	}
	return o
}

func (c *crypt) stream(s *Stream, b []byte) []byte {
	if c.stmNone || s.Dict["Type"] == Name("XRef") {
		return b
	}
	if t, _ := s.Dict["Type"].(Name); t == "Metadata" && !c.encMeta {
		return b
	}
	return c.bytes(b, s.ref, c.stmAES)
}

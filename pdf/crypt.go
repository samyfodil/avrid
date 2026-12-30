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
	"unicode/utf8"
)

// crypt decrypts the strings and streams of a file encrypted by the
// standard security handler (§7.6.3), once a password, often the empty
// user password, has given its key.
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

func (d *Document) decrypt(enc Dict, password string) error {
	if f, _ := d.resolve(enc["Filter"]).(Name); f != "Standard" {
		return ErrEncrypted
	}
	vf, _ := num(d.resolve(enc["V"]))
	rf, _ := num(d.resolve(enc["R"]))
	v, r := int(vf), int(rf)
	c := &crypt{v: v, encMeta: true}
	if b, ok := d.resolve(enc["EncryptMetadata"]).(bool); ok {
		c.encMeta = b
	}
	// CPDF_SecurityHandler::LoadDict and LoadCryptInfo: from version 4
	// one crypt filter, StrF's, must serve strings and streams alike, and
	// gives the cipher and the key's length.
	aesMode, none := false, false
	keyLen := 5
	if v >= 4 {
		strf, _ := d.resolve(enc["StrF"]).(Name)
		stmf, _ := d.resolve(enc["StmF"]).(Name)
		cf, ok := d.resolve(enc["CF"]).(Dict)
		if strf != stmf || !ok {
			return ErrPassword
		}
		if strf == "Identity" {
			none = true
		} else {
			f, ok := d.resolve(cf[strf]).(Dict)
			if !ok {
				return ErrPassword
			}
			bits := 0.0
			if v == 4 {
				bits, _ = num(d.resolve(f["Length"]))
				if bits == 0 {
					if bits, ok = num(d.resolve(enc["Length"])); !ok {
						bits = 128
					}
				}
			} else if bits, ok = num(d.resolve(enc["Length"])); !ok {
				bits = 256
			}
			if bits < 40 {
				bits *= 8
			}
			keyLen = int(bits) / 8
			m, _ := d.resolve(f["CFM"]).(Name)
			aesMode = m == "AESV2" || m == "AESV3"
		}
	} else if v > 1 {
		bits, ok := num(d.resolve(enc["Length"]))
		if !ok {
			bits = 40
		}
		keyLen = int(bits) / 8
	}
	switch {
	case none:
		// No cipher: the file opens as it is, whatever its passwords.
		return nil
	case aesMode && keyLen != 16 && keyLen != 24 && keyLen != 32, !aesMode && (keyLen < 5 || keyLen > 16):
		return ErrPassword
	}
	c.strAES, c.stmAES = aesMode, aesMode
	sh := &security{d: d, enc: enc, r: r, n: keyLen, encMeta: c.encMeta}
	sh.o, _ = d.resolve(enc["O"]).(String)
	sh.u, _ = d.resolve(enc["U"]).(String)
	if pf, ok := num(d.resolve(enc["P"])); ok {
		sh.p = uint32(int64(pf))
	} else {
		sh.p = 0xffffffff
	}
	if ids, ok := d.resolve(d.trailer["ID"]).(Array); ok && len(ids) > 0 {
		sh.id0, _ = d.resolve(ids[0]).(String)
	}
	// CPDF_SecurityHandler::CheckSecurity: a password is tried as the
	// owner's first, then as the user's.
	pw := []byte(password)
	key := []byte(nil)
	if len(pw) > 0 {
		key = sh.check(pw, true)
	}
	if key == nil {
		key = sh.check(pw, false)
	}
	if key == nil {
		return ErrPassword
	}
	c.key, c.aes256Key = key, r >= 5
	d.crypt = c
	return nil
}

// security checks passwords against a standard security handler's
// dictionary, as PDFium's CPDF_SecurityHandler does.
type security struct {
	d       *Document
	enc     Dict
	r, n    int
	o, u    []byte
	p       uint32
	id0     []byte
	encMeta bool
}

// check is the file key password pw unlocks, as the owner's or the
// user's, nil if none: as it is given, and then a non-ASCII one recoded,
// from Latin-1 to UTF-8 for revisions 5 and 6, from UTF-8 to Latin-1
// before (CPDF_SecurityHandler::CheckPassword).
func (sh *security) check(pw []byte, owner bool) []byte {
	if k := sh.checkAs(pw, owner); k != nil {
		return k
	}
	ascii := true
	for _, b := range pw {
		ascii = ascii && b < 0x80
	}
	if ascii {
		return nil
	}
	var alt []byte
	if sh.r >= 5 {
		for _, b := range pw {
			alt = utf8.AppendRune(alt, rune(b))
		}
	} else {
		for _, ch := range string(pw) {
			// WideString::ToLatin1 keeps each character's low byte.
			alt = append(alt, byte(ch))
		}
	}
	return sh.checkAs(alt, owner)
}

func (sh *security) checkAs(pw []byte, owner bool) []byte {
	if sh.r >= 5 {
		return sh.aes256(pw, owner)
	}
	if owner {
		up := sh.userPassword(pw)
		if k := sh.user(up, false); k != nil {
			return k
		}
		return sh.user(up, true)
	}
	if k := sh.user(pw, false); k != nil {
		return k
	}
	return sh.user(pw, true)
}

// passcode is pw padded or cut to 32 bytes (algorithm 2, step a).
func passcode(pw []byte) []byte {
	out := make([]byte, 0, 32)
	out = append(out, pw[:min(len(pw), 32)]...)
	return append(out, pad[:32-len(out)]...)
}

// key is the RC4 or AESV2 file key of user password pw (algorithm 2,
// CalcEncryptKey), leaving out EncryptMetadata's tag if ignoreMeta.
func (sh *security) key(pw []byte, ignoreMeta bool) []byte {
	h := md5.New()
	h.Write(passcode(pw))
	h.Write(sh.o)
	var p [4]byte
	binary.LittleEndian.PutUint32(p[:], sh.p)
	h.Write(p[:])
	h.Write(sh.id0)
	if !ignoreMeta && sh.r >= 3 && !sh.encMeta {
		h.Write([]byte{0xff, 0xff, 0xff, 0xff})
	}
	key := h.Sum(nil)
	m := min(sh.n, 16)
	if sh.r >= 3 {
		for range 50 {
			s := md5.Sum(key[:m])
			key = s[:]
		}
	}
	// A key longer than the digest is zeros past it, as CalcEncryptKey
	// leaves it.
	return append(key[:m:m], make([]byte, sh.n-m)...)
}

// user is the file key if pw is the user password (algorithms 4 to 6,
// CheckUserPassword), else nil.
func (sh *security) user(pw []byte, ignoreMeta bool) []byte {
	if len(sh.u) < 16 {
		return nil
	}
	key := sh.key(pw, ignoreMeta)
	if sh.r == 2 {
		if !bytes.Equal(rc4Bytes(key, pad)[:16], sh.u[:16]) {
			return nil
		}
		return key
	}
	test := make([]byte, 32)
	copy(test, sh.u)
	k := make([]byte, len(key))
	for i := 19; i >= 0; i-- {
		for j := range key {
			k[j] = key[j] ^ byte(i)
		}
		test = rc4Bytes(k, test)
	}
	h := md5.New()
	h.Write(pad)
	h.Write(sh.id0)
	if !bytes.Equal(test[:16], h.Sum(nil)) {
		return nil
	}
	return key
}

// userPassword is the user password owner password pw opens O to
// (algorithm 7, GetUserPassword), without its padding.
func (sh *security) userPassword(pw []byte) []byte {
	if len(sh.o) < 32 {
		return nil
	}
	d := md5.Sum(passcode(pw))
	if sh.r >= 3 {
		for range 50 {
			d = md5.Sum(d[:])
		}
	}
	key := d[:min(sh.n, 16)]
	out := append([]byte(nil), sh.o[:32]...)
	if sh.r == 2 {
		out = rc4Bytes(key, out)
	} else {
		k := make([]byte, len(key))
		for i := 19; i >= 0; i-- {
			for j := range key {
				k[j] = key[j] ^ byte(i)
			}
			out = rc4Bytes(k, out)
		}
	}
	n := 32
	for n > 0 && pad[n-1] == out[n-1] {
		n--
	}
	return out[:n]
}

// aes256 is the file key if pw is the owner's or the user's password
// of a revision 5 or 6 handler, else nil: the hash of the password and
// the validation salt must match, the key salt's hash decrypts OE or UE,
// and the key must decrypt Perms to its P (AES256_CheckPassword).
func (sh *security) aes256(pw []byte, owner bool) []byte {
	if len(sh.o) < 48 || len(sh.u) < 48 {
		return nil
	}
	pw = pw[:min(len(pw), 127)]
	pk, ekName := sh.u, Name("UE")
	var extra []byte
	if owner {
		pk, ekName, extra = sh.o, "OE", sh.u[:48]
	}
	if !bytes.Equal(hash2B(pw, pk[32:40], extra, sh.r), pk[:32]) {
		return nil
	}
	ek, _ := sh.d.resolve(sh.enc[ekName]).(String)
	perms, _ := sh.d.resolve(sh.enc["Perms"]).(String)
	if len(ek) < 32 || len(perms) == 0 {
		return nil
	}
	blk, err := aes.NewCipher(hash2B(pw, pk[40:48], extra, sh.r))
	if err != nil {
		return nil
	}
	key := make([]byte, 32)
	cipher.NewCBCDecrypter(blk, make([]byte, 16)).CryptBlocks(key, ek[:32])
	kb, err := aes.NewCipher(key)
	if err != nil {
		return nil
	}
	var buf [16]byte
	copy(buf[:], perms)
	kb.Decrypt(buf[:], buf[:])
	if string(buf[9:12]) != "adb" || binary.LittleEndian.Uint32(buf[:4]) != sh.p {
		return nil
	}
	if buf[8] != 'F' && !sh.encMeta {
		return nil
	}
	return key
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

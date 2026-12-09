package js

import (
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/pbkdf2"
	crand "crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash"
	"math/big"

	wjs "github.com/samyfodil/warp/js"
)

// errOperation is WebCrypto's OperationError, which the operation failing
// throws.
var errOperation = errors.New("OperationError")

func hashOf(name string) (func() hash.Hash, crypto.Hash, bool) {
	switch name {
	case "SHA-1":
		return sha1.New, crypto.SHA1, true
	case "SHA-256":
		return sha256.New, crypto.SHA256, true
	case "SHA-384":
		return sha512.New384, crypto.SHA384, true
	case "SHA-512":
		return sha512.New, crypto.SHA512, true
	}
	return nil, 0, false
}

func curveOf(name string) (elliptic.Curve, ecdh.Curve, int) {
	switch name {
	case "P-256":
		return elliptic.P256(), ecdh.P256(), 32
	case "P-384":
		return elliptic.P384(), ecdh.P384(), 48
	case "P-521":
		return elliptic.P521(), ecdh.P521(), 66
	}
	return nil, nil, 0
}

func curveName(c elliptic.Curve) string {
	switch c {
	case elliptic.P256():
		return "P-256"
	case elliptic.P384():
		return "P-384"
	case elliptic.P521():
		return "P-521"
	}
	return ""
}

// cryptoHost adds the host functions subtle.js's SubtleCrypto calls. A
// key is its bytes: a secret key's, a private key's PKCS #8 and a public
// key's SubjectPublicKeyInfo.
func (r *Runtime) cryptoHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error)), bytes func(wjs.FunctionCall, int) []byte, buffer func([]byte) (wjs.Value, error)) {
	undef := wjs.Value{}
	str := func(c wjs.FunctionCall, i int) string { return c.Argument(i).String() }
	num := func(c wjs.FunctionCall, i int) int {
		f, _ := c.Argument(i).ToNumber()
		return int(f)
	}
	op := func(name string, fn func(c wjs.FunctionCall) ([]byte, error)) {
		set(name, func(c wjs.FunctionCall) (wjs.Value, error) {
			b, err := fn(c)
			if err != nil {
				return undef, r.throw("Error", "OperationError: "+err.Error())
			}
			return buffer(b)
		})
	}

	op("cDigest", func(c wjs.FunctionCall) ([]byte, error) {
		h, _, ok := hashOf(str(c, 0))
		if !ok {
			return nil, errOperation
		}
		d := h()
		d.Write(bytes(c, 1))
		return d.Sum(nil), nil
	})
	op("cHMAC", func(c wjs.FunctionCall) ([]byte, error) {
		h, _, ok := hashOf(str(c, 0))
		if !ok {
			return nil, errOperation
		}
		m := hmac.New(h, bytes(c, 1))
		m.Write(bytes(c, 2))
		return m.Sum(nil), nil
	})
	op("cAES", func(c wjs.FunctionCall) ([]byte, error) {
		return aesOp(str(c, 0), c.Argument(1).ToBoolean(), bytes(c, 2), bytes(c, 3), bytes(c, 4), num(c, 5), bytes(c, 6))
	})
	op("cPBKDF2", func(c wjs.FunctionCall) ([]byte, error) {
		h, _, ok := hashOf(str(c, 0))
		if !ok {
			return nil, errOperation
		}
		return pbkdf2.Key(h, string(bytes(c, 1)), bytes(c, 2), num(c, 3), num(c, 4)/8)
	})
	op("cHKDF", func(c wjs.FunctionCall) ([]byte, error) {
		h, _, ok := hashOf(str(c, 0))
		if !ok {
			return nil, errOperation
		}
		return hkdf.Key(h, bytes(c, 1), bytes(c, 2), string(bytes(c, 3)), num(c, 4)/8)
	})
	set("cGenerate", func(c wjs.FunctionCall) (wjs.Value, error) {
		priv, pub, err := generateKey(str(c, 0), str(c, 1), num(c, 2), bytes(c, 3))
		if err != nil {
			return undef, r.throw("Error", "OperationError: "+err.Error())
		}
		a, err := buffer(priv)
		if err != nil {
			return undef, err
		}
		b, err := buffer(pub)
		if err != nil {
			return undef, err
		}
		return r.vm.NewArray(a, b)
	})
	op("cSign", func(c wjs.FunctionCall) ([]byte, error) {
		return sign(str(c, 0), str(c, 1), bytes(c, 2), bytes(c, 3), num(c, 4))
	})
	set("cVerify", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(verify(str(c, 0), str(c, 1), bytes(c, 2), bytes(c, 3), bytes(c, 4), num(c, 5))), nil
	})
	op("cOAEP", func(c wjs.FunctionCall) ([]byte, error) {
		_, h, ok := hashOf(str(c, 1))
		if !ok {
			return nil, errOperation
		}
		label := bytes(c, 4)
		if c.Argument(0).ToBoolean() {
			k, err := x509.ParsePKIXPublicKey(bytes(c, 2))
			pub, ok := k.(*rsa.PublicKey)
			if err != nil || !ok {
				return nil, errOperation
			}
			return rsa.EncryptOAEP(h.New(), crand.Reader, pub, bytes(c, 3), label)
		}
		k, err := x509.ParsePKCS8PrivateKey(bytes(c, 2))
		priv, ok := k.(*rsa.PrivateKey)
		if err != nil || !ok {
			return nil, errOperation
		}
		return rsa.DecryptOAEP(h.New(), nil, priv, bytes(c, 3), label)
	})
	op("cDerive", func(c wjs.FunctionCall) ([]byte, error) {
		k, err := x509.ParsePKCS8PrivateKey(bytes(c, 0))
		if err != nil {
			return nil, errOperation
		}
		p, err := x509.ParsePKIXPublicKey(bytes(c, 1))
		if err != nil {
			return nil, errOperation
		}
		var priv *ecdh.PrivateKey
		var pub *ecdh.PublicKey
		switch k := k.(type) {
		case *ecdsa.PrivateKey:
			if priv, err = k.ECDH(); err != nil {
				return nil, errOperation
			}
		case *ecdh.PrivateKey:
			priv = k
		}
		switch p := p.(type) {
		case *ecdsa.PublicKey:
			if pub, err = p.ECDH(); err != nil {
				return nil, errOperation
			}
		case *ecdh.PublicKey:
			pub = p
		}
		if priv == nil || pub == nil {
			return nil, errOperation
		}
		return priv.ECDH(pub)
	})
	set("cImport", func(c wjs.FunctionCall) (wjs.Value, error) {
		kind, der, info, err := importKey(str(c, 0), str(c, 1), bytes(c, 2), str(c, 3), str(c, 4))
		if err != nil {
			return undef, r.throw("Error", "DataError: "+err.Error())
		}
		b, err := buffer(der)
		if err != nil {
			return undef, err
		}
		return r.vm.NewArray(r.val(kind), b, r.val(info))
	})
	set("cExport", func(c wjs.FunctionCall) (wjs.Value, error) {
		out, err := exportKey(str(c, 0), str(c, 1), bytes(c, 2))
		if err != nil {
			return undef, r.throw("Error", "OperationError: "+err.Error())
		}
		if s, ok := out.(string); ok {
			return r.val(s), nil
		}
		return buffer(out.([]byte))
	})
	set("cInfo", func(c wjs.FunctionCall) (wjs.Value, error) {
		info, err := keyInfo(str(c, 0), bytes(c, 1))
		if err != nil {
			return undef, r.throw("Error", "DataError: "+err.Error())
		}
		return r.val(info), nil
	})
}

func aesOp(mode string, encrypt bool, key, data, iv []byte, n int, aad []byte) ([]byte, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, errOperation
	}
	switch mode {
	case "AES-GCM":
		if n == 0 {
			n = 128
		}
		g, err := cipher.NewGCMWithNonceSize(b, len(iv))
		if err != nil {
			return nil, errOperation
		}
		t := n / 8
		if encrypt {
			out := g.Seal(nil, iv, data, aad)
			return out[:len(out)-g.Overhead()+t], nil
		}
		if len(data) < t {
			return nil, errOperation
		}
		if t == g.Overhead() {
			out, err := g.Open(nil, iv, data, aad)
			if err != nil {
				return nil, errOperation
			}
			return out, nil
		}
		ct, tag := data[:len(data)-t], data[len(data)-t:]
		out := g.Seal(nil, iv, make([]byte, len(ct)), nil)[:len(ct)]
		subtle.XORBytes(out, out, ct)
		if subtle.ConstantTimeCompare(g.Seal(nil, iv, out, aad)[len(out):len(out)+t], tag) != 1 {
			return nil, errOperation
		}
		return out, nil
	case "AES-CBC":
		if len(iv) != 16 {
			return nil, errOperation
		}
		if encrypt {
			pad := 16 - len(data)%16
			in := append(append([]byte(nil), data...), make([]byte, pad)...)
			for i := len(data); i < len(in); i++ {
				in[i] = byte(pad)
			}
			cipher.NewCBCEncrypter(b, iv).CryptBlocks(in, in)
			return in, nil
		}
		if len(data) == 0 || len(data)%16 != 0 {
			return nil, errOperation
		}
		out := make([]byte, len(data))
		cipher.NewCBCDecrypter(b, iv).CryptBlocks(out, data)
		pad := int(out[len(out)-1])
		if pad == 0 || pad > 16 {
			return nil, errOperation
		}
		for _, v := range out[len(out)-pad:] {
			if int(v) != pad {
				return nil, errOperation
			}
		}
		return out[:len(out)-pad], nil
	case "AES-CTR":
		if len(iv) != 16 || n <= 0 || n > 128 {
			return nil, errOperation
		}
		return ctr(b, iv, n, data), nil
	case "AES-KW":
		if encrypt {
			return keyWrap(b, data)
		}
		return keyUnwrap(b, data)
	}
	return nil, errOperation
}

// ctr is AES-CTR whose counter is the low n bits of block, wrapping
// within them.
func ctr(b cipher.Block, iv []byte, n int, data []byte) []byte {
	out := make([]byte, len(data))
	ctrBlock := append([]byte(nil), iv...)
	mask := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), uint(n)), big.NewInt(1))
	full := new(big.Int).SetBytes(iv)
	counter := new(big.Int).And(full, mask)
	high := new(big.Int).AndNot(full, mask)
	var ks [16]byte
	for i := 0; i < len(data); i += 16 {
		v := new(big.Int).Or(high, counter)
		v.FillBytes(ctrBlock)
		b.Encrypt(ks[:], ctrBlock)
		for j := 0; j < 16 && i+j < len(data); j++ {
			out[i+j] = data[i+j] ^ ks[j]
		}
		counter.Add(counter, big.NewInt(1)).And(counter, mask)
	}
	return out
}

var kwIV = []byte{0xa6, 0xa6, 0xa6, 0xa6, 0xa6, 0xa6, 0xa6, 0xa6}

func keyWrap(b cipher.Block, p []byte) ([]byte, error) {
	if len(p) < 16 || len(p)%8 != 0 {
		return nil, errOperation
	}
	n := len(p) / 8
	r := append([]byte(nil), p...)
	a := append([]byte(nil), kwIV...)
	var buf [16]byte
	for j := 0; j < 6; j++ {
		for i := 0; i < n; i++ {
			copy(buf[:8], a)
			copy(buf[8:], r[i*8:i*8+8])
			b.Encrypt(buf[:], buf[:])
			t := uint64(n*j + i + 1)
			binary.BigEndian.PutUint64(a, binary.BigEndian.Uint64(buf[:8])^t)
			copy(r[i*8:], buf[8:])
		}
	}
	return append(a, r...), nil
}

func keyUnwrap(b cipher.Block, c []byte) ([]byte, error) {
	if len(c) < 24 || len(c)%8 != 0 {
		return nil, errOperation
	}
	n := len(c)/8 - 1
	a := append([]byte(nil), c[:8]...)
	r := append([]byte(nil), c[8:]...)
	var buf [16]byte
	for j := 5; j >= 0; j-- {
		for i := n - 1; i >= 0; i-- {
			t := uint64(n*j + i + 1)
			binary.BigEndian.PutUint64(buf[:8], binary.BigEndian.Uint64(a)^t)
			copy(buf[8:], r[i*8:i*8+8])
			b.Decrypt(buf[:], buf[:])
			copy(a, buf[:8])
			copy(r[i*8:], buf[8:])
		}
	}
	if subtle.ConstantTimeCompare(a, kwIV) != 1 {
		return nil, errOperation
	}
	return r, nil
}

func generateKey(alg, curve string, bits int, exp []byte) ([]byte, []byte, error) {
	var priv any
	switch alg {
	case "EC":
		c, _, _ := curveOf(curve)
		if c == nil {
			return nil, nil, errOperation
		}
		k, err := ecdsa.GenerateKey(c, crand.Reader)
		if err != nil {
			return nil, nil, err
		}
		priv = k
	case "RSA":
		e := new(big.Int).SetBytes(exp)
		if !e.IsInt64() || e.Int64() != 65537 && e.Int64() != 3 {
			return nil, nil, errOperation
		}
		k, err := rsa.GenerateKey(crand.Reader, bits)
		if err != nil {
			return nil, nil, err
		}
		priv = k
	case "Ed25519":
		_, k, err := ed25519.GenerateKey(crand.Reader)
		if err != nil {
			return nil, nil, err
		}
		priv = k
	case "X25519":
		k, err := ecdh.X25519().GenerateKey(crand.Reader)
		if err != nil {
			return nil, nil, err
		}
		priv = k
	default:
		return nil, nil, errOperation
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, nil, err
	}
	pub, err := x509.MarshalPKIXPublicKey(priv.(interface{ Public() crypto.PublicKey }).Public())
	if err != nil {
		return nil, nil, err
	}
	return der, pub, nil
}

func sign(alg, hashName string, der, data []byte, salt int) ([]byte, error) {
	k, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, errOperation
	}
	if alg == "Ed25519" {
		priv, ok := k.(ed25519.PrivateKey)
		if !ok {
			return nil, errOperation
		}
		return ed25519.Sign(priv, data), nil
	}
	_, h, ok := hashOf(hashName)
	if !ok {
		return nil, errOperation
	}
	d := h.New()
	d.Write(data)
	sum := d.Sum(nil)
	switch alg {
	case "ECDSA":
		priv, ok := k.(*ecdsa.PrivateKey)
		if !ok {
			return nil, errOperation
		}
		rr, s, err := ecdsa.Sign(crand.Reader, priv, sum)
		if err != nil {
			return nil, err
		}
		n := (priv.Curve.Params().BitSize + 7) / 8
		out := make([]byte, 2*n)
		rr.FillBytes(out[:n])
		s.FillBytes(out[n:])
		return out, nil
	case "RSASSA-PKCS1-v1_5":
		priv, ok := k.(*rsa.PrivateKey)
		if !ok {
			return nil, errOperation
		}
		return rsa.SignPKCS1v15(nil, priv, h, sum)
	case "RSA-PSS":
		priv, ok := k.(*rsa.PrivateKey)
		if !ok {
			return nil, errOperation
		}
		return rsa.SignPSS(crand.Reader, priv, h, sum, &rsa.PSSOptions{SaltLength: salt, Hash: h})
	}
	return nil, errOperation
}

func verify(alg, hashName string, der, sig, data []byte, salt int) bool {
	k, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return false
	}
	if alg == "Ed25519" {
		pub, ok := k.(ed25519.PublicKey)
		return ok && ed25519.Verify(pub, data, sig)
	}
	_, h, ok := hashOf(hashName)
	if !ok {
		return false
	}
	d := h.New()
	d.Write(data)
	sum := d.Sum(nil)
	switch alg {
	case "ECDSA":
		pub, ok := k.(*ecdsa.PublicKey)
		if !ok {
			return false
		}
		n := (pub.Curve.Params().BitSize + 7) / 8
		if len(sig) != 2*n {
			return false
		}
		return ecdsa.Verify(pub, sum, new(big.Int).SetBytes(sig[:n]), new(big.Int).SetBytes(sig[n:]))
	case "RSASSA-PKCS1-v1_5":
		pub, ok := k.(*rsa.PublicKey)
		return ok && rsa.VerifyPKCS1v15(pub, h, sum, sig) == nil
	case "RSA-PSS":
		pub, ok := k.(*rsa.PublicKey)
		return ok && rsa.VerifyPSS(pub, h, sum, sig, &rsa.PSSOptions{SaltLength: salt, Hash: h}) == nil
	}
	return false
}

var b64 = base64.RawURLEncoding

type jwk struct {
	Kty string `json:"kty"`
	Crv string `json:"crv,omitempty"`
	X   string `json:"x,omitempty"`
	Y   string `json:"y,omitempty"`
	D   string `json:"d,omitempty"`
	N   string `json:"n,omitempty"`
	E   string `json:"e,omitempty"`
	P   string `json:"p,omitempty"`
	Q   string `json:"q,omitempty"`
	DP  string `json:"dp,omitempty"`
	DQ  string `json:"dq,omitempty"`
	QI  string `json:"qi,omitempty"`
}

func bigOf(s string) (*big.Int, error) {
	b, err := b64.DecodeString(s)
	if err != nil || len(b) == 0 {
		return nil, errors.New("invalid JWK member")
	}
	return new(big.Int).SetBytes(b), nil
}

// importKey is a key of algorithm family kind ("EC", "RSA", "Ed25519",
// "X25519") in format from data, or from JSON for "jwk": whether it is
// "private" or "public", its DER, and keyInfo of it.
func importKey(format, kind string, data []byte, text, curve string) (string, []byte, []any, error) {
	var key any
	private := false
	switch format {
	case "spki":
		k, err := x509.ParsePKIXPublicKey(data)
		if err != nil {
			return "", nil, nil, errors.New("invalid SPKI")
		}
		key = k
	case "pkcs8":
		k, err := x509.ParsePKCS8PrivateKey(data)
		if err != nil {
			return "", nil, nil, errors.New("invalid PKCS #8")
		}
		key, private = k, true
	case "raw":
		switch kind {
		case "EC":
			c, _, _ := curveOf(curve)
			if c == nil {
				return "", nil, nil, errors.New("unsupported curve")
			}
			x, y := elliptic.UnmarshalCompressed(c, data)
			if x == nil {
				x, y = elliptic.Unmarshal(c, data)
			}
			if x == nil {
				return "", nil, nil, errors.New("invalid point")
			}
			key = &ecdsa.PublicKey{Curve: c, X: x, Y: y}
		case "Ed25519":
			if len(data) != ed25519.PublicKeySize {
				return "", nil, nil, errors.New("invalid key length")
			}
			key = ed25519.PublicKey(data)
		case "X25519":
			k, err := ecdh.X25519().NewPublicKey(data)
			if err != nil {
				return "", nil, nil, err
			}
			key = k
		}
	case "jwk":
		var j jwk
		if err := json.Unmarshal([]byte(text), &j); err != nil {
			return "", nil, nil, err
		}
		k, priv, err := fromJWK(&j)
		if err != nil {
			return "", nil, nil, err
		}
		key, private = k, priv
	}
	if key == nil {
		return "", nil, nil, errors.New("unsupported key")
	}
	var der []byte
	var err error
	if private {
		der, err = x509.MarshalPKCS8PrivateKey(key)
	} else {
		der, err = x509.MarshalPKIXPublicKey(key)
	}
	if err != nil {
		return "", nil, nil, err
	}
	t := "public"
	if private {
		t = "private"
	}
	info, err := keyInfo(t, der)
	if err != nil {
		return "", nil, nil, err
	}
	if info[0] != kind {
		return "", nil, nil, errors.New("key is not for this algorithm")
	}
	if kind == "EC" && info[1] != curve {
		return "", nil, nil, errors.New("the key's curve does not match")
	}
	return t, der, info, nil
}

func fromJWK(j *jwk) (any, bool, error) {
	switch j.Kty {
	case "EC":
		c, _, n := curveOf(j.Crv)
		if c == nil {
			return nil, false, errors.New("unsupported curve")
		}
		x, err := bigOf(j.X)
		if err != nil {
			return nil, false, err
		}
		y, err := bigOf(j.Y)
		if err != nil {
			return nil, false, err
		}
		pub := ecdsa.PublicKey{Curve: c, X: x, Y: y}
		if j.D == "" {
			return &pub, false, nil
		}
		d, err := b64.DecodeString(j.D)
		if err != nil || len(d) != n {
			return nil, false, errors.New("invalid d")
		}
		return &ecdsa.PrivateKey{PublicKey: pub, D: new(big.Int).SetBytes(d)}, true, nil
	case "OKP":
		x, err := b64.DecodeString(j.X)
		if err != nil {
			return nil, false, err
		}
		switch j.Crv {
		case "Ed25519":
			if j.D == "" {
				return ed25519.PublicKey(x), false, nil
			}
			d, err := b64.DecodeString(j.D)
			if err != nil || len(d) != ed25519.SeedSize {
				return nil, false, errors.New("invalid d")
			}
			return ed25519.NewKeyFromSeed(d), true, nil
		case "X25519":
			if j.D == "" {
				k, err := ecdh.X25519().NewPublicKey(x)
				return k, false, err
			}
			d, err := b64.DecodeString(j.D)
			if err != nil {
				return nil, false, err
			}
			k, err := ecdh.X25519().NewPrivateKey(d)
			return k, true, err
		}
		return nil, false, errors.New("unsupported curve")
	case "RSA":
		n, err := bigOf(j.N)
		if err != nil {
			return nil, false, err
		}
		e, err := bigOf(j.E)
		if err != nil || !e.IsInt64() {
			return nil, false, errors.New("invalid e")
		}
		pub := rsa.PublicKey{N: n, E: int(e.Int64())}
		if j.D == "" {
			return &pub, false, nil
		}
		d, err := bigOf(j.D)
		if err != nil {
			return nil, false, err
		}
		p, err := bigOf(j.P)
		if err != nil {
			return nil, false, err
		}
		q, err := bigOf(j.Q)
		if err != nil {
			return nil, false, err
		}
		k := &rsa.PrivateKey{PublicKey: pub, D: d, Primes: []*big.Int{p, q}}
		if err := k.Validate(); err != nil {
			return nil, false, err
		}
		k.Precompute()
		return k, true, nil
	}
	return nil, false, errors.New("unsupported kty")
}

// keyInfo is a key's family, its curve or modulus length, and its RSA
// public exponent.
func keyInfo(t string, der []byte) ([]any, error) {
	var k any
	var err error
	if t == "private" {
		k, err = x509.ParsePKCS8PrivateKey(der)
	} else {
		k, err = x509.ParsePKIXPublicKey(der)
	}
	if err != nil {
		return nil, err
	}
	switch k := k.(type) {
	case *ecdsa.PrivateKey:
		return []any{"EC", curveName(k.Curve), ""}, nil
	case *ecdsa.PublicKey:
		return []any{"EC", curveName(k.Curve), ""}, nil
	case *rsa.PrivateKey:
		return []any{"RSA", k.N.BitLen(), b64.EncodeToString(big.NewInt(int64(k.E)).Bytes())}, nil
	case *rsa.PublicKey:
		return []any{"RSA", k.N.BitLen(), b64.EncodeToString(big.NewInt(int64(k.E)).Bytes())}, nil
	case ed25519.PrivateKey, ed25519.PublicKey:
		return []any{"Ed25519", "", ""}, nil
	case *ecdh.PrivateKey:
		if k.Curve() == ecdh.X25519() {
			return []any{"X25519", "", ""}, nil
		}
	case *ecdh.PublicKey:
		if k.Curve() == ecdh.X25519() {
			return []any{"X25519", "", ""}, nil
		}
	}
	return nil, errors.New("unsupported key")
}

// exportKey is a key, private or public by t, in format: bytes, or JSON
// for "jwk".
func exportKey(format, t string, der []byte) (any, error) {
	var k any
	var err error
	if t == "private" {
		k, err = x509.ParsePKCS8PrivateKey(der)
	} else {
		k, err = x509.ParsePKIXPublicKey(der)
	}
	if err != nil {
		return nil, err
	}
	switch format {
	case "spki", "pkcs8":
		return der, nil
	case "raw":
		switch k := k.(type) {
		case *ecdsa.PublicKey:
			pub, err := k.ECDH()
			if err != nil {
				return nil, err
			}
			return pub.Bytes(), nil
		case ed25519.PublicKey:
			return []byte(k), nil
		case *ecdh.PublicKey:
			return k.Bytes(), nil
		}
		return nil, errOperation
	case "jwk":
		var j jwk
		pad := func(b *big.Int, n int) string { return b64.EncodeToString(b.FillBytes(make([]byte, n))) }
		enc := func(b *big.Int) string { return b64.EncodeToString(b.Bytes()) }
		switch k := k.(type) {
		case *ecdsa.PublicKey:
			_, _, n := curveOf(curveName(k.Curve))
			j = jwk{Kty: "EC", Crv: curveName(k.Curve), X: pad(k.X, n), Y: pad(k.Y, n)}
		case *ecdsa.PrivateKey:
			_, _, n := curveOf(curveName(k.Curve))
			j = jwk{Kty: "EC", Crv: curveName(k.Curve), X: pad(k.X, n), Y: pad(k.Y, n), D: pad(k.D, n)}
		case *rsa.PublicKey:
			j = jwk{Kty: "RSA", N: enc(k.N), E: enc(big.NewInt(int64(k.E)))}
		case *rsa.PrivateKey:
			k.Precompute()
			j = jwk{Kty: "RSA", N: enc(k.N), E: enc(big.NewInt(int64(k.E))), D: enc(k.D), P: enc(k.Primes[0]), Q: enc(k.Primes[1]),
				DP: enc(k.Precomputed.Dp), DQ: enc(k.Precomputed.Dq), QI: enc(k.Precomputed.Qinv)}
		case ed25519.PublicKey:
			j = jwk{Kty: "OKP", Crv: "Ed25519", X: b64.EncodeToString(k)}
		case ed25519.PrivateKey:
			j = jwk{Kty: "OKP", Crv: "Ed25519", X: b64.EncodeToString(k.Public().(ed25519.PublicKey)), D: b64.EncodeToString(k.Seed())}
		case *ecdh.PublicKey:
			j = jwk{Kty: "OKP", Crv: "X25519", X: b64.EncodeToString(k.Bytes())}
		case *ecdh.PrivateKey:
			j = jwk{Kty: "OKP", Crv: "X25519", X: b64.EncodeToString(k.PublicKey().Bytes()), D: b64.EncodeToString(k.Bytes())}
		default:
			return nil, errOperation
		}
		b, err := json.Marshal(j)
		return string(b), err
	}
	return nil, errOperation
}

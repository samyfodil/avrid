package webrtc

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"time"
)

// Certificate is an RTCCertificate: a key and a self-signed certificate
// for DTLS.
type Certificate struct {
	Key     crypto.Signer
	DER     []byte
	Expires time.Time
}

// DefaultCertLifetime is the lifetime Chrome gives a certificate it is not
// told one for.
const DefaultCertLifetime = 30 * 24 * time.Hour

// NewCertificate makes an ECDSA P-256 certificate, or an RSA one of bits
// with exponent 65537 when bits is not 0, valid from a day before now for
// lifetime.
func NewCertificate(bits int, lifetime time.Duration, now time.Time) (*Certificate, error) {
	var key crypto.Signer
	var err error
	if bits == 0 {
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	} else {
		key, err = rsa.GenerateKey(rand.Reader, bits)
	}
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 63))
	if err != nil {
		return nil, err
	}
	// Like SSLIdentity::Create, the validity is in whole seconds from the
	// second now is in.
	start := now.Truncate(time.Second)
	end := start.Add(lifetime.Truncate(time.Second))
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "WebRTC"},
		Issuer:       pkix.Name{CommonName: "WebRTC"},
		NotBefore:    start.Add(-24 * time.Hour),
		NotAfter:     end,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return nil, err
	}
	return &Certificate{Key: key, DER: der, Expires: end}, nil
}

// Fingerprint is the certificate's SHA-256 fingerprint.
func (c *Certificate) Fingerprint() *Fingerprint {
	d := sha256.Sum256(c.DER)
	return &Fingerprint{"sha-256", d[:]}
}

package webrtc

import "crypto/rand"

const base64Table = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

// RandomString is CreateRandomString: len characters of the base64
// alphabet.
func RandomString(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	for i := range b {
		b[i] = base64Table[b[i]%64]
	}
	return string(b)
}

// UUID is CreateRandomUuid, a version 4 UUID.
func UUID() string {
	const hex = "0123456789abcdef"
	b := make([]byte, 31)
	rand.Read(b)
	out := make([]byte, 0, 36)
	for i := range 8 {
		out = append(out, hex[b[i]%16])
	}
	out = append(out, '-')
	for i := 8; i < 12; i++ {
		out = append(out, hex[b[i]%16])
	}
	out = append(out, '-', '4')
	for i := 12; i < 15; i++ {
		out = append(out, hex[b[i]%16])
	}
	out = append(out, '-', "89ab"[b[15]%4])
	for i := 16; i < 19; i++ {
		out = append(out, hex[b[i]%16])
	}
	out = append(out, '-')
	for i := 19; i < 31; i++ {
		out = append(out, hex[b[i]%16])
	}
	return string(out)
}

// RandomUint64 is a uniformly random 64-bit number.
func RandomUint64() uint64 {
	var b [8]byte
	rand.Read(b[:])
	var n uint64
	for _, x := range b {
		n = n<<8 | uint64(x)
	}
	return n
}

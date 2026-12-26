package imgdec

import (
	"bytes"
	"compress/lzw"
	"math/rand/v2"
	"testing"
)

// lzwRef is lzwDecode's reference: the prefix-chain table, a code's string
// written back to front.
func lzwRef(data []byte, lit int, out []byte) error {
	var prefix [4096]uint16
	var suffix, first [4096]uint8
	var length [4096]uint16
	clear, eoi := 1<<lit, 1<<lit+1
	for i := range clear {
		suffix[i], first[i], length[i] = uint8(i), uint8(i), 1
	}
	width := uint(lit + 1)
	next := eoi + 1
	prev := -1
	var bits uint32
	var nb uint
	pos, op := 0, 0
	for op < len(out) {
		for nb < width {
			if pos >= len(data) {
				return errTooLittle
			}
			bits |= uint32(data[pos]) << nb
			pos++
			nb += 8
		}
		code := int(bits & (1<<width - 1))
		bits >>= width
		nb -= width
		switch {
		case code == clear:
			width, next, prev = uint(lit+1), eoi+1, -1
			continue
		case code == eoi:
			return errTooLittle
		case prev < 0:
			if code >= clear {
				return errLZW
			}
			out[op] = byte(code)
			op++
			prev = code
			continue
		case code > next || code == next && next == 4096:
			return errLZW
		}
		if next < 4096 {
			fb := first[code]
			if code == next {
				fb = first[prev]
			}
			prefix[next], suffix[next] = uint16(prev), fb
			first[next], length[next] = first[prev], length[prev]+1
			next++
			if next == 1<<width && width < 12 {
				width++
			}
		}
		n := int(length[code])
		c := code
		for n > len(out)-op {
			c = int(prefix[c])
			n--
		}
		for i := op + n - 1; i > op; i-- {
			out[i] = suffix[c]
			c = int(prefix[c])
		}
		out[op] = suffix[c]
		op += int(length[code])
		prev = code
	}
	return nil
}

// checkLZW decodes data into n bytes with lzwDecode and lzwRef: both fail,
// or both fill the output alike.
func checkLZW(t *testing.T, data []byte, lit, n int) {
	t.Helper()
	out, scratch, done := newArenas(t, 1<<24)
	defer done()
	d := &dst{out: out, scratch: scratch}
	got := d.bytes(n, lzwSlack)
	gerr := lzwDecode(d, data, lit, got)
	want := make([]byte, n)
	werr := lzwRef(data, lit, want)
	if (gerr == nil) != (werr == nil) {
		t.Fatalf("lit %d, %d bytes from %x: error %v, want %v", lit, n, data, gerr, werr)
	}
	if gerr == nil && !bytes.Equal(got, want) {
		t.Fatalf("lit %d, %d bytes from %x: output differs", lit, n, data)
	}
}

func lzwStream(t *testing.T, src []byte, lit int) []byte {
	var b bytes.Buffer
	w := lzw.NewWriter(&b, lzw.LSB, lit)
	if _, err := w.Write(src); err != nil {
		t.Fatal(err)
	}
	w.Close()
	return b.Bytes()
}

// TestLZW decodes what compress/lzw writes, whole, cut short, with too
// little room and with flipped bits.
func TestLZW(t *testing.T) {
	r := rand.New(rand.NewPCG(31, 32))
	for _, lit := range []int{2, 3, 4, 7, 8} {
		for _, n := range []int{0, 1, 2, 3, 9, 100, 5000, 70000} {
			src := make([]byte, n)
			for i := range src {
				switch {
				case i%3000 < 1000:
					src[i] = byte(r.IntN(1 << lit))
				case i%3000 < 2000:
					src[i] = byte(i / 7 % (1 << lit))
				default:
					src[i] = byte(i % 3 % (1 << lit))
				}
			}
			z := lzwStream(t, src, lit)
			for _, m := range []int{n, n / 2, n + 1} {
				checkLZW(t, z, lit, m)
			}
			checkLZW(t, z[:len(z)/2], lit, n)
			for range 20 {
				c := bytes.Clone(z)
				if len(c) > 0 {
					c[r.IntN(len(c))] ^= 1 << r.IntN(8)
				}
				checkLZW(t, c, lit, n)
			}
		}
	}
}

func FuzzLZW(f *testing.F) {
	f.Add([]byte{0x84, 0x1d, 0x81, 0x7a, 0x50, 0x00}, uint8(2), uint16(10))
	f.Add(bytes.Repeat([]byte{0x55, 0xa3, 0x0f}, 200), uint8(8), uint16(3000))
	f.Fuzz(func(t *testing.T, data []byte, lit uint8, n uint16) {
		checkLZW(t, data, 2+int(lit%7), int(n))
	})
}

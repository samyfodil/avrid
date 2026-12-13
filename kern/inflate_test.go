package kern

import (
	"bytes"
	"math/rand/v2"
	"testing"
	"unsafe"
)

// randInflateTable fills t with entries in package inflate's format: codes
// of up to 15 bits, as DEFLATE's are, for symbols from sym, with root
// entries of 1 to maxLen bits and links in about one in 16 of them, to
// subtables past the root. With stops, a few codes are bad and a few links
// run past t's end.
func randInflateTable(r *rand.Rand, t []uint32, root, maxLen int, stops bool, sym func() uint32) {
	lo, hi := 1<<root, len(t)-1<<(15-root)
	if stops {
		hi = len(t) + 64
	}
	for i := range t {
		switch {
		case stops && r.IntN(128) == 0:
			t[i] = InflateBad
		case i < lo && r.IntN(16) == 0:
			t[i] = uint32(lo+r.IntN(hi-lo))<<16 | uint32(r.IntN(16-root))<<5 | InflateLink | uint32(root)
		case i < lo:
			t[i] = sym()<<16 | uint32(1+r.IntN(min(maxLen, root)))
		default:
			t[i] = sym()<<16 | uint32(1+r.IntN(15-root))
		}
	}
}

// randInflateTables makes a literal/length and a distance table. Without
// stops, they have no end-of-block or invalid codes.
func randInflateTables(r *rand.Rand, lit, dist []uint32, stops bool) {
	randInflateTable(r, lit, InflateLitRoot, 15, stops, func() uint32 {
		switch k := r.IntN(64); {
		case stops && k == 0:
			return 256
		case stops && k == 1:
			return 286 + uint32(r.IntN(30))
		case k < 40:
			return uint32(r.IntN(256))
		}
		return 257 + uint32(r.IntN(29))
	})
	randInflateTable(r, dist, InflateDistRoot, 15, stops, func() uint32 {
		if stops && r.IntN(64) == 0 {
			return 30 + uint32(r.IntN(2))
		}
		return uint32(r.IntN(30))
	})
}

func guardedWords(t *testing.T, n int, front bool) []uint32 {
	b := guarded(t, 4*n)
	if front {
		b = guardedFront(t, 4*n)
	}
	return unsafe.Slice((*uint32)(unsafe.Pointer(unsafe.SliceData(b))), n)
}

func guardedBytes(t *testing.T, r *rand.Rand, n int, front bool) []byte {
	b := guarded(t, n)
	if front {
		b = guardedFront(t, n)
	}
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

// checkInflateCodes decodes random input with random tables from out[op:],
// with the kernel through InflateCodes, or directly up to a random end, and
// with the reference.
func checkInflateCodes(t *testing.T, r *rand.Rand, inLen, op, outLen int, stops, direct bool) {
	t.Helper()
	front := r.IntN(2) == 0
	lit := guardedWords(t, 1<<InflateLitRoot+1024, front)
	dist := guardedWords(t, 1<<InflateDistRoot+512, front)
	randInflateTables(r, lit, dist, stops)
	in := guardedBytes(t, r, inLen, front)
	out := guardedBytes(t, r, outLen, front)
	want := bytes.Clone(out)
	nb := uint(r.IntN(64))
	s := InflateState{Bits: r.Uint64() & (1<<nb - 1), NB: nb, Pos: r.IntN(min(inLen, 16) + 1), Op: op}
	ws, gs := s, s
	var wr, gr int
	if end := len(out) - inflateRoom; direct && s.Op <= end && s.Pos <= len(in)-8 {
		end = s.Op + r.IntN(end-s.Op+1)
		wr = inflateCodesRef(&ws, in, want, lit, dist, end)
		gr = inflateKernel(&gs, in, out, lit, dist, end)
	} else {
		wr = inflateCodesRef(&ws, in, want, lit, dist, len(out)-inflateRoom)
		gr = InflateCodes(&gs, in, out, lit, dist)
	}
	if gr != wr {
		t.Fatalf("in %d, out %d from %v: result %d, want %d", inLen, outLen, s, gr, wr)
	}
	if wr == InflateCorrupt {
		return
	}
	if gs != ws {
		t.Fatalf("in %d, out %d from %v: state %v, want %v", inLen, outLen, s, gs, ws)
	}
	if !bytes.Equal(out[:gs.Op], want[:ws.Op]) {
		t.Fatalf("in %d, out %d from %v: output differs", inLen, outLen, s)
	}
}

func TestInflateCodes(t *testing.T) {
	for _, bmi2 := range []bool{false, true} {
		withInflateBMI2(bmi2, func() {
			r := rand.New(rand.NewPCG(1, 2))
			for n := range 71 {
				op := 32768 + r.IntN(100)
				checkInflateCodes(t, r, n, op, op+inflateRoom+r.IntN(400), n%2 == 0, n%3 == 0)
				checkInflateCodes(t, r, 8+r.IntN(200), op, op+inflateRoom-3+n, n%2 == 0, n%3 == 0)
			}
			for i := range 300 {
				op := r.IntN(40000)
				checkInflateCodes(t, r, r.IntN(5000), op, op+r.IntN(70000), i%2 == 0, i%3 == 0)
			}
			checkInflateCodes(t, r, 1<<17, 32768, 32768+1<<20, false, false)
			checkInflateCodes(t, r, 1<<17, 40000, 40000+1<<20, false, true)
		})
	}
}

func FuzzInflateCodes(f *testing.F) {
	f.Add(uint64(1), uint16(100), uint16(40000), uint16(600), false, false)
	f.Add(uint64(2), uint16(3000), uint16(33000), uint16(30000), true, false)
	f.Add(uint64(3), uint16(9), uint16(5), uint16(280), true, true)
	f.Fuzz(func(t *testing.T, seed uint64, inLen, op, room uint16, stops, direct bool) {
		for _, bmi2 := range []bool{false, true} {
			withInflateBMI2(bmi2, func() {
				r := rand.New(rand.NewPCG(seed, 0))
				checkInflateCodes(t, r, int(inLen), int(op), int(op)+int(room), stops, direct)
			})
		}
	})
}

// benchInflate decodes 1 MB from random input with tables of mostly short
// codes, literals and short matches.
func benchInflate(b *testing.B, decode func(*InflateState, []byte, []byte, []uint32, []uint32) int) {
	r := rand.New(rand.NewPCG(3, 4))
	lit := make([]uint32, 1<<InflateLitRoot+1024)
	dist := make([]uint32, 1<<InflateDistRoot+512)
	randInflateTable(r, lit, InflateLitRoot, 9, false, func() uint32 {
		if r.IntN(8) < 6 {
			return uint32(r.IntN(256))
		}
		return 257 + uint32(r.IntN(10))
	})
	randInflateTable(r, dist, InflateDistRoot, 9, false, func() uint32 { return uint32(r.IntN(16)) })
	in := make([]byte, 1<<20)
	for i := range in {
		in[i] = byte(r.Uint32())
	}
	out := make([]byte, 1<<20+512)
	s := InflateState{Op: 256}
	decode(&s, in, out, lit, dist)
	b.SetBytes(int64(s.Op - 256))
	for b.Loop() {
		s = InflateState{Op: 256}
		decode(&s, in, out, lit, dist)
	}
}

func BenchmarkInflateCodes(b *testing.B) { benchInflate(b, InflateCodes) }

func BenchmarkInflateCodesRef(b *testing.B) {
	benchInflate(b, func(s *InflateState, in, out []byte, lit, dist []uint32) int {
		return inflateCodesRef(s, in, out, lit, dist, len(out)-inflateRoom)
	})
}

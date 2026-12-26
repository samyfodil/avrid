package kern

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// randInflateTables fills lit and dist with entries in package inflate's
// format, within DEFLATE's limits: literals, pairs, lengths and distances
// with their extra bits, and links in about one in 16 root entries to
// subtables past the root. With stops, a few entries end the block or are
// codes that do not exist, and a few distances reach before the output.
func randInflateTables(r *rand.Rand, lit *[InflateLitSize]uint32, dist *[InflateDistSize]uint32, stops bool) {
	entry := func(cw uint32, sub bool, litTab bool) uint32 {
		k := r.IntN(64)
		switch {
		case stops && k == 0:
			return InflateEOB | cw<<8 | cw
		case stops && k == 1:
			return InflateExc
		case !litTab:
			x := uint32(r.IntN(14))
			return uint32(1+r.IntN(32768))<<16 | cw<<8 | (cw + x)
		case k < 40 && !sub && cw < InflateLitRoot && r.IntN(3) == 0:
			n2 := 1 + uint32(r.IntN(int(InflateLitRoot-cw)))
			return uint32(r.IntN(1<<16))<<16 | InflateLit | InflatePair | cw<<8 | (cw + n2)
		case k < 40:
			return uint32(r.IntN(256))<<16 | InflateLit | cw<<8 | cw
		}
		// DEFLATE's lengths: 3 to 258, bases to 227 with 5 extra bits.
		x := uint32(r.IntN(6))
		return uint32(3+r.IntN(225))<<16 | cw<<8 | (cw + x)
	}
	fill := func(t []uint32, root uint32, maxSub int, litTab bool) {
		lo := 1 << root
		for i := range lo {
			if r.IntN(16) == 0 {
				w := uint32(1 + r.IntN(maxSub))
				off := uint32(lo + r.IntN(len(t)-lo-(1<<w)+1))
				t[i] = off<<16 | w<<8 | InflateExc | InflateLink | root
				continue
			}
			t[i] = entry(1+uint32(r.IntN(int(root))), false, litTab)
		}
		for i := lo; i < len(t); i++ {
			t[i] = entry(1+uint32(r.IntN(maxSub)), true, litTab)
		}
	}
	fill(lit[:], InflateLitRoot, 4, true)
	fill(dist[:], InflateDistRoot, 7, false)
}

// checkInflate decodes random input with random tables from out[op:],
// with InflateFast and with the reference, and compares results, states
// and output.
func checkInflate(t *testing.T, r *rand.Rand, inLen, op, outLen int, stops bool) {
	t.Helper()
	var lit [InflateLitSize]uint32
	var dist [InflateDistSize]uint32
	randInflateTables(r, &lit, &dist, stops)
	front := r.IntN(2) == 0
	in := guardedBytes(t, r, inLen, front)
	out := guardedBytes(t, r, outLen, front)
	if !stops {
		// Distances stay within the output already there.
		for i := range dist {
			if dist[i]&InflateExc == 0 {
				dist[i] = uint32(1+int(dist[i]>>16)%max(op, 1))<<16 | dist[i]&0xffff
			}
		}
	}
	want := bytes.Clone(out)
	nb := uint(r.IntN(64))
	s := InflateState{Bits: r.Uint64() & (1<<nb - 1), NB: nb, Pos: r.IntN(min(inLen, 16) + 1), Op: op}
	ws, gs := s, s
	wr := inflateFastRef(&ws, in, want, &lit, &dist, len(out)-InflateRoom)
	gr := InflateFast(&gs, in, out, &lit, &dist)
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

func TestInflateFast(t *testing.T) {
	withInflateAsm(func() {
		r := rand.New(rand.NewPCG(1, 2))
		for n := range 71 {
			op := 32768 + r.IntN(100)
			checkInflate(t, r, n, op, op+InflateRoom+r.IntN(400), n%2 == 0)
			checkInflate(t, r, 8+r.IntN(200), op, op+InflateRoom-3+n, n%3 == 0)
		}
		for i := range 300 {
			op := r.IntN(40000)
			checkInflate(t, r, r.IntN(5000), op, op+r.IntN(70000), i%2 == 0)
		}
		checkInflate(t, r, 1<<17, 32768, 32768+1<<20, false)
		checkInflate(t, r, 1<<17, 40000, 40000+1<<20, false)
	})
}

func FuzzInflateFast(f *testing.F) {
	f.Add(uint64(1), uint16(100), uint16(40000), uint16(600), false)
	f.Add(uint64(2), uint16(3000), uint16(33000), uint16(30000), true)
	f.Add(uint64(3), uint16(9), uint16(5), uint16(280), true)
	f.Fuzz(func(t *testing.T, seed uint64, inLen, op, room uint16, stops bool) {
		withInflateAsm(func() {
			r := rand.New(rand.NewPCG(seed, 0))
			checkInflate(t, r, int(inLen), int(op), int(op)+int(room), stops)
		})
	})
}

// benchInflate decodes 1 MB from random input with tables of mostly short
// codes: literals, and short matches from close by.
func BenchmarkInflateFast(b *testing.B) {
	r := rand.New(rand.NewPCG(3, 4))
	var lit [InflateLitSize]uint32
	var dist [InflateDistSize]uint32
	randInflateTables(r, &lit, &dist, false)
	for i := range dist {
		if dist[i]&InflateExc == 0 {
			dist[i] = uint32(1+int(dist[i]>>16)%300)<<16 | dist[i]&0xffff
		}
	}
	in := make([]byte, 1<<20)
	for i := range in {
		in[i] = byte(r.Uint32())
	}
	out := make([]byte, 4<<20)
	s := InflateState{Op: 512}
	InflateFast(&s, in, out, &lit, &dist)
	b.SetBytes(int64(s.Op - 512))
	for b.Loop() {
		s = InflateState{Op: 512}
		InflateFast(&s, in, out, &lit, &dist)
	}
}

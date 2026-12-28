package vorbis

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"testing"

	"github.com/samyfodil/avrid/media"
)

// clip gives the headers and packets of a Vorbis clip of audio's tests.
func clip(t testing.TB, name string) ([]byte, [][]byte) {
	b, err := os.ReadFile("../audio/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	f, err := media.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	var pkts [][]byte
	for _, fr := range f.Frames {
		pkts = append(pkts, fr.Data)
	}
	return f.Tracks[0].Private, pkts
}

func decodeAll(t *testing.T, private []byte, pkts [][]byte) []float32 {
	d, err := NewDecoder(private)
	if err != nil {
		t.Fatal(err)
	}
	var out []float32
	for _, p := range pkts {
		planes, err := d.Decode(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range planes {
			out = append(out, c...)
		}
	}
	return out
}

// TestHeaders opens a decoder on headers in both of the forms
// avpriv_split_xiph_headers takes, and fails on broken ones as it does.
func TestHeaders(t *testing.T) {
	private, pkts := clip(t, "s22k_q2.ogg")
	h, ok := splitHeaders(private)
	if !ok {
		t.Fatal("split failed")
	}
	var sized []byte
	for _, x := range h {
		hdr := x.mem[:x.size/8]
		sized = binary.BigEndian.AppendUint16(sized, uint16(len(hdr)))
		sized = append(sized, hdr...)
	}
	want := decodeAll(t, private, pkts)
	got := decodeAll(t, sized, pkts)
	if len(want) == 0 || !bytes.Equal(floatBytes(got), floatBytes(want)) {
		t.Error("headers with 16-bit lengths decode differently")
	}
	for _, p := range [][]byte{
		nil,
		{2},
		{3, 30, 1, 0},
		private[:3+private[1]],
		{2, 0xff, 0xff, 1},
		sized[:len(sized)-1],
		append([]byte{0, 30}, make([]byte, 30)...),
	} {
		if _, err := NewDecoder(p); err == nil {
			t.Errorf("headers % x... opened", p[:min(len(p), 8)])
		}
	}
	if d, err := NewDecoder(private); err == nil {
		if _, err := d.Decode(pkts[0][:0]); err == nil {
			t.Error("empty packet decoded")
		}
	}
}

func floatBytes(f []float32) []byte {
	b := make([]byte, 0, 4*len(f))
	for _, v := range f {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
	}
	return b
}

// TestInBandHeaders sends the headers again among the packets, the
// identification header with another rate: the decoder starts over with
// it, as vorbis_decode_frame does, but skips no first frame again.
func TestInBandHeaders(t *testing.T) {
	private, pkts := clip(t, "s22k_q2.ogg")
	want := floatBytes(decodeAll(t, private, pkts))
	h, _ := splitHeaders(private)
	id := bytes.Clone(h[0].mem[:h[0].size/8])
	binary.LittleEndian.PutUint32(id[12:], 32000)
	d, err := NewDecoder(private)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pkts[:5] {
		if _, err := d.Decode(p); err != nil {
			t.Fatal(err)
		}
	}
	for i, p := range [][]byte{id, h[1].mem[:h[1].size/8], h[2].mem[:h[2].size/8]} {
		if planes, err := d.Decode(p); err != nil || planes != nil {
			t.Fatalf("header %d: %v", i, err)
		}
	}
	if d.Rate() != 32000 {
		t.Errorf("rate %d after the header, want 32000", d.Rate())
	}
	var got []float32
	first := 0
	for i, p := range pkts {
		planes, err := d.Decode(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range planes {
			got = append(got, c...)
		}
		if i == 0 {
			first = len(got)
		}
	}
	if first == 0 || !bytes.Equal(floatBytes(got[first:]), want) {
		t.Error("decoding after headers in the stream differs")
	}
}

// TestReset decodes a clip again after Reset, as from its start.
func TestReset(t *testing.T) {
	private, pkts := clip(t, "s44k_q4.ogg")
	d, err := NewDecoder(private)
	if err != nil {
		t.Fatal(err)
	}
	run := func(pkts [][]byte) []byte {
		var out []float32
		for _, p := range pkts {
			planes, err := d.Decode(p)
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range planes {
				out = append(out, c...)
			}
		}
		return floatBytes(out)
	}
	first := run(pkts)
	run(pkts[:7])
	d.Reset()
	if !bytes.Equal(run(pkts), first) {
		t.Error("decoding after Reset differs")
	}
}

// TestAllocs checks that decoding packets allocates nothing.
func TestAllocs(t *testing.T) {
	for _, name := range []string{"s44k_q4.ogg", "c6_48k_q8.webm"} {
		private, pkts := clip(t, name)
		d, err := NewDecoder(private)
		if err != nil {
			t.Fatal(err)
		}
		n := testing.AllocsPerRun(5, func() {
			d.Reset()
			for _, p := range pkts {
				if _, err := d.Decode(p); err != nil {
					t.Fatal(err)
				}
			}
		})
		if n != 0 {
			t.Errorf("%s: %v allocations a run", name, n)
		}
	}
}

// TestHostile decodes clips with headers and packets cut short and with
// bytes changed, without Decode's recovery so that a panic fails.
func TestHostile(t *testing.T) {
	for _, name := range []string{"s16k_q1.webm", "c3_32k_q3.ogg", "m11k_q0.ogg"} {
		private, pkts := clip(t, name)
		x := uint32(len(name))
		rnd := func() uint32 {
			x = x*1103515245 + 12345
			return x >> 8
		}
		for n := 0; n < len(private); n += 1 + n/32 {
			newDecoder(private[:n])
		}
		for range 300 {
			p := bytes.Clone(private)
			for range 4 {
				p[int(rnd())%len(p)] = byte(rnd())
			}
			d, err := newDecoder(p)
			if err != nil {
				continue
			}
			for _, pkt := range pkts[:8] {
				d.decode(pkt)
			}
		}
		d, err := newDecoder(private)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 2000 {
			pkt := bytes.Clone(pkts[i%len(pkts)])
			switch i % 3 {
			case 0:
				pkt = pkt[:int(rnd())%(len(pkt)+1)]
			case 1:
				for range 1 + i%5 {
					pkt[int(rnd())%len(pkt)] ^= byte(1 << (rnd() % 8))
				}
			case 2:
				pkt[int(rnd())%len(pkt)] = byte(rnd())
			}
			d.decode(pkt)
		}
	}
}

// FuzzDecode feeds headers and then packets, each prefixed by its
// 16-bit length, to a decoder, without its recovery so that a panic
// fails.
func FuzzDecode(f *testing.F) {
	for _, name := range []string{"s16k_q1.webm", "c3_32k_q3.ogg", "m8k_qm1.ogg"} {
		private, pkts := clip(f, name)
		seed := binary.LittleEndian.AppendUint16(nil, uint16(len(private)))
		seed = append(seed, private...)
		for _, p := range pkts[:6] {
			seed = binary.LittleEndian.AppendUint16(seed, uint16(len(p)))
			seed = append(seed, p...)
		}
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		next := func() []byte {
			if len(b) < 2 {
				return nil
			}
			n := min(int(binary.LittleEndian.Uint16(b)), len(b)-2)
			p := b[2 : 2+n]
			b = b[2+n:]
			return p
		}
		d, err := newDecoder(next())
		if err != nil {
			return
		}
		for len(b) >= 2 {
			d.decode(next())
		}
	})
}

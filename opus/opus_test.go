package opus

import (
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/samyfodil/avrid/media"
)

// openClip opens a test clip's first track as libopus_decode_init
// does.
func openClip(t testing.TB, name string) (*media.File, *Decoder) {
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	f, err := media.Open(b)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	tr := &f.Tracks[0]
	head := tr.Private
	if len(head) > 0 && head[0] == 0 {
		if head, err = OpusHead(head); err != nil {
			t.Fatal(err)
		}
	}
	d, err := NewDecoder(head, tr.Channels)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return f, d
}

// decodeFile decodes a clip as Chrome's AudioFileReader drives FFmpeg:
// packet by packet until one fails, trimmed as decode.c's
// discard_samples trims, into interleaved samples. conv takes the
// decoder and a packet and appends that packet's samples, from lo to hi,
// to the output.
func decodeFile(t testing.TB, name string, conv func(d *Decoder, pkt []byte, lo, hi int) (int, error)) int {
	f, d := openClip(t, name)
	skip, total := d.PreSkip(), 0
	for _, fr := range f.Frames {
		if fr.Track != 0 {
			continue
		}
		var pad uint32
		if fr.Trim {
			skip, pad = max(int(int32(fr.Skip)), 0), fr.Pad
		}
		n, err := conv(d, fr.Data, -1, -1)
		if err != nil {
			break
		}
		lo, hi := 0, n
		if skip > 0 {
			if hi <= skip {
				skip -= hi
				continue
			}
			lo, skip = skip, 0
		}
		if pad > 0 && pad <= uint32(hi-lo) {
			hi -= int(pad)
		}
		conv(d, nil, lo, hi)
		total += hi - lo
	}
	return total
}

func TestMatchesChrome(t *testing.T) {
	exp := readChromeExpectations(t)
	for name, e := range exp {
		t.Run(name, func(t *testing.T) {
			var planes [][]int16
			pcm := make([][]int16, e.channels)
			total := decodeFile(t, name, func(d *Decoder, pkt []byte, lo, hi int) (int, error) {
				if pkt != nil {
					p, err := d.Decode16(pkt)
					planes = p
					if err != nil || len(p) == 0 {
						return 0, err
					}
					return len(p[0]), nil
				}
				if len(planes) != e.channels {
					t.Fatalf("%d channels, want %d", len(planes), e.channels)
				}
				for c, p := range planes {
					pcm[c] = append(pcm[c], p[lo:hi]...)
				}
				return 0, nil
			})
			if total != e.frames {
				t.Fatalf("%d frames, want %d", total, e.frames)
			}
			for c := range pcm {
				for b, want := range e.hashes[c] {
					h := fnv.New32a()
					for _, v := range pcm[c][b*960 : min(e.frames, (b+1)*960)] {
						h.Write([]byte{byte(v), byte(uint16(v) >> 8)})
					}
					if got := fmt.Sprintf("%08x", h.Sum32()); got != want {
						t.Fatalf("channel %d: samples %d-%d differ", c, b*960, (b+1)*960)
					}
				}
			}
		})
	}
}

// TestFloatMatchesLibopus checks opus_multistream_decode_float, which
// Chrome plays Opus media with, against libopus 1.4's float build on
// this machine, through ffmpeg -request_sample_fmt flt.
func TestFloatMatchesLibopus(t *testing.T) {
	for _, c := range []struct {
		name   string
		noInv  bool
		frames int
		hash   uint32
	}{
		{"celt_s10lo.opus", false, 57600, 0x36b6e3e4},
		{"celt_s10lo.opus", true, 57600, 0x2cc8c056},
		{"mix_a24.opus", false, 96000, 0xfd0843b9},
		{"hyb_s10.opus", false, 96000, 0x74208099},
		{"mc6_f1.opus", false, 172800, 0x68b5cacc},
		{"bad_mix_a32_garbage.opus", false, 97296, 0x6df122a8},
		{"silk_wb20s.opus", false, 57600, 0x9473c08c},
	} {
		var planes [][]float32
		h := fnv.New32a()
		var b [4]byte
		n := 0
		decodeFile(t, c.name, func(d *Decoder, pkt []byte, lo, hi int) (int, error) {
			if pkt != nil {
				d.DisablePhaseInversion(c.noInv)
				p, err := d.DecodeFloat(pkt)
				planes = p
				if err != nil || len(p) == 0 {
					return 0, err
				}
				return len(p[0]), nil
			}
			for i := lo; i < hi; i++ {
				for _, p := range planes {
					binary.LittleEndian.PutUint32(b[:], math.Float32bits(p[i]))
					h.Write(b[:])
					n++
				}
			}
			return 0, nil
		})
		if n != c.frames || h.Sum32() != c.hash {
			t.Errorf("%s (no inversion %v): %d samples hashing to %08x, want %d and %08x", c.name, c.noInv, n, h.Sum32(), c.frames, c.hash)
		}
	}
}

func TestDecodeAllocs(t *testing.T) {
	for _, name := range []string{"mix_a24.opus", "mc6_f1.opus", "bad_celt_m5_lostlong.opus"} {
		f, d := openClip(t, name)
		var pkts [][]byte
		for _, fr := range f.Frames {
			pkts = append(pkts, fr.Data)
		}
		i := 0
		allocs := testing.AllocsPerRun(200, func() {
			d.Decode16(pkts[i%len(pkts)])
			d.DecodeFloat(pkts[(i+1)%len(pkts)])
			i++
		})
		if allocs != 0 {
			t.Errorf("%s: %v allocations a packet", name, allocs)
		}
	}
}

func TestOpusHead(t *testing.T) {
	dops := []byte{0, 2, 0x01, 0x38, 0, 0, 0xbb, 0x80, 0xff, 0xfe, 0}
	h, err := OpusHead(dops)
	if err != nil {
		t.Fatal(err)
	}
	want := "OpusHead\x01\x02\x38\x01\x80\xbb\x00\x00\xfe\xff\x00"
	if string(h) != want {
		t.Errorf("%q, want %q", h, want)
	}
	if _, err := OpusHead([]byte{1, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0}); err == nil {
		t.Error("version 1 accepted")
	}
	for _, c := range []struct {
		head     []byte
		channels int
		ok       bool
	}{
		{nil, 1, true},
		{nil, 6, true},
		{[]byte("OpusHead\x01\x03\x38\x01\x80\xbb\x00\x00\x00\x00\x00"), 3, false},
		{[]byte("OpusHead\x01\x02\x38\x01\x80\xbb\x00\x00\x00\x00\x01"), 2, false},
		{[]byte("OpusHead\x01\x02\x38\x01\x80\xbb\x00\x00\x00\x00\x01\x01\x01\x00\x01"), 2, true},
		{[]byte("OpusHead\x01\x02\x38\x01\x80\xbb\x00\x00\x00\x00\x01\x01\x01\x00\x02"), 2, false},
		{[]byte("OpusHead\x01\x02\x38\x01\x80\xbb\x00\x00\x00\x00\x01\x01\x02\x00\x01"), 2, false},
	} {
		d, err := NewDecoder(c.head, c.channels)
		if (err == nil) != c.ok {
			t.Errorf("%q, %d channels: error %v", c.head, c.channels, err)
		} else if c.head == nil && d.Channels() != min(c.channels, 2) {
			t.Errorf("no head, %d channels: decodes %d", c.channels, d.Channels())
		}
	}
}

// FuzzDecoder feeds arbitrary packets to mono, stereo and 5.1 decoders:
// none may panic, and each decode gives as many planes as channels, of
// at most 120 ms.
func FuzzDecoder(f *testing.F) {
	for _, name := range []string{"mix_a24.opus", "hyb_s10.opus", "mc6_f1.opus", "celt_m2_5.opus", "silk_wb20s.opus"} {
		fl, _ := openClip(f, name)
		for i, fr := range fl.Frames {
			if i%9 == 0 {
				f.Add(byte(i), fr.Data)
			}
		}
	}
	heads := [][]byte{
		[]byte("OpusHead\x01\x01\x38\x01\x80\xbb\x00\x00\x00\x00\x00"),
		[]byte("OpusHead\x01\x02\x38\x01\x80\xbb\x00\x00\x00\x00\x00"),
		[]byte("OpusHead\x01\x06\x38\x01\x80\xbb\x00\x00\x00\x00\x01\x04\x02\x00\x04\x01\x02\x03\x05"),
	}
	var decs []*Decoder
	for _, h := range heads {
		d, err := NewDecoder(h, 0)
		if err != nil {
			f.Fatal(err)
		}
		decs = append(decs, d)
	}
	f.Fuzz(func(t *testing.T, sel byte, pkt []byte) {
		d := decs[int(sel)%len(decs)]
		if sel&0x80 != 0 {
			d.Reset()
		}
		for range 2 {
			p, err := d.Decode16(pkt)
			if err == nil && (len(p) != d.Channels() || len(p[0]) > maxFrame) {
				t.Fatalf("%d planes of %d", len(p), len(p[0]))
			}
			q, err := d.DecodeFloat(pkt)
			if err == nil && (len(q) != d.Channels() || len(q[0]) > maxFrame) {
				t.Fatalf("%d planes of %d", len(q), len(q[0]))
			}
		}
	})
}

func BenchmarkDecode(b *testing.B) {
	for _, name := range []string{"celt_s20.opus", "hyb_s10.opus", "silk_wb20.opus", "mc6_f1.opus"} {
		b.Run(name, func(b *testing.B) {
			f, d := openClip(b, name)
			var pkts [][]byte
			samples := 0
			for _, fr := range f.Frames {
				pkts = append(pkts, fr.Data)
				p, err := d.Decode16(fr.Data)
				if err == nil && len(p) > 0 {
					samples += len(p[0])
				}
			}
			b.ResetTimer()
			for range b.N {
				for _, p := range pkts {
					d.Decode16(p)
				}
			}
			b.ReportMetric(float64(samples)/48000*float64(b.N)/b.Elapsed().Seconds(), "x-realtime")
		})
	}
}

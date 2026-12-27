package h265

import (
	"encoding/binary"
	"testing"
)

// FuzzDecode decodes access units of a stream configured with the test
// clip's parameter sets: the decoder must not panic, must keep its
// pictures within its slots, and must ask the accelerator only for what
// it can decode. A fuzzed input is the access units, each after its
// length in two bytes.
func FuzzDecode(f *testing.F) {
	clip := openClip(f, "testdata/gop.mp4")
	hvcC := clip.Tracks[0].Private
	var seed []byte
	for i, fr := range clip.Frames {
		if len(fr.Data) > 0xffff {
			continue
		}
		seed = binary.BigEndian.AppendUint16(seed, uint16(len(fr.Data)))
		seed = append(seed, fr.Data...)
		if i == 9 || i == len(clip.Frames)-1 {
			f.Add(seed)
			seed = nil
		}
	}
	f.Add([]byte{0, 4, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		d := &Decoder{Accel: &fuzzAccel{t: t}}
		if err := d.Configure(hvcC); err != nil {
			t.Fatal(err)
		}
		for i := 0; len(data) >= 2; i++ {
			n := min(int(binary.BigEndian.Uint16(data)), len(data)-2)
			au := data[2 : 2+n]
			data = data[2+n:]
			if i%7 == 6 {
				d.Reset()
			}
			if d.Decode(au, int64(i)) != nil {
				d.Reset()
			}
			checkFrames(t, d)
		}
		d.Flush()
		checkFrames(t, d)
	})
}

func checkFrames(t *testing.T, d *Decoder) {
	if len(d.dpb) > 16 || d.Frames() > MaxSlots {
		t.Fatalf("%d pictures held, %d given", len(d.dpb), d.Frames())
	}
	for i := range d.Frames() {
		fr := d.Frame(i)
		if fr.Slot < 0 || fr.Slot >= MaxSlots || fr.W <= 0 || fr.H <= 0 || fr.X < 0 || fr.Y < 0 {
			t.Fatalf("frame %+v", fr)
		}
	}
}

// fuzzAccel checks the pictures and lists a decoder hands it, failing a
// picture now and then as hardware may.
type fuzzAccel struct {
	t *testing.T
	n int
}

func (a *fuzzAccel) StartFrame(p *PictureParams) error {
	if p.Cur.Slot < 0 || p.Cur.Slot >= MaxSlots || len(p.Refs) > 16 {
		a.t.Fatalf("slot %d, %d references", p.Cur.Slot, len(p.Refs))
	}
	if a.n++; a.n%13 == 0 {
		return ErrStream
	}
	return nil
}

func (a *fuzzAccel) Slice(p *PictureParams, s *SliceParams) error {
	for l := range 2 {
		if s.Header.NumRefIdxActive[l] > 16 {
			a.t.Fatalf("%d references in list %d", s.Header.NumRefIdxActive[l], l)
		}
		for i := range s.Header.NumRefIdxActive[l] {
			if r := s.RefPicList[l][i]; r < -1 || r >= len(p.Refs) {
				a.t.Fatalf("list %d entry %d is %d of %d references", l, i, r, len(p.Refs))
			}
		}
	}
	if s.Header.HeaderBytes > len(s.NAL) || s.Header.HeaderBytes < 2 {
		a.t.Fatalf("slice header of %d bytes in %d", s.Header.HeaderBytes, len(s.NAL))
	}
	return nil
}

func (a *fuzzAccel) EndFrame() error { return nil }

// FuzzParamSets parses parameter sets, SEI messages and decoder
// configuration records.
func FuzzParamSets(f *testing.F) {
	clip := openClip(f, "testdata/gop.mp4")
	_, units, _ := parseHvcC(clip.Tracks[0].Private)
	for _, u := range units {
		f.Add(u[2:])
	}
	f.Add(clip.Tracks[0].Private)
	f.Fuzz(func(t *testing.T, b []byte) {
		if s, err := parseSPS(b); err == nil {
			if s.MaxDpbSize > 16 || s.PicWidthInCtbs <= 0 || s.NumShortTermRefPicSets > 64 {
				t.Fatalf("sps %+v", s)
			}
			for i := range s.NumShortTermRefPicSets {
				if r := s.StRPS[i]; r.NumNegative+r.NumPositive > 16 {
					t.Fatalf("rps %d: %+v", i, r)
				}
			}
			if p, err := parsePPS(b); err == nil {
				checkPPS(p, s)
			}
		}
		parsePPS(b)
		var hdr HDR
		parseSEI(b, &hdr)
		parseHvcC(b)
	})
}

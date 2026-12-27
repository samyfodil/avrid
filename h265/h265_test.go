package h265

import (
	"os"
	"slices"
	"testing"

	"github.com/samyfodil/avrid/media"
)

// checkAccel is an accelerator that checks what a decoder asks of it: a
// picture's slot is none of its references', and a reference list names
// only references.
type checkAccel struct {
	t       testing.TB
	started bool
	slices  int
	pocs    []int32 // of the pictures started
}

func (a *checkAccel) StartFrame(p *PictureParams) error {
	if a.started {
		a.t.Errorf("StartFrame without EndFrame")
	}
	if p.Cur.Slot < 0 || p.Cur.Slot >= MaxSlots || len(p.Refs) > 15 {
		a.t.Fatalf("slot %d, %d references", p.Cur.Slot, len(p.Refs))
	}
	for _, r := range p.Refs {
		if r.Slot == p.Cur.Slot || r.Slot < 0 || r.Slot >= MaxSlots {
			a.t.Fatalf("reference slot %d, picture's %d", r.Slot, p.Cur.Slot)
		}
	}
	a.started, a.slices = true, 0
	a.pocs = append(a.pocs, p.Cur.POC)
	return nil
}

func (a *checkAccel) Slice(p *PictureParams, s *SliceParams) error {
	if !a.started {
		a.t.Fatalf("Slice outside a picture")
	}
	for l := range 2 {
		for i := range s.Header.NumRefIdxActive[l] {
			if r := s.RefPicList[l][i]; r < -1 || r >= len(p.Refs) {
				a.t.Fatalf("list %d entry %d is %d of %d references", l, i, r, len(p.Refs))
			}
		}
	}
	if s.Header.HeaderBytes > len(s.NAL) {
		a.t.Fatalf("slice header of %d bytes in %d", s.Header.HeaderBytes, len(s.NAL))
	}
	a.slices++
	return nil
}

func (a *checkAccel) EndFrame() error {
	if !a.started || a.slices == 0 {
		a.t.Fatalf("EndFrame of a picture of %d slices", a.slices)
	}
	a.started = false
	return nil
}

func openClip(t testing.TB, path string) *media.File {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := media.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// decodeFrom decodes f's frames from frame k and gives the tags of the
// pictures in the order the decoder gave them.
func decodeFrom(t testing.TB, d *Decoder, f *media.File, k int) []int64 {
	var out []int64
	take := func() {
		for i := range d.Frames() {
			fr := d.Frame(i)
			if fr.W <= 0 || fr.H <= 0 || fr.X+fr.W > 4096 {
				t.Fatalf("frame %+v", fr)
			}
			out = append(out, fr.Tag)
		}
	}
	for i := k; i < len(f.Frames); i++ {
		if err := d.Decode(f.Frames[i].Data, int64(i)); err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		take()
	}
	if err := d.Flush(); err != nil {
		t.Fatal(err)
	}
	take()
	return out
}

// shownFrom is the tags of f's frames from frame k in the order they
// show.
func shownFrom(f *media.File, k int) []int64 {
	var tags []int64
	for i := k; i < len(f.Frames); i++ {
		tags = append(tags, int64(i))
	}
	slices.SortStableFunc(tags, func(a, b int64) int { return int(f.Frames[a].PTS - f.Frames[b].PTS) })
	return tags
}

// TestOrder decodes clips and checks the decoder gives every picture once
// in the order they show.
func TestOrder(t *testing.T) {
	for _, clip := range []string{"testdata/gop.mp4", "../host/testdata/hevc.mp4", "../host/testdata/hevc10.mp4"} {
		f := openClip(t, clip)
		d := &Decoder{Accel: &checkAccel{t: t}}
		if err := d.Configure(f.Tracks[0].Private); err != nil {
			t.Fatal(err)
		}
		if got, want := decodeFrom(t, d, f, 0), shownFrom(f, 0); !slices.Equal(got, want) {
			t.Errorf("%s: gave %v, want %v", clip, got, want)
		}
	}
}

// TestSeekCRA starts decoding an open GOP at each of its CRA pictures, as
// after a seek, and checks the decoder gives every picture from the CRA
// on but its leading RASL pictures, which it does not decode, as
// H265Decoder drops them when NoRaslOutputFlag is set.
func TestSeekCRA(t *testing.T) {
	f := openClip(t, "testdata/gop.mp4")
	acc := &checkAccel{t: t}
	d := &Decoder{Accel: acc}
	if err := d.Configure(f.Tracks[0].Private); err != nil {
		t.Fatal(err)
	}
	cras := 0
	for k := 1; k < len(f.Frames); k++ {
		if !f.Frames[k].Key {
			continue
		}
		cras++
		d.Reset()
		acc.pocs = acc.pocs[:0]
		got := decodeFrom(t, d, f, k)
		var want []int64
		for _, tag := range shownFrom(f, k) {
			if f.Frames[tag].PTS >= f.Frames[k].PTS {
				want = append(want, tag)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("from frame %d: gave %v, want %v", k, got, want)
		}
		if len(acc.pocs) != len(want) {
			t.Errorf("from frame %d: decoded %d pictures, gave %d", k, len(acc.pocs), len(want))
		}
	}
	if cras == 0 {
		t.Fatal("no CRA picture")
	}
}

// TestDefaultScaling checks Table 7-6's lists, in raster order, at their
// corners.
func TestDefaultScaling(t *testing.T) {
	l := defaultScaling()
	if l.List8x8[0][0] != 16 || l.List8x8[0][63] != 115 || l.List8x8[3][63] != 91 || l.List8x8[0][7] != 24 || l.List8x8[0][56] != 24 {
		t.Errorf("intra %v", l.List8x8[0])
	}
	if diag4x4[1] != 4 || diag4x4[2] != 1 || diag8x8[63] != 63 {
		t.Errorf("scan %v", diag4x4)
	}
}

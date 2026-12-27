package vp9

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// slotAccel records the frames a Decoder hands it, checking each decodes
// into a slot none of its references is in.
type slotAccel struct {
	t      *testing.T
	frames int
	sizes  [NumSlots][2]int
}

func (a *slotAccel) DecodeFrame(p *Picture) error {
	if p.Slot < 0 || p.Slot >= NumSlots || len(p.Data) <= p.HeaderSize+p.CompressedSize {
		a.t.Fatalf("frame in slot %d, %d bytes, headers %d+%d", p.Slot, len(p.Data), p.HeaderSize, p.CompressedSize)
	}
	for i, r := range p.Refs {
		if r == p.Slot {
			a.t.Fatalf("frame in slot %d, reference %d's", p.Slot, i)
		}
	}
	if !p.Key && !p.IntraOnly {
		for _, i := range p.RefIdx {
			r := p.Refs[i]
			if r < 0 || a.sizes[r] != [2]int{p.W, p.H} {
				a.t.Fatalf("inter frame %dx%d refers to slot %d, of %v", p.W, p.H, r, a.sizes[max(r, 0)])
			}
		}
	}
	a.sizes[p.Slot] = [2]int{p.W, p.H}
	a.frames++
	return nil
}

// TestAccelerator decodes the clips of testdata with an Accelerator and
// checks the decoder shows the frames software shows, in the slots the
// accelerator decoded them into.
func TestAccelerator(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.ivf")
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		name := strings.TrimSuffix(filepath.Base(path), ".ivf")
		var soft Decoder
		acc := &slotAccel{t: t}
		hw := Decoder{Accel: acc}
		for i, data := range ivfFrames(t, b) {
			serr, herr := soft.Decode(data, int64(i)), hw.Decode(data, int64(i))
			if serr != nil || herr != nil {
				if (serr == nil) != (herr == nil) {
					t.Errorf("%s: frame %d: software %v, accelerated %v", name, i, serr, herr)
				}
				break
			}
			if soft.Frames() != hw.Frames() {
				t.Fatalf("%s: frame %d: software shows %d, accelerated %d", name, i, soft.Frames(), hw.Frames())
			}
			if hw.Frames() == 0 {
				continue
			}
			s, h := soft.Frame(0), hw.Frame(0)
			if h.Y != nil || h.Tag != s.Tag || h.W != s.W || h.H != s.H || h.BitDepth != s.BitDepth || acc.sizes[h.Slot] != [2]int{h.W, h.H} {
				t.Fatalf("%s: frame %d: shows %+v, software %dx%d tag %d", name, i, h, s.W, s.H, s.Tag)
			}
		}
		if acc.frames == 0 {
			t.Errorf("%s: nothing decoded", name)
		}
	}
}

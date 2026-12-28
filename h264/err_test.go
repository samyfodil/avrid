package h264

import (
	"bytes"
	"os"
	"testing"

	"github.com/samyfodil/avrid/media"
)

// TestChromeErrors decodes the damaged clips of js/testdata/video's
// h264err.html and checks the sample each fails at, which the packet
// Chrome's error names follows by one frame thread; -1 is a clip that
// decodes to its end.
func TestChromeErrors(t *testing.T) {
	for _, c := range []struct {
		name string
		fail int
	}{
		{"heflip", -1}, {"hecut", 4}, {"hbcut", -1}, {"hbflip", 4}, {"helost", -1}, {"hegap", -1}, {"helen", 4},
		{"helast", 7}, {"hefirst", 0}, {"hcflip", 6}, {"hcbad", -1}, {"hdflip", 5}, {"hsei", 0},
	} {
		b, err := os.ReadFile("../js/testdata/video/" + c.name + ".mp4")
		if err != nil {
			t.Fatal(err)
		}
		f, err := media.Open(b)
		if err != nil {
			t.Fatal(c.name, err)
		}
		var d Decoder
		if err := d.Configure(f.Tracks[0].Private); err != nil {
			t.Fatal(c.name, err)
		}
		fail := -1
		for i, fr := range f.Frames {
			if err := d.Decode(fr.Data, int64(i)); err != nil {
				fail = i
				break
			}
		}
		if fail != c.fail {
			t.Errorf("%s fails at sample %d, Chrome at %d", c.name, fail, c.fail)
		}
	}
}

// TestSplit checks where split puts NAL units: one without emulation
// prevention bytes in the packet, followed by the rest of it, and one with
// them copied, followed by zeros.
func TestSplit(t *testing.T) {
	var d Decoder
	d.nalLen = 4
	plain := []byte{0x65, 0x88, 0x84, 0x21, 0x80}
	escaped := []byte{0x41, 0x9a, 0x00, 0x00, 0x03, 0x01, 0x40}
	var au []byte
	for _, n := range [][]byte{plain, escaped} {
		au = append(au, 0, 0, 0, byte(len(n)))
		au = append(au, n...)
	}
	if err := d.split(au); err != nil || len(d.nals) != 2 {
		t.Fatalf("split: %v, %d units", err, len(d.nals))
	}
	a, b := &d.nals[0], &d.nals[1]
	if !bytes.Equal(a.data, au[4:]) || a.bits != 5*8-8 || a.odd != 0 {
		t.Errorf("first unit %x, %d bits, odd %d", a.data, a.bits, a.odd)
	}
	want := []byte{0x41, 0x9a, 0x00, 0x00, 0x01, 0x40, 0, 0}
	if !bytes.Equal(b.data[:len(want)], want) || b.bits != 6*8-7 || !bytes.Equal(b.raw, escaped) {
		t.Errorf("second unit %x, %d bits, raw %x", b.data[:len(want)], b.bits, b.raw)
	}
	au[3] = byte(len(plain) + 20)
	if err := d.split(au); err != ErrFormat {
		t.Errorf("a length past the packet: %v", err)
	}
}

// TestDecodeAllocs checks that decoding a stream again allocates nothing.
func TestDecodeAllocs(t *testing.T) {
	b, err := os.ReadFile("testdata/base.264")
	if err != nil {
		t.Fatal(err)
	}
	aus := accessUnits(b)
	var d Decoder
	run := func() {
		for i, au := range aus {
			d.Decode(au, int64(i))
		}
		d.Flush()
	}
	run()
	if n := testing.AllocsPerRun(3, run); n != 0 {
		t.Errorf("%v allocations decoding %d access units", n, len(aus))
	}
}

package video

import (
	"errors"
	"os"
	"testing"

	"github.com/samyfodil/avrid/h264"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/pagemem"
)

// fakeAccel is hardware that decodes H.264 as the software decoder does,
// giving NV12 pictures, and fails its failAt-th decode, or its flush with
// failFlush.
type fakeAccel struct {
	failAt           int
	failFlush        bool
	opened, decodes  int
	failed, released bool
}

const fakeLog = "FakeVideoDecoder: error decoding stream"

func (a *fakeAccel) Decoder(t *media.Track) (HWDecoder, error) {
	if t.Codec != media.H264 {
		return nil, errors.New("fake: no decoder")
	}
	a.opened++
	d := &fakeHW{a: a}
	if err := d.dec.Configure(t.Private); err != nil {
		return nil, err
	}
	return d, nil
}

func (a *fakeAccel) Decodes(c media.Codec, profile int) bool { return c == media.H264 }

type fakeHW struct {
	a    *fakeAccel
	dec  h264.Decoder
	pics []HWPicture
}

func (d *fakeHW) Decode(data []byte, tag int, pts media.Time) error {
	d.a.decodes++
	if d.a.decodes == d.a.failAt {
		d.a.failed = true
		return &LoggedError{Log: fakeLog, Err: errors.New("fake: failed")}
	}
	if err := d.dec.Decode(data, int64(tag)); err != nil {
		return err
	}
	d.collect()
	return nil
}

func (d *fakeHW) Flush() error {
	if d.a.failFlush {
		d.a.failed = true
		return &LoggedError{Log: fakeLog, Err: errors.New("fake: failed")}
	}
	d.dec.Flush()
	d.collect()
	return nil
}

func (d *fakeHW) collect() {
	d.pics = d.pics[:0]
	for i := range d.dec.Frames() {
		f := d.dec.Frame(i)
		cw, ch := (f.W+1)/2, (f.H+1)/2
		uv := make([]byte, 2*cw*ch)
		for y := range ch {
			for x := range cw {
				uv[2*(y*cw+x)] = f.CodedU[y*f.CStride+x]
				uv[2*(y*cw+x)+1] = f.CodedV[y*f.CStride+x]
			}
		}
		d.pics = append(d.pics, HWPicture{Y: f.CodedY, U: uv, YStride: f.YStride, CStride: 2 * cw, W: f.W, H: f.H, Chroma: 1, Depth: 8, Tag: int(f.Tag), Colour: f.Colour})
	}
}

func (d *fakeHW) Pictures() int           { return len(d.pics) }
func (d *fakeHW) Picture(i int) HWPicture { return d.pics[i] }
func (d *fakeHW) Reset()                  { d.dec.Reset() }
func (d *fakeHW) Close()                  { d.a.released = true; d.dec.Release() }

func openOn(t *testing.T, a Accelerator, mode HWMode) (*Player, []string) {
	t.Helper()
	SetAccelerator(a)
	t.Cleanup(func() { SetAccelerator(nil) })
	soft, want := open(t, "h264gop")
	b, err := os.ReadFile("testdata/h264gop.mp4")
	if err != nil {
		t.Fatal(err)
	}
	f, err := media.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	mem, err := pagemem.New(1 << 26)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mem.Close() })
	soft.Close()
	return NewPlayerOn(f, 0, mem, mode), want
}

func checkAll(t *testing.T, p *Player, want []string) {
	t.Helper()
	for i := range want {
		pic, ok := p.Picture(i)
		if !ok {
			t.Fatalf("frame %d: %v", i, p.Err())
		}
		if got := sum(pic); got != want[i] {
			t.Fatalf("frame %d: md5 %s, want %s", i, got, want[i])
		}
	}
}

// TestHardwarePicture plays a clip on hardware that gives NV12 pictures
// and checks they are the software decoder's.
func TestHardwarePicture(t *testing.T) {
	a := &fakeAccel{}
	p, want := openOn(t, a, HWOn)
	checkAll(t, p, want)
	if a.opened != 1 || a.decodes == 0 {
		t.Fatalf("hardware opened %d times, decoded %d frames", a.opened, a.decodes)
	}
}

// TestHardwareFallback has the hardware fail before it gives a picture
// and checks the player goes on in software from the key frame, as
// DecoderStream falls back, with the same pictures and counting each
// frame it decoded once.
func TestHardwareFallback(t *testing.T) {
	a := &fakeAccel{failAt: 1}
	p, want := openOn(t, a, HWOn)
	checkAll(t, p, want)
	if !a.failed || !a.released {
		t.Fatalf("failed %v, released %v", a.failed, a.released)
	}
	if _, ok := p.dec.(*hwCodec); ok {
		t.Fatal("still on hardware")
	}
	if p.Decoded != len(p.frames) {
		t.Errorf("decoded %d frames, the track has %d", p.Decoded, len(p.frames))
	}
	if p.ErrMessage() != fakeLog {
		t.Errorf("message %q", p.ErrMessage())
	}
}

// TestHardwareDecodeError has the hardware fail after it gave pictures,
// in a decode and at the end of the track, and checks the player stops
// with a decode error with the message the decoder logged, as
// DecoderStream fails the stream once decoder_produced_a_frame_.
func TestHardwareDecodeError(t *testing.T) {
	for _, a := range []*fakeAccel{{failAt: 6}, {failFlush: true}} {
		p, want := openOn(t, a, HWOn)
		i := 0
		for ; i < len(want); i++ {
			if _, ok := p.Picture(i); !ok {
				break
			}
		}
		if i == len(want) || p.Err() != ErrDecode || !a.failed {
			t.Fatalf("failAt %d: %d of %d pictures, err %v", a.failAt, i, len(want), p.Err())
		}
		if _, ok := p.dec.(*hwCodec); !ok || a.released {
			t.Fatalf("failAt %d: fell back to software", a.failAt)
		}
		if p.ErrMessage() != fakeLog {
			t.Errorf("failAt %d: message %q", a.failAt, p.ErrMessage())
		}
	}
}

// TestHardwareErrorAfterSeek checks a decoder that gave pictures before
// a seek fails the stream when it fails after it: DecoderStream keeps
// decoder_produced_a_frame_ through a reset.
func TestHardwareErrorAfterSeek(t *testing.T) {
	a := &fakeAccel{}
	p, want := openOn(t, a, HWOn)
	checkAll(t, p, want[:2])
	a.failAt = a.decodes + 1
	if _, ok := p.Picture(len(want) - 1); ok || p.Err() != ErrDecode {
		t.Fatalf("err %v", p.Err())
	}
}

// failCodec is a software decoder that fails every frame.
type failCodec struct{ released bool }

func (c *failCodec) decode([]byte, int) error { return errors.New("fail: failed") }
func (c *failCodec) flush() error             { return nil }
func (c *failCodec) outputs() int             { return 0 }
func (c *failCodec) output(int) *frame        { return nil }
func (c *failCodec) reset()                   {}
func (c *failCodec) release()                 { c.released = true }

// TestSoftwareFallback has the software decoder, which DecoderSelector
// tries first for a small track, fail before it gives a picture, and
// checks the hardware decoder takes over, with DecoderStream's own
// message where no decoder logged one.
func TestSoftwareFallback(t *testing.T) {
	a := &fakeAccel{}
	p, want := openOn(t, a, HWOff)
	b, err := os.ReadFile("testdata/h264gop.mp4")
	if err != nil {
		t.Fatal(err)
	}
	f, err := media.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	soft := &failCodec{}
	p.dec.release()
	p.dec, p.rest = soft, []func() codec{func() codec { return nil }, decoders(f, &f.Tracks[0], nil, HWOn)[0]}
	checkAll(t, p, want)
	if !soft.released || a.opened != 1 {
		t.Fatalf("released %v, opened %d", soft.released, a.opened)
	}
	if p.ErrMessage() != "video decode error!" {
		t.Errorf("message %q", p.ErrMessage())
	}
}

// TestHardwareModes checks which tracks go to hardware: all with HWOn,
// none with HWOff, and with HWAuto those at least 360 lines high.
func TestHardwareModes(t *testing.T) {
	for _, mode := range []HWMode{HWOn, HWOff, HWAuto} {
		a := &fakeAccel{}
		p, want := openOn(t, a, mode)
		checkAll(t, p, want[:3])
		h := p.frames[0].Data != nil && mode == HWOn
		if mode == HWAuto {
			b, _ := os.ReadFile("testdata/h264gop.mp4")
			f, _ := media.Open(b)
			h = f.Tracks[0].Height >= softwareCutoff
		}
		if (a.opened > 0) != h {
			t.Errorf("mode %d: hardware opened %d times", mode, a.opened)
		}
	}
}

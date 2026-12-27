package host

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/h264"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/video"
)

// accessUnits splits an Annex B stream into pictures as the h264 tests do.
func accessUnits(b []byte) [][]byte {
	var out [][]byte
	start, vcl := 0, false
	for i := 0; i+3 < len(b); i++ {
		if b[i] != 0 || b[i+1] != 0 || b[i+2] != 1 {
			continue
		}
		s := i
		if s > 0 && b[s-1] == 0 {
			s--
		}
		switch t := b[i+3] & 31; {
		case t == 1 || t == 2 || t == 5:
			if i+4 < len(b) && b[i+4]&0x80 != 0 && vcl {
				out = append(out, b[start:s])
				start = s
			}
			vcl = true
		case t == 6 || t >= 7 && t <= 9 || t >= 14 && t <= 18:
			if vcl {
				out = append(out, b[start:s])
				start, vcl = s, false
			}
		}
		i += 2
	}
	if start < len(b) {
		out = append(out, b[start:])
	}
	return out
}

// hwClips are the H.264 streams the hardware test decodes: the h264
// package's, and the conformance streams where AVRID_H264_CONFORMANCE
// names their directory.
func hwClips(t *testing.T) []string {
	clips, _ := filepath.Glob("../h264/testdata/*.264")
	if dir := os.Getenv("AVRID_H264_CONFORMANCE"); dir != "" {
		more, _ := filepath.Glob(filepath.Join(dir, "*.264"))
		jsv, _ := filepath.Glob(filepath.Join(dir, "*.jsv"))
		clips = append(append(clips, more...), jsv...)
	}
	return clips
}

// softFrames decodes clip in software, each picture's planes from its
// coded top-left as video's players take them.
func softFrames(aus [][]byte) ([]h264Pic, error) {
	var d h264.Decoder
	var out []h264Pic
	take := func() {
		for i := range d.Frames() {
			f := d.Frame(i)
			out = append(out, picOf(f.CodedY, f.CodedU, f.CodedV, f.YStride, f.CStride, f.W, f.H, int(f.Tag), false))
		}
	}
	for i, au := range aus {
		if err := d.Decode(au, int64(i)); err != nil {
			return out, err
		}
		take()
	}
	d.Flush()
	take()
	return out, nil
}

type h264Pic struct {
	w, h, tag int
	y, u, v   []byte
}

func picOf(y, u, v []byte, ys, cs, w, h, tag int, nv12 bool) h264Pic {
	p := h264Pic{w: w, h: h, tag: tag}
	cw, ch := (w+1)/2, (h+1)/2
	for r := range h {
		p.y = append(p.y, y[r*ys:r*ys+w]...)
	}
	for r := range ch {
		if nv12 {
			row := u[r*cs : r*cs+2*cw]
			for x := range cw {
				p.u = append(p.u, row[2*x])
				p.v = append(p.v, row[2*x+1])
			}
			continue
		}
		p.u = append(p.u, u[r*cs:r*cs+cw]...)
		p.v = append(p.v, v[r*cs:r*cs+cw]...)
	}
	return p
}

// TestHardwareH264 decodes the H.264 clips on the machine's hardware
// decoder and checks each picture is the software decoder's.
func TestHardwareH264(t *testing.T) {
	acc := VideoAccelerator()
	if acc == nil {
		t.Skip("no hardware video decoder")
	}
	var same, differ, refused []string
	for _, clip := range hwClips(t) {
		b, err := os.ReadFile(clip)
		if err != nil {
			t.Fatal(err)
		}
		name := strings.TrimSuffix(filepath.Base(clip), filepath.Ext(clip))
		aus := accessUnits(b)
		want, err := softFrames(aus)
		if err != nil {
			continue
		}
		got, err := hwFrames(acc, aus)
		switch {
		case err != nil:
			refused = append(refused, fmt.Sprintf("%s (%v)", name, err))
		case len(got) != len(want):
			differ = append(differ, fmt.Sprintf("%s: %d pictures, software %d", name, len(got), len(want)))
		default:
			bad := -1
			for i := range got {
				g, w := &got[i], &want[i]
				if g.w != w.w || g.h != w.h || g.tag != w.tag || !bytes.Equal(g.y, w.y) || !bytes.Equal(g.u, w.u) || !bytes.Equal(g.v, w.v) {
					bad = i
					break
				}
			}
			if bad >= 0 {
				differ = append(differ, fmt.Sprintf("%s: picture %d of %d", name, bad, len(got)))
			} else {
				same = append(same, name)
			}
		}
	}
	t.Logf("same as software: %d %v", len(same), same)
	t.Logf("refused by the hardware: %d %v", len(refused), refused)
	if len(differ) > 0 {
		t.Errorf("differ from software: %d\n%s", len(differ), strings.Join(differ, "\n"))
	}
}

func hwFrames(acc video.Accelerator, aus [][]byte) ([]h264Pic, error) {
	dec, err := acc.Decoder(&media.Track{Kind: media.Video, Codec: media.H264})
	if err != nil {
		return nil, err
	}
	defer dec.Close()
	var out []h264Pic
	take := func() {
		for i := range dec.Pictures() {
			p := dec.Picture(i)
			out = append(out, picOf(p.Y, p.U, p.V, p.YStride, p.CStride, p.W, p.H, p.Tag, p.V == nil))
		}
	}
	for i, au := range aus {
		if err := dec.Decode(au, i, media.Time(i)); err != nil {
			return out, err
		}
		take()
	}
	if err := dec.Flush(); err != nil {
		return out, err
	}
	take()
	return out, nil
}

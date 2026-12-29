package host

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/h264"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/video"
	"github.com/samyfodil/avrid/vp9"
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

// fileClips are the clips of testdata, with ffmpeg framemd5 files of
// their decode, and those of the directory AVRID_HW_CLIPS names.
func fileClips() []string {
	clips, _ := filepath.Glob("testdata/*.*[4m]")
	if dir := os.Getenv("AVRID_HW_CLIPS"); dir != "" {
		more, _ := filepath.Glob(filepath.Join(dir, "*.*[4m]"))
		clips = append(clips, more...)
	}
	return clips
}

// TestHardwareClips decodes the clips of testdata on the machine's
// hardware where it takes them, and checks each picture's samples against
// FFmpeg's decode, in ffmpeg's framemd5 files.
func TestHardwareClips(t *testing.T) {
	acc := VideoAccelerator()
	if acc == nil {
		t.Skip("no hardware video decoder")
	}
	for _, clip := range fileClips() {
		decodeClip(t, acc, clip)
	}
}

// decodeClip decodes clip on acc where it takes it, and checks each
// picture's samples against FFmpeg's decode, in the ffmpeg framemd5 file
// beside it, and a VP9 clip's against package vp9's.
func decodeClip(t *testing.T, acc video.Accelerator, clip string) {
	name := strings.TrimSuffix(clip, filepath.Ext(clip))
	b, err := os.ReadFile(clip)
	if err != nil {
		t.Fatal(err)
	}
	f, err := media.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	tr := &f.Tracks[0]
	dec, err := acc.Decoder(tr)
	if err != nil {
		t.Logf("%s: no hardware decoder: %v", name, err)
		return
	}
	var got []string
	take := func() {
		for i := range dec.Pictures() {
			got = append(got, hwMD5(dec.Picture(i)))
		}
	}
	for i, fr := range f.Frames {
		if err := dec.Decode(fr.Data, i, fr.PTS); err != nil {
			if i > 0 {
				t.Fatalf("%s: frame %d: %v", name, i, err)
			}
			// Chrome's DecoderStream moves to software when the hardware
			// fails before its first frame.
			t.Logf("%s: the hardware fails its first frame: %v", name, err)
			dec.Close()
			return
		}
		take()
	}
	if err := dec.Flush(); err != nil {
		t.Fatalf("%s: flush: %v", name, err)
	}
	take()
	dec.Close()
	want := md5s(t, name+".md5")
	if len(got) != len(want) {
		t.Errorf("%s: %d pictures, FFmpeg %d", name, len(got), len(want))
		return
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("%s: picture %d: md5 %s, FFmpeg %s", name, i, got[i], want[i])
			break
		}
	}
	if tr.Codec == media.VP9 {
		soft := vp9MD5s(t, f)
		for i := range min(len(got), len(soft)) {
			if got[i] != soft[i] {
				t.Errorf("%s: picture %d: md5 %s, package vp9 %s", name, i, got[i], soft[i])
				break
			}
		}
	}
}

// vp9MD5s decodes f's VP9 track with package vp9, giving the hwMD5 of
// each frame shown.
func vp9MD5s(t *testing.T, f *media.File) []string {
	var d vp9.Decoder
	var out []string
	for i, fr := range f.Frames {
		if err := d.Decode(fr.Data, int64(i)); err != nil {
			t.Fatalf("vp9: frame %d: %v", i, err)
		}
		if d.Frames() > 0 {
			v := d.Frame(0)
			out = append(out, hwMD5(video.HWPicture{Y: v.Y, U: v.U, V: v.V, YStride: v.YStride, CStride: v.CStride, W: v.W, H: v.H, Depth: v.BitDepth}))
		}
	}
	return out
}

// hwMD5 hashes a picture's planes as ffmpeg's framemd5 does, 16-bit
// samples little-endian with their value in the low bits.
func hwMD5(p video.HWPicture) string {
	h := md5.New()
	bps := 1
	if p.Depth > 8 {
		bps = 2
	}
	shift := 0
	if p.MSB {
		shift = 16 - p.Depth
	}
	row := func(src []byte, n, step, off int) {
		out := make([]byte, 0, n*bps)
		for x := range n {
			i := (x*step + off) * bps
			if bps == 1 {
				out = append(out, src[i])
				continue
			}
			v := (uint16(src[i]) | uint16(src[i+1])<<8) >> shift
			out = append(out, byte(v), byte(v>>8))
		}
		h.Write(out)
	}
	for y := range p.H {
		row(p.Y[y*p.YStride:], p.W, 1, 0)
	}
	cw, ch := (p.W+1)/2, (p.H+1)/2
	for c := range 2 {
		for y := range ch {
			if p.V == nil {
				row(p.U[y*p.CStride:], cw, 2, c)
			} else {
				row([][]byte{p.U, p.V}[c][y*p.CStride:], cw, 1, 0)
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func md5s(t *testing.T, path string) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Split(l, ","); len(f) == 6 && !strings.HasPrefix(l, "#") {
			out = append(out, strings.TrimSpace(f[5]))
		}
	}
	return out
}

// TestHardwarePlayer plays the clips of testdata through a player on the
// machine's hardware and checks its pictures against FFmpeg's decode.
func TestHardwarePlayer(t *testing.T) {
	acc := VideoAccelerator()
	if acc == nil {
		t.Skip("no hardware video decoder")
	}
	video.SetAccelerator(acc)
	defer video.SetAccelerator(nil)
	for _, clip := range fileClips() {
		playClip(t, acc, clip)
	}
}

// playClip plays clip through a player on the hardware of acc, the
// accelerator set, and checks its pictures against FFmpeg's decode, then seeking back.
func playClip(t *testing.T, acc video.Accelerator, clip string) {
	name := strings.TrimSuffix(clip, filepath.Ext(clip))
	b, err := os.ReadFile(clip)
	if err != nil {
		t.Fatal(err)
	}
	f, err := media.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	if !video.PlaysOn(&f.Tracks[0], video.HWOn) {
		t.Logf("%s: not played here", name)
		return
	}
	mem, err := pagemem.New(1 << 26)
	if err != nil {
		t.Fatal(err)
	}
	p := video.NewPlayerOn(f, 0, mem, video.HWOn)
	if p == nil {
		_, err := acc.Decoder(&f.Tracks[0])
		t.Fatalf("%s: no decoder for a track the hardware takes: %v", name, err)
	}
	want := md5s(t, name+".md5")
	for i := range want {
		pic, ok := p.Picture(i)
		if !ok {
			t.Fatalf("%s: frame %d: %v", name, i, p.Err())
		}
		got := hwMD5(video.HWPicture{Y: pic.Y, U: pic.U, V: pic.V, YStride: pic.YStride, CStride: pic.CStride, W: pic.W, H: pic.H, Depth: pic.Depth})
		if got != want[i] {
			t.Fatalf("%s: frame %d: md5 %s, FFmpeg %s", name, i, got, want[i])
		}
	}
	// Seeks back, each decoding from the key frame before.
	for i := len(want) - 1; i >= 0; i -= 5 {
		pic, ok := p.Picture(i)
		if !ok {
			t.Fatalf("%s: seek to frame %d: %v", name, i, p.Err())
		}
		got := hwMD5(video.HWPicture{Y: pic.Y, U: pic.U, V: pic.V, YStride: pic.YStride, CStride: pic.CStride, W: pic.W, H: pic.H, Depth: pic.Depth})
		if got != want[i] {
			t.Fatalf("%s: seek to frame %d: md5 %s, FFmpeg %s", name, i, got, want[i])
		}
	}
	p.Close()
	mem.Close()
}

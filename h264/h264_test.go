package h264

import (
	"bufio"
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// accessUnits splits an Annex B stream into pictures as FFmpeg's
// h264_find_frame_end does: one starts at a slice with first_mb_in_slice
// 0, or at an AUD, SEI or parameter set after a slice.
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

// frameMD5s reads the hashes of an ffmpeg framemd5 file.
func frameMD5s(t testing.TB, path string) []string {
	f, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(f))
	for sc.Scan() {
		l := sc.Text()
		if l == "" || l[0] == '#' {
			continue
		}
		fs := strings.Split(l, ",")
		out = append(out, strings.TrimSpace(fs[len(fs)-1]))
	}
	return out
}

// frameMD5 hashes the planes of f as ffmpeg's framemd5 does: rows of
// samples, little-endian for more than 8 bits.
func frameMD5(f Frame) string {
	h := md5.New()
	ps := 1
	if f.BitDepth > 8 {
		ps = 2
	}
	cw, ch := (f.W+1)/2, (f.H+1)/2
	switch f.ChromaFormat {
	case 2:
		ch = f.H
	case 3:
		cw, ch = f.W, f.H
	}
	for y := range f.H {
		h.Write(f.Y[y*f.YStride : y*f.YStride+f.W*ps])
	}
	for _, p := range [2][]byte{f.U, f.V} {
		for y := range ch {
			h.Write(p[y*f.CStride : y*f.CStride+cw*ps])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func decodeAll(t testing.TB, d *Decoder, aus [][]byte) []string {
	var got []string
	for i, au := range aus {
		if err := d.Decode(au, int64(i)); err != nil && err != ErrNoFrame {
			t.Logf("access unit %d: %v", i, err)
		}
		for j := range d.Frames() {
			got = append(got, frameMD5(d.Frame(j)))
		}
	}
	d.Flush()
	for j := range d.Frames() {
		got = append(got, frameMD5(d.Frame(j)))
	}
	return got
}

// TestPictureSize checks the sizes of picture the decoder takes against
// those Chrome 143 plays and fails (js/testdata/video/big.html and clips
// made to probe the bounds): FFmpeg's av_image_check_size on the coded size
// and, its width aligned to 64, the cropped one, and kMaxDimension.
func TestPictureSize(t *testing.T) {
	for _, c := range []struct {
		w, h int
		ok   bool
	}{
		{16384, 16, true}, {16, 16384, true}, {8208, 4352, true}, {16416, 16, true},
		{16384, 16128, true}, {16416, 16064, true},
		{16384, 16144, false}, {16416, 16096, false}, {32768, 16, false}, {16, 32768, false},
	} {
		s := sps{mbW: c.w / 16, mbH: c.h / 16}
		if (s.sizeOK() && s.frameSizeOK()) != c.ok {
			t.Errorf("%dx%d: taken %v, Chrome %v", c.w, c.h, !c.ok, c.ok)
		}
	}
}

// TestStreams decodes the clips in testdata (or in $H264_CLIPS), made
// by testdata/clips.sh, and checks each frame output against the MD5 of
// the planes FFmpeg's decoder gives (ffmpeg -f framemd5).
func TestStreams(t *testing.T) {
	dir := "testdata"
	if v := os.Getenv("H264_CLIPS"); v != "" {
		dir = v
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.264"))
	if len(files) == 0 {
		t.Fatal("no clips")
	}
	for _, path := range files {
		name := strings.TrimSuffix(filepath.Base(path), ".264")
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			want := frameMD5s(t, strings.TrimSuffix(path, ".264")+".md5")
			// The MD5s are of FFmpeg's default decoding, without Chrome's
			// AV_EF_EXPLODE.
			d := Decoder{lenient: true}
			got := decodeAll(t, &d, accessUnits(b))
			bad := 0
			for i := range max(len(got), len(want)) {
				var g, w string
				if i < len(got) {
					g = got[i]
				}
				if i < len(want) {
					w = want[i]
				}
				if g != w {
					if bad < 5 {
						t.Errorf("frame %d: got %s, want %s", i, g, w)
					}
					bad++
				}
			}
			if bad > 0 {
				t.Errorf("%d of %d frames differ (got %d frames)", bad, len(want), len(got))
			}
		})
	}
}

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

// accessUnits splits an Annex B stream at its access unit delimiters.
func accessUnits(b []byte) [][]byte {
	var out [][]byte
	start := -1
	for i := 0; i+3 < len(b); i++ {
		if b[i] != 0 || b[i+1] != 0 || b[i+2] != 1 || b[i+3]&31 != 9 {
			continue
		}
		s := i
		if s > 0 && b[s-1] == 0 {
			s--
		}
		if start >= 0 {
			out = append(out, b[start:s])
		}
		start = s
	}
	if start >= 0 {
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
			var d Decoder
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

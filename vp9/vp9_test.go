package vp9

import (
	"bufio"
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/media"
)

// ivfFrames splits an IVF file into its frames.
func ivfFrames(t testing.TB, b []byte) [][]byte {
	if len(b) < 32 || string(b[:4]) != "DKIF" {
		t.Fatal("not an IVF file")
	}
	var out [][]byte
	for p := int(binary.LittleEndian.Uint16(b[6:])); p+12 <= len(b); {
		n := int(binary.LittleEndian.Uint32(b[p:]))
		p += 12
		if n > len(b)-p {
			t.Fatal("truncated IVF frame")
		}
		out = append(out, b[p:p+n])
		p += n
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

// frameMD5 hashes the visible samples of f as ffmpeg's framemd5 does,
// 16-bit samples little-endian.
func frameMD5(f Frame) string {
	h := md5.New()
	bps := 1
	if f.BitDepth > 8 {
		bps = 2
	}
	for y := range f.H {
		h.Write(f.Y[y*f.YStride : y*f.YStride+f.W*bps])
	}
	cw, ch := (f.W+f.SubX)>>f.SubX, (f.H+f.SubY)>>f.SubY
	for _, p := range [2][]byte{f.U, f.V} {
		for y := range ch {
			h.Write(p[y*f.CStride : y*f.CStride+cw*bps])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// decodeStream decodes packets and returns the MD5s of the frames shown.
func decodeStream(t testing.TB, d *Decoder, packets [][]byte) []string {
	var out []string
	for i, p := range packets {
		if err := d.Decode(p, int64(i)); err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
		for j := range d.Frames() {
			out = append(out, frameMD5(d.Frame(j)))
		}
	}
	return out
}

func checkStream(t *testing.T, path string, want []string) {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var d Decoder
	defer d.Release()
	got := decodeStream(t, &d, ivfFrames(t, b))
	bad := 0
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			if bad < 5 {
				t.Errorf("frame %d: md5 %s, libvpx %s", i, got[i], want[i])
			}
			bad++
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d frames shown, libvpx %d", len(got), len(want))
	}
}

// TestStreams decodes the clips in testdata, encoded by libvpx through
// ffmpeg with the settings clips.sh gives them, and checks each frame shown
// against the MD5 of what libvpx decodes.
func TestStreams(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.ivf")
	if len(files) == 0 {
		t.Fatal("no clips")
	}
	for _, path := range files {
		name := strings.TrimSuffix(filepath.Base(path), ".ivf")
		t.Run(name, func(t *testing.T) {
			checkStream(t, path, frameMD5s(t, strings.TrimSuffix(path, ".ivf")+".md5"))
		})
	}
}

// TestFrameSize checks that a key frame wider or taller than 16384 is
// refused, as Chrome's libvpx refuses it, and that one that wide decodes
// (testdata/wide.ivf, in TestStreams).
func TestFrameSize(t *testing.T) {
	b, err := os.ReadFile("testdata/wide.ivf")
	if err != nil {
		t.Fatal(err)
	}
	key := ivfFrames(t, b)[0]
	// A profile 0 key frame not in sRGB has frame_width_minus_1 at bit 36
	// and frame_height_minus_1 after it.
	field := func(f []byte, at int) int {
		v := 0
		for i := at; i < at+16; i++ {
			v = v<<1 | int(f[i>>3]>>(7-i&7)&1)
		}
		return v
	}
	set := func(f []byte, at, v int) {
		for i := at; i < at+16; i++ {
			bit := byte(1) << (7 - i&7)
			f[i>>3] &^= bit
			if v>>(at+15-i)&1 != 0 {
				f[i>>3] |= bit
			}
		}
	}
	if w, h := field(key, 36)+1, field(key, 52)+1; w != 16384 || h != 16 {
		t.Fatalf("wide.ivf is %dx%d", w, h)
	}
	for _, c := range [][2]int{{16385, 16}, {16, 16385}} {
		f := bytes.Clone(key)
		set(f, 36, c[0]-1)
		set(f, 52, c[1]-1)
		var d Decoder
		if err := d.Decode(f, 0); err != ErrTooLarge {
			t.Errorf("%dx%d: %v, want %v", c[0], c[1], err, ErrTooLarge)
		}
		d.Release()
	}
}

// TestVectors decodes libvpx's VP9 test vectors, the vp9*-2-*.webm and
// .ivf files of libvpx's test/test_vectors.cc with their .md5 files, from
// the directory $AVRID_VP9_VECTORS, which they are too large to keep here.
func TestVectors(t *testing.T) {
	dir := os.Getenv("AVRID_VP9_VECTORS")
	if dir == "" {
		t.Skip("AVRID_VP9_VECTORS is not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "vp9*-2-*.md5"))
	if len(files) == 0 {
		t.Fatal("no vectors in", dir)
	}
	for _, sum := range files {
		path := strings.TrimSuffix(sum, ".md5")
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			// Chrome builds libvpx with DECODE_WIDTH_LIMIT 16384, which
			// test_vectors.cc leaves this one out for.
			if name == "vp90-2-13-largescaling.webm" {
				t.Skip("wider than Chrome's libvpx decodes")
			}
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var packets [][]byte
			if strings.HasSuffix(path, ".ivf") {
				packets = ivfFrames(t, b)
			} else {
				f, err := media.Open(b)
				if err != nil {
					t.Fatal(err)
				}
				for _, fr := range f.Frames {
					packets = append(packets, fr.Data)
				}
			}
			var d Decoder
			defer d.Release()
			want := frameMD5s(t, sum)
			for i, w := range want {
				want[i] = strings.Fields(w)[0]
			}
			got := decodeStream(t, &d, packets)
			bad := 0
			for i := range min(len(got), len(want)) {
				if got[i] != want[i] {
					if bad < 3 {
						t.Errorf("frame %d: md5 %s, libvpx %s", i, got[i], want[i])
					}
					bad++
				}
			}
			if len(got) != len(want) {
				t.Errorf("%d frames shown, libvpx %d", len(got), len(want))
			}
		})
	}
}

// FuzzDecode feeds frames, each prefixed by its 16-bit length, to a
// decoder bounded to small frames, without Decode's recovery so that a
// panic fails.
func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.ivf")
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			f.Fatal(err)
		}
		var seed []byte
		for i, fb := range ivfFrames(f, b) {
			if i == 4 || len(fb) > 0xffff {
				break
			}
			seed = binary.LittleEndian.AppendUint16(seed, uint16(len(fb)))
			seed = append(seed, fb...)
		}
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		d := Decoder{maxPixels: 1 << 16}
		d.init()
		for len(b) >= 2 {
			n := min(int(binary.LittleEndian.Uint16(b)), len(b)-2)
			d.out = -1
			d.decode(b[2 : 2+n])
			b = b[2+n:]
		}
	})
}

package vp8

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

	"github.com/samyfodil/avrid/pagemem"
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

func frameMD5(f Frame) string {
	h := md5.New()
	for y := range f.H {
		h.Write(f.Y[y*f.YStride : y*f.YStride+f.W])
	}
	cw, ch := (f.W+1)/2, (f.H+1)/2
	for _, p := range [2][]byte{f.U, f.V} {
		for y := range ch {
			h.Write(p[y*f.CStride : y*f.CStride+cw])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// TestStreams decodes the clips in testdata, encoded by libvpx through
// ffmpeg with the settings their names give, and checks each frame shown
// against the MD5 of the planes libvpx decodes (ffmpeg -c:v libvpx -f
// framemd5).
func TestStreams(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.ivf")
	if len(files) == 0 {
		t.Fatal("no clips")
	}
	for _, path := range files {
		name := strings.TrimSuffix(filepath.Base(path), ".ivf")
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			want := frameMD5s(t, strings.TrimSuffix(path, ".ivf")+".md5")
			var d Decoder
			n := 0
			for i, fb := range ivfFrames(t, b) {
				f, show, err := d.Decode(fb)
				if err != nil {
					t.Fatalf("frame %d: %v", i, err)
				}
				if !show {
					continue
				}
				if n >= len(want) {
					t.Fatalf("more frames shown than libvpx's %d", len(want))
				}
				if got := frameMD5(f); got != want[n] {
					t.Errorf("shown frame %d (packet %d): md5 %s, libvpx %s", n, i, got, want[n])
				}
				n++
			}
			if n != len(want) {
				t.Errorf("%d frames shown, libvpx %d", n, len(want))
			}
		})
	}
}

// TestResize decodes one clip's frames after another's: the key frame of
// a new size starts the stream over at that size.
func TestResize(t *testing.T) {
	var d Decoder
	for _, name := range []string{"odd", "basic", "odd"} {
		b, err := os.ReadFile("testdata/" + name + ".ivf")
		if err != nil {
			t.Fatal(err)
		}
		want := frameMD5s(t, "testdata/"+name+".md5")
		for i, fb := range ivfFrames(t, b) {
			f, _, err := d.Decode(fb)
			if err != nil {
				t.Fatalf("%s frame %d: %v", name, i, err)
			}
			if got := frameMD5(f); got != want[i] {
				t.Errorf("%s frame %d: md5 %s, libvpx %s", name, i, got, want[i])
			}
		}
	}
}

// TestFrameSize checks that a key frame of the largest size VP8 codes,
// 16383x16383, is not refused for its size, as libvpx and Chrome do not
// refuse it, and fails with ErrTooLarge where the arena has no room for it.
func TestFrameSize(t *testing.T) {
	b, err := os.ReadFile("testdata/basic.ivf")
	if err != nil {
		t.Fatal(err)
	}
	key := bytes.Clone(ivfFrames(t, b)[0])
	binary.LittleEndian.PutUint16(key[6:], 16383)
	binary.LittleEndian.PutUint16(key[8:], 16383)
	if h, err := ParseKeyHeader(key); err != nil || h.W != 16383 || h.H != 16383 {
		t.Fatalf("header %+v, %v", h, err)
	}
	mem, err := pagemem.New(1 << 26)
	if err != nil {
		t.Fatal(err)
	}
	var a pagemem.Arena
	a.Init(mem)
	d := Decoder{Arena: &a}
	if _, _, err := d.Decode(key); err != ErrTooLarge {
		t.Errorf("16383x16383 in 64 MiB: %v, want %v", err, ErrTooLarge)
	}
}

// TestNeedsKeyFrame checks that a stream starts from a key frame, and
// that a frame that fails leaves the decoder waiting for the next one, as
// libvpx's does.
func TestNeedsKeyFrame(t *testing.T) {
	b, err := os.ReadFile("testdata/basic.ivf")
	if err != nil {
		t.Fatal(err)
	}
	frames := ivfFrames(t, b)
	var d Decoder
	if _, _, err := d.Decode(frames[1]); err != ErrNoKeyFrame {
		t.Fatalf("inter frame first: %v, want ErrNoKeyFrame", err)
	}
	if _, _, err := d.Decode(frames[0][:20]); err == nil {
		t.Fatal("truncated key frame decoded")
	}
	if _, _, err := d.Decode(frames[1]); err != ErrNoKeyFrame {
		t.Fatalf("inter frame after a failed key frame: %v, want ErrNoKeyFrame", err)
	}
	if _, _, err := d.Decode(frames[0]); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.Decode(frames[1]); err != nil {
		t.Fatal(err)
	}
}

// FuzzDecode decodes frames split from the input by 2-byte lengths,
// checking the decoder never panics and keeps to its size limit.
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
		for len(b) >= 2 {
			n := min(int(binary.LittleEndian.Uint16(b)), len(b)-2)
			if d.decode(b[2:2+n]) != nil {
				d.keyed = false
			}
			b = b[2+n:]
		}
	})
}

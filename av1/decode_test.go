package av1

import (
	"bufio"
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"hash"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

func frameMD5s(t testing.TB, path string) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(b))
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

// imageMD5 hashes the planes of img as ffmpeg's framemd5 does: rows of
// samples, little-endian for more than 8 bits.
func imageMD5(img Image) string {
	h := md5.New()
	hashImage(h, img)
	return hex.EncodeToString(h.Sum(nil))
}

func hashImage(h hash.Hash, img Image) {
	ps := 1
	if img.BitDepth > 8 {
		ps = 2
	}
	for y := range img.H {
		h.Write(img.Y[y*img.YStride : y*img.YStride+img.W*ps])
	}
	if img.ChromaFormat != 0 {
		cw, ch := (img.W+1)/2, (img.H+1)/2
		switch img.ChromaFormat {
		case 2:
			ch = img.H
		case 3:
			cw, ch = img.W, img.H
		}
		for _, p := range [2][]byte{img.U, img.V} {
			for y := range ch {
				h.Write(p[y*img.CStride : y*img.CStride+cw*ps])
			}
		}
	}
}

// clipUnits reads the temporal units of an IVF file, or of a stream of
// low-overhead OBUs (.obu), split at its temporal delimiters.
func clipUnits(t testing.TB, path string) [][]byte {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(path, ".obu") {
		return ivfFrames(b)
	}
	var tus [][]byte
	start := 0
	for off := 0; off < len(b); {
		hdr := b[off]
		n := 1 + int(hdr>>2&1)
		if hdr&2 == 0 || off+n > len(b) {
			t.Skip("OBUs without sizes")
		}
		size, l := 0, 0
		for i := 0; i < 8 && off+n+i < len(b); i++ {
			size |= int(b[off+n+i]&0x7f) << (7 * i)
			l++
			if b[off+n+i]&0x80 == 0 {
				break
			}
		}
		if hdr>>3&15 == obuTemporalDelimiter && off > start {
			tus = append(tus, b[start:off])
			start = off
		}
		off += n + l + size
	}
	return append(tus, b[start:])
}

func decodeIVF(t testing.TB, d *Decoder, path string) []string {
	var got []string
	for i, tu := range clipUnits(t, path) {
		if err := d.Decode(tu, int64(i)); err != nil {
			t.Errorf("%s: temporal unit %d: %v", path, i, err)
			return got
		}
		for j := range d.Frames() {
			got = append(got, imageMD5(d.Frame(j)))
		}
	}
	d.Flush()
	for j := range d.Frames() {
		got = append(got, imageMD5(d.Frame(j)))
	}
	return got
}

// TestDecode compares the frames of each clip in testdata with dav1d's,
// as ffmpeg -c:v libdav1d -f framemd5 gives them.
func TestDecode(t *testing.T) {
	clips, err := filepath.Glob("testdata/*.md5")
	if err != nil {
		t.Fatal(err)
	}
	more, err := filepath.Glob("testdata/grain/*.md5")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range append(clips, more...) {
		checkClip(t, strings.TrimSuffix(m, ".md5")+".ivf", m)
	}
}

// TestVectors decodes the clips under the directory $AV1_VECTORS (the
// libaom test vectors, dav1d-test-data) that have a .framemd5 of dav1d's
// frames next to them: x.framemd5 or x.ivf.framemd5 for x.ivf.
func TestVectors(t *testing.T) {
	dir := os.Getenv("AV1_VECTORS")
	if dir == "" {
		t.Skip("AV1_VECTORS not set")
	}
	n := 0
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(path, ".framemd5") {
			return err
		}
		clip := strings.TrimSuffix(path, ".framemd5")
		if !strings.HasSuffix(clip, ".ivf") && !strings.HasSuffix(clip, ".obu") {
			clip += ".ivf"
		}
		n++
		checkClip(t, clip, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("no vectors")
	}
}

func checkClip(t *testing.T, clip, md5s string) {
	name := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(clip), ".ivf"), ".obu")
	if d := filepath.Base(filepath.Dir(clip)); d != "testdata" {
		name = d + "/" + name
	}
	t.Run(name, func(t *testing.T) {
		t.Parallel()
		want := frameMD5s(t, md5s)
		// The .framemd5 files of streams with spatial layers are from
		// ffmpeg -threads 6 -fps_mode passthrough: dav1d decodes 3 frames
		// at once.
		mem, err := pagemem.New(pagemem.MaxBytes)
		if err != nil {
			t.Fatal(err)
		}
		defer mem.Close()
		d := Decoder{FrameThreads: 3, Memory: mem}
		got := decodeIVF(t, &d, clip)
		d.Release()
		if len(got) != len(want) {
			t.Errorf("%d frames, want %d", len(got), len(want))
		}
		bad := 0
		for i := range min(len(got), len(want)) {
			if got[i] != want[i] {
				if bad++; bad <= 3 {
					t.Errorf("frame %d: %s, want %s", i, got[i], want[i])
				}
			}
		}
		if bad > 3 {
			t.Errorf("%d frames differ", bad)
		}
	})
}

var (
	mesonTest   = regexp.MustCompile(`\['([^']+)',\s*files\('([^']+)'\),\s*'([0-9a-f]{32})'\]`)
	mesonLayers = regexp.MustCompile(`test\('([^']+)',[^)]*files\('([^']+)'\),\s*'--alllayers',\s*'0',(?:\s*'--oppoint',\s*'0',)?\s*'--verify',\s*'([0-9a-f]{32})'`)
)

// TestDav1dMD5 decodes the clips of dav1d-test-data under $AV1_VECTORS
// that its meson.build lists with plain arguments or the highest spatial
// layer of operating point 0, without film grain, and compares the MD5 of
// all their frames with dav1d's (its md5 muxer).
func TestDav1dMD5(t *testing.T) {
	dir := os.Getenv("AV1_VECTORS")
	if dir == "" {
		t.Skip("AV1_VECTORS not set")
	}
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil || filepath.Base(path) != "meson.build" {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		// dav1d's command line outputs all spatial layers unless told not
		// to; Chrome, as FFmpeg, asks for the highest alone.
		ms := mesonLayers.FindAllStringSubmatch(string(b), -1)
		if !strings.Contains(path, "/svc/") {
			ms = append(ms, mesonTest.FindAllStringSubmatch(string(b), -1)...)
		}
		for _, m := range ms {
			clip := filepath.Join(filepath.Dir(path), m[2])
			want := m[3]
			t.Run(m[1], func(t *testing.T) {
				t.Parallel()
				if _, err := os.Stat(clip); err != nil {
					t.Skip(err)
				}
				if m[1] == "spatial-layers-corner-cases" {
					t.Skip("dav1d outputs these spatial layers otherwise since the version Chrome 143 bundles; TestVectors checks them")
				}
				d := Decoder{noGrain: true}
				h := md5.New()
				for i, tu := range clipUnits(t, clip) {
					if err := d.Decode(tu, int64(i)); err != nil {
						t.Logf("temporal unit %d: %v", i, err)
					}
					for j := range d.Frames() {
						hashImage(h, d.Frame(j))
					}
				}
				d.Flush()
				for j := range d.Frames() {
					hashImage(h, d.Frame(j))
				}
				if got := hex.EncodeToString(h.Sum(nil)); got != want {
					t.Errorf("%s, want %s", got, want)
				}
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

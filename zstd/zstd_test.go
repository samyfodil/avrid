package zstd

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type fixture struct {
	name string
	z    []byte
	size int
	sum  string
}

// fixtures are frames the reference encoder, zstd 1.5.5, made: text at
// levels 1 to 22, without a checksum, of an unknown size, with a 16 MiB
// window, random bytes, a run of one byte, nothing, and one after a
// skippable frame; testdata/sums holds the length and SHA-256 of what each
// decodes to.
func fixtures(t testing.TB) []fixture {
	f, err := os.Open("testdata/sums")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var fs []fixture
	s := bufio.NewScanner(f)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		size, err := strconv.Atoi(fields[1])
		if err != nil {
			t.Fatal(err)
		}
		z, err := os.ReadFile(filepath.Join("testdata", fields[0]+".zst"))
		if err != nil {
			t.Fatal(err)
		}
		fs = append(fs, fixture{fields[0], z, size, fields[2]})
	}
	if len(fs) == 0 {
		t.Fatal("no fixtures")
	}
	return fs
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestDecode(t *testing.T) {
	fs := fixtures(t)
	byName := map[string]fixture{}
	for _, f := range fs {
		byName[f.name] = f
	}
	// Two frames one after the other decode as their contents joined.
	l1, l3 := byName["text-l1"], byName["text-l3"]
	fs = append(fs, fixture{"twice", append(append([]byte(nil), l1.z...), l3.z...), 2 * l1.size,
		"94972b586cc3066a64c3b07d26e112effaa41417c4c6843dd8b0a31b7bc1fdc7"})
	for _, f := range fs {
		t.Run(f.name, func(t *testing.T) {
			out, err := DecodeAll(f.z, f.size, 0)
			if err != nil {
				t.Fatal(err)
			}
			if len(out) != f.size || sum(out) != f.sum {
				t.Fatalf("decoded %d bytes, want %d, or they differ", len(out), f.size)
			}
			if f.size > 0 {
				if _, err := DecodeAll(f.z, f.size-1, 0); err != errTooMuch {
					t.Errorf("past the limit: %v", err)
				}
			}
			for _, cut := range []int{len(f.z) - 1, len(f.z) / 2, 3} {
				if cut <= 0 || cut >= len(f.z) {
					continue
				}
				if _, err := DecodeAll(f.z[:cut], f.size, 0); err == nil {
					t.Errorf("cut to %d of %d bytes decoded", cut, len(f.z))
				}
			}
		})
	}
}

// TestFrameChecks checks that a frame's checksum is verified, its window
// held to the limit, and that one needing a dictionary or with a reserved
// bit set is refused.
func TestFrameChecks(t *testing.T) {
	fs := map[string][]byte{}
	for _, f := range fixtures(t) {
		fs[f.name] = f.z
	}
	bad := bytes.Clone(fs["text-l3"])
	bad[len(bad)-1] ^= 1
	if _, err := DecodeAll(bad, 1<<20, 0); err != errChecksum {
		t.Errorf("wrong checksum: %v", err)
	}
	if _, err := DecodeAll(fs["big-long"], 1<<20, 8<<20); err != errWindow {
		t.Errorf("16 MiB window under an 8 MiB limit: %v", err)
	}
	if _, err := DecodeAll(fs["big-long"], 1<<20, 16<<20); err != nil {
		t.Errorf("16 MiB window under a 16 MiB limit: %v", err)
	}
	magic := []byte{0x28, 0xB5, 0x2F, 0xFD}
	empty := []byte{1, 0, 0} // a last raw block of no bytes
	for name, c := range map[string]struct {
		frame []byte
		want  error
	}{
		"empty":      {append(append(bytes.Clone(magic), 0x20, 0), empty...), nil},
		"dictionary": {append(append(bytes.Clone(magic), 0x21, 7, 0), empty...), errDict},
		"reserved":   {append(append(bytes.Clone(magic), 0x28, 0), empty...), errFormat},
		"block type": {append(bytes.Clone(magic), 0x20, 0, 7, 0, 0), errFormat},
		"size":       {append(append(bytes.Clone(magic), 0x20, 1), empty...), errFormat},
		"magic":      {[]byte{1, 2, 3, 4}, errFormat},
	} {
		if _, err := DecodeAll(c.frame, 1<<20, 0); err != c.want {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestXXH64(t *testing.T) {
	for in, want := range map[string]uint64{"": 0xEF46DB3751D8E999, "abc": 0x44BC2CF5AD770999} {
		if got := xxh64([]byte(in)); got != want {
			t.Errorf("xxh64(%q) = %#x, want %#x", in, got, want)
		}
	}
}

func BenchmarkDecode(b *testing.B) {
	for _, f := range fixtures(b) {
		if !strings.HasPrefix(f.name, "big-l19") && f.name != "text-l3" {
			continue
		}
		b.Run(f.name, func(b *testing.B) {
			b.SetBytes(int64(f.size))
			for b.Loop() {
				if _, err := DecodeAll(f.z, f.size, 0); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func FuzzDecode(f *testing.F) {
	for _, x := range fixtures(f) {
		f.Add(x.z)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		out, _ := DecodeAll(b, 256<<10, 8<<20)
		if len(out) > 256<<10 {
			t.Fatalf("decoded %d bytes past the limit", len(out))
		}
	})
}

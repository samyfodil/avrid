package brotli

import (
	"bufio"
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
	br   []byte
	size int
	sum  string
}

// fixtures are streams made by the reference encoder, plus hand-made ones
// that reach every dictionary transform and a metadata block; testdata/sums
// holds the length and SHA-256 of what each decodes to.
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
		br, err := os.ReadFile(filepath.Join("testdata", fields[0]+".br"))
		if err != nil {
			t.Fatal(err)
		}
		fs = append(fs, fixture{fields[0], br, size, fields[2]})
	}
	if len(fs) == 0 {
		t.Fatal("no fixtures")
	}
	return fs
}

func TestDictionary(t *testing.T) {
	if len(dictionary) != 122784 || dictOffset[24]+24<<dictBits[24] != len(dictionary) {
		t.Fatalf("dictionary is %d bytes, offsets end at %d", len(dictionary), dictOffset[24]+24<<dictBits[24])
	}
}

func TestDecode(t *testing.T) {
	for _, f := range fixtures(t) {
		t.Run(f.name, func(t *testing.T) {
			out := make([]byte, f.size+10)
			n, err := Decode(f.br, out)
			if err != nil {
				t.Fatal(err)
			}
			if n != f.size {
				t.Fatalf("decoded %d bytes, want %d", n, f.size)
			}
			sum := sha256.Sum256(out[:n])
			if hex.EncodeToString(sum[:]) != f.sum {
				t.Fatal("decoded data differs")
			}
			if f.size > 0 {
				if _, err := Decode(f.br, out[:f.size-1]); err != errTooMuch {
					t.Errorf("short output: %v", err)
				}
			}
			all, err := DecodeAll(f.br, f.size)
			if sum := sha256.Sum256(all); err != nil || hex.EncodeToString(sum[:]) != f.sum {
				t.Errorf("DecodeAll: %d bytes, %v", len(all), err)
			}
			if f.size > 0 {
				if _, err := DecodeAll(f.br, f.size-1); err != errTooMuch {
					t.Errorf("DecodeAll past its limit: %v", err)
				}
			}
			for _, cut := range []int{len(f.br) - 1, len(f.br) / 2, 1, 0} {
				if cut < 0 || cut >= len(f.br) || len(f.br) == 1 {
					continue
				}
				if _, err := Decode(f.br[:cut], out); err == nil {
					t.Errorf("stream cut to %d of %d bytes decoded", cut, len(f.br))
				}
			}
		})
	}
}

func BenchmarkDecode(b *testing.B) {
	for _, f := range fixtures(b) {
		if !strings.HasPrefix(f.name, "text-q11") && f.name != "ahem-font" {
			continue
		}
		b.Run(f.name, func(b *testing.B) {
			out := make([]byte, f.size)
			b.SetBytes(int64(f.size))
			for b.Loop() {
				if _, err := Decode(f.br, out); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func FuzzDecode(f *testing.F) {
	for _, x := range fixtures(f) {
		f.Add(x.br)
	}
	out := make([]byte, 256<<10)
	f.Fuzz(func(t *testing.T, b []byte) {
		n, _ := Decode(b, out)
		if n < 0 || n > len(out) {
			t.Fatalf("n = %d", n)
		}
	})
}

package imgdec

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWebP decodes testdata/webp's images, made by libwebp 1.3.2 through
// Pillow, and checks them against the straight RGBA libwebp decodes each
// .rgba file from (a width and height as little-endian words, then the
// pixels), and, premultiplied as libwebp's rgbA mode does, against Decode.
func TestWebP(t *testing.T) { checkWebPDir(t, "testdata/webp") }

func checkWebPDir(t *testing.T, dir string) {
	files, err := filepath.Glob(filepath.Join(dir, "*.webp"))
	if err != nil || len(files) == 0 {
		t.Fatal("no WebP files in", dir, err)
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(strings.TrimSuffix(f, ".webp") + ".rgba")
			if err != nil {
				t.Fatal(err)
			}
			w, h := int(binary.LittleEndian.Uint32(want)), int(binary.LittleEndian.Uint32(want[4:]))
			want = want[8:]
			out, scratch, done := newArenas(t, 1<<30)
			defer done()
			img, err := DecodeStraight(src, out, scratch, 1<<26)
			if err != nil {
				t.Fatal(err)
			}
			if int(img.W) != w || int(img.H) != h {
				t.Fatalf("size %dx%d, want %dx%d", img.W, img.H, w, h)
			}
			s := img.Stride()
			all := out.Memory().Slice(img.Pix, uint32(s*h))
			compareRGBA(t, "straight", all, s, want, w, h)

			for i := 0; i < len(want); i += 4 {
				if a := uint32(want[i+3]); a != 255 {
					for c := range 3 {
						want[i+c] = uint8(uint32(want[i+c]) * (a * 32897) >> 23)
					}
				}
			}
			got, err := ours(t, src, false)
			if err != nil {
				t.Fatal(err)
			}
			compareRGBA(t, "premultiplied", got.pix, 4*w, want, w, h)
		})
	}
}

func compareRGBA(t *testing.T, what string, got []byte, stride int, want []byte, w, h int) {
	t.Helper()
	bad := 0
	for y := range h {
		g, e := got[y*stride:y*stride+4*w], want[4*w*y:4*w*(y+1)]
		if bytes.Equal(g, e) {
			continue
		}
		for x := range w {
			if !bytes.Equal(g[4*x:4*x+4], e[4*x:4*x+4]) {
				if bad < 5 {
					t.Errorf("%s (%d,%d): %v, want %v", what, x, y, g[4*x:4*x+4], e[4*x:4*x+4])
				}
				bad++
			}
		}
	}
	if bad > 0 {
		t.Errorf("%s: %d of %d pixels differ", what, bad, w*h)
	}
}

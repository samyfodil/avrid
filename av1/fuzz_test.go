package av1

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

// fuzzSeeds is the first temporal units of the test streams, each
// prefixed by its 16-bit length.
func fuzzSeeds(f *testing.F, units int) {
	files, _ := filepath.Glob("testdata/*.ivf")
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			f.Fatal(err)
		}
		var seed []byte
		for i, tu := range ivfFrames(b) {
			if i == units || len(tu) > 0xffff {
				break
			}
			seed = binary.LittleEndian.AppendUint16(seed, uint16(len(tu)))
			seed = append(seed, tu...)
		}
		f.Add(seed)
	}
}

// FuzzParse feeds temporal units, each prefixed by its 16-bit length, to
// a Parser, which must not panic whatever they hold.
func FuzzParse(f *testing.F) {
	fuzzSeeds(f, 6)
	f.Fuzz(func(t *testing.T, b []byte) {
		p := Parser{MaxPixels: 1 << 20}
		for len(b) >= 2 {
			n := min(int(binary.LittleEndian.Uint16(b)), len(b)-2)
			p.Parse(b[2:2+n], func(fr *Frame) error {
				h := fr.Header
				if len(fr.Tiles) > 0 && len(fr.Tiles) != h.Tile.Cols*h.Tile.Rows {
					t.Fatalf("%d tiles of %d×%d", len(fr.Tiles), h.Tile.Cols, h.Tile.Rows)
				}
				return nil
			})
			b = b[2+n:]
		}
	})
}

// FuzzDecode feeds temporal units, each prefixed by its 16-bit length, to
// a Decoder in bounded page memory, which must not panic whatever they
// hold. A unit of length 0 flushes the decoder, one of 1 resets it.
func FuzzDecode(f *testing.F) {
	fuzzSeeds(f, 4)
	f.Fuzz(func(t *testing.T, b []byte) {
		mem, err := pagemem.New(1 << 28)
		if err != nil {
			t.Fatal(err)
		}
		defer mem.Close()
		d := Decoder{MaxPixels: 1 << 16, FrameThreads: 2, Memory: mem}
		for i := 0; len(b) >= 2; i++ {
			n := min(int(binary.LittleEndian.Uint16(b)), len(b)-2)
			switch n {
			case 0:
				d.Flush()
			case 1:
				d.Reset()
			default:
				func() {
					defer func() {
						if r := recover(); r != nil {
							if e, ok := r.(error); !ok || !errors.Is(e, pagemem.ErrOutOfMemory) {
								panic(r)
							}
						}
					}()
					d.decode(b[2:2+n], int64(i))
				}()
			}
			b = b[2+n:]
		}
		d.Release()
	})
}

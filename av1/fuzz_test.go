package av1

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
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

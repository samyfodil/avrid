package h264

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// FuzzDecode feeds access units, each prefixed by its 16-bit length, to a
// decoder bounded to small pictures, without Decode's recovery so that a
// panic fails.
func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.264")
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			f.Fatal(err)
		}
		var seed []byte
		for i, au := range accessUnits(b) {
			if i == 4 || len(au) > 0xffff {
				break
			}
			seed = binary.LittleEndian.AppendUint16(seed, uint16(len(au)))
			seed = append(seed, au...)
		}
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		d := Decoder{maxPixels: 1 << 16}
		d.init()
		for len(b) >= 2 {
			n := min(int(binary.LittleEndian.Uint16(b)), len(b)-2)
			d.nOut = 0
			if d.decodeAU(b[2:2+n]) != nil {
				d.recoverState()
			}
			b = b[2+n:]
		}
		d.Flush()
	})
}

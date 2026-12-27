package vp9

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

// BenchmarkDecode decodes the IVF clips VP9_BENCH lists, separated by
// commas: those it takes are too big to keep in testdata.
func BenchmarkDecode(b *testing.B) {
	list := os.Getenv("VP9_BENCH")
	if list == "" {
		b.Skip("VP9_BENCH lists no clips")
	}
	for _, path := range strings.Split(list, ",") {
		data, err := os.ReadFile(path)
		if err != nil {
			b.Fatal(err)
		}
		var packets [][]byte
		for p := 32; p+12 <= len(data); {
			n := int(binary.LittleEndian.Uint32(data[p:]))
			packets = append(packets, data[p+12:p+12+n])
			p += 12 + n
		}
		b.Run(strings.TrimSuffix(filepath.Base(path), ".ivf"), func(b *testing.B) {
			mem, err := pagemem.New(1 << 30)
			if err != nil {
				b.Fatal(err)
			}
			d := Decoder{Memory: mem}
			frames := 0
			decode := func() {
				for i, pk := range packets {
					if err := d.Decode(pk, int64(i)); err != nil {
						b.Fatal(err)
					}
					frames += d.Frames()
				}
				d.Reset()
			}
			decode()
			frames = 0
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				decode()
			}
			b.ReportMetric(float64(frames)/b.Elapsed().Seconds(), "frames/s")
			b.ReportMetric(0, "ns/op")
		})
	}
}

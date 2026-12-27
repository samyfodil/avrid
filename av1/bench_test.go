package av1

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

// BenchmarkDecode decodes the IVF clips AV1_BENCH lists, separated by
// commas: those it takes are too big to keep in testdata.
func BenchmarkDecode(b *testing.B) {
	list := os.Getenv("AV1_BENCH")
	if list == "" {
		b.Skip("AV1_BENCH lists no clips")
	}
	for _, path := range strings.Split(list, ",") {
		units := clipUnits(b, path)
		b.Run(strings.TrimSuffix(filepath.Base(path), ".ivf"), func(b *testing.B) {
			mem, err := pagemem.New(1 << 31)
			if err != nil {
				b.Fatal(err)
			}
			defer mem.Close()
			d := Decoder{Memory: mem}
			frames := 0
			decode := func() {
				for i, tu := range units {
					if err := d.Decode(tu, int64(i)); err != nil {
						b.Fatal(err)
					}
					frames += d.Frames()
				}
				d.Flush()
				frames += d.Frames()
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

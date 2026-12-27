package h264

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

// BenchmarkDecode decodes the Annex B clips H264_BENCH lists, separated
// by commas: those it takes are too big to keep in testdata.
func BenchmarkDecode(b *testing.B) {
	list := os.Getenv("H264_BENCH")
	if list == "" {
		b.Skip("H264_BENCH lists no clips")
	}
	for _, path := range strings.Split(list, ",") {
		data, err := os.ReadFile(path)
		if err != nil {
			b.Fatal(err)
		}
		aus := accessUnits(data)
		b.Run(strings.TrimSuffix(filepath.Base(path), ".264"), func(b *testing.B) {
			mem, err := pagemem.New(1 << 30)
			if err != nil {
				b.Fatal(err)
			}
			d := Decoder{Memory: mem}
			frames := 0
			decode := func() {
				for i, au := range aus {
					if err := d.Decode(au, int64(i)); err != nil && err != ErrNoFrame {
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

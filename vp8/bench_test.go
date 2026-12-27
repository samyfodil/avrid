package vp8

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

// BenchmarkDecode decodes the IVF clips VP8_BENCH lists, separated by
// commas: those it takes are too big to keep in testdata.
func BenchmarkDecode(b *testing.B) {
	list := os.Getenv("VP8_BENCH")
	if list == "" {
		b.Skip("VP8_BENCH lists no clips")
	}
	for _, path := range strings.Split(list, ",") {
		data, err := os.ReadFile(path)
		if err != nil {
			b.Fatal(err)
		}
		frames := ivfFrames(b, data)
		b.Run(strings.TrimSuffix(filepath.Base(path), ".ivf"), func(b *testing.B) {
			mem, err := pagemem.New(1 << 30)
			if err != nil {
				b.Fatal(err)
			}
			d := Decoder{Arena: pagemem.NewArena(mem)}
			decode := func() {
				for _, f := range frames {
					if _, _, err := d.Decode(f); err != nil {
						b.Fatal(err)
					}
				}
			}
			decode()
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				decode()
			}
			b.ReportMetric(float64(b.N*len(frames))/b.Elapsed().Seconds(), "frames/s")
			b.ReportMetric(0, "ns/op")
		})
	}
}

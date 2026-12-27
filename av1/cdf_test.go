package av1

import (
	"testing"
	"unsafe"
)

// TestDefaultCdfs checks that each default CDF decreases to the 0 that
// stands for the spec's 32768, followed by a zero count.
func TestDefaultCdfs(t *testing.T) {
	for q := range 4 {
		c := defaultCdfs
		c.initCoef([]int{0, 40, 100, 200}[q])
		u := (*[unsafe.Sizeof(cdfs{}) / 2]uint16)(unsafe.Pointer(&c))
		prev := -1
		for _, o := range cdfCounts {
			if u[o] != 0 || u[o-1] != 0 {
				t.Fatalf("array ending at %d: count %d, last %d", o, u[o], u[o-1])
			}
			for i := int(o) - 2; i > prev && i >= 0; i-- {
				if u[i] < u[i+1] || u[i] > 32768 {
					t.Fatalf("array ending at %d not decreasing at %d", o, i)
				}
			}
			prev = int(o)
		}
		if prev != len(u)-1 {
			t.Fatalf("last count at %d of %d", prev, len(u))
		}
	}
}

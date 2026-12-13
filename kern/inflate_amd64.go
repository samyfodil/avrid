package kern

import "golang.org/x/sys/cpu"

// inflateBMI2 selects inflateCodesBMI2, which shifts and masks with BMI2.
var inflateBMI2 = cpu.X86.HasBMI2

//go:noescape
func inflateCodesBMI2(s *InflateState, in, out []byte, lit, dist []uint32, end int) int

func inflateKernel(s *InflateState, in, out []byte, lit, dist []uint32, end int) int {
	if inflateBMI2 {
		return inflateCodesBMI2(s, in, out, lit, dist, end)
	}
	return inflateCodes(s, in, out, lit, dist, end)
}

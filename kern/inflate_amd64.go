package kern

import "golang.org/x/sys/cpu"

// inflateAsm selects the kernel, which shifts with BMI2 and repeats
// short-distance matches with SSSE3 shuffles.
var inflateAsm = cpu.X86.HasBMI2 && cpu.X86.HasSSSE3

// inflateKernel is inflateFastRef in assembly.
//
//go:noescape
func inflateKernel(s *InflateState, in, out []byte, lit *[InflateLitSize]uint32, dist *[InflateDistSize]uint32, end int) int

//go:build !amd64

package kern

const inflateAsm = false

func inflateKernel(s *InflateState, in, out []byte, lit *[InflateLitSize]uint32, dist *[InflateDistSize]uint32, end int) int {
	panic("unreachable")
}

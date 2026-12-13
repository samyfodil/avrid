//go:build !amd64 && !arm64

package kern

func inflateKernel(s *InflateState, in, out []byte, lit, dist []uint32, end int) int {
	return inflateCodesRef(s, in, out, lit, dist, end)
}

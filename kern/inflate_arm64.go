package kern

func inflateKernel(s *InflateState, in, out []byte, lit, dist []uint32, end int) int {
	return inflateCodes(s, in, out, lit, dist, end)
}

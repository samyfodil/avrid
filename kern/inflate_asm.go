//go:build amd64 || arm64

package kern

// inflateCodes is inflateCodesRef's kernel.
//
//go:noescape
func inflateCodes(s *InflateState, in, out []byte, lit, dist []uint32, end int) int

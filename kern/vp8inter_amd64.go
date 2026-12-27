package kern

// vp8InterAsm reports whether VP8SixTap and VP8Bilinear run their kernels,
// which take AVX2.
func vp8InterAsm() bool { return avx2 }

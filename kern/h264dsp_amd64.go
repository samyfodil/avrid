package kern

// h264DSPAsm selects the H.264 transform and deblocking kernels, which
// need AVX2.
func h264DSPAsm() bool { return avx2 }

package kern

// h264MCAsm reports whether the H.264 motion compensation kernels run:
// they need AVX2.
func h264MCAsm() bool { return avx2 }

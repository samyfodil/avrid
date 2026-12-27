package kern

// vp9MCAsm reports whether the VP9 motion compensation kernels run: they
// need AVX2.
func vp9MCAsm() bool { return avx2 }

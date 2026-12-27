package kern

// vp9MCAsm reports whether the VP9 motion compensation kernels run: they
// need AVX2.
func vp9MCAsm() bool { return avx2 }

// vp9LFAsm reports whether the VP9 loop filter kernel runs: it needs
// AVX2.
func vp9LFAsm() bool { return avx2 }

// vp9IdctAsm reports whether the VP9 inverse DCT kernels run: they need
// AVX2.
func vp9IdctAsm() bool { return avx2 }

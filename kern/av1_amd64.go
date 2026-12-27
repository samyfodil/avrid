package kern

// av1Asm reports whether the AV1 kernels run: they need AVX2.
func av1Asm() bool { return avx2 }

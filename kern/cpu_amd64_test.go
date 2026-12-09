package kern

// withAVX2 runs f with the AVX2 kernels on or off, if the CPU has them.
func withAVX2(on bool, f func()) {
	saved := avx2
	avx2 = on && saved
	defer func() { avx2 = saved }()
	f()
}

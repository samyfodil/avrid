package kern

// withUnindexAsm runs f with VP8LUnindex's kernel on or off, if the CPU
// has SSSE3.
func withUnindexAsm(on bool, f func()) {
	saved := unindexAsm
	unindexAsm = on && saved
	defer func() { unindexAsm = saved }()
	f()
}

package kern

// withInflateAsm runs f with the inflate kernel, if the CPU has it, and
// then with the reference.
func withInflateAsm(f func()) {
	saved := inflateAsm
	defer func() { inflateAsm = saved }()
	f()
	inflateAsm = false
	f()
}

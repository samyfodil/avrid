//go:build !amd64

package kern

func withInflateAsm(f func()) { f() }

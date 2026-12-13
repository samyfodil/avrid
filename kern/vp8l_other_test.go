//go:build !amd64

package kern

func withUnindexAsm(on bool, f func()) { f() }

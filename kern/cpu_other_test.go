//go:build !amd64

package kern

func withAVX2(on bool, f func()) { f() }

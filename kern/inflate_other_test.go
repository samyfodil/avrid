//go:build !amd64

package kern

func withInflateBMI2(on bool, f func()) { f() }

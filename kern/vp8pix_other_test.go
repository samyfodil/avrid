//go:build !amd64

package kern

func withVP8IDCTAsm(on bool, f func()) { f() }

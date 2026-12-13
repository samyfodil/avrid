package kern

// withVP8IDCTAsm runs f with VP8IDCT's SSE4.1 kernel on or off, if the CPU
// has SSE4.1.
func withVP8IDCTAsm(on bool, f func()) {
	saved := vp8idctAsm
	vp8idctAsm = on && saved
	defer func() { vp8idctAsm = saved }()
	f()
}

//go:build !amd64 && !arm64

package kern

const vp8FilterAsm = false

func vp8FilterY(p *byte, stride, edges, limit, ilevel, hev int) { panic("unreachable") }

func vp8FilterUV(u, v *byte, stride, edges, limit, ilevel, hev int) { panic("unreachable") }

func vp8SimpleY(p *byte, stride, edges, limit int) { panic("unreachable") }

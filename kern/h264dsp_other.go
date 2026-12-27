//go:build !amd64 && !arm64

package kern

func h264DSPAsm() bool { return false }

func h264DeblockLumaH(p *byte, xs, alpha, beta int, tc0 *[4]int8) { panic("unreachable") }

func h264DeblockLumaV(p *byte, ys, alpha, beta int, tc0 *[4]int8) { panic("unreachable") }

func h264DeblockLumaIntraH(p *byte, xs, alpha, beta, alpha2 int) { panic("unreachable") }

func h264DeblockLumaIntraV(p *byte, ys, alpha, beta, alpha2 int) { panic("unreachable") }

func h264DeblockChromaH(p *byte, xs, alpha, beta int, tc0 *[4]int8) { panic("unreachable") }

func h264DeblockChromaV(p *byte, ys, alpha, beta int, tc0 *[4]int8) { panic("unreachable") }

func h264DeblockChromaIntraH(p *byte, xs, alpha, beta int) { panic("unreachable") }

func h264DeblockChromaIntraV(p *byte, ys, alpha, beta int) { panic("unreachable") }

func h264IDCT4(dst *byte, stride int, c *[16]int32) { panic("unreachable") }

func h264IDCT8(dst *byte, stride int, c *[64]int32) { panic("unreachable") }

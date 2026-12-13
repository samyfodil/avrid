package kern

import "golang.org/x/sys/cpu"

// vp8idctAsm selects VP8IDCT's kernel, which multiplies with SSE4.1's PMULLD.
var vp8idctAsm = cpu.X86.HasSSE41

package kern

import "golang.org/x/sys/cpu"

// unindexAsm selects VP8LUnindex's kernel, which looks colors up with
// SSSE3's PSHUFB.
var unindexAsm = cpu.X86.HasSSSE3

const selectAsm = true

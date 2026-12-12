package kern

import "golang.org/x/sys/cpu"

// avx2 selects the kernels with 32-byte vectors, read by the assembly.
var avx2 = cpu.X86.HasAVX2

// colorAsm selects ColorMatrix's kernel, which needs SSE4.1.
var colorAsm = cpu.X86.HasSSE41

// colorWide selects ColorMatrix's 8-pixel kernel, which gathers with AVX2.
var colorWide = avx2

const colorBlock = 8

// expandAsm selects ExpandRGB's kernel, which shuffles with SSSE3.
var expandAsm = cpu.X86.HasSSSE3

// adlerAsm selects Adler32's kernel, which needs AVX2.
var adlerAsm = avx2

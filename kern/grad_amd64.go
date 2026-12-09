package kern

import "golang.org/x/sys/cpu"

// gradAsm selects GradientRow's kernel, which needs AVX2 and FMA3.
var gradAsm = cpu.X86.HasAVX2 && cpu.X86.HasFMA

// gradRow8 takes n pixels, a multiple of 8.
//
//go:noescape
func gradRow8(dst *byte, ts, ds *float32, n int, gd *Grad, over bool)

// gradTs8 takes n positions, a multiple of 8.
//
//go:noescape
func gradTs8(ts *float32, n int, x int32, a, b, vv float32, radial bool)

// coverMask8 takes n pixels, a multiple of 8.
//
//go:noescape
func coverMask8(mask *byte, acc *uint16, cov *float32, n int, k *[4]float32)

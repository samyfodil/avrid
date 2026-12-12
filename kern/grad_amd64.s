#include "textflag.h"

// AVX2 and FMA3, 8 pixels at a time: s, the stop and the color in floats
// one channel to a vector, packed back to RGBA bytes.

DATA gradInv255<>+0(SB)/8, $0x3b8080813b808081
DATA gradInv255<>+8(SB)/8, $0x3b8080813b808081
DATA gradInv255<>+16(SB)/8, $0x3b8080813b808081
DATA gradInv255<>+24(SB)/8, $0x3b8080813b808081
GLOBL gradInv255<>(SB), RODATA|NOPTR, $32

DATA grad255<>+0(SB)/8, $0x437f0000437f0000
DATA grad255<>+8(SB)/8, $0x437f0000437f0000
DATA grad255<>+16(SB)/8, $0x437f0000437f0000
DATA grad255<>+24(SB)/8, $0x437f0000437f0000
GLOBL grad255<>(SB), RODATA|NOPTR, $32

DATA gradMagic<>+0(SB)/8, $0x4b0000004b000000
DATA gradMagic<>+8(SB)/8, $0x4b0000004b000000
DATA gradMagic<>+16(SB)/8, $0x4b0000004b000000
DATA gradMagic<>+24(SB)/8, $0x4b0000004b000000
GLOBL gradMagic<>(SB), RODATA|NOPTR, $32

DATA gradByte<>+0(SB)/8, $0x000000ff000000ff
DATA gradByte<>+8(SB)/8, $0x000000ff000000ff
DATA gradByte<>+16(SB)/8, $0x000000ff000000ff
DATA gradByte<>+24(SB)/8, $0x000000ff000000ff
GLOBL gradByte<>(SB), RODATA|NOPTR, $32

DATA gradSeven<>+0(SB)/8, $0x0000000700000007
DATA gradSeven<>+8(SB)/8, $0x0000000700000007
DATA gradSeven<>+16(SB)/8, $0x0000000700000007
DATA gradSeven<>+24(SB)/8, $0x0000000700000007
GLOBL gradSeven<>(SB), RODATA|NOPTR, $32

DATA gradOne<>+0(SB)/8, $0x3f8000003f800000
DATA gradOne<>+8(SB)/8, $0x3f8000003f800000
DATA gradOne<>+16(SB)/8, $0x3f8000003f800000
DATA gradOne<>+24(SB)/8, $0x3f8000003f800000
GLOBL gradOne<>(SB), RODATA|NOPTR, $32

DATA gradLanes<>+0(SB)/8, $0x0000000100000000
DATA gradLanes<>+8(SB)/8, $0x0000000300000002
DATA gradLanes<>+16(SB)/8, $0x0000000500000004
DATA gradLanes<>+24(SB)/8, $0x0000000700000006
GLOBL gradLanes<>(SB), RODATA|NOPTR, $32

DATA gradHalf<>+0(SB)/8, $0x3f0000003f000000
DATA gradHalf<>+8(SB)/8, $0x3f0000003f000000
DATA gradHalf<>+16(SB)/8, $0x3f0000003f000000
DATA gradHalf<>+24(SB)/8, $0x3f0000003f000000
GLOBL gradHalf<>(SB), RODATA|NOPTR, $32

DATA gradEight<>+0(SB)/8, $0x0000000800000008
DATA gradEight<>+8(SB)/8, $0x0000000800000008
DATA gradEight<>+16(SB)/8, $0x0000000800000008
DATA gradEight<>+24(SB)/8, $0x0000000800000008
GLOBL gradEight<>(SB), RODATA|NOPTR, $32

// Skia's stages from Oklab to sRGB, as scalars to broadcast.
DATA gradK<>+0(SB)/4, $0x3ecaecc9
DATA gradK<>+4(SB)/4, $0x3e5cfba9
DATA gradK<>+8(SB)/4, $0x3dd8308c
DATA gradK<>+12(SB)/4, $0x3d82c5fa
DATA gradK<>+16(SB)/4, $0x3db7437b
DATA gradK<>+20(SB)/4, $0x3fa54f66
DATA gradK<>+24(SB)/4, $0x408274ab
DATA gradK<>+28(SB)/4, $0x4053b18c
DATA gradK<>+32(SB)/4, $0x3e6c8362
DATA gradK<>+36(SB)/4, $0xbfa25c2d
DATA gradK<>+40(SB)/4, $0x40270644
DATA gradK<>+44(SB)/4, $0x3eaec16a
DATA gradK<>+48(SB)/4, $0xbb897f53
DATA gradK<>+52(SB)/4, $0x3f34133e
DATA gradK<>+56(SB)/4, $0x3fda931e
DATA gradK<>+60(SB)/4, $0x3b4d2e31
DATA gradK<>+64(SB)/4, $0x414eb852
DATA gradK<>+68(SB)/4, $0x3f919280
DATA gradK<>+72(SB)/4, $0x3ed55555
DATA gradK<>+76(SB)/4, $0xbd612800
DATA gradK<>+80(SB)/4, $0x34000000
DATA gradK<>+84(SB)/4, $0x42f87377
DATA gradK<>+88(SB)/4, $0x3fbfbf75
DATA gradK<>+92(SB)/4, $0x3eb444f9
DATA gradK<>+96(SB)/4, $0x3fdce9a3
DATA gradK<>+100(SB)/4, $0x42f28c51
DATA gradK<>+104(SB)/4, $0x3fbebc8d
DATA gradK<>+108(SB)/4, $0x41ddd2fe
DATA gradK<>+112(SB)/4, $0x409af5f8
DATA gradK<>+116(SB)/4, $0x4b000000
DATA gradK<>+120(SB)/4, $0x4eff0000
DATA gradK<>+124(SB)/4, $0x7f800000
DATA gradK<>+128(SB)/4, $0x47800000
DATA gradK<>+132(SB)/4, $0x80000000
DATA gradK<>+136(SB)/4, $0x0000ffff
DATA gradK<>+140(SB)/4, $0x007fffff
DATA gradK<>+144(SB)/4, $0x3f000000
GLOBL gradK<>(SB), RODATA|NOPTR, $148

#define kL1 gradK<>+0(SB)
#define kL2 gradK<>+4(SB)
#define kM1 gradK<>+8(SB)
#define kM2 gradK<>+12(SB)
#define kS1 gradK<>+16(SB)
#define kS2 gradK<>+20(SB)
#define kR1 gradK<>+24(SB)
#define kR2 gradK<>+28(SB)
#define kR3 gradK<>+32(SB)
#define kG1 gradK<>+36(SB)
#define kG2 gradK<>+40(SB)
#define kG3 gradK<>+44(SB)
#define kB1 gradK<>+48(SB)
#define kB2 gradK<>+52(SB)
#define kB3 gradK<>+56(SB)
#define kD gradK<>+60(SB)
#define kC gradK<>+64(SB)
#define kA gradK<>+68(SB)
#define kY gradK<>+72(SB)
#define kE gradK<>+76(SB)
#define kInv23 gradK<>+80(SB)
#define kLog0 gradK<>+84(SB)
#define kLog1 gradK<>+88(SB)
#define kLog2 gradK<>+92(SB)
#define kLog3 gradK<>+96(SB)
#define kExp0 gradK<>+100(SB)
#define kExp1 gradK<>+104(SB)
#define kExp2 gradK<>+108(SB)
#define kExp3 gradK<>+112(SB)
#define k2p23 gradK<>+116(SB)
#define kMaxBits gradK<>+120(SB)
#define kInf gradK<>+124(SB)
#define k65536 gradK<>+128(SB)
#define kSign gradK<>+132(SB)
#define kLo16 gradK<>+136(SB)
#define kMant gradK<>+140(SB)
#define kHalfExp gradK<>+144(SB)

// UNORM(V, M) turns the floats of V into 8-bit values, each in the low
// byte of its lane: 0 unless above 0, else min(v, 1)*255 rounded to even.
#define UNORM(V, M) \
	VCMPPS  $0x1e, Y15, V, M; \
	VMINPS  Y14, V, V; \
	VMULPS  grad255<>(SB), V, V; \
	VADDPS  gradMagic<>(SB), V, V; \
	VANDPS  M, V, V; \
	VANDPS  gradByte<>(SB), V, V

// POWF(X) sets Y3 to approx_powf(X, kY), Skia's x^y from approximations
// of log2 and exp2 that work on the float's bits; Y8-Y11 are scratch.
#define POWF(X) \
	VPSRLD  $16, X, Y9; \
	VCVTDQ2PS Y9, Y9; \
	VBROADCASTSS k65536, Y8; \
	VMULPS  Y8, Y9, Y9; \
	VPBROADCASTD kLo16, Y10; \
	VPAND   Y10, X, Y10; \
	VCVTDQ2PS Y10, Y10; \
	VADDPS  Y10, Y9, Y9; \
	VBROADCASTSS kInv23, Y8; \
	VMULPS  Y8, Y9, Y9; \
	VPBROADCASTD kMant, Y10; \
	VPAND   Y10, X, Y10; \
	VPBROADCASTD kHalfExp, Y11; \
	VPOR    Y11, Y10, Y10; \
	VBROADCASTSS kLog0, Y8; \
	VSUBPS  Y8, Y9, Y9; \
	VBROADCASTSS kLog1, Y8; \
	VFNMADD231PS Y8, Y10, Y9; \
	VBROADCASTSS kLog2, Y8; \
	VADDPS  Y8, Y10, Y10; \
	VBROADCASTSS kLog3, Y8; \
	VDIVPS  Y10, Y8, Y10; \
	VSUBPS  Y10, Y9, Y9; \
	VBROADCASTSS kY, Y8; \
	VMULPS  Y8, Y9, Y9; \
	VROUNDPS $1, Y9, Y10; \
	VSUBPS  Y10, Y9, Y10; \
	VBROADCASTSS kExp0, Y8; \
	VADDPS  Y8, Y9, Y9; \
	VBROADCASTSS kExp1, Y8; \
	VFNMADD231PS Y8, Y10, Y9; \
	VBROADCASTSS kExp3, Y8; \
	VSUBPS  Y10, Y8, Y10; \
	VBROADCASTSS kExp2, Y8; \
	VDIVPS  Y10, Y8, Y10; \
	VADDPS  Y10, Y9, Y9; \
	VBROADCASTSS k2p23, Y8; \
	VMULPS  Y8, Y9, Y9; \
	VMAXPS  Y9, Y15, Y9; \
	VBROADCASTSS kMaxBits, Y8; \
	VMINPS  Y9, Y8, Y9; \
	VCMPPS  $7, Y9, Y9, Y10; \
	VCVTPS2DQ Y9, Y9; \
	VANDPS  Y10, Y9, Y3; \
	VCMPPS  $0, Y15, X, Y10; \
	VCMPPS  $0, Y14, X, Y11; \
	VORPS   Y11, Y10, Y10; \
	VBLENDVPS Y10, X, Y3, Y3

// CURVE(V) takes V through skcms's inverse sRGB transfer function, as
// Skia's parametric stage does, mirrored for negative values; Y0-Y3 and
// Y8-Y13 are scratch.
#define CURVE(V) \
	VPBROADCASTD kSign, Y13; \
	VANDPS  Y13, V, Y12; \
	VCMPPS  $0x11, Y15, V, Y0; \
	VANDPS  Y13, Y0, Y0; \
	VXORPS  Y0, V, V; \
	VBROADCASTSS kC, Y8; \
	VMOVAPS Y15, Y1; \
	VFMADD231PS Y8, V, Y1; \
	VBROADCASTSS kA, Y8; \
	VMOVAPS Y15, Y2; \
	VFMADD231PS Y8, V, Y2; \
	POWF(Y2); \
	VBROADCASTSS kE, Y8; \
	VADDPS  Y8, Y3, Y3; \
	VBROADCASTSS kD, Y8; \
	VCMPPS  $0x12, Y8, V, Y0; \
	VBLENDVPS Y0, Y1, Y3, V; \
	VXORPS  Y12, V, V

// func gradRow8(dst *byte, ts, ds *float32, cov *byte, n int, gd *Grad, over bool)
TEXT ·gradRow8(SB), NOSPLIT, $0-49
	MOVQ    dst+0(FP), DI
	MOVQ    ts+8(FP), SI
	MOVQ    ds+16(FP), DX
	MOVQ    cov+24(FP), R14
	MOVQ    n+32(FP), CX
	MOVQ    gd+40(FP), BX
	MOVBLZX over+48(FP), R10
	MOVL    608(BX), R8 // Wrap
	MOVL    612(BX), R9 // Stage
	MOVL    616(BX), R11 // N
	MOVL    620(BX), R12 // Unpremul
	VMOVUPS gradOne<>(SB), Y14
	VXORPS  Y15, Y15, Y15

grad_loop:
	TESTQ   CX, CX
	JZ      grad_done
	VMOVUPS (SI), Y0
	VSUBPS  0(BX), Y0, Y0
	VMULPS  32(BX), Y0, Y0
	CMPL    R8, $2
	JNE     grad_clamp
	VROUNDPS $1, Y0, Y1
	VSUBPS  Y1, Y0, Y0
	JMP     grad_clamp1

grad_clamp:
	CMPL    R8, $1
	JNE     grad_stage

grad_clamp1:
	VMAXPS  Y0, Y15, Y0 // NaN stays
	VMINPS  Y0, Y14, Y0

grad_stage:
	VPXOR   Y1, Y1, Y1
	CMPL    R9, $1
	JEQ     grad_even
	JA      grad_color
	MOVQ    $1, AX
	LEAQ    (96+32)(BX), R13

grad_count:
	CMPQ    AX, R11
	JAE     grad_color
	VCMPPS  $0x1d, (R13), Y0, Y2 // s >= Ts[k]
	VPSUBD  Y2, Y1, Y1
	ADDQ    $32, R13
	INCQ    AX
	JMP     grad_count

grad_even:
	VMULPS  64(BX), Y0, Y1
	VCVTTPS2DQ Y1, Y1
	VPMINUD gradSeven<>(SB), Y1, Y1

grad_color:
	VPERMPS 352(BX), Y1, Y4
	VPERMPS 480(BX), Y1, Y3
	VFMADD213PS Y3, Y0, Y4
	VPERMPS 384(BX), Y1, Y5
	VPERMPS 512(BX), Y1, Y3
	VFMADD213PS Y3, Y0, Y5
	VPERMPS 416(BX), Y1, Y6
	VPERMPS 544(BX), Y1, Y3
	VFMADD213PS Y3, Y0, Y6
	VPERMPS 448(BX), Y1, Y7
	VPERMPS 576(BX), Y1, Y3
	VFMADD213PS Y3, Y0, Y7
	TESTL   R12, R12
	JZ      grad_space
	VMULPS  Y7, Y4, Y4
	VMULPS  Y7, Y5, Y5
	VMULPS  Y7, Y6, Y6

grad_space:
	CMPL    624(BX), $0
	JEQ     grad_dither
	CMPL    628(BX), $0
	JNE     grad_lab
	VDIVPS  Y7, Y14, Y0 // 1/alpha, 0 if infinite
	VBROADCASTSS kInf, Y8
	VCMPPS  $0x1d, Y8, Y0, Y1
	VANDNPS Y0, Y1, Y0
	VMULPS  Y0, Y4, Y4
	VMULPS  Y0, Y5, Y5
	VMULPS  Y0, Y6, Y6

grad_lab:
	VBROADCASTSS kL1, Y8
	VMULPS  Y8, Y5, Y0
	VADDPS  Y0, Y4, Y0
	VBROADCASTSS kL2, Y8
	VMULPS  Y8, Y6, Y1
	VADDPS  Y1, Y0, Y0 // l
	VBROADCASTSS kM1, Y8
	VMULPS  Y8, Y5, Y1
	VSUBPS  Y1, Y4, Y1
	VBROADCASTSS kM2, Y8
	VMULPS  Y8, Y6, Y2
	VSUBPS  Y2, Y1, Y1 // m
	VBROADCASTSS kS1, Y8
	VMULPS  Y8, Y5, Y2
	VSUBPS  Y2, Y4, Y2
	VBROADCASTSS kS2, Y8
	VMULPS  Y8, Y6, Y3
	VSUBPS  Y3, Y2, Y2 // s
	VMULPS  Y0, Y0, Y8
	VMULPS  Y0, Y8, Y0
	VMULPS  Y1, Y1, Y8
	VMULPS  Y1, Y8, Y1
	VMULPS  Y2, Y2, Y8
	VMULPS  Y2, Y8, Y2
	VBROADCASTSS kR1, Y8
	VMULPS  Y8, Y0, Y4
	VBROADCASTSS kR2, Y8
	VMULPS  Y8, Y1, Y9
	VSUBPS  Y9, Y4, Y4
	VBROADCASTSS kR3, Y8
	VMULPS  Y8, Y2, Y9
	VADDPS  Y9, Y4, Y4
	VBROADCASTSS kG1, Y8
	VMULPS  Y8, Y0, Y5
	VBROADCASTSS kG2, Y8
	VMULPS  Y8, Y1, Y9
	VADDPS  Y9, Y5, Y5
	VBROADCASTSS kG3, Y8
	VMULPS  Y8, Y2, Y9
	VSUBPS  Y9, Y5, Y5
	VBROADCASTSS kB1, Y8
	VMULPS  Y8, Y0, Y6
	VBROADCASTSS kB2, Y8
	VMULPS  Y8, Y1, Y9
	VSUBPS  Y9, Y6, Y6
	VBROADCASTSS kB3, Y8
	VMULPS  Y8, Y2, Y9
	VADDPS  Y9, Y6, Y6
	CURVE(Y4)
	CURVE(Y5)
	CURVE(Y6)
	CMPL    628(BX), $0
	JNE     grad_dither
	VMULPS  Y7, Y4, Y4
	VMULPS  Y7, Y5, Y5
	VMULPS  Y7, Y6, Y6

grad_dither:
	CMPL    632(BX), $0 // Faded
	JEQ     grad_dither1
	VMOVUPS 636(BX), Y8
	VMULPS  Y8, Y4, Y4
	VMULPS  Y8, Y5, Y5
	VMULPS  Y8, Y6, Y6
	VMULPS  Y8, Y7, Y7

grad_dither1:
	VCMPPS  $3, Y7, Y7, Y8 // alpha is NaN
	VMOVUPS (DX), Y2
	VFMADD231PS gradInv255<>(SB), Y2, Y4
	VFMADD231PS gradInv255<>(SB), Y2, Y5
	VFMADD231PS gradInv255<>(SB), Y2, Y6
	VMAXPS  Y4, Y15, Y4
	VMAXPS  Y5, Y15, Y5
	VMAXPS  Y6, Y15, Y6
	VMINPS  Y4, Y7, Y4
	VMINPS  Y5, Y7, Y5
	VMINPS  Y6, Y7, Y6
	VORPS   Y8, Y4, Y4
	VORPS   Y8, Y5, Y5
	VORPS   Y8, Y6, Y6
	TESTQ   R14, R14
	JZ      grad_over
	VPMOVZXBD (R14), Y9
	VPXOR   Y12, Y12, Y12
	VPCMPEQD Y12, Y9, Y12 // not covered: kept
	VCVTDQ2PS Y9, Y9
	VMULPS  gradInv255<>(SB), Y9, Y9
	VMULPS  Y9, Y4, Y4
	VMULPS  Y9, Y5, Y5
	VMULPS  Y9, Y6, Y6
	VMULPS  Y9, Y7, Y7
	ADDQ    $8, R14

grad_over:
	TESTQ   R10, R10
	JZ      grad_store
	VMOVDQU (DI), Y11
	VSUBPS  Y7, Y14, Y10 // 1 - alpha
	VPAND   gradByte<>(SB), Y11, Y9
	VCVTDQ2PS Y9, Y9
	VMULPS  gradInv255<>(SB), Y9, Y9
	VFMADD213PS Y4, Y10, Y9
	VMOVAPS Y9, Y4
	VPSRLD  $8, Y11, Y9
	VPAND   gradByte<>(SB), Y9, Y9
	VCVTDQ2PS Y9, Y9
	VMULPS  gradInv255<>(SB), Y9, Y9
	VFMADD213PS Y5, Y10, Y9
	VMOVAPS Y9, Y5
	VPSRLD  $16, Y11, Y9
	VPAND   gradByte<>(SB), Y9, Y9
	VCVTDQ2PS Y9, Y9
	VMULPS  gradInv255<>(SB), Y9, Y9
	VFMADD213PS Y6, Y10, Y9
	VMOVAPS Y9, Y6
	VPSRLD  $24, Y11, Y9
	VCVTDQ2PS Y9, Y9
	VMULPS  gradInv255<>(SB), Y9, Y9
	VFMADD213PS Y7, Y10, Y9
	VMOVAPS Y9, Y7

grad_store:
	UNORM(Y4, Y9)
	UNORM(Y5, Y9)
	UNORM(Y6, Y9)
	UNORM(Y7, Y9)
	VPSLLD  $8, Y5, Y5
	VPSLLD  $16, Y6, Y6
	VPSLLD  $24, Y7, Y7
	VPOR    Y5, Y4, Y4
	VPOR    Y7, Y6, Y6
	VPOR    Y6, Y4, Y4
	TESTQ   R14, R14
	JZ      grad_put
	VPBLENDVB Y12, Y11, Y4, Y4

grad_put:
	VMOVDQU Y4, (DI)
	ADDQ    $32, DI
	ADDQ    $32, SI
	ADDQ    $32, DX
	SUBQ    $8, CX
	JMP     grad_loop

grad_done:
	VZEROUPPER
	RET

// func gradTs8(ts *float32, n int, x int32, a, b, vv float32, radial bool)
TEXT ·gradTs8(SB), NOSPLIT, $0-33
	MOVQ    ts+0(FP), DI
	MOVQ    n+8(FP), CX
	MOVL    x+16(FP), R8
	VMOVD   R8, X0
	VPBROADCASTD X0, Y0
	VPADDD  gradLanes<>(SB), Y0, Y0 // columns
	VBROADCASTSS a+20(FP), Y1
	VBROADCASTSS b+24(FP), Y2
	VBROADCASTSS vv+28(FP), Y3
	MOVBLZX radial+32(FP), AX

ts_loop:
	TESTQ   CX, CX
	JZ      ts_done
	VCVTDQ2PS Y0, Y4
	VADDPS  gradHalf<>(SB), Y4, Y4
	VFMADD213PS Y2, Y1, Y4 // px*a + b
	TESTQ   AX, AX
	JZ      ts_store
	VMULPS  Y4, Y4, Y4
	VADDPS  Y3, Y4, Y4
	VSQRTPS Y4, Y4

ts_store:
	VMOVUPS Y4, (DI)
	VPADDD  gradEight<>(SB), Y0, Y0
	ADDQ    $32, DI
	SUBQ    $8, CX
	JMP     ts_loop

ts_done:
	VZEROUPPER
	RET

// Skia's xy_to_unit_angle polynomial, highest term first, and a quarter.
DATA gradSweep<>+0(SB)/4, $0xbbe72b6f
DATA gradSweep<>+4(SB)/4, $0x3ccad79f
DATA gradSweep<>+8(SB)/4, $0xbd5464d4
DATA gradSweep<>+12(SB)/4, $0x3e22f0a9
DATA gradSweep<>+16(SB)/4, $0x3e800000
GLOBL gradSweep<>(SB), RODATA|NOPTR, $20

// func gradPolar8(ts *float32, n int, x int32, a, b, c, d, kb, k float32, mode uint32)
TEXT ·gradPolar8(SB), NOSPLIT, $0-48
	MOVQ    ts+0(FP), DI
	MOVQ    n+8(FP), CX
	MOVL    x+16(FP), R8
	VMOVD   R8, X0
	VPBROADCASTD X0, Y0
	VPADDD  gradLanes<>(SB), Y0, Y0 // columns
	VBROADCASTSS a+20(FP), Y1
	VBROADCASTSS b+24(FP), Y2
	VBROADCASTSS c+28(FP), Y3
	VBROADCASTSS d+32(FP), Y4
	MOVL    mode+44(FP), AX
	VXORPS  Y15, Y15, Y15

polar_loop:
	TESTQ   CX, CX
	JZ      polar_done
	VCVTDQ2PS Y0, Y5
	VADDPS  gradHalf<>(SB), Y5, Y5
	VMOVAPS Y5, Y6
	VFMADD213PS Y2, Y1, Y5 // u = px*a + b
	VFMADD213PS Y4, Y3, Y6 // v = px*c + d
	TESTL   $1, AX
	JNZ     polar_conic
	VMULPS  Y5, Y5, Y5
	VMULPS  Y6, Y6, Y6
	VADDPS  Y6, Y5, Y5
	VSQRTPS Y5, Y5
	JMP     polar_store

polar_conic:
	VPBROADCASTD kSign, Y13
	VCMPPS  $0x11, Y15, Y5, Y7  // x < 0
	VANDPS  Y13, Y7, Y8
	VXORPS  Y8, Y5, Y8          // xa, -0 kept
	VCMPPS  $0x11, Y15, Y6, Y9  // y < 0
	VANDPS  Y13, Y9, Y10
	VXORPS  Y10, Y6, Y10        // ya
	VMINPS  Y10, Y8, Y11
	VMINPS  Y8, Y10, Y12
	VORPS   Y12, Y11, Y11       // min, -0 below 0 as Go's; NaN stays
	VMAXPS  Y10, Y8, Y12
	VMAXPS  Y8, Y10, Y13
	VANDPS  Y13, Y12, Y12       // max, 0 above -0
	VDIVPS  Y12, Y11, Y11       // slope
	VMULPS  Y11, Y11, Y12       // s
	VBROADCASTSS gradSweep<>+0(SB), Y13
	VMULPS  Y13, Y12, Y13
	VBROADCASTSS gradSweep<>+4(SB), Y14
	VADDPS  Y14, Y13, Y13
	VMULPS  Y13, Y12, Y13
	VBROADCASTSS gradSweep<>+8(SB), Y14
	VADDPS  Y14, Y13, Y13
	VMULPS  Y13, Y12, Y13
	VBROADCASTSS gradSweep<>+12(SB), Y14
	VADDPS  Y14, Y13, Y13
	VMULPS  Y13, Y11, Y13       // phi
	VCMPPS  $0x11, Y10, Y8, Y12 // xa < ya
	VBROADCASTSS gradSweep<>+16(SB), Y14
	VSUBPS  Y13, Y14, Y11
	VBLENDVPS Y12, Y11, Y13, Y13
	VMOVUPS gradHalf<>(SB), Y14
	VSUBPS  Y13, Y14, Y11
	VBLENDVPS Y7, Y11, Y13, Y13
	VMOVUPS gradOne<>(SB), Y14
	VSUBPS  Y13, Y14, Y11
	VBLENDVPS Y9, Y11, Y13, Y13
	VCMPPS  $3, Y13, Y13, Y12   // NaN: 0
	VANDNPS Y13, Y12, Y13
	TESTL   $2, AX
	JZ      polar_put
	VBROADCASTSS k+40(FP), Y11
	VBROADCASTSS kb+36(FP), Y12
	VFMADD213PS Y12, Y11, Y13   // phi*k + k*bias

polar_put:
	VMOVAPS Y13, Y5

polar_store:
	VMOVUPS Y5, (DI)
	VPADDD  gradEight<>(SB), Y0, Y0
	ADDQ    $32, DI
	SUBQ    $8, CX
	JMP     polar_loop

polar_done:
	VZEROUPPER
	RET

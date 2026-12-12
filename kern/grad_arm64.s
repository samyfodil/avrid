#include "textflag.h"

// NEON, 4 pixels at a time: s, the stop and the color in floats one
// channel to a vector, packed back to RGBA bytes. The stops' F and B,
// two vectors each, stay in V16-V31 for VTBL to look up; V14 is 1 and
// V15 0 throughout. ARM's FMIN and FMAX return NaN if either value is
// NaN, as Go's min and max do, so the stages need no NaN masks.

// KDUP sets each lane of V to the float32 bits c.
#define KDUP(c, V) MOVW $c, R19; VDUP R19, V.S4

// UNORM(V, M) turns the floats of V into 8-bit values, each in the low
// byte of its lane: 0 unless above 0, else min(v, 1)*255 rounded to even.
#define UNORM(V, M) \
	VFCMGT $(0.0), V.S4, M.S4; \
	VFMIN  V14.S4, V.S4, V.S4; \
	KDUP(0x437f0000, V8); \
	VFMUL  V8.S4, V.S4, V.S4; \
	KDUP(0x4b000000, V8); \
	VFADD  V8.S4, V.S4, V.S4; \
	VAND   M.B16, V.B16, V.B16; \
	KDUP(0x000000ff, V8); \
	VAND   V8.B16, V.B16, V.B16

// POWF(X) sets V3 to approx_powf(X, 0.416666657), Skia's x^y from
// approximations of log2 and exp2 that work on the float's bits; V8-V11
// are scratch.
#define POWF(X) \
	VUCVTF X.S4, V9.S4; \
	KDUP(0x34000000, V8); \
	VFMUL  V8.S4, V9.S4, V9.S4; \
	KDUP(0x007fffff, V8); \
	VAND   V8.B16, X.B16, V10.B16; \
	KDUP(0x3f000000, V8); \
	VORR   V8.B16, V10.B16, V10.B16; \
	KDUP(0x42f87377, V8); \
	VFSUB  V8.S4, V9.S4, V9.S4; \
	KDUP(0x3fbfbf75, V8); \
	VFMLS  V8.S4, V10.S4, V9.S4; \
	KDUP(0x3eb444f9, V8); \
	VFADD  V8.S4, V10.S4, V10.S4; \
	KDUP(0x3fdce9a3, V8); \
	VFDIV  V10.S4, V8.S4, V10.S4; \
	VFSUB  V10.S4, V9.S4, V9.S4; \
	KDUP(0x3ed55555, V8); \
	VFMUL  V8.S4, V9.S4, V9.S4; \
	VFRINTM V9.S4, V10.S4; \
	VFSUB  V10.S4, V9.S4, V10.S4; \
	KDUP(0x42f28c51, V8); \
	VFADD  V8.S4, V9.S4, V9.S4; \
	KDUP(0x3fbebc8d, V8); \
	VFMLS  V8.S4, V10.S4, V9.S4; \
	KDUP(0x409af5f8, V8); \
	VFSUB  V10.S4, V8.S4, V10.S4; \
	KDUP(0x41ddd2fe, V8); \
	VFDIV  V10.S4, V8.S4, V10.S4; \
	VFADD  V10.S4, V9.S4, V9.S4; \
	KDUP(0x4b000000, V8); \
	VFMUL  V8.S4, V9.S4, V9.S4; \
	VFMAX  V15.S4, V9.S4, V9.S4; \
	KDUP(0x4eff0000, V8); \
	VFMIN  V8.S4, V9.S4, V9.S4; \
	VFRINTN V9.S4, V9.S4; \
	VFCVTZU V9.S4, V3.S4; \
	VFCMEQ $(0.0), X.S4, V10.S4; \
	VFCMEQ V14.S4, X.S4, V11.S4; \
	VORR   V11.B16, V10.B16, V10.B16; \
	VBIT   V10.B16, X.B16, V3.B16

// CURVE(V) takes V through skcms's inverse sRGB transfer function, as
// Skia's parametric stage does, mirrored for negative values; V0-V3 and
// V8-V13 are scratch.
#define CURVE(V) \
	KDUP(0x80000000, V13); \
	VAND   V13.B16, V.B16, V12.B16; \
	VFCMLT $(0.0), V.S4, V0.S4; \
	VAND   V13.B16, V0.B16, V0.B16; \
	VEOR   V0.B16, V.B16, V.B16; \
	KDUP(0x414eb852, V8); \
	VEOR   V1.B16, V1.B16, V1.B16; \
	VFMLA  V8.S4, V.S4, V1.S4; \
	KDUP(0x3f919280, V8); \
	VEOR   V2.B16, V2.B16, V2.B16; \
	VFMLA  V8.S4, V.S4, V2.S4; \
	POWF(V2); \
	KDUP(0xbd612800, V8); \
	VFADD  V8.S4, V3.S4, V3.S4; \
	KDUP(0x3b4d2e31, V8); \
	VFCMGE V.S4, V8.S4, V0.S4; \
	VBSL   V3.B16, V1.B16, V0.B16; \
	VEOR   V12.B16, V0.B16, V.B16

// MULADD(k1, A, k2, B, OP, D) sets D to k1*A OP k2*B, each product
// rounded; V8 and V9 are scratch.
#define MULADD(k1, A, k2, B, OP, D) \
	KDUP(k1, V8); \
	VFMUL  V8.S4, A.S4, D.S4; \
	KDUP(k2, V8); \
	VFMUL  V8.S4, B.S4, V9.S4; \
	OP     V9.S4, D.S4, D.S4

// ADDMUL(k, A, OP, D) sets D to D OP k*A, the product rounded.
#define ADDMUL(k, A, OP, D) \
	KDUP(k, V8); \
	VFMUL  V8.S4, A.S4, V9.S4; \
	OP     V9.S4, D.S4, D.S4

// OVER(IA, C) draws channel C over the byte in V9's lanes: C =
// fma(byte/255, IA, C); V8 is 1/255, V12 0xff.
#define OVER(IA, C) \
	VAND   V12.B16, V9.B16, V9.B16; \
	VUCVTF V9.S4, V9.S4; \
	VFMUL  V8.S4, V9.S4, V9.S4; \
	VFMLA  IA.S4, V9.S4, C.S4

// func gradRow8(dst *byte, ts, ds *float32, cov *byte, n int, gd *Grad, over bool)
TEXT ·gradRow8(SB), NOSPLIT, $0-49
	MOVD   dst+0(FP), R0
	MOVD   ts+8(FP), R1
	MOVD   ds+16(FP), R2
	MOVD   cov+24(FP), R21
	MOVD   n+32(FP), R3
	MOVD   gd+40(FP), R4
	MOVBU  over+48(FP), R5
	MOVWU  608(R4), R6  // Wrap
	MOVWU  612(R4), R7  // Stage
	MOVWU  616(R4), R8  // N
	MOVWU  620(R4), R9  // Unpremul
	MOVWU  624(R4), R10 // Space
	MOVWU  628(R4), R11 // Opaque
	MOVWU  632(R4), R12 // Faded
	ADD    $32, R4, R13 // K
	ADD    $64, R4, R14 // Steps
	ADD    $128, R4, R15 // Ts[1]
	ADD    $636, R4, R16 // Alpha
	ADD    $352, R4, R17
	VLD1.P 64(R17), [V16.S4, V17.S4, V18.S4, V19.S4] // F[0], F[1]
	VLD1.P 64(R17), [V20.S4, V21.S4, V22.S4, V23.S4] // F[2], F[3]
	VLD1.P 64(R17), [V24.S4, V25.S4, V26.S4, V27.S4] // B[0], B[1]
	VLD1   (R17), [V28.S4, V29.S4, V30.S4, V31.S4]   // B[2], B[3]
	KDUP(0x3f800000, V14)
	VEOR   V15.B16, V15.B16, V15.B16

grad_loop:
	CBZ    R3, grad_done
	VLD1.P 16(R1), [V0.S4]
	VLD1   (R4), [V8.S4]
	VFSUB  V8.S4, V0.S4, V0.S4
	VLD1   (R13), [V8.S4]
	VFMUL  V8.S4, V0.S4, V0.S4 // s
	CMPW   $2, R6
	BNE    grad_clamp
	VFRINTM V0.S4, V1.S4
	VFSUB  V1.S4, V0.S4, V0.S4
	B      grad_clamp1

grad_clamp:
	CMPW   $1, R6
	BNE    grad_stage

grad_clamp1:
	VFMAX  V15.S4, V0.S4, V0.S4
	VFMIN  V14.S4, V0.S4, V0.S4

grad_stage:
	VEOR   V1.B16, V1.B16, V1.B16 // the stop
	CMPW   $1, R7
	BEQ    grad_even
	BHI    grad_color
	MOVD   $1, R17
	MOVD   R15, R20

grad_count:
	CMP    R8, R17
	BHS    grad_color
	VLD1   (R20), [V2.S4]
	VFCMGE V2.S4, V0.S4, V2.S4 // s >= Ts[k]
	VSUB   V2.S4, V1.S4, V1.S4
	ADD    $32, R20
	ADD    $1, R17
	B      grad_count

grad_even:
	VLD1   (R14), [V2.S4]
	VFMUL  V2.S4, V0.S4, V1.S4
	VFCVTZS V1.S4, V1.S4
	MOVW   $7, R20
	VDUP   R20, V2.S4
	VUMIN  V2.S4, V1.S4, V1.S4

grad_color:
	MOVW   $0x04040404, R20
	VDUP   R20, V2.S4
	VMUL   V2.S4, V1.S4, V1.S4 // 4 * stop in each byte
	MOVW   $0x03020100, R20
	VDUP   R20, V2.S4
	VADD   V2.S4, V1.S4, V1.S4 // the bytes of F[k][stop]
	VTBL   V1.B16, [V24.B16, V25.B16], V4.B16
	VTBL   V1.B16, [V16.B16, V17.B16], V2.B16
	VFMLA  V2.S4, V0.S4, V4.S4
	VTBL   V1.B16, [V26.B16, V27.B16], V5.B16
	VTBL   V1.B16, [V18.B16, V19.B16], V2.B16
	VFMLA  V2.S4, V0.S4, V5.S4
	VTBL   V1.B16, [V28.B16, V29.B16], V6.B16
	VTBL   V1.B16, [V20.B16, V21.B16], V2.B16
	VFMLA  V2.S4, V0.S4, V6.S4
	VTBL   V1.B16, [V30.B16, V31.B16], V7.B16
	VTBL   V1.B16, [V22.B16, V23.B16], V2.B16
	VFMLA  V2.S4, V0.S4, V7.S4
	CBZW   R9, grad_space
	VFMUL  V7.S4, V4.S4, V4.S4
	VFMUL  V7.S4, V5.S4, V5.S4
	VFMUL  V7.S4, V6.S4, V6.S4

grad_space:
	CBZW   R10, grad_dither
	CBNZW  R11, grad_lab
	VFDIV  V7.S4, V14.S4, V0.S4 // 1/alpha, 0 if infinite
	KDUP(0x7f800000, V8)
	VFCMGE V8.S4, V0.S4, V1.S4
	VBIC   V1.B16, V0.B16, V0.B16
	VFMUL  V0.S4, V4.S4, V4.S4
	VFMUL  V0.S4, V5.S4, V5.S4
	VFMUL  V0.S4, V6.S4, V6.S4

grad_lab:
	KDUP(0x3ecaecc9, V8)
	VFMUL  V8.S4, V5.S4, V0.S4
	VFADD  V0.S4, V4.S4, V0.S4
	ADDMUL(0x3e5cfba9, V6, VFADD, V0) // l
	KDUP(0x3dd8308c, V8)
	VFMUL  V8.S4, V5.S4, V1.S4
	VFSUB  V1.S4, V4.S4, V1.S4
	ADDMUL(0x3d82c5fa, V6, VFSUB, V1) // m
	KDUP(0x3db7437b, V8)
	VFMUL  V8.S4, V5.S4, V2.S4
	VFSUB  V2.S4, V4.S4, V2.S4
	ADDMUL(0x3fa54f66, V6, VFSUB, V2) // s
	VFMUL  V0.S4, V0.S4, V8.S4
	VFMUL  V8.S4, V0.S4, V0.S4
	VFMUL  V1.S4, V1.S4, V8.S4
	VFMUL  V8.S4, V1.S4, V1.S4
	VFMUL  V2.S4, V2.S4, V8.S4
	VFMUL  V8.S4, V2.S4, V2.S4
	MULADD(0x408274ab, V0, 0x4053b18c, V1, VFSUB, V4)
	ADDMUL(0x3e6c8362, V2, VFADD, V4)
	MULADD(0xbfa25c2d, V0, 0x40270644, V1, VFADD, V5)
	ADDMUL(0x3eaec16a, V2, VFSUB, V5)
	MULADD(0xbb897f53, V0, 0x3f34133e, V1, VFSUB, V6)
	ADDMUL(0x3fda931e, V2, VFADD, V6)
	CURVE(V4)
	CURVE(V5)
	CURVE(V6)
	CBNZW  R11, grad_dither
	VFMUL  V7.S4, V4.S4, V4.S4
	VFMUL  V7.S4, V5.S4, V5.S4
	VFMUL  V7.S4, V6.S4, V6.S4

grad_dither:
	CBZW   R12, grad_dither1
	VLD1   (R16), [V8.S4]
	VFMUL  V8.S4, V4.S4, V4.S4
	VFMUL  V8.S4, V5.S4, V5.S4
	VFMUL  V8.S4, V6.S4, V6.S4
	VFMUL  V8.S4, V7.S4, V7.S4

grad_dither1:
	VLD1.P 16(R2), [V2.S4]
	KDUP(0x3b808081, V8) // 1/255
	VFMLA  V8.S4, V2.S4, V4.S4
	VFMLA  V8.S4, V2.S4, V5.S4
	VFMLA  V8.S4, V2.S4, V6.S4
	VFMAX  V15.S4, V4.S4, V4.S4
	VFMAX  V15.S4, V5.S4, V5.S4
	VFMAX  V15.S4, V6.S4, V6.S4
	VFMIN  V7.S4, V4.S4, V4.S4
	VFMIN  V7.S4, V5.S4, V5.S4
	VFMIN  V7.S4, V6.S4, V6.S4
	CBZ    R21, grad_over
	MOVWU.P 4(R21), R22
	VMOV   R22, V2.S[0]
	VUXTL  V2.B8, V2.H8
	VUXTL  V2.H4, V2.S4
	VCMEQ  V15.S4, V2.S4, V3.S4 // not covered: kept
	VUCVTF V2.S4, V2.S4
	VFMUL  V8.S4, V2.S4, V2.S4
	VFMUL  V2.S4, V4.S4, V4.S4
	VFMUL  V2.S4, V5.S4, V5.S4
	VFMUL  V2.S4, V6.S4, V6.S4
	VFMUL  V2.S4, V7.S4, V7.S4

grad_over:
	CBZ    R5, grad_store
	VLD1   (R0), [V11.S4]
	VFSUB  V7.S4, V14.S4, V10.S4 // 1 - alpha
	KDUP(0x000000ff, V12)
	VMOV   V11.B16, V9.B16
	OVER(V10, V4)
	VUSHR  $8, V11.S4, V9.S4
	OVER(V10, V5)
	VUSHR  $16, V11.S4, V9.S4
	OVER(V10, V6)
	VUSHR  $24, V11.S4, V9.S4
	OVER(V10, V7)

grad_store:
	UNORM(V4, V9)
	UNORM(V5, V9)
	UNORM(V6, V9)
	UNORM(V7, V9)
	VSHL   $8, V5.S4, V5.S4
	VSHL   $16, V6.S4, V6.S4
	VSHL   $24, V7.S4, V7.S4
	VORR   V5.B16, V4.B16, V4.B16
	VORR   V7.B16, V6.B16, V6.B16
	VORR   V6.B16, V4.B16, V4.B16
	CBZ    R21, grad_put
	VBIT   V3.B16, V11.B16, V4.B16

grad_put:
	VST1.P [V4.S4], 16(R0)
	SUB    $4, R3
	B      grad_loop

grad_done:
	RET

// func gradTs8(ts *float32, n int, x int32, a, b, vv float32, radial bool)
TEXT ·gradTs8(SB), NOSPLIT, $0-33
	MOVD   ts+0(FP), R0
	MOVD   n+8(FP), R1
	MOVW   x+16(FP), R2
	VDUP   R2, V0.S4
	MOVD   $0x0000000100000000, R3
	VMOV   R3, V1.D[0]
	MOVD   $0x0000000300000002, R3
	VMOV   R3, V1.D[1]
	VADD   V1.S4, V0.S4, V0.S4 // columns
	FMOVS  a+20(FP), F2
	VDUP   V2.S[0], V2.S4
	FMOVS  b+24(FP), F3
	VDUP   V3.S[0], V3.S4
	FMOVS  vv+28(FP), F4
	VDUP   V4.S[0], V4.S4
	MOVBU  radial+32(FP), R4
	MOVW   $4, R3
	VDUP   R3, V5.S4
	MOVW   $0x3f000000, R3 // 0.5
	VDUP   R3, V6.S4

ts_loop:
	CBZ    R1, ts_done
	VSCVTF V0.S4, V7.S4
	VFADD  V6.S4, V7.S4, V7.S4
	VMOV   V3.B16, V8.B16
	VFMLA  V2.S4, V7.S4, V8.S4 // px*a + b
	CBZ    R4, ts_store
	VFMUL  V8.S4, V8.S4, V8.S4
	VFADD  V4.S4, V8.S4, V8.S4
	VFSQRT V8.S4, V8.S4

ts_store:
	VST1.P [V8.S4], 16(R0)
	VADD   V5.S4, V0.S4, V0.S4
	SUB    $4, R1
	B      ts_loop

ts_done:
	RET

// func gradPolar8(ts *float32, n int, x int32, a, b, c, d, kb, k float32, mode uint32)
TEXT ·gradPolar8(SB), NOSPLIT, $0-48
	MOVD   ts+0(FP), R0
	MOVD   n+8(FP), R1
	MOVW   x+16(FP), R2
	VDUP   R2, V0.S4
	MOVD   $0x0000000100000000, R3
	VMOV   R3, V1.D[0]
	MOVD   $0x0000000300000002, R3
	VMOV   R3, V1.D[1]
	VADD   V1.S4, V0.S4, V0.S4 // columns
	FMOVS  a+20(FP), F1
	VDUP   V1.S[0], V1.S4
	FMOVS  b+24(FP), F2
	VDUP   V2.S[0], V2.S4
	FMOVS  c+28(FP), F3
	VDUP   V3.S[0], V3.S4
	FMOVS  d+32(FP), F4
	VDUP   V4.S[0], V4.S4
	FMOVS  kb+36(FP), F16
	VDUP   V16.S[0], V16.S4
	FMOVS  k+40(FP), F17
	VDUP   V17.S[0], V17.S4
	MOVWU  mode+44(FP), R4
	MOVW   $4, R3
	VDUP   R3, V18.S4
	KDUP(0x3f000000, V19) // 0.5
	KDUP(0x3f800000, V20) // 1
	KDUP(0x3e800000, V21) // 0.25
	KDUP(0xbbe72b6f, V22) // xy_to_unit_angle's polynomial
	KDUP(0x3ccad79f, V23)
	KDUP(0xbd5464d4, V24)
	KDUP(0x3e22f0a9, V25)

polar_loop:
	CBZ    R1, polar_done
	VSCVTF V0.S4, V5.S4
	VFADD  V19.S4, V5.S4, V5.S4
	VMOV   V2.B16, V6.B16
	VFMLA  V1.S4, V5.S4, V6.S4 // u = px*a + b
	VMOV   V4.B16, V7.B16
	VFMLA  V3.S4, V5.S4, V7.S4 // v = px*c + d
	TBNZ   $0, R4, polar_conic
	VFMUL  V6.S4, V6.S4, V6.S4
	VFMUL  V7.S4, V7.S4, V7.S4
	VFADD  V7.S4, V6.S4, V6.S4
	VFSQRT V6.S4, V6.S4
	B      polar_store

polar_conic:
	VFCMLT $(0.0), V6.S4, V8.S4 // x < 0
	VFNEG  V6.S4, V10.S4
	VMOV   V6.B16, V11.B16
	VBIT   V8.B16, V10.B16, V11.B16 // xa, -0 kept
	VFCMLT $(0.0), V7.S4, V9.S4 // y < 0
	VFNEG  V7.S4, V10.S4
	VMOV   V7.B16, V12.B16
	VBIT   V9.B16, V10.B16, V12.B16 // ya
	VFMIN  V12.S4, V11.S4, V13.S4
	VFMAX  V12.S4, V11.S4, V14.S4
	VFDIV  V14.S4, V13.S4, V13.S4 // slope
	VFMUL  V13.S4, V13.S4, V14.S4 // s
	VFMUL  V22.S4, V14.S4, V15.S4
	VFADD  V23.S4, V15.S4, V15.S4
	VFMUL  V15.S4, V14.S4, V15.S4
	VFADD  V24.S4, V15.S4, V15.S4
	VFMUL  V15.S4, V14.S4, V15.S4
	VFADD  V25.S4, V15.S4, V15.S4
	VFMUL  V15.S4, V13.S4, V15.S4 // phi
	VFCMGT V11.S4, V12.S4, V10.S4 // xa < ya
	VFSUB  V15.S4, V21.S4, V13.S4
	VBIT   V10.B16, V13.B16, V15.B16
	VFSUB  V15.S4, V19.S4, V13.S4
	VBIT   V8.B16, V13.B16, V15.B16
	VFSUB  V15.S4, V20.S4, V13.S4
	VBIT   V9.B16, V13.B16, V15.B16
	VFCMEQ V15.S4, V15.S4, V10.S4 // NaN: 0
	VAND   V10.B16, V15.B16, V15.B16
	TBZ    $1, R4, polar_put
	VMOV   V16.B16, V13.B16
	VFMLA  V17.S4, V15.S4, V13.S4 // phi*k + k*bias
	VMOV   V13.B16, V15.B16

polar_put:
	VMOV   V15.B16, V6.B16

polar_store:
	VST1.P [V6.S4], 16(R0)
	VADD   V18.S4, V0.S4, V0.S4
	SUB    $4, R1
	B      polar_loop

polar_done:
	RET

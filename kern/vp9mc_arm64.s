#include "textflag.h"

// The VP9 motion compensation kernels, in NEON, eight samples at a time
// in halfwords: as libvpx's convolve8_8 does, the six outer taps wrap,
// which no VP9 filter overflows, and the two middle ones, never negative,
// add saturating, which only saturates where the result clips anyway.

// VP9TAPS spreads the taps in R6 over the halfwords of V16..V23.
#define VP9TAPS \
	VMOV  R6, V31.D[0]; \
	VSXTL V31.B8, V31.H8; \
	VDUP  V31.H[0], V16.H8; \
	VDUP  V31.H[1], V17.H8; \
	VDUP  V31.H[2], V18.H8; \
	VDUP  V31.H[3], V19.H8; \
	VDUP  V31.H[4], V20.H8; \
	VDUP  V31.H[5], V21.H8; \
	VDUP  V31.H[6], V22.H8; \
	VDUP  V31.H[7], V23.H8

// VP9SUM filters the halfword samples s0..s7 into the bytes of V24.
#define VP9SUM(s0, s1, s2, s3, s4, s5, s6, s7) \
	VMUL    V16.H8, s0.H8, V24.H8; \
	VMLA    V17.H8, s1.H8, V24.H8; \
	VMLA    V18.H8, s2.H8, V24.H8; \
	VMLA    V21.H8, s5.H8, V24.H8; \
	VMLA    V22.H8, s6.H8, V24.H8; \
	VMLA    V23.H8, s7.H8, V24.H8; \
	VMUL    V19.H8, s3.H8, V25.H8; \
	VSQADD  V25.H8, V24.H8, V24.H8; \
	VMUL    V20.H8, s4.H8, V25.H8; \
	VSQADD  V25.H8, V24.H8, V24.H8; \
	VSRSHR  $7, V24.H8, V24.H8; \
	VSQXTUN V24.H8, V24.B8

// VP9PUT stores the bytes of V24 at R9, averaged into it if R7 is not
// 0: four if R10 is 4, else eight, then steps R8, R9 and R10 on and
// loops to col while R10 is left.
#define VP9PUT(col, four, put, put4, next) \
	CMP     $4, R10; \
	BEQ     four; \
	CBZ     R7, put; \
	VLD1    (R9), [V26.B8]; \
	VURHADD V26.B8, V24.B8, V24.B8; \
put: \
	VST1    [V24.B8], (R9); \
	ADD     $8, R8; \
	ADD     $8, R9; \
	SUBS    $8, R10; \
	BNE     col; \
	B       next; \
four: \
	CBZ     R7, put4; \
	VLD1    (R9), V26.S[0]; \
	VURHADD V26.B8, V24.B8, V24.B8; \
put4: \
	VST1    V24.S[0], (R9); \
next:

// func vp9ConvH(dst *byte, ds int, src *byte, ss, w, h int, taps uint64, avg int)
TEXT ·vp9ConvH(SB), NOSPLIT, $0-64
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD src+16(FP), R2
	MOVD ss+24(FP), R3
	MOVD w+32(FP), R4
	MOVD h+40(FP), R5
	MOVD taps+48(FP), R6
	MOVD avg+56(FP), R7
	SUB  $3, R2
	VP9TAPS

hrow:
	MOVD R2, R8
	MOVD R0, R9
	MOVD R4, R10

hcol:
	VLD1   (R8), [V0.B16]
	VUXTL2 V0.B16, V8.H8
	VUXTL  V0.B8, V0.H8
	VEXT   $2, V8.B16, V0.B16, V1.B16
	VEXT   $4, V8.B16, V0.B16, V2.B16
	VEXT   $6, V8.B16, V0.B16, V3.B16
	VEXT   $8, V8.B16, V0.B16, V4.B16
	VEXT   $10, V8.B16, V0.B16, V5.B16
	VEXT   $12, V8.B16, V0.B16, V6.B16
	VEXT   $14, V8.B16, V0.B16, V7.B16
	VP9SUM(V0, V1, V2, V3, V4, V5, V6, V7)
	VP9PUT(hcol, h4, hput, hput4, hnext)
	ADD    R3, R2
	ADD    R1, R0
	SUBS   $1, R5
	BNE    hrow
	RET

// func vp9ConvV(dst *byte, ds int, src *byte, ss, w, h int, taps uint64, avg int)
TEXT ·vp9ConvV(SB), NOSPLIT, $0-64
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD src+16(FP), R2
	MOVD ss+24(FP), R3
	MOVD w+32(FP), R4
	MOVD h+40(FP), R5
	MOVD taps+48(FP), R6
	MOVD avg+56(FP), R7
	ADD  R3<<1, R3, R11
	SUB  R11, R2
	VP9TAPS

vrow:
	MOVD R2, R8
	MOVD R0, R9
	MOVD R4, R10

vcol:
	MOVD   R8, R12
	VLD1.P (R12)(R3), [V0.B8]
	VLD1.P (R12)(R3), [V1.B8]
	VLD1.P (R12)(R3), [V2.B8]
	VLD1.P (R12)(R3), [V3.B8]
	VLD1.P (R12)(R3), [V4.B8]
	VLD1.P (R12)(R3), [V5.B8]
	VLD1.P (R12)(R3), [V6.B8]
	VLD1   (R12), [V7.B8]
	VUXTL  V0.B8, V0.H8
	VUXTL  V1.B8, V1.H8
	VUXTL  V2.B8, V2.H8
	VUXTL  V3.B8, V3.H8
	VUXTL  V4.B8, V4.H8
	VUXTL  V5.B8, V5.H8
	VUXTL  V6.B8, V6.H8
	VUXTL  V7.B8, V7.H8
	VP9SUM(V0, V1, V2, V3, V4, V5, V6, V7)
	VP9PUT(vcol, v4, vput, vput4, vnext)
	ADD    R3, R2
	ADD    R1, R0
	SUBS   $1, R5
	BNE    vrow
	RET

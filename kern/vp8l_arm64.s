#include "textflag.h"

// VP8L kernels, NEON. VLD4 splits 16 ARGB words into planes of b, g, r, a.

// func vp8lRGBA16(dst *byte, src *uint32, n int)
TEXT ·vp8lRGBA16(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD n+16(FP), R2
	LSR  $4, R2
	CBZ  R2, rgba_done

rgba_loop:
	VLD4.P 64(R1), [V0.B16, V1.B16, V2.B16, V3.B16]
	VMOV   V2.B16, V4.B16
	VMOV   V1.B16, V5.B16
	VMOV   V0.B16, V6.B16
	VMOV   V3.B16, V7.B16
	VST4.P [V4.B16, V5.B16, V6.B16, V7.B16], 64(R0)
	SUBS   $1, R2
	BNE    rgba_loop

rgba_done:
	RET

// VP8LPREMUL sets VD to channel VC times alpha V3 as libwebp's
// x*32897>>23 of x = c*a, which equals (x + 1 + x>>8) >> 8.
#define VP8LPREMUL(VC, VD) \
	VUMULL  V3.B8, VC.B8, V16.H8; \
	VUMULL2 V3.B16, VC.B16, V17.H8; \
	VUSRA   $8, V16.H8, V16.H8; \
	VUSRA   $8, V17.H8, V17.H8; \
	VADD    V31.H8, V16.H8, V16.H8; \
	VADD    V31.H8, V17.H8, V17.H8; \
	VSHRN   $8, V16.H8, VD.B8; \
	VSHRN2  $8, V17.H8, VD.B16

// func vp8lPremul16(dst *byte, src *uint32, n int)
TEXT ·vp8lPremul16(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD n+16(FP), R2
	LSR  $4, R2
	CBZ  R2, premul_done
	MOVW $1, R3
	VDUP R3, V31.H8

premul_loop:
	VLD4.P 64(R1), [V0.B16, V1.B16, V2.B16, V3.B16]
	VP8LPREMUL(V2, V4)
	VP8LPREMUL(V1, V5)
	VP8LPREMUL(V0, V6)
	VMOV   V3.B16, V7.B16
	VST4.P [V4.B16, V5.B16, V6.B16, V7.B16], 64(R0)
	SUBS   $1, R2
	BNE    premul_loop

premul_done:
	RET

// func vp8lAddGreen16(pix *uint32, n int)
TEXT ·vp8lAddGreen16(SB), NOSPLIT, $0-16
	MOVD pix+0(FP), R0
	MOVD n+8(FP), R2
	LSR  $4, R2
	CBZ  R2, green_done
	MOVD R0, R1

green_loop:
	VLD4.P 64(R1), [V0.B16, V1.B16, V2.B16, V3.B16]
	VADD   V1.B16, V0.B16, V0.B16
	VADD   V1.B16, V2.B16, V2.B16
	VST4.P [V0.B16, V1.B16, V2.B16, V3.B16], 64(R0)
	SUBS   $1, R2
	BNE    green_loop

green_done:
	RET

// In halfwords, green and then the new red are sign-extended, times the
// code's multipliers (green to blue and to red, then red to blue and 0),
// shifted right by 5 and added bytewise.
//
// func vp8lUncross4(row, codes *uint32, n, bits int)
TEXT ·vp8lUncross4(SB), NOSPLIT, $0-32
	MOVD row+0(FP), R0
	MOVD codes+8(FP), R1
	MOVD n+16(FP), R2
	MOVD bits+24(FP), R3
	CBZ  R2, uncross_done
	MOVD ZR, R4
	MOVW $0x0000ff00, R5
	VDUP R5, V27.S4
	MOVW $0xff00ff00, R5
	VDUP R5, V28.S4
	MOVW $0x00ff00ff, R5
	VDUP R5, V29.S4

uncross_loop:
	LSR   R3, R4, R5
	MOVWU (R1)(R5<<2), R6
	SBFX  $0, R6, $8, R7  // green to red
	SBFX  $8, R6, $8, R8  // green to blue
	SBFX  $16, R6, $8, R9 // red to blue
	AND   $0xffff, R8, R8
	ORR   R7<<16, R8, R8
	AND   $0xffff, R9, R9
	VDUP  R8, V30.S4
	VDUP  R9, V31.S4

	VLD1  (R0), [V0.S4]
	VAND  V27.B16, V0.B16, V1.B16 // g<<8 in the low word
	VTRN1 V1.H8, V1.H8, V1.H8     // and in the high
	VSSHR $8, V1.H8, V1.H8
	VMUL  V30.H8, V1.H8, V1.H8
	VSSHR $5, V1.H8, V1.H8
	VADD  V1.B16, V0.B16, V2.B16  // r', b'
	VSHL  $8, V2.H8, V3.H8
	VTRN2 V3.H8, V3.H8, V3.H8     // r'<<8 in both words
	VSSHR $8, V3.H8, V3.H8
	VMUL  V31.H8, V3.H8, V3.H8
	VSSHR $5, V3.H8, V3.H8
	VADD  V3.B16, V2.B16, V2.B16  // b''
	VAND  V29.B16, V2.B16, V2.B16
	VAND  V28.B16, V0.B16, V0.B16
	VORR  V2.B16, V0.B16, V0.B16
	VST1.P [V0.S4], 16(R0)
	ADD   $4, R4
	CMP   R2, R4
	BLT   uncross_loop

uncross_done:
	RET

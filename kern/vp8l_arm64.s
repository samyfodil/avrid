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

// The modes reading only the row above average two of its pixels, a and b
// (the same one for T, TR and TL), 4 at a time.
//
// func vp8lPredictUp(row, up *uint32, n, mode int)
TEXT ·vp8lPredictUp(SB), NOSPLIT, $0-32
	MOVD row+0(FP), R0
	MOVD up+8(FP), R1
	MOVD n+16(FP), R2
	MOVD mode+24(FP), R3
	MOVD R1, R4
	MOVD R1, R5
	CMP  $2, R3
	BEQ  up_t
	CMP  $3, R3
	BEQ  up_tr
	CMP  $4, R3
	BEQ  up_avg4
	CMP  $8, R3
	BEQ  up_tl_t
	CMP  $9, R3
	BEQ  up_t_tr
	MOVW $0xff000000, R6
	VDUP R6, V6.S4
	B    black4

up_t:
	ADD $4, R4
	ADD $4, R5
	B   up_avg4

up_tr:
	ADD $8, R4
	ADD $8, R5
	B   up_avg4

up_tl_t:
	ADD $4, R5
	B   up_avg4

up_t_tr:
	ADD $4, R4
	ADD $8, R5

up_avg4:
	CMP    $4, R2
	BLT    up_avg1
	VLD1.P 16(R4), [V1.B16]
	VLD1.P 16(R5), [V2.B16]
	VLD1   (R0), [V0.B16]
	VUHADD V2.B16, V1.B16, V1.B16
	VADD   V1.B16, V0.B16, V0.B16
	VST1.P [V0.B16], 16(R0)
	SUB    $4, R2
	B      up_avg4

up_avg1:
	CBZ     R2, up_done
	FMOVS.P 4(R4), F1
	FMOVS.P 4(R5), F2
	FMOVS   (R0), F0
	VUHADD  V2.B8, V1.B8, V1.B8
	VADD    V1.B8, V0.B8, V0.B8
	FMOVS.P F0, 4(R0)
	SUB     $1, R2
	B       up_avg1

black4:
	CMP    $4, R2
	BLT    black1
	VLD1   (R0), [V0.B16]
	VADD   V6.B16, V0.B16, V0.B16
	VST1.P [V0.B16], 16(R0)
	SUB    $4, R2
	B      black4

black1:
	CBZ     R2, up_done
	FMOVS   (R0), F0
	VADD    V6.B8, V0.B8, V0.B8
	FMOVS.P F0, 4(R0)
	SUB     $1, R2
	B       black1

up_done:
	RET

// LEFTNEXT adds the prediction in V0 to the pixel, which becomes the next
// one's left.
#define LEFTNEXT(label) \
	FMOVS   (R0), F1; \
	VADD    V1.B8, V0.B8, V0.B8; \
	FMOVS.P F0, 4(R0); \
	ADD     $4, R1; \
	SUBS    $1, R2; \
	BNE     label; \
	RET

// The modes reading the left pixel go one pixel at a time, with the left in
// V0's low word and the rest of its low half zero.
//
// func vp8lPredictLeft(row, up *uint32, n, mode int, left uint32)
TEXT ·vp8lPredictLeft(SB), NOSPLIT, $0-36
	MOVD  row+0(FP), R0
	MOVD  up+8(FP), R1
	MOVD  n+16(FP), R2
	MOVD  mode+24(FP), R3
	FMOVS left+32(FP), F0
	CMP   $1, R3
	BEQ   left_1
	CMP   $5, R3
	BEQ   left_5
	CMP   $6, R3
	BEQ   left_6
	CMP   $7, R3
	BEQ   left_7
	CMP   $10, R3
	BEQ   left_10
	CMP   $11, R3
	BEQ   left_11
	CMP   $12, R3
	BEQ   left_12

left_13:
	FMOVS   4(R1), F1
	VUHADD  V1.B8, V0.B8, V0.B8
	FMOVS   (R1), F4
	VUXTL   V0.B8, V0.H8
	VUXTL   V4.B8, V4.H8
	VSUB    V4.H8, V0.H8, V1.H8
	VSSHR   $15, V1.H8, V2.H8
	VSUB    V2.H8, V1.H8, V1.H8
	VSSHR   $1, V1.H8, V1.H8 // (avg - TL)/2, rounded toward zero
	VADD    V1.H8, V0.H8, V0.H8
	VSQXTUN V0.H8, V0.B8
	LEFTNEXT(left_13)

left_1:
	LEFTNEXT(left_1)

left_5:
	FMOVS  8(R1), F1
	VUHADD V1.B8, V0.B8, V0.B8
	FMOVS  4(R1), F1
	VUHADD V1.B8, V0.B8, V0.B8
	LEFTNEXT(left_5)

left_6:
	FMOVS  (R1), F1
	VUHADD V1.B8, V0.B8, V0.B8
	LEFTNEXT(left_6)

left_7:
	FMOVS  4(R1), F1
	VUHADD V1.B8, V0.B8, V0.B8
	LEFTNEXT(left_7)

left_10:
	FMOVS  (R1), F1
	VUHADD V1.B8, V0.B8, V0.B8
	FMOVS  4(R1), F2
	FMOVS  8(R1), F3
	VUHADD V3.B8, V2.B8, V2.B8
	VUHADD V2.B8, V0.B8, V0.B8
	LEFTNEXT(left_10)

left_11:
	FMOVS   (R1), F4
	FMOVS   4(R1), F1
	VUMAX   V4.B8, V0.B8, V5.B8
	VUMIN   V4.B8, V0.B8, V6.B8
	VSUB    V6.B8, V5.B8, V5.B8
	VUADDLV V5.B8, V5 // |L-TL| summed
	VUMAX   V4.B8, V1.B8, V6.B8
	VUMIN   V4.B8, V1.B8, V7.B8
	VSUB    V7.B8, V6.B8, V6.B8
	VUADDLV V6.B8, V6 // |T-TL| summed
	VMOV    V5.H[0], R5
	VMOV    V6.H[0], R6
	VMOV    V0.S[0], R7
	VMOV    V1.S[0], R8
	CMP     R6, R5
	CSEL    HI, R7, R8, R9
	VMOV    R9, V0.S[0]
	LEFTNEXT(left_11)

left_12:
	FMOVS   (R1), F4
	FMOVS   4(R1), F1
	VUXTL   V0.B8, V0.H8
	VUXTL   V1.B8, V1.H8
	VUXTL   V4.B8, V4.H8
	VADD    V1.H8, V0.H8, V0.H8
	VSUB    V4.H8, V0.H8, V0.H8
	VSQXTUN V0.H8, V0.B8
	LEFTNEXT(left_12)

// UNINDEXOUT writes the colors of the 16 palette indexes in V0, looking
// each channel up in its plane of the palette, V16-V19.
#define UNINDEXOUT \
	VTBL   V0.B16, [V16.B16], V1.B16; \
	VTBL   V0.B16, [V17.B16], V2.B16; \
	VTBL   V0.B16, [V18.B16], V3.B16; \
	VTBL   V0.B16, [V19.B16], V4.B16; \
	VST4.P [V1.B16, V2.B16, V3.B16, V4.B16], 64(R0)

// func vp8lUnindex16(dst, src *uint32, pal *[256]uint32, n, bits int)
TEXT ·vp8lUnindex16(SB), NOSPLIT, $0-40
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD pal+16(FP), R2
	MOVD n+24(FP), R3
	MOVD bits+32(FP), R4
	VLD4 (R2), [V16.B16, V17.B16, V18.B16, V19.B16]
	CMP  $2, R4
	BEQ  unindex2
	BGT  unindex3
	MOVW $0x0f, R5
	VDUP R5, V20.B16

unindex1:
	VLD4.P 32(R1), [V4.B8, V5.B8, V6.B8, V7.B8] // 8 greens in V5
	VAND   V20.B16, V5.B16, V6.B16
	VUSHR  $4, V5.B16, V7.B16
	VZIP1  V7.B16, V6.B16, V0.B16
	UNINDEXOUT
	SUBS   $16, R3
	BNE    unindex1
	RET

unindex2:
	MOVW $3, R5
	VDUP R5, V20.B16

unindex2_loop:
	VLD1.P 16(R1), [V4.S4]
	VUSHR  $8, V4.S4, V4.S4
	VXTN   V4.S4, V4.H4
	VXTN   V4.H8, V4.B8 // 4 greens
	VAND   V20.B16, V4.B16, V5.B16
	VUSHR  $2, V4.B16, V6.B16
	VAND   V20.B16, V6.B16, V6.B16
	VUSHR  $4, V4.B16, V7.B16
	VAND   V20.B16, V7.B16, V7.B16
	VUSHR  $6, V4.B16, V8.B16
	VZIP1  V6.B16, V5.B16, V5.B16
	VZIP1  V8.B16, V7.B16, V7.B16
	VZIP1  V7.H8, V5.H8, V0.H8
	UNINDEXOUT
	SUBS   $16, R3
	BNE    unindex2_loop
	RET

unindex3:
	MOVD $0x0101010101010101, R5
	VMOV R5, V20.D[0]
	MOVD $0x0505050505050505, R5
	VMOV R5, V20.D[1] // the two greens, each 8 times
	MOVD $0x8040201008040201, R5
	VMOV R5, V21.D[0]
	VMOV R5, V21.D[1]
	MOVW $1, R5
	VDUP R5, V22.B16

unindex3_loop:
	FMOVD  (R1), F4
	ADD    $8, R1
	VTBL   V20.B16, [V4.B16], V5.B16
	VCMTST V21.B16, V5.B16, V5.B16
	VAND   V22.B16, V5.B16, V0.B16
	UNINDEXOUT
	SUBS   $16, R3
	BNE    unindex3_loop
	RET

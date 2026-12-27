#include "textflag.h"

// The VP9 motion compensation kernels on 16-bit samples, in NEON, eight
// samples at a time as vpx_highbd_convolve8_neon computes them: smull
// and smlal multiply the samples by the taps into words, which sqrshrun
// rounds by 7 bits and narrows with unsigned saturation, and umin clips
// to the largest sample. V16..V23 hold the taps, V24 the largest sample.

// SQRSHRUN7 narrows the words of V(n) to the low halfwords of V(d),
// rounded by 7 bits; SQRSHRUN27 to the high ones.
#define SQRSHRUN7(n, d) WORD $(0x2F198C00 | (n)<<5 | (d))
#define SQRSHRUN27(n, d) WORD $(0x6F198C00 | (n)<<5 | (d))

// SUM filters the samples s0..s7 into V28.
#define SUM(s0, s1, s2, s3, s4, s5, s6, s7) \
	VSMULL  V16.H4, s0.H4, V26.S4; \
	VSMLAL  V17.H4, s1.H4, V26.S4; \
	VSMLAL  V18.H4, s2.H4, V26.S4; \
	VSMLAL  V19.H4, s3.H4, V26.S4; \
	VSMLAL  V20.H4, s4.H4, V26.S4; \
	VSMLAL  V21.H4, s5.H4, V26.S4; \
	VSMLAL  V22.H4, s6.H4, V26.S4; \
	VSMLAL  V23.H4, s7.H4, V26.S4; \
	VSMULL2 V16.H8, s0.H8, V27.S4; \
	VSMLAL2 V17.H8, s1.H8, V27.S4; \
	VSMLAL2 V18.H8, s2.H8, V27.S4; \
	VSMLAL2 V19.H8, s3.H8, V27.S4; \
	VSMLAL2 V20.H8, s4.H8, V27.S4; \
	VSMLAL2 V21.H8, s5.H8, V27.S4; \
	VSMLAL2 V22.H8, s6.H8, V27.S4; \
	VSMLAL2 V23.H8, s7.H8, V27.S4; \
	SQRSHRUN7(26, 28); \
	SQRSHRUN27(27, 28); \
	VUMIN   V24.H8, V28.H8, V28.H8

// SUM4 is SUM on the low 4 samples.
#define SUM4(s0, s1, s2, s3, s4, s5, s6, s7) \
	VSMULL V16.H4, s0.H4, V26.S4; \
	VSMLAL V17.H4, s1.H4, V26.S4; \
	VSMLAL V18.H4, s2.H4, V26.S4; \
	VSMLAL V19.H4, s3.H4, V26.S4; \
	VSMLAL V20.H4, s4.H4, V26.S4; \
	VSMLAL V21.H4, s5.H4, V26.S4; \
	VSMLAL V22.H4, s6.H4, V26.S4; \
	VSMLAL V23.H4, s7.H4, V26.S4; \
	SQRSHRUN7(26, 28); \
	VUMIN  V24.H8, V28.H8, V28.H8

// PUT8 stores the 8 samples of V28 at d, averaged into it if R7 is not 0.
#define PUT8(d, st) \
	CBZ     R7, st; \
	VLD1    (d), [V29.H8]; \
	VURHADD V29.H8, V28.H8, V28.H8; \
st: \
	VST1    [V28.H8], (d)

// PUT4 is PUT8 for 4 samples.
#define PUT4(d, st) \
	CBZ     R7, st; \
	FMOVD   (d), F29; \
	VURHADD V29.H8, V28.H8, V28.H8; \
st: \
	FMOVD   F28, (d)

// SHIFTS sets V2..V8 to the samples of V0:V1 one to seven on.
#define SHIFTS \
	VEXT $2, V1.B16, V0.B16, V2.B16; \
	VEXT $4, V1.B16, V0.B16, V3.B16; \
	VEXT $6, V1.B16, V0.B16, V4.B16; \
	VEXT $8, V1.B16, V0.B16, V5.B16; \
	VEXT $10, V1.B16, V0.B16, V6.B16; \
	VEXT $12, V1.B16, V0.B16, V7.B16; \
	VEXT $14, V1.B16, V0.B16, V8.B16

// SETUP loads the arguments, the strides in bytes, and the taps and the
// largest sample.
#define SETUP \
	MOVD dst+0(FP), R0; \
	MOVD ds+8(FP), R1; \
	MOVD src+16(FP), R2; \
	MOVD ss+24(FP), R3; \
	MOVD w+32(FP), R4; \
	MOVD h+40(FP), R5; \
	MOVD f+48(FP), R6; \
	MOVD avg+56(FP), R7; \
	MOVD max+64(FP), R8; \
	LSL  $1, R1; \
	LSL  $1, R3; \
	VLD1 (R6), [V31.H8]; \
	VDUP V31.H[0], V16.H8; \
	VDUP V31.H[1], V17.H8; \
	VDUP V31.H[2], V18.H8; \
	VDUP V31.H[3], V19.H8; \
	VDUP V31.H[4], V20.H8; \
	VDUP V31.H[5], V21.H8; \
	VDUP V31.H[6], V22.H8; \
	VDUP V31.H[7], V23.H8; \
	VDUP R8, V24.H8

// func vp9ConvH16(dst *uint16, ds int, src *uint16, ss, w, h int, f *[8]int16, avg, max int)
TEXT ·vp9ConvH16(SB), NOSPLIT, $0-72
	SETUP
	SUB $6, R2
	CMP $4, R4
	BEQ h4

hrow:
	MOVD R2, R9
	MOVD R0, R10
	MOVD R4, R11

hcol:
	VLD1 (R9), [V0.H8, V1.H8]
	SHIFTS
	SUM(V0, V2, V3, V4, V5, V6, V7, V8)
	PUT8(R10, hst)
	ADD  $16, R9
	ADD  $16, R10
	SUBS $8, R11
	BNE  hcol
	ADD  R3, R2
	ADD  R1, R0
	SUBS $1, R5
	BNE  hrow
	RET

	// Four samples need the 11 from 3 before them, not the 16 two
	// registers hold.
h4:
	VLD1  (R2), [V0.H8]
	FMOVD 16(R2), F1
	SHIFTS
	SUM4(V0, V2, V3, V4, V5, V6, V7, V8)
	PUT4(R0, h4st)
	ADD   R3, R2
	ADD   R1, R0
	SUBS  $1, R5
	BNE   h4
	RET

// func vp9ConvV16(dst *uint16, ds int, src *uint16, ss, w, h int, f *[8]int16, avg, max int)
TEXT ·vp9ConvV16(SB), NOSPLIT, $0-72
	SETUP
	ADD R3<<1, R3, R12
	SUB R12, R2
	CMP $4, R4
	BEQ v4

vrow:
	MOVD R2, R9
	MOVD R0, R10
	MOVD R4, R11

vcol:
	MOVD   R9, R12
	VLD1.P (R12)(R3), [V0.H8]
	VLD1.P (R12)(R3), [V2.H8]
	VLD1.P (R12)(R3), [V3.H8]
	VLD1.P (R12)(R3), [V4.H8]
	VLD1.P (R12)(R3), [V5.H8]
	VLD1.P (R12)(R3), [V6.H8]
	VLD1.P (R12)(R3), [V7.H8]
	VLD1   (R12), [V8.H8]
	SUM(V0, V2, V3, V4, V5, V6, V7, V8)
	PUT8(R10, vst)
	ADD    $16, R9
	ADD    $16, R10
	SUBS   $8, R11
	BNE    vcol
	ADD    R3, R2
	ADD    R1, R0
	SUBS   $1, R5
	BNE    vrow
	RET

v4:
	MOVD   R2, R12
	VLD1.P (R12)(R3), [V0.H4]
	VLD1.P (R12)(R3), [V2.H4]
	VLD1.P (R12)(R3), [V3.H4]
	VLD1.P (R12)(R3), [V4.H4]
	VLD1.P (R12)(R3), [V5.H4]
	VLD1.P (R12)(R3), [V6.H4]
	VLD1.P (R12)(R3), [V7.H4]
	VLD1   (R12), [V8.H4]
	SUM4(V0, V2, V3, V4, V5, V6, V7, V8)
	PUT4(R0, v4st)
	ADD    R3, R2
	ADD    R1, R0
	SUBS   $1, R5
	BNE    v4
	RET

#include "textflag.h"

// The AV1 Wiener filter passes in NEON, eight columns at a time. The taps
// are symmetric, so each pass adds the samples that share a tap first, as
// dav1d's wiener_filter7_8bpc_neon does, and multiplies the sums into
// doublewords with VSMULL and VSMLAL.

// WIENERTAPS spreads the first four taps at R9 over the halfwords of
// V16..V19.
#define WIENERTAPS \
	VLD1 (R9), [V31.H4]; \
	VDUP V31.H[0], V16.H8; \
	VDUP V31.H[1], V17.H8; \
	VDUP V31.H[2], V18.H8; \
	VDUP V31.H[3], V19.H8

// WIENERSUM takes the sums V0 (taps 0 and 6), V1 (1 and 5), V2 (2 and 4)
// and V3 (3) into doublewords, shifts them right by sh, rounding, and
// narrows them into the halfwords of V24.
#define WIENERSUM(sh) \
	VSMULL  V16.H4, V0.H4, V24.S4; \
	VSMULL2 V16.H8, V0.H8, V25.S4; \
	VSMLAL  V17.H4, V1.H4, V24.S4; \
	VSMLAL2 V17.H8, V1.H8, V25.S4; \
	VSMLAL  V18.H4, V2.H4, V24.S4; \
	VSMLAL2 V18.H8, V2.H8, V25.S4; \
	VSMLAL  V19.H4, V3.H4, V24.S4; \
	VSMLAL2 V19.H8, V3.H8, V25.S4; \
	VSRSHR  $sh, V24.S4, V24.S4; \
	VSRSHR  $sh, V25.S4, V25.S4; \
	VSQXTN  V24.S4, V24.H4; \
	VSQXTN2 V25.S4, V24.H8

// func av1WienerH(mid *int16, src *int16, ss, w, n, rows int, hf *[7]int16)
TEXT ·av1WienerH(SB), NOSPLIT, $0-56
	MOVD mid+0(FP), R0
	MOVD src+8(FP), R1
	MOVD ss+16(FP), R2
	MOVD w+24(FP), R3
	MOVD n+32(FP), R4
	MOVD rows+40(FP), R5
	MOVD hf+48(FP), R9
	LSL  $1, R2
	LSL  $1, R3
	WIENERTAPS
	MOVD $-2048, R6
	VDUP R6, V20.H8
	MOVD $6143, R6
	VDUP R6, V21.H8

hrow:
	MOVD R1, R10
	MOVD R0, R11
	MOVD R4, R12

hcol:
	VLD1   (R10), [V8.H8, V9.H8]
	VEXT   $2, V9.B16, V8.B16, V1.B16
	VEXT   $4, V9.B16, V8.B16, V2.B16
	VEXT   $6, V9.B16, V8.B16, V3.B16
	VEXT   $8, V9.B16, V8.B16, V4.B16
	VEXT   $10, V9.B16, V8.B16, V5.B16
	VEXT   $12, V9.B16, V8.B16, V6.B16
	VADD   V6.H8, V8.H8, V0.H8
	VADD   V5.H8, V1.H8, V1.H8
	VADD   V4.H8, V2.H8, V2.H8
	WIENERSUM(3)
	VSMAX  V20.H8, V24.H8, V24.H8
	VSMIN  V21.H8, V24.H8, V24.H8
	VST1   [V24.H8], (R11)
	ADD    $16, R10
	ADD    $16, R11
	SUBS   $8, R12
	BNE    hcol
	ADD    R2, R1
	ADD    R3, R0
	SUBS   $1, R5
	BNE    hrow
	RET

// func av1WienerV(dst *byte, ds int, mid *int16, w, n, h int, vf *[7]int16)
TEXT ·av1WienerV(SB), NOSPLIT, $0-56
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R2
	MOVD mid+16(FP), R1
	MOVD w+24(FP), R3
	MOVD n+32(FP), R4
	MOVD h+40(FP), R5
	MOVD vf+48(FP), R9
	LSL  $1, R3
	WIENERTAPS

vrow:
	MOVD R1, R10
	MOVD R0, R11
	MOVD R4, R12

vcol:
	MOVD    R10, R13
	VLD1    (R13), [V0.H8]
	ADD     R3, R13
	VLD1    (R13), [V1.H8]
	ADD     R3, R13
	VLD1    (R13), [V2.H8]
	ADD     R3, R13
	VLD1    (R13), [V3.H8]
	ADD     R3, R13
	VLD1    (R13), [V4.H8]
	ADD     R3, R13
	VLD1    (R13), [V5.H8]
	ADD     R3, R13
	VLD1    (R13), [V6.H8]
	VADD    V6.H8, V0.H8, V0.H8
	VADD    V5.H8, V1.H8, V1.H8
	VADD    V4.H8, V2.H8, V2.H8
	WIENERSUM(11)
	VSQXTUN V24.H8, V24.B8
	VST1    [V24.B8], (R11)
	ADD     $16, R10
	ADD     $8, R11
	SUBS    $8, R12
	BNE     vcol
	ADD     R3, R1
	ADD     R2, R0
	SUBS    $1, R5
	BNE     vrow
	RET

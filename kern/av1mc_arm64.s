#include "textflag.h"

// The AV1 motion compensation passes in NEON, eight samples at a time
// (four for 4-wide blocks). Across, as dav1d's put_8tap_h_neon does, the
// samples widen to halfwords and the eight taps multiply and add in
// halfwords, which the sums fit; down, VSMULL and VSMLAL multiply
// halfwords into doublewords.

// AV1TAPS sign-extends the eight taps at R5 into the halfwords of
// V16..V23.
#define AV1TAPS \
	MOVD  (R5), R6; \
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

// AV1HSUM filters the sixteen bytes at R8, from three samples before the
// first output, into the halfwords of V24: Round2(sum, 2).
#define AV1HSUM \
	VLD1   (R8), [V0.B16]; \
	VUXTL2 V0.B16, V8.H8; \
	VUXTL  V0.B8, V0.H8; \
	VEXT   $2, V8.B16, V0.B16, V1.B16; \
	VEXT   $4, V8.B16, V0.B16, V2.B16; \
	VEXT   $6, V8.B16, V0.B16, V3.B16; \
	VEXT   $8, V8.B16, V0.B16, V4.B16; \
	VEXT   $10, V8.B16, V0.B16, V5.B16; \
	VEXT   $12, V8.B16, V0.B16, V6.B16; \
	VEXT   $14, V8.B16, V0.B16, V7.B16; \
	VMUL   V16.H8, V0.H8, V24.H8; \
	VMLA   V17.H8, V1.H8, V24.H8; \
	VMLA   V18.H8, V2.H8, V24.H8; \
	VMLA   V19.H8, V3.H8, V24.H8; \
	VMLA   V20.H8, V4.H8, V24.H8; \
	VMLA   V21.H8, V5.H8, V24.H8; \
	VMLA   V22.H8, V6.H8, V24.H8; \
	VMLA   V23.H8, V7.H8, V24.H8; \
	VSRSHR $2, V24.H8, V24.H8

// func av1MCH(dst *int16, src *byte, ss, w, rows int, f *[8]int8)
TEXT ·av1MCH(SB), NOSPLIT, $0-48
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD ss+16(FP), R2
	MOVD w+24(FP), R3
	MOVD rows+32(FP), R4
	MOVD f+40(FP), R5
	SUB  $3, R1
	AV1TAPS
	CMP  $4, R3
	BEQ  h4

hrow:
	MOVD R1, R8
	MOVD R3, R10

hcol:
	AV1HSUM
	VST1 [V24.H8], (R0)
	ADD  $16, R0
	ADD  $8, R8
	SUBS $8, R10
	BNE  hcol
	ADD  R2, R1
	SUBS $1, R4
	BNE  hrow
	RET

h4:
	MOVD R1, R8
	AV1HSUM
	VST1 V24.D[0], (R0)
	ADD  $8, R0
	ADD  R2, R1
	SUBS $1, R4
	BNE  h4
	RET

// func av1MCUp(dst *int16, src *byte, ss, w, rows int)
TEXT ·av1MCUp(SB), NOSPLIT, $0-40
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD ss+16(FP), R2
	MOVD w+24(FP), R3
	MOVD rows+32(FP), R4
	CMP  $4, R3
	BEQ  up4

uprow:
	MOVD R1, R8
	MOVD R3, R10

upcol:
	VLD1   (R8), [V0.B8]
	VUSHLL $4, V0.B8, V0.H8
	VST1   [V0.H8], (R0)
	ADD    $16, R0
	ADD    $8, R8
	SUBS   $8, R10
	BNE    upcol
	ADD    R2, R1
	SUBS   $1, R4
	BNE    uprow
	RET

up4:
	VLD1   (R1), V0.S[0]
	VUSHLL $4, V0.B8, V0.H8
	VST1   V0.D[0], (R0)
	ADD    $8, R0
	ADD    R2, R1
	SUBS   $1, R4
	BNE    up4
	RET

// AV1VLOAD loads eight rows of eight halfwords from R8, R11 bytes apart,
// into V0..V7 with LD (a lane load for four).
#define AV1VROWS(LD) \
	MOVD R8, R9; \
	LD(V0); \
	ADD  R11, R9; \
	LD(V1); \
	ADD  R11, R9; \
	LD(V2); \
	ADD  R11, R9; \
	LD(V3); \
	ADD  R11, R9; \
	LD(V4); \
	ADD  R11, R9; \
	LD(V5); \
	ADD  R11, R9; \
	LD(V6); \
	ADD  R11, R9; \
	LD(V7)

#define LD8(v) VLD1 (R9), [v.H8]
#define LD4(v) VLD1 (R9), v.D[0]

// AV1VSUM filters V0..V7 down with the taps into the doublewords of V24
// (columns 0..3) and V25 (4..7), shifted right by sh, rounding, and
// narrows them into the halfwords of V26.
#define AV1VSUM(sh) \
	VSMULL  V16.H4, V0.H4, V24.S4; \
	VSMULL2 V16.H8, V0.H8, V25.S4; \
	VSMLAL  V17.H4, V1.H4, V24.S4; \
	VSMLAL2 V17.H8, V1.H8, V25.S4; \
	VSMLAL  V18.H4, V2.H4, V24.S4; \
	VSMLAL2 V18.H8, V2.H8, V25.S4; \
	VSMLAL  V19.H4, V3.H4, V24.S4; \
	VSMLAL2 V19.H8, V3.H8, V25.S4; \
	VSMLAL  V20.H4, V4.H4, V24.S4; \
	VSMLAL2 V20.H8, V4.H8, V25.S4; \
	VSMLAL  V21.H4, V5.H4, V24.S4; \
	VSMLAL2 V21.H8, V5.H8, V25.S4; \
	VSMLAL  V22.H4, V6.H4, V24.S4; \
	VSMLAL2 V22.H8, V6.H8, V25.S4; \
	VSMLAL  V23.H4, V7.H4, V24.S4; \
	VSMLAL2 V23.H8, V7.H8, V25.S4; \
	VSRSHR  $sh, V24.S4, V24.S4; \
	VSRSHR  $sh, V25.S4, V25.S4; \
	VSQXTN  V24.S4, V26.H4; \
	VSQXTN2 V25.S4, V26.H8

// AV1V runs the pass down over R4 rows of R3 columns from R1, R11 bytes
// apart, into R0, R2 bytes apart, eight columns at a time stored by ST8,
// step bytes on, or four stored by ST4.
#define AV1V(sh, ST8, ST4, step) \
	LSL  $1, R3, R11; \
	CMP  $4, R3; \
	BEQ  v4; \
vrow: \
	MOVD R1, R8; \
	MOVD R0, R7; \
	MOVD R3, R10; \
vcol: \
	AV1VROWS(LD8); \
	AV1VSUM(sh); \
	ST8; \
	ADD  $step, R7; \
	ADD  $16, R8; \
	SUBS $8, R10; \
	BNE  vcol; \
	ADD  R11, R1; \
	ADD  R2, R0; \
	SUBS $1, R4; \
	BNE  vrow; \
	RET; \
v4: \
	MOVD R1, R8; \
	MOVD R0, R7; \
	AV1VROWS(LD4); \
	AV1VSUM(sh); \
	ST4; \
	ADD  R11, R1; \
	ADD  R2, R0; \
	SUBS $1, R4; \
	BNE  v4; \
	RET

#define PUT8 \
	VSQXTUN V26.H8, V26.B8; \
	VST1    [V26.B8], (R7)
#define PUT4 \
	VSQXTUN V26.H8, V26.B8; \
	VST1    V26.S[0], (R7)
#define PREP8 VST1 [V26.H8], (R7)
#define PREP4 VST1 V26.D[0], (R7)

// func av1MCVPut(dst *byte, ds int, mid *int16, w, h int, f *[8]int8)
TEXT ·av1MCVPut(SB), NOSPLIT, $0-48
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R2
	MOVD mid+16(FP), R1
	MOVD w+24(FP), R3
	MOVD h+32(FP), R4
	MOVD f+40(FP), R5
	AV1TAPS
	AV1V(10, PUT8, PUT4, 8)

// func av1MCVPrep(dst *int16, mid *int16, w, h int, f *[8]int8)
TEXT ·av1MCVPrep(SB), NOSPLIT, $0-40
	MOVD dst+0(FP), R0
	MOVD mid+8(FP), R1
	MOVD w+16(FP), R3
	MOVD h+24(FP), R4
	MOVD f+32(FP), R5
	LSL  $1, R3, R2
	AV1TAPS
	AV1V(6, PREP8, PREP4, 16)

// AV1ROWS runs BODY8 over R4 rows of R3 halfwords at R1 (and R5), eight
// at a time, into bytes at R0, R2 bytes apart, or BODY4 four at a time.
// The bodies read from R8 (and R9) and store at R7.
#define AV1ROWS(BODY8, BODY4) \
	CMP  $4, R3; \
	BEQ  r4; \
rrow: \
	MOVD R1, R8; \
	MOVD R5, R9; \
	MOVD R0, R7; \
	MOVD R3, R10; \
rcol: \
	BODY8; \
	ADD  $16, R8; \
	ADD  $16, R9; \
	ADD  $8, R7; \
	SUBS $8, R10; \
	BNE  rcol; \
	MOVD R8, R1; \
	MOVD R9, R5; \
	ADD  R2, R0; \
	SUBS $1, R4; \
	BNE  rrow; \
	RET; \
r4: \
	MOVD R1, R8; \
	MOVD R5, R9; \
	MOVD R0, R7; \
	BODY4; \
	ADD  $8, R1; \
	ADD  $8, R5; \
	ADD  R2, R0; \
	SUBS $1, R4; \
	BNE  r4; \
	RET

#define PACK8 \
	VLD1    (R8), [V0.H8]; \
	VSRSHR  $4, V0.H8, V0.H8; \
	VSQXTUN V0.H8, V0.B8; \
	VST1    [V0.B8], (R7)
#define PACK4 \
	VLD1    (R8), V0.D[0]; \
	VSRSHR  $4, V0.H8, V0.H8; \
	VSQXTUN V0.H8, V0.B8; \
	VST1    V0.S[0], (R7)

// func av1MCPack(dst *byte, ds int, mid *int16, w, h int)
TEXT ·av1MCPack(SB), NOSPLIT, $0-40
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R2
	MOVD mid+16(FP), R1
	MOVD R1, R5
	MOVD w+24(FP), R3
	MOVD h+32(FP), R4
	AV1ROWS(PACK8, PACK4)

#define AVG8 \
	VLD1    (R8), [V0.H8]; \
	VLD1    (R9), [V1.H8]; \
	VADD    V1.H8, V0.H8, V0.H8; \
	VSRSHR  $5, V0.H8, V0.H8; \
	VSQXTUN V0.H8, V0.B8; \
	VST1    [V0.B8], (R7)
#define AVG4 \
	VLD1    (R8), V0.D[0]; \
	VLD1    (R9), V1.D[0]; \
	VADD    V1.H8, V0.H8, V0.H8; \
	VSRSHR  $5, V0.H8, V0.H8; \
	VSQXTUN V0.H8, V0.B8; \
	VST1    V0.S[0], (R7)

// func av1MCAvg(dst *byte, ds int, t0, t1 *int16, w, h int)
TEXT ·av1MCAvg(SB), NOSPLIT, $0-48
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R2
	MOVD t0+16(FP), R1
	MOVD t1+24(FP), R5
	MOVD w+32(FP), R3
	MOVD h+40(FP), R4
	AV1ROWS(AVG8, AVG4)

// AV1WSUM weights the halfwords of V0 by V16 and those of V1 by V17 into
// doublewords, rounds them and shifts them right by 8 into the bytes of
// V0.
#define AV1WSUM \
	VSMULL  V16.H4, V0.H4, V24.S4; \
	VSMULL2 V16.H8, V0.H8, V25.S4; \
	VSMLAL  V17.H4, V1.H4, V24.S4; \
	VSMLAL2 V17.H8, V1.H8, V25.S4; \
	VSRSHR  $8, V24.S4, V24.S4; \
	VSRSHR  $8, V25.S4, V25.S4; \
	VSQXTN  V24.S4, V0.H4; \
	VSQXTN2 V25.S4, V0.H8; \
	VSQXTUN V0.H8, V0.B8

#define WAVG8 \
	VLD1 (R8), [V0.H8]; \
	VLD1 (R9), [V1.H8]; \
	AV1WSUM; \
	VST1 [V0.B8], (R7)
#define WAVG4 \
	VLD1 (R8), V0.D[0]; \
	VLD1 (R9), V1.D[0]; \
	AV1WSUM; \
	VST1 V0.S[0], (R7)

// func av1MCWAvg(dst *byte, ds int, t0, t1 *int16, w, h, fwd int)
TEXT ·av1MCWAvg(SB), NOSPLIT, $0-56
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R2
	MOVD t0+16(FP), R1
	MOVD t1+24(FP), R5
	MOVD w+32(FP), R3
	MOVD h+40(FP), R4
	MOVD fwd+48(FP), R6
	VDUP R6, V16.H8
	MOVD $16, R7
	SUB  R6, R7
	VDUP R7, V17.H8
	AV1ROWS(WAVG8, WAVG4)

#include "textflag.h"

// Lane j of each vector is a pixel of row 3-j: row 0, the top one, is in
// lane 3, so the pixels above rows 1-3 are the reconstructed pixels one
// lane up from the step before and the one above row 0 comes from prev.
// V1 is a (left), V2 b (above), V3 c (above left), V0 the filtered pixels.
//
// Paeth's choice in bytes: with pa = |b-c| and pb = |a-c|, pc = |a+b-2c|
// is pa+pb when a-c and b-c have the same sign, and |pa-pb| when not. So a
// wins on the same sign when pa <= pb and on opposite signs when 2pa <= pb
// (pa <= pb>>1); b wins over c on the same sign, and on opposite signs
// when 2pb <= pa.
#define PAETH4 \
	VEXT  $4, V4.B16, V1.B16, V2.B16; \
	VUMAX V3.B16, V1.B16, V5.B16; \
	VUMIN V3.B16, V1.B16, V6.B16; \
	VCMHS V3.B16, V1.B16, V7.B16; \
	VUMAX V3.B16, V2.B16, V8.B16; \
	VUMIN V3.B16, V2.B16, V9.B16; \
	VCMHS V3.B16, V2.B16, V10.B16; \
	VSUB  V6.B16, V5.B16, V5.B16; \
	VSUB  V9.B16, V8.B16, V8.B16; \
	VCMEQ V10.B16, V7.B16, V7.B16; \
	VUSHR $1, V5.B16, V6.B16; \
	VUSHR $1, V8.B16, V9.B16; \
	VCMHS V8.B16, V5.B16, V10.B16; \
	VCMHS V8.B16, V6.B16, V11.B16; \
	VCMHS V5.B16, V9.B16, V12.B16; \
	VORR  V7.B16, V12.B16, V12.B16; \
	VBSL  V11.B16, V10.B16, V7.B16; \
	VBSL  V3.B16, V2.B16, V12.B16; \
	VBSL  V12.B16, V1.B16, V7.B16; \
	VADD  V7.B16, V0.B16, V0.B16; \
	VORR  V0.B16, V0.B16, V1.B16; \
	VORR  V2.B16, V2.B16, V3.B16

// func unfilterPaeth4(r0, r1, r2, r3, prev *byte, rows, n, bpp int)
TEXT ·unfilterPaeth4(SB), NOSPLIT, $0-64
	MOVD r0+0(FP), R0
	MOVD r1+8(FP), R1
	MOVD r2+16(FP), R2
	MOVD r3+24(FP), R3
	MOVD prev+32(FP), R4
	MOVD rows+40(FP), R5
	MOVD n+48(FP), R6
	MOVD bpp+56(FP), R7

	// Each row's step: bpp, or 0 past the last row.
	MOVD R7, R8
	CMP  $1, R5
	CSEL GT, R7, ZR, R9
	CMP  $2, R5
	CSEL GT, R7, ZR, R10
	CMP  $3, R5
	CSEL GT, R7, ZR, R11

	// a: the pixels left of each row's first.
	SUB   R7, R3, R12
	FMOVS (R12), F1
	SUB   R7, R2, R12
	VLD1  (R12), V1.S[1]
	SUB   R7, R1, R12
	VLD1  (R12), V1.S[2]
	SUB   R7, R0, R12
	VLD1  (R12), V1.S[3]

	// c: above left of each, two pixels back in the row above.
	LSL   $1, R7, R13
	SUB   R13, R2, R12
	FMOVS (R12), F3
	SUB   R13, R1, R12
	VLD1  (R12), V3.S[1]
	SUB   R13, R0, R12
	VLD1  (R12), V3.S[2]
	SUB   R7, R4, R12
	VLD1  (R12), V3.S[3]

	CMP $3, R7
	BEQ paeth3

paeth4:
	FMOVS (R4), F4
	FMOVS (R3), F0
	VLD1  (R2), V0.S[1]
	VLD1  (R1), V0.S[2]
	VLD1  (R0), V0.S[3]
	PAETH4
	VST1.P V0.S[0], (R3)(R11)
	VST1.P V0.S[1], (R2)(R10)
	VST1.P V0.S[2], (R1)(R9)
	VST1.P V0.S[3], (R0)(R8)
	ADD    R7, R4, R4
	SUBS   $1, R6, R6
	BNE    paeth4
	RET

// Three bytes a pixel: 4-byte loads, 2+1-byte stores.
paeth3:
	FMOVS (R4), F4
	FMOVS (R3), F0
	VLD1  (R2), V0.S[1]
	VLD1  (R1), V0.S[2]
	VLD1  (R0), V0.S[3]
	PAETH4
	ADD  $2, R3, R12
	VST1 V0.H[0], (R3)
	VST1 V0.B[2], (R12)
	ADD  $2, R2, R12
	VST1 V0.H[2], (R2)
	VST1 V0.B[6], (R12)
	ADD  $2, R1, R12
	VST1 V0.H[4], (R1)
	VST1 V0.B[10], (R12)
	ADD  $2, R0, R12
	VST1 V0.H[6], (R0)
	VST1 V0.B[14], (R12)
	ADD  R11, R3, R3
	ADD  R10, R2, R2
	ADD  R9, R1, R1
	ADD  R8, R0, R0
	ADD  R7, R4, R4
	SUBS $1, R6, R6
	BNE  paeth3
	RET

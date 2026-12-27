#include "textflag.h"

// The VP9 loop filter kernel on 16-bit samples, in NEON, as the 8-bit one
// of vp9lf_arm64.s is with rows of 8 halfwords, the limits and ranges
// scaled to the bit depth, and filter4's results clipped to its samples
// through V24 and V25. filter16's sums, of 16 12-bit samples, fit
// unsigned halfwords.

// The rows of scratch (R1), and OUT, where their copy starts.
#define P7 0
#define P6 16
#define P5 32
#define P4 48
#define P3 64
#define P2 80
#define P1 96
#define P0 112
#define Q0 128
#define Q1 144
#define Q2 160
#define Q3 176
#define Q4 192
#define Q5 208
#define Q6 224
#define Q7 240
#define OUT 256

#define W(r, f, v) FMOVQ r(R1), f
#define PUT(v, f, r) FMOVQ f, r(R1)
#define PUT4(v, f, r) VSMAX V24.H8, v.H8, v.H8; VSMIN V25.H8, v.H8, v.H8; PUT(v, f, r)

// HROW copies the 8 samples at R5 into row r and its copy, and steps R5
// across the edge.
#define HROW(r) FMOVQ (R5), F0; FMOVQ F0, r(R1); FMOVQ F0, OUT+r(R1); ADD R2, R5

// HOUT steps R5 across the edge and writes row r of the copy there.
#define HOUT(r) ADD R2, R5; FMOVQ OUT+r(R1), F0; FMOVQ F0, (R5)

// TRANSPOSE transposes the 8 halfword rows r0..r7 in place, through
// V16..V31.
#define TRANSPOSE(r0, r1, r2, r3, r4, r5, r6, r7) \
	VTRN1 r1.H8, r0.H8, V16.H8; \
	VTRN2 r1.H8, r0.H8, V17.H8; \
	VTRN1 r3.H8, r2.H8, V18.H8; \
	VTRN2 r3.H8, r2.H8, V19.H8; \
	VTRN1 r5.H8, r4.H8, V20.H8; \
	VTRN2 r5.H8, r4.H8, V21.H8; \
	VTRN1 r7.H8, r6.H8, V22.H8; \
	VTRN2 r7.H8, r6.H8, V23.H8; \
	VTRN1 V18.S4, V16.S4, V24.S4; \
	VTRN2 V18.S4, V16.S4, V26.S4; \
	VTRN1 V19.S4, V17.S4, V25.S4; \
	VTRN2 V19.S4, V17.S4, V27.S4; \
	VTRN1 V22.S4, V20.S4, V28.S4; \
	VTRN2 V22.S4, V20.S4, V30.S4; \
	VTRN1 V23.S4, V21.S4, V29.S4; \
	VTRN2 V23.S4, V21.S4, V31.S4; \
	VZIP1 V28.D2, V24.D2, r0.D2; \
	VZIP2 V28.D2, V24.D2, r4.D2; \
	VZIP1 V29.D2, V25.D2, r1.D2; \
	VZIP2 V29.D2, V25.D2, r5.D2; \
	VZIP1 V30.D2, V26.D2, r2.D2; \
	VZIP2 V30.D2, V26.D2, r6.D2; \
	VZIP1 V31.D2, V27.D2, r3.D2; \
	VZIP2 V31.D2, V27.D2, r7.D2

// func vp9LF16(s *uint16, across, along, kind int, thr uint64, scratch *byte, bd int)
TEXT ·vp9LF16(SB), NOSPLIT, $0-56
	MOVD s+0(FP), R0
	MOVD across+8(FP), R2
	MOVD along+16(FP), R3
	MOVD kind+24(FP), R4
	MOVD scratch+40(FP), R1
	LSL  $1, R2
	LSL  $1, R3
	CMP  $2, R2
	BNE  hload

	// A vertical edge: 8 rows of p7..q7, their halves transposed.
	SUB    $16, R0, R5
	VLD1.P (R5)(R3), [V0.H8, V1.H8]
	VLD1.P (R5)(R3), [V2.H8, V3.H8]
	VLD1.P (R5)(R3), [V4.H8, V5.H8]
	VLD1.P (R5)(R3), [V6.H8, V7.H8]
	VLD1.P (R5)(R3), [V8.H8, V9.H8]
	VLD1.P (R5)(R3), [V10.H8, V11.H8]
	VLD1.P (R5)(R3), [V12.H8, V13.H8]
	VLD1.P (R5)(R3), [V14.H8, V15.H8]
	TRANSPOSE(V0, V2, V4, V6, V8, V10, V12, V14)
	TRANSPOSE(V1, V3, V5, V7, V9, V11, V13, V15)
	FMOVQ  F0, P7(R1)
	FMOVQ  F0, OUT+P7(R1)
	FMOVQ  F2, P6(R1)
	FMOVQ  F2, OUT+P6(R1)
	FMOVQ  F4, P5(R1)
	FMOVQ  F4, OUT+P5(R1)
	FMOVQ  F6, P4(R1)
	FMOVQ  F6, OUT+P4(R1)
	FMOVQ  F8, P3(R1)
	FMOVQ  F8, OUT+P3(R1)
	FMOVQ  F10, P2(R1)
	FMOVQ  F10, OUT+P2(R1)
	FMOVQ  F12, P1(R1)
	FMOVQ  F12, OUT+P1(R1)
	FMOVQ  F14, P0(R1)
	FMOVQ  F14, OUT+P0(R1)
	FMOVQ  F1, Q0(R1)
	FMOVQ  F1, OUT+Q0(R1)
	FMOVQ  F3, Q1(R1)
	FMOVQ  F3, OUT+Q1(R1)
	FMOVQ  F5, Q2(R1)
	FMOVQ  F5, OUT+Q2(R1)
	FMOVQ  F7, Q3(R1)
	FMOVQ  F7, OUT+Q3(R1)
	FMOVQ  F9, Q4(R1)
	FMOVQ  F9, OUT+Q4(R1)
	FMOVQ  F11, Q5(R1)
	FMOVQ  F11, OUT+Q5(R1)
	FMOVQ  F13, Q6(R1)
	FMOVQ  F13, OUT+Q6(R1)
	FMOVQ  F15, Q7(R1)
	FMOVQ  F15, OUT+Q7(R1)
	B      consts

	// A horizontal edge: the 8 rows from p3 to q3, or 16 from p7 to q7.
hload:
	CMP $16, R4
	BEQ hload16
	SUB R2<<2, R0, R5
	HROW(P3)
	HROW(P2)
	HROW(P1)
	HROW(P0)
	HROW(Q0)
	HROW(Q1)
	HROW(Q2)
	HROW(Q3)
	B   consts

hload16:
	SUB R2<<3, R0, R5
	HROW(P7)
	HROW(P6)
	HROW(P5)
	HROW(P4)
	HROW(P3)
	HROW(P2)
	HROW(P1)
	HROW(P0)
	HROW(Q0)
	HROW(Q1)
	HROW(Q2)
	HROW(Q3)
	HROW(Q4)
	HROW(Q5)
	HROW(Q6)
	HROW(Q7)

consts:
	MOVD thr+32(FP), R6
	MOVD bd+48(FP), R9
	SUB  $8, R9, R10
	MOVD $1, R7
	VDUP R7, V16.H8
	LSL  R10, R7, R8
	VDUP R8, V23.H8
	LSL  R9, R7, R8
	SUB  $1, R8
	VDUP R8, V25.H8
	MOVD $3, R7
	VDUP R7, V17.H8
	MOVD $4, R7
	VDUP R7, V18.H8
	MOVD $128, R7
	LSL  R10, R7, R7
	SUB  $1, R7, R8
	VDUP R8, V20.H8
	NEG  R7, R7
	VDUP R7, V19.H8
	MOVD $8, R7
	VDUP R7, V21.H8
	VMOV R6, V22.D[0]
	VEOR V24.B16, V24.B16, V24.B16

filter:
#include "vp9lf_arm64.h"

store:
	// Write the copy back, transposed again for a vertical edge.
	CMP    $2, R2
	BNE    hstore
	FMOVQ  OUT+P7(R1), F0
	FMOVQ  OUT+P6(R1), F2
	FMOVQ  OUT+P5(R1), F4
	FMOVQ  OUT+P4(R1), F6
	FMOVQ  OUT+P3(R1), F8
	FMOVQ  OUT+P2(R1), F10
	FMOVQ  OUT+P1(R1), F12
	FMOVQ  OUT+P0(R1), F14
	FMOVQ  OUT+Q0(R1), F1
	FMOVQ  OUT+Q1(R1), F3
	FMOVQ  OUT+Q2(R1), F5
	FMOVQ  OUT+Q3(R1), F7
	FMOVQ  OUT+Q4(R1), F9
	FMOVQ  OUT+Q5(R1), F11
	FMOVQ  OUT+Q6(R1), F13
	FMOVQ  OUT+Q7(R1), F15
	TRANSPOSE(V0, V2, V4, V6, V8, V10, V12, V14)
	TRANSPOSE(V1, V3, V5, V7, V9, V11, V13, V15)
	SUB    $16, R0, R5
	VST1.P [V0.H8, V1.H8], (R5)(R3)
	VST1.P [V2.H8, V3.H8], (R5)(R3)
	VST1.P [V4.H8, V5.H8], (R5)(R3)
	VST1.P [V6.H8, V7.H8], (R5)(R3)
	VST1.P [V8.H8, V9.H8], (R5)(R3)
	VST1.P [V10.H8, V11.H8], (R5)(R3)
	VST1.P [V12.H8, V13.H8], (R5)(R3)
	VST1.P [V14.H8, V15.H8], (R5)(R3)
	RET

	// A horizontal edge: the rows filter4, filter8 or filter16 change,
	// p1 to q1, p2 to q2 or p6 to q6.
hstore:
	CMP $8, R4
	BEQ hstore8
	BGT hstore16
	ADD R2<<1, R2, R7
	SUB R7, R0, R5
	HOUT(P1)
	HOUT(P0)
	HOUT(Q0)
	HOUT(Q1)
	RET

hstore8:
	SUB R2<<2, R0, R5
	HOUT(P2)
	HOUT(P1)
	HOUT(P0)
	HOUT(Q0)
	HOUT(Q1)
	HOUT(Q2)
	RET

hstore16:
	SUB R2<<3, R0, R5
	HOUT(P6)
	HOUT(P5)
	HOUT(P4)
	HOUT(P3)
	HOUT(P2)
	HOUT(P1)
	HOUT(P0)
	HOUT(Q0)
	HOUT(Q1)
	HOUT(Q2)
	HOUT(Q3)
	HOUT(Q4)
	HOUT(Q5)
	HOUT(Q6)
	RET

done:
	RET

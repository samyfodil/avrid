#include "textflag.h"

// The VP9 loop filter kernel, in NEON. It gathers the 16 samples across
// the edge, p7 to q7, of each of its 8 samples along it into the rows of
// scratch, 8 bytes each, a vertical edge's through a transpose, and a
// copy of them into the 16 rows after; it computes in halfwords on those,
// blending filter4's, filter8's and filter16's results into the copy
// where the masks pick them, and writes the copy back.

// The rows of scratch (R1), and OUT, where their copy starts.
#define P7 0
#define P6 8
#define P5 16
#define P4 24
#define P3 32
#define P2 40
#define P1 48
#define P0 56
#define Q0 64
#define Q1 72
#define Q2 80
#define Q3 88
#define Q4 96
#define Q5 104
#define Q6 112
#define Q7 120
#define OUT 128

// W loads row r into v, whose low half is f, as halfwords.
#define W(r, f, v) FMOVD r(R1), f; VUXTL v.B8, v.H8

// PUT writes the halfwords of v, whose low half is f, to row r,
// saturated to bytes.
#define PUT(v, f, r) VSQXTUN v.H8, v.B8; FMOVD f, r(R1)
#define PUT4(v, f, r) PUT(v, f, r)

// HROW copies the 8 samples at R5 into row r and its copy, and steps R5
// across the edge.
#define HROW(r) FMOVD (R5), F0; FMOVD F0, r(R1); FMOVD F0, OUT+r(R1); ADD R2, R5

// HOUT steps R5 across the edge and writes row r of the copy there.
#define HOUT(r) ADD R2, R5; FMOVD OUT+r(R1), F0; FMOVD F0, (R5)

// VPAIR interleaves the bytes of the copy's rows r and r+8 into v.
#define VPAIR(r, v) FMOVD OUT+r(R1), F0; FMOVD OUT+r+8(R1), F1; VZIP1 V1.B16, V0.B16, v.B16

// func vp9LF(s *byte, across, along, kind int, thr uint64, scratch *byte)
TEXT ·vp9LF(SB), NOSPLIT, $0-48
	MOVD s+0(FP), R0
	MOVD across+8(FP), R2
	MOVD along+16(FP), R3
	MOVD kind+24(FP), R4
	MOVD thr+32(FP), R6
	MOVD scratch+40(FP), R1
	MOVD $1, R7
	VDUP R7, V16.H8
	VDUP R7, V23.H8
	MOVD $3, R7
	VDUP R7, V17.H8
	MOVD $4, R7
	VDUP R7, V18.H8
	MOVD $-128, R7
	VDUP R7, V19.H8
	MOVD $127, R7
	VDUP R7, V20.H8
	MOVD $8, R7
	VDUP R7, V21.H8
	VMOV R6, V22.D[0]
	CMP  $1, R2
	BNE  hload

	// A vertical edge: 8 rows of p7..q7, transposed into V8..V15.
	SUB    $8, R0, R5
	VLD1.P (R5)(R3), [V0.B16]
	VLD1.P (R5)(R3), [V1.B16]
	VLD1.P (R5)(R3), [V2.B16]
	VLD1.P (R5)(R3), [V3.B16]
	VLD1.P (R5)(R3), [V4.B16]
	VLD1.P (R5)(R3), [V5.B16]
	VLD1.P (R5)(R3), [V6.B16]
	VLD1.P (R5)(R3), [V7.B16]
	VZIP1  V1.B16, V0.B16, V8.B16
	VZIP2  V1.B16, V0.B16, V9.B16
	VZIP1  V3.B16, V2.B16, V10.B16
	VZIP2  V3.B16, V2.B16, V11.B16
	VZIP1  V5.B16, V4.B16, V12.B16
	VZIP2  V5.B16, V4.B16, V13.B16
	VZIP1  V7.B16, V6.B16, V14.B16
	VZIP2  V7.B16, V6.B16, V15.B16
	VZIP1  V10.H8, V8.H8, V0.H8
	VZIP2  V10.H8, V8.H8, V1.H8
	VZIP1  V14.H8, V12.H8, V2.H8
	VZIP2  V14.H8, V12.H8, V3.H8
	VZIP1  V11.H8, V9.H8, V4.H8
	VZIP2  V11.H8, V9.H8, V5.H8
	VZIP1  V15.H8, V13.H8, V6.H8
	VZIP2  V15.H8, V13.H8, V7.H8
	VZIP1  V2.S4, V0.S4, V8.S4
	VZIP2  V2.S4, V0.S4, V9.S4
	VZIP1  V3.S4, V1.S4, V10.S4
	VZIP2  V3.S4, V1.S4, V11.S4
	VZIP1  V6.S4, V4.S4, V12.S4
	VZIP2  V6.S4, V4.S4, V13.S4
	VZIP1  V7.S4, V5.S4, V14.S4
	VZIP2  V7.S4, V5.S4, V15.S4
	MOVD   R1, R5
	VST1.P [V8.B16, V9.B16, V10.B16, V11.B16], 64(R5)
	VST1.P [V12.B16, V13.B16, V14.B16, V15.B16], 64(R5)
	VST1.P [V8.B16, V9.B16, V10.B16, V11.B16], 64(R5)
	VST1   [V12.B16, V13.B16, V14.B16, V15.B16], (R5)
	B      filter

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
	B   filter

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

filter:
#include "vp9lf_arm64.h"

store:
	// Write the copy back, transposed again for a vertical edge.
	CMP $1, R2
	BNE hstore
	VPAIR(P7, V8)
	VPAIR(P5, V9)
	VPAIR(P3, V10)
	VPAIR(P1, V11)
	VPAIR(Q0, V12)
	VPAIR(Q2, V13)
	VPAIR(Q4, V14)
	VPAIR(Q6, V15)
	VZIP1  V9.H8, V8.H8, V0.H8
	VZIP2  V9.H8, V8.H8, V1.H8
	VZIP1  V11.H8, V10.H8, V2.H8
	VZIP2  V11.H8, V10.H8, V3.H8
	VZIP1  V13.H8, V12.H8, V4.H8
	VZIP2  V13.H8, V12.H8, V5.H8
	VZIP1  V15.H8, V14.H8, V6.H8
	VZIP2  V15.H8, V14.H8, V7.H8
	VZIP1  V2.S4, V0.S4, V8.S4
	VZIP2  V2.S4, V0.S4, V9.S4
	VZIP1  V6.S4, V4.S4, V10.S4
	VZIP2  V6.S4, V4.S4, V11.S4
	VZIP1  V3.S4, V1.S4, V12.S4
	VZIP2  V3.S4, V1.S4, V13.S4
	VZIP1  V7.S4, V5.S4, V14.S4
	VZIP2  V7.S4, V5.S4, V15.S4
	VZIP1  V10.D2, V8.D2, V0.D2
	VZIP2  V10.D2, V8.D2, V1.D2
	VZIP1  V11.D2, V9.D2, V2.D2
	VZIP2  V11.D2, V9.D2, V3.D2
	VZIP1  V14.D2, V12.D2, V4.D2
	VZIP2  V14.D2, V12.D2, V5.D2
	VZIP1  V15.D2, V13.D2, V6.D2
	VZIP2  V15.D2, V13.D2, V7.D2
	SUB    $8, R0, R5
	VST1.P [V0.B16], (R5)(R3)
	VST1.P [V1.B16], (R5)(R3)
	VST1.P [V2.B16], (R5)(R3)
	VST1.P [V3.B16], (R5)(R3)
	VST1.P [V4.B16], (R5)(R3)
	VST1.P [V5.B16], (R5)(R3)
	VST1.P [V6.B16], (R5)(R3)
	VST1.P [V7.B16], (R5)(R3)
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

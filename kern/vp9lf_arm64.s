#include "textflag.h"

// The VP9 loop filter kernel, in NEON. It gathers the 16 samples across
// the edge, p7 to q7, of each of its 8 samples along it into the rows of
// scratch, 8 bytes each, a vertical edge's through a transpose, and a
// copy of them into the 16 rows after; it computes in halfwords on those,
// blending filter4's, filter8's and filter16's results into the copy
// where the masks pick them, and writes the copy back. V16..V21 hold
// halfwords 1, 3, 4, -128, 127 and 8, V22 thr.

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

// ABSD sets d to |a - b|.
#define ABSD(a, b, d) VSUB b.H8, a.H8, d.H8; VABS d.H8, d.H8

// MAXD raises m to |a - b|, through t.
#define MAXD(a, b, t, m) ABSD(a, b, t); VSMAX t.H8, m.H8, m.H8

// PUT writes the halfwords of v, whose low half is f, to row r,
// saturated to bytes.
#define PUT(v, f, r) VSQXTUN v.H8, v.B8; FMOVD f, r(R1)

// BLEND takes the halfwords of v where mask is set into row r of the
// copy, through V27.
#define BLEND(mask, v, r) W(OUT+r, F27, V27); VBIT mask.B16, v.B16, V27.B16; PUT(V27, F27, OUT+r)

// STEP8 moves the filter8 sum in V8 on a sample, taking a and b and adding
// c and d, and blends its eighth into row r where V14 is set.
#define STEP8(a, b, c, d, r) \
	VSUB  a.H8, V8.H8, V8.H8; \
	VSUB  b.H8, V8.H8, V8.H8; \
	VADD  c.H8, V8.H8, V8.H8; \
	VADD  d.H8, V8.H8, V8.H8; \
	VUSHR $3, V8.H8, V9.H8; \
	BLEND(V14, V9, r)

// OUT16 blends filter16's output for row r, the sum in V2 and row r in
// sixteenths, into row r where V15 is set.
#define OUT16(r) W(r, F3, V3); VADD V3.H8, V2.H8, V4.H8; VUSHR $4, V4.H8, V4.H8; BLEND(V15, V4, r)

// STEP16P writes row r's output and moves the sum on, adding row a and
// taking p7 (V0); STEP16Q adds q7 (V1) and takes row b.
#define STEP16P(r, a) OUT16(r); W(a, F3, V3); VADD V3.H8, V2.H8, V2.H8; VSUB V0.H8, V2.H8, V2.H8
#define STEP16Q(r, b) OUT16(r); VADD V1.H8, V2.H8, V2.H8; W(b, F3, V3); VSUB V3.H8, V2.H8, V2.H8

// HROW copies the 8 samples at R5 into row r and its copy, and steps R5
// across the edge.
#define HROW(r) FMOVD (R5), F0; FMOVD F0, r(R1); FMOVD F0, OUT+r(R1); ADD R2, R5

// HOUT steps R5 across the edge and writes row r of the copy there.
#define HOUT(r) ADD R2, R5; FMOVD OUT+r(R1), F0; FMOVD F0, (R5)

// ZERO sets the flags to whether v is all zero.
#define ZERO(v) VMOV v.D[0], R7; VMOV v.D[1], R8; ORR R8, R7, R7; CMP $0, R7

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
	// filter_mask into V13, flat_mask4 and it into V14, hev_mask into V2,
	// with p3..q3 in V4, V5, V6, V7, V8, V9, V10, V11.
	W(P1, F6, V6)
	W(P0, F7, V7)
	W(Q0, F8, V8)
	W(Q1, F9, V9)
	ABSD(V6, V7, V0)
	ABSD(V9, V8, V1)
	VSMAX V1.H8, V0.H8, V2.H8
	ABSD(V7, V8, V3)
	VADD  V3.H8, V3.H8, V3.H8
	ABSD(V6, V9, V4)
	VUSHR $1, V4.H8, V4.H8
	VADD  V4.H8, V3.H8, V3.H8
	W(P2, F5, V5)
	W(P3, F4, V4)
	W(Q2, F10, V10)
	W(Q3, F11, V11)
	ABSD(V4, V5, V12)
	VSMAX V2.H8, V12.H8, V12.H8
	MAXD(V5, V6, V13, V12)
	MAXD(V10, V9, V13, V12)
	MAXD(V11, V10, V13, V12)
	VSMAX V1.H8, V0.H8, V0.H8
	MAXD(V5, V7, V1, V0)
	MAXD(V10, V8, V1, V0)
	MAXD(V4, V7, V1, V0)
	MAXD(V11, V8, V1, V0)
	VCMGT V16.H8, V0.H8, V0.H8
	VDUP  V22.H[0], V13.H8
	VCMGT V13.H8, V12.H8, V12.H8
	VDUP  V22.H[1], V13.H8
	VCMGT V13.H8, V3.H8, V3.H8
	VORR  V3.B16, V12.B16, V12.B16
	VDUP  V22.H[2], V13.H8
	VCMGT V13.H8, V2.H8, V2.H8
	VNOT  V12.B16, V13.B16
	VBIC  V0.B16, V13.B16, V14.B16

	// Nothing changes where no sample filters; only filter4 runs where
	// none is flat, and filter8 where none is flat to the 8th.
	ZERO(V13)
	BEQ  done
	CMP  $4, R4
	BEQ  filter4
	ZERO(V14)
	BNE  flat
	MOVD $4, R4
	B    filter4

flat:
	CMP $16, R4
	BNE filter4

	// The outer half of flat_mask5, and V14, into V15.
	W(P4, F1, V1)
	ABSD(V1, V7, V0)
	W(P5, F1, V1)
	MAXD(V1, V7, V3, V0)
	W(P6, F1, V1)
	MAXD(V1, V7, V3, V0)
	W(P7, F1, V1)
	MAXD(V1, V7, V3, V0)
	W(Q4, F1, V1)
	MAXD(V1, V8, V3, V0)
	W(Q5, F1, V1)
	MAXD(V1, V8, V3, V0)
	W(Q6, F1, V1)
	MAXD(V1, V8, V3, V0)
	W(Q7, F1, V1)
	MAXD(V1, V8, V3, V0)
	VCMGT V16.H8, V0.H8, V0.H8
	VBIC  V0.B16, V14.B16, V15.B16
	ZERO(V15)
	BNE   filter4
	MOVD  $8, R4

filter4:
	// filter4 in signed halfwords, clamped as signed_char_clamp, where V13
	// is set. The copy still holds p1..q1, so they blend from V6..V9.
	VSUB  V9.H8, V6.H8, V0.H8
	VSMAX V19.H8, V0.H8, V0.H8
	VSMIN V20.H8, V0.H8, V0.H8
	VAND  V2.B16, V0.B16, V0.B16
	VSUB  V7.H8, V8.H8, V1.H8
	VADD  V1.H8, V0.H8, V0.H8
	VADD  V1.H8, V0.H8, V0.H8
	VADD  V1.H8, V0.H8, V0.H8
	VSMAX V19.H8, V0.H8, V0.H8
	VSMIN V20.H8, V0.H8, V0.H8
	VADD  V18.H8, V0.H8, V1.H8
	VSMIN V20.H8, V1.H8, V1.H8
	VSSHR $3, V1.H8, V1.H8
	VADD  V17.H8, V0.H8, V3.H8
	VSMIN V20.H8, V3.H8, V3.H8
	VSSHR $3, V3.H8, V3.H8
	VSUB  V1.H8, V8.H8, V4.H8
	VADD  V3.H8, V7.H8, V5.H8
	VADD  V16.H8, V1.H8, V1.H8
	VSSHR $1, V1.H8, V1.H8
	VBIC  V2.B16, V1.B16, V1.B16
	VSUB  V1.H8, V9.H8, V10.H8
	VADD  V1.H8, V6.H8, V11.H8
	VBIT  V13.B16, V11.B16, V6.B16
	PUT(V6, F6, OUT+P1)
	VBIT  V13.B16, V5.B16, V7.B16
	PUT(V7, F7, OUT+P0)
	VBIT  V13.B16, V4.B16, V8.B16
	PUT(V8, F8, OUT+Q0)
	VBIT  V13.B16, V10.B16, V9.B16
	PUT(V9, F9, OUT+Q1)
	CMP   $4, R4
	BEQ   store

	// filter8 as a running sum of p3..q3 in V0..V7, from 3 p3 + 2 p2 +
	// p1 + p0 + q0 + 4, where V14 is set.
	W(P3, F0, V0)
	W(P2, F1, V1)
	W(P1, F2, V2)
	W(P0, F3, V3)
	W(Q0, F4, V4)
	W(Q1, F5, V5)
	W(Q2, F6, V6)
	W(Q3, F7, V7)
	VADD  V0.H8, V0.H8, V8.H8
	VADD  V0.H8, V8.H8, V8.H8
	VADD  V1.H8, V8.H8, V8.H8
	VADD  V1.H8, V8.H8, V8.H8
	VADD  V2.H8, V8.H8, V8.H8
	VADD  V3.H8, V8.H8, V8.H8
	VADD  V4.H8, V8.H8, V8.H8
	VADD  V18.H8, V8.H8, V8.H8
	VUSHR $3, V8.H8, V9.H8
	BLEND(V14, V9, P2)
	STEP8(V0, V1, V2, V5, P1)
	STEP8(V0, V2, V3, V6, P0)
	STEP8(V0, V3, V4, V7, Q0)
	STEP8(V1, V4, V5, V7, Q1)
	STEP8(V2, V5, V6, V7, Q2)
	CMP   $8, R4
	BEQ   store

	// filter16 as a running sum, from 7 p7 + p6..q0 + 8 in V2, with p7
	// in V0 and q7 in V1, where V15 is set.
	W(P7, F0, V0)
	W(Q7, F1, V1)
	VSHL $3, V0.H8, V2.H8
	VSUB V0.H8, V2.H8, V2.H8
	VADD V21.H8, V2.H8, V2.H8
	W(P6, F3, V3)
	VADD V3.H8, V2.H8, V2.H8
	W(P5, F3, V3)
	VADD V3.H8, V2.H8, V2.H8
	W(P4, F3, V3)
	VADD V3.H8, V2.H8, V2.H8
	W(P3, F3, V3)
	VADD V3.H8, V2.H8, V2.H8
	W(P2, F3, V3)
	VADD V3.H8, V2.H8, V2.H8
	W(P1, F3, V3)
	VADD V3.H8, V2.H8, V2.H8
	W(P0, F3, V3)
	VADD V3.H8, V2.H8, V2.H8
	W(Q0, F3, V3)
	VADD V3.H8, V2.H8, V2.H8
	STEP16P(P6, Q1)
	STEP16P(P5, Q2)
	STEP16P(P4, Q3)
	STEP16P(P3, Q4)
	STEP16P(P2, Q5)
	STEP16P(P1, Q6)
	STEP16P(P0, Q7)
	STEP16Q(Q0, P6)
	STEP16Q(Q1, P5)
	STEP16Q(Q2, P4)
	STEP16Q(Q3, P3)
	STEP16Q(Q4, P2)
	STEP16Q(Q5, P1)
	OUT16(Q6)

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

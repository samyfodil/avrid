// The VP9 loop filter's masks and filters, for the kernels of
// vp9lf_arm64.s and vp9lf16_arm64.s, on the rows of scratch at R1 in
// halfwords: W and PUT load and store a row, PUT4 one filter4 changes. R4
// is the filter. V16..V21 hold halfwords 1, 3, 4, the least and the
// largest of filter4's signed range, and 8, V22 thr, V23 the flatness
// threshold. The filters go on at store, or at done if no sample changes.

// ABSD sets d to |a - b|.
#define ABSD(a, b, d) VSUB b.H8, a.H8, d.H8; VABS d.H8, d.H8

// MAXD raises m to |a - b|, through t.
#define MAXD(a, b, t, m) ABSD(a, b, t); VSMAX t.H8, m.H8, m.H8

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

// ZERO sets the flags to whether v is all zero.
#define ZERO(v) VMOV v.D[0], R7; VMOV v.D[1], R8; ORR R8, R7, R7; CMP $0, R7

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
	VCMGT V23.H8, V0.H8, V0.H8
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
	VCMGT V23.H8, V0.H8, V0.H8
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
	PUT4(V6, F6, OUT+P1)
	VBIT  V13.B16, V5.B16, V7.B16
	PUT4(V7, F7, OUT+P0)
	VBIT  V13.B16, V4.B16, V8.B16
	PUT4(V8, F8, OUT+Q0)
	VBIT  V13.B16, V10.B16, V9.B16
	PUT4(V9, F9, OUT+Q1)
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

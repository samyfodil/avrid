// The VP9 loop filter's masks and filters, for the kernels of
// vp9lf_amd64.s and vp9lf16_amd64.s, on the rows of scratch at DI in
// halfwords: W and PUT load and store a row, PUT4 one filter4 changes. CX
// is the filter and DX thr. ONE, THREE, FOUR and EIGHT are halfwords of
// those values, LO4 and HI4 the least and the largest of filter4's
// signed range and FLAT the flatness threshold. The filters go on at
// store, or at done if no sample changes.

// ABSD sets d to |a - b|.
#define ABSD(a, b, d) VPSUBW b, a, d; VPABSW d, d

// MAXD raises m to |a - b|, through t.
#define MAXD(a, b, t, m) ABSD(a, b, t); VPMAXSW t, m, m

// BLEND takes the halfwords of x where mask is set into row r of the
// copy, through t.
#define BLEND(mask, x, r, t) W(OUT+r, t); VPBLENDVB mask, x, t, t; PUT(t, OUT+r)

// THR sets every halfword of x to the one at bit k of thr (DX).
#define THR(k, x) VMOVQ DX, x; VPSRLQ $k, x, x; VPBROADCASTW x, x

// STEP8 moves the filter8 sum in X8 on a sample, taking a and b and adding
// c and d, and blends its eighth into row r where X14 is set.
#define STEP8(a, b, c, d, r) \
	VPSUBW a, X8, X8; \
	VPSUBW b, X8, X8; \
	VPADDW c, X8, X8; \
	VPADDW d, X8, X8; \
	VPSRLW $3, X8, X9; \
	BLEND(X14, X9, r, X10)

// OUT16 blends filter16's output for row r, the sum in X2 and row r in
// sixteenths, into row r where X15 is set.
#define OUT16(r) W(r, X3); VPADDW X3, X2, X4; VPSRLW $4, X4, X4; BLEND(X15, X4, r, X5)

// STEP16P writes row r's output and moves the sum on, adding row a and
// taking p7 (X0); STEP16Q adds q7 (X1) and takes row b.
#define STEP16P(r, a) OUT16(r); W(a, X3); VPADDW X3, X2, X2; VPSUBW X0, X2, X2
#define STEP16Q(r, b) OUT16(r); VPADDW X1, X2, X2; W(b, X3); VPSUBW X3, X2, X2

	// filter_mask into X13, flat_mask4 and it into X14, hev_mask into X2,
	// with p3..q3 in X4, X5, X6, X7, X8, X9, X10, X11.
	W(P1, X6)
	W(P0, X7)
	W(Q0, X8)
	W(Q1, X9)
	ABSD(X6, X7, X0)
	ABSD(X9, X8, X1)
	VPMAXSW X1, X0, X2
	ABSD(X7, X8, X3)
	VPADDW  X3, X3, X3
	ABSD(X6, X9, X4)
	VPSRLW  $1, X4, X4
	VPADDW  X4, X3, X3
	W(P2, X5)
	W(P3, X4)
	W(Q2, X10)
	W(Q3, X11)
	ABSD(X4, X5, X12)
	VPMAXSW X2, X12, X12
	MAXD(X5, X6, X13, X12)
	MAXD(X10, X9, X13, X12)
	MAXD(X11, X10, X13, X12)
	VPMAXSW X1, X0, X0
	MAXD(X5, X7, X1, X0)
	MAXD(X10, X8, X1, X0)
	MAXD(X4, X7, X1, X0)
	MAXD(X11, X8, X1, X0)
	VPCMPGTW FLAT, X0, X0
	VMOVQ    DX, X13
	VPBROADCASTW X13, X13
	VPCMPGTW X13, X12, X12
	THR(16, X13)
	VPCMPGTW X13, X3, X3
	VPOR     X3, X12, X12
	THR(32, X13)
	VPCMPGTW X13, X2, X2
	VPCMPEQW X13, X13, X13
	VPXOR    X12, X13, X13
	VPANDN   X13, X0, X14

	// Nothing changes where no sample filters; only filter4 runs where
	// none is flat, and filter8 where none is flat to the 8th.
	VPTEST X13, X13
	JEQ    done
	CMPQ   CX, $4
	JEQ    filter4
	VPTEST X14, X14
	JNE    flat
	MOVQ   $4, CX
	JMP    filter4

flat:
	CMPQ CX, $16
	JNE  filter4

	// The outer half of flat_mask5, and X14, into X15.
	W(P4, X1)
	ABSD(X1, X7, X0)
	W(P5, X1)
	MAXD(X1, X7, X3, X0)
	W(P6, X1)
	MAXD(X1, X7, X3, X0)
	W(P7, X1)
	MAXD(X1, X7, X3, X0)
	W(Q4, X1)
	MAXD(X1, X8, X3, X0)
	W(Q5, X1)
	MAXD(X1, X8, X3, X0)
	W(Q6, X1)
	MAXD(X1, X8, X3, X0)
	W(Q7, X1)
	MAXD(X1, X8, X3, X0)
	VPCMPGTW FLAT, X0, X0
	VPANDN   X14, X0, X15
	VPTEST   X15, X15
	JNE      filter4
	MOVQ     $8, CX

filter4:
	// filter4 in signed halfwords, clamped as signed_char_clamp, where X13
	// is set. The copy still holds p1..q1, so they blend from X6..X9.
	VPSUBW    X9, X6, X0
	VPMAXSW   LO4, X0, X0
	VPMINSW   HI4, X0, X0
	VPAND     X2, X0, X0
	VPSUBW    X7, X8, X1
	VPADDW    X1, X0, X0
	VPADDW    X1, X0, X0
	VPADDW    X1, X0, X0
	VPMAXSW   LO4, X0, X0
	VPMINSW   HI4, X0, X0
	VPADDW    FOUR, X0, X1
	VPMINSW   HI4, X1, X1
	VPSRAW    $3, X1, X1
	VPADDW    THREE, X0, X3
	VPMINSW   HI4, X3, X3
	VPSRAW    $3, X3, X3
	VPSUBW    X1, X8, X4
	VPADDW    X3, X7, X5
	VPADDW    ONE, X1, X1
	VPSRAW    $1, X1, X1
	VPANDN    X1, X2, X1
	VPSUBW    X1, X9, X10
	VPADDW    X1, X6, X11
	VPBLENDVB X13, X11, X6, X6
	PUT4(X6, OUT+P1)
	VPBLENDVB X13, X5, X7, X7
	PUT4(X7, OUT+P0)
	VPBLENDVB X13, X4, X8, X8
	PUT4(X8, OUT+Q0)
	VPBLENDVB X13, X10, X9, X9
	PUT4(X9, OUT+Q1)
	CMPQ      CX, $4
	JEQ       store

	// filter8 as a running sum of p3..q3 in X0..X7, from 3 p3 + 2 p2 +
	// p1 + p0 + q0 + 4, where X14 is set.
	W(P3, X0)
	W(P2, X1)
	W(P1, X2)
	W(P0, X3)
	W(Q0, X4)
	W(Q1, X5)
	W(Q2, X6)
	W(Q3, X7)
	VPADDW X0, X0, X8
	VPADDW X0, X8, X8
	VPADDW X1, X8, X8
	VPADDW X1, X8, X8
	VPADDW X2, X8, X8
	VPADDW X3, X8, X8
	VPADDW X4, X8, X8
	VPADDW FOUR, X8, X8
	VPSRLW $3, X8, X9
	BLEND(X14, X9, P2, X10)
	STEP8(X0, X1, X2, X5, P1)
	STEP8(X0, X2, X3, X6, P0)
	STEP8(X0, X3, X4, X7, Q0)
	STEP8(X1, X4, X5, X7, Q1)
	STEP8(X2, X5, X6, X7, Q2)
	CMPQ CX, $8
	JEQ  store

	// filter16 as a running sum, from 7 p7 + p6..q0 + 8 in X2, with p7
	// in X0 and q7 in X1, where X15 is set.
	W(P7, X0)
	W(Q7, X1)
	VPSLLW $3, X0, X2
	VPSUBW X0, X2, X2
	VPADDW EIGHT, X2, X2
	W(P6, X3)
	VPADDW X3, X2, X2
	W(P5, X3)
	VPADDW X3, X2, X2
	W(P4, X3)
	VPADDW X3, X2, X2
	W(P3, X3)
	VPADDW X3, X2, X2
	W(P2, X3)
	VPADDW X3, X2, X2
	W(P1, X3)
	VPADDW X3, X2, X2
	W(P0, X3)
	VPADDW X3, X2, X2
	W(Q0, X3)
	VPADDW X3, X2, X2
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

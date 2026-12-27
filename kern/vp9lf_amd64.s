#include "textflag.h"

// The VP9 loop filter kernel, in AVX2. It gathers the 16 samples across
// the edge, p7 to q7, of each of its 8 samples along it into the rows of
// scratch, 8 bytes each, a vertical edge's through a transpose, and a
// copy of them into the 16 rows after; it computes in halfwords on those,
// blending filter4's, filter8's and filter16's results into the copy
// where the masks pick them, and writes the copy back.

// Halfwords 1, 3, 4, -128, 127 and 8.
DATA vp9lfc<>+0x00(SB)/8, $0x0001000100010001
DATA vp9lfc<>+0x08(SB)/8, $0x0001000100010001
DATA vp9lfc<>+0x10(SB)/8, $0x0003000300030003
DATA vp9lfc<>+0x18(SB)/8, $0x0003000300030003
DATA vp9lfc<>+0x20(SB)/8, $0x0004000400040004
DATA vp9lfc<>+0x28(SB)/8, $0x0004000400040004
DATA vp9lfc<>+0x30(SB)/8, $0xff80ff80ff80ff80
DATA vp9lfc<>+0x38(SB)/8, $0xff80ff80ff80ff80
DATA vp9lfc<>+0x40(SB)/8, $0x007f007f007f007f
DATA vp9lfc<>+0x48(SB)/8, $0x007f007f007f007f
DATA vp9lfc<>+0x50(SB)/8, $0x0008000800080008
DATA vp9lfc<>+0x58(SB)/8, $0x0008000800080008
GLOBL vp9lfc<>(SB), RODATA|NOPTR, $96

#define ONE vp9lfc<>+0x00(SB)
#define THREE vp9lfc<>+0x10(SB)
#define FOUR vp9lfc<>+0x20(SB)
#define MIN8 vp9lfc<>+0x30(SB)
#define MAX8 vp9lfc<>+0x40(SB)
#define EIGHT vp9lfc<>+0x50(SB)

// The rows of scratch (DI), and OUT, where their copy starts.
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

// W loads row r into x as halfwords.
#define W(r, x) VPMOVZXBW r(DI), x

// ABSD sets d to |a - b|.
#define ABSD(a, b, d) VPSUBW b, a, d; VPABSW d, d

// MAXD raises m to |a - b|, through t.
#define MAXD(a, b, t, m) ABSD(a, b, t); VPMAXSW t, m, m

// PUT writes the halfwords of x to row r, saturated to bytes.
#define PUT(x, r) VPACKUSWB x, x, x; VMOVQ x, r(DI)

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

// HROW copies the 8 samples at R8 into row r and its copy, and steps R8
// across the edge.
#define HROW(r) VMOVQ (R8), X0; VMOVQ X0, r(DI); VMOVQ X0, OUT+r(DI); ADDQ AX, R8

// HOUT steps R8 across the edge and writes row r of the copy there.
#define HOUT(r) ADDQ AX, R8; VMOVQ OUT+r(DI), X0; VMOVQ X0, (R8)

// VROWS stores x, rows r and r+8 from the transpose, and its copy.
#define VROWS(x, r) VMOVDQU x, r(DI); VMOVDQU x, OUT+r(DI)

// VPAIR interleaves the bytes of the copy's rows r and r+8 into x.
#define VPAIR(r, x) VMOVQ OUT+r(DI), X0; VMOVQ OUT+r+8(DI), X1; VPUNPCKLBW X1, X0, x

// func vp9LF(s *byte, across, along, kind int, thr uint64, scratch *byte)
TEXT ·vp9LF(SB), NOSPLIT, $0-48
	MOVQ s+0(FP), SI
	MOVQ across+8(FP), AX
	MOVQ along+16(FP), BX
	MOVQ kind+24(FP), CX
	MOVQ thr+32(FP), DX
	MOVQ scratch+40(FP), DI
	CMPQ AX, $1
	JNE  hload

	// A vertical edge: 8 rows of p7..q7, transposed into X8..X15.
	LEAQ    -8(SI), R8
	VMOVDQU (R8), X0
	ADDQ    BX, R8
	VMOVDQU (R8), X1
	ADDQ    BX, R8
	VMOVDQU (R8), X2
	ADDQ    BX, R8
	VMOVDQU (R8), X3
	ADDQ    BX, R8
	VMOVDQU (R8), X4
	ADDQ    BX, R8
	VMOVDQU (R8), X5
	ADDQ    BX, R8
	VMOVDQU (R8), X6
	ADDQ    BX, R8
	VMOVDQU (R8), X7
	VPUNPCKLBW X1, X0, X8
	VPUNPCKHBW X1, X0, X9
	VPUNPCKLBW X3, X2, X10
	VPUNPCKHBW X3, X2, X11
	VPUNPCKLBW X5, X4, X12
	VPUNPCKHBW X5, X4, X13
	VPUNPCKLBW X7, X6, X14
	VPUNPCKHBW X7, X6, X15
	VPUNPCKLWD X10, X8, X0
	VPUNPCKHWD X10, X8, X1
	VPUNPCKLWD X14, X12, X2
	VPUNPCKHWD X14, X12, X3
	VPUNPCKLWD X11, X9, X4
	VPUNPCKHWD X11, X9, X5
	VPUNPCKLWD X15, X13, X6
	VPUNPCKHWD X15, X13, X7
	VPUNPCKLDQ X2, X0, X8
	VPUNPCKHDQ X2, X0, X9
	VPUNPCKLDQ X3, X1, X10
	VPUNPCKHDQ X3, X1, X11
	VPUNPCKLDQ X6, X4, X12
	VPUNPCKHDQ X6, X4, X13
	VPUNPCKLDQ X7, X5, X14
	VPUNPCKHDQ X7, X5, X15
	VROWS(X8, P7)
	VROWS(X9, P5)
	VROWS(X10, P3)
	VROWS(X11, P1)
	VROWS(X12, Q0)
	VROWS(X13, Q2)
	VROWS(X14, Q4)
	VROWS(X15, Q6)
	JMP filter

	// A horizontal edge: the 8 rows from p3 to q3, or 16 from p7 to q7.
hload:
	CMPQ CX, $16
	JEQ  hload16
	MOVQ AX, R8
	SHLQ $2, R8
	NEGQ R8
	ADDQ SI, R8
	HROW(P3)
	HROW(P2)
	HROW(P1)
	HROW(P0)
	HROW(Q0)
	HROW(Q1)
	HROW(Q2)
	HROW(Q3)
	JMP  filter

hload16:
	MOVQ AX, R8
	SHLQ $3, R8
	NEGQ R8
	ADDQ SI, R8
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
	VPCMPGTW ONE, X0, X0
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
	VPCMPGTW ONE, X0, X0
	VPANDN   X14, X0, X15
	VPTEST   X15, X15
	JNE      filter4
	MOVQ     $8, CX

filter4:
	// filter4 in signed halfwords, clamped as signed_char_clamp, where X13
	// is set. The copy still holds p1..q1, so they blend from X6..X9.
	VPSUBW    X9, X6, X0
	VPMAXSW   MIN8, X0, X0
	VPMINSW   MAX8, X0, X0
	VPAND     X2, X0, X0
	VPSUBW    X7, X8, X1
	VPADDW    X1, X0, X0
	VPADDW    X1, X0, X0
	VPADDW    X1, X0, X0
	VPMAXSW   MIN8, X0, X0
	VPMINSW   MAX8, X0, X0
	VPADDW    FOUR, X0, X1
	VPMINSW   MAX8, X1, X1
	VPSRAW    $3, X1, X1
	VPADDW    THREE, X0, X3
	VPMINSW   MAX8, X3, X3
	VPSRAW    $3, X3, X3
	VPSUBW    X1, X8, X4
	VPADDW    X3, X7, X5
	VPADDW    ONE, X1, X1
	VPSRAW    $1, X1, X1
	VPANDN    X1, X2, X1
	VPSUBW    X1, X9, X10
	VPADDW    X1, X6, X11
	VPBLENDVB X13, X11, X6, X6
	PUT(X6, OUT+P1)
	VPBLENDVB X13, X5, X7, X7
	PUT(X7, OUT+P0)
	VPBLENDVB X13, X4, X8, X8
	PUT(X8, OUT+Q0)
	VPBLENDVB X13, X10, X9, X9
	PUT(X9, OUT+Q1)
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

store:
	// Write the copy back, transposed again for a vertical edge.
	CMPQ AX, $1
	JNE  hstore
	VPAIR(P7, X8)
	VPAIR(P5, X9)
	VPAIR(P3, X10)
	VPAIR(P1, X11)
	VPAIR(Q0, X12)
	VPAIR(Q2, X13)
	VPAIR(Q4, X14)
	VPAIR(Q6, X15)
	VPUNPCKLWD  X9, X8, X0
	VPUNPCKHWD  X9, X8, X1
	VPUNPCKLWD  X11, X10, X2
	VPUNPCKHWD  X11, X10, X3
	VPUNPCKLWD  X13, X12, X4
	VPUNPCKHWD  X13, X12, X5
	VPUNPCKLWD  X15, X14, X6
	VPUNPCKHWD  X15, X14, X7
	VPUNPCKLDQ  X2, X0, X8
	VPUNPCKHDQ  X2, X0, X9
	VPUNPCKLDQ  X6, X4, X10
	VPUNPCKHDQ  X6, X4, X11
	VPUNPCKLDQ  X3, X1, X12
	VPUNPCKHDQ  X3, X1, X13
	VPUNPCKLDQ  X7, X5, X14
	VPUNPCKHDQ  X7, X5, X15
	VPUNPCKLQDQ X10, X8, X0
	VPUNPCKHQDQ X10, X8, X1
	VPUNPCKLQDQ X11, X9, X2
	VPUNPCKHQDQ X11, X9, X3
	VPUNPCKLQDQ X14, X12, X4
	VPUNPCKHQDQ X14, X12, X5
	VPUNPCKLQDQ X15, X13, X6
	VPUNPCKHQDQ X15, X13, X7
	LEAQ    -8(SI), R8
	VMOVDQU X0, (R8)
	ADDQ    BX, R8
	VMOVDQU X1, (R8)
	ADDQ    BX, R8
	VMOVDQU X2, (R8)
	ADDQ    BX, R8
	VMOVDQU X3, (R8)
	ADDQ    BX, R8
	VMOVDQU X4, (R8)
	ADDQ    BX, R8
	VMOVDQU X5, (R8)
	ADDQ    BX, R8
	VMOVDQU X6, (R8)
	ADDQ    BX, R8
	VMOVDQU X7, (R8)
	RET

	// A horizontal edge: the rows filter4, filter8 or filter16 change,
	// p1 to q1, p2 to q2 or p6 to q6.
hstore:
	CMPQ CX, $8
	JEQ  hstore8
	JGT  hstore16
	LEAQ (AX)(AX*2), R8
	NEGQ R8
	ADDQ SI, R8
	HOUT(P1)
	HOUT(P0)
	HOUT(Q0)
	HOUT(Q1)
	RET

hstore8:
	MOVQ AX, R8
	SHLQ $2, R8
	NEGQ R8
	ADDQ SI, R8
	HOUT(P2)
	HOUT(P1)
	HOUT(P0)
	HOUT(Q0)
	HOUT(Q1)
	HOUT(Q2)
	RET

hstore16:
	MOVQ AX, R8
	SHLQ $3, R8
	NEGQ R8
	ADDQ SI, R8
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

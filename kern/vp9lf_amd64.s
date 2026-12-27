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
#define LO4 vp9lfc<>+0x30(SB)
#define HI4 vp9lfc<>+0x40(SB)
#define FLAT ONE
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

// PUT writes the halfwords of x to row r, saturated to bytes.
#define PUT(x, r) VPACKUSWB x, x, x; VMOVQ x, r(DI)
#define PUT4(x, r) PUT(x, r)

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
#include "vp9lf_amd64.h"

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

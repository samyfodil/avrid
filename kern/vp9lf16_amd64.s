#include "textflag.h"

// The VP9 loop filter kernel on 16-bit samples, in AVX2, as the 8-bit one
// of vp9lf_amd64.s is with rows of 8 halfwords, the limits and ranges
// scaled to the bit depth from R9 on, and filter4's results clipped to
// its samples. A vertical edge's two halves transpose together in the
// lanes of Y registers. filter16's sums, of 16 12-bit samples, fit
// unsigned halfwords.

// Halfwords 1, 3, 4, 8 and 0, then for bit depths 8, 10 and 12 the least
// and the largest of filter4's range, the flatness threshold and the
// largest sample.
DATA vp9lf16c<>+0x00(SB)/8, $0x0001000100010001
DATA vp9lf16c<>+0x08(SB)/8, $0x0001000100010001
DATA vp9lf16c<>+0x10(SB)/8, $0x0003000300030003
DATA vp9lf16c<>+0x18(SB)/8, $0x0003000300030003
DATA vp9lf16c<>+0x20(SB)/8, $0x0004000400040004
DATA vp9lf16c<>+0x28(SB)/8, $0x0004000400040004
DATA vp9lf16c<>+0x30(SB)/8, $0x0008000800080008
DATA vp9lf16c<>+0x38(SB)/8, $0x0008000800080008
DATA vp9lf16c<>+0x40(SB)/8, $0x0000000000000000
DATA vp9lf16c<>+0x48(SB)/8, $0x0000000000000000
DATA vp9lf16c<>+0x50(SB)/8, $0xff80ff80ff80ff80
DATA vp9lf16c<>+0x58(SB)/8, $0xff80ff80ff80ff80
DATA vp9lf16c<>+0x60(SB)/8, $0x007f007f007f007f
DATA vp9lf16c<>+0x68(SB)/8, $0x007f007f007f007f
DATA vp9lf16c<>+0x70(SB)/8, $0x0001000100010001
DATA vp9lf16c<>+0x78(SB)/8, $0x0001000100010001
DATA vp9lf16c<>+0x80(SB)/8, $0x00ff00ff00ff00ff
DATA vp9lf16c<>+0x88(SB)/8, $0x00ff00ff00ff00ff
DATA vp9lf16c<>+0x90(SB)/8, $0xfe00fe00fe00fe00
DATA vp9lf16c<>+0x98(SB)/8, $0xfe00fe00fe00fe00
DATA vp9lf16c<>+0xa0(SB)/8, $0x01ff01ff01ff01ff
DATA vp9lf16c<>+0xa8(SB)/8, $0x01ff01ff01ff01ff
DATA vp9lf16c<>+0xb0(SB)/8, $0x0004000400040004
DATA vp9lf16c<>+0xb8(SB)/8, $0x0004000400040004
DATA vp9lf16c<>+0xc0(SB)/8, $0x03ff03ff03ff03ff
DATA vp9lf16c<>+0xc8(SB)/8, $0x03ff03ff03ff03ff
DATA vp9lf16c<>+0xd0(SB)/8, $0xf800f800f800f800
DATA vp9lf16c<>+0xd8(SB)/8, $0xf800f800f800f800
DATA vp9lf16c<>+0xe0(SB)/8, $0x07ff07ff07ff07ff
DATA vp9lf16c<>+0xe8(SB)/8, $0x07ff07ff07ff07ff
DATA vp9lf16c<>+0xf0(SB)/8, $0x0010001000100010
DATA vp9lf16c<>+0xf8(SB)/8, $0x0010001000100010
DATA vp9lf16c<>+0x100(SB)/8, $0x0fff0fff0fff0fff
DATA vp9lf16c<>+0x108(SB)/8, $0x0fff0fff0fff0fff
GLOBL vp9lf16c<>(SB), RODATA|NOPTR, $0x110

#define ONE vp9lf16c<>+0x00(SB)
#define THREE vp9lf16c<>+0x10(SB)
#define FOUR vp9lf16c<>+0x20(SB)
#define EIGHT vp9lf16c<>+0x30(SB)
#define ZERO vp9lf16c<>+0x40(SB)
#define LO4 0(R9)
#define HI4 16(R9)
#define FLAT 32(R9)
#define TOP 48(R9)

// The rows of scratch (DI), and OUT, where their copy starts.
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

#define W(r, x) VMOVDQU r(DI), x
#define PUT(x, r) VMOVDQU x, r(DI)
#define PUT4(x, r) VPMAXSW ZERO, x, x; VPMINSW TOP, x, x; PUT(x, r)

// HROW copies the 8 samples at R8 into row r and its copy, and steps R8
// across the edge.
#define HROW(r) VMOVDQU (R8), X0; VMOVDQU X0, r(DI); VMOVDQU X0, OUT+r(DI); ADDQ AX, R8

// HOUT steps R8 across the edge and writes row r of the copy there.
#define HOUT(r) ADDQ AX, R8; VMOVDQU OUT+r(DI), X0; VMOVDQU X0, (R8)

// TRANSPOSE transposes the 8 rows of halfwords in each lane of Y0..Y7
// into Y8..Y15.
#define TRANSPOSE \
	VPUNPCKLWD  Y1, Y0, Y8; \
	VPUNPCKHWD  Y1, Y0, Y9; \
	VPUNPCKLWD  Y3, Y2, Y10; \
	VPUNPCKHWD  Y3, Y2, Y11; \
	VPUNPCKLWD  Y5, Y4, Y12; \
	VPUNPCKHWD  Y5, Y4, Y13; \
	VPUNPCKLWD  Y7, Y6, Y14; \
	VPUNPCKHWD  Y7, Y6, Y15; \
	VPUNPCKLDQ  Y10, Y8, Y0; \
	VPUNPCKHDQ  Y10, Y8, Y1; \
	VPUNPCKLDQ  Y11, Y9, Y2; \
	VPUNPCKHDQ  Y11, Y9, Y3; \
	VPUNPCKLDQ  Y14, Y12, Y4; \
	VPUNPCKHDQ  Y14, Y12, Y5; \
	VPUNPCKLDQ  Y15, Y13, Y6; \
	VPUNPCKHDQ  Y15, Y13, Y7; \
	VPUNPCKLQDQ Y4, Y0, Y8; \
	VPUNPCKHQDQ Y4, Y0, Y9; \
	VPUNPCKLQDQ Y5, Y1, Y10; \
	VPUNPCKHQDQ Y5, Y1, Y11; \
	VPUNPCKLQDQ Y6, Y2, Y12; \
	VPUNPCKHQDQ Y6, Y2, Y13; \
	VPUNPCKLQDQ Y7, Y3, Y14; \
	VPUNPCKHQDQ Y7, Y3, Y15

// VCOLS stores the columns in y, whose low lane is x, of the transposed p
// half and q half at row r and row r+Q0, and in the copy.
#define VCOLS(x, y, r) \
	VMOVDQU      x, r(DI); \
	VMOVDQU      x, OUT+r(DI); \
	VEXTRACTI128 $1, y, Q0+r(DI); \
	VEXTRACTI128 $1, y, OUT+Q0+r(DI)

// func vp9LF16(s *uint16, across, along, kind int, thr uint64, scratch *byte, bd int)
TEXT ·vp9LF16(SB), NOSPLIT, $0-56
	MOVQ s+0(FP), SI
	MOVQ across+8(FP), AX
	MOVQ along+16(FP), BX
	MOVQ kind+24(FP), CX
	MOVQ thr+32(FP), DX
	MOVQ scratch+40(FP), DI
	MOVQ bd+48(FP), R9
	SUBQ $8, R9
	SHLQ $5, R9
	LEAQ vp9lf16c<>+0x50(SB), R10
	ADDQ R10, R9
	SHLQ $1, AX
	SHLQ $1, BX
	CMPQ AX, $2
	JNE  hload

	// A vertical edge: 8 rows of p7..q7.
	LEAQ    -16(SI), R8
	VMOVDQU (R8), Y0
	ADDQ    BX, R8
	VMOVDQU (R8), Y1
	ADDQ    BX, R8
	VMOVDQU (R8), Y2
	ADDQ    BX, R8
	VMOVDQU (R8), Y3
	ADDQ    BX, R8
	VMOVDQU (R8), Y4
	ADDQ    BX, R8
	VMOVDQU (R8), Y5
	ADDQ    BX, R8
	VMOVDQU (R8), Y6
	ADDQ    BX, R8
	VMOVDQU (R8), Y7
	TRANSPOSE
	VCOLS(X8, Y8, 0)
	VCOLS(X9, Y9, 16)
	VCOLS(X10, Y10, 32)
	VCOLS(X11, Y11, 48)
	VCOLS(X12, Y12, 64)
	VCOLS(X13, Y13, 80)
	VCOLS(X14, Y14, 96)
	VCOLS(X15, Y15, 112)
	VZEROUPPER
	JMP     filter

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
	CMPQ AX, $2
	JNE  hstore
	VMOVDQU     OUT+0(DI), X0
	VINSERTI128 $1, OUT+128(DI), Y0, Y0
	VMOVDQU     OUT+16(DI), X1
	VINSERTI128 $1, OUT+144(DI), Y1, Y1
	VMOVDQU     OUT+32(DI), X2
	VINSERTI128 $1, OUT+160(DI), Y2, Y2
	VMOVDQU     OUT+48(DI), X3
	VINSERTI128 $1, OUT+176(DI), Y3, Y3
	VMOVDQU     OUT+64(DI), X4
	VINSERTI128 $1, OUT+192(DI), Y4, Y4
	VMOVDQU     OUT+80(DI), X5
	VINSERTI128 $1, OUT+208(DI), Y5, Y5
	VMOVDQU     OUT+96(DI), X6
	VINSERTI128 $1, OUT+224(DI), Y6, Y6
	VMOVDQU     OUT+112(DI), X7
	VINSERTI128 $1, OUT+240(DI), Y7, Y7
	TRANSPOSE
	LEAQ    -16(SI), R8
	VMOVDQU Y8, (R8)
	ADDQ    BX, R8
	VMOVDQU Y9, (R8)
	ADDQ    BX, R8
	VMOVDQU Y10, (R8)
	ADDQ    BX, R8
	VMOVDQU Y11, (R8)
	ADDQ    BX, R8
	VMOVDQU Y12, (R8)
	ADDQ    BX, R8
	VMOVDQU Y13, (R8)
	ADDQ    BX, R8
	VMOVDQU Y14, (R8)
	ADDQ    BX, R8
	VMOVDQU Y15, (R8)
	VZEROUPPER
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

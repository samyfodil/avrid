#include "textflag.h"

// SSE2. Lane j of each vector is a pixel of row 3-j, as on arm64: X1 is a
// (left), X2 b (above), X3 c (above left), X0 the filtered pixels, X13 0x7f
// in every byte. The choice is the one paeth_arm64.s explains; x >= y is
// max(x, y) == x.

// GATHER loads the 4 bytes at each of p3, p2, p1 and p0 into lanes 0-3
// of X.
#define GATHER(p3, p2, p1, p0, X) \
	MOVSS      p3, X; \
	MOVSS      p2, X8; \
	PUNPCKLLQ  X8, X; \
	MOVSS      p1, X9; \
	MOVSS      p0, X10; \
	PUNPCKLLQ  X10, X9; \
	PUNPCKLQDQ X9, X

#define PAETH4 \
	MOVSS   (R8), X4; \
	PSLLO   $12, X4; \
	MOVO    X1, X2; \
	PSRLO   $4, X2; \
	POR     X4, X2; \
	MOVO    X1, X5; \
	PMAXUB  X3, X5; \
	MOVO    X1, X6; \
	PMINUB  X3, X6; \
	MOVO    X5, X7; \
	PCMPEQB X1, X7; \
	PSUBB   X6, X5; \
	MOVO    X2, X8; \
	PMAXUB  X3, X8; \
	MOVO    X2, X9; \
	PMINUB  X3, X9; \
	MOVO    X8, X10; \
	PCMPEQB X2, X10; \
	PSUBB   X9, X8; \
	PCMPEQB X10, X7; \
	MOVO    X5, X6; \
	PSRLW   $1, X6; \
	PAND    X13, X6; \
	MOVO    X8, X9; \
	PSRLW   $1, X9; \
	PAND    X13, X9; \
	MOVO    X5, X10; \
	PMAXUB  X8, X10; \
	PCMPEQB X5, X10; \
	MOVO    X6, X11; \
	PMAXUB  X8, X11; \
	PCMPEQB X6, X11; \
	MOVO    X9, X12; \
	PMAXUB  X5, X12; \
	PCMPEQB X9, X12; \
	POR     X7, X12; \
	PXOR    X11, X10; \
	PAND    X7, X10; \
	PXOR    X11, X10; \
	MOVO    X2, X11; \
	PXOR    X3, X11; \
	PAND    X12, X11; \
	PXOR    X3, X11; \
	MOVO    X1, X12; \
	PXOR    X11, X12; \
	PAND    X10, X12; \
	PXOR    X11, X12; \
	PADDB   X12, X0; \
	MOVO    X0, X1; \
	MOVO    X2, X3

// func unfilterPaeth4(r0, r1, r2, r3, prev *byte, rows, n, bpp int)
TEXT ·unfilterPaeth4(SB), NOSPLIT, $0-64
	MOVQ r0+0(FP), DI
	MOVQ r1+8(FP), SI
	MOVQ r2+16(FP), DX
	MOVQ r3+24(FP), CX
	MOVQ prev+32(FP), R8
	MOVQ rows+40(FP), AX
	MOVQ n+48(FP), R10
	MOVQ bpp+56(FP), R11

	// Each row's step: bpp, or 0 past the last row.
	XORL    R9, R9
	XORL    R12, R12
	XORL    R13, R13
	CMPQ    AX, $1
	CMOVQGT R11, R9
	CMPQ    AX, $2
	CMOVQGT R11, R12
	CMPQ    AX, $3
	CMOVQGT R11, R13

	MOVL   $0x7f7f7f7f, AX
	MOVQ   AX, X13
	PSHUFL $0, X13, X13

	// a: the pixels left of each row's first; c: above left of each, two
	// pixels back in the row above.
	MOVQ R11, BX
	NEGQ BX
	LEAQ (BX)(BX*1), AX
	GATHER((CX)(BX*1), (DX)(BX*1), (SI)(BX*1), (DI)(BX*1), X1)
	GATHER((DX)(AX*1), (SI)(AX*1), (DI)(AX*1), (R8)(BX*1), X3)

	CMPQ R11, $3
	JEQ  paeth3

paeth4:
	GATHER((CX), (DX), (SI), (DI), X0)
	PAETH4
	MOVQ   X0, AX
	PSHUFL $0xee, X0, X14
	MOVQ   X14, BX
	MOVL   AX, (CX)
	SHRQ   $32, AX
	MOVL   AX, (DX)
	MOVL   BX, (SI)
	SHRQ   $32, BX
	MOVL   BX, (DI)
	ADDQ   R13, CX
	ADDQ   R12, DX
	ADDQ   R9, SI
	ADDQ   R11, DI
	ADDQ   R11, R8
	DECQ   R10
	JNZ    paeth4
	RET

// Three bytes a pixel: 4-byte loads, 2+1-byte stores.
paeth3:
	GATHER((CX), (DX), (SI), (DI), X0)
	PAETH4
	MOVQ   X0, AX
	PSHUFL $0xee, X0, X14
	MOVQ   X14, BX
	MOVW   AX, (CX)
	SHRQ   $16, AX
	MOVB   AX, 2(CX)
	SHRQ   $16, AX
	MOVW   AX, (DX)
	SHRQ   $16, AX
	MOVB   AX, 2(DX)
	MOVW   BX, (SI)
	SHRQ   $16, BX
	MOVB   BX, 2(SI)
	SHRQ   $16, BX
	MOVW   BX, (DI)
	SHRQ   $16, BX
	MOVB   BX, 2(DI)
	ADDQ   R13, CX
	ADDQ   R12, DX
	ADDQ   R9, SI
	ADDQ   R11, DI
	ADDQ   R11, R8
	DECQ   R10
	JNZ    paeth3
	RET

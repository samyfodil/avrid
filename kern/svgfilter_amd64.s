#include "textflag.h"

#define MORPH_RUN(OP, loop, pick, store) \
loop:; \
	MOVL    (SI), X1; \
	TESTQ   AX, AX; \
	JNZ     pick; \
	MOVO    X1, X0; \
	MOVQ    R10, AX; \
	JMP     store; \
pick:; \
	OP      X1, X0; \
	DECQ    AX; \
store:; \
	MOVL    X0, (DI); \
	ADDQ    R8, DI; \
	ADDQ    R9, SI; \
	DECQ    CX; \
	JNZ     loop; \
	RET

// func morphRun(dst *byte, dstep int, src *byte, sstep int, n, c, k int, dilate uint32)
TEXT ·morphRun(SB), NOSPLIT, $0-60
	MOVQ    dst+0(FP), DI
	MOVQ    dstep+8(FP), R8
	MOVQ    src+16(FP), SI
	MOVQ    sstep+24(FP), R9
	MOVQ    n+32(FP), CX
	MOVQ    c+40(FP), AX
	MOVQ    k+48(FP), R10
	MOVL    dilate+56(FP), DX
	TESTQ   CX, CX
	JLE     done
	DECQ    R10
	MOVQ    DI, BX
	SUBQ    R8, BX
	MOVL    (BX), X0
	TESTL   DX, DX
	JZ      erode
	MORPH_RUN(PMAXUB, dloop, dpick, dstore)
erode:
	MORPH_RUN(PMINUB, eloop, epick, estore)
done:
	RET

#define MORPH_PICK(OP, block, strided, one, next) \
	CMPQ    CX, $4; \
	JLT     one; \
block:; \
	MOVOU   (SI), X0; \
	MOVOU   (DX), X1; \
	OP      X1, X0; \
	ADDQ    $16, SI; \
	ADDQ    $16, DX; \
	CMPQ    R8, $4; \
	JNE     strided; \
	MOVOU   X0, (DI); \
	ADDQ    $16, DI; \
	JMP     next; \
strided:; \
	MOVL    X0, (DI); \
	ADDQ    R8, DI; \
	PSRLO   $4, X0; \
	MOVL    X0, (DI); \
	ADDQ    R8, DI; \
	PSRLO   $4, X0; \
	MOVL    X0, (DI); \
	ADDQ    R8, DI; \
	PSRLO   $4, X0; \
	MOVL    X0, (DI); \
	ADDQ    R8, DI; \
next:; \
	SUBQ    $4, CX; \
	CMPQ    CX, $4; \
	JGE     block; \
one:; \
	TESTQ   CX, CX; \
	JLE     pdone; \
	MOVL    (SI), X0; \
	MOVL    (DX), X1; \
	OP      X1, X0; \
	MOVL    X0, (DI); \
	ADDQ    $4, SI; \
	ADDQ    $4, DX; \
	ADDQ    R8, DI; \
	DECQ    CX; \
	JMP     one

// func morphPick(dst *byte, dstep int, a, b *byte, n int, dilate uint32)
TEXT ·morphPick(SB), NOSPLIT, $0-44
	MOVQ    dst+0(FP), DI
	MOVQ    dstep+8(FP), R8
	MOVQ    a+16(FP), SI
	MOVQ    b+24(FP), DX
	MOVQ    n+32(FP), CX
	MOVL    dilate+40(FP), AX
	TESTL   AX, AX
	JZ      erode
	MORPH_PICK(PMAXUB, dblock, dstrided, done1, dnext)
erode:
	MORPH_PICK(PMINUB, eblock, estrided, eone, enext)
pdone:
	RET

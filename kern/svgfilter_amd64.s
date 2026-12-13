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

// Channels lo and hi of the pixel at R as doubles in X, from table BX.
#define UNIT2(R, lo, hi, X) \
	MOVBLZX lo(R), R11; \
	MOVBLZX hi(R), R12; \
	MOVSD   (BX)(R11*8), X; \
	MOVHPD  (BX)(R12*8), X

// k1·x·y + k2·x + k3·y + k4 into X, cut to 0..1, with x in XA, y in XB.
#define ARITH(XA, XB, X) \
	MOVAPD  X8, X; \
	MULPD   XA, X; \
	MULPD   XB, X; \
	MOVAPD  X9, X6; \
	MULPD   XA, X6; \
	ADDPD   X6, X; \
	MOVAPD  X10, X6; \
	MULPD   XB, X6; \
	ADDPD   X6, X; \
	ADDPD   X11, X; \
	MAXPD   X12, X; \
	MINPD   X13, X

// X, 0..255, rounded half away from zero to two dwords in XT: its
// truncation, plus 1 where twice what that drops reaches 1. XS is
// scratch.
#define ROUND2(X, XT, XS) \
	CVTTPD2PL X, XT; \
	CVTPL2PD XT, XS; \
	SUBPD   XS, X; \
	ADDPD   X, X; \
	CVTTPD2PL X, X; \
	PADDL   X, XT

// func arithmetic4(out, a, b *byte, n int, k *[4]float64, t *[256]float64)
TEXT ·arithmetic4(SB), NOSPLIT, $0-48
	MOVQ    out+0(FP), DI
	MOVQ    a+8(FP), SI
	MOVQ    b+16(FP), DX
	MOVQ    n+24(FP), CX
	MOVQ    k+32(FP), AX
	MOVQ    t+40(FP), BX
	MOVSD   0(AX), X8
	UNPCKLPD X8, X8
	MOVSD   8(AX), X9
	UNPCKLPD X9, X9
	MOVSD   16(AX), X10
	UNPCKLPD X10, X10
	MOVSD   24(AX), X11
	UNPCKLPD X11, X11
	XORPD   X12, X12
	MOVQ    $0x3ff0000000000000, R11
	MOVQ    R11, X13
	UNPCKLPD X13, X13
	MOVQ    $0x406fe00000000000, R11
	MOVQ    R11, X14
	UNPCKLPD X14, X14
	TESTQ   CX, CX
	JLE     adone
aloop:
	UNIT2(SI, 0, 1, X0)
	UNIT2(SI, 2, 3, X1)
	UNIT2(DX, 0, 1, X2)
	UNIT2(DX, 2, 3, X3)
	ARITH(X0, X2, X4)
	ARITH(X1, X3, X5)
	MOVAPD  X5, X6
	UNPCKHPD X6, X6
	MINPD   X6, X4
	MINPD   X6, X5
	MULPD   X14, X4
	MULPD   X14, X5
	ROUND2(X4, X0, X7)
	ROUND2(X5, X1, X7)
	PUNPCKLQDQ X1, X0
	PACKSSLW X0, X0
	PACKUSWB X0, X0
	MOVL    X0, (DI)
	ADDQ    $4, SI
	ADDQ    $4, DX
	ADDQ    $4, DI
	DECQ    CX
	JNZ     aloop
adone:
	RET

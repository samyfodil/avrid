#include "textflag.h"

// SSE2, 4 lanes at a time: the three running sums of each lane, and the
// rings of what to take off them, in 32-bit words.

// func gaussLines4(dst, src *byte, n, step, l, border int, ring *uint32, plen, qlen int, sc *gaussScratch, factor uint32)
TEXT ·gaussLines4(SB), NOSPLIT, $32-84
	MOVQ    dst+0(FP), DI
	MOVQ    src+8(FP), SI
	MOVQ    step+24(FP), R9
	MOVQ    l+32(FP), R10
	MOVQ    sc+72(FP), BX
	MOVQ    ring+48(FP), R11
	MOVQ    plen+56(FP), R12
	MOVQ    R11, 0(SP)          // first ring
	LEAQ    (R11)(R12*1), AX
	MOVQ    AX, 8(SP)           // its end, the second ring
	LEAQ    (AX)(R12*1), R13
	MOVQ    R13, 16(SP)         // third ring
	MOVQ    qlen+64(FP), AX
	ADDQ    R13, AX
	MOVQ    AX, 24(SP)          // its end
	MOVL    factor+80(FP), AX
	MOVQ    AX, X7
	PSHUFL  $0, X7, X7
	PXOR    X6, X6
	PCMPEQL X5, X5
	PSLLQ   $32, X5             // the high word of each quadword
	XORQ    R8, R8              // sample

gl_sample:
	MOVQ    n+16(FP), AX
	ADDQ    border+40(FP), AX
	CMPQ    R8, AX
	JAE     gl_done
	LEAQ    384(BX), AX         // zeros past the end
	CMPQ    R8, n+16(FP)
	JAE     gl_out
	MOVQ    SI, AX
	ADDQ    R9, SI

gl_out:
	LEAQ    416(BX), DX         // sink before the first output
	CMPQ    R8, border+40(FP)
	JB      gl_lanes
	MOVQ    DI, DX
	ADDQ    R9, DI

gl_lanes:
	LEAQ    (R11)(R12*1), R14
	XORQ    CX, CX

gl_lane:
	MOVL    (AX)(CX*1), X0
	PUNPCKLBW X6, X0
	PUNPCKLWL X6, X0            // lead
	MOVOU   0(BX)(CX*4), X1
	PADDL   X0, X1              // a0
	MOVOU   128(BX)(CX*4), X2
	PADDL   X1, X2              // a1
	MOVOU   256(BX)(CX*4), X3
	PADDL   X2, X3              // a2
	MOVO    X3, X4
	PMULULQ X7, X4
	PSRLQ   $32, X4
	MOVO    X3, X8
	PSRLQ   $32, X8
	PMULULQ X7, X8
	PAND    X5, X8
	POR     X8, X4              // a2*factor >> 32
	PACKSSLW X4, X4
	PACKUSWB X4, X4
	MOVL    X4, (DX)(CX*1)
	MOVOU   (R13)(CX*4), X9
	PSUBL   X9, X3
	MOVOU   X3, 256(BX)(CX*4)
	MOVOU   X2, (R13)(CX*4)
	MOVOU   (R14)(CX*4), X9
	PSUBL   X9, X2
	MOVOU   X2, 128(BX)(CX*4)
	MOVOU   X1, (R14)(CX*4)
	MOVOU   (R11)(CX*4), X9
	PSUBL   X9, X1
	MOVOU   X1, 0(BX)(CX*4)
	MOVOU   X0, (R11)(CX*4)
	ADDQ    $4, CX
	CMPQ    CX, R10
	JB      gl_lane
	LEAQ    (R11)(R10*4), R11
	CMPQ    R11, 8(SP)
	JB      gl_third
	MOVQ    0(SP), R11

gl_third:
	LEAQ    (R13)(R10*4), R13
	CMPQ    R13, 24(SP)
	JB      gl_next
	MOVQ    16(SP), R13

gl_next:
	INCQ    R8
	JMP     gl_sample

gl_done:
	RET

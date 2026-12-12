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

// The low byte of each word, into word 0, then word 1, of each 16 bytes.
DATA gaussBlockShuf<>+0(SB)/8, $0x808080800c080400
DATA gaussBlockShuf<>+8(SB)/8, $0x8080808080808080
DATA gaussBlockShuf<>+16(SB)/8, $0x808080800c080400
DATA gaussBlockShuf<>+24(SB)/8, $0x8080808080808080
DATA gaussBlockShuf<>+32(SB)/8, $0x0c08040080808080
DATA gaussBlockShuf<>+40(SB)/8, $0x8080808080808080
DATA gaussBlockShuf<>+48(SB)/8, $0x0c08040080808080
DATA gaussBlockShuf<>+56(SB)/8, $0x8080808080808080
// Words 0, 4, 1 and 5: the groups in order.
DATA gaussBlockShuf<>+64(SB)/8, $0x0000000400000000
DATA gaussBlockShuf<>+72(SB)/8, $0x0000000500000001
DATA gaussBlockShuf<>+80(SB)/8, $0x0000000600000002
DATA gaussBlockShuf<>+88(SB)/8, $0x0000000700000003
GLOBL gaussBlockShuf<>(SB), RODATA|NOPTR, $96

// GBGROUP steps two groups' lanes, L, with sums S0, S1 and S2, the rings
// at off, and puts their outputs' bytes in T by shuffle SH.
#define GBGROUP(L, A, T, S0, S1, S2, off, SH) \
	VPADDD   L, S0, A; \
	VPSUBD   off(R11), A, S0; \
	VMOVDQU  L, off(R11); \
	VPADDD   A, S1, L; \
	VPSUBD   off(R11)(R12*1), L, S1; \
	VMOVDQU  A, off(R11)(R12*1); \
	VPADDD   L, S2, A; \
	VPSUBD   off(R13), A, S2; \
	VMOVDQU  L, off(R13); \
	VPMULUDQ Y15, A, T; \
	VPSRLQ   $32, A, A; \
	VPMULUDQ Y15, A, A; \
	VPSRLQ   $32, T, T; \
	VPBLENDD $0xaa, A, T, T; \
	VPSHUFB  SH, T, T

// AVX2, 4 groups of 4 lanes, groups 0 and 1 in one vector, 2 and 3 in
// another, the sums in registers. Adjacent groups' outputs are merged
// into one store; those apart are stored from where they are.
// func gaussBlock16(dst, src *byte, step, gstride, n, border int, ring *uint32, plen, qlen int, half, factor uint32)
TEXT ·gaussBlock16(SB), NOSPLIT, $0-80
	MOVQ         dst+0(FP), DI
	MOVQ         src+8(FP), SI
	MOVQ         step+16(FP), DX
	MOVQ         gstride+24(FP), R9
	MOVQ         n+32(FP), AX
	ADDQ         border+40(FP), AX // samples
	MOVQ         ring+48(FP), R10
	MOVQ         R10, R11          // first ring's slot
	MOVQ         plen+56(FP), R12
	LEAQ         (R10)(R12*2), R13 // third ring's slot
	MOVQ         qlen+64(FP), CX
	ADDQ         R13, CX           // its end
	VPXOR        Y2, Y2, Y2
	VPXOR        Y3, Y3, Y3
	VPXOR        Y4, Y4, Y4
	VPXOR        Y5, Y5, Y5
	MOVL         half+72(FP), BX
	VMOVD        BX, X6
	VPBROADCASTD X6, Y6
	VMOVDQA      Y6, Y7
	MOVL         factor+76(FP), BX
	VMOVD        BX, X15
	VPBROADCASTD X15, Y15
	VMOVDQU      gaussBlockShuf<>+0(SB), Y14
	VMOVDQA      Y14, Y13
	CMPQ         R9, $4
	JNE          gb_start
	VMOVDQU      gaussBlockShuf<>+32(SB), Y13
	VMOVDQU      gaussBlockShuf<>+64(SB), Y12

gb_start:
	XORQ         R8, R8            // sample

gb_sample:
	CMPQ         R8, AX
	JAE          gb_done
	CMPQ         R8, n+32(FP)
	JAE          gb_zero
	CMPQ         R9, $4
	JNE          gb_apart
	VPMOVZXBD    (SI), Y0
	VPMOVZXBD    8(SI), Y1
	ADDQ         DX, SI
	JMP          gb_sums

gb_apart:
	VMOVD        (SI), X0
	VPINSRD      $1, (SI)(R9*1), X0, X0
	VPMOVZXBD    X0, Y0
	LEAQ         (SI)(R9*2), BX
	VMOVD        (BX), X1
	VPINSRD      $1, (BX)(R9*1), X1, X1
	VPMOVZXBD    X1, Y1
	ADDQ         DX, SI
	JMP          gb_sums

gb_zero:
	VPXOR        Y0, Y0, Y0
	VPXOR        Y1, Y1, Y1

gb_sums:
	GBGROUP(Y0, Y8, Y10, Y2, Y4, Y6, 0, Y14)
	GBGROUP(Y1, Y9, Y11, Y3, Y5, Y7, 32, Y13)
	CMPQ         R8, border+40(FP)
	JB           gb_ring
	CMPQ         R9, $4
	JNE          gb_apartout
	VPOR         Y11, Y10, Y10
	VPERMD       Y10, Y12, Y10
	VMOVDQU      X10, (DI)
	ADDQ         DX, DI
	JMP          gb_ring

gb_apartout:
	VMOVD        X10, (DI)
	VEXTRACTI128 $1, Y10, X10
	VMOVD        X10, (DI)(R9*1)
	LEAQ         (DI)(R9*2), BX
	VMOVD        X11, (BX)
	VEXTRACTI128 $1, Y11, X11
	VMOVD        X11, (BX)(R9*1)
	ADDQ         DX, DI

gb_ring:
	ADDQ         $64, R11
	LEAQ         (R10)(R12*1), BX
	CMPQ         R11, BX
	JB           gb_third
	MOVQ         R10, R11

gb_third:
	ADDQ         $64, R13
	CMPQ         R13, CX
	JB           gb_next
	LEAQ         (R10)(R12*2), R13

gb_next:
	INCQ         R8
	JMP          gb_sample

gb_done:
	VZEROUPPER
	RET

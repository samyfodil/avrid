#include "textflag.h"

// The VP9 motion compensation kernels on 16-bit samples, in AVX2, as
// vpx_highbd_convolve8_avx2 computes them: pmaddwd multiplies pairs of
// samples by pairs of taps, (0,1) to (6,7), into dwords, which add with
// 64, shift by 7 and pack with unsigned saturation, and the result is
// clipped to the largest sample. Samples of up to 12 bits keep every sum
// exact.

// TAP adds the pair of taps k times the samples at a and b, interleaved,
// to lo and hi.
#define TAP(a, b, k, lo, hi, x0, x1, x2, x3) \
	VMOVDQU    a, x0; \
	VMOVDQU    b, x1; \
	VPUNPCKLWD x1, x0, x2; \
	VPUNPCKHWD x1, x0, x3; \
	VPMADDWD   k, x2, x2; \
	VPMADDWD   k, x3, x3; \
	VPADDD     x2, lo, lo; \
	VPADDD     x3, hi, hi

// TAPQ is TAP on 4 samples.
#define TAPQ(a, b, k, lo) \
	VMOVQ      a, X0; \
	VMOVQ      b, X1; \
	VPUNPCKLWD X1, X0, X2; \
	VPMADDWD   k, X2, X2; \
	VPADDD     X2, lo, lo

// SUMH sums the 8 taps across at R12 into lo and hi.
#define SUMH(lo, hi, x0, x1, x2, x3, k0, k1, k2, k3, rnd) \
	VMOVDQA rnd, lo; \
	VMOVDQA rnd, hi; \
	TAP(0(R12), 2(R12), k0, lo, hi, x0, x1, x2, x3); \
	TAP(4(R12), 6(R12), k1, lo, hi, x0, x1, x2, x3); \
	TAP(8(R12), 10(R12), k2, lo, hi, x0, x1, x2, x3); \
	TAP(12(R12), 14(R12), k3, lo, hi, x0, x1, x2, x3)

// SUMV sums the 8 taps down from R12 into lo and hi; DX is 3 rows and
// R15 is 4 rows down.
#define SUMV(lo, hi, x0, x1, x2, x3, k0, k1, k2, k3, rnd) \
	LEAQ    (R12)(CX*4), R15; \
	VMOVDQA rnd, lo; \
	VMOVDQA rnd, hi; \
	TAP((R12), (R12)(CX*1), k0, lo, hi, x0, x1, x2, x3); \
	TAP((R12)(CX*2), (R12)(DX*1), k1, lo, hi, x0, x1, x2, x3); \
	TAP((R15), (R15)(CX*1), k2, lo, hi, x0, x1, x2, x3); \
	TAP((R15)(CX*2), (R15)(DX*1), k3, lo, hi, x0, x1, x2, x3)

// PACK shifts lo and hi by 7 and packs them into lo, clipped to max.
#define PACK(lo, hi, max) \
	VPSRAD    $7, lo, lo; \
	VPSRAD    $7, hi, hi; \
	VPACKUSDW hi, lo, lo; \
	VPMINUW   max, lo, lo

// SETUP loads the arguments: dst in DI, ds in BX and src in SI, src's
// stride in CX, in bytes, w in R8, h in R9 and avg in R11, the tap pairs
// in Y12..Y15, 64 in the dwords of Y11 and max in the words of Y10.
#define SETUP \
	MOVQ         dst+0(FP), DI; \
	MOVQ         ds+8(FP), BX; \
	MOVQ         src+16(FP), SI; \
	MOVQ         ss+24(FP), CX; \
	MOVQ         w+32(FP), R8; \
	MOVQ         h+40(FP), R9; \
	MOVQ         f+48(FP), R10; \
	MOVQ         avg+56(FP), R11; \
	MOVQ         max+64(FP), AX; \
	SHLQ         $1, BX; \
	SHLQ         $1, CX; \
	VPBROADCASTD 0(R10), Y12; \
	VPBROADCASTD 4(R10), Y13; \
	VPBROADCASTD 8(R10), Y14; \
	VPBROADCASTD 12(R10), Y15; \
	MOVL         $64, DX; \
	VMOVD        DX, X11; \
	VPBROADCASTD X11, Y11; \
	VMOVD        AX, X10; \
	VPBROADCASTW X10, Y10

// func vp9ConvH16(dst *uint16, ds int, src *uint16, ss, w, h int, f *[8]int16, avg, max int)
TEXT ·vp9ConvH16(SB), NOSPLIT, $0-72
	SETUP
	SUBQ $6, SI
	CMPQ R8, $8
	JLT  h4
	JEQ  h8

h16row:
	MOVQ SI, R12
	MOVQ DI, R13
	MOVQ R8, R14

h16:
	SUMH(Y4, Y5, Y0, Y1, Y2, Y3, Y12, Y13, Y14, Y15, Y11)
	PACK(Y4, Y5, Y10)
	TESTQ  R11, R11
	JEQ    h16st
	VPAVGW (R13), Y4, Y4

h16st:
	VMOVDQU Y4, (R13)
	ADDQ    $32, R12
	ADDQ    $32, R13
	SUBQ    $16, R14
	JNE     h16
	ADDQ    CX, SI
	ADDQ    BX, DI
	DECQ    R9
	JNE     h16row
	VZEROUPPER
	RET

h8:
	MOVQ SI, R12
	SUMH(X4, X5, X0, X1, X2, X3, X12, X13, X14, X15, X11)
	PACK(X4, X5, X10)
	TESTQ  R11, R11
	JEQ    h8st
	VPAVGW (DI), X4, X4

h8st:
	VMOVDQU X4, (DI)
	ADDQ    CX, SI
	ADDQ    BX, DI
	DECQ    R9
	JNE     h8
	VZEROUPPER
	RET

h4:
	MOVQ SI, R12
	SUMH(X4, X5, X0, X1, X2, X3, X12, X13, X14, X15, X11)
	PACK(X4, X5, X10)
	TESTQ  R11, R11
	JEQ    h4st
	VMOVQ  (DI), X6
	VPAVGW X6, X4, X4

h4st:
	VMOVQ X4, (DI)
	ADDQ  CX, SI
	ADDQ  BX, DI
	DECQ  R9
	JNE   h4
	VZEROUPPER
	RET

// func vp9ConvV16(dst *uint16, ds int, src *uint16, ss, w, h int, f *[8]int16, avg, max int)
TEXT ·vp9ConvV16(SB), NOSPLIT, $0-72
	SETUP
	LEAQ (CX)(CX*2), DX
	SUBQ DX, SI
	CMPQ R8, $8
	JLT  v4
	JEQ  v8

v16row:
	MOVQ SI, R12
	MOVQ DI, R13
	MOVQ R8, R14

v16:
	SUMV(Y4, Y5, Y0, Y1, Y2, Y3, Y12, Y13, Y14, Y15, Y11)
	PACK(Y4, Y5, Y10)
	TESTQ  R11, R11
	JEQ    v16st
	VPAVGW (R13), Y4, Y4

v16st:
	VMOVDQU Y4, (R13)
	ADDQ    $32, R12
	ADDQ    $32, R13
	SUBQ    $16, R14
	JNE     v16
	ADDQ    CX, SI
	ADDQ    BX, DI
	DECQ    R9
	JNE     v16row
	VZEROUPPER
	RET

v8:
	MOVQ SI, R12
	SUMV(X4, X5, X0, X1, X2, X3, X12, X13, X14, X15, X11)
	PACK(X4, X5, X10)
	TESTQ  R11, R11
	JEQ    v8st
	VPAVGW (DI), X4, X4

v8st:
	VMOVDQU X4, (DI)
	ADDQ    CX, SI
	ADDQ    BX, DI
	DECQ    R9
	JNE     v8
	VZEROUPPER
	RET

v4:
	LEAQ    (SI)(CX*4), R15
	VMOVDQA X11, X4
	TAPQ((SI), (SI)(CX*1), X12, X4)
	TAPQ((SI)(CX*2), (SI)(DX*1), X13, X4)
	TAPQ((R15), (R15)(CX*1), X14, X4)
	TAPQ((R15)(CX*2), (R15)(DX*1), X15, X4)
	VPSRAD    $7, X4, X4
	VPACKUSDW X4, X4, X4
	VPMINUW   X10, X4, X4
	TESTQ   R11, R11
	JEQ     v4st
	VMOVQ   (DI), X6
	VPAVGW  X6, X4, X4

v4st:
	VMOVQ X4, (DI)
	ADDQ  CX, SI
	ADDQ  BX, DI
	DECQ  R9
	JNE   v4
	VZEROUPPER
	RET

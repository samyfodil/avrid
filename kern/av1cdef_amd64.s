#include "textflag.h"

// The AV1 CDEF filter in AVX2, sixteen halfword samples at a time: two
// rows of an 8-wide block or four of a 4-wide one. As dav1d's
// cdef_filter_8bpc_avx2 does, it takes the unavailable samples, -32768,
// into the maximum as signed halfwords and into the minimum as unsigned
// ones, so that neither moves, and its constrain gives them 0: the
// absolute difference, at least 32513, shifted right by the damping, at
// most 6, still exceeds every strength.
//
// Registers: Y0 the samples, Y1 the sum, Y2 the maximum, Y3 the minimum,
// Y8 eight halfwords of 8, Y9 zero, Y10 and Y11 the primary taps, X12 and
// X13 the secondary and primary shifts, Y14 and Y15 the secondary and
// primary strengths; SI the block in tmp, BX the offsets.

// CDEFCONSTRAIN folds the samples p in Y4 into the maximum and minimum
// and leaves constrain(p - x, str, shift) in Y6.
#define CDEFCONSTRAIN(str, shift) \
	VPMAXSW  Y4, Y2, Y2; \
	VPMINUW  Y4, Y3, Y3; \
	VPSUBW   Y0, Y4, Y6; \
	VPABSW   Y6, Y7; \
	VPSRLW   shift, Y7, Y7; \
	VPSUBUSW Y7, str, Y7; \
	VPMINSW  Y7, Y6, Y6; \
	VPSUBW   Y7, Y9, Y7; \
	VPMAXSW  Y7, Y6, Y6

// CDEFLOAD8 loads the samples at R8 bytes from those of two rows of an
// 8-wide block into Y4.
#define CDEFLOAD8 \
	VMOVDQU     (SI)(R8*1), X4; \
	VINSERTI128 $1, 24(SI)(R8*1), Y4, Y4

// CDEFLOAD4 loads the samples at R8 bytes from those of four rows of a
// 4-wide block into Y4.
#define CDEFLOAD4 \
	VMOVQ       (SI)(R8*1), X4; \
	VPINSRQ     $1, 24(SI)(R8*1), X4, X4; \
	VMOVQ       48(SI)(R8*1), X5; \
	VPINSRQ     $1, 72(SI)(R8*1), X5, X5; \
	VINSERTI128 $1, X5, Y4, Y4

// CDEFPAIR adds the taps at off(BX) bytes on both sides, weighted by
// the halfwords of tap.
#define CDEFPAIR(LOAD, off, str, shift, tap) \
	MOVQ    off(BX), R8; \
	LOAD; \
	CDEFCONSTRAIN(str, shift); \
	VPMULLW tap, Y6, Y6; \
	VPADDW  Y6, Y1, Y1; \
	NEGQ    R8; \
	LOAD; \
	CDEFCONSTRAIN(str, shift); \
	VPMULLW tap, Y6, Y6; \
	VPADDW  Y6, Y1, Y1

// CDEFSEC2 and CDEFSEC1 add the secondary taps at off(BX) bytes on both
// sides, weighted 2 and 1.
#define CDEFSEC2(LOAD, off) \
	MOVQ   off(BX), R8; \
	LOAD; \
	CDEFCONSTRAIN(Y14, X12); \
	VPADDW Y6, Y6, Y6; \
	VPADDW Y6, Y1, Y1; \
	NEGQ   R8; \
	LOAD; \
	CDEFCONSTRAIN(Y14, X12); \
	VPADDW Y6, Y6, Y6; \
	VPADDW Y6, Y1, Y1

#define CDEFSEC1(LOAD, off) \
	MOVQ   off(BX), R8; \
	LOAD; \
	CDEFCONSTRAIN(Y14, X12); \
	VPADDW Y6, Y1, Y1; \
	NEGQ   R8; \
	LOAD; \
	CDEFCONSTRAIN(Y14, X12); \
	VPADDW Y6, Y1, Y1

// CDEFFILTER filters the samples in Y0 into the words of Y1: x + ((8 +
// sum - (sum < 0)) >> 4), clamped to the minimum and maximum.
#define CDEFFILTER(LOAD) \
	VMOVDQA   Y0, Y2; \
	VMOVDQA   Y0, Y3; \
	VPXOR     Y1, Y1, Y1; \
	CDEFPAIR(LOAD, 0, Y15, X13, Y11); \
	CDEFPAIR(LOAD, 8, Y15, X13, Y10); \
	CDEFSEC2(LOAD, 16); \
	CDEFSEC1(LOAD, 24); \
	CDEFSEC2(LOAD, 32); \
	CDEFSEC1(LOAD, 40); \
	VPSRAW    $15, Y1, Y6; \
	VPADDW    Y6, Y1, Y1; \
	VPADDW    Y8, Y1, Y1; \
	VPSRAW    $4, Y1, Y1; \
	VPADDW    Y0, Y1, Y1; \
	VPMINSW   Y2, Y1, Y1; \
	VPMAXSW   Y3, Y1, Y1; \
	VPACKUSWB Y1, Y1, Y1

// func av1Cdef8(dst *byte, ds int, tmp *int16, w, h int, off *[6]int, pri, sec uint64)
TEXT ·av1Cdef8(SB), NOSPLIT, $0-64
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), DX
	MOVQ tmp+16(FP), SI
	MOVQ w+24(FP), AX
	MOVQ h+32(FP), CX
	MOVQ off+40(FP), BX

	MOVQ         pri+48(FP), R9
	VMOVQ        R9, X15
	VPBROADCASTW X15, Y15
	MOVQ         R9, R10
	SHRQ         $16, R10
	ANDQ         $0xffff, R10
	VMOVQ        R10, X13
	MOVQ         R9, R10
	SHRQ         $32, R10
	VMOVQ        R10, X11
	VPBROADCASTW X11, Y11
	SHRQ         $48, R9
	VMOVQ        R9, X10
	VPBROADCASTW X10, Y10
	MOVQ         sec+56(FP), R9
	VMOVQ        R9, X14
	VPBROADCASTW X14, Y14
	SHRQ         $16, R9
	ANDQ         $0xffff, R9
	VMOVQ        R9, X12
	MOVL         $8, R9
	VMOVD        R9, X8
	VPBROADCASTW X8, Y8
	VPXOR        Y9, Y9, Y9

	CMPQ AX, $4
	JEQ  four

eight:
	XORQ R8, R8
	CDEFLOAD8
	VMOVDQA Y4, Y0
	CDEFFILTER(CDEFLOAD8)
	VMOVQ        X1, (DI)
	VEXTRACTI128 $1, Y1, X1
	VMOVQ        X1, (DI)(DX*1)
	LEAQ         (DI)(DX*2), DI
	ADDQ         $48, SI
	SUBQ         $2, CX
	JNZ          eight
	VZEROUPPER
	RET

four:
	XORQ R8, R8
	CDEFLOAD4
	VMOVDQA Y4, Y0
	CDEFFILTER(CDEFLOAD4)
	VMOVD        X1, (DI)
	VPEXTRD      $1, X1, (DI)(DX*1)
	LEAQ         (DI)(DX*2), DI
	VEXTRACTI128 $1, Y1, X1
	VMOVD        X1, (DI)
	VPEXTRD      $1, X1, (DI)(DX*1)
	LEAQ         (DI)(DX*2), DI
	ADDQ         $96, SI
	SUBQ         $4, CX
	JNZ          four
	VZEROUPPER
	RET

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

// The CDEF direction search's costs in AVX2. Each row goes into a YMM
// register as eight halfwords less 128 and, in the upper half, the same
// reversed, so the partial sums along the lines of each direction and of
// the direction across it accumulate together, as in dav1d's
// cdef_dir_8bpc_avx2: a row placed i halfwords along makes the diagonals
// of directions 0 and 4, its sums in pairs those of 1 and 3 and the sums
// of rows in pairs those of 7 and 5, the last kept mirrored, which their
// costs do not see. The sums are squared into doublewords and weighted by
// Div_Table.

DATA av1DirRow<>+0(SB)/8, $0x8003800280018000
DATA av1DirRow<>+8(SB)/8, $0x8007800680058004
DATA av1DirRow<>+16(SB)/8, $0x8004800580068007
DATA av1DirRow<>+24(SB)/8, $0x8000800180028003
GLOBL av1DirRow<>(SB), RODATA|NOPTR, $32

DATA av1Dir128<>+0(SB)/8, $0x0080008000800080
DATA av1Dir128<>+8(SB)/8, $0x0080008000800080
DATA av1Dir128<>+16(SB)/8, $0x0080008000800080
DATA av1Dir128<>+24(SB)/8, $0x0080008000800080
GLOBL av1Dir128<>(SB), RODATA|NOPTR, $32

// The weights of the halfwords of the even diagonals, 0 to 15, and of the
// odd directions' lines, 0 to 11, each four in both halves.
#define DIRW(o, a, b, c, d) \
	DATA av1DirW<>+(o)(SB)/4, $a; \
	DATA av1DirW<>+(o+4)(SB)/4, $b; \
	DATA av1DirW<>+(o+8)(SB)/4, $c; \
	DATA av1DirW<>+(o+12)(SB)/4, $d; \
	DATA av1DirW<>+(o+16)(SB)/4, $a; \
	DATA av1DirW<>+(o+20)(SB)/4, $b; \
	DATA av1DirW<>+(o+24)(SB)/4, $c; \
	DATA av1DirW<>+(o+28)(SB)/4, $d

DIRW(0, 840, 420, 280, 210)
DIRW(32, 168, 140, 120, 105)
DIRW(64, 120, 140, 168, 210)
DIRW(96, 280, 420, 840, 0)
DIRW(128, 420, 210, 140, 105)
DIRW(160, 105, 105, 105, 105)
DIRW(192, 140, 210, 420, 0)
GLOBL av1DirW<>(SB), RODATA|NOPTR, $224

// DIRPLACE adds y, placed i halfwords along a line of sixteen, to lo and
// hi.
#define DIRPLACE(i, y, lo, hi) \
	VPSLLDQ $(2*i), y, Y5; \
	VPADDW  Y5, lo, lo; \
	VPSRLDQ $(16-2*i), y, Y5; \
	VPADDW  Y5, hi, hi

// DIRROW loads row i into y and adds it to the even diagonals and its sums
// in pairs to the lines of directions 1 and 3.
#define DIRROW(i, y) \
	VPBROADCASTQ (SI), y; \
	VPSHUFB      av1DirRow<>(SB), y, y; \
	VPSUBW       av1Dir128<>(SB), y, y; \
	ADDQ         DX, SI; \
	DIRPLACE(i, y, Y9, Y10); \
	VPHADDW      Y15, y, Y4; \
	DIRPLACE(i, Y4, Y11, Y12)

// DIRPAIR adds the rows of pair m, in Y0 and Y1, to the lines of
// directions 6, 7 and 5.
#define DIRPAIR(m) \
	VPADDW Y1, Y0, Y4; \
	VPADDW Y4, Y8, Y8; \
	DIRPLACE(m, Y4, Y13, Y14)

// DIRSQ adds the squares of the halfwords of y, the first four of each
// half weighted by the doublewords at wa and the last four by wb, to acc.
#define DIRSQ(y, wa, wb, acc) \
	VPUNPCKLWD Y15, y, Y4; \
	VPMADDWD   Y4, Y4, Y4; \
	VPMULLD    av1DirW<>+(wa)(SB), Y4, Y4; \
	VPADDD     Y4, acc, acc; \
	VPUNPCKHWD Y15, y, Y4; \
	VPMADDWD   Y4, Y4, Y4; \
	VPMULLD    av1DirW<>+(wb)(SB), Y4, Y4; \
	VPADDD     Y4, acc, acc

// func av1CdefCost(src *byte, ss int, cost *[8]int32)
TEXT ·av1CdefCost(SB), NOSPLIT, $0-24
	MOVQ src+0(FP), SI
	MOVQ ss+8(FP), DX
	MOVQ cost+16(FP), DI

	VPXOR Y15, Y15, Y15
	VPXOR Y8, Y8, Y8
	VPXOR Y9, Y9, Y9
	VPXOR Y10, Y10, Y10
	VPXOR Y11, Y11, Y11
	VPXOR Y12, Y12, Y12
	VPXOR Y13, Y13, Y13
	VPXOR Y14, Y14, Y14

	DIRROW(0, Y0)
	DIRROW(1, Y1)
	DIRPAIR(0)
	VPHADDW Y1, Y0, Y6
	DIRROW(2, Y0)
	DIRROW(3, Y1)
	DIRPAIR(1)
	VPHADDW Y1, Y0, Y7
	VPHADDW Y7, Y6, Y6
	DIRROW(4, Y0)
	DIRROW(5, Y1)
	DIRPAIR(2)
	VPHADDW Y1, Y0, Y7
	DIRROW(6, Y0)
	DIRROW(7, Y1)
	DIRPAIR(3)
	VPHADDW Y1, Y0, Y0
	VPHADDW Y0, Y7, Y7
	VPHADDW Y7, Y6, Y6

	// Y6 holds the sums of the rows (direction 2), Y8 of the columns (6).
	VPBLENDD $0xf0, Y8, Y6, Y0
	VPMADDWD Y0, Y0, Y0
	VPMULLD  av1DirW<>+160(SB), Y0, Y0

	VPXOR Y1, Y1, Y1
	DIRSQ(Y9, 0, 32, Y1)
	DIRSQ(Y10, 64, 96, Y1)

	VPXOR      Y2, Y2, Y2
	DIRSQ(Y11, 128, 160, Y2)
	VPUNPCKLWD Y15, Y12, Y4
	VPMADDWD   Y4, Y4, Y4
	VPMULLD    av1DirW<>+192(SB), Y4, Y4
	VPADDD     Y4, Y2, Y2

	VPXOR      Y3, Y3, Y3
	DIRSQ(Y13, 128, 160, Y3)
	VPUNPCKLWD Y15, Y14, Y4
	VPMADDWD   Y4, Y4, Y4
	VPMULLD    av1DirW<>+192(SB), Y4, Y4
	VPADDD     Y4, Y3, Y3

	// Y0 holds 2 and 6, Y1 0 and 4, Y2 1 and 3, Y3 7 and 5.
	VPERM2I128 $0x30, Y3, Y2, Y4
	VPERM2I128 $0x21, Y3, Y2, Y5
	VPHADDD    Y4, Y1, Y1
	VPHADDD    Y5, Y0, Y0
	VPHADDD    Y0, Y1, Y1
	VMOVDQU    Y1, (DI)
	VZEROUPPER
	RET

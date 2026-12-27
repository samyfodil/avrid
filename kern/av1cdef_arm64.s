#include "textflag.h"

// The AV1 CDEF filter in NEON, eight halfword samples at a time: a row of
// an 8-wide block or two of a 4-wide one. As dav1d's cdef_filter8 does,
// it takes the unavailable samples, -32768, into the maximum as signed
// halfwords and into the minimum as unsigned ones, so that neither moves,
// and its constrain gives them 0: the absolute difference, at least
// 32513, shifted right by the damping, at most 6, still exceeds every
// strength.
//
// Registers: V0 the samples, V1 the sum, V2 the maximum, V3 the minimum,
// V10 and V11 the primary taps, V12 and V13 the secondary and primary
// shifts (negated, for VUSHL), V14 and V15 the secondary and primary
// strengths, V16 halfwords of 2; R2 the block in tmp, R5 the offsets.

// CDEFCONSTRAIN folds the samples p in V4 into the maximum and minimum
// and leaves constrain(p - x, str, shift) in V6: the difference clamped
// to ±max(0, str - (|difference| >> shift)).
#define CDEFCONSTRAIN(str, shift) \
	VSMAX  V4.H8, V2.H8, V2.H8; \
	VUMIN  V4.H8, V3.H8, V3.H8; \
	VSUB   V0.H8, V4.H8, V6.H8; \
	VABS   V6.H8, V7.H8; \
	VUSHL  shift.H8, V7.H8, V7.H8; \
	VUQSUB V7.H8, str.H8, V7.H8; \
	VSMIN  V7.H8, V6.H8, V6.H8; \
	VNEG   V7.H8, V7.H8; \
	VSMAX  V7.H8, V6.H8, V6.H8

// CDEFLOAD8 loads the samples at R2+R6 bytes, a row of an 8-wide block,
// into V4.
#define CDEFLOAD8 \
	ADD  R6, R2, R7; \
	VLD1 (R7), [V4.H8]

// CDEFLOAD4 loads the samples at R2+R6 bytes of two rows of a 4-wide
// block into V4.
#define CDEFLOAD4 \
	ADD  R6, R2, R7; \
	VLD1 (R7), V4.D[0]; \
	ADD  $24, R7; \
	VLD1 (R7), V4.D[1]

// CDEFTAP adds the taps at off(R5) bytes on both sides, weighted by the
// halfwords of tap.
#define CDEFTAP(LOAD, off, str, shift, tap) \
	MOVD off(R5), R6; \
	LOAD; \
	CDEFCONSTRAIN(str, shift); \
	VMLA tap.H8, V6.H8, V1.H8; \
	NEG  R6, R6; \
	LOAD; \
	CDEFCONSTRAIN(str, shift); \
	VMLA tap.H8, V6.H8, V1.H8

// CDEFSEC1 adds the secondary taps at off(R5) bytes on both sides,
// weighted 1.
#define CDEFSEC1(LOAD, off) \
	MOVD off(R5), R6; \
	LOAD; \
	CDEFCONSTRAIN(V14, V12); \
	VADD V6.H8, V1.H8, V1.H8; \
	NEG  R6, R6; \
	LOAD; \
	CDEFCONSTRAIN(V14, V12); \
	VADD V6.H8, V1.H8, V1.H8

// CDEFFILTER filters the samples in V0 into the bytes of V1: x + ((8 +
// sum - (sum < 0)) >> 4), clamped to the minimum and maximum.
#define CDEFFILTER(LOAD) \
	VMOV    V0.B16, V2.B16; \
	VMOV    V0.B16, V3.B16; \
	VEOR    V1.B16, V1.B16, V1.B16; \
	CDEFTAP(LOAD, 0, V15, V13, V11); \
	CDEFTAP(LOAD, 8, V15, V13, V10); \
	CDEFTAP(LOAD, 16, V14, V12, V16); \
	CDEFSEC1(LOAD, 24); \
	CDEFTAP(LOAD, 32, V14, V12, V16); \
	CDEFSEC1(LOAD, 40); \
	VSSHR   $15, V1.H8, V6.H8; \
	VADD    V6.H8, V1.H8, V1.H8; \
	VSRSHR  $4, V1.H8, V1.H8; \
	VADD    V0.H8, V1.H8, V1.H8; \
	VSMIN   V2.H8, V1.H8, V1.H8; \
	VSMAX   V3.H8, V1.H8, V1.H8; \
	VSQXTUN V1.H8, V1.B8

// func av1Cdef8(dst *byte, ds int, tmp *int16, w, h int, off *[6]int, pri, sec uint64)
TEXT ·av1Cdef8(SB), NOSPLIT, $0-64
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD tmp+16(FP), R2
	MOVD w+24(FP), R3
	MOVD h+32(FP), R4
	MOVD off+40(FP), R5

	MOVD  pri+48(FP), R8
	VDUP  R8, V15.H8
	UBFX  $16, R8, $16, R9
	NEG   R9, R9
	VDUP  R9, V13.H8
	UBFX  $32, R8, $16, R9
	VDUP  R9, V11.H8
	LSR   $48, R8, R9
	VDUP  R9, V10.H8
	MOVD  sec+56(FP), R8
	VDUP  R8, V14.H8
	UBFX  $16, R8, $16, R9
	NEG   R9, R9
	VDUP  R9, V12.H8
	MOVD  $2, R9
	VDUP  R9, V16.H8

	CMP $4, R3
	BEQ four

eight:
	MOVD $0, R6
	CDEFLOAD8
	VMOV V4.B16, V0.B16
	CDEFFILTER(CDEFLOAD8)
	VST1 [V1.B8], (R0)
	ADD  R1, R0
	ADD  $24, R2
	SUBS $1, R4
	BNE  eight
	RET

four:
	MOVD $0, R6
	CDEFLOAD4
	VMOV V4.B16, V0.B16
	CDEFFILTER(CDEFLOAD4)
	VST1 V1.S[0], (R0)
	ADD  R1, R0
	VST1 V1.S[1], (R0)
	ADD  R1, R0
	ADD  $48, R2
	SUBS $2, R4
	BNE  four
	RET

// The CDEF direction search's costs in NEON. Each row is taken as eight
// halfwords less 128 and reversed, and placed i halfwords along makes the
// diagonals of directions 0 and 4, its sums in pairs those of 1 and 3 and
// the sums of rows in pairs those of 7 and 5, the last kept mirrored,
// which their costs do not see, as in dav1d's cdef_find_dir_8bpc_neon.
// The sums are squared into doublewords and weighted by Div_Table.

// The weights of the even diagonals' halfwords 0 to 15, of the odd
// directions' lines 0 to 11, and of the rows and columns.
DATA av1DirW<>+0(SB)/8, $0x000001a400000348
DATA av1DirW<>+8(SB)/8, $0x000000d200000118
DATA av1DirW<>+16(SB)/8, $0x0000008c000000a8
DATA av1DirW<>+24(SB)/8, $0x0000006900000078
DATA av1DirW<>+32(SB)/8, $0x0000008c00000078
DATA av1DirW<>+40(SB)/8, $0x000000d2000000a8
DATA av1DirW<>+48(SB)/8, $0x000001a400000118
DATA av1DirW<>+56(SB)/8, $0x0000000000000348
DATA av1DirW<>+64(SB)/8, $0x000000d2000001a4
DATA av1DirW<>+72(SB)/8, $0x000000690000008c
DATA av1DirW<>+80(SB)/8, $0x000000d20000008c
DATA av1DirW<>+88(SB)/8, $0x00000000000001a4
DATA av1DirW<>+96(SB)/8, $0x0000006900000069
DATA av1DirW<>+104(SB)/8, $0x0000006900000069
GLOBL av1DirW<>(SB), RODATA|NOPTR, $112

// DIRPLACE adds y, placed i halfwords along a line of sixteen, to lo and
// hi; DIRPLACE0 places it at the start.
#define DIRPLACE(i, y, lo, hi) \
	VEXT $(16-2*i), y.B16, V31.B16, V0.B16; \
	VADD V0.H8, lo.H8, lo.H8; \
	VEXT $(16-2*i), V31.B16, y.B16, V0.B16; \
	VADD V0.H8, hi.H8, hi.H8

#define DIRPLACE0(i, y, lo, hi) \
	VADD y.H8, lo.H8, lo.H8

// DIRROW loads row i into r and, reversed, rr, adds them to the diagonals
// of directions 0 and 4 and their sums in pairs to the lines of 1 and 3.
#define DIRROW(PLACE, i, r, rr) \
	VLD1   (R0), [r.B8]; \
	ADD    R1, R0; \
	VREV64 r.B8, rr.B8; \
	VUSHLL $0, r.B8, r.H8; \
	VUSHLL $0, rr.B8, rr.H8; \
	VSUB   V30.H8, r.H8, r.H8; \
	VSUB   V30.H8, rr.H8, rr.H8; \
	PLACE(i, r, V8, V9); \
	PLACE(i, rr, V10, V11); \
	VADDP  V31.H8, r.H8, V1.H8; \
	PLACE(i, V1, V12, V13); \
	VADDP  V31.H8, rr.H8, V1.H8; \
	PLACE(i, V1, V14, V15)

// DIRPAIR adds the rows of pair m, in V2 and V3 and reversed in V4 and
// V5, to the lines of directions 6, 7 and 5.
#define DIRPAIR(PLACE, m) \
	VADD V3.H8, V2.H8, V6.H8; \
	VADD V5.H8, V4.H8, V7.H8; \
	VADD V6.H8, V20.H8, V20.H8; \
	PLACE(m, V6, V16, V17); \
	PLACE(m, V7, V18, V19)

// DIRSQ sets acc to the squares of the halfwords of y, the first four
// weighted by wa and the last four by wb; DIRSQADD adds them to acc and
// DIRSQLO adds the first four's, weighted by w.
#define DIRSQ(y, wa, wb, acc) \
	VSMULL  y.H4, y.H4, V0.S4; \
	VSMULL2 y.H8, y.H8, V1.S4; \
	VMUL    wa.S4, V0.S4, acc.S4; \
	VMLA    wb.S4, V1.S4, acc.S4

#define DIRSQLO(y, w, acc) \
	VSMULL y.H4, y.H4, V0.S4; \
	VMLA   w.S4, V0.S4, acc.S4

#define DIRSQADD(y, wa, wb, acc) \
	VSMULL  y.H4, y.H4, V0.S4; \
	VSMULL2 y.H8, y.H8, V1.S4; \
	VMLA    wa.S4, V0.S4, acc.S4; \
	VMLA    wb.S4, V1.S4, acc.S4

// func av1CdefCost(src *byte, ss int, cost *[8]int32)
TEXT ·av1CdefCost(SB), NOSPLIT, $0-24
	MOVD src+0(FP), R0
	MOVD ss+8(FP), R1
	MOVD cost+16(FP), R2

	VEOR V31.B16, V31.B16, V31.B16
	MOVD $128, R3
	VDUP R3, V30.H8
	VEOR V8.B16, V8.B16, V8.B16
	VEOR V9.B16, V9.B16, V9.B16
	VEOR V10.B16, V10.B16, V10.B16
	VEOR V11.B16, V11.B16, V11.B16
	VEOR V12.B16, V12.B16, V12.B16
	VEOR V13.B16, V13.B16, V13.B16
	VEOR V14.B16, V14.B16, V14.B16
	VEOR V15.B16, V15.B16, V15.B16
	VEOR V16.B16, V16.B16, V16.B16
	VEOR V17.B16, V17.B16, V17.B16
	VEOR V18.B16, V18.B16, V18.B16
	VEOR V19.B16, V19.B16, V19.B16
	VEOR V20.B16, V20.B16, V20.B16

	DIRROW(DIRPLACE0, 0, V2, V4)
	DIRROW(DIRPLACE, 1, V3, V5)
	DIRPAIR(DIRPLACE0, 0)
	VADDP V3.H8, V2.H8, V21.H8
	DIRROW(DIRPLACE, 2, V2, V4)
	DIRROW(DIRPLACE, 3, V3, V5)
	DIRPAIR(DIRPLACE, 1)
	VADDP V3.H8, V2.H8, V22.H8
	VADDP V22.H8, V21.H8, V21.H8
	DIRROW(DIRPLACE, 4, V2, V4)
	DIRROW(DIRPLACE, 5, V3, V5)
	DIRPAIR(DIRPLACE, 2)
	VADDP V3.H8, V2.H8, V22.H8
	DIRROW(DIRPLACE, 6, V2, V4)
	DIRROW(DIRPLACE, 7, V3, V5)
	DIRPAIR(DIRPLACE, 3)
	VADDP V3.H8, V2.H8, V2.H8
	VADDP V2.H8, V22.H8, V22.H8
	VADDP V22.H8, V21.H8, V21.H8

	// V21 holds the sums of the rows (direction 2), V20 of the columns (6).
	MOVD   $av1DirW<>(SB), R3
	VLD1.P 64(R3), [V22.S4, V23.S4, V24.S4, V25.S4]
	VLD1   (R3), [V26.S4, V27.S4, V28.S4]
	DIRSQ(V8, V22, V23, V2)
	DIRSQADD(V9, V24, V25, V2)
	DIRSQ(V10, V22, V23, V3)
	DIRSQADD(V11, V24, V25, V3)
	DIRSQ(V12, V26, V28, V4)
	DIRSQLO(V13, V27, V4)
	DIRSQ(V14, V26, V28, V5)
	DIRSQLO(V15, V27, V5)
	DIRSQ(V16, V26, V28, V6)
	DIRSQLO(V17, V27, V6)
	DIRSQ(V18, V26, V28, V7)
	DIRSQLO(V19, V27, V7)
	DIRSQ(V21, V28, V28, V29)
	DIRSQ(V20, V28, V28, V30)

	// V2 to V7 hold 0, 4, 1, 3, 7 and 5, V29 2 and V30 6.
	VADDP V4.S4, V2.S4, V0.S4
	VADDP V5.S4, V29.S4, V1.S4
	VADDP V1.S4, V0.S4, V0.S4
	VADDP V7.S4, V3.S4, V1.S4
	VADDP V6.S4, V30.S4, V8.S4
	VADDP V8.S4, V1.S4, V1.S4
	VST1  [V0.S4, V1.S4], (R2)
	RET

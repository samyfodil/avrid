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

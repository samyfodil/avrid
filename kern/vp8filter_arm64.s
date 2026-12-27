#include "textflag.h"

// The filters work on 16 lanes across an edge, p3..q3 in V0..V7, with
// the inner and macroblock edge limits in V24 and V25, the interior limit
// in V26, the hev threshold in V27, bytes 0x80, 3 and 4 in V28..V30 and
// halfwords 63 in V31. R2 is the stride.

// VP8MASK leaves in V20 0xff where a lane is filtered, 2|p0-q0| + |p1-q1|>>1
// at most lim and every step at most the interior limit, and in V19 0xff
// where its edge variance is high.
#define VP8MASK(lim) \
	VUQSUB V3.B16, V2.B16, V16.B16; \
	VUQSUB V2.B16, V3.B16, V17.B16; \
	VORR   V17.B16, V16.B16, V16.B16; \
	VUQSUB V4.B16, V5.B16, V17.B16; \
	VUQSUB V5.B16, V4.B16, V18.B16; \
	VORR   V18.B16, V17.B16, V17.B16; \
	VUMAX  V17.B16, V16.B16, V16.B16; \
	VUQSUB V1.B16, V0.B16, V17.B16; \
	VUQSUB V0.B16, V1.B16, V18.B16; \
	VORR   V18.B16, V17.B16, V17.B16; \
	VUQSUB V2.B16, V1.B16, V18.B16; \
	VUQSUB V1.B16, V2.B16, V19.B16; \
	VORR   V19.B16, V18.B16, V18.B16; \
	VUMAX  V18.B16, V17.B16, V17.B16; \
	VUQSUB V5.B16, V6.B16, V18.B16; \
	VUQSUB V6.B16, V5.B16, V19.B16; \
	VORR   V19.B16, V18.B16, V18.B16; \
	VUMAX  V18.B16, V17.B16, V17.B16; \
	VUQSUB V6.B16, V7.B16, V18.B16; \
	VUQSUB V7.B16, V6.B16, V19.B16; \
	VORR   V19.B16, V18.B16, V18.B16; \
	VUMAX  V18.B16, V17.B16, V17.B16; \
	VUMAX  V16.B16, V17.B16, V17.B16; \
	VCMHS  V17.B16, V26.B16, V18.B16; \
	VCMHI  V27.B16, V16.B16, V19.B16; \
	VUQSUB V4.B16, V3.B16, V20.B16; \
	VUQSUB V3.B16, V4.B16, V21.B16; \
	VORR   V21.B16, V20.B16, V20.B16; \
	VUQADD V20.B16, V20.B16, V20.B16; \
	VUQSUB V5.B16, V2.B16, V21.B16; \
	VUQSUB V2.B16, V5.B16, V22.B16; \
	VORR   V22.B16, V21.B16, V21.B16; \
	VUSHR  $1, V21.B16, V21.B16; \
	VUQADD V21.B16, V20.B16, V20.B16; \
	VCMHS  V20.B16, lim.B16, V20.B16; \
	VAND   V18.B16, V20.B16, V20.B16

// VP8UPDATE adds the halfwords V21 and V22 >>7 to p and subtracts them
// from q, signed bytes saturating.
#define VP8UPDATE(p, q) \
	VSHRN  $7, V21.H8, V16.B8; \
	VSHRN2 $7, V22.H8, V16.B16; \
	VSQADD V16.B16, p.B16, p.B16; \
	VSQSUB V16.B16, q.B16, q.B16

// VP8FILTER6 is the macroblock edge filter: where the variance is high it
// moves p0 and q0 by a = 3(q0-p0) + (p1-q1), else p2..q2 by 9a, 18a and
// 27a, +63 >>7, with every sum saturating in signed bytes.
#define VP8FILTER6 \
	VEOR   V28.B16, V1.B16, V1.B16; \
	VEOR   V28.B16, V2.B16, V2.B16; \
	VEOR   V28.B16, V3.B16, V3.B16; \
	VEOR   V28.B16, V4.B16, V4.B16; \
	VEOR   V28.B16, V5.B16, V5.B16; \
	VEOR   V28.B16, V6.B16, V6.B16; \
	VSQSUB V5.B16, V2.B16, V16.B16; \
	VSQSUB V3.B16, V4.B16, V17.B16; \
	VSQADD V17.B16, V16.B16, V16.B16; \
	VSQADD V17.B16, V16.B16, V16.B16; \
	VSQADD V17.B16, V16.B16, V16.B16; \
	VAND   V20.B16, V16.B16, V16.B16; \
	VAND   V19.B16, V16.B16, V17.B16; \
	VSQADD V29.B16, V17.B16, V18.B16; \
	VSQADD V30.B16, V17.B16, V17.B16; \
	VSSHR  $3, V18.B16, V18.B16; \
	VSSHR  $3, V17.B16, V17.B16; \
	VSQADD V18.B16, V3.B16, V3.B16; \
	VSQSUB V17.B16, V4.B16, V4.B16; \
	VBIC   V19.B16, V16.B16, V16.B16; \
	VSXTL  V16.B8, V17.H8; \
	VSXTL2 V16.B16, V18.H8; \
	VSHL   $3, V17.H8, V21.H8; \
	VSHL   $3, V18.H8, V22.H8; \
	VADD   V21.H8, V17.H8, V17.H8; \
	VADD   V22.H8, V18.H8, V18.H8; \
	VADD   V31.H8, V17.H8, V21.H8; \
	VADD   V31.H8, V18.H8, V22.H8; \
	VP8UPDATE(V1, V6); \
	VADD   V17.H8, V21.H8, V21.H8; \
	VADD   V18.H8, V22.H8, V22.H8; \
	VP8UPDATE(V2, V5); \
	VADD   V17.H8, V21.H8, V21.H8; \
	VADD   V18.H8, V22.H8, V22.H8; \
	VP8UPDATE(V3, V4); \
	VEOR   V28.B16, V1.B16, V1.B16; \
	VEOR   V28.B16, V2.B16, V2.B16; \
	VEOR   V28.B16, V3.B16, V3.B16; \
	VEOR   V28.B16, V4.B16, V4.B16; \
	VEOR   V28.B16, V5.B16, V5.B16; \
	VEOR   V28.B16, V6.B16, V6.B16

// VP8FILTER4 is the inner edge filter: p0 and q0 move by
// a = 3(q0-p0) + (p1-q1 where the variance is high), and where it is not,
// p1 and q1 by half of q0's change, rounded.
#define VP8FILTER4 \
	VEOR   V28.B16, V2.B16, V2.B16; \
	VEOR   V28.B16, V3.B16, V3.B16; \
	VEOR   V28.B16, V4.B16, V4.B16; \
	VEOR   V28.B16, V5.B16, V5.B16; \
	VSQSUB V5.B16, V2.B16, V16.B16; \
	VAND   V19.B16, V16.B16, V16.B16; \
	VSQSUB V3.B16, V4.B16, V17.B16; \
	VSQADD V17.B16, V16.B16, V16.B16; \
	VSQADD V17.B16, V16.B16, V16.B16; \
	VSQADD V17.B16, V16.B16, V16.B16; \
	VAND   V20.B16, V16.B16, V16.B16; \
	VSQADD V29.B16, V16.B16, V17.B16; \
	VSQADD V30.B16, V16.B16, V18.B16; \
	VSSHR  $3, V17.B16, V17.B16; \
	VSSHR  $3, V18.B16, V18.B16; \
	VSQADD V17.B16, V3.B16, V3.B16; \
	VSQSUB V18.B16, V4.B16, V4.B16; \
	VSRSHR $1, V18.B16, V18.B16; \
	VBIC   V19.B16, V18.B16, V18.B16; \
	VSQADD V18.B16, V2.B16, V2.B16; \
	VSQSUB V18.B16, V5.B16, V5.B16; \
	VEOR   V28.B16, V2.B16, V2.B16; \
	VEOR   V28.B16, V3.B16, V3.B16; \
	VEOR   V28.B16, V4.B16, V4.B16; \
	VEOR   V28.B16, V5.B16, V5.B16

// VP8LOAD loads 8 rows of 8 bytes from a into V0..V7's low halves and 8
// from b into their high halves, a and b moving down 8 rows.
#define VP8LOAD(a, b) \
	VLD1.P (a)(R2), [V0.B8]; \
	VLD1.P (b)(R2), V0.D[1]; \
	VLD1.P (a)(R2), [V1.B8]; \
	VLD1.P (b)(R2), V1.D[1]; \
	VLD1.P (a)(R2), [V2.B8]; \
	VLD1.P (b)(R2), V2.D[1]; \
	VLD1.P (a)(R2), [V3.B8]; \
	VLD1.P (b)(R2), V3.D[1]; \
	VLD1.P (a)(R2), [V4.B8]; \
	VLD1.P (b)(R2), V4.D[1]; \
	VLD1.P (a)(R2), [V5.B8]; \
	VLD1.P (b)(R2), V5.D[1]; \
	VLD1.P (a)(R2), [V6.B8]; \
	VLD1.P (b)(R2), V6.D[1]; \
	VLD1.P (a)(R2), [V7.B8]; \
	VLD1.P (b)(R2), V7.D[1]

// VP8TRANSPOSE transposes the 8×8 bytes in V0..V7's low halves, and those
// in their high halves, through V8..V23.
#define VP8TRANSPOSE \
	VTRN1 V1.B16, V0.B16, V8.B16; \
	VTRN2 V1.B16, V0.B16, V9.B16; \
	VTRN1 V3.B16, V2.B16, V10.B16; \
	VTRN2 V3.B16, V2.B16, V11.B16; \
	VTRN1 V5.B16, V4.B16, V12.B16; \
	VTRN2 V5.B16, V4.B16, V13.B16; \
	VTRN1 V7.B16, V6.B16, V14.B16; \
	VTRN2 V7.B16, V6.B16, V15.B16; \
	VTRN1 V10.H8, V8.H8, V16.H8; \
	VTRN1 V11.H8, V9.H8, V17.H8; \
	VTRN2 V10.H8, V8.H8, V18.H8; \
	VTRN2 V11.H8, V9.H8, V19.H8; \
	VTRN1 V14.H8, V12.H8, V20.H8; \
	VTRN1 V15.H8, V13.H8, V21.H8; \
	VTRN2 V14.H8, V12.H8, V22.H8; \
	VTRN2 V15.H8, V13.H8, V23.H8; \
	VTRN1 V20.S4, V16.S4, V0.S4; \
	VTRN1 V21.S4, V17.S4, V1.S4; \
	VTRN1 V22.S4, V18.S4, V2.S4; \
	VTRN1 V23.S4, V19.S4, V3.S4; \
	VTRN2 V20.S4, V16.S4, V4.S4; \
	VTRN2 V21.S4, V17.S4, V5.S4; \
	VTRN2 V22.S4, V18.S4, V6.S4; \
	VTRN2 V23.S4, V19.S4, V7.S4

// VP8STORECOLS transposes V0..V7 back and stores them as VP8LOAD loaded
// them from a and b.
#define VP8STORECOLS(a, b) \
	VP8TRANSPOSE; \
	VST1.P V0.D[0], (a)(R2); \
	VST1.P V0.D[1], (b)(R2); \
	VST1.P V1.D[0], (a)(R2); \
	VST1.P V1.D[1], (b)(R2); \
	VST1.P V2.D[0], (a)(R2); \
	VST1.P V2.D[1], (b)(R2); \
	VST1.P V3.D[0], (a)(R2); \
	VST1.P V3.D[1], (b)(R2); \
	VST1.P V4.D[0], (a)(R2); \
	VST1.P V4.D[1], (b)(R2); \
	VST1.P V5.D[0], (a)(R2); \
	VST1.P V5.D[1], (b)(R2); \
	VST1.P V6.D[0], (a)(R2); \
	VST1.P V6.D[1], (b)(R2); \
	VST1.P V7.D[0], (a)(R2); \
	VST1.P V7.D[1], (b)(R2)

// VP8LOADROWS loads the 16 bytes of 8 rows from a, moving it down 8 rows.
#define VP8LOADROWS(a) \
	VLD1.P (a)(R2), [V0.B16]; \
	VLD1.P (a)(R2), [V1.B16]; \
	VLD1.P (a)(R2), [V2.B16]; \
	VLD1.P (a)(R2), [V3.B16]; \
	VLD1.P (a)(R2), [V4.B16]; \
	VLD1.P (a)(R2), [V5.B16]; \
	VLD1.P (a)(R2), [V6.B16]; \
	VLD1.P (a)(R2), [V7.B16]

// VP8CONSTS sets V24..V31 from the limit in R4, ilevel in R5 and hev in R6.
#define VP8CONSTS \
	VDUP  R4, V24.B16; \
	ADD   $4, R4; \
	VDUP  R4, V25.B16; \
	VDUP  R5, V26.B16; \
	VDUP  R6, V27.B16; \
	VMOVI $128, V28.B16; \
	VMOVI $3, V29.B16; \
	VMOVI $4, V30.B16; \
	MOVD  $63, R4; \
	VDUP  R4, V31.H8

// func vp8FilterY(p *byte, stride, edges, limit, ilevel, hev int)
TEXT ·vp8FilterY(SB), NOSPLIT, $0-48
	MOVD p+0(FP), R0
	MOVD stride+8(FP), R2
	MOVD edges+16(FP), R3
	MOVD limit+24(FP), R4
	MOVD ilevel+32(FP), R5
	MOVD hev+40(FP), R6
	VP8CONSTS
	LSL  $3, R2, R11

	TBZ  $0, R3, luma_icols
	SUB  $4, R0, R7
	ADD  R11, R7, R8
	MOVD R7, R9
	MOVD R8, R10
	VP8LOAD(R7, R8)
	VP8TRANSPOSE
	VP8MASK(V25)
	VP8FILTER6
	VP8STORECOLS(R9, R10)

luma_icols:
	TBZ  $2, R3, luma_top
	MOVD R0, R12
	MOVD $3, R13

luma_icol:
	MOVD R12, R7
	ADD  R11, R12, R8
	MOVD R7, R9
	MOVD R8, R10
	VP8LOAD(R7, R8)
	VP8TRANSPOSE
	VP8MASK(V24)
	VP8FILTER4
	VP8STORECOLS(R9, R10)
	ADD  $4, R12
	SUBS $1, R13
	BNE  luma_icol

luma_top:
	TBZ $1, R3, luma_irows
	SUB R2<<2, R0, R7
	ADD R2, R7, R9
	VP8LOADROWS(R7)
	VP8MASK(V25)
	VP8FILTER6
	VST1.P [V1.B16], (R9)(R2)
	VST1.P [V2.B16], (R9)(R2)
	VST1.P [V3.B16], (R9)(R2)
	VST1.P [V4.B16], (R9)(R2)
	VST1.P [V5.B16], (R9)(R2)
	VST1.P [V6.B16], (R9)(R2)

luma_irows:
	TBZ  $2, R3, luma_done
	MOVD R0, R12
	MOVD $3, R13

luma_irow:
	MOVD R12, R7
	ADD  R2<<1, R12, R9
	VP8LOADROWS(R7)
	VP8MASK(V24)
	VP8FILTER4
	VST1.P [V2.B16], (R9)(R2)
	VST1.P [V3.B16], (R9)(R2)
	VST1.P [V4.B16], (R9)(R2)
	VST1.P [V5.B16], (R9)(R2)
	ADD  R2<<2, R12
	SUBS $1, R13
	BNE  luma_irow

luma_done:
	RET

// func vp8FilterUV(u, v *byte, stride, edges, limit, ilevel, hev int)
TEXT ·vp8FilterUV(SB), NOSPLIT, $0-56
	MOVD u+0(FP), R0
	MOVD v+8(FP), R1
	MOVD stride+16(FP), R2
	MOVD edges+24(FP), R3
	MOVD limit+32(FP), R4
	MOVD ilevel+40(FP), R5
	MOVD hev+48(FP), R6
	VP8CONSTS

	TBZ  $0, R3, chroma_icols
	SUB  $4, R0, R7
	SUB  $4, R1, R8
	MOVD R7, R9
	MOVD R8, R10
	VP8LOAD(R7, R8)
	VP8TRANSPOSE
	VP8MASK(V25)
	VP8FILTER6
	VP8STORECOLS(R9, R10)

chroma_icols:
	TBZ  $2, R3, chroma_top
	MOVD R0, R7
	MOVD R1, R8
	MOVD R0, R9
	MOVD R1, R10
	VP8LOAD(R7, R8)
	VP8TRANSPOSE
	VP8MASK(V24)
	VP8FILTER4
	VP8STORECOLS(R9, R10)

chroma_top:
	TBZ $1, R3, chroma_irows
	SUB R2<<2, R0, R7
	SUB R2<<2, R1, R8
	ADD R2, R7, R9
	ADD R2, R8, R10
	VP8LOAD(R7, R8)
	VP8MASK(V25)
	VP8FILTER6
	VST1.P V1.D[0], (R9)(R2)
	VST1.P V1.D[1], (R10)(R2)
	VST1.P V2.D[0], (R9)(R2)
	VST1.P V2.D[1], (R10)(R2)
	VST1.P V3.D[0], (R9)(R2)
	VST1.P V3.D[1], (R10)(R2)
	VST1.P V4.D[0], (R9)(R2)
	VST1.P V4.D[1], (R10)(R2)
	VST1.P V5.D[0], (R9)(R2)
	VST1.P V5.D[1], (R10)(R2)
	VST1.P V6.D[0], (R9)(R2)
	VST1.P V6.D[1], (R10)(R2)

chroma_irows:
	TBZ  $2, R3, chroma_done
	MOVD R0, R7
	MOVD R1, R8
	ADD  R2<<1, R0, R9
	ADD  R2<<1, R1, R10
	VP8LOAD(R7, R8)
	VP8MASK(V24)
	VP8FILTER4
	VST1.P V2.D[0], (R9)(R2)
	VST1.P V2.D[1], (R10)(R2)
	VST1.P V3.D[0], (R9)(R2)
	VST1.P V3.D[1], (R10)(R2)
	VST1.P V4.D[0], (R9)(R2)
	VST1.P V4.D[1], (R10)(R2)
	VST1.P V5.D[0], (R9)(R2)
	VST1.P V5.D[1], (R10)(R2)

chroma_done:
	RET

// VP8SIMPLE is the simple filter: V20 is 0xff where 2|p0-q0| + |p1-q1|>>1
// is at most lim, and there p0 and q0 move by a = 3(q0-p0) + (p1-q1).
#define VP8SIMPLE(lim) \
	VUQSUB V4.B16, V3.B16, V20.B16; \
	VUQSUB V3.B16, V4.B16, V21.B16; \
	VORR   V21.B16, V20.B16, V20.B16; \
	VUQADD V20.B16, V20.B16, V20.B16; \
	VUQSUB V5.B16, V2.B16, V21.B16; \
	VUQSUB V2.B16, V5.B16, V22.B16; \
	VORR   V22.B16, V21.B16, V21.B16; \
	VUSHR  $1, V21.B16, V21.B16; \
	VUQADD V21.B16, V20.B16, V20.B16; \
	VCMHS  V20.B16, lim.B16, V20.B16; \
	VEOR   V28.B16, V2.B16, V2.B16; \
	VEOR   V28.B16, V3.B16, V3.B16; \
	VEOR   V28.B16, V4.B16, V4.B16; \
	VEOR   V28.B16, V5.B16, V5.B16; \
	VSQSUB V5.B16, V2.B16, V16.B16; \
	VSQSUB V3.B16, V4.B16, V17.B16; \
	VSQADD V17.B16, V16.B16, V16.B16; \
	VSQADD V17.B16, V16.B16, V16.B16; \
	VSQADD V17.B16, V16.B16, V16.B16; \
	VAND   V20.B16, V16.B16, V16.B16; \
	VSQADD V29.B16, V16.B16, V17.B16; \
	VSQADD V30.B16, V16.B16, V18.B16; \
	VSSHR  $3, V17.B16, V17.B16; \
	VSSHR  $3, V18.B16, V18.B16; \
	VSQADD V17.B16, V3.B16, V3.B16; \
	VSQSUB V18.B16, V4.B16, V4.B16; \
	VEOR   V28.B16, V2.B16, V2.B16; \
	VEOR   V28.B16, V3.B16, V3.B16; \
	VEOR   V28.B16, V4.B16, V4.B16; \
	VEOR   V28.B16, V5.B16, V5.B16

// func vp8SimpleY(p *byte, stride, edges, limit int)
TEXT ·vp8SimpleY(SB), NOSPLIT, $0-32
	MOVD  p+0(FP), R0
	MOVD  stride+8(FP), R2
	MOVD  edges+16(FP), R3
	MOVD  limit+24(FP), R4
	VDUP  R4, V24.B16
	ADD   $4, R4
	VDUP  R4, V25.B16
	VMOVI $128, V28.B16
	VMOVI $3, V29.B16
	VMOVI $4, V30.B16
	LSL   $3, R2, R11

	TBZ  $0, R3, simple_icols
	SUB  $4, R0, R7
	ADD  R11, R7, R8
	MOVD R7, R9
	MOVD R8, R10
	VP8LOAD(R7, R8)
	VP8TRANSPOSE
	VP8SIMPLE(V25)
	VP8STORECOLS(R9, R10)

simple_icols:
	TBZ  $2, R3, simple_top
	MOVD R0, R12
	MOVD $3, R13

simple_icol:
	MOVD R12, R7
	ADD  R11, R12, R8
	MOVD R7, R9
	MOVD R8, R10
	VP8LOAD(R7, R8)
	VP8TRANSPOSE
	VP8SIMPLE(V24)
	VP8STORECOLS(R9, R10)
	ADD  $4, R12
	SUBS $1, R13
	BNE  simple_icol

simple_top:
	TBZ $1, R3, simple_irows
	SUB R2<<1, R0, R7
	ADD R2, R7, R9
	VLD1.P (R7)(R2), [V2.B16]
	VLD1.P (R7)(R2), [V3.B16]
	VLD1.P (R7)(R2), [V4.B16]
	VLD1   (R7), [V5.B16]
	VP8SIMPLE(V25)
	VST1.P [V3.B16], (R9)(R2)
	VST1   [V4.B16], (R9)

simple_irows:
	TBZ  $2, R3, simple_done
	ADD  R2<<1, R0, R12
	MOVD $3, R13

simple_irow:
	MOVD R12, R7
	ADD  R2, R12, R9
	VLD1.P (R7)(R2), [V2.B16]
	VLD1.P (R7)(R2), [V3.B16]
	VLD1.P (R7)(R2), [V4.B16]
	VLD1   (R7), [V5.B16]
	VP8SIMPLE(V24)
	VST1.P [V3.B16], (R9)(R2)
	VST1   [V4.B16], (R9)
	ADD  R2<<2, R12
	SUBS $1, R13
	BNE  simple_irow

simple_done:
	RET

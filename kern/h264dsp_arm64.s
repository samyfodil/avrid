#include "textflag.h"

// The luma filters work on 16 lines in bytes, p3..q3 in V0..V7, widening
// to halfwords where sums need it. A vertical edge's rows are loaded from
// R5 (rows 0..7) and R6 (rows 8..15), R1 apart, and transposed. alpha-1,
// beta-1 and alpha2-1 are in V24..V26, so a difference passes where they
// are not lower (VCMHS).

// ABD leaves |a-b| in d through V31.
#define ABD(a, b, d) \
	VUQSUB a.B16, b.B16, d.B16; \
	VUQSUB b.B16, a.B16, V31.B16; \
	VORR   V31.B16, d.B16, d.B16

// LOADCOLS loads the 8 bytes of rows 0..7 into V0..V7's low halves and
// those of rows 8..15 into their high halves.
#define LOADCOLS \
	VLD1.P (R5)(R1), [V0.B8]; \
	VLD1.P (R6)(R1), V0.D[1]; \
	VLD1.P (R5)(R1), [V1.B8]; \
	VLD1.P (R6)(R1), V1.D[1]; \
	VLD1.P (R5)(R1), [V2.B8]; \
	VLD1.P (R6)(R1), V2.D[1]; \
	VLD1.P (R5)(R1), [V3.B8]; \
	VLD1.P (R6)(R1), V3.D[1]; \
	VLD1.P (R5)(R1), [V4.B8]; \
	VLD1.P (R6)(R1), V4.D[1]; \
	VLD1.P (R5)(R1), [V5.B8]; \
	VLD1.P (R6)(R1), V5.D[1]; \
	VLD1.P (R5)(R1), [V6.B8]; \
	VLD1.P (R6)(R1), V6.D[1]; \
	VLD1.P (R5)(R1), [V7.B8]; \
	VLD1.P (R6)(R1), V7.D[1]

// TRANSPOSE8B transposes the 8×8 bytes in V0..V7's low halves, and those
// in their high halves, through V8..V23.
#define TRANSPOSE8B \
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

// LUMAPARAMS sets V24 and V25 from alpha and beta in R2 and R3, V26 to
// tc0, at R4, spread over its lines, and V27 to where it is negative.
#define LUMAPARAMS \
	SUB   $1, R2; \
	SUB   $1, R3; \
	VDUP  R2, V24.B16; \
	VDUP  R3, V25.B16; \
	FMOVS (R4), F26; \
	VUXTL V26.B8, V26.H8; \
	VUXTL V26.H4, V26.S4; \
	VSLI  $8, V26.H8, V26.H8; \
	VSLI  $16, V26.S4, V26.S4; \
	VSSHR $7, V26.B16, V27.B16

// LUMAFILTER is h264LumaEdgeRef on p2..q2 in V1..V6, leaving p1', p0',
// q0' and q1' in V19, V3, V4 and V20. p1 and q1 move within tc0 of
// themselves in bytes; the change of p0 and q0 is clamped in halfwords.
#define LUMAFILTER \
	ABD(V3, V4, V16); \
	VCMHS   V16.B16, V24.B16, V18.B16; \
	ABD(V2, V3, V16); \
	VCMHS   V16.B16, V25.B16, V17.B16; \
	VAND    V17.B16, V18.B16, V18.B16; \
	ABD(V5, V4, V16); \
	VCMHS   V16.B16, V25.B16, V17.B16; \
	VAND    V17.B16, V18.B16, V18.B16; \
	VBIC    V27.B16, V18.B16, V18.B16; \
	ABD(V1, V3, V16); \
	VCMHS   V16.B16, V25.B16, V19.B16; \
	VAND    V18.B16, V19.B16, V19.B16; \
	ABD(V6, V4, V16); \
	VCMHS   V16.B16, V25.B16, V20.B16; \
	VAND    V18.B16, V20.B16, V20.B16; \
	VAND    V18.B16, V26.B16, V21.B16; \
	VSUB    V19.B16, V21.B16, V28.B16; \
	VSUB    V20.B16, V28.B16, V28.B16; \
	VURHADD V4.B16, V3.B16, V22.B16; \
	VUHADD  V22.B16, V1.B16, V23.B16; \
	VUQSUB  V21.B16, V2.B16, V16.B16; \
	VUQADD  V21.B16, V2.B16, V17.B16; \
	VUMAX   V16.B16, V23.B16, V23.B16; \
	VUMIN   V17.B16, V23.B16, V23.B16; \
	VBSL    V2.B16, V23.B16, V19.B16; \
	VUHADD  V22.B16, V6.B16, V23.B16; \
	VUQSUB  V21.B16, V5.B16, V16.B16; \
	VUQADD  V21.B16, V5.B16, V17.B16; \
	VUMAX   V16.B16, V23.B16, V23.B16; \
	VUMIN   V17.B16, V23.B16, V23.B16; \
	VBSL    V5.B16, V23.B16, V20.B16; \
	VUSHLL  $2, V4.B8, V16.H8; \
	VUSHLL2 $2, V4.B16, V17.H8; \
	VUADDW  V2.B8, V16.H8, V16.H8; \
	VUADDW2 V2.B16, V17.H8, V17.H8; \
	VUSHLL  $2, V3.B8, V22.H8; \
	VUSHLL2 $2, V3.B16, V23.H8; \
	VUADDW  V5.B8, V22.H8, V22.H8; \
	VUADDW2 V5.B16, V23.H8, V23.H8; \
	VSUB    V22.H8, V16.H8, V16.H8; \
	VSUB    V23.H8, V17.H8, V17.H8; \
	VSRSHR  $3, V16.H8, V16.H8; \
	VSRSHR  $3, V17.H8, V17.H8; \
	VUXTL   V28.B8, V22.H8; \
	VUXTL2  V28.B16, V23.H8; \
	VSMIN   V22.H8, V16.H8, V16.H8; \
	VSMIN   V23.H8, V17.H8, V17.H8; \
	VNEG    V22.H8, V22.H8; \
	VNEG    V23.H8, V23.H8; \
	VSMAX   V22.H8, V16.H8, V16.H8; \
	VSMAX   V23.H8, V17.H8, V17.H8; \
	VUADDW  V3.B8, V16.H8, V22.H8; \
	VUADDW2 V3.B16, V17.H8, V23.H8; \
	VSQXTUN V22.H8, V3.B8; \
	VSQXTUN2 V23.H8, V3.B16; \
	VUXTL   V4.B8, V22.H8; \
	VUXTL2  V4.B16, V23.H8; \
	VSUB    V16.H8, V22.H8, V22.H8; \
	VSUB    V17.H8, V23.H8, V23.H8; \
	VSQXTUN V22.H8, V4.B8; \
	VSQXTUN2 V23.H8, V4.B16

// func h264DeblockLumaH(p *byte, xs, alpha, beta int, tc0 *[4]int8)
TEXT ·h264DeblockLumaH(SB), NOSPLIT, $0-40
	MOVD   p+0(FP), R0
	MOVD   xs+8(FP), R1
	MOVD   alpha+16(FP), R2
	MOVD   beta+24(FP), R3
	MOVD   tc0+32(FP), R4
	ADD    R1<<1, R1, R6
	SUB    R6, R0, R5
	VLD1.P (R5)(R1), [V1.B16]
	VLD1.P (R5)(R1), [V2.B16]
	VLD1.P (R5)(R1), [V3.B16]
	VLD1.P (R5)(R1), [V4.B16]
	VLD1.P (R5)(R1), [V5.B16]
	VLD1   (R5), [V6.B16]
	LUMAPARAMS
	LUMAFILTER
	SUB    R1<<1, R0, R5
	VST1.P [V19.B16], (R5)(R1)
	VST1.P [V3.B16], (R5)(R1)
	VST1.P [V4.B16], (R5)(R1)
	VST1   [V20.B16], (R5)
	RET

// func h264DeblockLumaV(p *byte, ys, alpha, beta int, tc0 *[4]int8)
TEXT ·h264DeblockLumaV(SB), NOSPLIT, $0-40
	MOVD  p+0(FP), R0
	MOVD  ys+8(FP), R1
	MOVD  alpha+16(FP), R2
	MOVD  beta+24(FP), R3
	MOVD  tc0+32(FP), R4
	SUB   $4, R0, R5
	ADD   R1<<3, R5, R6
	LOADCOLS
	TRANSPOSE8B
	LUMAPARAMS
	LUMAFILTER
	VZIP1 V3.B16, V19.B16, V16.B16
	VZIP2 V3.B16, V19.B16, V17.B16
	VZIP1 V20.B16, V4.B16, V18.B16
	VZIP2 V20.B16, V4.B16, V21.B16
	VZIP1 V18.H8, V16.H8, V22.H8
	VZIP2 V18.H8, V16.H8, V23.H8
	VZIP1 V21.H8, V17.H8, V24.H8
	VZIP2 V21.H8, V17.H8, V25.H8
	SUB   $2, R0, R5
	VST1.P V22.S[0], (R5)(R1)
	VST1.P V22.S[1], (R5)(R1)
	VST1.P V22.S[2], (R5)(R1)
	VST1.P V22.S[3], (R5)(R1)
	VST1.P V23.S[0], (R5)(R1)
	VST1.P V23.S[1], (R5)(R1)
	VST1.P V23.S[2], (R5)(R1)
	VST1.P V23.S[3], (R5)(R1)
	VST1.P V24.S[0], (R5)(R1)
	VST1.P V24.S[1], (R5)(R1)
	VST1.P V24.S[2], (R5)(R1)
	VST1.P V24.S[3], (R5)(R1)
	VST1.P V25.S[0], (R5)(R1)
	VST1.P V25.S[1], (R5)(R1)
	VST1.P V25.S[2], (R5)(R1)
	VST1   V25.S[3], (R5)
	RET

// INTRAPARAMS sets V24..V26 from alpha, beta and alpha2 in R2..R4.
#define INTRAPARAMS \
	SUB  $1, R2; \
	SUB  $1, R3; \
	SUB  $1, R4; \
	VDUP R2, V24.B16; \
	VDUP R3, V25.B16; \
	VDUP R4, V26.B16

// INTRASUMS computes the strong filter's p2..q2 into V8..V13 for the
// lines in the low (xtl VUXTL, addw VUADDW, xtn VXTN, a B8) or high
// (VUXTL2, VUADDW2, VXTN2, B16) halves of p3..q3.
#define INTRASUMS(xtl, addw, xtn, a) \
	xtl    V3.a, V16.H8; \
	addw   V4.a, V16.H8, V16.H8; \
	addw   V2.a, V16.H8, V17.H8; \
	addw   V5.a, V16.H8, V18.H8; \
	addw   V1.a, V17.H8, V19.H8; \
	VSRSHR $2, V19.H8, V19.H8; \
	xtn    V19.H8, V9.a; \
	VADD   V17.H8, V17.H8, V19.H8; \
	addw   V1.a, V19.H8, V19.H8; \
	addw   V5.a, V19.H8, V19.H8; \
	VSRSHR $3, V19.H8, V19.H8; \
	xtn    V19.H8, V10.a; \
	xtl    V0.a, V19.H8; \
	addw   V1.a, V19.H8, V19.H8; \
	VADD   V19.H8, V19.H8, V19.H8; \
	addw   V1.a, V19.H8, V19.H8; \
	VADD   V17.H8, V19.H8, V19.H8; \
	VSRSHR $3, V19.H8, V19.H8; \
	xtn    V19.H8, V8.a; \
	addw   V6.a, V18.H8, V19.H8; \
	VSRSHR $2, V19.H8, V19.H8; \
	xtn    V19.H8, V12.a; \
	VADD   V18.H8, V18.H8, V19.H8; \
	addw   V6.a, V19.H8, V19.H8; \
	addw   V2.a, V19.H8, V19.H8; \
	VSRSHR $3, V19.H8, V19.H8; \
	xtn    V19.H8, V11.a; \
	xtl    V7.a, V19.H8; \
	addw   V6.a, V19.H8, V19.H8; \
	VADD   V19.H8, V19.H8, V19.H8; \
	addw   V6.a, V19.H8, V19.H8; \
	VADD   V18.H8, V19.H8, V19.H8; \
	VSRSHR $3, V19.H8, V19.H8; \
	xtn    V19.H8, V13.a

// LUMAINTRA is h264LumaEdgeIntraRef on p3..q3 in V0..V7, leaving p2'..q2'
// in V1..V6. The weak filter's (2p1 + p0 + q1 + 2) >> 2 is
// (p1 + (p0+q1)>>1 + 1) >> 1, exactly.
#define LUMAINTRA \
	ABD(V3, V4, V16); \
	VCMHS   V16.B16, V24.B16, V27.B16; \
	VCMHS   V16.B16, V26.B16, V17.B16; \
	ABD(V2, V3, V16); \
	VCMHS   V16.B16, V25.B16, V18.B16; \
	VAND    V18.B16, V27.B16, V27.B16; \
	ABD(V5, V4, V16); \
	VCMHS   V16.B16, V25.B16, V18.B16; \
	VAND    V18.B16, V27.B16, V27.B16; \
	VAND    V27.B16, V17.B16, V17.B16; \
	ABD(V1, V3, V16); \
	VCMHS   V16.B16, V25.B16, V28.B16; \
	VAND    V17.B16, V28.B16, V28.B16; \
	ABD(V6, V4, V16); \
	VCMHS   V16.B16, V25.B16, V29.B16; \
	VAND    V17.B16, V29.B16, V29.B16; \
	INTRASUMS(VUXTL, VUADDW, VXTN, B8); \
	INTRASUMS(VUXTL2, VUADDW2, VXTN2, B16); \
	VUHADD  V5.B16, V3.B16, V16.B16; \
	VURHADD V16.B16, V2.B16, V16.B16; \
	VUHADD  V2.B16, V4.B16, V17.B16; \
	VURHADD V17.B16, V5.B16, V17.B16; \
	VBIT    V28.B16, V10.B16, V16.B16; \
	VBIT    V27.B16, V16.B16, V3.B16; \
	VBIT    V28.B16, V9.B16, V2.B16; \
	VBIT    V28.B16, V8.B16, V1.B16; \
	VBIT    V29.B16, V11.B16, V17.B16; \
	VBIT    V27.B16, V17.B16, V4.B16; \
	VBIT    V29.B16, V12.B16, V5.B16; \
	VBIT    V29.B16, V13.B16, V6.B16

// func h264DeblockLumaIntraH(p *byte, xs, alpha, beta, alpha2 int)
TEXT ·h264DeblockLumaIntraH(SB), NOSPLIT, $0-40
	MOVD   p+0(FP), R0
	MOVD   xs+8(FP), R1
	MOVD   alpha+16(FP), R2
	MOVD   beta+24(FP), R3
	MOVD   alpha2+32(FP), R4
	SUB    R1<<2, R0, R5
	VLD1.P (R5)(R1), [V0.B16]
	VLD1.P (R5)(R1), [V1.B16]
	VLD1.P (R5)(R1), [V2.B16]
	VLD1.P (R5)(R1), [V3.B16]
	VLD1.P (R5)(R1), [V4.B16]
	VLD1.P (R5)(R1), [V5.B16]
	VLD1.P (R5)(R1), [V6.B16]
	VLD1   (R5), [V7.B16]
	INTRAPARAMS
	LUMAINTRA
	ADD    R1<<1, R1, R6
	SUB    R6, R0, R5
	VST1.P [V1.B16], (R5)(R1)
	VST1.P [V2.B16], (R5)(R1)
	VST1.P [V3.B16], (R5)(R1)
	VST1.P [V4.B16], (R5)(R1)
	VST1.P [V5.B16], (R5)(R1)
	VST1   [V6.B16], (R5)
	RET

// func h264DeblockLumaIntraV(p *byte, ys, alpha, beta, alpha2 int)
TEXT ·h264DeblockLumaIntraV(SB), NOSPLIT, $0-40
	MOVD   p+0(FP), R0
	MOVD   ys+8(FP), R1
	MOVD   alpha+16(FP), R2
	MOVD   beta+24(FP), R3
	MOVD   alpha2+32(FP), R4
	SUB    $4, R0, R5
	ADD    R1<<3, R5, R6
	LOADCOLS
	TRANSPOSE8B
	INTRAPARAMS
	LUMAINTRA
	TRANSPOSE8B
	SUB    $4, R0, R5
	ADD    R1<<3, R5, R6
	VST1.P V0.D[0], (R5)(R1)
	VST1.P V0.D[1], (R6)(R1)
	VST1.P V1.D[0], (R5)(R1)
	VST1.P V1.D[1], (R6)(R1)
	VST1.P V2.D[0], (R5)(R1)
	VST1.P V2.D[1], (R6)(R1)
	VST1.P V3.D[0], (R5)(R1)
	VST1.P V3.D[1], (R6)(R1)
	VST1.P V4.D[0], (R5)(R1)
	VST1.P V4.D[1], (R6)(R1)
	VST1.P V5.D[0], (R5)(R1)
	VST1.P V5.D[1], (R6)(R1)
	VST1.P V6.D[0], (R5)(R1)
	VST1.P V6.D[1], (R6)(R1)
	VST1   V7.D[0], (R5)
	VST1   V7.D[1], (R6)
	RET

// The chroma filters work on 8 lines, p1..q1 in V0..V3's low halves.

// CHROMALOADH loads the rows p1..q1 of a horizontal edge at R0, R1 apart.
#define CHROMALOADH \
	SUB    R1<<1, R0, R5; \
	VLD1.P (R5)(R1), [V0.B8]; \
	VLD1.P (R5)(R1), [V1.B8]; \
	VLD1.P (R5)(R1), [V2.B8]; \
	VLD1   (R5), [V3.B8]

// CHROMASTOREH stores p0' and q0', in V1 and V2.
#define CHROMASTOREH \
	SUB  R1, R0, R5; \
	VST1 [V1.B8], (R5); \
	VST1 [V2.B8], (R0)

// CHROMALOADV loads the 4 samples p1..q1 of the 8 lines of a vertical
// edge at R0, R1 apart, and splits them into columns.
#define CHROMALOADV \
	SUB    $2, R0, R5; \
	VLD1.P (R5)(R1), V0.S[0]; \
	VLD1.P (R5)(R1), V0.S[1]; \
	VLD1.P (R5)(R1), V0.S[2]; \
	VLD1.P (R5)(R1), V0.S[3]; \
	VLD1.P (R5)(R1), V1.S[0]; \
	VLD1.P (R5)(R1), V1.S[1]; \
	VLD1.P (R5)(R1), V1.S[2]; \
	VLD1   (R5), V1.S[3]; \
	VUZP1  V1.B16, V0.B16, V16.B16; \
	VUZP2  V1.B16, V0.B16, V17.B16; \
	VUZP1  V16.B16, V16.B16, V0.B16; \
	VUZP2  V16.B16, V16.B16, V2.B16; \
	VUZP1  V17.B16, V17.B16, V1.B16; \
	VUZP2  V17.B16, V17.B16, V3.B16

// CHROMASTOREV stores p0' and q0', in V1 and V2, of the 8 lines.
#define CHROMASTOREV \
	VZIP1  V2.B16, V1.B16, V16.B16; \
	SUB    $1, R0, R5; \
	VST1.P V16.H[0], (R5)(R1); \
	VST1.P V16.H[1], (R5)(R1); \
	VST1.P V16.H[2], (R5)(R1); \
	VST1.P V16.H[3], (R5)(R1); \
	VST1.P V16.H[4], (R5)(R1); \
	VST1.P V16.H[5], (R5)(R1); \
	VST1.P V16.H[6], (R5)(R1); \
	VST1   V16.H[7], (R5)

// CHROMAFILTER is h264ChromaEdgeRef on p1..q1, in halfwords, with alpha
// and beta in R2 and R3 and tc0 at R4, leaving p0' and q0' in V1 and V2.
#define CHROMAFILTER \
	VUXTL   V0.B8, V4.H8; \
	VUXTL   V1.B8, V5.H8; \
	VUXTL   V2.B8, V6.H8; \
	VUXTL   V3.B8, V7.H8; \
	VDUP    R2, V24.H8; \
	VDUP    R3, V25.H8; \
	FMOVS   (R4), F26; \
	VSXTL   V26.B8, V26.H8; \
	VZIP1   V26.H8, V26.H8, V26.H8; \
	VSUB    V6.H8, V5.H8, V16.H8; \
	VABS    V16.H8, V16.H8; \
	VCMGT   V16.H8, V24.H8, V18.H8; \
	VSUB    V5.H8, V4.H8, V16.H8; \
	VABS    V16.H8, V16.H8; \
	VCMGT   V16.H8, V25.H8, V17.H8; \
	VAND    V17.B16, V18.B16, V18.B16; \
	VSUB    V6.H8, V7.H8, V16.H8; \
	VABS    V16.H8, V16.H8; \
	VCMGT   V16.H8, V25.H8, V17.H8; \
	VAND    V17.B16, V18.B16, V18.B16; \
	VSSHR   $15, V26.H8, V27.H8; \
	VBIC    V27.B16, V18.B16, V18.B16; \
	VMOVI   $255, V28.B16; \
	VSUB    V28.H8, V26.H8, V26.H8; \
	VAND    V18.B16, V26.B16, V26.B16; \
	VSUB    V5.H8, V6.H8, V16.H8; \
	VSHL    $2, V16.H8, V16.H8; \
	VSUB    V7.H8, V4.H8, V17.H8; \
	VADD    V17.H8, V16.H8, V16.H8; \
	VSRSHR  $3, V16.H8, V16.H8; \
	VSMIN   V26.H8, V16.H8, V16.H8; \
	VNEG    V26.H8, V17.H8; \
	VSMAX   V17.H8, V16.H8, V16.H8; \
	VADD    V16.H8, V5.H8, V5.H8; \
	VSUB    V16.H8, V6.H8, V6.H8; \
	VSQXTUN V5.H8, V1.B8; \
	VSQXTUN V6.H8, V2.B8

// CHROMAINTRA is h264ChromaEdgeIntraRef on p1..q1, in bytes, with alpha
// and beta in R2 and R3, leaving p0' and q0' in V1 and V2. Its
// (2p1 + p0 + q1 + 2) >> 2 is (p1 + (p0+q1)>>1 + 1) >> 1, exactly.
#define CHROMAINTRA \
	SUB     $1, R2; \
	SUB     $1, R3; \
	VDUP    R2, V24.B16; \
	VDUP    R3, V25.B16; \
	ABD(V1, V2, V16); \
	VCMHS   V16.B16, V24.B16, V18.B16; \
	ABD(V0, V1, V16); \
	VCMHS   V16.B16, V25.B16, V17.B16; \
	VAND    V17.B16, V18.B16, V18.B16; \
	ABD(V3, V2, V16); \
	VCMHS   V16.B16, V25.B16, V17.B16; \
	VAND    V17.B16, V18.B16, V18.B16; \
	VUHADD  V3.B16, V1.B16, V16.B16; \
	VURHADD V16.B16, V0.B16, V16.B16; \
	VUHADD  V0.B16, V2.B16, V17.B16; \
	VURHADD V17.B16, V3.B16, V17.B16; \
	VBIT    V18.B16, V16.B16, V1.B16; \
	VBIT    V18.B16, V17.B16, V2.B16

// func h264DeblockChromaH(p *byte, xs, alpha, beta int, tc0 *[4]int8)
TEXT ·h264DeblockChromaH(SB), NOSPLIT, $0-40
	MOVD p+0(FP), R0
	MOVD xs+8(FP), R1
	MOVD alpha+16(FP), R2
	MOVD beta+24(FP), R3
	MOVD tc0+32(FP), R4
	CHROMALOADH
	CHROMAFILTER
	CHROMASTOREH
	RET

// func h264DeblockChromaV(p *byte, ys, alpha, beta int, tc0 *[4]int8)
TEXT ·h264DeblockChromaV(SB), NOSPLIT, $0-40
	MOVD p+0(FP), R0
	MOVD ys+8(FP), R1
	MOVD alpha+16(FP), R2
	MOVD beta+24(FP), R3
	MOVD tc0+32(FP), R4
	CHROMALOADV
	CHROMAFILTER
	CHROMASTOREV
	RET

// func h264DeblockChromaIntraH(p *byte, xs, alpha, beta int)
TEXT ·h264DeblockChromaIntraH(SB), NOSPLIT, $0-32
	MOVD p+0(FP), R0
	MOVD xs+8(FP), R1
	MOVD alpha+16(FP), R2
	MOVD beta+24(FP), R3
	CHROMALOADH
	CHROMAINTRA
	CHROMASTOREH
	RET

// func h264DeblockChromaIntraV(p *byte, ys, alpha, beta int)
TEXT ·h264DeblockChromaIntraV(SB), NOSPLIT, $0-32
	MOVD p+0(FP), R0
	MOVD ys+8(FP), R1
	MOVD alpha+16(FP), R2
	MOVD beta+24(FP), R3
	CHROMALOADV
	CHROMAINTRA
	CHROMASTOREV
	RET

// TR4 transposes the 4×4 words in a..d through t0..t3.
#define TR4(a, b, c, d, t0, t1, t2, t3) \
	VTRN1 b.S4, a.S4, t0.S4; \
	VTRN2 b.S4, a.S4, t1.S4; \
	VTRN1 d.S4, c.S4, t2.S4; \
	VTRN2 d.S4, c.S4, t3.S4; \
	VZIP1 t2.D2, t0.D2, a.D2; \
	VZIP1 t3.D2, t1.D2, b.D2; \
	VZIP2 t2.D2, t0.D2, c.D2; \
	VZIP2 t3.D2, t1.D2, d.D2

// IDCT4PASS runs the 4-point transform on d0..d3 in V0..V3, a block row
// or column per lane.
#define IDCT4PASS \
	VADD  V2.S4, V0.S4, V4.S4; \
	VSUB  V2.S4, V0.S4, V5.S4; \
	VSSHR $1, V1.S4, V6.S4; \
	VSUB  V3.S4, V6.S4, V6.S4; \
	VSSHR $1, V3.S4, V7.S4; \
	VADD  V1.S4, V7.S4, V7.S4; \
	VADD  V7.S4, V4.S4, V0.S4; \
	VADD  V6.S4, V5.S4, V1.S4; \
	VSUB  V6.S4, V5.S4, V2.S4; \
	VSUB  V7.S4, V4.S4, V3.S4

// func h264IDCT4(dst *byte, stride int, c *[16]int32)
TEXT ·h264IDCT4(SB), NOSPLIT, $0-24
	MOVD     dst+0(FP), R0
	MOVD     stride+8(FP), R1
	MOVD     c+16(FP), R2
	VLD4     (R2), [V0.S4, V1.S4, V2.S4, V3.S4]
	IDCT4PASS
	TR4(V0, V1, V2, V3, V4, V5, V6, V7)
	MOVD     $32, R6
	VDUP     R6, V16.S4
	VADD     V16.S4, V0.S4, V0.S4
	IDCT4PASS
	VSSHR    $6, V0.S4, V0.S4
	VSSHR    $6, V1.S4, V1.S4
	VSSHR    $6, V2.S4, V2.S4
	VSSHR    $6, V3.S4, V3.S4
	VSQXTN   V0.S4, V16.H4
	VSQXTN2  V1.S4, V16.H8
	VSQXTN   V2.S4, V17.H4
	VSQXTN2  V3.S4, V17.H8
	MOVD     R0, R5
	VLD1.P   (R5)(R1), V18.S[0]
	VLD1.P   (R5)(R1), V18.S[1]
	VLD1.P   (R5)(R1), V18.S[2]
	VLD1     (R5), V18.S[3]
	VUXTL    V18.B8, V19.H8
	VUXTL2   V18.B16, V20.H8
	VSQADD   V19.H8, V16.H8, V16.H8
	VSQADD   V20.H8, V17.H8, V17.H8
	VSQXTUN  V16.H8, V18.B8
	VSQXTUN2 V17.H8, V18.B16
	VST1.P   V18.S[0], (R0)(R1)
	VST1.P   V18.S[1], (R0)(R1)
	VST1.P   V18.S[2], (R0)(R1)
	VST1     V18.S[3], (R0)
	RET

// IDCT8PASS is idct8Row on d0..d7, a block row or column per lane,
// leaving its outputs in t0..t7 and using d0..d4 as scratch.
#define IDCT8PASS(d0, d1, d2, d3, d4, d5, d6, d7, t0, t1, t2, t3, t4, t5, t6, t7) \
	VADD  d4.S4, d0.S4, t0.S4; \
	VSUB  d4.S4, d0.S4, t1.S4; \
	VSSHR $1, d2.S4, t2.S4; \
	VSUB  d6.S4, t2.S4, t2.S4; \
	VSSHR $1, d6.S4, t3.S4; \
	VADD  d2.S4, t3.S4, t3.S4; \
	VADD  t3.S4, t0.S4, t4.S4; \
	VSUB  t3.S4, t0.S4, t5.S4; \
	VADD  t2.S4, t1.S4, t6.S4; \
	VSUB  t2.S4, t1.S4, t7.S4; \
	VSUB  d3.S4, d5.S4, t0.S4; \
	VSSHR $1, d7.S4, d0.S4; \
	VADD  d7.S4, d0.S4, d0.S4; \
	VSUB  d0.S4, t0.S4, t0.S4; \
	VADD  d7.S4, d1.S4, t1.S4; \
	VSSHR $1, d3.S4, d0.S4; \
	VADD  d3.S4, d0.S4, d0.S4; \
	VSUB  d0.S4, t1.S4, t1.S4; \
	VSUB  d1.S4, d7.S4, t2.S4; \
	VSSHR $1, d5.S4, d0.S4; \
	VADD  d5.S4, d0.S4, d0.S4; \
	VADD  d0.S4, t2.S4, t2.S4; \
	VADD  d5.S4, d3.S4, t3.S4; \
	VSSHR $1, d1.S4, d0.S4; \
	VADD  d1.S4, d0.S4, d0.S4; \
	VADD  d0.S4, t3.S4, t3.S4; \
	VSSHR $2, t3.S4, d0.S4; \
	VADD  d0.S4, t0.S4, d0.S4; \
	VSSHR $2, t0.S4, d1.S4; \
	VSUB  d1.S4, t3.S4, d1.S4; \
	VSSHR $2, t2.S4, d2.S4; \
	VADD  d2.S4, t1.S4, d2.S4; \
	VSSHR $2, t1.S4, d3.S4; \
	VSUB  t2.S4, d3.S4, d3.S4; \
	VADD  d1.S4, t4.S4, t0.S4; \
	VADD  d3.S4, t6.S4, t1.S4; \
	VADD  d2.S4, t7.S4, t2.S4; \
	VADD  d0.S4, t5.S4, t3.S4; \
	VSUB  d2.S4, t7.S4, d4.S4; \
	VSUB  d1.S4, t4.S4, t7.S4; \
	VSUB  d0.S4, t5.S4, t4.S4; \
	VSUB  d3.S4, t6.S4, t6.S4; \
	VMOV  d4.B16, t5.B16

// IDCT8ROW adds row r, its left half in a and right half in b, to the
// 8 pixels at R0, clipping, through h and p, and moves R0 to the next row.
#define IDCT8ROW(a, b, h, p) \
	VSSHR    $6, a.S4, a.S4; \
	VSSHR    $6, b.S4, b.S4; \
	VSQXTN   a.S4, h.H4; \
	VSQXTN2  b.S4, h.H8; \
	VLD1     (R0), [p.B8]; \
	VUXTL    p.B8, p.H8; \
	VSQADD   p.H8, h.H8, h.H8; \
	VSQXTUN  h.H8, p.B8; \
	VST1.P   [p.B8], (R0)(R1)

// func h264IDCT8(dst *byte, stride int, c *[64]int32)
TEXT ·h264IDCT8(SB), NOSPLIT, $0-24
	MOVD   dst+0(FP), R0
	MOVD   stride+8(FP), R1
	MOVD   c+16(FP), R2
	VLD1.P 64(R2), [V0.S4, V1.S4, V2.S4, V3.S4]
	VLD1.P 64(R2), [V4.S4, V5.S4, V6.S4, V7.S4]
	VLD1.P 64(R2), [V8.S4, V9.S4, V10.S4, V11.S4]
	VLD1   (R2), [V12.S4, V13.S4, V14.S4, V15.S4]
	TR4(V0, V2, V4, V6, V16, V17, V18, V19)
	TR4(V1, V3, V5, V7, V16, V17, V18, V19)
	TR4(V8, V10, V12, V14, V16, V17, V18, V19)
	TR4(V9, V11, V13, V15, V16, V17, V18, V19)
	IDCT8PASS(V0, V2, V4, V6, V1, V3, V5, V7, V16, V17, V18, V19, V20, V21, V22, V23)
	IDCT8PASS(V8, V10, V12, V14, V9, V11, V13, V15, V24, V25, V26, V27, V28, V29, V30, V31)
	TR4(V16, V17, V18, V19, V0, V1, V2, V3)
	TR4(V24, V25, V26, V27, V0, V1, V2, V3)
	TR4(V20, V21, V22, V23, V0, V1, V2, V3)
	TR4(V28, V29, V30, V31, V0, V1, V2, V3)
	MOVD   $32, R6
	VDUP   R6, V0.S4
	VADD   V0.S4, V16.S4, V16.S4
	VADD   V0.S4, V20.S4, V20.S4
	IDCT8PASS(V16, V17, V18, V19, V24, V25, V26, V27, V0, V1, V2, V3, V4, V5, V6, V7)
	IDCT8PASS(V20, V21, V22, V23, V28, V29, V30, V31, V8, V9, V10, V11, V12, V13, V14, V15)
	IDCT8ROW(V0, V8, V16, V24)
	IDCT8ROW(V1, V9, V17, V25)
	IDCT8ROW(V2, V10, V18, V26)
	IDCT8ROW(V3, V11, V19, V27)
	IDCT8ROW(V4, V12, V20, V28)
	IDCT8ROW(V5, V13, V21, V29)
	IDCT8ROW(V6, V14, V22, V30)
	IDCT8ROW(V7, V15, V23, V31)
	RET

#include "textflag.h"

// The VP9 inverse DCTs of 4×4 and 8×8 blocks, in NEON on 8 halfword lanes,
// a block row or column per lane. A product pair is smull and smlal or
// smlsl, as libvpx's idct_neon.h multiplies, rounded by 14 bits and
// narrowed with saturation by sqrshrn; sums of halfwords wrap. V16..V22
// hold cospi_4, 8, 12, 16, 20, 24 and 28.

// SQRSHRN14 narrows the words of V(n) to the low halfwords of V(d),
// rounded by 14 bits; SQRSHRN214 to the high ones.
#define SQRSHRN14(n, d) WORD $(0x0F129C00 | (n)<<5 | (d))
#define SQRSHRN214(n, d) WORD $(0x4F129C00 | (n)<<5 | (d))

// MLA sets o, register number on, to a·ca + b·cb; MLS to a·ca - b·cb.
#define MLA(a, ca, b, cb, o, on) \
	VSMULL  ca.H4, a.H4, V30.S4; \
	VSMULL2 ca.H8, a.H8, V31.S4; \
	VSMLAL  cb.H4, b.H4, V30.S4; \
	VSMLAL2 cb.H8, b.H8, V31.S4; \
	SQRSHRN14(30, on); \
	SQRSHRN214(31, on)

#define MLS(a, ca, b, cb, o, on) \
	VSMULL  ca.H4, a.H4, V30.S4; \
	VSMULL2 ca.H8, a.H8, V31.S4; \
	VSMLSL  cb.H4, b.H4, V30.S4; \
	VSMLSL2 cb.H8, b.H8, V31.S4; \
	SQRSHRN14(30, on); \
	SQRSHRN214(31, on)

// MLA4 and MLS4 are MLA and MLS on the low 4 lanes.
#define MLA4(a, ca, b, cb, on) \
	VSMULL ca.H4, a.H4, V30.S4; \
	VSMLAL cb.H4, b.H4, V30.S4; \
	SQRSHRN14(30, on)

#define MLS4(a, ca, b, cb, on) \
	VSMULL ca.H4, a.H4, V30.S4; \
	VSMLSL cb.H4, b.H4, V30.S4; \
	SQRSHRN14(30, on)

// IDCT4 is idct4_c on x0..x3 in V8..V11, leaving its outputs in V0..V3.
#define IDCT4 \
	MLA4(V8, V19, V10, V19, 12); \
	MLS4(V8, V19, V10, V19, 13); \
	MLS4(V9, V21, V11, V17, 14); \
	MLA4(V9, V17, V11, V21, 15); \
	VADD V15.H4, V12.H4, V0.H4; \
	VSUB V15.H4, V12.H4, V3.H4; \
	VADD V14.H4, V13.H4, V1.H4; \
	VSUB V14.H4, V13.H4, V2.H4

// IDCT8 is idct8_c on x0..x7 in V8..V15, leaving its outputs in V0..V7.
#define IDCT8 \
	MLS(V9, V22, V15, V16, V23, 23); \
	MLA(V9, V16, V15, V22, V24, 24); \
	MLS(V13, V18, V11, V20, V9, 9); \
	MLA(V13, V20, V11, V18, V15, 15); \
	MLA(V8, V19, V12, V19, V11, 11); \
	MLS(V8, V19, V12, V19, V13, 13); \
	MLS(V10, V21, V14, V17, V8, 8); \
	MLA(V10, V17, V14, V21, V12, 12); \
	VADD V9.H8, V23.H8, V25.H8; \
	VSUB V9.H8, V23.H8, V26.H8; \
	VSUB V15.H8, V24.H8, V27.H8; \
	VADD V15.H8, V24.H8, V28.H8; \
	VADD V12.H8, V11.H8, V10.H8; \
	VADD V8.H8, V13.H8, V14.H8; \
	VSUB V8.H8, V13.H8, V29.H8; \
	VSUB V12.H8, V11.H8, V9.H8; \
	MLS(V27, V19, V26, V19, V11, 11); \
	MLA(V26, V19, V27, V19, V13, 13); \
	VADD V28.H8, V10.H8, V0.H8; \
	VSUB V28.H8, V10.H8, V7.H8; \
	VADD V13.H8, V14.H8, V1.H8; \
	VSUB V13.H8, V14.H8, V6.H8; \
	VADD V11.H8, V29.H8, V2.H8; \
	VSUB V11.H8, V29.H8, V5.H8; \
	VADD V25.H8, V9.H8, V3.H8; \
	VSUB V25.H8, V9.H8, V4.H8

// TRANSPOSE4 transposes the 4×4 halfwords of rows V0..V3 into V8..V11.
#define TRANSPOSE4 \
	VTRN1 V1.H4, V0.H4, V12.H4; \
	VTRN2 V1.H4, V0.H4, V13.H4; \
	VTRN1 V3.H4, V2.H4, V14.H4; \
	VTRN2 V3.H4, V2.H4, V15.H4; \
	VTRN1 V14.S2, V12.S2, V8.S2; \
	VTRN2 V14.S2, V12.S2, V10.S2; \
	VTRN1 V15.S2, V13.S2, V9.S2; \
	VTRN2 V15.S2, V13.S2, V11.S2

// TRANSPOSE8 transposes the 8×8 halfwords of rows V0..V7 into V8..V15.
#define TRANSPOSE8 \
	VTRN1 V1.H8, V0.H8, V8.H8; \
	VTRN2 V1.H8, V0.H8, V9.H8; \
	VTRN1 V3.H8, V2.H8, V10.H8; \
	VTRN2 V3.H8, V2.H8, V11.H8; \
	VTRN1 V5.H8, V4.H8, V12.H8; \
	VTRN2 V5.H8, V4.H8, V13.H8; \
	VTRN1 V7.H8, V6.H8, V14.H8; \
	VTRN2 V7.H8, V6.H8, V15.H8; \
	VTRN1 V10.S4, V8.S4, V0.S4; \
	VTRN2 V10.S4, V8.S4, V2.S4; \
	VTRN1 V11.S4, V9.S4, V1.S4; \
	VTRN2 V11.S4, V9.S4, V3.S4; \
	VTRN1 V14.S4, V12.S4, V4.S4; \
	VTRN2 V14.S4, V12.S4, V6.S4; \
	VTRN1 V15.S4, V13.S4, V5.S4; \
	VTRN2 V15.S4, V13.S4, V7.S4; \
	VZIP1 V4.D2, V0.D2, V8.D2; \
	VZIP2 V4.D2, V0.D2, V12.D2; \
	VZIP1 V5.D2, V1.D2, V9.D2; \
	VZIP2 V5.D2, V1.D2, V13.D2; \
	VZIP1 V6.D2, V2.D2, V10.D2; \
	VZIP2 V6.D2, V2.D2, V14.D2; \
	VZIP1 V7.D2, V3.D2, V11.D2; \
	VZIP2 V7.D2, V3.D2, V15.D2

// CONSTS puts the cosines in V16..V22.
#define CONSTS \
	MOVD $16069, R3; \
	VDUP R3, V16.H8; \
	MOVD $15137, R3; \
	VDUP R3, V17.H8; \
	MOVD $13623, R3; \
	VDUP R3, V18.H8; \
	MOVD $11585, R3; \
	VDUP R3, V19.H8; \
	MOVD $9102, R3; \
	VDUP R3, V20.H8; \
	MOVD $6270, R3; \
	VDUP R3, V21.H8; \
	MOVD $3196, R3; \
	VDUP R3, V22.H8

// LOAD8 loads rows a and b of 8 coefficients, saturated to halfwords.
#define LOAD8(a, b) \
	VLD1.P  64(R2), [V24.S4, V25.S4, V26.S4, V27.S4]; \
	VSQXTN  V24.S4, a.H4; \
	VSQXTN2 V25.S4, a.H8; \
	VSQXTN  V26.S4, b.H4; \
	VSQXTN2 V27.S4, b.H8

// PUT8 adds the halfwords of r, rounded by 5 bits, to the next row at R0.
#define PUT8(r) \
	VSRSHR  $5, r.H8, r.H8; \
	VLD1    (R0), [V24.B8]; \
	VUADDW  V24.B8, r.H8, r.H8; \
	VSQXTUN r.H8, V24.B8; \
	VST1    [V24.B8], (R0); \
	ADD     R1, R0

// PUT4 is PUT8 for 4 samples rounded by 4 bits.
#define PUT4(r) \
	VSRSHR  $4, r.H8, r.H8; \
	FMOVS   (R0), F24; \
	VUADDW  V24.B8, r.H8, r.H8; \
	VSQXTUN r.H8, V24.B8; \
	FMOVS   F24, (R0); \
	ADD     R1, R0

// func vp9Idct4(dst *byte, stride int, coef *int32)
TEXT ·vp9Idct4(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD coef+16(FP), R2
	CONSTS
	VLD1    (R2), [V24.S4, V25.S4, V26.S4, V27.S4]
	VSQXTN  V24.S4, V0.H4
	VSQXTN  V25.S4, V1.H4
	VSQXTN  V26.S4, V2.H4
	VSQXTN  V27.S4, V3.H4
	TRANSPOSE4
	IDCT4
	TRANSPOSE4
	IDCT4
	PUT4(V0)
	PUT4(V1)
	PUT4(V2)
	PUT4(V3)
	RET

// func vp9Idct8(dst *byte, stride int, coef *int32)
TEXT ·vp9Idct8(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD coef+16(FP), R2
	CONSTS
	LOAD8(V0, V1)
	LOAD8(V2, V3)
	LOAD8(V4, V5)
	LOAD8(V6, V7)
	TRANSPOSE8
	IDCT8
	TRANSPOSE8
	IDCT8
	PUT8(V0)
	PUT8(V1)
	PUT8(V2)
	PUT8(V3)
	PUT8(V4)
	PUT8(V5)
	PUT8(V6)
	PUT8(V7)
	RET

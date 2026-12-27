#include "textflag.h"

// The VP9 inverse DCT kernels on 16-bit samples, in NEON, on 32-bit
// coefficients four lanes at a time: smull and smlal multiply into 64
// bits, which rshrn rounds by 14 bits and cuts to 32, as
// highbd_dct_const_round_shift and the int32 casts do, and the sums wrap.
// V16..V22 hold cospi 4, 8, 12, 16, 20, 24 and 28, V29 the largest
// sample.

// RSHRN14 sets the low half of V(d) to the words of V(n) rounded by 14
// bits; RSHRN214 the high half.
#define RSHRN14(n, d) WORD $(0x0F328C00 | (n)<<5 | (d))
#define RSHRN214(n, d) WORD $(0x4F328C00 | (n)<<5 | (d))

// MLA sets V(on) to a·ca + b·cb rounded by 14 bits, through V30 and V31;
// MLS to a·ca - b·cb.
#define MLA(a, ca, b, cb, on) \
	VSMULL  ca.S2, a.S2, V30.D2; \
	VSMLAL  cb.S2, b.S2, V30.D2; \
	VSMULL2 ca.S4, a.S4, V31.D2; \
	VSMLAL2 cb.S4, b.S4, V31.D2; \
	RSHRN14(30, on); \
	RSHRN214(31, on)

#define MLS(a, ca, b, cb, on) \
	VSMULL  ca.S2, a.S2, V30.D2; \
	VSMLSL  cb.S2, b.S2, V30.D2; \
	VSMULL2 ca.S4, a.S4, V31.D2; \
	VSMLSL2 cb.S4, b.S4, V31.D2; \
	RSHRN14(30, on); \
	RSHRN214(31, on)

// IDCT4 is vpx_highbd_idct4_c on x0..x3 in place, through V23..V26.
#define IDCT4(x0, x1, x2, x3) \
	MLA(x0, V19, x2, V19, 23); \
	MLS(x0, V19, x2, V19, 24); \
	MLS(x1, V21, x3, V17, 25); \
	MLA(x1, V17, x3, V21, 26); \
	VADD V26.S4, V23.S4, x0.S4; \
	VADD V25.S4, V24.S4, x1.S4; \
	VSUB V25.S4, V24.S4, x2.S4; \
	VSUB V26.S4, V23.S4, x3.S4

// IDCT8 is vpx_highbd_idct8_c on x0..x7 in place, through V23..V28; n1,
// n3, n5 and n7 are the numbers of x1, x3, x5 and x7.
#define IDCT8(x0, x1, x2, x3, x4, x5, x6, x7, n1, n3, n5, n7) \
	MLS(x1, V22, x7, V16, 23); \
	MLA(x1, V16, x7, V22, 24); \
	MLS(x5, V18, x3, V20, 25); \
	MLA(x5, V20, x3, V18, 26); \
	MLA(x0, V19, x4, V19, n1); \
	MLS(x0, V19, x4, V19, n7); \
	MLS(x2, V21, x6, V17, n3); \
	MLA(x2, V17, x6, V21, n5); \
	VADD V25.S4, V23.S4, x0.S4; \
	VSUB V25.S4, V23.S4, x2.S4; \
	VSUB V26.S4, V24.S4, x4.S4; \
	VADD V26.S4, V24.S4, x6.S4; \
	VADD x5.S4, x1.S4, V23.S4; \
	VADD x3.S4, x7.S4, V24.S4; \
	VSUB x3.S4, x7.S4, V25.S4; \
	VSUB x5.S4, x1.S4, V26.S4; \
	MLS(x4, V19, x2, V19, 27); \
	MLA(x2, V19, x4, V19, 28); \
	VADD x0.S4, V26.S4, x3.S4; \
	VSUB x0.S4, V26.S4, x4.S4; \
	VADD x6.S4, V23.S4, x0.S4; \
	VSUB x6.S4, V23.S4, x7.S4; \
	VADD V28.S4, V24.S4, x1.S4; \
	VSUB V28.S4, V24.S4, x6.S4; \
	VADD V27.S4, V25.S4, x2.S4; \
	VSUB V27.S4, V25.S4, x5.S4

// TRANSPOSE transposes the 4×4 words of r0..r3 in place, through
// V23..V26.
#define TRANSPOSE(r0, r1, r2, r3) \
	VTRN1 r1.S4, r0.S4, V23.S4; \
	VTRN2 r1.S4, r0.S4, V24.S4; \
	VTRN1 r3.S4, r2.S4, V25.S4; \
	VTRN2 r3.S4, r2.S4, V26.S4; \
	VZIP1 V25.D2, V23.D2, r0.D2; \
	VZIP2 V25.D2, V23.D2, r2.D2; \
	VZIP1 V26.D2, V24.D2, r1.D2; \
	VZIP2 V26.D2, V24.D2, r3.D2

// PUT adds x, rounded by s bits, to the 4 samples at R5, clamped to
// them, and steps R5 a row on.
#define PUT(x, f, s) \
	FMOVD   (R5), F27; \
	VSRSHR  $s, x.S4, x.S4; \
	VUADDW  V27.H4, x.S4, x.S4; \
	VSQXTUN x.S4, x.H4; \
	VUMIN   V29.H8, x.H8, x.H8; \
	FMOVD   f, (R5); \
	ADD     R1, R5

#define CONSTS \
	MOVD $16069, R4; \
	VDUP R4, V16.S4; \
	MOVD $15137, R4; \
	VDUP R4, V17.S4; \
	MOVD $13623, R4; \
	VDUP R4, V18.S4; \
	MOVD $11585, R4; \
	VDUP R4, V19.S4; \
	MOVD $9102, R4; \
	VDUP R4, V20.S4; \
	MOVD $6270, R4; \
	VDUP R4, V21.S4; \
	MOVD $3196, R4; \
	VDUP R4, V22.S4; \
	VDUP R3, V29.H8

// func vp9IdctHi4(dst *uint16, stride int, coef *int32, top int)
TEXT ·vp9IdctHi4(SB), NOSPLIT, $0-32
	MOVD dst+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD coef+16(FP), R2
	MOVD top+24(FP), R3
	LSL  $1, R1
	CONSTS
	VLD1 (R2), [V0.S4, V1.S4, V2.S4, V3.S4]
	TRANSPOSE(V0, V1, V2, V3)
	IDCT4(V0, V1, V2, V3)
	TRANSPOSE(V0, V1, V2, V3)
	IDCT4(V0, V1, V2, V3)
	MOVD R0, R5
	PUT(V0, F0, 4)
	PUT(V1, F1, 4)
	PUT(V2, F2, 4)
	PUT(V3, F3, 4)
	RET

// func vp9IdctHi8(dst *uint16, stride int, coef *int32, top int)
//
// The rows go in two halves of four, rows 0..3 in V0..V7 and 4..7 in
// V8..V15, the low half of each row in the even register; the columns
// then go in two halves too.
TEXT ·vp9IdctHi8(SB), NOSPLIT, $0-32
	MOVD   dst+0(FP), R0
	MOVD   stride+8(FP), R1
	MOVD   coef+16(FP), R2
	MOVD   top+24(FP), R3
	LSL    $1, R1
	CONSTS
	VLD1.P 64(R2), [V0.S4, V1.S4, V2.S4, V3.S4]
	VLD1.P 64(R2), [V4.S4, V5.S4, V6.S4, V7.S4]
	VLD1.P 64(R2), [V8.S4, V9.S4, V10.S4, V11.S4]
	VLD1   (R2), [V12.S4, V13.S4, V14.S4, V15.S4]
	TRANSPOSE(V0, V2, V4, V6)
	TRANSPOSE(V1, V3, V5, V7)
	IDCT8(V0, V2, V4, V6, V1, V3, V5, V7, 2, 6, 3, 7)
	TRANSPOSE(V8, V10, V12, V14)
	TRANSPOSE(V9, V11, V13, V15)
	IDCT8(V8, V10, V12, V14, V9, V11, V13, V15, 10, 14, 11, 15)
	TRANSPOSE(V0, V2, V4, V6)
	TRANSPOSE(V8, V10, V12, V14)
	IDCT8(V0, V2, V4, V6, V8, V10, V12, V14, 2, 6, 10, 14)
	MOVD   R0, R5
	PUT(V0, F0, 5)
	PUT(V2, F2, 5)
	PUT(V4, F4, 5)
	PUT(V6, F6, 5)
	PUT(V8, F8, 5)
	PUT(V10, F10, 5)
	PUT(V12, F12, 5)
	PUT(V14, F14, 5)
	TRANSPOSE(V1, V3, V5, V7)
	TRANSPOSE(V9, V11, V13, V15)
	IDCT8(V1, V3, V5, V7, V9, V11, V13, V15, 3, 7, 11, 15)
	ADD    $8, R0, R5
	PUT(V1, F1, 5)
	PUT(V3, F3, 5)
	PUT(V5, F5, 5)
	PUT(V7, F7, 5)
	PUT(V9, F9, 5)
	PUT(V11, F11, 5)
	PUT(V13, F13, 5)
	PUT(V15, F15, 5)
	RET

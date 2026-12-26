#include "textflag.h"

// Image decoding kernels, NEON. Each computes exactly what its SSE2
// counterpart and pure-Go reference do.

// func unfilterUp16(row, prev *byte, n int)
TEXT ·unfilterUp16(SB), NOSPLIT, $0-24
	MOVD row+0(FP), R0
	MOVD prev+8(FP), R1
	MOVD n+16(FP), R2

up_loop:
	CBZ    R2, up_done
	VLD1   (R0), [V0.B16]
	VLD1.P 16(R1), [V1.B16]
	VADD   V1.B16, V0.B16, V0.B16
	VST1.P [V0.B16], 16(R0)
	SUB    $16, R2
	B      up_loop

up_done:
	RET

// One pixel of 3, 4, 6 or 8 bytes is loaded with a 4- or 8-byte load (the
// extra lanes are don't-cares) and stored exactly, at R0.
#define LOAD4(addr, F) FMOVS addr, F
#define LOAD8(addr, F) FMOVD addr, F
#define STORE3(V, F) VMOV V.H[0], R4; MOVH R4, (R0); VMOV V.B[2], R4; MOVB R4, 2(R0)
#define STORE4(V, F) FMOVS F, (R0)
#define STORE6(V, F) FMOVS F, (R0); VMOV V.H[2], R4; MOVH R4, 4(R0)
#define STORE8(V, F) FMOVD F, (R0)

#define SUB1(LOAD, STORE, BPP) \
	LOAD((R0), F0); \
	VADD  V1.B8, V0.B8, V0.B8; \
	STORE(V0, F0); \
	VORR  V0.B16, V0.B16, V1.B16; \
	ADD   $BPP, R0

// func unfilterSub1(row *byte, n, bpp int)
TEXT ·unfilterSub1(SB), NOSPLIT, $0-24
	MOVD row+0(FP), R0
	MOVD n+8(FP), R2
	MOVD bpp+16(FP), R3
	SUB  R3, R0, R5
	CMP  $4, R3
	BHI  sub_wide
	LOAD4((R5), F1)
	CMP  $3, R3
	BEQ  sub3

sub4:
	SUB1(LOAD4, STORE4, 4)
	SUBS $1, R2
	BNE  sub4
	RET

sub3:
	SUB1(LOAD4, STORE3, 3)
	SUBS $1, R2
	BNE  sub3
	RET

sub_wide:
	LOAD8((R5), F1)
	CMP  $6, R3
	BEQ  sub6

sub8:
	SUB1(LOAD8, STORE8, 8)
	SUBS $1, R2
	BNE  sub8
	RET

sub6:
	SUB1(LOAD8, STORE6, 6)
	SUBS $1, R2
	BNE  sub6
	RET

// Average: cur + floor((a + b) / 2), a in V1, prev row at R1.
#define AVG1(LOAD, STORE, BPP) \
	LOAD((R0), F0); \
	LOAD((R1), F2); \
	VUHADD V2.B8, V1.B8, V4.B8; \
	VADD  V4.B8, V0.B8, V0.B8; \
	STORE(V0, F0); \
	VORR  V0.B16, V0.B16, V1.B16; \
	ADD   $BPP, R0; \
	ADD   $BPP, R1

// func unfilterAvg1(row, prev *byte, n, bpp int)
TEXT ·unfilterAvg1(SB), NOSPLIT, $0-32
	MOVD row+0(FP), R0
	MOVD prev+8(FP), R1
	MOVD n+16(FP), R2
	MOVD bpp+24(FP), R3
	SUB  R3, R0, R5
	CMP  $4, R3
	BHI  avg_wide
	LOAD4((R5), F1)
	CMP  $3, R3
	BEQ  avg3

avg4:
	AVG1(LOAD4, STORE4, 4)
	SUBS $1, R2
	BNE  avg4
	RET

avg3:
	AVG1(LOAD4, STORE3, 3)
	SUBS $1, R2
	BNE  avg3
	RET

avg_wide:
	LOAD8((R5), F1)
	CMP  $6, R3
	BEQ  avg6

avg8:
	AVG1(LOAD8, STORE8, 8)
	SUBS $1, R2
	BNE  avg8
	RET

avg6:
	AVG1(LOAD8, STORE6, 6)
	SUBS $1, R2
	BNE  avg6
	RET

// Paeth in 16-bit lanes: V1 = a (left), V3 = c (upper left), V2 = b (up).
#define PAETH1(LOAD, STORE, BPP) \
	LOAD((R1), F2); \
	VUXTL V2.B8, V2.H8; \
	LOAD((R0), F0); \
	VSUB  V3.H8, V2.H8, V4.H8; \
	VSUB  V3.H8, V1.H8, V5.H8; \
	VADD  V5.H8, V4.H8, V6.H8; \
	VABS  V4.H8, V4.H8; \
	VABS  V5.H8, V5.H8; \
	VABS  V6.H8, V6.H8; \
	VCMGT V5.H8, V4.H8, V8.H8; \
	VCMGT V6.H8, V4.H8, V9.H8; \
	VORR  V9.B16, V8.B16, V8.B16; \
	VCMGT V6.H8, V5.H8, V9.H8; \
	VBSL  V2.B16, V3.B16, V9.B16; \
	VBSL  V1.B16, V9.B16, V8.B16; \
	VXTN  V8.H8, V8.B8; \
	VADD  V8.B8, V0.B8, V0.B8; \
	STORE(V0, F0); \
	VUXTL V0.B8, V1.H8; \
	VORR  V2.B16, V2.B16, V3.B16; \
	ADD   $BPP, R0; \
	ADD   $BPP, R1

// func unfilterPaeth1(row, prev *byte, n, bpp int)
TEXT ·unfilterPaeth1(SB), NOSPLIT, $0-32
	MOVD row+0(FP), R0
	MOVD prev+8(FP), R1
	MOVD n+16(FP), R2
	MOVD bpp+24(FP), R3
	SUB  R3, R0, R5
	SUB  R3, R1, R6
	CMP  $4, R3
	BHI  paeth_wide
	LOAD4((R5), F1)
	LOAD4((R6), F3)
	VUXTL V1.B8, V1.H8
	VUXTL V3.B8, V3.H8
	CMP  $3, R3
	BEQ  paeth3

paeth4:
	PAETH1(LOAD4, STORE4, 4)
	SUBS $1, R2
	BNE  paeth4
	RET

paeth3:
	PAETH1(LOAD4, STORE3, 3)
	SUBS $1, R2
	BNE  paeth3
	RET

paeth_wide:
	LOAD8((R5), F1)
	LOAD8((R6), F3)
	VUXTL V1.B8, V1.H8
	VUXTL V3.B8, V3.H8
	CMP  $6, R3
	BEQ  paeth6

paeth8:
	PAETH1(LOAD8, STORE8, 8)
	SUBS $1, R2
	BNE  paeth8
	RET

paeth6:
	PAETH1(LOAD8, STORE6, 6)
	SUBS $1, R2
	BNE  paeth6
	RET

// PREMUL scales channel V by alpha V3: round(c*a/255).
#define PREMUL(V) \
	VUMULL V3.B8, V.B8, V4.H8; \
	VADD   V7.H8, V4.H8, V4.H8; \
	VUSRA  $8, V4.H8, V4.H8; \
	VSHRN  $8, V4.H8, V.B8

// func premul8(px *byte, n int)
TEXT ·premul8(SB), NOSPLIT, $0-16
	MOVD px+0(FP), R0
	MOVD n+8(FP), R2
	MOVW $128, R3
	VDUP R3, V7.H8

premul_loop:
	CBZ    R2, premul_done
	VLD4   (R0), [V0.B8, V1.B8, V2.B8, V3.B8]
	PREMUL(V0)
	PREMUL(V1)
	PREMUL(V2)
	VST4.P [V0.B8, V1.B8, V2.B8, V3.B8], 32(R0)
	SUB    $8, R2
	B      premul_loop

premul_done:
	RET

// func upH2(dst, src *byte, n int)
TEXT ·upH2(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD n+16(FP), R2
	MOVW $1, R3
	VDUP R3, V6.H8
	MOVW $2, R3
	VDUP R3, V7.H8
	MOVW $3, R3
	VDUP R3, V5.B16

h2_loop:
	CBZ    R2, h2_done
	SUB    $1, R1, R3
	VLD1   (R3), [V1.B16]       // left
	ADD    $1, R1, R3
	VLD1   (R3), [V2.B16]       // right
	VLD1.P 16(R1), [V0.B16]
	VUMULL V5.B8, V0.B8, V3.H8  // 3s, low
	VUADDW V1.B8, V3.H8, V4.H8
	VADD   V6.H8, V4.H8, V4.H8
	VSHRN  $2, V4.H8, V10.B8
	VUADDW V2.B8, V3.H8, V4.H8
	VADD   V7.H8, V4.H8, V4.H8
	VSHRN  $2, V4.H8, V11.B8
	VUMULL2 V5.B16, V0.B16, V3.H8
	VUADDW2 V1.B16, V3.H8, V4.H8
	VADD   V6.H8, V4.H8, V4.H8
	VSHRN2 $2, V4.H8, V10.B16
	VUADDW2 V2.B16, V3.H8, V4.H8
	VADD   V7.H8, V4.H8, V4.H8
	VSHRN2 $2, V4.H8, V11.B16
	VST2.P [V10.B16, V11.B16], 32(R0)
	SUB    $16, R2
	B      h2_loop

h2_done:
	RET

// func upV2(dst, near, far *byte, n, bias int)
TEXT ·upV2(SB), NOSPLIT, $0-40
	MOVD dst+0(FP), R0
	MOVD near+8(FP), R1
	MOVD far+16(FP), R2
	MOVD n+24(FP), R3
	MOVD bias+32(FP), R4
	VDUP R4, V6.H8
	MOVW $3, R4
	VDUP R4, V5.B16

v2_loop:
	CBZ    R3, v2_done
	VLD1.P 16(R1), [V0.B16]
	VLD1.P 16(R2), [V1.B16]
	VUMULL V5.B8, V0.B8, V3.H8
	VUADDW V1.B8, V3.H8, V3.H8
	VADD   V6.H8, V3.H8, V3.H8
	VSHRN  $2, V3.H8, V10.B8
	VUMULL2 V5.B16, V0.B16, V3.H8
	VUADDW2 V1.B16, V3.H8, V3.H8
	VADD   V6.H8, V3.H8, V3.H8
	VSHRN2 $2, V3.H8, V10.B16
	VST1.P [V10.B16], 16(R0)
	SUB    $16, R3
	B      v2_loop

v2_done:
	RET

// func upH2V2(dst, near, far *byte, n int)
TEXT ·upH2V2(SB), NOSPLIT, $0-32
	MOVD dst+0(FP), R0
	MOVD near+8(FP), R1
	MOVD far+16(FP), R2
	MOVD n+24(FP), R3
	MOVW $8, R4
	VDUP R4, V6.H8
	MOVW $7, R4
	VDUP R4, V7.H8
	MOVW $3, R4
	VDUP R4, V20.B16

h2v2_loop:
	CBZ    R3, h2v2_done
	SUB    $1, R1, R4
	VLD1   (R4), [V0.B16]       // near, left
	ADD    $1, R1, R4
	VLD1   (R4), [V2.B16]       // near, right
	VLD1.P 16(R1), [V1.B16]
	SUB    $1, R2, R4
	VLD1   (R4), [V3.B16]
	ADD    $1, R2, R4
	VLD1   (R4), [V5.B16]
	VLD1.P 16(R2), [V4.B16]
	VUMULL V20.B8, V0.B8, V12.H8
	VUADDW V3.B8, V12.H8, V12.H8   // left column sums
	VUMULL V20.B8, V1.B8, V13.H8
	VUADDW V4.B8, V13.H8, V13.H8   // column sums
	VUMULL V20.B8, V2.B8, V14.H8
	VUADDW V5.B8, V14.H8, V14.H8   // right column sums
	VSHL   $1, V13.H8, V15.H8
	VADD   V13.H8, V15.H8, V15.H8  // 3c
	VADD   V15.H8, V12.H8, V12.H8
	VADD   V6.H8, V12.H8, V12.H8
	VSHRN  $4, V12.H8, V10.B8
	VADD   V15.H8, V14.H8, V14.H8
	VADD   V7.H8, V14.H8, V14.H8
	VSHRN  $4, V14.H8, V11.B8
	VUMULL2 V20.B16, V0.B16, V12.H8
	VUADDW2 V3.B16, V12.H8, V12.H8
	VUMULL2 V20.B16, V1.B16, V13.H8
	VUADDW2 V4.B16, V13.H8, V13.H8
	VUMULL2 V20.B16, V2.B16, V14.H8
	VUADDW2 V5.B16, V14.H8, V14.H8
	VSHL   $1, V13.H8, V15.H8
	VADD   V13.H8, V15.H8, V15.H8
	VADD   V15.H8, V12.H8, V12.H8
	VADD   V6.H8, V12.H8, V12.H8
	VSHRN2 $4, V12.H8, V10.B16
	VADD   V15.H8, V14.H8, V14.H8
	VADD   V7.H8, V14.H8, V14.H8
	VSHRN2 $4, V14.H8, V11.B16
	VST2.P [V10.B16, V11.B16], 32(R0)
	SUB    $16, R3
	B      h2v2_loop

h2v2_done:
	RET

// func ycc8(dst, y, cb, cr *byte, n int)
TEXT ·ycc8(SB), NOSPLIT, $0-40
	MOVD dst+0(FP), R0
	MOVD y+8(FP), R1
	MOVD cb+16(FP), R2
	MOVD cr+24(FP), R3
	MOVD n+32(FP), R4
	MOVW $128, R5
	VDUP R5, V20.H8
	MOVW $26345, R5
	VDUP R5, V21.H8
	MOVW $-22554, R5
	VDUP R5, V22.H8
	MOVW $18734, R5
	VDUP R5, V23.H8
	MOVW $-14942, R5
	VDUP R5, V24.H8
	VMOVI $255, V7.B8

ycc_loop:
	CBZ    R4, ycc_done
	VLD1.P 8(R1), [V0.B8]
	VLD1.P 8(R2), [V1.B8]
	VLD1.P 8(R3), [V2.B8]
	VUXTL  V0.B8, V0.H8
	VUXTL  V1.B8, V1.H8
	VSUB   V20.H8, V1.H8, V1.H8    // cb - 128
	VUXTL  V2.B8, V2.H8
	VSUB   V20.H8, V2.H8, V2.H8    // cr - 128

	VSMULL  V21.H4, V2.H4, V8.S4
	VSMULL2 V21.H8, V2.H8, V9.S4
	VSRSHR  $16, V8.S4, V8.S4
	VSRSHR  $16, V9.S4, V9.S4
	VXTN    V8.S4, V8.H4
	VXTN2   V9.S4, V8.H8
	VADD    V2.H8, V8.H8, V8.H8
	VADD    V0.H8, V8.H8, V8.H8
	VSQXTUN V8.H8, V4.B8           // R

	VSMULL  V22.H4, V1.H4, V8.S4
	VSMLAL  V23.H4, V2.H4, V8.S4
	VSMULL2 V22.H8, V1.H8, V9.S4
	VSMLAL2 V23.H8, V2.H8, V9.S4
	VSRSHR  $16, V8.S4, V8.S4
	VSRSHR  $16, V9.S4, V9.S4
	VXTN    V8.S4, V8.H4
	VXTN2   V9.S4, V8.H8
	VSUB    V2.H8, V8.H8, V8.H8
	VADD    V0.H8, V8.H8, V8.H8
	VSQXTUN V8.H8, V5.B8           // G

	VSMULL  V24.H4, V1.H4, V8.S4
	VSMULL2 V24.H8, V1.H8, V9.S4
	VSRSHR  $16, V8.S4, V8.S4
	VSRSHR  $16, V9.S4, V9.S4
	VXTN    V8.S4, V8.H4
	VXTN2   V9.S4, V8.H8
	VADD    V1.H8, V8.H8, V8.H8
	VADD    V1.H8, V8.H8, V8.H8
	VADD    V0.H8, V8.H8, V8.H8
	VSQXTUN V8.H8, V6.B8           // B

	VST4.P [V4.B8, V5.B8, V6.B8, V7.B8], 32(R0)
	SUB    $8, R4
	B      ycc_loop

ycc_done:
	RET

// The islow IDCT. V0-V7 hold the eight input rows (16-bit lanes), V8 and V9
// the odd-part sums r7+r3 and r5+r1 (V8 then the rounding), V18-V31 the
// constants; V10-V17 are the 32-bit temporaries.

// Each output pair comes from x ± y as y = x - y, x = 2x - y.
#define BUTTERFLY(X, Y) \
	VSUB Y.S4, X.S4, Y.S4; \
	VADD X.S4, X.S4, X.S4; \
	VSUB Y.S4, X.S4, X.S4

#define NARROW(SH, V, F, OFF) \
	VSSHR  $SH, V.S4, V.S4; \
	VSQXTN V.S4, V.H4; \
	FMOVD  F, OFF(R9)

// The rounding is added with a wrapping add, as SSE2 and the reference do
// (a rounding shift would not wrap); V8 is free once the odd part is done.
#define OUTPUTS(SH, OFF) \
	MOVW  $(1<<(SH-1)), R10; \
	VDUP  R10, V8.S4; \
	VADD  V8.S4, V12.S4, V12.S4; \
	VADD  V8.S4, V13.S4, V13.S4; \
	BUTTERFLY(V12, V10); \
	BUTTERFLY(V13, V11); \
	BUTTERFLY(V12, V15); \
	BUTTERFLY(V13, V17); \
	BUTTERFLY(V11, V16); \
	BUTTERFLY(V10, V14); \
	NARROW(SH, V12, F12, 0+OFF); \
	NARROW(SH, V13, F13, 16+OFF); \
	NARROW(SH, V11, F11, 32+OFF); \
	NARROW(SH, V10, F10, 48+OFF); \
	NARROW(SH, V14, F14, 64+OFF); \
	NARROW(SH, V16, F16, 80+OFF); \
	NARROW(SH, V17, F17, 96+OFF); \
	NARROW(SH, V15, F15, 112+OFF)

// HALFLO and HALFHI run one 1-D pass over the low or high four lanes and
// store eight rows of four words at R9+0 or R9+8. V10-V13 get tmp3, tmp2,
// tmp0 and tmp1, which the first two BUTTERFLYs of OUTPUTS turn into t13,
// t12, t10 and t11; V14-V17 get o0, o3, o1 and o2.
#define HALFLO(SH) \
	VSMULL V18.H4, V2.H4, V10.S4; \
	VSMLAL V19.H4, V6.H4, V10.S4; \
	VSMULL V19.H4, V2.H4, V11.S4; \
	VSMLAL V20.H4, V6.H4, V11.S4; \
	VSMULL V21.H4, V0.H4, V12.S4; \
	VSMLAL V21.H4, V4.H4, V12.S4; \
	VSMULL V21.H4, V0.H4, V13.S4; \
	VSMLAL V22.H4, V4.H4, V13.S4; \
	VSMULL V26.H4, V7.H4, V14.S4; \
	VSMLAL V27.H4, V1.H4, V14.S4; \
	VSMLAL V23.H4, V8.H4, V14.S4; \
	VSMLAL V24.H4, V9.H4, V14.S4; \
	VSMULL V27.H4, V7.H4, V15.S4; \
	VSMLAL V28.H4, V1.H4, V15.S4; \
	VSMLAL V24.H4, V8.H4, V15.S4; \
	VSMLAL V25.H4, V9.H4, V15.S4; \
	VSMULL V29.H4, V5.H4, V16.S4; \
	VSMLAL V30.H4, V3.H4, V16.S4; \
	VSMLAL V24.H4, V8.H4, V16.S4; \
	VSMLAL V25.H4, V9.H4, V16.S4; \
	VSMULL V30.H4, V5.H4, V17.S4; \
	VSMLAL V31.H4, V3.H4, V17.S4; \
	VSMLAL V23.H4, V8.H4, V17.S4; \
	VSMLAL V24.H4, V9.H4, V17.S4; \
	OUTPUTS(SH, 0)

#define HALFHI(SH) \
	VSMULL2 V18.H8, V2.H8, V10.S4; \
	VSMLAL2 V19.H8, V6.H8, V10.S4; \
	VSMULL2 V19.H8, V2.H8, V11.S4; \
	VSMLAL2 V20.H8, V6.H8, V11.S4; \
	VSMULL2 V21.H8, V0.H8, V12.S4; \
	VSMLAL2 V21.H8, V4.H8, V12.S4; \
	VSMULL2 V21.H8, V0.H8, V13.S4; \
	VSMLAL2 V22.H8, V4.H8, V13.S4; \
	VSMULL2 V26.H8, V7.H8, V14.S4; \
	VSMLAL2 V27.H8, V1.H8, V14.S4; \
	VSMLAL2 V23.H8, V8.H8, V14.S4; \
	VSMLAL2 V24.H8, V9.H8, V14.S4; \
	VSMULL2 V27.H8, V7.H8, V15.S4; \
	VSMLAL2 V28.H8, V1.H8, V15.S4; \
	VSMLAL2 V24.H8, V8.H8, V15.S4; \
	VSMLAL2 V25.H8, V9.H8, V15.S4; \
	VSMULL2 V29.H8, V5.H8, V16.S4; \
	VSMLAL2 V30.H8, V3.H8, V16.S4; \
	VSMLAL2 V24.H8, V8.H8, V16.S4; \
	VSMLAL2 V25.H8, V9.H8, V16.S4; \
	VSMULL2 V30.H8, V5.H8, V17.S4; \
	VSMLAL2 V31.H8, V3.H8, V17.S4; \
	VSMLAL2 V23.H8, V8.H8, V17.S4; \
	VSMLAL2 V24.H8, V9.H8, V17.S4; \
	OUTPUTS(SH, 8)

#define ODDSUMS \
	VADD V3.H8, V7.H8, V8.H8; \
	VADD V1.H8, V5.H8, V9.H8

// LOADWS loads the eight rows at R9 into V0-V7.
#define LOADWS \
	VLD1 (R9), [V0.H8, V1.H8, V2.H8, V3.H8]; \
	ADD  $64, R9, R10; \
	VLD1 (R10), [V4.H8, V5.H8, V6.H8, V7.H8]

// TRANSPOSE transposes the 8x8 words in V0-V7 in place, through V8-V15.
#define TRANSPOSE \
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
	VTRN1 V4.D2, V0.D2, V8.D2; \
	VTRN2 V4.D2, V0.D2, V12.D2; \
	VTRN1 V5.D2, V1.D2, V9.D2; \
	VTRN2 V5.D2, V1.D2, V13.D2; \
	VTRN1 V6.D2, V2.D2, V10.D2; \
	VTRN2 V6.D2, V2.D2, V14.D2; \
	VTRN1 V7.D2, V3.D2, V11.D2; \
	VTRN2 V7.D2, V3.D2, V15.D2; \
	VORR  V8.B16, V8.B16, V0.B16; \
	VORR  V9.B16, V9.B16, V1.B16; \
	VORR  V10.B16, V10.B16, V2.B16; \
	VORR  V11.B16, V11.B16, V3.B16; \
	VORR  V12.B16, V12.B16, V4.B16; \
	VORR  V13.B16, V13.B16, V5.B16; \
	VORR  V14.B16, V14.B16, V6.B16; \
	VORR  V15.B16, V15.B16, V7.B16

#define PUTROW(V, F) \
	VADD    V16.H8, V.H8, V.H8; \
	VSQXTUN V.H8, V.B8; \
	FMOVD   F, (R12); \
	ADD     R1, R12

#define KONST(k, V) MOVW $k, R10; VDUP R10, V.H8

// func idct8(dst *byte, stride int, coef *int16, q *[64]uint16, n int, ws *[256]int16)
TEXT ·idct8(SB), NOSPLIT, $0-48
	MOVD dst+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD coef+16(FP), R2
	MOVD q+24(FP), R3
	MOVD n+32(FP), R4
	MOVD ws+40(FP), R9
	KONST(10703, V18)
	KONST(4433, V19)
	KONST(-10704, V20)
	KONST(8192, V21)
	KONST(-8192, V22)
	KONST(-6436, V23)
	KONST(9633, V24)
	KONST(6437, V25)
	KONST(-4927, V26)
	KONST(-7373, V27)
	KONST(4926, V28)
	KONST(-4176, V29)
	KONST(-20995, V30)
	KONST(4177, V31)

idct_block:
	VLD1 (R2), [V0.H8, V1.H8, V2.H8, V3.H8]
	ADD  $64, R2, R10
	VLD1 (R10), [V4.H8, V5.H8, V6.H8, V7.H8]

	// A block with only a DC coefficient is flat: skip the transform.
	VORR  V2.B16, V1.B16, V8.B16
	VORR  V3.B16, V8.B16, V8.B16
	VORR  V4.B16, V8.B16, V8.B16
	VORR  V5.B16, V8.B16, V8.B16
	VORR  V6.B16, V8.B16, V8.B16
	VORR  V7.B16, V8.B16, V8.B16
	VEOR  V9.B16, V9.B16, V9.B16
	VEXT  $2, V9.B16, V0.B16, V9.B16
	VORR  V9.B16, V8.B16, V8.B16
	VUMAXV V8.H8, V8
	VMOV  V8.H[0], R10
	CBZ   R10, idct_dc

	VLD1 (R3), [V10.H8, V11.H8, V12.H8, V13.H8]
	ADD  $64, R3, R10
	VLD1 (R10), [V14.H8, V15.H8, V16.H8, V17.H8]
	VMUL V10.H8, V0.H8, V0.H8
	VMUL V11.H8, V1.H8, V1.H8
	VMUL V12.H8, V2.H8, V2.H8
	VMUL V13.H8, V3.H8, V3.H8
	VMUL V14.H8, V4.H8, V4.H8
	VMUL V15.H8, V5.H8, V5.H8
	VMUL V16.H8, V6.H8, V6.H8
	VMUL V17.H8, V7.H8, V7.H8

	ODDSUMS
	HALFLO(11)
	ODDSUMS
	HALFHI(11)
	LOADWS
	TRANSPOSE
	ODDSUMS
	HALFLO(18)
	ODDSUMS
	HALFHI(18)
	LOADWS
	TRANSPOSE
	MOVW $128, R10
	VDUP R10, V16.H8
	MOVD R0, R12
	PUTROW(V0, F0)
	PUTROW(V1, F1)
	PUTROW(V2, F2)
	PUTROW(V3, F3)
	PUTROW(V4, F4)
	PUTROW(V5, F5)
	PUTROW(V6, F6)
	PUTROW(V7, F7)

idct_next:
	ADD  $128, R2
	ADD  $8, R0
	SUBS $1, R4
	BNE  idct_block
	RET

idct_dc:
	// (sat16(4*dc*q) + 16) >> 5, level shifted and clamped.
	MOVHU (R2), R10
	MOVHU (R3), R11
	MULW  R11, R10, R10
	MOVH  R10, R10
	LSL   $2, R10
	MOVD  $32767, R11
	CMP   R11, R10
	CSEL  GT, R11, R10, R10
	MOVD  $-32768, R11
	CMP   R11, R10
	CSEL  LT, R11, R10, R10
	ADD   $16, R10
	ASR   $5, R10
	ADD   $128, R10
	CMP   $0, R10
	CSEL  LT, ZR, R10, R10
	MOVD  $255, R11
	CMP   R11, R10
	CSEL  GT, R11, R10, R10
	VDUP  R10, V0.B8
	MOVD  R0, R12
	FMOVD F0, (R12)
	ADD   R1, R12
	FMOVD F0, (R12)
	ADD   R1, R12
	FMOVD F0, (R12)
	ADD   R1, R12
	FMOVD F0, (R12)
	ADD   R1, R12
	FMOVD F0, (R12)
	ADD   R1, R12
	FMOVD F0, (R12)
	ADD   R1, R12
	FMOVD F0, (R12)
	ADD   R1, R12
	FMOVD F0, (R12)
	B     idct_next

// func expandRGB16(dst, src *byte, n int)
// 16 pixels at a time, the channels split by VLD3 and joined by VST4.
TEXT ·expandRGB16(SB), NOSPLIT, $0-24
	MOVD   dst+0(FP), R0
	MOVD   src+8(FP), R1
	MOVD   n+16(FP), R2
	VEOR   V3.B16, V3.B16, V3.B16
	VNOT   V3.B16, V3.B16

ex_loop:
	CBZ    R2, ex_done
	VLD3.P 48(R1), [V0.B16, V1.B16, V2.B16]
	VST4.P [V0.B16, V1.B16, V2.B16, V3.B16], 64(R0)
	SUB    $16, R2
	B      ex_loop

ex_done:
	RET

#include "textflag.h"

// The magnitudes of vp8_sub_pel_filters' taps as bytes, eight per offset:
// t0..t5, then two zeros. t1 and t4 are the negative ones.
DATA vp8SixAbs<>+0(SB)/8, $0x0000000000800000
DATA vp8SixAbs<>+8(SB)/8, $0x000000010c7b0600
DATA vp8SixAbs<>+16(SB)/8, $0x00000108246c0b02
DATA vp8SixAbs<>+24(SB)/8, $0x00000006325d0900
DATA vp8SixAbs<>+32(SB)/8, $0x000003104d4d1003
DATA vp8SixAbs<>+40(SB)/8, $0x000000095d320600
DATA vp8SixAbs<>+48(SB)/8, $0x0000020b6c240801
DATA vp8SixAbs<>+56(SB)/8, $0x000000067b0c0100
GLOBL vp8SixAbs<>(SB), RODATA|NOPTR, $64

// vp8_bilinear_filters' tap pairs as bytes.
DATA vp8BilTaps<>+0(SB)/8, $0x3050206010700080
DATA vp8BilTaps<>+8(SB)/8, $0x7010602050304040
GLOBL vp8BilTaps<>(SB), RODATA|NOPTR, $16

// A pass filters R12 rows starting at R21, R11 apart, into rows at R19,
// R20 apart: each output sample takes the samples R10 apart from the one
// at its position in the row (horizontal passes start two samples left of
// the block for the six taps, vertical ones two rows up). The taps'
// magnitudes are in V24..V29. A six-tap sum is t0p0 - t1p1 + t2p2 - t4p4
// + t5p5, exact in wrapping halfwords as it lies in [-8160, 31365], plus
// t3p3 with signed saturation, which only clips sums over 255 after the
// rounding shift; the bilinear sums stay below 32768.

// SIXLOAD loads the six samples of each output into V0..V5.
#define SIXLOAD(r0, r1, r2, r3, r4, r5) \
	MOVD   R21, R9; \
	VLD1.P (R9)(R10), r0; \
	VLD1.P (R9)(R10), r1; \
	VLD1.P (R9)(R10), r2; \
	VLD1.P (R9)(R10), r3; \
	VLD1.P (R9)(R10), r4; \
	VLD1   (R9), r5

// SIX8 filters the first 8 lanes into V0's first 8 bytes.
#define SIX8 \
	VUMULL  V0.B8, V24.B8, V6.H8; \
	VUMLSL  V1.B8, V25.B8, V6.H8; \
	VUMLAL  V2.B8, V26.B8, V6.H8; \
	VUMLSL  V4.B8, V28.B8, V6.H8; \
	VUMLAL  V5.B8, V29.B8, V6.H8; \
	VUMULL  V3.B8, V27.B8, V16.H8; \
	VSQADD  V16.H8, V6.H8, V6.H8; \
	VSRSHR  $7, V6.H8, V6.H8; \
	VSQXTUN V6.H8, V0.B8

// SIX16 filters all 16 lanes into V0.
#define SIX16 \
	VUMULL   V0.B8, V24.B8, V6.H8; \
	VUMULL2  V0.B16, V24.B16, V7.H8; \
	VUMLSL   V1.B8, V25.B8, V6.H8; \
	VUMLSL2  V1.B16, V25.B16, V7.H8; \
	VUMLAL   V2.B8, V26.B8, V6.H8; \
	VUMLAL2  V2.B16, V26.B16, V7.H8; \
	VUMLSL   V4.B8, V28.B8, V6.H8; \
	VUMLSL2  V4.B16, V28.B16, V7.H8; \
	VUMLAL   V5.B8, V29.B8, V6.H8; \
	VUMLAL2  V5.B16, V29.B16, V7.H8; \
	VUMULL   V3.B8, V27.B8, V16.H8; \
	VUMULL2  V3.B16, V27.B16, V17.H8; \
	VSQADD   V16.H8, V6.H8, V6.H8; \
	VSQADD   V17.H8, V7.H8, V7.H8; \
	VSRSHR   $7, V6.H8, V6.H8; \
	VSRSHR   $7, V7.H8, V7.H8; \
	VSQXTUN  V6.H8, V0.B8; \
	VSQXTUN2 V7.H8, V0.B16

// NEXTROW moves the pass on a row and loops to l while rows remain.
#define NEXTROW(l) \
	ADD  R20, R19; \
	ADD  R11, R21; \
	SUBS $1, R12; \
	BNE  l

// func vp8sixtap(dst *byte, ds int, src *byte, ss, fx, fy, w, h int, tmp *byte)
TEXT ·vp8sixtap(SB), NOSPLIT, $0-72
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD src+16(FP), R2
	MOVD ss+24(FP), R3
	MOVD fx+32(FP), R4
	MOVD fy+40(FP), R5
	MOVD w+48(FP), R6
	MOVD h+56(FP), R7
	MOVD tmp+64(FP), R8
	MOVD $0, R13
	MOVD R0, R19
	MOVD R1, R20
	MOVD R3, R11
	MOVD R7, R12
	CBZ  R5, six_h
	SUB  R3<<1, R2, R21
	CBZ  R4, six_v

	// Both: the horizontal pass over h+5 rows into tmp, w apart.
	SUB  $2, R21
	MOVD $1, R10
	MOVD R8, R19
	MOVD R6, R20
	ADD  $5, R7, R12
	MOVD R4, R15
	MOVD $1, R13
	B    six_pass

six_h:
	SUB  $2, R2, R21
	MOVD $1, R10
	MOVD R4, R15
	B    six_pass

six_v:
	MOVD R3, R10
	MOVD R5, R15

six_pass:
	MOVD    $vp8SixAbs<>(SB), R14
	ADD     R15<<3, R14
	VLD1R.P 1(R14), [V24.B16]
	VLD1R.P 1(R14), [V25.B16]
	VLD1R.P 1(R14), [V26.B16]
	VLD1R.P 1(R14), [V27.B16]
	VLD1R.P 1(R14), [V28.B16]
	VLD1R   (R14), [V29.B16]
	CMP     $8, R6
	BEQ     six8
	BLT     six4

six16:
	SIXLOAD([V0.B16], [V1.B16], [V2.B16], [V3.B16], [V4.B16], [V5.B16])
	SIX16
	VST1 [V0.B16], (R19)
	NEXTROW(six16)
	B    six_next

six8:
	SIXLOAD([V0.B8], [V1.B8], [V2.B8], [V3.B8], [V4.B8], [V5.B8])
	SIX8
	VST1 [V0.B8], (R19)
	NEXTROW(six8)
	B    six_next

six4:
	SIXLOAD(V0.S[0], V1.S[0], V2.S[0], V3.S[0], V4.S[0], V5.S[0])
	SIX8
	FMOVS F0, (R19)
	NEXTROW(six4)

six_next:
	CBZ  R13, six_done
	MOVD $0, R13
	MOVD R0, R19
	MOVD R1, R20
	MOVD R8, R21
	MOVD R6, R10
	MOVD R6, R11
	MOVD R7, R12
	MOVD R5, R15
	B    six_pass

six_done:
	RET

// BILLOAD loads the two samples of each output into V0 and V1.
#define BILLOAD(r0, r1) \
	MOVD   R21, R9; \
	VLD1.P (R9)(R10), r0; \
	VLD1   (R9), r1

#define BIL8 \
	VUMULL V0.B8, V24.B8, V6.H8; \
	VUMLAL V1.B8, V25.B8, V6.H8; \
	VSRSHR $7, V6.H8, V6.H8; \
	VXTN   V6.H8, V0.B8

#define BIL16 \
	VUMULL  V0.B8, V24.B8, V6.H8; \
	VUMULL2 V0.B16, V24.B16, V7.H8; \
	VUMLAL  V1.B8, V25.B8, V6.H8; \
	VUMLAL2 V1.B16, V25.B16, V7.H8; \
	VSRSHR  $7, V6.H8, V6.H8; \
	VSRSHR  $7, V7.H8, V7.H8; \
	VXTN    V6.H8, V0.B8; \
	VXTN2   V7.H8, V0.B16

// func vp8bilinear(dst *byte, ds int, src *byte, ss, fx, fy, w, h int, tmp *byte)
TEXT ·vp8bilinear(SB), NOSPLIT, $0-72
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD src+16(FP), R2
	MOVD ss+24(FP), R3
	MOVD fx+32(FP), R4
	MOVD fy+40(FP), R5
	MOVD w+48(FP), R6
	MOVD h+56(FP), R7
	MOVD tmp+64(FP), R8
	MOVD $0, R13
	MOVD R0, R19
	MOVD R1, R20
	MOVD R2, R21
	MOVD R3, R11
	MOVD R7, R12
	MOVD $1, R10
	MOVD R4, R15
	CBZ  R5, bil_pass
	MOVD R3, R10
	MOVD R5, R15
	CBZ  R4, bil_pass

	// Both: the horizontal pass over h+1 rows into tmp, w apart.
	MOVD $1, R10
	MOVD R4, R15
	MOVD R8, R19
	MOVD R6, R20
	ADD  $1, R7, R12
	MOVD $1, R13

bil_pass:
	MOVD    $vp8BilTaps<>(SB), R14
	ADD     R15<<1, R14
	VLD1R.P 1(R14), [V24.B16]
	VLD1R   (R14), [V25.B16]
	CMP     $8, R6
	BEQ     bil8
	BLT     bil4

bil16:
	BILLOAD([V0.B16], [V1.B16])
	BIL16
	VST1 [V0.B16], (R19)
	NEXTROW(bil16)
	B    bil_next

bil8:
	BILLOAD([V0.B8], [V1.B8])
	BIL8
	VST1 [V0.B8], (R19)
	NEXTROW(bil8)
	B    bil_next

bil4:
	BILLOAD(V0.S[0], V1.S[0])
	BIL8
	FMOVS F0, (R19)
	NEXTROW(bil4)

bil_next:
	CBZ  R13, bil_done
	MOVD $0, R13
	MOVD R0, R19
	MOVD R1, R20
	MOVD R8, R21
	MOVD R6, R10
	MOVD R6, R11
	MOVD R7, R12
	MOVD R5, R15
	B    bil_pass

bil_done:
	RET

// func vp8copy(dst *byte, ds int, src *byte, ss, w, h int)
TEXT ·vp8copy(SB), NOSPLIT, $0-48
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD src+16(FP), R2
	MOVD ss+24(FP), R3
	MOVD w+32(FP), R6
	MOVD h+40(FP), R7
	CMP  $8, R6
	BEQ  copy8
	BLT  copy4

copy16:
	VLD1.P (R2)(R3), [V0.B16]
	VST1.P [V0.B16], (R0)(R1)
	SUBS   $1, R7
	BNE    copy16
	RET

copy8:
	VLD1.P (R2)(R3), [V0.B8]
	VST1.P [V0.B8], (R0)(R1)
	SUBS   $1, R7
	BNE    copy8
	RET

copy4:
	MOVWU (R2), R8
	MOVW  R8, (R0)
	ADD   R3, R2
	ADD   R1, R0
	SUBS  $1, R7
	BNE   copy4
	RET

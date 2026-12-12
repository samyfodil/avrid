#include "textflag.h"

// func coverMask8(mask *byte, acc *uint16, cov *float32, n int, k *[4]float32)
TEXT ·coverMask8(SB), NOSPLIT, $0-40
	MOVD   mask+0(FP), R0
	MOVD   acc+8(FP), R1
	MOVD   cov+16(FP), R2
	MOVD   n+24(FP), R3
	MOVD   k+32(FP), R4
	VLD1R  (R4), [V20.S4]
	ADD    $4, R4, R5
	VLD1R  (R5), [V21.S4]
	ADD    $8, R4, R5
	VLD1R  (R5), [V22.S4]
	ADD    $12, R4, R5
	VLD1R  (R5), [V23.S4]
	MOVW   $255, R5
	VDUP   R5, V24.S4
	MOVW   $0x3f000000, R5 // 0.5
	VDUP   R5, V25.S4
	MOVW   $0x437f0000, R5 // 255.0
	VDUP   R5, V26.S4

cm_loop:
	CBZ    R3, cm_done
	VLD1.P 16(R1), [V0.H8]
	VUXTL  V0.H4, V1.S4
	VUXTL2 V0.H8, V2.S4
	VUMIN  V24.S4, V1.S4, V1.S4
	VUMIN  V24.S4, V2.S4, V2.S4
	VUCVTF V1.S4, V1.S4
	VUCVTF V2.S4, V2.S4
	VMOV   V20.B16, V3.B16
	VFMLA  V21.S4, V1.S4, V3.S4 // k0 + k1*a
	VMOV   V20.B16, V4.B16
	VFMLA  V21.S4, V2.S4, V4.S4
	VLD1.P 32(R2), [V5.S4, V6.S4]
	VMOV   V22.B16, V7.B16
	VFMLA  V23.S4, V5.S4, V7.S4 // k2 + k3*cov
	VMOV   V22.B16, V16.B16
	VFMLA  V23.S4, V6.S4, V16.S4
	VFMUL  V7.S4, V3.S4, V3.S4
	VFMUL  V16.S4, V4.S4, V4.S4
	VFADD  V25.S4, V3.S4, V3.S4
	VFADD  V25.S4, V4.S4, V4.S4
	VFMIN  V26.S4, V3.S4, V3.S4 // NaN stays, as Go's min has it
	VFMIN  V26.S4, V4.S4, V4.S4
	VFCVTZS V3.S4, V3.S4        // as Go converts to a byte: the low byte
	VFCVTZS V4.S4, V4.S4
	VXTN   V3.S4, V3.H4
	VXTN2  V4.S4, V3.H8
	VXTN   V3.H8, V3.B8
	VST1.P [V3.B8], 8(R0)
	SUB    $8, R3
	B      cm_loop

cm_done:
	RET

// FRWINDOW sets R5 to 4 bits for each of the 16 bytes at R0+R2, set
// where the byte is not 255.
#define FRWINDOW \
	ADD   R0, R2, R4; \
	VLD1  (R4), [V0.B16]; \
	VCMEQ V31.B16, V0.B16, V1.B16; \
	VNOT  V1.B16, V1.B16; \
	VSHRN $4, V1.H8, V2.B8; \
	VMOV  V2.D[0], R5

// func fullRun16(cov *byte, n int) int
// 16 bytes at a time; the last 16 overlap those before.
TEXT ·fullRun16(SB), NOSPLIT, $0-24
	MOVD  cov+0(FP), R0
	MOVD  n+8(FP), R1
	SUB   $16, R1, R3 // the last 16's start
	MOVD  ZR, R2
	VEOR  V31.B16, V31.B16, V31.B16
	VNOT  V31.B16, V31.B16

fr_loop:
	CMP   R3, R2
	BHI   fr_last
	FRWINDOW
	CBNZ  R5, fr_found
	ADD   $16, R2
	B     fr_loop

fr_last:
	CMP   R1, R2
	BHS   fr_all
	MOVD  R3, R2
	FRWINDOW
	CBZ   R5, fr_all

fr_found:
	RBIT  R5, R5
	CLZ   R5, R5
	ADD   R5>>2, R2, R2
	MOVD  R2, ret+16(FP)
	RET

fr_all:
	MOVD  R1, ret+16(FP)
	RET

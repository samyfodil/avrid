#include "textflag.h"

// LCDCH looks channel coverage VC up in its table, ch*256 past R7, and
// blends dst channel VD toward the color's VS by the weight, as
// d + (s-d)*m>>5 in halfwords.
#define LCDCH(off, VC, VD, VS) \
	ADD    $off, R7, R11; \
	VLD1.P 64(R11), [V16.B16, V17.B16, V18.B16, V19.B16]; \
	VLD1.P 64(R11), [V20.B16, V21.B16, V22.B16, V23.B16]; \
	VLD1.P 64(R11), [V24.B16, V25.B16, V26.B16, V27.B16]; \
	VLD1   (R11), [V28.B16, V29.B16, V30.B16, V31.B16]; \
	VTBL   VC.B16, [V16.B16, V17.B16, V18.B16, V19.B16], V9.B16; \
	VSUB   V8.B16, VC.B16, V3.B16; \
	VTBX   V3.B16, [V20.B16, V21.B16, V22.B16, V23.B16], V9.B16; \
	VSUB   V8.B16, V3.B16, V3.B16; \
	VTBX   V3.B16, [V24.B16, V25.B16, V26.B16, V27.B16], V9.B16; \
	VSUB   V8.B16, V3.B16, V3.B16; \
	VTBX   V3.B16, [V28.B16, V29.B16, V30.B16, V31.B16], V9.B16; \
	VUXTL  VD.B8, V16.H8; \
	VUXTL2 VD.B16, V17.H8; \
	VUXTL  V9.B8, V18.H8; \
	VUXTL2 V9.B16, V19.H8; \
	VSUB   V16.H8, VS.H8, V20.H8; \
	VSUB   V17.H8, VS.H8, V21.H8; \
	VMUL   V18.H8, V20.H8, V20.H8; \
	VMUL   V19.H8, V21.H8, V21.H8; \
	VSSHR  $5, V20.H8, V20.H8; \
	VSSHR  $5, V21.H8, V21.H8; \
	VADD   V16.H8, V20.H8, V20.H8; \
	VADD   V17.H8, V21.H8, V21.H8; \
	VXTN   V20.H8, VD.B8; \
	VXTN2  V21.H8, VD.B16

// func blendLCDRows(dst *byte, dstride int, mask *byte, mstride, w, h int, color uint32, scale *[3][256]uint8)
TEXT ·blendLCDRows(SB), NOSPLIT, $0-64
	MOVD  dst+0(FP), R0
	MOVD  dstride+8(FP), R1
	MOVD  mask+16(FP), R2
	MOVD  mstride+24(FP), R3
	MOVD  w+32(FP), R4
	MOVD  h+40(FP), R5
	MOVWU color+48(FP), R6
	MOVD  scale+56(FP), R7
	MOVW  $64, R11
	VDUP  R11, V8.B16
	AND   $0xff, R6, R11
	VDUP  R11, V12.H8
	UBFX  $8, R6, $8, R11
	VDUP  R11, V13.H8
	UBFX  $16, R6, $8, R11
	VDUP  R11, V14.H8

lcd_row:
	CBZ  R5, lcd_done
	MOVD R0, R9
	MOVD R2, R10
	MOVD R4, R8

lcd_block:
	VLD3.P 48(R10), [V0.B16, V1.B16, V2.B16]
	VLD4   (R9), [V4.B16, V5.B16, V6.B16, V7.B16]
	LCDCH(0, V0, V4, V12)
	LCDCH(256, V1, V5, V13)
	LCDCH(512, V2, V6, V14)
	CMP    $16, R8
	BLT    lcd_part
	VST4.P [V4.B16, V5.B16, V6.B16, V7.B16], 64(R9)
	SUBS   $16, R8
	BNE    lcd_block
	B      lcd_next

lcd_part:
	VZIP1 V5.B16, V4.B16, V16.B16
	VZIP2 V5.B16, V4.B16, V17.B16
	VZIP1 V7.B16, V6.B16, V18.B16
	VZIP2 V7.B16, V6.B16, V19.B16
	VZIP1 V18.H8, V16.H8, V20.H8
	VZIP2 V18.H8, V16.H8, V21.H8
	VZIP1 V19.H8, V17.H8, V22.H8
	VZIP2 V19.H8, V17.H8, V23.H8
	TBZ   $3, R8, lcd_p4
	VST1.P [V20.B16, V21.B16], 32(R9)
	VMOV  V22.B16, V20.B16
	VMOV  V23.B16, V21.B16

lcd_p4:
	TBZ   $2, R8, lcd_p2
	VST1.P [V20.B16], 16(R9)
	VMOV  V21.B16, V20.B16

lcd_p2:
	TBZ   $1, R8, lcd_p1
	FMOVD F20, (R9)
	ADD   $8, R9
	VEXT  $8, V20.B16, V20.B16, V20.B16

lcd_p1:
	TBZ   $0, R8, lcd_next
	FMOVS F20, (R9)

lcd_next:
	ADD R1, R0
	ADD R3, R2
	SUB $1, R5
	B   lcd_row

lcd_done:
	RET

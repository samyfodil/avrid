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

// GLYPHCH blends dst channel VD by inv in V1, adding the color's VS scaled
// by the gamma-mapped coverage plus 1, in V2: VS*aa1>>8 + d*inv>>8.
#define GLYPHCH(VD, VS) \
	VUXTL VD.B8, V0.H8; \
	VMUL  V1.H8, V0.H8, V0.H8; \
	VUSHR $8, V0.H8, V0.H8; \
	VMUL  V2.H8, VS.H8, V3.H8; \
	VUSHR $8, V3.H8, V3.H8; \
	VADD  V3.H8, V0.H8, V0.H8; \
	VXTN  V0.H8, VD.B8

// func blendGlyphRows(dst *byte, dstride int, mask *byte, mstride, w, h int, s uint32, gamma *[260]byte)
TEXT ·blendGlyphRows(SB), NOSPLIT, $0-64
	MOVD   dst+0(FP), R0
	MOVD   dstride+8(FP), R1
	MOVD   mask+16(FP), R2
	MOVD   mstride+24(FP), R3
	MOVD   w+32(FP), R4
	MOVD   h+40(FP), R5
	MOVWU  s+48(FP), R6
	MOVD   gamma+56(FP), R7
	VLD1.P 64(R7), [V16.B16, V17.B16, V18.B16, V19.B16]
	VLD1.P 64(R7), [V20.B16, V21.B16, V22.B16, V23.B16]
	VLD1.P 64(R7), [V24.B16, V25.B16, V26.B16, V27.B16]
	VLD1   (R7), [V28.B16, V29.B16, V30.B16, V31.B16]
	MOVW   $64, R11
	VDUP   R11, V8.B16
	MOVW   $256, R11
	VDUP   R11, V9.H8
	MOVW   $1, R11
	VDUP   R11, V10.H8
	AND    $0xff, R6, R11
	VDUP   R11, V12.H8
	UBFX   $8, R6, $8, R11
	VDUP   R11, V13.H8
	UBFX   $16, R6, $8, R11
	VDUP   R11, V14.H8
	LSR    $24, R6, R11
	VDUP   R11, V15.H8

glyph_row:
	CBZ  R5, glyph_done
	MOVD R0, R9
	MOVD R2, R10
	MOVD R4, R8

glyph_block:
	VLD1.P 8(R10), [V0.B8]
	VLD4   (R9), [V4.B8, V5.B8, V6.B8, V7.B8]
	VTBL   V0.B8, [V16.B16, V17.B16, V18.B16, V19.B16], V2.B8
	VSUB   V8.B8, V0.B8, V3.B8
	VTBX   V3.B8, [V20.B16, V21.B16, V22.B16, V23.B16], V2.B8
	VSUB   V8.B8, V3.B8, V3.B8
	VTBX   V3.B8, [V24.B16, V25.B16, V26.B16, V27.B16], V2.B8
	VSUB   V8.B8, V3.B8, V3.B8
	VTBX   V3.B8, [V28.B16, V29.B16, V30.B16, V31.B16], V2.B8
	VUXTL  V2.B8, V2.H8
	VADD   V10.H8, V2.H8, V2.H8 // aa+1
	VMUL   V2.H8, V15.H8, V11.H8
	VUSHR  $8, V11.H8, V11.H8 // the scaled alpha
	VSUB   V11.H8, V9.H8, V1.H8 // inv
	GLYPHCH(V4, V12)
	GLYPHCH(V5, V13)
	GLYPHCH(V6, V14)
	VUXTL  V7.B8, V0.H8
	VMUL   V1.H8, V0.H8, V0.H8
	VUSHR  $8, V0.H8, V0.H8
	VADD   V11.H8, V0.H8, V0.H8
	VXTN   V0.H8, V7.B8
	CMP    $8, R8
	BLT    glyph_part
	VST4.P [V4.B8, V5.B8, V6.B8, V7.B8], 32(R9)
	SUBS   $8, R8
	BNE    glyph_block
	B      glyph_next

glyph_part:
	VZIP1 V5.B16, V4.B16, V0.B16
	VZIP1 V7.B16, V6.B16, V1.B16
	VZIP1 V1.H8, V0.H8, V2.H8
	VZIP2 V1.H8, V0.H8, V3.H8
	TBZ   $2, R8, glyph_p2
	VST1.P [V2.B16], 16(R9)
	VMOV  V3.B16, V2.B16

glyph_p2:
	TBZ   $1, R8, glyph_p1
	FMOVD F2, (R9)
	ADD   $8, R9
	VEXT  $8, V2.B16, V2.B16, V2.B16

glyph_p1:
	TBZ   $0, R8, glyph_next
	FMOVS F2, (R9)

glyph_next:
	ADD R1, R0
	ADD R3, R2
	SUB $1, R5
	B   glyph_row

glyph_done:
	RET

// func lcdScale256(s, t *[256]uint8, a uint32)
// 16 at a time: m = t>>3 + t>>7, then m*a>>8 in halfwords.
TEXT ·lcdScale256(SB), NOSPLIT, $0-20
	MOVD   s+0(FP), R0
	MOVD   t+8(FP), R1
	MOVWU  a+16(FP), R2
	VDUP   R2, V31.H8
	MOVD   $16, R3

ls_loop:
	VLD1.P 16(R1), [V0.B16]
	VUSHR  $3, V0.B16, V1.B16
	VUSHR  $7, V0.B16, V2.B16
	VADD   V2.B16, V1.B16, V1.B16
	VUXTL  V1.B8, V2.H8
	VUXTL2 V1.B16, V3.H8
	VMUL   V31.H8, V2.H8, V2.H8
	VMUL   V31.H8, V3.H8, V3.H8
	VSHRN  $8, V2.H8, V4.B8
	VSHRN2 $8, V3.H8, V4.B16
	VST1.P [V4.B16], 16(R0)
	SUB    $1, R3
	CBNZ   R3, ls_loop
	RET

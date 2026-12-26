#include "textflag.h"

// NEON (ASIMD) is mandatory on arm64, so there is no feature dispatch.

// func accumulate4(acc *float32, out *byte, n int, carry float32) float32
TEXT ·accumulate4(SB), NOSPLIT, $0-36
	MOVD  acc+0(FP), R0
	MOVD  out+8(FP), R1
	MOVD  n+16(FP), R2
	FMOVS carry+24(FP), F7
	VDUP  V7.S[0], V7.S4
	VEOR  V9.B16, V9.B16, V9.B16
	MOVW  $0x3f800000, R3 // 1.0
	VDUP  R3, V5.S4
	MOVW  $0x437f0000, R3 // 255.0
	VDUP  R3, V6.S4
	MOVW  $0x3f000000, R3 // 0.5
	VDUP  R3, V8.S4

acc_loop:
	CBZ   R2, acc_done
	VLD1.P 16(R0), [V0.S4]
	VEXT  $12, V0.B16, V9.B16, V1.B16 // [0, a, b, c]
	VFADD V1.S4, V0.S4, V0.S4         // [a, a+b, b+c, c+d]
	VEXT  $8, V0.B16, V9.B16, V1.B16  // [0, 0, a, a+b]
	VFADD V1.S4, V0.S4, V0.S4
	VFADD V7.S4, V0.S4, V0.S4         // + carry
	VDUP  V0.S[3], V7.S4              // carry = lane 3
	VFABS V0.S4, V0.S4
	VFMIN V5.S4, V0.S4, V0.S4
	VFMUL V6.S4, V0.S4, V0.S4
	VFADD V8.S4, V0.S4, V0.S4
	VFCVTZU V0.S4, V0.S4
	VXTN  V0.S4, V0.H4
	VXTN  V0.H8, V0.B8
	VMOV  V0.S[0], R3
	MOVW  R3, (R1)
	ADD   $4, R1
	SUB   $4, R2
	B     acc_loop

acc_done:
	FMOVS F7, ret+32(FP)
	RET

// func blend4(dst *byte, mask *byte, n int, c, ca uint32)
TEXT ·blend4(SB), NOSPLIT, $0-32
	MOVD  dst+0(FP), R0
	MOVD  mask+8(FP), R1
	MOVD  n+16(FP), R2
	MOVWU c+24(FP), R3
	VDUP  R3, V6.S4      // color bytes, every pixel
	MOVWU ca+28(FP), R4
	VDUP  R4, V5.B16     // ca in every byte
	MOVW  $128, R5
	VDUP  R5, V8.H8

blend_loop:
	CBZ   R2, blend_done
	MOVWU.P 4(R1), R6
	VMOV  R6, V0.S[0]
	VZIP1 V0.B16, V0.B16, V0.B16
	VZIP1 V0.H8, V0.H8, V0.H8      // each mask byte four times
	VUMULL  V5.B8, V0.B8, V1.H8
	VUMULL2 V5.B16, V0.B16, V2.H8
	VADD  V8.H8, V1.H8, V1.H8
	VADD  V8.H8, V2.H8, V2.H8
	VUSRA $8, V1.H8, V1.H8
	VUSRA $8, V2.H8, V2.H8
	VSHRN  $8, V1.H8, V3.B8
	VSHRN2 $8, V2.H8, V3.B16       // a
	VNOT  V3.B16, V4.B16           // 255 - a
	VLD1  (R0), [V10.B16]
	VUMULL  V3.B8, V6.B8, V1.H8    // c * a
	VUMULL2 V3.B16, V6.B16, V2.H8
	VUMLAL  V4.B8, V10.B8, V1.H8   // + d * (255 - a)
	VUMLAL2 V4.B16, V10.B16, V2.H8
	VADD  V8.H8, V1.H8, V1.H8
	VADD  V8.H8, V2.H8, V2.H8
	VUSRA $8, V1.H8, V1.H8
	VUSRA $8, V2.H8, V2.H8
	VSHRN  $8, V1.H8, V11.B8
	VSHRN2 $8, V2.H8, V11.B16
	VST1.P [V11.B16], 16(R0)
	SUB   $4, R2
	B     blend_loop

blend_done:
	RET

// func fill4(dst *byte, n int, color uint32)
TEXT ·fill4(SB), NOSPLIT, $0-20
	MOVD  dst+0(FP), R0
	MOVD  n+8(FP), R1
	MOVWU color+16(FP), R2
	VDUP  R2, V0.S4
	VMOV  V0.B16, V1.B16
	VMOV  V0.B16, V2.B16
	VMOV  V0.B16, V3.B16

fill_wide:
	CMP   $16, R1
	BLT   fill_loop
	VST1.P [V0.S4, V1.S4, V2.S4, V3.S4], 64(R0)
	SUB   $16, R1
	B     fill_wide

fill_loop:
	CBZ   R1, fill_done
	VST1.P [V0.S4], 16(R0)
	SUB   $4, R1
	B     fill_loop

fill_done:
	RET

// func affine1(dst, src *byte, n, stride, u, v, du, dv int)
TEXT ·affine1(SB), NOSPLIT, $0-64
	MOVD  dst+0(FP), R0
	MOVD  src+8(FP), R1
	MOVD  n+16(FP), R3
	MOVD  stride+24(FP), R2
	MOVD  u+32(FP), R4
	MOVD  v+40(FP), R5
	MOVD  du+48(FP), R6
	MOVD  dv+56(FP), R7
	MOVD  $0x01010101, R13
	MOVW  $64, R8
	VDUP  R8, V8.H8

aff_loop:
	CBZ   R3, aff_done
	ASR   $16, R5, R10
	MUL   R2, R10, R10
	ASR   $16, R4, R11
	ADD   R11<<2, R10, R10
	ADD   R1, R10, R14     // the top left source pixel
	ADD   R2, R14, R15     // the bottom left one
	UBFX  $9, R4, $7, R11  // fx
	MOVD  $128, R12
	SUB   R11, R12, R12
	MUL   R13, R12, R12
	MUL   R13, R11, R11
	ORR   R11<<32, R12, R12
	VMOV  R12, V3.D[0]
	VMOV  R12, V3.D[1]     // horizontal weights: 128-fx x4, fx x4, twice
	UBFX  $9, R5, $7, R11  // fy
	MOVD  $128, R12
	SUB   R11, R12, R12
	MUL   R13, R12, R12
	MUL   R13, R11, R11
	ORR   R11<<32, R12, R12
	VMOV  R12, V5.D[0]     // vertical weights: 128-fy x4, fy x4
	FMOVD (R14), F0
	FMOVD (R15), F1
	VMOV  V1.D[0], V0.D[1]
	VUMULL  V3.B8, V0.B8, V1.H8
	VUMULL2 V3.B16, V0.B16, V2.H8
	VEXT  $8, V1.B16, V1.B16, V4.B16
	VADD  V4.H8, V1.H8, V1.H8
	VEXT  $8, V2.B16, V2.B16, V4.B16
	VADD  V4.H8, V2.H8, V2.H8
	VADD  V8.H8, V1.H8, V1.H8
	VADD  V8.H8, V2.H8, V2.H8
	VSHRN $7, V1.H8, V1.B8 // h0, twice
	VSHRN $7, V2.H8, V2.B8 // h1, twice
	VZIP1 V2.S4, V1.S4, V6.S4
	VUMULL V5.B8, V6.B8, V7.H8
	VEXT  $8, V7.B16, V7.B16, V4.B16
	VADD  V4.H8, V7.H8, V7.H8
	VADD  V8.H8, V7.H8, V7.H8
	VSHRN $7, V7.H8, V7.B8
	FMOVS.P F7, 4(R0)
	ADD   R6, R4, R4
	ADD   R7, R5, R5
	SUB   $1, R3
	B     aff_loop

aff_done:
	RET

// func indexAny2(p *byte, n int, c1, c2 byte) int
TEXT ·indexAny2(SB), NOSPLIT, $0-32
	MOVD  p+0(FP), R0
	MOVD  n+8(FP), R1
	MOVBU c1+16(FP), R2
	VDUP  R2, V1.B16
	MOVBU c2+17(FP), R3
	VDUP  R3, V2.B16
	MOVD  $0, R4

scan_loop:
	CMP   R1, R4
	BGE   scan_none
	ADD   R4, R0, R5
	VLD1  (R5), [V0.B16]
	VCMEQ V1.B16, V0.B16, V3.B16
	VCMEQ V2.B16, V0.B16, V4.B16
	VORR  V3.B16, V4.B16, V3.B16
	VUMAXV V3.B16, V5
	VMOV  V5.B[0], R6
	CBNZ  R6, scan_byte
	ADD   $16, R4
	B     scan_loop

scan_byte: // a match is in these 16 bytes: find it
	MOVBU (R5), R7
	CMP   R2, R7
	BEQ   scan_found
	CMP   R3, R7
	BEQ   scan_found
	ADD   $1, R5
	ADD   $1, R4
	B     scan_byte

scan_found:
	MOVD  R4, ret+24(FP)
	RET

scan_none:
	MOVD  $-1, R4
	MOVD  R4, ret+24(FP)
	RET

// func scale1(dst, row0, row1 *byte, n, x, dx, fy int)
TEXT ·scale1(SB), NOSPLIT, $0-56
	MOVD  dst+0(FP), R0
	MOVD  row0+8(FP), R1
	MOVD  row1+16(FP), R2
	MOVD  n+24(FP), R3
	MOVD  x+32(FP), R4
	MOVD  dx+40(FP), R5
	MOVD  fy+48(FP), R6
	MOVD  $0x01010101, R13
	MOVD  $128, R7
	SUB   R6, R7, R7
	MUL   R13, R7, R7
	MUL   R13, R6, R6
	ORR   R6<<32, R7, R7
	VMOV  R7, V5.D[0]      // vertical weights: 128-fy x4, fy x4
	MOVW  $64, R8
	VDUP  R8, V8.H8
	MOVW  $128, R8
	VDUP  R8, V9.H8

scale_loop:
	CBZ   R3, scale_done
	LSR   $16, R4, R10     // sx
	UBFX  $9, R4, $7, R11  // fx
	MOVD  $128, R12
	SUB   R11, R12, R12
	MUL   R13, R12, R12
	MUL   R13, R11, R11
	ORR   R11<<32, R12, R12
	VMOV  R12, V3.D[0]
	VMOV  R12, V3.D[1]     // horizontal weights: 128-fx x4, fx x4, twice
	ADD   R10<<2, R1, R14
	ADD   R10<<2, R2, R15
	FMOVD (R14), F0        // row0 pixels sx, sx+1
	FMOVD (R15), F1        // row1 pixels sx, sx+1
	VMOV  V1.D[0], V0.D[1]
	VUMULL  V3.B8, V0.B8, V1.H8
	VUMULL2 V3.B16, V0.B16, V2.H8
	VEXT  $8, V1.B16, V1.B16, V4.B16
	VADD  V4.H8, V1.H8, V1.H8
	VEXT  $8, V2.B16, V2.B16, V4.B16
	VADD  V4.H8, V2.H8, V2.H8
	VADD  V8.H8, V1.H8, V1.H8
	VADD  V8.H8, V2.H8, V2.H8
	VSHRN $7, V1.H8, V1.B8 // h0, twice
	VSHRN $7, V2.H8, V2.B8 // h1, twice
	VZIP1 V2.S4, V1.S4, V6.S4
	VUMULL V5.B8, V6.B8, V7.H8
	VEXT  $8, V7.B16, V7.B16, V4.B16
	VADD  V4.H8, V7.H8, V7.H8
	VADD  V8.H8, V7.H8, V7.H8
	VSHRN $7, V7.H8, V7.B8 // source pixel s
	VDUP  V7.B[3], V10.B8
	VNOT  V10.B16, V10.B16 // 255 - a
	FMOVS (R0), F11
	VUMULL V10.B8, V11.B8, V12.H8
	VADD  V9.H8, V12.H8, V12.H8
	VUSRA $8, V12.H8, V12.H8
	VSHRN $8, V12.H8, V12.B8 // round(d * (255 - a) / 255)
	VUQADD V7.B8, V12.B8, V12.B8
	FMOVS.P F12, 4(R0)
	ADD   R5, R4, R4
	SUB   $1, R3
	B     scale_loop

scale_done:
	RET

// func composite4(dst, src *byte, n int, alpha uint32)
TEXT ·composite4(SB), NOSPLIT, $0-28
	MOVD  dst+0(FP), R0
	MOVD  src+8(FP), R1
	MOVD  n+16(FP), R2
	MOVWU alpha+24(FP), R3
	VDUP  R3, V5.B16     // alpha in every byte
	MOVW  $128, R5
	VDUP  R5, V8.H8
	MOVW  $255, R6
	VDUP  R6, V9.H8

comp_loop:
	CBZ   R2, comp_done
	VLD1.P 16(R1), [V0.B16]
	VLD1  (R0), [V10.B16]
	VUMULL  V5.B8, V0.B8, V1.H8    // src * alpha
	VUMULL2 V5.B16, V0.B16, V2.H8
	VADD  V8.H8, V1.H8, V1.H8
	VADD  V8.H8, V2.H8, V2.H8
	VUSRA $8, V1.H8, V1.H8
	VUSRA $8, V2.H8, V2.H8
	VUSHR $8, V1.H8, V1.H8
	VUSHR $8, V2.H8, V2.H8
	VXTN  V1.H8, V3.B8
	VXTN2 V2.H8, V3.B16
	VUSHR $24, V3.S4, V4.S4        // each pixel's alpha in its low byte
	VSHL  $8, V4.S4, V6.S4
	VORR  V6.B16, V4.B16, V4.B16
	VSHL  $16, V4.S4, V6.S4
	VORR  V6.B16, V4.B16, V4.B16   // ... in all four bytes
	VNOT  V4.B16, V4.B16           // 255 - alpha'
	VUMULL  V4.B8, V10.B8, V11.H8  // dst * (255 - alpha')
	VUMULL2 V4.B16, V10.B16, V12.H8
	VADD  V8.H8, V11.H8, V11.H8
	VADD  V8.H8, V12.H8, V12.H8
	VUSRA $8, V11.H8, V11.H8
	VUSRA $8, V12.H8, V12.H8
	VUSHR $8, V11.H8, V11.H8
	VUSHR $8, V12.H8, V12.H8
	VADD  V11.H8, V1.H8, V1.H8
	VADD  V12.H8, V2.H8, V2.H8
	VUMIN V9.H8, V1.H8, V1.H8
	VUMIN V9.H8, V2.H8, V2.H8
	VXTN  V1.H8, V3.B8
	VXTN2 V2.H8, V3.B16
	VST1.P [V3.B16], 16(R0)
	SUB   $4, R2
	B     comp_loop

comp_done:
	RET

// func restore4(dst, src *byte, n int, alpha uint32)
TEXT ·restore4(SB), NOSPLIT, $0-28
	MOVD  dst+0(FP), R0
	MOVD  src+8(FP), R1
	MOVD  n+16(FP), R2
	MOVWU alpha+24(FP), R3
	VDUP  R3, V5.B16     // alpha in every byte
	MOVW  $128, R5
	VDUP  R5, V8.H8
	MOVW  $255, R6
	VDUP  R6, V9.H8
	VEOR  V7.B16, V7.B16, V7.B16

rest_loop:
	CBZ   R2, rest_done
	VLD1.P 16(R1), [V0.B16]
	VMOV  V0.D[0], R6
	VMOV  V0.D[1], R7
	ORR   R7, R6, R6
	TST   $0xff000000ff000000, R6  // no pixel with alpha, all left alone
	BEQ   rest_skip
	VLD1  (R0), [V10.B16]
	VUMULL  V5.B8, V0.B8, V1.H8    // src * alpha
	VUMULL2 V5.B16, V0.B16, V2.H8
	VADD  V8.H8, V1.H8, V1.H8
	VADD  V8.H8, V2.H8, V2.H8
	VUSRA $8, V1.H8, V1.H8
	VUSRA $8, V2.H8, V2.H8
	VUSHR $8, V1.H8, V1.H8
	VUSHR $8, V2.H8, V2.H8
	VXTN  V1.H8, V3.B8
	VXTN2 V2.H8, V3.B16
	VUSHR $24, V3.S4, V4.S4        // each pixel's alpha' in its low byte
	VSHL  $8, V4.S4, V6.S4
	VORR  V6.B16, V4.B16, V4.B16
	VSHL  $16, V4.S4, V6.S4
	VORR  V6.B16, V4.B16, V4.B16   // ... in all four bytes
	// dst * (256 - alpha') >> 8 is dst less dst * alpha' / 256 rounded up.
	VUMULL  V4.B8, V10.B8, V11.H8
	VUMULL2 V4.B16, V10.B16, V12.H8
	VADD  V9.H8, V11.H8, V11.H8
	VADD  V9.H8, V12.H8, V12.H8
	VUSHR $8, V11.H8, V11.H8
	VUSHR $8, V12.H8, V12.H8
	VUSHLL  $0, V10.B8, V13.H8
	VUSHLL2 $0, V10.B16, V14.H8
	VSUB  V11.H8, V13.H8, V13.H8
	VSUB  V12.H8, V14.H8, V14.H8
	VADD  V1.H8, V13.H8, V13.H8
	VADD  V2.H8, V14.H8, V14.H8
	VXTN  V13.H8, V3.B8            // cut to a byte
	VXTN2 V14.H8, V3.B16
	VUSHR $24, V0.S4, V15.S4
	VCMEQ V7.S4, V15.S4, V15.S4    // pixels of src with no alpha, left alone
	VBIT  V15.B16, V10.B16, V3.B16
	VST1.P [V3.B16], 16(R0)
	SUB   $4, R2
	B     rest_loop

rest_skip:
	ADD   $16, R0
	SUB   $4, R2
	B     rest_loop

rest_done:
	RET

// func stream64(dst, src *byte, n int)
TEXT ·stream64(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD n+16(FP), R2

stream_loop:
	CBZ    R2, stream_done
	VLD1.P 64(R1), [V0.B16, V1.B16, V2.B16, V3.B16]
	WORD   $0xAC000400 // STNP Q0, Q1, [R0]
	WORD   $0xAC010C02 // STNP Q2, Q3, [R0, #32]
	ADD    $64, R0
	SUB    $64, R2
	B      stream_loop

stream_done:
	RET

// func streamFill64(dst *byte, n int, color uint32)
TEXT ·streamFill64(SB), NOSPLIT, $0-20
	MOVD  dst+0(FP), R0
	MOVD  n+8(FP), R2
	MOVWU color+16(FP), R3
	VDUP  R3, V0.S4
	VMOV  V0.B16, V1.B16

sfill_loop:
	CBZ  R2, sfill_done
	WORD $0xAC000400 // STNP Q0, Q1, [R0]
	WORD $0xAC010400 // STNP Q0, Q1, [R0, #32]
	ADD  $64, R0
	SUB  $64, R2
	B    sfill_loop

sfill_done:
	RET

// func streamFence()
TEXT ·streamFence(SB), NOSPLIT, $0-0
	RET

// func blendRect(dst *byte, dstride int, mask *byte, mstride, w, h int, c, ca uint32)
TEXT ·blendRect(SB), NOSPLIT, $0-56
	MOVD  dst+0(FP), R0
	MOVD  dstride+8(FP), R7
	MOVD  mask+16(FP), R1
	MOVD  mstride+24(FP), R9
	MOVD  w+32(FP), R10
	MOVD  h+40(FP), R11
	MOVWU c+48(FP), R3
	VDUP  R3, V6.S4      // color bytes, every pixel
	MOVWU ca+52(FP), R4
	VDUP  R4, V5.B16     // ca in every byte
	MOVW  $128, R5
	VDUP  R5, V8.H8
	CMP   $255, R4
	CSET  EQ, R16        // an opaque color

rect_row:
	CBZ   R11, rect_done
	MOVD  R0, R12
	MOVD  R1, R13
	MOVD  R10, R2

rect_quad:
	CMP   $4, R2
	BLT   rect_tail
	MOVWU.P 4(R13), R6
	// Glyph masks are mostly empty or full: four empty pixels are left
	// alone, and four full ones of an opaque color take the color.
	CBZW  R6, rect_skip
	CBZ   R16, rect_mix
	ADDW  $1, R6, R14
	CBNZW R14, rect_mix
	VST1.P [V6.B16], 16(R12)
	SUB   $4, R2
	B     rect_quad

rect_skip:
	ADD   $16, R12
	SUB   $4, R2
	B     rect_quad

rect_mix:
	VMOV  R6, V0.S[0]
	VZIP1 V0.B16, V0.B16, V0.B16
	VZIP1 V0.H8, V0.H8, V0.H8      // each mask byte four times
	VUMULL  V5.B8, V0.B8, V1.H8
	VUMULL2 V5.B16, V0.B16, V2.H8
	VADD  V8.H8, V1.H8, V1.H8
	VADD  V8.H8, V2.H8, V2.H8
	VUSRA $8, V1.H8, V1.H8
	VUSRA $8, V2.H8, V2.H8
	VSHRN  $8, V1.H8, V3.B8
	VSHRN2 $8, V2.H8, V3.B16       // a
	VNOT  V3.B16, V4.B16           // 255 - a
	VLD1  (R12), [V10.B16]
	VUMULL  V3.B8, V6.B8, V1.H8    // c * a
	VUMULL2 V3.B16, V6.B16, V2.H8
	VUMLAL  V4.B8, V10.B8, V1.H8   // + d * (255 - a)
	VUMLAL2 V4.B16, V10.B16, V2.H8
	VADD  V8.H8, V1.H8, V1.H8
	VADD  V8.H8, V2.H8, V2.H8
	VUSRA $8, V1.H8, V1.H8
	VUSRA $8, V2.H8, V2.H8
	VSHRN  $8, V1.H8, V11.B8
	VSHRN2 $8, V2.H8, V11.B16
	VST1.P [V11.B16], 16(R12)
	SUB   $4, R2
	B     rect_quad

rect_tail:
	CBZ   R2, rect_next
	MOVBU.P 1(R13), R6
	CBZW  R6, rect_tskip
	VDUP  R6, V0.B16               // the mask byte in every lane
	VUMULL V5.B8, V0.B8, V1.H8
	VADD  V8.H8, V1.H8, V1.H8
	VUSRA $8, V1.H8, V1.H8
	VSHRN $8, V1.H8, V3.B8         // a
	VNOT  V3.B16, V4.B16           // 255 - a
	MOVWU (R12), R6
	VMOV  R6, V10.S[0]
	VUMULL V3.B8, V6.B8, V1.H8     // c * a
	VUMLAL V4.B8, V10.B8, V1.H8    // + d * (255 - a)
	VADD  V8.H8, V1.H8, V1.H8
	VUSRA $8, V1.H8, V1.H8
	VSHRN $8, V1.H8, V11.B8
	VMOV  V11.S[0], R6
	MOVW.P R6, 4(R12)
	SUB   $1, R2
	B     rect_tail

rect_tskip:
	ADD   $4, R12
	SUB   $1, R2
	B     rect_tail

rect_next:
	ADD   R7, R0
	ADD   R9, R1
	SUB   $1, R11
	B     rect_row

rect_done:
	RET

// func boxRow1(dst, pad *byte, n, l, r int, k uint32, sum *[4]uint32)
TEXT ·boxRow1(SB), NOSPLIT, $0-56
	MOVD  dst+0(FP), R0
	MOVD  pad+8(FP), R1
	MOVD  n+16(FP), R2
	MOVD  l+24(FP), R3
	MOVD  r+32(FP), R4
	MOVWU k+40(FP), R5
	MOVD  sum+48(FP), R6
	ADD   R3, R4, R7
	ADD   $1, R7, R7
	ADD   R7<<2, R1, R7    // the pixel each step adds
	ADD   $4, R1, R8       // the one it drops
	VLD1  (R6), [V0.S4]    // the sums
	VDUP  R5, V6.S4
	MOVW  $0x800000, R9
	VDUP  R9, V5.S4

brow_loop:
	CBZ   R2, brow_done
	MOVWU.P 4(R7), R9
	VMOV  R9, V1.S[0]
	VUSHLL $0, V1.B8, V1.H8
	VUSHLL $0, V1.H4, V1.S4
	VADD  V1.S4, V0.S4, V0.S4
	VMUL  V6.S4, V0.S4, V2.S4
	VADD  V5.S4, V2.S4, V2.S4
	VUSHR $24, V2.S4, V2.S4
	VXTN  V2.S4, V2.H4
	VXTN  V2.H8, V2.B8
	VMOV  V2.S[0], R9
	MOVW.P R9, 4(R0)
	MOVWU.P 4(R8), R9
	VMOV  R9, V1.S[0]
	VUSHLL $0, V1.B8, V1.H8
	VUSHLL $0, V1.H4, V1.S4
	VSUB  V1.S4, V0.S4, V0.S4
	SUB   $1, R2
	B     brow_loop

brow_done:
	VST1  [V0.S4], (R6)
	RET

// func boxCol1(acc *uint32, in, old, out *byte, n int, k uint32)
TEXT ·boxCol1(SB), NOSPLIT, $0-44
	MOVD  acc+0(FP), R0
	MOVD  in+8(FP), R1
	MOVD  old+16(FP), R2
	MOVD  out+24(FP), R3
	MOVD  n+32(FP), R4
	MOVWU k+40(FP), R5
	VDUP  R5, V6.S4
	MOVW  $0x800000, R9
	VDUP  R9, V5.S4

bcol_loop:
	CBZ   R4, bcol_done
	VLD1.P 16(R1), [V0.B16]
	VUSHLL  $0, V0.B8, V1.H8
	VUSHLL2 $0, V0.B16, V2.H8
	VUSHLL  $0, V1.H4, V16.S4
	VUSHLL2 $0, V1.H8, V17.S4
	VUSHLL  $0, V2.H4, V18.S4
	VUSHLL2 $0, V2.H8, V19.S4
	VLD1  (R0), [V20.S4, V21.S4, V22.S4, V23.S4]
	VADD  V16.S4, V20.S4, V20.S4
	VADD  V17.S4, V21.S4, V21.S4
	VADD  V18.S4, V22.S4, V22.S4
	VADD  V19.S4, V23.S4, V23.S4
	VMUL  V6.S4, V20.S4, V24.S4
	VMUL  V6.S4, V21.S4, V25.S4
	VMUL  V6.S4, V22.S4, V26.S4
	VMUL  V6.S4, V23.S4, V27.S4
	VADD  V5.S4, V24.S4, V24.S4
	VADD  V5.S4, V25.S4, V25.S4
	VADD  V5.S4, V26.S4, V26.S4
	VADD  V5.S4, V27.S4, V27.S4
	VUSHR $24, V24.S4, V24.S4
	VUSHR $24, V25.S4, V25.S4
	VUSHR $24, V26.S4, V26.S4
	VUSHR $24, V27.S4, V27.S4
	VXTN  V24.S4, V28.H4
	VXTN2 V25.S4, V28.H8
	VXTN  V26.S4, V29.H4
	VXTN2 V27.S4, V29.H8
	VXTN  V28.H8, V30.B8
	VXTN2 V29.H8, V30.B16
	VST1.P [V30.B16], 16(R3)
	VLD1.P 16(R2), [V0.B16]
	VUSHLL  $0, V0.B8, V1.H8
	VUSHLL2 $0, V0.B16, V2.H8
	VUSHLL  $0, V1.H4, V16.S4
	VUSHLL2 $0, V1.H8, V17.S4
	VUSHLL  $0, V2.H4, V18.S4
	VUSHLL2 $0, V2.H8, V19.S4
	VSUB  V16.S4, V20.S4, V20.S4
	VSUB  V17.S4, V21.S4, V21.S4
	VSUB  V18.S4, V22.S4, V22.S4
	VSUB  V19.S4, V23.S4, V23.S4
	VST1.P [V20.S4, V21.S4, V22.S4, V23.S4], 64(R0)
	SUB   $16, R4
	B     bcol_loop

bcol_done:
	RET

// func colorMatrix1(px *byte, n int, cols *int32)
TEXT ·colorMatrix1(SB), NOSPLIT, $0-24
	MOVD  px+0(FP), R0
	MOVD  n+8(FP), R1
	MOVD  cols+16(FP), R2
	VLD1.P 64(R2), [V8.S4, V9.S4, V10.S4, V11.S4] // the matrix's columns
	VLD1  (R2), [V12.S4]   // the offsets, with the rounding
	MOVD  $·invAlpha(SB), R3
	MOVW  $0x8000, R4
	VDUP  R4, V6.S4
	MOVW  $255, R4
	VDUP  R4, V5.S4
	MOVW  $128, R4
	VDUP  R4, V15.H8
	MOVW  $255, R7

cm_loop:
	CBZ   R1, cm_done
	MOVWU (R0), R4
	LSR   $24, R4, R5      // a
	MOVWU (R3)(R5<<2), R6  // 255/a
	VMOV  R4, V0.S[0]
	VUSHLL $0, V0.B8, V0.H8
	VUSHLL $0, V0.H4, V0.S4
	VDUP  R6, V1.S4
	VMUL  V1.S4, V0.S4, V0.S4
	VADD  V6.S4, V0.S4, V0.S4
	VUSHR $16, V0.S4, V0.S4
	VUMIN V5.S4, V0.S4, V0.S4
	VMOV  R5, V0.S[3]      // straight r, g, b and a
	VDUP  V0.S[0], V1.S4
	VMUL  V8.S4, V1.S4, V1.S4
	VDUP  V0.S[1], V2.S4
	VMUL  V9.S4, V2.S4, V2.S4
	VADD  V2.S4, V1.S4, V1.S4
	VDUP  V0.S[2], V2.S4
	VMUL  V10.S4, V2.S4, V2.S4
	VADD  V2.S4, V1.S4, V1.S4
	VDUP  V0.S[3], V2.S4
	VMUL  V11.S4, V2.S4, V2.S4
	VADD  V2.S4, V1.S4, V1.S4
	VADD  V12.S4, V1.S4, V1.S4
	VSSHR $12, V1.S4, V1.S4
	VSQXTN  V1.S4, V1.H4
	VSQXTUN V1.H8, V1.B8   // clamped to levels
	VDUP  V1.B[3], V2.B8
	VMOV  R7, V2.B[3]      // a', a', a', 255
	VUMULL V2.B8, V1.B8, V3.H8
	VADD  V15.H8, V3.H8, V3.H8
	VUSRA $8, V3.H8, V3.H8
	VSHRN $8, V3.H8, V3.B8 // premultiplied
	VMOV  V3.S[0], R4
	MOVW.P R4, 4(R0)
	SUB   $1, R1
	B     cm_loop

cm_done:
	RET

// ADDHN Vd.8B, Vn.8H, Vm.8H: the high bytes of the sums.
#define ADDHN(n, m, d) WORD $(0x0E204000 | (m)<<16 | (n)<<5 | (d))

// BLIT0 is blitAntiH over eight pixels, by channel planes: d in V0-V3,
// coverage m in V16, into V4-V7. With s = m+1 and q = ca*s>>8, its
// p*s>>8 + d*(256-q)>>8 is (p*m+p)>>8 + d - (d*q+255)>>8, all products
// of bytes, and for alpha, whose p is ca, q + d - (d*q+255)>>8.
#define BLIT0 \
	VUMULL V16.B8, V23.B8, V18.H8; \
	ADDHN(18, 27, 19); \
	VUMULL V16.B8, V20.B8, V8.H8; \
	ADDHN(8, 24, 8); \
	VUMULL V0.B8, V19.B8, V9.H8; \
	ADDHN(9, 30, 9); \
	VSUB V9.B8, V0.B8, V4.B8; \
	VADD V8.B8, V4.B8, V4.B8; \
	VUMULL V16.B8, V21.B8, V10.H8; \
	ADDHN(10, 25, 10); \
	VUMULL V1.B8, V19.B8, V11.H8; \
	ADDHN(11, 30, 11); \
	VSUB V11.B8, V1.B8, V5.B8; \
	VADD V10.B8, V5.B8, V5.B8; \
	VUMULL V16.B8, V22.B8, V12.H8; \
	ADDHN(12, 26, 12); \
	VUMULL V2.B8, V19.B8, V13.H8; \
	ADDHN(13, 30, 13); \
	VSUB V13.B8, V2.B8, V6.B8; \
	VADD V12.B8, V6.B8, V6.B8; \
	VUMULL V3.B8, V19.B8, V15.H8; \
	ADDHN(15, 30, 15); \
	VSUB V15.B8, V3.B8, V7.B8; \
	VADD V19.B8, V7.B8, V7.B8

// BLIT1 is blitAntiH2's opaque blend into V8, V10, V12, V14: with s =
// m+m>>7, p*s + d*(256-s) is p*m + d*(255-m) + (m < 128 ? d : p).
#define BLIT1 \
	VNOT V16.B16, V28.B16; \
	VSSHR $7, V16.B8, V29.B8; \
	VUMULL V16.B8, V20.B8, V8.H8; \
	VUMLAL V28.B8, V0.B8, V8.H8; \
	VORR V0.B16, V0.B16, V9.B16; \
	VBIT V29.B8, V20.B8, V9.B8; \
	VUADDW V9.B8, V8.H8, V8.H8; \
	VSHRN $8, V8.H8, V8.B8; \
	VUMULL V16.B8, V21.B8, V10.H8; \
	VUMLAL V28.B8, V1.B8, V10.H8; \
	VORR V1.B16, V1.B16, V11.B16; \
	VBIT V29.B8, V21.B8, V11.B8; \
	VUADDW V11.B8, V10.H8, V10.H8; \
	VSHRN $8, V10.H8, V10.B8; \
	VUMULL V16.B8, V22.B8, V12.H8; \
	VUMLAL V28.B8, V2.B8, V12.H8; \
	VORR V2.B16, V2.B16, V13.B16; \
	VBIT V29.B8, V22.B8, V13.B8; \
	VUADDW V13.B8, V12.H8, V12.H8; \
	VSHRN $8, V12.H8, V12.B8; \
	VUMULL V16.B8, V23.B8, V14.H8; \
	VUMLAL V28.B8, V3.B8, V14.H8; \
	VORR V3.B16, V3.B16, V15.B16; \
	VBIT V29.B8, V23.B8, V15.B8; \
	VUADDW V15.B8, V14.H8, V14.H8; \
	VSHRN $8, V14.H8, V14.B8

// BLIT2 is its translucent one: with ds its scale of d, 2..256, and e =
// 256-ds, p*s + d*ds is p + 256*d + p*m - d*e.
#define BLIT2 \
	VADD V27.H8, V18.H8, V10.H8; \
	VNOT V10.B16, V10.B16; \
	VUSHR $8, V10.H8, V11.H8; \
	VAND V30.B16, V10.B16, V10.B16; \
	VADD V11.H8, V10.H8, V10.H8; \
	VUSHR $8, V10.H8, V10.H8; \
	VADD V11.H8, V10.H8, V10.H8; \
	VXTN V10.H8, V28.B8; \
	VNEG V28.B8, V28.B8; \
	VZIP1 V0.B16, V20.B16, V8.B16; \
	VUMLAL V16.B8, V20.B8, V8.H8; \
	VUMLSL V28.B8, V0.B8, V8.H8; \
	VSHRN $8, V8.H8, V8.B8; \
	VZIP1 V1.B16, V21.B16, V10.B16; \
	VUMLAL V16.B8, V21.B8, V10.H8; \
	VUMLSL V28.B8, V1.B8, V10.H8; \
	VSHRN $8, V10.H8, V10.B8; \
	VZIP1 V2.B16, V22.B16, V12.B16; \
	VUMLAL V16.B8, V22.B8, V12.H8; \
	VUMLSL V28.B8, V2.B8, V12.H8; \
	VSHRN $8, V12.H8, V12.B8; \
	VZIP1 V3.B16, V23.B16, V14.B16; \
	VUMLAL V16.B8, V23.B8, V14.H8; \
	VUMLSL V28.B8, V3.B8, V14.H8; \
	VSHRN $8, V14.H8, V14.B8

// PICK takes the second blend where two, V17, marks a pixel.
#define PICK \
	VCMTST V17.B8, V17.B8, V17.B8; \
	VBIT V17.B8, V8.B8, V4.B8; \
	VBIT V17.B8, V10.B8, V5.B8; \
	VBIT V17.B8, V12.B8, V6.B8; \
	VBIT V17.B8, V14.B8, V7.B8

// BLITMARKED blends the pixels that two, in R6 and V17, marks with mode
// R5, or skips to done if it marks none.
#define BLITMARKED(two, pick, done) \
	CBZ  R6, done; \
	CMPW $1, R5; \
	BNE  two; \
	BLIT1; \
	B    pick; \
two: \
	BLIT2; \
pick: \
	PICK

// func blit4(dst, mask, two *byte, n int, pm, mode uint32)
// Eight pixels at a time, and the last four, as channel planes.
TEXT ·blit4(SB), NOSPLIT, $0-40
	MOVD  dst+0(FP), R0
	MOVD  mask+8(FP), R1
	MOVD  two+16(FP), R2
	MOVD  n+24(FP), R3
	MOVWU pm+32(FP), R4
	MOVWU mode+36(FP), R5
	VMOV  R4, V19.S[0]
	VDUP  V19.B[0], V20.B16
	VUXTL V20.B8, V24.H8
	VDUP  V19.B[1], V21.B16
	VUXTL V21.B8, V25.H8
	VDUP  V19.B[2], V22.B16
	VUXTL V22.B8, V26.H8
	VDUP  V19.B[3], V23.B16
	VUXTL V23.B8, V27.H8
	VMOVI $255, V30.B16
	VUXTL V30.B8, V30.H8

blit_loop:
	CMP   $8, R3
	BLT   blit_tail
	VLD4  (R0), [V0.B8, V1.B8, V2.B8, V3.B8]
	MOVD.P 8(R1), R7
	VMOV  R7, V16.D[0]
	BLIT0
	CBZW  R5, blit_store
	MOVD.P 8(R2), R6
	VMOV  R6, V17.D[0]
	BLITMARKED(blit_two, blit_pick, blit_store)

blit_store:
	VST4.P [V4.B8, V5.B8, V6.B8, V7.B8], 32(R0)
	SUB   $8, R3
	B     blit_loop

blit_tail:
	CBZ   R3, blit_done
	VLD1  (R0), [V9.B16]
	VUZP1 V9.B16, V9.B16, V10.B16
	VUZP2 V9.B16, V9.B16, V11.B16
	VUZP1 V10.B16, V10.B16, V0.B16
	VUZP2 V10.B16, V10.B16, V2.B16
	VUZP1 V11.B16, V11.B16, V1.B16
	VUZP2 V11.B16, V11.B16, V3.B16
	MOVWU (R1), R7
	VMOV  R7, V16.S[0]
	BLIT0
	CBZW  R5, blit_tailstore
	MOVWU (R2), R6
	VMOV  R6, V17.S[0]
	BLITMARKED(blit_tailtwo, blit_tailpick, blit_tailstore)

blit_tailstore:
	VZIP1 V6.B16, V4.B16, V9.B16
	VZIP1 V7.B16, V5.B16, V10.B16
	VZIP1 V10.B16, V9.B16, V11.B16
	VST1  [V11.B16], (R0)

blit_done:
	RET

// func span4(dst *byte, n int, pm uint32)
TEXT ·span4(SB), NOSPLIT, $0-20
	MOVD  dst+0(FP), R0
	MOVD  n+8(FP), R1
	MOVWU pm+16(FP), R2
	VDUP  R2, V31.S4
	VUXTL V31.B8, V31.H8         // pm as halfwords
	LSRW  $24, R2, R3
	MOVW  $256, R4
	SUBW  R3, R4, R4
	VDUP  R4, V30.H8             // 256 - ca

span_loop:
	CBZ   R1, span_done
	VLD1  (R0), [V0.B16]
	VUXTL2 V0.B16, V1.H8
	VUXTL V0.B8, V0.H8
	VMUL  V30.H8, V0.H8, V0.H8
	VMUL  V30.H8, V1.H8, V1.H8
	VUSHR $8, V0.H8, V0.H8
	VUSHR $8, V1.H8, V1.H8
	VADD  V31.H8, V0.H8, V0.H8
	VADD  V31.H8, V1.H8, V1.H8
	VXTN  V0.H8, V0.B8
	VXTN2 V1.H8, V0.B16
	VST1.P [V0.B16], 16(R0)
	SUB   $4, R1
	B     span_loop

span_done:
	RET

// RESTOREHEAD loads 4 pixels of src into V0 and, unless none has alpha,
// dst into V10 and src times scale, V5, into V1 and V2, words.
#define RESTOREHEAD(skip) \
	VLD1.P 16(R1), [V0.B16]; \
	VMOV   V0.D[0], R6; \
	VMOV   V0.D[1], R7; \
	ORR    R7, R6, R6; \
	TST    $0xff000000ff000000, R6; \
	BEQ    skip; \
	VLD1   (R0), [V10.B16]; \
	VUXTL  V0.B8, V1.H8; \
	VUXTL2 V0.B16, V2.H8; \
	VMUL   V5.H8, V1.H8, V1.H8; \
	VMUL   V5.H8, V2.H8, V2.H8

// RESTORETAIL stores V3 to dst, but dst's own pixels where src has no
// alpha.
#define RESTORETAIL \
	VUSHR  $24, V0.S4, V15.S4; \
	VCMEQ  V7.S4, V15.S4, V15.S4; \
	VBIT   V15.B16, V10.B16, V3.B16; \
	VST1.P [V3.B16], 16(R0); \
	SUB    $4, R2

// RESTOREARGS puts scale, R3, in every word of V5, and the index that
// spreads each pixel's word 3 over its four in V6.
#define RESTOREARGS \
	VDUP  R3, V5.H8; \
	MOVD  $0x0706070607060706, R4; \
	VMOV  R4, V6.D[0]; \
	MOVD  $0x0f0e0f0e0f0e0f0e, R4; \
	VMOV  R4, V6.D[1]; \
	VEOR  V7.B16, V7.B16, V7.B16

// func restoreSaved4(dst, src *byte, n int, scale uint32)
TEXT ·restoreSaved4(SB), NOSPLIT, $0-28
	MOVD  dst+0(FP), R0
	MOVD  src+8(FP), R1
	MOVD  n+16(FP), R2
	MOVWU scale+24(FP), R3
	RESTOREARGS

saved_loop:
	CBZ    R2, saved_done
	RESTOREHEAD(saved_skip)
	VTBL   V6.B16, [V1.B16], V3.B16
	VTBL   V6.B16, [V2.B16], V4.B16
	VNOT   V3.B16, V3.B16 // 0xffff less the scaled alpha
	VNOT   V4.B16, V4.B16
	VUSHR  $8, V3.H8, V11.H8
	VUSHR  $8, V4.H8, V12.H8
	VUHADD V11.H8, V3.H8, V3.H8 // (p + p>>8) >> 8 without carrying out
	VUHADD V12.H8, V4.H8, V4.H8
	VUSHR  $7, V3.H8, V3.H8
	VUSHR  $7, V4.H8, V4.H8
	VUXTL  V10.B8, V13.H8
	VUXTL2 V10.B16, V14.H8
	VMLA   V3.H8, V13.H8, V1.H8
	VMLA   V4.H8, V14.H8, V2.H8
	VSHRN  $8, V1.H8, V3.B8
	VSHRN2 $8, V2.H8, V3.B16
	RESTORETAIL
	B      saved_loop

saved_skip:
	ADD $16, R0
	SUB $4, R2
	B   saved_loop

saved_done:
	RET

// func restoreScaled4(dst, src *byte, n int, scale uint32)
TEXT ·restoreScaled4(SB), NOSPLIT, $0-28
	MOVD  dst+0(FP), R0
	MOVD  src+8(FP), R1
	MOVD  n+16(FP), R2
	MOVWU scale+24(FP), R3
	RESTOREARGS
	MOVW $256, R4
	VDUP R4, V9.H8

scaled_loop:
	CBZ    R2, scaled_done
	RESTOREHEAD(scaled_skip)
	VUSHR  $8, V1.H8, V1.H8
	VUSHR  $8, V2.H8, V2.H8
	VTBL   V6.B16, [V1.B16], V3.B16
	VTBL   V6.B16, [V2.B16], V4.B16
	VSUB   V3.H8, V9.H8, V3.H8
	VSUB   V4.H8, V9.H8, V4.H8
	VUXTL  V10.B8, V13.H8
	VUXTL2 V10.B16, V14.H8
	VMUL   V3.H8, V13.H8, V13.H8
	VMUL   V4.H8, V14.H8, V14.H8
	VUSRA  $8, V13.H8, V1.H8
	VUSRA  $8, V14.H8, V2.H8
	VXTN   V1.H8, V3.B8
	VXTN2  V2.H8, V3.B16
	RESTORETAIL
	B      scaled_loop

scaled_skip:
	ADD $16, R0
	SUB $4, R2
	B   scaled_loop

scaled_done:
	RET

// func restoreSurface4(dst, src *byte, n int, scale uint32)
TEXT ·restoreSurface4(SB), NOSPLIT, $0-28
	MOVD  dst+0(FP), R0
	MOVD  src+8(FP), R1
	MOVD  n+16(FP), R2
	MOVWU scale+24(FP), R3
	RESTOREARGS
	MOVW $255, R4
	VDUP R4, V9.H8
	MOVW $128, R4
	VDUP R4, V8.H8

surface_loop:
	CBZ    R2, surface_done
	RESTOREHEAD(surface_skip)
	VUSHR  $8, V1.H8, V1.H8
	VUSHR  $8, V2.H8, V2.H8
	VTBL   V6.B16, [V1.B16], V3.B16
	VTBL   V6.B16, [V2.B16], V4.B16
	VSUB   V3.H8, V9.H8, V3.H8
	VSUB   V4.H8, V9.H8, V4.H8
	VUXTL  V10.B8, V13.H8
	VUXTL2 V10.B16, V14.H8
	VMUL   V3.H8, V13.H8, V13.H8
	VMUL   V4.H8, V14.H8, V14.H8
	VADD   V8.H8, V13.H8, V13.H8 // div255: x+128, plus its >>8, >>8
	VADD   V8.H8, V14.H8, V14.H8
	VUSRA  $8, V13.H8, V13.H8
	VUSRA  $8, V14.H8, V14.H8
	VUSRA  $8, V13.H8, V1.H8
	VUSRA  $8, V14.H8, V2.H8
	VXTN   V1.H8, V3.B8
	VXTN2  V2.H8, V3.B16
	RESTORETAIL
	B      surface_loop

surface_skip:
	ADD $16, R0
	SUB $4, R2
	B   surface_loop

surface_done:
	RET

// CMOUT sets out's bytes 0-3 to output channel k's level for 4 pixels: the
// straight r, g, b and a in V3, V4, V5 and V1 by the matrix's row k, from
// V9+k on, plus its offset, V25+k, >>12, clamped to 0..255 as the
// saturating narrows clamp.
#define CMOUT(cr, cg, cb, ca, off, out) \
	VMOV    off.B16, V6.B16; \
	VMLA    cr.S4, V3.S4, V6.S4; \
	VMLA    cg.S4, V4.S4, V6.S4; \
	VMLA    cb.S4, V5.S4, V6.S4; \
	VMLA    ca.S4, V1.S4, V6.S4; \
	VSSHR   $12, V6.S4, V6.S4; \
	VSQXTUN V6.S4, V6.H4; \
	VUQXTN  V6.H8, out.B8

// CMUNPREM unpremultiplies channel reg by 255/a in V2: reg*inv+2^15 >> 16,
// at most 255.
#define CMUNPREM(reg) \
	VMUL  V2.S4, reg.S4, reg.S4; \
	VADD  V30.S4, reg.S4, reg.S4; \
	VUSHR $16, reg.S4, reg.S4; \
	VUMIN V29.S4, reg.S4, reg.S4

// CMPREM premultiplies level bytes reg by the alpha in V7: div255(reg*a).
#define CMPREM(reg) \
	VUMULL V7.B8, reg.B8, reg.H8; \
	VADD   V31.H8, reg.H8, reg.H8; \
	VUSRA  $8, reg.H8, reg.H8; \
	VSHRN  $8, reg.H8, reg.B8

// CMINV sets lane i of V2 to 255/a for lane i's a in V1.
#define CMINV(i) \
	VMOV  V1.S[i], R4; \
	MOVWU (R3)(R4<<2), R4; \
	VMOV  R4, V2.S[i]

// func colorMatrixBlock(px *byte, n int, cols *int32, pairs *uint32)
// 4 pixels at a time, each channel in a vector's words; pairs is not
// used. 255/a is looked up a lane at a time unless the 4 alphas are one.
TEXT ·colorMatrixBlock(SB), NOSPLIT, $0-32
	MOVD    px+0(FP), R0
	MOVD    n+8(FP), R1
	MOVD    cols+16(FP), R2
	VLD1R.P 4(R2), [V9.S4] // the coefficients, input channel by input channel
	VLD1R.P 4(R2), [V10.S4]
	VLD1R.P 4(R2), [V11.S4]
	VLD1R.P 4(R2), [V12.S4]
	VLD1R.P 4(R2), [V13.S4]
	VLD1R.P 4(R2), [V14.S4]
	VLD1R.P 4(R2), [V15.S4]
	VLD1R.P 4(R2), [V16.S4]
	VLD1R.P 4(R2), [V17.S4]
	VLD1R.P 4(R2), [V18.S4]
	VLD1R.P 4(R2), [V19.S4]
	VLD1R.P 4(R2), [V20.S4]
	VLD1R.P 4(R2), [V21.S4]
	VLD1R.P 4(R2), [V22.S4]
	VLD1R.P 4(R2), [V23.S4]
	VLD1R.P 4(R2), [V24.S4]
	VLD1R.P 4(R2), [V25.S4] // the offsets, with the rounding
	VLD1R.P 4(R2), [V26.S4]
	VLD1R.P 4(R2), [V27.S4]
	VLD1R   (R2), [V28.S4]
	MOVD    $·invAlpha(SB), R3
	MOVW    $255, R4
	VDUP    R4, V29.S4
	MOVW    $0x8000, R4
	VDUP    R4, V30.S4
	MOVW    $128, R4
	VDUP    R4, V31.H8

cmb_loop:
	CBZ    R1, cmb_done
	VLD1   (R0), [V0.S4]
	VUSHR  $24, V0.S4, V1.S4 // a
	VAND   V29.B16, V0.B16, V3.B16
	VUSHR  $8, V0.S4, V4.S4
	VAND   V29.B16, V4.B16, V4.B16
	VUSHR  $16, V0.S4, V5.S4
	VAND   V29.B16, V5.B16, V5.B16
	VDUP   V1.S[0], V2.S4
	VCMEQ  V1.S4, V2.S4, V2.S4
	VMOV   V2.D[0], R4
	VMOV   V2.D[1], R5
	AND    R4, R5, R4
	CMN    $1, R4
	BNE    cmb_lanes
	VMOV   V1.S[0], R4
	CMP    $255, R4
	BEQ    cmb_straight // as 255/255 leaves levels
	MOVWU  (R3)(R4<<2), R4
	VDUP   R4, V2.S4
	B      cmb_unprem

cmb_lanes:
	CMINV(0)
	CMINV(1)
	CMINV(2)
	CMINV(3)

cmb_unprem:
	CMUNPREM(V3)
	CMUNPREM(V4)
	CMUNPREM(V5)

cmb_straight:
	CMOUT(V12, V16, V20, V24, V28, V7)
	CMOUT(V9, V13, V17, V21, V25, V8)
	CMOUT(V10, V14, V18, V22, V26, V2)
	CMOUT(V11, V15, V19, V23, V27, V0)
	CMPREM(V8)
	CMPREM(V2)
	CMPREM(V0)
	VZIP1  V2.B8, V8.B8, V3.B8
	VZIP1  V7.B8, V0.B8, V4.B8
	VZIP1  V4.H8, V3.H8, V5.H8
	VST1.P [V5.B16], 16(R0)
	SUB    $4, R1
	B      cmb_loop

cmb_done:
	RET

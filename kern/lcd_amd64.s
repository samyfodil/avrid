#include "textflag.h"

// Each pixel's three coverage bytes into a dword: pixels 0-3 from the
// first 16 bytes, 4-7 from the 16 from byte 8.
DATA lcdSplit<>+0(SB)/8, $0x8005040380020100
DATA lcdSplit<>+8(SB)/8, $0x800b0a0980080706
DATA lcdSplit<>+16(SB)/8, $0x8009080780060504
DATA lcdSplit<>+24(SB)/8, $0x800f0e0d800c0b0a
GLOBL lcdSplit<>(SB), RODATA|NOPTR, $32

DATA lcdLanes<>+0(SB)/8, $0x0000000100000000
DATA lcdLanes<>+8(SB)/8, $0x0000000300000002
DATA lcdLanes<>+16(SB)/8, $0x0000000500000004
DATA lcdLanes<>+24(SB)/8, $0x0000000700000006
GLOBL lcdLanes<>(SB), RODATA|NOPTR, $32

// func blendLCDRows(dst *byte, dstride int, mask *byte, mstride, w, h int, color uint32, scale *[3][256]uint8)
TEXT ·blendLCDRows(SB), NOSPLIT, $0-64
	MOVQ    dst+0(FP), DI
	MOVQ    dstride+8(FP), SI
	MOVQ    mask+16(FP), R8
	MOVQ    mstride+24(FP), R9
	MOVQ    w+32(FP), R10
	MOVQ    h+40(FP), R11
	MOVL    color+48(FP), R12
	MOVQ    scale+56(FP), AX
	VMOVD   R12, X13
	VPBROADCASTD X13, X13
	VPMOVZXBW X13, Y13 // the color's channels as words, 4 pixels
	VMOVDQU lcdSplit<>(SB), Y15
	VMOVDQU lcdLanes<>(SB), Y12
	VPCMPEQD Y14, Y14, Y14
	VPSRLD  $24, Y14, Y14 // 0xff

lcd_row:
	TESTQ R11, R11
	JZ    lcd_done
	MOVQ  DI, CX
	MOVQ  R8, DX
	MOVQ  R10, BX

lcd_block:
	VMOVDQU (DX), X0
	VINSERTI128 $1, 8(DX), Y0, Y0
	VPSHUFB Y15, Y0, Y0 // c0 | c1<<8 | c2<<16 per pixel
	VPAND   Y14, Y0, Y1
	VPSRLD  $8, Y0, Y2
	VPAND   Y14, Y2, Y2
	VPSRLD  $16, Y0, Y3
	VPCMPEQD Y4, Y4, Y4
	VPGATHERDD Y4, (AX)(Y1*1), Y5
	VPCMPEQD Y4, Y4, Y4
	VPGATHERDD Y4, 256(AX)(Y2*1), Y6
	VPCMPEQD Y4, Y4, Y4
	VPGATHERDD Y4, 509(AX)(Y3*1), Y7 // ending at the byte, inside the tables
	VPAND   Y14, Y5, Y5
	VPAND   Y14, Y6, Y6
	VPSRLD  $24, Y7, Y7
	VPSLLD  $8, Y6, Y6
	VPOR    Y6, Y5, Y5
	VPSLLD  $16, Y7, Y7
	VPOR    Y7, Y5, Y5 // the weights, alpha's 0
	VMOVDQU (CX), Y6
	VPMOVZXBW X6, Y7
	VEXTRACTI128 $1, Y6, X8
	VPMOVZXBW X8, Y8
	VPMOVZXBW X5, Y9
	VEXTRACTI128 $1, Y5, X10
	VPMOVZXBW X10, Y10
	VPSUBW  Y7, Y13, Y11
	VPMULLW Y9, Y11, Y11
	VPSRAW  $5, Y11, Y11
	VPADDW  Y7, Y11, Y11
	VPSUBW  Y8, Y13, Y9
	VPMULLW Y10, Y9, Y9
	VPSRAW  $5, Y9, Y9
	VPADDW  Y8, Y9, Y9
	VPACKUSWB Y9, Y11, Y11
	VPERMQ  $0xd8, Y11, Y11
	CMPQ    BX, $8
	JL      lcd_part
	VMOVDQU Y11, (CX)
	ADDQ    $32, CX
	ADDQ    $24, DX
	SUBQ    $8, BX
	JNZ     lcd_block
	JMP     lcd_next

lcd_part:
	VMOVQ   BX, X0
	VPBROADCASTD X0, Y0
	VPCMPGTD Y12, Y0, Y0
	VPMASKMOVD Y11, Y0, (CX)

lcd_next:
	ADDQ SI, DI
	ADDQ R9, R8
	DECQ R11
	JMP  lcd_row

lcd_done:
	VZEROUPPER
	RET

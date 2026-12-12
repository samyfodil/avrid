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

// Byte 0 of each dword into all four, and word 3 of each 8 bytes into all
// four words.
DATA glyphAA<>+0(SB)/8, $0x0404040400000000
DATA glyphAA<>+8(SB)/8, $0x0c0c0c0c08080808
DATA glyphAA<>+16(SB)/8, $0x0404040400000000
DATA glyphAA<>+24(SB)/8, $0x0c0c0c0c08080808
GLOBL glyphAA<>(SB), RODATA|NOPTR, $32

DATA glyphA<>+0(SB)/8, $0x0706070607060706
DATA glyphA<>+8(SB)/8, $0x0f0e0f0e0f0e0f0e
DATA glyphA<>+16(SB)/8, $0x0706070607060706
DATA glyphA<>+24(SB)/8, $0x0f0e0f0e0f0e0f0e
GLOBL glyphA<>(SB), RODATA|NOPTR, $32

// func blendGlyphRows(dst *byte, dstride int, mask *byte, mstride, w, h int, s uint32, gamma *[260]byte)
TEXT ·blendGlyphRows(SB), NOSPLIT, $0-64
	MOVQ    dst+0(FP), DI
	MOVQ    dstride+8(FP), SI
	MOVQ    mask+16(FP), R8
	MOVQ    mstride+24(FP), R9
	MOVQ    w+32(FP), R10
	MOVQ    h+40(FP), R11
	MOVL    s+48(FP), R12
	MOVQ    gamma+56(FP), AX
	VMOVD   R12, X14
	VPBROADCASTD X14, X14
	VPMOVZXBW X14, Y14 // the color's channels as words, 4 pixels
	VMOVDQU glyphAA<>(SB), Y13
	VMOVDQU glyphA<>(SB), Y10
	VPCMPEQW Y12, Y12, Y12
	VPSRLW  $15, Y12, Y12 // 1
	VPSLLW  $8, Y12, Y11 // 256
	VPCMPEQW Y9, Y9, Y9
	VPSRLW  $8, Y9, Y9 // 0xff
	VPCMPEQD Y15, Y15, Y15
	VPSRLD  $24, Y15, Y15

glyph_row:
	TESTQ R11, R11
	JZ    glyph_done
	MOVQ  DI, CX
	MOVQ  R8, DX
	MOVQ  R10, BX

glyph_block:
	VPMOVZXBD (DX), Y0
	VPCMPEQD Y1, Y1, Y1
	VPGATHERDD Y1, (AX)(Y0*1), Y2
	VPAND   Y15, Y2, Y2
	VPSHUFB Y13, Y2, Y2
	VPMOVZXBW X2, Y3
	VEXTRACTI128 $1, Y2, X4
	VPMOVZXBW X4, Y4
	VPADDW  Y12, Y3, Y3
	VPADDW  Y12, Y4, Y4
	VPMULLW Y14, Y3, Y3
	VPSRLW  $8, Y3, Y3
	VPMULLW Y14, Y4, Y4
	VPSRLW  $8, Y4, Y4
	VPSHUFB Y10, Y3, Y5
	VPSUBW  Y5, Y11, Y5
	VPSHUFB Y10, Y4, Y6
	VPSUBW  Y6, Y11, Y6
	VMOVDQU (CX), Y7
	VPMOVZXBW X7, Y8
	VEXTRACTI128 $1, Y7, X7
	VPMOVZXBW X7, Y7
	VPMULLW Y5, Y8, Y8
	VPSRLW  $8, Y8, Y8
	VPADDW  Y3, Y8, Y8
	VPAND   Y9, Y8, Y8
	VPMULLW Y6, Y7, Y7
	VPSRLW  $8, Y7, Y7
	VPADDW  Y4, Y7, Y7
	VPAND   Y9, Y7, Y7
	VPACKUSWB Y7, Y8, Y8
	VPERMQ  $0xd8, Y8, Y8
	CMPQ    BX, $8
	JL      glyph_part
	VMOVDQU Y8, (CX)
	ADDQ    $32, CX
	ADDQ    $8, DX
	SUBQ    $8, BX
	JNZ     glyph_block
	JMP     glyph_next

glyph_part:
	VMOVQ   BX, X0
	VPBROADCASTD X0, Y0
	VPCMPGTD lcdLanes<>(SB), Y0, Y0
	VPMASKMOVD Y8, Y0, (CX)

glyph_next:
	ADDQ SI, DI
	ADDQ R9, R8
	DECQ R11
	JMP  glyph_row

glyph_done:
	VZEROUPPER
	RET

// func lcdScale256(s, t *[256]uint8, a uint32)
// SSE2, 16 at a time: m = t>>3 + t>>7 in bytes, then m*a>>8 as the high
// word of (m<<8)*a, for the even bytes and the odd ones apart.
TEXT ·lcdScale256(SB), NOSPLIT, $0-20
	MOVQ       s+0(FP), DI
	MOVQ       t+8(FP), SI
	MOVL       a+16(FP), AX
	MOVQ       AX, X15
	PSHUFLW    $0, X15, X15
	PUNPCKLQDQ X15, X15
	MOVQ       $0x1f1f1f1f1f1f1f1f, AX
	MOVQ       AX, X13
	PUNPCKLQDQ X13, X13
	MOVQ       $0x0101010101010101, AX
	MOVQ       AX, X12
	PUNPCKLQDQ X12, X12
	MOVQ       $0xff00ff00ff00ff00, AX
	MOVQ       AX, X11
	PUNPCKLQDQ X11, X11
	MOVQ       $16, CX

ls_loop:
	MOVOU      (SI), X0
	MOVO       X0, X1
	PSRLW      $3, X1
	PAND       X13, X1
	PSRLW      $7, X0
	PAND       X12, X0
	PADDB      X1, X0
	MOVO       X0, X1
	PSLLW      $8, X1
	PAND       X11, X0
	PMULHUW    X15, X1
	PMULHUW    X15, X0
	PSLLW      $8, X0
	POR        X1, X0
	MOVOU      X0, (DI)
	ADDQ       $16, SI
	ADDQ       $16, DI
	DECQ       CX
	JNZ        ls_loop
	RET

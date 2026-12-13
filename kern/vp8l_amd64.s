#include "textflag.h"

// VP8L kernels, SSE2. A pixel is an ARGB word: bytes b, g, r, a.

// func vp8lRGBA16(dst *byte, src *uint32, n int)
TEXT ·vp8lRGBA16(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	SHRQ $3, CX
	MOVL $0xff00ff00, AX
	MOVQ AX, X6
	PSHUFL $0, X6, X6
	MOVL $0x00ff00ff, AX
	MOVQ AX, X7
	PSHUFL $0, X7, X7

rgba_loop:
	TESTQ CX, CX
	JZ    rgba_done
	MOVOU (SI), X0
	MOVOU 16(SI), X2
	MOVO  X0, X1
	MOVO  X2, X3
	PAND  X6, X0
	PAND  X6, X2
	PAND  X7, X1
	PAND  X7, X3
	PSHUFLW $0xb1, X1, X1 // r and b swap words
	PSHUFHW $0xb1, X1, X1
	PSHUFLW $0xb1, X3, X3
	PSHUFHW $0xb1, X3, X3
	POR   X1, X0
	POR   X3, X2
	MOVOU X0, (DI)
	MOVOU X2, 16(DI)
	ADDQ  $32, SI
	ADDQ  $32, DI
	DECQ  CX
	JMP   rgba_loop

rgba_done:
	RET

// Each channel c becomes (c*a*32897)>>16>>7 by PMULHUW, alpha times 255
// staying alpha.
//
// func vp8lPremul16(dst *byte, src *uint32, n int)
TEXT ·vp8lPremul16(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	SHRQ $2, CX
	PXOR X7, X7
	MOVL $0x80818081, AX
	MOVQ AX, X6
	PSHUFL $0, X6, X6 // 32897 per word
	MOVQ $0x00ff000000000000, AX
	MOVQ AX, X5
	PSHUFL $0x44, X5, X5 // 255 in each pixel's alpha word

premul_loop:
	TESTQ CX, CX
	JZ    premul_done
	MOVOU (SI), X0
	MOVO  X0, X1
	PUNPCKLBW X7, X0
	PUNPCKHBW X7, X1
	PSHUFLW $0xc6, X0, X0 // words r, g, b, a
	PSHUFHW $0xc6, X0, X0
	PSHUFLW $0xc6, X1, X1
	PSHUFHW $0xc6, X1, X1
	PSHUFLW $0xff, X0, X2
	PSHUFHW $0xff, X2, X2
	PSHUFLW $0xff, X1, X3
	PSHUFHW $0xff, X3, X3
	POR   X5, X2
	POR   X5, X3
	PMULLW X2, X0
	PMULLW X3, X1
	PMULHUW X6, X0
	PMULHUW X6, X1
	PSRLW $7, X0
	PSRLW $7, X1
	PACKUSWB X1, X0
	MOVOU X0, (DI)
	ADDQ  $16, SI
	ADDQ  $16, DI
	DECQ  CX
	JMP   premul_loop

premul_done:
	RET

// func vp8lAddGreen16(pix *uint32, n int)
TEXT ·vp8lAddGreen16(SB), NOSPLIT, $0-16
	MOVQ pix+0(FP), DI
	MOVQ n+8(FP), CX
	SHRQ $3, CX

green_loop:
	TESTQ CX, CX
	JZ    green_done
	MOVOU (DI), X0
	MOVOU 16(DI), X2
	MOVO  X0, X1
	MOVO  X2, X3
	PSRLW $8, X1 // words g, a
	PSRLW $8, X3
	PSHUFLW $0xa0, X1, X1 // words g, g
	PSHUFHW $0xa0, X1, X1
	PSHUFLW $0xa0, X3, X3
	PSHUFHW $0xa0, X3, X3
	PADDB X1, X0
	PADDB X3, X2
	MOVOU X0, (DI)
	MOVOU X2, 16(DI)
	ADDQ  $32, DI
	DECQ  CX
	JMP   green_loop

green_done:
	RET

// libwebp's SSE2 inverse: PMULHW of a channel c<<8 and a code m*8 is
// int8(c)*int8(m)>>5.
//
// func vp8lUncross4(row, codes *uint32, n, bits int)
TEXT ·vp8lUncross4(SB), NOSPLIT, $0-32
	MOVQ row+0(FP), DI
	MOVQ codes+8(FP), SI
	MOVQ n+16(FP), R9
	MOVQ bits+24(FP), CX
	XORQ R8, R8
	MOVL $0xff00ff00, AX
	MOVQ AX, X7
	PSHUFL $0, X7, X7

uncross_loop:
	CMPQ R8, R9
	JAE  uncross_done
	MOVQ R8, DX
	SHRQ CX, DX
	MOVL (SI)(DX*4), AX
	MOVBLSX AX, BX // green to red, high word
	SHLL $19, BX
	MOVL AX, DX
	SHRL $8, DX
	MOVBLSX DX, DX // green to blue, low word
	SHLL $3, DX
	ANDL $0xffff, DX
	ORL  DX, BX
	MOVQ BX, X5
	PSHUFL $0, X5, X5
	SHRL $16, AX
	MOVBLSX AX, AX // red to blue, high word
	SHLL $19, AX
	MOVQ AX, X6
	PSHUFL $0, X6, X6

	MOVOU (DI), X0
	MOVO  X0, X1
	PAND  X7, X1          // a, g
	PSHUFLW $0xa0, X1, X2 // g<<8 in both words
	PSHUFHW $0xa0, X2, X2
	PMULHW X5, X2
	PADDB X2, X0          // r', b'
	PSLLW $8, X0          // r'<<8, b'<<8
	MOVO  X0, X3
	PMULHW X6, X3         // red's delta in the high word
	PSRLL $8, X3
	PADDB X3, X0          // b'' in byte 1
	PSRLW $8, X0
	POR   X1, X0
	MOVOU X0, (DI)
	ADDQ  $16, DI
	ADDQ  $4, R8
	JMP   uncross_loop

uncross_done:
	RET

// AVG sets D to the bytewise average of A and D rounded down, PAVGB
// rounding up.
#define AVG(A, D) \
	MOVO  D, X3; \
	PXOR  A, X3; \
	PAND  X7, X3; \
	PAVGB A, D; \
	PSUBB X3, D

// The modes reading only the row above average two of its pixels, a and b
// (the same one for T, TR and TL), 4 at a time.
//
// func vp8lPredictUp(row, up *uint32, n, mode int)
TEXT ·vp8lPredictUp(SB), NOSPLIT, $0-32
	MOVQ row+0(FP), DI
	MOVQ up+8(FP), SI
	MOVQ n+16(FP), CX
	MOVQ mode+24(FP), AX
	MOVL $0x01010101, DX
	MOVQ DX, X7
	PSHUFL $0, X7, X7
	MOVQ SI, R10
	MOVQ SI, R11
	CMPQ AX, $2
	JEQ  up_t
	CMPQ AX, $3
	JEQ  up_tr
	CMPQ AX, $4
	JEQ  up_avg4
	CMPQ AX, $8
	JEQ  up_tl_t
	CMPQ AX, $9
	JEQ  up_t_tr
	MOVL $0xff000000, DX
	MOVQ DX, X6
	PSHUFL $0, X6, X6
	JMP  black4

up_t:
	ADDQ $4, R10
	ADDQ $4, R11
	JMP  up_avg4

up_tr:
	ADDQ $8, R10
	ADDQ $8, R11
	JMP  up_avg4

up_tl_t:
	ADDQ $4, R11
	JMP  up_avg4

up_t_tr:
	ADDQ $4, R10
	ADDQ $8, R11

up_avg4:
	CMPQ  CX, $4
	JLT   up_avg1
	MOVOU (R10), X1
	MOVOU (R11), X2
	AVG(X2, X1)
	MOVOU (DI), X0
	PADDB X1, X0
	MOVOU X0, (DI)
	ADDQ  $16, R10
	ADDQ  $16, R11
	ADDQ  $16, DI
	SUBQ  $4, CX
	JMP   up_avg4

up_avg1:
	TESTQ CX, CX
	JZ    up_done
	MOVL  (R10), X1
	MOVL  (R11), X2
	AVG(X2, X1)
	MOVL  (DI), X0
	PADDB X1, X0
	MOVL  X0, (DI)
	ADDQ  $4, R10
	ADDQ  $4, R11
	ADDQ  $4, DI
	DECQ  CX
	JMP   up_avg1

black4:
	CMPQ  CX, $4
	JLT   black1
	MOVOU (DI), X0
	PADDB X6, X0
	MOVOU X0, (DI)
	ADDQ  $16, DI
	SUBQ  $4, CX
	JMP   black4

black1:
	TESTQ CX, CX
	JZ    up_done
	MOVL  (DI), X0
	PADDB X6, X0
	MOVL  X0, (DI)
	ADDQ  $4, DI
	DECQ  CX
	JMP   black1

up_done:
	RET

// LEFTNEXT adds the prediction in X0 to the pixel, which becomes the next
// one's left.
#define LEFTNEXT(label) \
	MOVL  (DI), X1; \
	PADDB X1, X0; \
	MOVL  X0, (DI); \
	ADDQ  $4, SI; \
	ADDQ  $4, DI; \
	DECQ  CX; \
	JNZ   label; \
	RET

// The modes reading the left pixel go one pixel at a time, with the left in
// X0's low word and its other bytes zero.
//
// func vp8lPredictLeft(row, up *uint32, n, mode int, left uint32)
TEXT ·vp8lPredictLeft(SB), NOSPLIT, $0-36
	MOVQ row+0(FP), DI
	MOVQ up+8(FP), SI
	MOVQ n+16(FP), CX
	MOVQ mode+24(FP), AX
	MOVL left+32(FP), X0
	MOVL $0x01010101, DX
	MOVQ DX, X7
	PSHUFL $0, X7, X7
	PXOR X8, X8
	CMPQ AX, $1
	JEQ  left_1
	CMPQ AX, $5
	JEQ  left_5
	CMPQ AX, $6
	JEQ  left_6
	CMPQ AX, $7
	JEQ  left_7
	CMPQ AX, $10
	JEQ  left_10
	CMPQ AX, $11
	JEQ  left_11
	CMPQ AX, $12
	JEQ  left_12

left_13:
	MOVL 4(SI), X1
	AVG(X1, X0)
	MOVL (SI), X4
	PUNPCKLBW X8, X0
	PUNPCKLBW X8, X4
	MOVO  X0, X1
	PSUBW X4, X1
	MOVO  X1, X2
	PSRAW $15, X2
	PSUBW X2, X1
	PSRAW $1, X1 // (avg - TL)/2, rounded toward zero
	PADDW X1, X0
	PACKUSWB X8, X0
	LEFTNEXT(left_13)

left_1:
	LEFTNEXT(left_1)

left_5:
	MOVL 8(SI), X1
	AVG(X1, X0)
	MOVL 4(SI), X1
	AVG(X1, X0)
	LEFTNEXT(left_5)

left_6:
	MOVL (SI), X1
	AVG(X1, X0)
	LEFTNEXT(left_6)

left_7:
	MOVL 4(SI), X1
	AVG(X1, X0)
	LEFTNEXT(left_7)

left_10:
	MOVL (SI), X1
	AVG(X1, X0)
	MOVL 4(SI), X2
	MOVL 8(SI), X1
	AVG(X1, X2)
	AVG(X2, X0)
	LEFTNEXT(left_10)

left_11:
	MOVL (SI), X4
	MOVL 4(SI), X1
	MOVO X0, X5
	PSUBUSB X4, X5
	MOVO X4, X6
	PSUBUSB X0, X6
	POR  X6, X5
	PSADBW X8, X5 // |L-TL| summed
	MOVO X1, X6
	PSUBUSB X4, X6
	MOVO X4, X2
	PSUBUSB X1, X2
	POR  X2, X6
	PSADBW X8, X6 // |T-TL| summed
	MOVQ X5, R10
	MOVQ X6, R11
	MOVQ X1, R12
	MOVQ X0, R13
	CMPQ R10, R11
	CMOVQHI R13, R12
	MOVQ R12, X0
	LEFTNEXT(left_11)

left_12:
	MOVL (SI), X4
	MOVL 4(SI), X1
	PUNPCKLBW X8, X0
	PUNPCKLBW X8, X1
	PUNPCKLBW X8, X4
	PADDW X1, X0
	PSUBW X4, X0
	PACKUSWB X8, X0
	LEFTNEXT(left_12)

// byte i of each dword to byte 4*i of the vector's quarters, for planes
DATA vp8lPlanes<>+0(SB)/8, $0x0d0905010c080400
DATA vp8lPlanes<>+8(SB)/8, $0x0f0b07030e0a0602
GLOBL vp8lPlanes<>(SB), RODATA|NOPTR, $16

// the greens of 4 pixels to bytes 0-3
DATA vp8lGreens<>+0(SB)/8, $0x808080800d090501
DATA vp8lGreens<>+8(SB)/8, $0x8080808080808080
GLOBL vp8lGreens<>(SB), RODATA|NOPTR, $16

// byte 0 to bytes 0-7, byte 1 to bytes 8-15
DATA vp8lSpread<>+0(SB)/8, $0x0000000000000000
DATA vp8lSpread<>+8(SB)/8, $0x0101010101010101
GLOBL vp8lSpread<>(SB), RODATA|NOPTR, $16

DATA vp8lBit<>+0(SB)/8, $0x8040201008040201
DATA vp8lBit<>+8(SB)/8, $0x8040201008040201
GLOBL vp8lBit<>(SB), RODATA|NOPTR, $16

// LOOKUP16 writes the colors of the 16 palette indexes in X0, looking each
// channel up in its plane of the palette, X8-X11, and interleaving them.
#define LOOKUP16 \
	MOVO      X8, X1; \
	PSHUFB    X0, X1; \
	MOVO      X9, X2; \
	PSHUFB    X0, X2; \
	MOVO      X10, X3; \
	PSHUFB    X0, X3; \
	MOVO      X11, X4; \
	PSHUFB    X0, X4; \
	MOVO      X1, X5; \
	PUNPCKLBW X2, X1; \
	PUNPCKHBW X2, X5; \
	MOVO      X3, X6; \
	PUNPCKLBW X4, X3; \
	PUNPCKHBW X4, X6; \
	MOVO      X1, X2; \
	PUNPCKLWL X3, X1; \
	PUNPCKHWL X3, X2; \
	MOVO      X5, X4; \
	PUNPCKLWL X6, X5; \
	PUNPCKHWL X6, X4; \
	MOVOU     X1, (DI); \
	MOVOU     X2, 16(DI); \
	MOVOU     X5, 32(DI); \
	MOVOU     X4, 48(DI); \
	ADDQ      $64, DI

// func vp8lUnindex16(dst, src *uint32, pal *[256]uint32, n, bits int)
TEXT ·vp8lUnindex16(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ pal+16(FP), AX
	MOVQ n+24(FP), CX
	MOVQ bits+32(FP), DX
	MOVOU (AX), X8
	MOVOU 16(AX), X9
	MOVOU 32(AX), X10
	MOVOU 48(AX), X11
	MOVOU vp8lPlanes<>(SB), X7
	PSHUFB X7, X8
	PSHUFB X7, X9
	PSHUFB X7, X10
	PSHUFB X7, X11
	MOVO       X8, X0
	PUNPCKLLQ  X9, X8
	PUNPCKHLQ  X9, X0
	MOVO       X10, X1
	PUNPCKLLQ  X11, X10
	PUNPCKHLQ  X11, X1
	MOVO       X8, X9
	PUNPCKLQDQ X10, X8 // blue of colors 0-15
	PUNPCKHQDQ X10, X9 // green
	MOVO       X0, X10
	PUNPCKLQDQ X1, X10 // red
	PUNPCKHQDQ X1, X0
	MOVO       X0, X11 // alpha
	MOVOU vp8lGreens<>(SB), X12
	CMPQ DX, $2
	JEQ  unindex2
	JGT  unindex3
	MOVL $0x0f0f0f0f, AX
	MOVQ AX, X13
	PSHUFL $0, X13, X13

unindex1:
	MOVOU (SI), X0
	MOVOU 16(SI), X1
	PSHUFB X12, X0
	PSHUFB X12, X1
	PUNPCKLLQ X1, X0 // 8 greens
	MOVO  X0, X1
	PSRLW $4, X1
	PAND  X13, X0
	PAND  X13, X1
	PUNPCKLBW X1, X0
	LOOKUP16
	ADDQ $32, SI
	SUBQ $16, CX
	JNZ  unindex1
	RET

unindex2:
	MOVL $0x03030303, AX
	MOVQ AX, X13
	PSHUFL $0, X13, X13

unindex2_loop:
	MOVOU (SI), X0
	PSHUFB X12, X0 // 4 greens
	MOVO  X0, X1
	PSRLW $2, X1
	MOVO  X0, X2
	PSRLW $4, X2
	MOVO  X0, X3
	PSRLW $6, X3
	PAND  X13, X0
	PAND  X13, X1
	PAND  X13, X2
	PAND  X13, X3
	PUNPCKLBW X1, X0
	PUNPCKLBW X3, X2
	PUNPCKLWL X2, X0
	LOOKUP16
	ADDQ $16, SI
	SUBQ $16, CX
	JNZ  unindex2_loop
	RET

unindex3:
	MOVOU vp8lSpread<>(SB), X13
	MOVOU vp8lBit<>(SB), X14
	MOVL  $0x01010101, AX
	MOVQ  AX, X15
	PSHUFL $0, X15, X15

unindex3_loop:
	MOVQ   (SI), X0
	PSHUFB X12, X0 // 2 greens
	PSHUFB X13, X0
	PAND   X14, X0
	PCMPEQB X14, X0
	PAND   X15, X0
	LOOKUP16
	ADDQ $8, SI
	SUBQ $16, CX
	JNZ  unindex3_loop
	RET

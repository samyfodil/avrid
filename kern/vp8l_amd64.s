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

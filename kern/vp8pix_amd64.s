#include "textflag.h"

// VP8 and WebP kernels, SSE2 (vp8idct SSE4.1). Each computes exactly what
// its pure-Go reference does.

// func fancy8(out, near, far *byte, n int)
TEXT ·fancy8(SB), NOSPLIT, $0-32
	MOVQ out+0(FP), DI
	MOVQ near+8(FP), SI
	MOVQ far+16(FP), DX
	MOVQ n+24(FP), CX
	PXOR X15, X15
	MOVL $0x00080008, AX
	MOVQ AX, X14
	PSHUFL $0, X14, X14   // 8 per word

fancy_loop:
	TESTQ CX, CX
	JZ    fancy_done
	MOVQ  (SI), X0
	PUNPCKLBW X15, X0     // n0
	MOVQ  1(SI), X1
	PUNPCKLBW X15, X1     // n1
	MOVQ  (DX), X2
	PUNPCKLBW X15, X2     // f0
	MOVQ  1(DX), X3
	PUNPCKLBW X15, X3     // f1
	PADDW X0, X3          // t = n0 + f1
	PADDW X1, X2          // s = n1 + f0
	MOVO  X2, X4
	PSLLW $1, X4
	PADDW X2, X4
	PADDW X3, X4
	PADDW X14, X4
	PSRLW $3, X4          // d12 = (t + 3s + 8) >> 3
	PADDW X0, X4
	PSRLW $1, X4          // out[2k-1]
	MOVO  X3, X5
	PSLLW $1, X5
	PADDW X3, X5
	PADDW X2, X5
	PADDW X14, X5
	PSRLW $3, X5          // d03 = (s + 3t + 8) >> 3
	PADDW X1, X5
	PSRLW $1, X5          // out[2k]
	PSLLW $8, X5
	POR   X5, X4
	MOVOU X4, (DI)
	ADDQ  $8, SI
	ADDQ  $8, DX
	ADDQ  $16, DI
	SUBQ  $8, CX
	JMP   fancy_loop

fancy_done:
	RET

// libwebp's conversion with each sample in a word's high byte, so that
// PMULHUW by k gives x*k >> 8. B can pass 32767, so it is formed with
// unsigned saturation as libwebp's SSE2 code does.

// func yuv8(dst, y, u, v *byte, n int)
TEXT ·yuv8(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ y+8(FP), SI
	MOVQ u+16(FP), R8
	MOVQ v+24(FP), R9
	MOVQ n+32(FP), CX
	PXOR X15, X15
	MOVL $0x4a854a85, AX
	MOVQ AX, X8
	PSHUFL $0, X8, X8     // 19077
	MOVL $0x66256625, AX
	MOVQ AX, X9
	PSHUFL $0, X9, X9     // 26149
	MOVL $0x19131913, AX
	MOVQ AX, X10
	PSHUFL $0, X10, X10   // 6419
	MOVL $0x34083408, AX
	MOVQ AX, X11
	PSHUFL $0, X11, X11   // 13320
	MOVL $0x811a811a, AX
	MOVQ AX, X12
	PSHUFL $0, X12, X12   // 33050
	MOVL $0x379a379a, AX
	MOVQ AX, X13
	PSHUFL $0, X13, X13   // 14234
	MOVL $0x22042204, AX
	MOVQ AX, X14
	PSHUFL $0, X14, X14   // 8708
	MOVL $0x45154515, AX
	MOVQ AX, X7
	PSHUFL $0, X7, X7     // 17685
	PCMPEQW X6, X6
	PSRLW $8, X6          // 255 per word

yuv_loop:
	TESTQ CX, CX
	JZ    yuv_done
	MOVQ  (SI), X0
	PUNPCKLBW X15, X0
	PSLLW $8, X0
	MOVQ  (R8), X1
	PUNPCKLBW X15, X1
	PSLLW $8, X1
	MOVQ  (R9), X2
	PUNPCKLBW X15, X2
	PSLLW $8, X2
	PMULHUW X8, X0        // yy
	MOVO  X2, X3
	PMULHUW X9, X3
	PADDW X0, X3
	PSUBW X13, X3
	PSRAW $6, X3          // R
	MOVO  X1, X4
	PMULHUW X10, X4
	PMULHUW X11, X2
	PADDW X2, X4
	MOVO  X0, X5
	PADDW X14, X5
	PSUBW X4, X5
	PSRAW $6, X5          // G
	PMULHUW X12, X1
	PADDUSW X0, X1
	PSUBUSW X7, X1
	PSRLW $6, X1          // B
	PACKUSWB X1, X3       // R, B
	PACKUSWB X6, X5       // G, A
	MOVO  X3, X0
	PUNPCKLBW X5, X0      // RG
	PUNPCKHBW X5, X3      // BA
	MOVO  X0, X1
	PUNPCKLWL X3, X0
	PUNPCKHWL X3, X1
	MOVOU X0, (DI)
	MOVOU X1, 16(DI)
	ADDQ  $8, SI
	ADDQ  $8, R8
	ADDQ  $8, R9
	ADDQ  $32, DI
	SUBQ  $8, CX
	JMP   yuv_loop

yuv_done:
	RET

// IDCT4 is one pass of the transform on the dword vectors X0-X3, each lane
// a column (or row) of its own: X0-X3 become a+d, b+c, b-c, a-d.
#define IDCT4 \
	MOVO   X0, X4; \
	PADDL  X2, X4; \
	MOVO   X0, X5; \
	PSUBL  X2, X5; \
	MOVO   X1, X6; \
	PMULLD X14, X6; \
	PSRAL  $16, X6; \
	MOVO   X3, X8; \
	PMULLD X15, X8; \
	PSRAL  $16, X8; \
	PSUBL  X8, X6; \
	MOVO   X1, X7; \
	PMULLD X15, X7; \
	PSRAL  $16, X7; \
	MOVO   X3, X8; \
	PMULLD X14, X8; \
	PSRAL  $16, X8; \
	PADDL  X8, X7; \
	MOVO   X4, X0; \
	PADDL  X7, X0; \
	MOVO   X4, X3; \
	PSUBL  X7, X3; \
	MOVO   X5, X1; \
	PADDL  X6, X1; \
	MOVO   X5, X2; \
	PSUBL  X6, X2

// TRANSPOSE4 transposes the 4x4 dwords in X0-X3 through X4 and X5.
#define TRANSPOSE4 \
	MOVO       X0, X4; \
	PUNPCKLLQ  X1, X4; \
	PUNPCKHLQ  X1, X0; \
	MOVO       X2, X5; \
	PUNPCKLLQ  X3, X5; \
	PUNPCKHLQ  X3, X2; \
	MOVO       X4, X1; \
	PUNPCKHQDQ X5, X1; \
	PUNPCKLQDQ X5, X4; \
	MOVO       X0, X3; \
	PUNPCKHQDQ X2, X3; \
	PUNPCKLQDQ X2, X0; \
	MOVO       X0, X2; \
	MOVO       X4, X0

// func vp8idct(dst *byte, stride int, c *[16]int16)
TEXT ·vp8idct(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ stride+8(FP), SI
	MOVQ c+16(FP), AX
	MOVL $35468, BX
	MOVQ BX, X14
	PSHUFL $0, X14, X14   // c2
	MOVL $85627, BX
	MOVQ BX, X15
	PSHUFL $0, X15, X15   // c1
	MOVL $4, BX
	MOVQ BX, X13
	PSHUFL $0, X13, X13
	PMOVSXWD (AX), X0
	PMOVSXWD 8(AX), X1
	PMOVSXWD 16(AX), X2
	PMOVSXWD 24(AX), X3
	IDCT4
	TRANSPOSE4
	PADDL X13, X0
	IDCT4
	PSRAL $3, X0
	PSRAL $3, X1
	PSRAL $3, X2
	PSRAL $3, X3
	TRANSPOSE4
	PACKSSLW X1, X0       // rows 0 and 1, saturated to words
	PACKSSLW X3, X2       // rows 2 and 3
	PXOR  X9, X9
	LEAQ  (SI)(SI*2), R8
	MOVL  (DI), X4
	MOVL  (DI)(SI*1), X5
	PUNPCKLLQ X5, X4
	PUNPCKLBW X9, X4
	MOVL  (DI)(SI*2), X5
	MOVL  (DI)(R8*1), X6
	PUNPCKLLQ X6, X5
	PUNPCKLBW X9, X5
	PADDSW X4, X0
	PADDSW X5, X2
	PACKUSWB X2, X0
	MOVL  X0, (DI)
	PSRLO $4, X0
	MOVL  X0, (DI)(SI*1)
	PSRLO $4, X0
	MOVL  X0, (DI)(SI*2)
	PSRLO $4, X0
	MOVL  X0, (DI)(R8*1)
	RET

// func vp8residuals(dst *byte, stride, n int, c *int16, ac, dc uint32)
TEXT ·vp8residuals(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ stride+8(FP), SI
	MOVQ n+16(FP), CX
	MOVQ c+24(FP), AX
	MOVL ac+32(FP), R9
	MOVL dc+36(FP), R10
	MOVL $35468, BX
	MOVQ BX, X14
	PSHUFL $0, X14, X14   // c2
	MOVL $85627, BX
	MOVQ BX, X15
	PSHUFL $0, X15, X15   // c1
	MOVL $4, BX
	MOVQ BX, X13
	PSHUFL $0, X13, X13
	PXOR X9, X9
	LEAQ (SI)(SI*2), R8
	SHRQ $2, CX           // blocks a row
	MOVQ CX, R11          // rows of blocks

res_row:
	MOVQ DI, DX
	MOVQ CX, R12

res_block:
	TESTL $1, R9
	JNZ   res_idct
	TESTL $1, R10
	JZ    res_next
	MOVWLSX (AX), BX
	ADDL  $4, BX
	SARL  $3, BX
	MOVQ  BX, X0
	PSHUFLW $0, X0, X0
	PUNPCKLQDQ X0, X0
	MOVO  X0, X2
	JMP   res_add

res_idct:
	PMOVSXWD (AX), X0
	PMOVSXWD 8(AX), X1
	PMOVSXWD 16(AX), X2
	PMOVSXWD 24(AX), X3
	IDCT4
	TRANSPOSE4
	PADDL X13, X0
	IDCT4
	PSRAL $3, X0
	PSRAL $3, X1
	PSRAL $3, X2
	PSRAL $3, X3
	TRANSPOSE4
	PACKSSLW X1, X0       // rows 0 and 1, saturated to words
	PACKSSLW X3, X2       // rows 2 and 3

res_add:
	MOVL  (DX), X4
	MOVL  (DX)(SI*1), X5
	PUNPCKLLQ X5, X4
	PUNPCKLBW X9, X4
	MOVL  (DX)(SI*2), X5
	MOVL  (DX)(R8*1), X6
	PUNPCKLLQ X6, X5
	PUNPCKLBW X9, X5
	PADDSW X4, X0
	PADDSW X5, X2
	PACKUSWB X2, X0
	MOVL  X0, (DX)
	PSRLO $4, X0
	MOVL  X0, (DX)(SI*1)
	PSRLO $4, X0
	MOVL  X0, (DX)(SI*2)
	PSRLO $4, X0
	MOVL  X0, (DX)(R8*1)

res_next:
	ADDQ $32, AX
	ADDQ $4, DX
	SHRL $1, R9
	SHRL $1, R10
	DECQ R12
	JNZ  res_block
	LEAQ (DI)(SI*4), DI
	DECQ R11
	JNZ  res_row
	RET

// func vp8pred(dst *byte, stride, n int, top *[16]byte, left *[16]int16)
TEXT ·vp8pred(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ stride+8(FP), SI
	MOVQ n+16(FP), CX
	MOVQ top+24(FP), AX
	MOVQ left+32(FP), DX
	PXOR  X7, X7
	MOVOU (AX), X0
	MOVO  X0, X1
	PUNPCKLBW X7, X0      // top 0-7
	PUNPCKHBW X7, X1      // top 8-15
	MOVQ  CX, BX
	CMPQ  CX, $8
	JEQ   pred8
	JLT   pred4

pred16:
	MOVWQSX (DX), AX
	MOVQ  AX, X2
	PSHUFLW $0, X2, X2
	PSHUFL  $0, X2, X2
	MOVO  X2, X3
	PADDSW X0, X2
	PADDSW X1, X3
	PACKUSWB X3, X2
	MOVOU X2, (DI)
	ADDQ  $2, DX
	ADDQ  SI, DI
	DECQ  BX
	JNZ   pred16
	RET

pred8:
	MOVWQSX (DX), AX
	MOVQ  AX, X2
	PSHUFLW $0, X2, X2
	PSHUFL  $0, X2, X2
	PADDSW X0, X2
	PACKUSWB X2, X2
	MOVQ  X2, (DI)
	ADDQ  $2, DX
	ADDQ  SI, DI
	DECQ  BX
	JNZ   pred8
	RET

pred4:
	MOVWQSX (DX), AX
	MOVQ  AX, X2
	PSHUFLW $0, X2, X2
	PADDSW X0, X2
	PACKUSWB X2, X2
	MOVL  X2, (DI)
	ADDQ  $2, DX
	ADDQ  SI, DI
	DECQ  BX
	JNZ   pred4
	RET

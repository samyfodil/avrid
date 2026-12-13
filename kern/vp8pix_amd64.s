#include "textflag.h"

// VP8 and WebP kernels, SSE2. Each computes exactly what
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

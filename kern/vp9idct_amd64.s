#include "textflag.h"

// The VP9 inverse DCTs of 4×4 and 8×8 blocks, in AVX2 on 8 halfword lanes,
// a block row or column per lane. A product pair goes through pmaddwd as
// libvpx's idct8x8_sse2 has it, the sum rounded by 14 bits and packed
// with saturation; sums of halfwords wrap. The last rounding is pmulhrsw,
// exact for every halfword.

// Halfword pairs (a, b) for pmaddwd, a·ca + b·cb: cospi_28,-cospi_4;
// 4,28; 12,-20; 20,12; 16,16; 16,-16; 24,-8; 8,24.
DATA vp9idctk<>+0x00(SB)/8, $0xc13b0c7cc13b0c7c
DATA vp9idctk<>+0x08(SB)/8, $0xc13b0c7cc13b0c7c
DATA vp9idctk<>+0x10(SB)/8, $0x0c7c3ec50c7c3ec5
DATA vp9idctk<>+0x18(SB)/8, $0x0c7c3ec50c7c3ec5
DATA vp9idctk<>+0x20(SB)/8, $0xdc723537dc723537
DATA vp9idctk<>+0x28(SB)/8, $0xdc723537dc723537
DATA vp9idctk<>+0x30(SB)/8, $0x3537238e3537238e
DATA vp9idctk<>+0x38(SB)/8, $0x3537238e3537238e
DATA vp9idctk<>+0x40(SB)/8, $0x2d412d412d412d41
DATA vp9idctk<>+0x48(SB)/8, $0x2d412d412d412d41
DATA vp9idctk<>+0x50(SB)/8, $0xd2bf2d41d2bf2d41
DATA vp9idctk<>+0x58(SB)/8, $0xd2bf2d41d2bf2d41
DATA vp9idctk<>+0x60(SB)/8, $0xc4df187ec4df187e
DATA vp9idctk<>+0x68(SB)/8, $0xc4df187ec4df187e
DATA vp9idctk<>+0x70(SB)/8, $0x187e3b21187e3b21
DATA vp9idctk<>+0x78(SB)/8, $0x187e3b21187e3b21
// 1<<13 in each dword; 2048 and 1024 in each halfword, pmulhrsw's
// rounding shift by 4 and by 5.
DATA vp9idctk<>+0x80(SB)/8, $0x0000200000002000
DATA vp9idctk<>+0x88(SB)/8, $0x0000200000002000
DATA vp9idctk<>+0x90(SB)/8, $0x0800080008000800
DATA vp9idctk<>+0x98(SB)/8, $0x0800080008000800
DATA vp9idctk<>+0xa0(SB)/8, $0x0400040004000400
DATA vp9idctk<>+0xa8(SB)/8, $0x0400040004000400
GLOBL vp9idctk<>(SB), RODATA|NOPTR, $176

#define K28M4 vp9idctk<>+0x00(SB)
#define K4P28 vp9idctk<>+0x10(SB)
#define K12M20 vp9idctk<>+0x20(SB)
#define K20P12 vp9idctk<>+0x30(SB)
#define K16P16 vp9idctk<>+0x40(SB)
#define K16M16 vp9idctk<>+0x50(SB)
#define K24M8 vp9idctk<>+0x60(SB)
#define K8P24 vp9idctk<>+0x70(SB)
#define ROUND14 vp9idctk<>+0x80(SB)
#define SHIFT4 vp9idctk<>+0x90(SB)
#define SHIFT5 vp9idctk<>+0xa0(SB)

// ROUND14P rounds the dwords of t and u by 14 bits and packs them into o.
#define ROUND14P(t, u, o) \
	VPADDD    ROUND14, t, t; \
	VPADDD    ROUND14, u, u; \
	VPSRAD    $14, t, t; \
	VPSRAD    $14, u, u; \
	VPACKSSDW u, t, o

// MUL2 sets oa to a·ka and ob to a·kb, each lane's (a, b) times a pair.
#define MUL2(a, b, ka, kb, oa, ob, l, h, t, u) \
	VPUNPCKLWD b, a, l; \
	VPUNPCKHWD b, a, h; \
	VPMADDWD   ka, l, t; \
	VPMADDWD   ka, h, u; \
	ROUND14P(t, u, oa); \
	VPMADDWD   kb, l, t; \
	VPMADDWD   kb, h, u; \
	ROUND14P(t, u, ob)

// MUL1 is MUL2 on the low 4 lanes.
#define MUL1(a, b, ka, kb, oa, ob, l, t, u) \
	VPUNPCKLWD b, a, l; \
	VPMADDWD   ka, l, t; \
	VPMADDWD   kb, l, u; \
	VPADDD     ROUND14, t, t; \
	VPADDD     ROUND14, u, u; \
	VPSRAD     $14, t, t; \
	VPSRAD     $14, u, u; \
	VPACKSSDW  t, t, oa; \
	VPACKSSDW  u, u, ob

// IDCT4 is idct4_c on x0..x3 in r0..r3; its outputs are in l, r0, r1, r3.
#define IDCT4(r0, r1, r2, r3, l, t, u) \
	MUL1(r0, r2, K16P16, K16M16, r0, r2, l, t, u); \
	MUL1(r1, r3, K24M8, K8P24, r1, r3, l, t, u); \
	VPADDW r3, r0, l; \
	VPSUBW r3, r0, r3; \
	VPADDW r1, r2, r0; \
	VPSUBW r1, r2, r1

// IDCT8 is idct8_c on x0..x7 in r0..r7; its outputs are in r2, r3, r1,
// r4, v, r5, r6, r7, and r0 is free.
#define IDCT8(r0, r1, r2, r3, r4, r5, r6, r7, l, h, t, u, v) \
	MUL2(r1, r7, K28M4, K4P28, r1, r7, l, h, t, u); \
	MUL2(r5, r3, K12M20, K20P12, r5, r3, l, h, t, u); \
	MUL2(r0, r4, K16P16, K16M16, r0, r4, l, h, t, u); \
	MUL2(r2, r6, K24M8, K8P24, r2, r6, l, h, t, u); \
	VPADDW r5, r1, v; \
	VPSUBW r5, r1, r5; \
	VPSUBW r3, r7, r1; \
	VPADDW r3, r7, r7; \
	VPADDW r6, r0, r3; \
	VPSUBW r6, r0, r0; \
	VPADDW r2, r4, r6; \
	VPSUBW r2, r4, r4; \
	MUL2(r1, r5, K16M16, K16P16, r5, r1, l, h, t, u); \
	VPADDW r7, r3, r2; \
	VPSUBW r7, r3, r7; \
	VPADDW r1, r6, r3; \
	VPSUBW r1, r6, r6; \
	VPADDW r5, r4, r1; \
	VPSUBW r5, r4, r5; \
	VPADDW v, r0, r4; \
	VPSUBW v, r0, v

// TRANSPOSE8 transposes the 8×8 halfwords of rows r0..r7; columns 0..7
// end in r5, r6, r1, r4, r0, r2, t, r7.
#define TRANSPOSE8(r0, r1, r2, r3, r4, r5, r6, r7, t) \
	VPUNPCKLWD  r1, r0, t; \
	VPUNPCKHWD  r1, r0, r1; \
	VPUNPCKLWD  r3, r2, r0; \
	VPUNPCKHWD  r3, r2, r3; \
	VPUNPCKLWD  r5, r4, r2; \
	VPUNPCKHWD  r5, r4, r5; \
	VPUNPCKLWD  r7, r6, r4; \
	VPUNPCKHWD  r7, r6, r7; \
	VPUNPCKLDQ  r0, t, r6; \
	VPUNPCKHDQ  r0, t, r0; \
	VPUNPCKLDQ  r3, r1, t; \
	VPUNPCKHDQ  r3, r1, r3; \
	VPUNPCKLDQ  r4, r2, r1; \
	VPUNPCKHDQ  r4, r2, r4; \
	VPUNPCKLDQ  r7, r5, r2; \
	VPUNPCKHDQ  r7, r5, r7; \
	VPUNPCKLQDQ r1, r6, r5; \
	VPUNPCKHQDQ r1, r6, r6; \
	VPUNPCKLQDQ r4, r0, r1; \
	VPUNPCKHQDQ r4, r0, r4; \
	VPUNPCKLQDQ r2, t, r0; \
	VPUNPCKHQDQ r2, t, r2; \
	VPUNPCKLQDQ r7, r3, t; \
	VPUNPCKHQDQ r7, r3, r7

// LOAD8 loads row i of 8 coefficients into r, saturated to halfwords.
#define LOAD8(i, r) \
	VMOVDQU   (i*32)(DX), X15; \
	VPACKSSDW (i*32+16)(DX), X15, r

// LOAD4 loads row i of 4 coefficients into r's low 4 lanes.
#define LOAD4(i, r) \
	VMOVDQU   (i*16)(DX), X15; \
	VPACKSSDW X15, X15, r

// PUT8 adds the 8 halfwords of r, rounded by k, to the next row at DI.
#define PUT8(r, k) \
	VPMULHRSW k, r, r; \
	VPMOVZXBW (DI), X15; \
	VPADDW    r, X15, r; \
	VPACKUSWB r, r, r; \
	VMOVQ     r, (DI); \
	ADDQ      SI, DI

// PUT4 is PUT8 for 4 samples.
#define PUT4(r) \
	VPMULHRSW SHIFT4, r, r; \
	MOVL      (DI), AX; \
	VMOVD     AX, X15; \
	VPMOVZXBW X15, X15; \
	VPADDW    r, X15, r; \
	VPACKUSWB r, r, r; \
	VMOVD     r, AX; \
	MOVL      AX, (DI); \
	ADDQ      SI, DI

// func vp9Idct4(dst *byte, stride int, coef *int32)
TEXT ·vp9Idct4(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ stride+8(FP), SI
	MOVQ coef+16(FP), DX
	LOAD4(0, X0)
	LOAD4(1, X1)
	LOAD4(2, X2)
	LOAD4(3, X3)

	// Rows to columns: X4 holds columns 0 and 1, X5 columns 2 and 3.
	VPUNPCKLWD  X1, X0, X0
	VPUNPCKLWD  X3, X2, X2
	VPUNPCKLDQ  X2, X0, X4
	VPUNPCKHDQ  X2, X0, X5
	VPUNPCKHQDQ X4, X4, X1
	VPUNPCKHQDQ X5, X5, X3
	IDCT4(X4, X1, X5, X3, X6, X7, X8)

	// The rows' outputs, X6, X4, X1, X3, back to rows of the block.
	VPUNPCKLWD  X4, X6, X6
	VPUNPCKLWD  X3, X1, X1
	VPUNPCKLDQ  X1, X6, X0
	VPUNPCKHDQ  X1, X6, X2
	VPUNPCKHQDQ X0, X0, X4
	VPUNPCKHQDQ X2, X2, X5
	IDCT4(X0, X4, X2, X5, X6, X7, X8)
	PUT4(X6)
	PUT4(X0)
	PUT4(X4)
	PUT4(X5)
	RET

// func vp9Idct8(dst *byte, stride int, coef *int32)
TEXT ·vp9Idct8(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ stride+8(FP), SI
	MOVQ coef+16(FP), DX
	LOAD8(0, X0)
	LOAD8(1, X1)
	LOAD8(2, X2)
	LOAD8(3, X3)
	LOAD8(4, X4)
	LOAD8(5, X5)
	LOAD8(6, X6)
	LOAD8(7, X7)
	TRANSPOSE8(X0, X1, X2, X3, X4, X5, X6, X7, X8)
	IDCT8(X5, X6, X1, X4, X0, X2, X8, X7, X9, X10, X11, X12, X13)
	TRANSPOSE8(X1, X4, X6, X0, X13, X2, X8, X7, X5)
	IDCT8(X2, X8, X4, X13, X1, X6, X5, X7, X9, X10, X11, X12, X14)
	PUT8(X4, SHIFT5)
	PUT8(X13, SHIFT5)
	PUT8(X8, SHIFT5)
	PUT8(X1, SHIFT5)
	PUT8(X14, SHIFT5)
	PUT8(X6, SHIFT5)
	PUT8(X5, SHIFT5)
	PUT8(X7, SHIFT5)
	RET

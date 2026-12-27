#include "textflag.h"

// The VP9 inverse DCT kernels on 16-bit samples, in AVX2, on 32-bit
// coefficients four at a time, each in the low half of a quadword lane:
// pmuldq multiplies them into 64 bits, which a logical shift rounds by 14
// bits, leaving their low 32 bits as highbd_dct_const_round_shift and
// the int32 casts do, and paddd's sums wrap. What the high halves hold
// does not matter.

// The cosines as quadwords, some negated, the rounding of 14 bits, the
// doubleword 1 and the doublewords pmuldq leaves its results in.
DATA vp9ihk<>+0x000(SB)/8, $0x0000000000003ec5
DATA vp9ihk<>+0x008(SB)/8, $0x0000000000003ec5
DATA vp9ihk<>+0x010(SB)/8, $0x0000000000003ec5
DATA vp9ihk<>+0x018(SB)/8, $0x0000000000003ec5
DATA vp9ihk<>+0x020(SB)/8, $0x0000000000003b21
DATA vp9ihk<>+0x028(SB)/8, $0x0000000000003b21
DATA vp9ihk<>+0x030(SB)/8, $0x0000000000003b21
DATA vp9ihk<>+0x038(SB)/8, $0x0000000000003b21
DATA vp9ihk<>+0x040(SB)/8, $0x0000000000003537
DATA vp9ihk<>+0x048(SB)/8, $0x0000000000003537
DATA vp9ihk<>+0x050(SB)/8, $0x0000000000003537
DATA vp9ihk<>+0x058(SB)/8, $0x0000000000003537
DATA vp9ihk<>+0x060(SB)/8, $0x0000000000002d41
DATA vp9ihk<>+0x068(SB)/8, $0x0000000000002d41
DATA vp9ihk<>+0x070(SB)/8, $0x0000000000002d41
DATA vp9ihk<>+0x078(SB)/8, $0x0000000000002d41
DATA vp9ihk<>+0x080(SB)/8, $0x000000000000238e
DATA vp9ihk<>+0x088(SB)/8, $0x000000000000238e
DATA vp9ihk<>+0x090(SB)/8, $0x000000000000238e
DATA vp9ihk<>+0x098(SB)/8, $0x000000000000238e
DATA vp9ihk<>+0x0a0(SB)/8, $0x000000000000187e
DATA vp9ihk<>+0x0a8(SB)/8, $0x000000000000187e
DATA vp9ihk<>+0x0b0(SB)/8, $0x000000000000187e
DATA vp9ihk<>+0x0b8(SB)/8, $0x000000000000187e
DATA vp9ihk<>+0x0c0(SB)/8, $0x0000000000000c7c
DATA vp9ihk<>+0x0c8(SB)/8, $0x0000000000000c7c
DATA vp9ihk<>+0x0d0(SB)/8, $0x0000000000000c7c
DATA vp9ihk<>+0x0d8(SB)/8, $0x0000000000000c7c
DATA vp9ihk<>+0x0e0(SB)/8, $0xffffffffffffc13b
DATA vp9ihk<>+0x0e8(SB)/8, $0xffffffffffffc13b
DATA vp9ihk<>+0x0f0(SB)/8, $0xffffffffffffc13b
DATA vp9ihk<>+0x0f8(SB)/8, $0xffffffffffffc13b
DATA vp9ihk<>+0x100(SB)/8, $0xffffffffffffc4df
DATA vp9ihk<>+0x108(SB)/8, $0xffffffffffffc4df
DATA vp9ihk<>+0x110(SB)/8, $0xffffffffffffc4df
DATA vp9ihk<>+0x118(SB)/8, $0xffffffffffffc4df
DATA vp9ihk<>+0x120(SB)/8, $0xffffffffffffd2bf
DATA vp9ihk<>+0x128(SB)/8, $0xffffffffffffd2bf
DATA vp9ihk<>+0x130(SB)/8, $0xffffffffffffd2bf
DATA vp9ihk<>+0x138(SB)/8, $0xffffffffffffd2bf
DATA vp9ihk<>+0x140(SB)/8, $0xffffffffffffdc72
DATA vp9ihk<>+0x148(SB)/8, $0xffffffffffffdc72
DATA vp9ihk<>+0x150(SB)/8, $0xffffffffffffdc72
DATA vp9ihk<>+0x158(SB)/8, $0xffffffffffffdc72
DATA vp9ihk<>+0x160(SB)/8, $0x0000000000002000
DATA vp9ihk<>+0x168(SB)/8, $0x0000000000002000
DATA vp9ihk<>+0x170(SB)/8, $0x0000000000002000
DATA vp9ihk<>+0x178(SB)/8, $0x0000000000002000
DATA vp9ihk<>+0x180(SB)/8, $0x0000000100000001
DATA vp9ihk<>+0x188(SB)/8, $0x0000000100000001
DATA vp9ihk<>+0x190(SB)/8, $0x0000000100000001
DATA vp9ihk<>+0x198(SB)/8, $0x0000000100000001
DATA vp9ihk<>+0x1a0(SB)/8, $0x0000000200000000
DATA vp9ihk<>+0x1a8(SB)/8, $0x0000000600000004
DATA vp9ihk<>+0x1b0(SB)/8, $0x0000000200000000
DATA vp9ihk<>+0x1b8(SB)/8, $0x0000000600000004
GLOBL vp9ihk<>(SB), RODATA|NOPTR, $0x1c0

#define C4 vp9ihk<>+0x000(SB)
#define C8 vp9ihk<>+0x020(SB)
#define C12 vp9ihk<>+0x040(SB)
#define C16 vp9ihk<>+0x060(SB)
#define C20 vp9ihk<>+0x080(SB)
#define C24 vp9ihk<>+0x0a0(SB)
#define C28 vp9ihk<>+0x0c0(SB)
#define N4 vp9ihk<>+0x0e0(SB)
#define N8 vp9ihk<>+0x100(SB)
#define N16 vp9ihk<>+0x120(SB)
#define N20 vp9ihk<>+0x140(SB)
#define R14 vp9ihk<>+0x160(SB)
#define ONE vp9ihk<>+0x180(SB)
#define PERM vp9ihk<>+0x1a0(SB)

// MLA sets o to a·ca + b·cb rounded by 14 bits, through t.
#define MLA(a, ca, b, cb, o, t) \
	VPMULDQ ca, a, t; \
	VPMULDQ cb, b, o; \
	VPADDQ  t, o, o; \
	VPADDQ  R14, o, o; \
	VPSRLQ  $14, o, o

// IDCT4 is vpx_highbd_idct4_c on Y0..Y3 in place, through Y8..Y12.
#define IDCT4 \
	MLA(Y0, C16, Y2, C16, Y8, Y12); \
	MLA(Y0, C16, Y2, N16, Y9, Y12); \
	MLA(Y1, C24, Y3, N8, Y10, Y12); \
	MLA(Y1, C8, Y3, C24, Y11, Y12); \
	VPADDD Y11, Y8, Y0; \
	VPADDD Y10, Y9, Y1; \
	VPSUBD Y10, Y9, Y2; \
	VPSUBD Y11, Y8, Y3

// IDCT8 is vpx_highbd_idct8_c on Y0..Y7 in place, through Y8..Y14.
#define IDCT8 \
	MLA(Y1, C28, Y7, N4, Y8, Y14); \
	MLA(Y1, C4, Y7, C28, Y9, Y14); \
	MLA(Y5, C12, Y3, N20, Y10, Y14); \
	MLA(Y5, C20, Y3, C12, Y11, Y14); \
	MLA(Y0, C16, Y4, C16, Y1, Y14); \
	MLA(Y0, C16, Y4, N16, Y7, Y14); \
	MLA(Y2, C24, Y6, N8, Y3, Y14); \
	MLA(Y2, C8, Y6, C24, Y5, Y14); \
	VPADDD Y10, Y8, Y0; \
	VPSUBD Y10, Y8, Y2; \
	VPSUBD Y11, Y9, Y4; \
	VPADDD Y11, Y9, Y6; \
	VPADDD Y5, Y1, Y8; \
	VPADDD Y3, Y7, Y9; \
	VPSUBD Y3, Y7, Y10; \
	VPSUBD Y5, Y1, Y11; \
	MLA(Y4, C16, Y2, N16, Y12, Y14); \
	MLA(Y2, C16, Y4, C16, Y13, Y14); \
	VPADDD Y0, Y11, Y3; \
	VPSUBD Y0, Y11, Y4; \
	VPADDD Y6, Y8, Y0; \
	VPSUBD Y6, Y8, Y7; \
	VPADDD Y13, Y9, Y1; \
	VPSUBD Y13, Y9, Y6; \
	VPADDD Y12, Y10, Y2; \
	VPSUBD Y12, Y10, Y5

// TRANSPOSE transposes the 4×4 quadwords of r0..r3 in place, through
// Y8..Y11.
#define TRANSPOSE(r0, r1, r2, r3) \
	VPUNPCKLQDQ r1, r0, Y8; \
	VPUNPCKHQDQ r1, r0, Y9; \
	VPUNPCKLQDQ r3, r2, Y10; \
	VPUNPCKHQDQ r3, r2, Y11; \
	VPERM2I128  $0x20, Y10, Y8, r0; \
	VPERM2I128  $0x31, Y10, Y8, r2; \
	VPERM2I128  $0x20, Y11, Y9, r1; \
	VPERM2I128  $0x31, Y11, Y9, r3

// PUT adds y, whose low lane is x, rounded by s bits, to the 4 samples
// at DI, clamped to them, and steps DI a row on, through Y12 and with
// PERM in Y13 and the largest sample in X14.
#define PUT(y, x, s) \
	VPSRAD    $s, y, Y12; \
	VPSRLD    $(s-1), y, y; \
	VPAND     ONE, y, y; \
	VPADDD    Y12, y, y; \
	VPMOVZXWQ (DI), Y12; \
	VPADDD    Y12, y, y; \
	VPERMD    y, Y13, y; \
	VPACKUSDW x, x, x; \
	VPMINUW   X14, x, x; \
	VMOVQ     x, (DI); \
	ADDQ      BX, DI

#define SETUP \
	MOVQ         dst+0(FP), DI; \
	MOVQ         stride+8(FP), BX; \
	MOVQ         coef+16(FP), SI; \
	SHLQ         $1, BX

#define PUTSETUP \
	VMOVDQU      PERM, Y13; \
	VPBROADCASTW top+24(FP), X14

// func vp9IdctHi4(dst *uint16, stride int, coef *int32, top int)
TEXT ·vp9IdctHi4(SB), NOSPLIT, $0-32
	SETUP
	VPMOVSXDQ 0(SI), Y0
	VPMOVSXDQ 16(SI), Y1
	VPMOVSXDQ 32(SI), Y2
	VPMOVSXDQ 48(SI), Y3
	TRANSPOSE(Y0, Y1, Y2, Y3)
	IDCT4
	TRANSPOSE(Y0, Y1, Y2, Y3)
	IDCT4
	PUTSETUP
	PUT(Y0, X0, 4)
	PUT(Y1, X1, 4)
	PUT(Y2, X2, 4)
	PUT(Y3, X3, 4)
	VZEROUPPER
	RET

// ROWS transforms the rows from r on, 4 of them, and stores their
// columns, transposed, the first 4 at SP+o and the last 4 at SP+256+o.
#define ROWS(r, o) \
	VPMOVSXDQ (r*32)(SI), Y0; \
	VPMOVSXDQ (r*32+32)(SI), Y1; \
	VPMOVSXDQ (r*32+64)(SI), Y2; \
	VPMOVSXDQ (r*32+96)(SI), Y3; \
	VPMOVSXDQ (r*32+16)(SI), Y4; \
	VPMOVSXDQ (r*32+48)(SI), Y5; \
	VPMOVSXDQ (r*32+80)(SI), Y6; \
	VPMOVSXDQ (r*32+112)(SI), Y7; \
	TRANSPOSE(Y0, Y1, Y2, Y3); \
	TRANSPOSE(Y4, Y5, Y6, Y7); \
	IDCT8; \
	TRANSPOSE(Y0, Y1, Y2, Y3); \
	TRANSPOSE(Y4, Y5, Y6, Y7); \
	VMOVDQU   Y0, (o)(SP); \
	VMOVDQU   Y1, (o+32)(SP); \
	VMOVDQU   Y2, (o+64)(SP); \
	VMOVDQU   Y3, (o+96)(SP); \
	VMOVDQU   Y4, (o+256)(SP); \
	VMOVDQU   Y5, (o+288)(SP); \
	VMOVDQU   Y6, (o+320)(SP); \
	VMOVDQU   Y7, (o+352)(SP)

// COLS transforms the 4 columns at SP+o and adds them to the samples at DI.
#define COLS(o) \
	VMOVDQU (o)(SP), Y0; \
	VMOVDQU (o+32)(SP), Y1; \
	VMOVDQU (o+64)(SP), Y2; \
	VMOVDQU (o+96)(SP), Y3; \
	VMOVDQU (o+128)(SP), Y4; \
	VMOVDQU (o+160)(SP), Y5; \
	VMOVDQU (o+192)(SP), Y6; \
	VMOVDQU (o+224)(SP), Y7; \
	IDCT8; \
	PUTSETUP; \
	PUT(Y0, X0, 5); \
	PUT(Y1, X1, 5); \
	PUT(Y2, X2, 5); \
	PUT(Y3, X3, 5); \
	PUT(Y4, X4, 5); \
	PUT(Y5, X5, 5); \
	PUT(Y6, X6, 5); \
	PUT(Y7, X7, 5)

// func vp9IdctHi8(dst *uint16, stride int, coef *int32, top int)
TEXT ·vp9IdctHi8(SB), NOSPLIT, $512-32
	SETUP
	ROWS(0, 0)
	ROWS(4, 128)
	MOVQ DI, R8
	COLS(0)
	LEAQ 8(R8), DI
	COLS(256)
	VZEROUPPER
	RET

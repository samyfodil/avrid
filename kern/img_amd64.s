#include "textflag.h"

// Image decoding kernels, SSE2.

// func unfilterUp16(row, prev *byte, n int)
TEXT ·unfilterUp16(SB), NOSPLIT, $0-24
	MOVQ row+0(FP), DI
	MOVQ prev+8(FP), SI
	MOVQ n+16(FP), CX

up_loop:
	TESTQ CX, CX
	JZ    up_done
	MOVOU (DI), X0
	MOVOU (SI), X1
	PADDB X1, X0
	MOVOU X0, (DI)
	ADDQ  $16, DI
	ADDQ  $16, SI
	SUBQ  $16, CX
	JMP   up_loop

up_done:
	RET

// One pixel of 3, 4, 6 or 8 bytes is loaded with a 4- or 8-byte load (the
// extra lanes are don't-cares) and stored exactly.
#define LOAD4(addr, X) MOVL addr, AX; MOVQ AX, X
#define LOAD8(addr, X) MOVQ addr, X
#define STORE3(X) MOVQ X, AX; MOVW AX, (DI); SHRQ $16, AX; MOVB AX, 2(DI)
#define STORE4(X) MOVQ X, AX; MOVL AX, (DI)
#define STORE6(X) MOVQ X, AX; MOVL AX, (DI); SHRQ $32, AX; MOVW AX, 4(DI)
#define STORE8(X) MOVQ X, (DI)

// func unfilterSub1(row *byte, n, bpp int)
TEXT ·unfilterSub1(SB), NOSPLIT, $0-24
	MOVQ row+0(FP), DI
	MOVQ n+8(FP), CX
	MOVQ bpp+16(FP), BX
	MOVQ DI, SI
	SUBQ BX, SI
	CMPQ BX, $4
	JA   sub_wide
	LOAD4((SI), X1)
	CMPQ BX, $3
	JEQ  sub3

sub4:
	LOAD4((DI), X0)
	PADDB X1, X0
	STORE4(X0)
	MOVO  X0, X1
	ADDQ  $4, DI
	DECQ  CX
	JNZ   sub4
	RET

sub3:
	LOAD4((DI), X0)
	PADDB X1, X0
	STORE3(X0)
	MOVO  X0, X1
	ADDQ  $3, DI
	DECQ  CX
	JNZ   sub3
	RET

sub_wide:
	LOAD8((SI), X1)
	CMPQ BX, $6
	JEQ  sub6

sub8:
	LOAD8((DI), X0)
	PADDB X1, X0
	STORE8(X0)
	MOVO  X0, X1
	ADDQ  $8, DI
	DECQ  CX
	JNZ   sub8
	RET

sub6:
	LOAD8((DI), X0)
	PADDB X1, X0
	STORE6(X0)
	MOVO  X0, X1
	ADDQ  $6, DI
	DECQ  CX
	JNZ   sub6
	RET

// Average: cur + floor((a + b) / 2) = cur + pavgb(a, b) - ((a ^ b) & 1).
// X1 holds a, the reconstructed pixel to the left; X6 is 1 in every byte.
#define AVG(LOAD, STORE, BPP) \
	LOAD((DI), X0); \
	LOAD((SI), X2); \
	MOVO  X1, X4; \
	PAVGB X2, X4; \
	MOVO  X1, X5; \
	PXOR  X2, X5; \
	PAND  X6, X5; \
	PSUBB X5, X4; \
	PADDB X4, X0; \
	STORE(X0); \
	MOVO  X0, X1; \
	ADDQ  $BPP, DI; \
	ADDQ  $BPP, SI

// func unfilterAvg1(row, prev *byte, n, bpp int)
TEXT ·unfilterAvg1(SB), NOSPLIT, $0-32
	MOVQ row+0(FP), DI
	MOVQ prev+8(FP), SI
	MOVQ n+16(FP), CX
	MOVQ bpp+24(FP), BX
	MOVQ $0x0101010101010101, AX
	MOVQ AX, X6
	MOVQ DI, DX
	SUBQ BX, DX
	CMPQ BX, $4
	JA   avg_wide
	LOAD4((DX), X1)
	CMPQ BX, $3
	JEQ  avg3

avg4:
	AVG(LOAD4, STORE4, 4)
	DECQ CX
	JNZ  avg4
	RET

avg3:
	AVG(LOAD4, STORE3, 3)
	DECQ CX
	JNZ  avg3
	RET

avg_wide:
	LOAD8((DX), X1)
	CMPQ BX, $6
	JEQ  avg6

avg8:
	AVG(LOAD8, STORE8, 8)
	DECQ CX
	JNZ  avg8
	RET

avg6:
	AVG(LOAD8, STORE6, 6)
	DECQ CX
	JNZ  avg6
	RET

// Paeth in 16-bit lanes: X1 = a (left), X3 = c (upper left), X2 = b (up),
// all widened; X7 is zero.
#define ABS(X) MOVO X7, X8; PSUBW X, X8; PMAXSW X8, X

#define PAETH(LOAD, STORE, BPP) \
	LOAD((SI), X2); \
	PUNPCKLBW X7, X2; \
	LOAD((DI), X0); \
	MOVO    X2, X4; \
	PSUBW   X3, X4; \
	MOVO    X1, X5; \
	PSUBW   X3, X5; \
	MOVO    X4, X6; \
	PADDW   X5, X6; \
	ABS(X4); \
	ABS(X5); \
	ABS(X6); \
	MOVO    X4, X8; \
	PCMPGTW X5, X8; \
	MOVO    X4, X9; \
	PCMPGTW X6, X9; \
	POR     X9, X8; \
	PCMPGTW X6, X5; \
	MOVO    X3, X9; \
	PAND    X5, X9; \
	PANDN   X2, X5; \
	POR     X9, X5; \
	PAND    X8, X5; \
	PANDN   X1, X8; \
	POR     X8, X5; \
	PACKUSWB X5, X5; \
	PADDB   X5, X0; \
	STORE(X0); \
	MOVO    X0, X1; \
	PUNPCKLBW X7, X1; \
	MOVO    X2, X3; \
	ADDQ    $BPP, DI; \
	ADDQ    $BPP, SI

// func unfilterPaeth1(row, prev *byte, n, bpp int)
TEXT ·unfilterPaeth1(SB), NOSPLIT, $0-32
	MOVQ row+0(FP), DI
	MOVQ prev+8(FP), SI
	MOVQ n+16(FP), CX
	MOVQ bpp+24(FP), BX
	PXOR X7, X7
	MOVQ DI, DX
	SUBQ BX, DX
	MOVQ SI, R8
	SUBQ BX, R8
	CMPQ BX, $4
	JA   paeth_wide
	LOAD4((DX), X1)
	LOAD4((R8), X3)
	PUNPCKLBW X7, X1
	PUNPCKLBW X7, X3
	CMPQ BX, $3
	JEQ  paeth3

paeth4:
	PAETH(LOAD4, STORE4, 4)
	DECQ CX
	JNZ  paeth4
	RET

paeth3:
	PAETH(LOAD4, STORE3, 3)
	DECQ CX
	JNZ  paeth3
	RET

paeth_wide:
	LOAD8((DX), X1)
	LOAD8((R8), X3)
	PUNPCKLBW X7, X1
	PUNPCKLBW X7, X3
	CMPQ BX, $6
	JEQ  paeth6

paeth8:
	PAETH(LOAD8, STORE8, 8)
	DECQ CX
	JNZ  paeth8
	RET

paeth6:
	PAETH(LOAD8, STORE6, 6)
	DECQ CX
	JNZ  paeth6
	RET

// func premul8(px *byte, n int)
TEXT ·premul8(SB), NOSPLIT, $0-16
	MOVQ px+0(FP), DI
	MOVQ n+8(FP), CX
	SHRQ $2, CX
	PXOR X7, X7
	MOVL $0x00800080, AX
	MOVQ AX, X6
	PSHUFL $0, X6, X6     // 128 per word
	MOVL $0xff000000, AX
	MOVQ AX, X5
	PSHUFL $0, X5, X5     // alpha byte of each pixel

premul_loop:
	TESTQ CX, CX
	JZ    premul_done
	MOVOU (DI), X0
	MOVO  X0, X4
	MOVO  X0, X1
	PUNPCKLBW X7, X0
	PUNPCKHBW X7, X1
	PSHUFLW $0xff, X0, X2
	PSHUFHW $0xff, X2, X2
	PSHUFLW $0xff, X1, X3
	PSHUFHW $0xff, X3, X3
	PMULLW X2, X0
	PMULLW X3, X1
	PADDW X6, X0
	PADDW X6, X1
	MOVO  X0, X2
	PSRLW $8, X2
	PADDW X2, X0
	PSRLW $8, X0
	MOVO  X1, X3
	PSRLW $8, X3
	PADDW X3, X1
	PSRLW $8, X1
	PACKUSWB X1, X0
	PAND  X5, X4
	MOVO  X5, X2
	PANDN X0, X2
	POR   X4, X2
	MOVOU X2, (DI)
	ADDQ  $16, DI
	DECQ  CX
	JMP   premul_loop

premul_done:
	RET

// Fancy upsampling. X7 is zero.

// func upH2(dst, src *byte, n int)
TEXT ·upH2(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	PXOR X7, X7
	MOVL $0x00010001, AX
	MOVQ AX, X6
	PSHUFL $0, X6, X6
	MOVL $0x00020002, AX
	MOVQ AX, X5
	PSHUFL $0, X5, X5

h2_loop:
	TESTQ CX, CX
	JZ    h2_done
	MOVOU (SI), X0
	MOVOU -1(SI), X1
	MOVOU 1(SI), X2
	MOVO  X0, X3
	PUNPCKLBW X7, X3
	MOVO  X3, X8
	PSLLW $1, X8
	PADDW X3, X8          // 3s, low
	MOVO  X1, X4
	PUNPCKLBW X7, X4
	PADDW X8, X4
	PADDW X6, X4
	PSRLW $2, X4          // even, low
	MOVO  X2, X9
	PUNPCKLBW X7, X9
	PADDW X8, X9
	PADDW X5, X9
	PSRLW $2, X9          // odd, low
	PUNPCKHBW X7, X0
	MOVO  X0, X8
	PSLLW $1, X8
	PADDW X0, X8          // 3s, high
	PUNPCKHBW X7, X1
	PADDW X8, X1
	PADDW X6, X1
	PSRLW $2, X1
	PUNPCKHBW X7, X2
	PADDW X8, X2
	PADDW X5, X2
	PSRLW $2, X2
	PACKUSWB X1, X4       // even
	PACKUSWB X2, X9       // odd
	MOVO  X4, X0
	PUNPCKLBW X9, X0
	PUNPCKHBW X9, X4
	MOVOU X0, (DI)
	MOVOU X4, 16(DI)
	ADDQ  $16, SI
	ADDQ  $32, DI
	SUBQ  $16, CX
	JMP   h2_loop

h2_done:
	RET

// func upV2(dst, near, far *byte, n, bias int)
TEXT ·upV2(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ near+8(FP), SI
	MOVQ far+16(FP), DX
	MOVQ n+24(FP), CX
	MOVQ bias+32(FP), AX
	PXOR X7, X7
	MOVQ AX, X6
	PSHUFLW $0, X6, X6
	PUNPCKLQDQ X6, X6

v2_loop:
	TESTQ CX, CX
	JZ    v2_done
	MOVOU (SI), X0
	MOVOU (DX), X1
	MOVO  X0, X2
	PUNPCKLBW X7, X2
	MOVO  X2, X3
	PSLLW $1, X3
	PADDW X3, X2
	MOVO  X1, X3
	PUNPCKLBW X7, X3
	PADDW X3, X2
	PADDW X6, X2
	PSRLW $2, X2
	PUNPCKHBW X7, X0
	MOVO  X0, X3
	PSLLW $1, X3
	PADDW X3, X0
	PUNPCKHBW X7, X1
	PADDW X1, X0
	PADDW X6, X0
	PSRLW $2, X0
	PACKUSWB X0, X2
	MOVOU X2, (DI)
	ADDQ  $16, SI
	ADDQ  $16, DX
	ADDQ  $16, DI
	SUBQ  $16, CX
	JMP   v2_loop

v2_done:
	RET

// COLSUM sets D to 3*near + far at byte offset off, widened by UNPCK.
#define COLSUM(off, UNPCK, D) \
	MOVOU off(SI), D; \
	UNPCK X7, D; \
	MOVO  D, X8; \
	PSLLW $1, X8; \
	PADDW X8, D; \
	MOVOU off(DX), X8; \
	UNPCK X7, X8; \
	PADDW X8, D

// H2V2HALF leaves the even outputs in X0 and the odd ones in X2.
#define H2V2HALF(UNPCK) \
	COLSUM(-1, UNPCK, X0); \
	COLSUM(0, UNPCK, X1); \
	COLSUM(1, UNPCK, X2); \
	MOVO  X1, X3; \
	PSLLW $1, X3; \
	PADDW X1, X3; \
	PADDW X3, X0; \
	PADDW X5, X0; \
	PSRLW $4, X0; \
	PADDW X3, X2; \
	PADDW X6, X2; \
	PSRLW $4, X2

// func upH2V2(dst, near, far *byte, n int)
TEXT ·upH2V2(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ near+8(FP), SI
	MOVQ far+16(FP), DX
	MOVQ n+24(FP), CX
	PXOR X7, X7
	MOVL $0x00080008, AX
	MOVQ AX, X5
	PSHUFL $0, X5, X5
	MOVL $0x00070007, AX
	MOVQ AX, X6
	PSHUFL $0, X6, X6

h2v2_loop:
	TESTQ CX, CX
	JZ    h2v2_done
	H2V2HALF(PUNPCKLBW)
	MOVO  X0, X10
	MOVO  X2, X11
	H2V2HALF(PUNPCKHBW)
	PACKUSWB X0, X10      // even
	PACKUSWB X2, X11      // odd
	MOVO  X10, X0
	PUNPCKLBW X11, X0
	PUNPCKHBW X11, X10
	MOVOU X0, (DI)
	MOVOU X10, 16(DI)
	ADDQ  $16, SI
	ADDQ  $16, DX
	ADDQ  $32, DI
	SUBQ  $16, CX
	JMP   h2v2_loop

h2v2_done:
	RET

// YCbCr to RGBA with libjpeg's constants split so each factor fits PMADDWL:
// R = y + cr + (26345cr + 32768) >> 16
// G = y - cr + (-22554cb + 18734cr + 32768) >> 16
// B = y + 2cb + (-14942cb + 32768) >> 16

// func ycc8(dst, y, cb, cr *byte, n int)
TEXT ·ycc8(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ y+8(FP), SI
	MOVQ cb+16(FP), R8
	MOVQ cr+24(FP), R9
	MOVQ n+32(FP), CX
	PXOR X7, X7
	MOVL $0x00800080, AX
	MOVQ AX, X15
	PSHUFL $0, X15, X15   // 128 per word
	MOVL $0x00008000, AX
	MOVQ AX, X14
	PSHUFL $0, X14, X14   // 32768 per dword
	MOVL $0x000066e9, AX
	MOVQ AX, X13
	PSHUFL $0, X13, X13   // (26345, 0)
	MOVL $0x492ea7e6, AX
	MOVQ AX, X12
	PSHUFL $0, X12, X12   // (-22554, 18734)
	MOVL $0x0000c5a2, AX
	MOVQ AX, X11
	PSHUFL $0, X11, X11   // (-14942, 0)
	PCMPEQB X10, X10      // 0xff bytes

ycc_loop:
	TESTQ CX, CX
	JZ    ycc_done
	MOVQ  (SI), X0
	PUNPCKLBW X7, X0      // y
	MOVQ  (R8), X1
	PUNPCKLBW X7, X1
	PSUBW X15, X1         // cb - 128
	MOVQ  (R9), X2
	PUNPCKLBW X7, X2
	PSUBW X15, X2         // cr - 128

	MOVO  X2, X3
	PUNPCKLWL X7, X3
	PMADDWL X13, X3
	PADDL X14, X3
	PSRAL $16, X3
	MOVO  X2, X4
	PUNPCKHWL X7, X4
	PMADDWL X13, X4
	PADDL X14, X4
	PSRAL $16, X4
	PACKSSLW X4, X3
	PADDW X2, X3
	PADDW X0, X3          // R

	MOVO  X1, X4
	PUNPCKLWL X2, X4
	PMADDWL X12, X4
	PADDL X14, X4
	PSRAL $16, X4
	MOVO  X1, X5
	PUNPCKHWL X2, X5
	PMADDWL X12, X5
	PADDL X14, X5
	PSRAL $16, X5
	PACKSSLW X5, X4
	PSUBW X2, X4
	PADDW X0, X4          // G

	MOVO  X1, X5
	PUNPCKLWL X7, X5
	PMADDWL X11, X5
	PADDL X14, X5
	PSRAL $16, X5
	MOVO  X1, X6
	PUNPCKHWL X7, X6
	PMADDWL X11, X6
	PADDL X14, X6
	PSRAL $16, X6
	PACKSSLW X6, X5
	PADDW X1, X5
	PADDW X1, X5
	PADDW X0, X5          // B

	PACKUSWB X3, X3
	PACKUSWB X4, X4
	PACKUSWB X5, X5
	PUNPCKLBW X4, X3      // r g
	PUNPCKLBW X10, X5     // b a
	MOVO  X3, X6
	PUNPCKLWL X5, X3
	PUNPCKHWL X5, X6
	MOVOU X3, (DI)
	MOVOU X6, 16(DI)
	ADDQ  $8, SI
	ADDQ  $8, R8
	ADDQ  $8, R9
	ADDQ  $32, DI
	SUBQ  $8, CX
	JMP   ycc_loop

ycc_done:
	RET

// The islow IDCT. Pairs of int16 constants for PMADDWL, then the pass
// roundings and the level shift.
DATA idctK<>+0(SB)/8, $0x115129cf115129cf   // (10703, 4433): tmp3 from (r2, r6)
DATA idctK<>+8(SB)/8, $0x115129cf115129cf
DATA idctK<>+16(SB)/8, $0xd6301151d6301151  // (4433, -10704): tmp2 from (r2, r6)
DATA idctK<>+24(SB)/8, $0xd6301151d6301151
DATA idctK<>+32(SB)/8, $0x2000200020002000  // (8192, 8192): tmp0 from (r0, r4)
DATA idctK<>+40(SB)/8, $0x2000200020002000
DATA idctK<>+48(SB)/8, $0xe0002000e0002000  // (8192, -8192): tmp1 from (r0, r4)
DATA idctK<>+56(SB)/8, $0xe0002000e0002000
DATA idctK<>+64(SB)/8, $0x25a1e6dc25a1e6dc  // (-6436, 9633): z3 from (r7+r3, r5+r1)
DATA idctK<>+72(SB)/8, $0x25a1e6dc25a1e6dc
DATA idctK<>+80(SB)/8, $0x192525a1192525a1  // (9633, 6437): z4 from (r7+r3, r5+r1)
DATA idctK<>+88(SB)/8, $0x192525a1192525a1
DATA idctK<>+96(SB)/8, $0xe333ecc1e333ecc1  // (-4927, -7373): o0 from (r7, r1)
DATA idctK<>+104(SB)/8, $0xe333ecc1e333ecc1
DATA idctK<>+112(SB)/8, $0x133ee333133ee333 // (-7373, 4926): o3 from (r7, r1)
DATA idctK<>+120(SB)/8, $0x133ee333133ee333
DATA idctK<>+128(SB)/8, $0xadfdefb0adfdefb0 // (-4176, -20995): o1 from (r5, r3)
DATA idctK<>+136(SB)/8, $0xadfdefb0adfdefb0
DATA idctK<>+144(SB)/8, $0x1051adfd1051adfd // (-20995, 4177): o2 from (r5, r3)
DATA idctK<>+152(SB)/8, $0x1051adfd1051adfd
DATA idctK<>+160(SB)/8, $0x0000040000000400 // 1 << 10
DATA idctK<>+168(SB)/8, $0x0000040000000400
DATA idctK<>+176(SB)/8, $0x0002000000020000 // 1 << 17
DATA idctK<>+184(SB)/8, $0x0002000000020000
DATA idctK<>+192(SB)/8, $0x0080008000800080 // 128 per word
DATA idctK<>+200(SB)/8, $0x0080008000800080
GLOBL idctK<>(SB), RODATA|NOPTR, $208

// HALF runs one 1-D pass over four lanes (UNPCK picks the low or high four)
// of the eight rows at R8, writing eight rows of four words, rounded by
// the constant at RND, shifted by SH and saturated, at R9+OFF. R11 points
// at idctK.
#define HALF(UNPCK, RND, SH, OFF) \
	MOVOU 32(R8), X0; \
	MOVOU 96(R8), X1; \
	UNPCK X1, X0; \
	MOVO  X0, X1; \
	MOVOU 0(R11), X6; \
	PMADDWL X6, X0; \
	MOVOU 16(R11), X6; \
	PMADDWL X6, X1; \
	MOVOU 0(R8), X2; \
	MOVOU 64(R8), X3; \
	UNPCK X3, X2; \
	MOVO  X2, X3; \
	MOVOU 32(R11), X6; \
	PMADDWL X6, X2; \
	MOVOU 48(R11), X6; \
	PMADDWL X6, X3; \
	MOVOU RND(R11), X6; \
	PADDL X6, X2; \
	PADDL X6, X3; \
	MOVO  X2, X4; \
	PADDL X0, X4; \
	PSUBL X0, X2; \
	MOVO  X3, X5; \
	PADDL X1, X5; \
	PSUBL X1, X3; \
	MOVOU 112(R8), X0; \
	MOVOU 16(R8), X1; \
	MOVOU 80(R8), X6; \
	MOVOU 48(R8), X7; \
	MOVO  X0, X8; \
	PADDW X7, X8; \
	MOVO  X6, X9; \
	PADDW X1, X9; \
	UNPCK X9, X8; \
	UNPCK X1, X0; \
	UNPCK X7, X6; \
	MOVO  X8, X9; \
	MOVOU 64(R11), X7; \
	PMADDWL X7, X8; \
	MOVOU 80(R11), X7; \
	PMADDWL X7, X9; \
	MOVO  X0, X1; \
	MOVOU 96(R11), X7; \
	PMADDWL X7, X0; \
	PADDL X8, X0; \
	MOVOU 112(R11), X7; \
	PMADDWL X7, X1; \
	PADDL X9, X1; \
	MOVO  X6, X10; \
	MOVOU 128(R11), X7; \
	PMADDWL X7, X6; \
	PADDL X9, X6; \
	MOVOU 144(R11), X7; \
	PMADDWL X7, X10; \
	PADDL X8, X10; \
	MOVO  X4, X8; \
	PADDL X1, X8; \
	PSUBL X1, X4; \
	MOVO  X5, X9; \
	PADDL X10, X9; \
	PSUBL X10, X5; \
	MOVO  X3, X11; \
	PADDL X6, X11; \
	PSUBL X6, X3; \
	MOVO  X2, X12; \
	PADDL X0, X12; \
	PSUBL X0, X2; \
	PSRAL $SH, X8; \
	PSRAL $SH, X9; \
	PSRAL $SH, X11; \
	PSRAL $SH, X12; \
	PSRAL $SH, X2; \
	PSRAL $SH, X3; \
	PSRAL $SH, X5; \
	PSRAL $SH, X4; \
	PACKSSLW X8, X8; \
	PACKSSLW X9, X9; \
	PACKSSLW X11, X11; \
	PACKSSLW X12, X12; \
	PACKSSLW X2, X2; \
	PACKSSLW X3, X3; \
	PACKSSLW X5, X5; \
	PACKSSLW X4, X4; \
	MOVQ  X8, 0+OFF(R9); \
	MOVQ  X9, 16+OFF(R9); \
	MOVQ  X11, 32+OFF(R9); \
	MOVQ  X12, 48+OFF(R9); \
	MOVQ  X2, 64+OFF(R9); \
	MOVQ  X3, 80+OFF(R9); \
	MOVQ  X5, 96+OFF(R9); \
	MOVQ  X4, 112+OFF(R9)

// TRANSPOSE loads the 8x8 words at R9 and transposes them: the columns end
// up in X0, X2, X1, X6, X8, X9, X3, X11.
#define TRANSPOSE \
	MOVOU 0(R9), X0; \
	MOVOU 16(R9), X1; \
	MOVOU 32(R9), X2; \
	MOVOU 48(R9), X3; \
	MOVOU 64(R9), X4; \
	MOVOU 80(R9), X5; \
	MOVOU 96(R9), X6; \
	MOVOU 112(R9), X7; \
	MOVO  X0, X8; \
	PUNPCKLWL X1, X0; \
	PUNPCKHWL X1, X8; \
	MOVO  X2, X9; \
	PUNPCKLWL X3, X2; \
	PUNPCKHWL X3, X9; \
	MOVO  X4, X10; \
	PUNPCKLWL X5, X4; \
	PUNPCKHWL X5, X10; \
	MOVO  X6, X11; \
	PUNPCKLWL X7, X6; \
	PUNPCKHWL X7, X11; \
	MOVO  X0, X1; \
	PUNPCKLLQ X2, X0; \
	PUNPCKHLQ X2, X1; \
	MOVO  X8, X3; \
	PUNPCKLLQ X9, X8; \
	PUNPCKHLQ X9, X3; \
	MOVO  X4, X5; \
	PUNPCKLLQ X6, X4; \
	PUNPCKHLQ X6, X5; \
	MOVO  X10, X7; \
	PUNPCKLLQ X11, X10; \
	PUNPCKHLQ X11, X7; \
	MOVO  X0, X2; \
	PUNPCKLQDQ X4, X0; \
	PUNPCKHQDQ X4, X2; \
	MOVO  X1, X6; \
	PUNPCKLQDQ X5, X1; \
	PUNPCKHQDQ X5, X6; \
	MOVO  X8, X9; \
	PUNPCKLQDQ X10, X8; \
	PUNPCKHQDQ X10, X9; \
	MOVO  X3, X11; \
	PUNPCKLQDQ X7, X3; \
	PUNPCKHQDQ X7, X11

#define PUTROW(X) \
	PADDW X12, X; \
	PACKUSWB X, X; \
	MOVQ  X, (R10); \
	ADDQ  BX, R10

// func idct8(dst *byte, stride int, coef *int16, q *[64]uint16, n int, ws *[128]int16)
TEXT ·idct8(SB), NOSPLIT, $0-48
	MOVQ dst+0(FP), DI
	MOVQ stride+8(FP), BX
	MOVQ coef+16(FP), SI
	MOVQ q+24(FP), DX
	MOVQ n+32(FP), CX
	MOVQ ws+40(FP), R8
	LEAQ 128(R8), R9
	LEAQ idctK<>(SB), R11

idct_block:
	// A block with only a DC coefficient is flat: skip the transform.
	MOVOU 16(SI), X0
	MOVOU 32(SI), X1
	POR   X1, X0
	MOVOU 48(SI), X1
	POR   X1, X0
	MOVOU 64(SI), X1
	POR   X1, X0
	MOVOU 80(SI), X1
	POR   X1, X0
	MOVOU 96(SI), X1
	POR   X1, X0
	MOVOU 112(SI), X1
	POR   X1, X0
	MOVOU (SI), X1
	PSRLO $2, X1
	POR   X1, X0
	PXOR  X1, X1
	PCMPEQW X1, X0
	PMOVMSKB X0, AX
	CMPL  AX, $0xffff
	JEQ   idct_dc

	MOVOU 0(SI), X0
	MOVOU 0(DX), X1
	PMULLW X1, X0
	MOVOU X0, 0(R8)
	MOVOU 16(SI), X0
	MOVOU 16(DX), X1
	PMULLW X1, X0
	MOVOU X0, 16(R8)
	MOVOU 32(SI), X0
	MOVOU 32(DX), X1
	PMULLW X1, X0
	MOVOU X0, 32(R8)
	MOVOU 48(SI), X0
	MOVOU 48(DX), X1
	PMULLW X1, X0
	MOVOU X0, 48(R8)
	MOVOU 64(SI), X0
	MOVOU 64(DX), X1
	PMULLW X1, X0
	MOVOU X0, 64(R8)
	MOVOU 80(SI), X0
	MOVOU 80(DX), X1
	PMULLW X1, X0
	MOVOU X0, 80(R8)
	MOVOU 96(SI), X0
	MOVOU 96(DX), X1
	PMULLW X1, X0
	MOVOU X0, 96(R8)
	MOVOU 112(SI), X0
	MOVOU 112(DX), X1
	PMULLW X1, X0
	MOVOU X0, 112(R8)

	HALF(PUNPCKLWL, 160, 11, 0)
	HALF(PUNPCKHWL, 160, 11, 8)
	TRANSPOSE
	MOVOU X0, 0(R8)
	MOVOU X2, 16(R8)
	MOVOU X1, 32(R8)
	MOVOU X6, 48(R8)
	MOVOU X8, 64(R8)
	MOVOU X9, 80(R8)
	MOVOU X3, 96(R8)
	MOVOU X11, 112(R8)
	HALF(PUNPCKLWL, 176, 18, 0)
	HALF(PUNPCKHWL, 176, 18, 8)
	TRANSPOSE
	MOVOU 192(R11), X12
	MOVQ  DI, R10
	PUTROW(X0)
	PUTROW(X2)
	PUTROW(X1)
	PUTROW(X6)
	PUTROW(X8)
	PUTROW(X9)
	PUTROW(X3)
	PUTROW(X11)

idct_next:
	ADDQ $128, SI
	ADDQ $8, DI
	DECQ CX
	JNZ  idct_block
	RET

idct_dc:
	// (sat16(4*dc*q) + 16) >> 5, level shifted and clamped.
	MOVWLZX (SI), AX
	MOVWLZX (DX), R10
	IMULL R10, AX
	MOVQ  AX, X0
	PSHUFLW $0, X0, X0
	PUNPCKLQDQ X0, X0
	PADDSW X0, X0
	PADDSW X0, X0
	MOVL  $0x00100010, AX
	MOVQ  AX, X1
	PSHUFL $0, X1, X1
	PADDSW X1, X0
	PSRAW $5, X0
	MOVOU 192(R11), X1
	PADDW X1, X0
	PACKUSWB X0, X0
	MOVQ  DI, R10
	MOVQ  X0, (R10)
	ADDQ  BX, R10
	MOVQ  X0, (R10)
	ADDQ  BX, R10
	MOVQ  X0, (R10)
	ADDQ  BX, R10
	MOVQ  X0, (R10)
	ADDQ  BX, R10
	MOVQ  X0, (R10)
	ADDQ  BX, R10
	MOVQ  X0, (R10)
	ADDQ  BX, R10
	MOVQ  X0, (R10)
	ADDQ  BX, R10
	MOVQ  X0, (R10)
	JMP   idct_next

// Pixel i's 3 bytes into dword i, the alpha byte from a zero (0x80).
DATA expandShuf<>+0(SB)/8, $0x8005040380020100
DATA expandShuf<>+8(SB)/8, $0x800b0a0980080706
GLOBL expandShuf<>(SB), RODATA|NOPTR, $16

// EXPAND4 shuffles 4 pixels from reg's bytes 0-11 and stores them at off.
#define EXPAND4(reg, off) \
	PSHUFB X7, reg; \
	POR    X6, reg; \
	MOVOU  reg, off(DI)

// func expandRGB16(dst, src *byte, n int)
// SSSE3, 16 pixels at a time: 48 bytes in 3 loads, realigned to 12-byte
// steps with PALIGNR.
TEXT ·expandRGB16(SB), NOSPLIT, $0-24
	MOVQ    dst+0(FP), DI
	MOVQ    src+8(FP), SI
	MOVQ    n+16(FP), CX
	MOVOU   expandShuf<>(SB), X7
	PCMPEQL X6, X6
	PSLLL   $24, X6

ex_loop:
	TESTQ   CX, CX
	JZ      ex_done
	MOVOU   0(SI), X0
	MOVOU   16(SI), X1
	MOVOU   32(SI), X2
	MOVO    X1, X3
	PALIGNR $12, X0, X3   // bytes 12-27
	MOVO    X2, X4
	PALIGNR $8, X1, X4    // bytes 24-39
	MOVO    X2, X5
	PSRLO   $4, X5        // bytes 36-47
	EXPAND4(X0, 0)
	EXPAND4(X3, 16)
	EXPAND4(X4, 32)
	EXPAND4(X5, 48)
	ADDQ    $48, SI
	ADDQ    $64, DI
	SUBQ    $16, CX
	JMP     ex_loop

ex_done:
	RET

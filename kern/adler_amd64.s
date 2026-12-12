#include "textflag.h"

// Each byte's weight, 32 less its place in a block.
DATA adlerTaps<>+0(SB)/8, $0x191a1b1c1d1e1f20
DATA adlerTaps<>+8(SB)/8, $0x1112131415161718
DATA adlerTaps<>+16(SB)/8, $0x090a0b0c0d0e0f10
DATA adlerTaps<>+24(SB)/8, $0x0102030405060708
GLOBL adlerTaps<>(SB), RODATA|NOPTR, $32

// ADLERSUM stores the sum of reg's dwords at off(DI).
#define ADLERSUM(reg, xreg, off) \
	VEXTRACTI128 $1, reg, X8; \
	VPADDD       X8, xreg, xreg; \
	VPSHUFD      $0x4e, xreg, X8; \
	VPADDD       X8, xreg, xreg; \
	VPSHUFD      $0xb1, xreg, X8; \
	VPADDD       X8, xreg, xreg; \
	VMOVD        xreg, off(DI)

// func adler32Blocks(p *byte, n int, sums *[3]uint32)
// AVX2, a block at a time: VPSADBW sums its bytes and VPMADDUBSW weighs
// them.
TEXT ·adler32Blocks(SB), NOSPLIT, $0-24
	MOVQ       p+0(FP), SI
	MOVQ       n+8(FP), CX
	MOVQ       sums+16(FP), DI
	VPXOR      Y1, Y1, Y1 // bytes
	VPXOR      Y2, Y2, Y2 // bytes before each block
	VPXOR      Y3, Y3, Y3 // weighed bytes
	VPXOR      Y5, Y5, Y5
	VMOVDQU    adlerTaps<>(SB), Y6
	VPCMPEQW   Y7, Y7, Y7
	VPSRLW     $15, Y7, Y7 // words of 1

ad_loop:
	VMOVDQU    (SI), Y0
	VPADDD     Y1, Y2, Y2
	VPSADBW    Y5, Y0, Y4
	VPADDD     Y4, Y1, Y1
	VPMADDUBSW Y6, Y0, Y4
	VPMADDWD   Y7, Y4, Y4
	VPADDD     Y4, Y3, Y3
	ADDQ       $32, SI
	DECQ       CX
	JNZ        ad_loop
	ADLERSUM(Y1, X1, 0)
	ADLERSUM(Y2, X2, 4)
	ADLERSUM(Y3, X3, 8)
	VZEROUPPER
	RET

#include "textflag.h"

DATA maskLow<>+0(SB)/8, $0x808080800c080400
DATA maskLow<>+8(SB)/8, $0x8080808080808080
DATA maskLow<>+16(SB)/8, $0x808080800c080400
DATA maskLow<>+24(SB)/8, $0x8080808080808080
GLOBL maskLow<>(SB), RODATA|NOPTR, $32

DATA maskConst<>+0(SB)/4, $0x3f000000
DATA maskConst<>+4(SB)/4, $0x437f0000
DATA maskConst<>+8(SB)/4, $0x000000ff
GLOBL maskConst<>(SB), RODATA|NOPTR, $12

// func coverMask8(mask *byte, acc *uint16, cov *float32, n int, k *[4]float32)
TEXT ·coverMask8(SB), NOSPLIT, $0-40
	MOVQ    mask+0(FP), DI
	MOVQ    acc+8(FP), SI
	MOVQ    cov+16(FP), DX
	MOVQ    n+24(FP), CX
	MOVQ    k+32(FP), AX
	VBROADCASTSS 0(AX), Y10
	VBROADCASTSS 4(AX), Y11
	VBROADCASTSS 8(AX), Y12
	VBROADCASTSS 12(AX), Y13
	VBROADCASTSS maskConst<>+0(SB), Y15
	VBROADCASTSS maskConst<>+4(SB), Y14
	VPBROADCASTD maskConst<>+8(SB), Y8
	VMOVDQU maskLow<>(SB), Y9
	XORQ    BX, BX

cm_loop:
	CMPQ    BX, CX
	JAE     cm_done
	VPMOVZXWD (SI)(BX*2), Y0
	VPMINUD Y8, Y0, Y0
	VCVTDQ2PS Y0, Y0
	VFMADD213PS Y10, Y11, Y0    // k0 + k1*a
	VMOVUPS (DX)(BX*4), Y1
	VFMADD213PS Y12, Y13, Y1    // k2 + k3*cov
	VMULPS  Y1, Y0, Y0
	VADDPS  Y15, Y0, Y0
	VMINPS  Y0, Y14, Y0         // NaN stays
	VCVTTPS2DQ Y0, Y0
	VPSHUFB Y9, Y0, Y0
	VEXTRACTI128 $1, Y0, X1
	VPUNPCKLDQ X1, X0, X0
	MOVQ    X0, (DI)(BX*1)
	ADDQ    $8, BX
	JMP     cm_loop

cm_done:
	VZEROUPPER
	RET

// func fullRun16(cov *byte, n int) int
// SSE2, 16 bytes at a time; the last 16 overlap those before.
TEXT ·fullRun16(SB), NOSPLIT, $0-24
	MOVQ     cov+0(FP), SI
	MOVQ     n+8(FP), CX
	LEAQ     -16(CX), BX // the last 16's start
	PCMPEQB  X1, X1
	XORQ     AX, AX

fr_loop:
	CMPQ     AX, BX
	JA       fr_last
	MOVOU    (SI)(AX*1), X0
	PCMPEQB  X1, X0
	PMOVMSKB X0, DX
	XORL     $0xffff, DX
	JNZ      fr_found
	ADDQ     $16, AX
	JMP      fr_loop

fr_last:
	CMPQ     AX, CX
	JAE      fr_all
	MOVQ     BX, AX
	MOVOU    (SI)(AX*1), X0
	PCMPEQB  X1, X0
	PMOVMSKB X0, DX
	XORL     $0xffff, DX
	JZ       fr_all

fr_found:
	BSFL     DX, DX
	ADDQ     DX, AX
	MOVQ     AX, ret+16(FP)
	RET

fr_all:
	MOVQ     CX, ret+16(FP)
	RET

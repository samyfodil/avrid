#include "textflag.h"

// RSTEP sets the 16 bytes at DI+R9 from the 17 at SI+R9 and DX+R9, SSE2.
#define RSTEP \
	MOVOU     (SI)(R9*1), X0; \
	MOVOU     1(SI)(R9*1), X1; \
	MOVOU     (DX)(R9*1), X2; \
	MOVOU     1(DX)(R9*1), X3; \
	MOVO      X0, X4; \
	PUNPCKLBW X15, X4; \
	PMULLW    X9, X4; \
	MOVO      X1, X5; \
	PUNPCKLBW X15, X5; \
	PMULLW    X10, X5; \
	PADDW     X5, X4; \
	MOVO      X2, X5; \
	PUNPCKLBW X15, X5; \
	PMULLW    X12, X5; \
	PADDW     X5, X4; \
	MOVO      X3, X5; \
	PUNPCKLBW X15, X5; \
	PMULLW    X13, X5; \
	PADDW     X5, X4; \
	PADDW     X11, X4; \
	PSRLW     $8, X4; \
	PUNPCKHBW X15, X0; \
	PMULLW    X9, X0; \
	PUNPCKHBW X15, X1; \
	PMULLW    X10, X1; \
	PADDW     X1, X0; \
	PUNPCKHBW X15, X2; \
	PMULLW    X12, X2; \
	PADDW     X2, X0; \
	PUNPCKHBW X15, X3; \
	PMULLW    X13, X3; \
	PADDW     X3, X0; \
	PADDW     X11, X0; \
	PSRLW     $8, X0; \
	PACKUSWB  X0, X4; \
	MOVOU     X4, (DI)(R9*1)

// RSTEP2 is RSTEP with AVX2.
#define RSTEP2 \
	VPMOVZXBW    (SI)(R9*1), Y0; \
	VPMULLW      Y9, Y0, Y0; \
	VPMOVZXBW    1(SI)(R9*1), Y1; \
	VPMULLW      Y10, Y1, Y1; \
	VPADDW       Y1, Y0, Y0; \
	VPMOVZXBW    (DX)(R9*1), Y1; \
	VPMULLW      Y12, Y1, Y1; \
	VPADDW       Y1, Y0, Y0; \
	VPMOVZXBW    1(DX)(R9*1), Y1; \
	VPMULLW      Y13, Y1, Y1; \
	VPADDW       Y1, Y0, Y0; \
	VPADDW       Y11, Y0, Y0; \
	VPSRLW       $8, Y0, Y0; \
	VEXTRACTI128 $1, Y0, X1; \
	VPACKUSWB    X1, X0, X0; \
	VMOVDQU      X0, (DI)(R9*1)

// func resampleRow(d, a, b *byte, n int, w0, w1 uint32)
// SSE2 or AVX2; the last 16 overlap those before.
TEXT ·resampleRow(SB), NOSPLIT, $0-40
	MOVQ    d+0(FP), DI
	MOVQ    a+8(FP), SI
	MOVQ    b+16(FP), DX
	MOVQ    n+24(FP), CX
	MOVL    w0+32(FP), AX
	MOVQ    AX, X8
	PSHUFLW $0x00, X8, X9
	PSHUFD  $0, X9, X9
	PSHUFLW $0x55, X8, X10
	PSHUFD  $0, X10, X10
	MOVL    w1+36(FP), AX
	MOVQ    AX, X8
	PSHUFLW $0x00, X8, X12
	PSHUFD  $0, X12, X12
	PSHUFLW $0x55, X8, X13
	PSHUFD  $0, X13, X13
	MOVL    $0x00800080, AX
	MOVQ    AX, X11
	PSHUFD  $0, X11, X11
	PXOR    X15, X15
	LEAQ    -16(CX), R10
	XORQ    R9, R9
	CMPB    ·avx2(SB), $0
	JNE     rr_avx2

rr_loop:
	CMPQ    R9, R10
	JGT     rr_last
	RSTEP
	ADDQ    $16, R9
	JMP     rr_loop

rr_last:
	CMPQ    R9, CX
	JAE     rr_done
	MOVQ    R10, R9
	RSTEP

rr_done:
	RET

rr_avx2:
	VPBROADCASTW X9, Y9
	VPBROADCASTW X10, Y10
	VPBROADCASTW X11, Y11
	VPBROADCASTW X12, Y12
	VPBROADCASTW X13, Y13

rr_loop2:
	CMPQ    R9, R10
	JGT     rr_last2
	RSTEP2
	ADDQ    $16, R9
	JMP     rr_loop2

rr_last2:
	CMPQ    R9, CX
	JAE     rr_done2
	MOVQ    R10, R9
	RSTEP2

rr_done2:
	VZEROUPPER
	RET

// func evenAlpha(p *byte, n int, a byte) bool
// SSE2; the last 16 overlap those before.
TEXT ·evenAlpha(SB), NOSPLIT, $0-25
	MOVQ    p+0(FP), SI
	MOVQ    n+8(FP), CX
	MOVBLZX a+16(FP), AX
	SHLL    $24, AX
	MOVL    $0xff000000, BX
	MOVQ    AX, X8
	PSHUFD  $0, X8, X8
	MOVQ    BX, X9
	PSHUFD  $0, X9, X9
	PXOR    X15, X15
	LEAQ    -16(CX), R10
	LEAQ    -64(CX), R11
	XORQ    R9, R9

ea_loop64:
	CMPQ    R9, R11
	JGT     ea_loop16
	MOVOU   (SI)(R9*1), X0
	MOVOU   16(SI)(R9*1), X1
	MOVOU   32(SI)(R9*1), X2
	MOVOU   48(SI)(R9*1), X3
	PXOR    X8, X0
	PXOR    X8, X1
	PXOR    X8, X2
	PXOR    X8, X3
	POR     X1, X0
	POR     X3, X2
	POR     X2, X0
	PAND    X9, X0
	PCMPEQL X15, X0
	PMOVMSKB X0, DX
	CMPL    DX, $0xffff
	JNE     ea_no
	ADDQ    $64, R9
	JMP     ea_loop64

ea_loop16:
	CMPQ    R9, R10
	JGT     ea_last16
	MOVOU   (SI)(R9*1), X0
	PXOR    X8, X0
	PAND    X9, X0
	PCMPEQL X15, X0
	PMOVMSKB X0, DX
	CMPL    DX, $0xffff
	JNE     ea_no
	ADDQ    $16, R9
	JMP     ea_loop16

ea_last16:
	CMPQ    R9, CX
	JAE     ea_yes
	MOVQ    R10, R9
	JMP     ea_loop16

ea_yes:
	MOVB    $1, ret+24(FP)
	RET

ea_no:
	MOVB    $0, ret+24(FP)
	RET

// LMASK sets X0 and X1 to the coverage of the 4 pixels whose mask bytes
// are in BX, each in all 4 words of its pixel, 2 pixels to a register.
#define LMASK \
	MOVQ       BX, X0; \
	PUNPCKLBW  X15, X0; \
	PUNPCKLWL  X0, X0; \
	MOVO       X0, X1; \
	PUNPCKLLQ  X0, X0; \
	PUNPCKHLQ  X1, X1

// lowpCover spreads the coverage of pixels 0..3, then 4..7, over their
// channels' words.
DATA lowpCover<>+0(SB)/8, $0x8000800080008000
DATA lowpCover<>+8(SB)/8, $0x8001800180018001
DATA lowpCover<>+16(SB)/8, $0x8002800280028002
DATA lowpCover<>+24(SB)/8, $0x8003800380038003
DATA lowpCover<>+32(SB)/8, $0x8004800480048004
DATA lowpCover<>+40(SB)/8, $0x8005800580058005
DATA lowpCover<>+48(SB)/8, $0x8006800680068006
DATA lowpCover<>+56(SB)/8, $0x8007800780078007
GLOBL lowpCover<>(SB), RODATA|NOPTR, $64

// LMASK8 sets Y0 and Y1 to the coverage at SI of pixels 0..3 and 4..7,
// and Y2 and Y3 to their pixels at DI, a word a channel.
#define LMASK8 \
	VPBROADCASTQ (SI), Y0; \
	VPSHUFB      Y13, Y0, Y1; \
	VPSHUFB      Y12, Y0, Y0; \
	VPMOVZXBW    (DI), Y2; \
	VPMOVZXBW    16(DI), Y3

// LSTORE8 stores the pixels in Y2 and Y3 at DI.
#define LSTORE8 \
	VPACKUSWB    Y3, Y2, Y2; \
	VPERMQ       $0xd8, Y2, Y2; \
	VMOVDQU      Y2, (DI)

// func blendLowp(dst, mask *byte, n int, s uint32)
// 8 pixels at a time with AVX2, or 4 with SSE2, skipping those with no
// coverage.
TEXT ·blendLowp(SB), NOSPLIT, $0-28
	MOVQ      dst+0(FP), DI
	MOVQ      mask+8(FP), SI
	MOVQ      n+16(FP), CX
	MOVL      s+24(FP), AX
	PXOR      X15, X15
	MOVQ      AX, X8
	PUNPCKLBW X15, X8
	PUNPCKLQDQ X8, X8
	MOVL      $0x00ff00ff, BX
	MOVQ      BX, X14
	PSHUFD    $0, X14, X14
	SHRL      $24, AX
	CMPB      ·avx2(SB), $0
	JEQ       bl_sse
	VPBROADCASTQ X8, Y8
	VPBROADCASTQ X14, Y14
	VMOVDQU   lowpCover<>+0(SB), Y12
	VMOVDQU   lowpCover<>+32(SB), Y13
	CMPL      AX, $255
	JNE       bl_over8

bl_lerp8:
	CMPQ      CX, $8
	JLT       bl_tail
	MOVQ      (SI), BX
	TESTQ     BX, BX
	JZ        bl_lerp8_next
	LMASK8
	VPSUBW    Y0, Y14, Y4
	VPMULLW   Y4, Y2, Y2
	VPMULLW   Y8, Y0, Y5
	VPADDW    Y5, Y2, Y2
	VPADDW    Y14, Y2, Y2
	VPSRLW    $8, Y2, Y2
	VPSUBW    Y1, Y14, Y4
	VPMULLW   Y4, Y3, Y3
	VPMULLW   Y8, Y1, Y5
	VPADDW    Y5, Y3, Y3
	VPADDW    Y14, Y3, Y3
	VPSRLW    $8, Y3, Y3
	LSTORE8

bl_lerp8_next:
	ADDQ      $32, DI
	ADDQ      $8, SI
	SUBQ      $8, CX
	JMP       bl_lerp8

bl_over8:
	CMPQ      CX, $8
	JLT       bl_tail
	MOVQ      (SI), BX
	TESTQ     BX, BX
	JZ        bl_over8_next
	LMASK8
	VPMULLW   Y8, Y0, Y0
	VPADDW    Y14, Y0, Y0
	VPSRLW    $8, Y0, Y0
	VPMULLW   Y8, Y1, Y1
	VPADDW    Y14, Y1, Y1
	VPSRLW    $8, Y1, Y1
	VPSHUFLW  $0xff, Y0, Y4
	VPSHUFHW  $0xff, Y4, Y4
	VPSUBW    Y4, Y14, Y4
	VPMULLW   Y4, Y2, Y2
	VPADDW    Y14, Y2, Y2
	VPSRLW    $8, Y2, Y2
	VPADDW    Y0, Y2, Y2
	VPSHUFLW  $0xff, Y1, Y5
	VPSHUFHW  $0xff, Y5, Y5
	VPSUBW    Y5, Y14, Y5
	VPMULLW   Y5, Y3, Y3
	VPADDW    Y14, Y3, Y3
	VPSRLW    $8, Y3, Y3
	VPADDW    Y1, Y3, Y3
	LSTORE8

bl_over8_next:
	ADDQ      $32, DI
	ADDQ      $8, SI
	SUBQ      $8, CX
	JMP       bl_over8

bl_tail:
	VZEROUPPER

bl_sse:
	CMPL      AX, $255
	JNE       bl_over

	// An opaque color: p*(255-c) + s*c + 255 >> 8.
bl_lerp:
	TESTQ     CX, CX
	JZ        bl_done
	MOVL      (SI), BX
	TESTL     BX, BX
	JZ        bl_lerp_next
	LMASK
	MOVOU     (DI), X2
	MOVO      X2, X3
	PUNPCKLBW X15, X2
	PUNPCKHBW X15, X3
	MOVO      X14, X4
	PSUBW     X0, X4
	PMULLW    X4, X2
	MOVO      X8, X5
	PMULLW    X0, X5
	PADDW     X5, X2
	PADDW     X14, X2
	PSRLW     $8, X2
	MOVO      X14, X4
	PSUBW     X1, X4
	PMULLW    X4, X3
	MOVO      X8, X5
	PMULLW    X1, X5
	PADDW     X5, X3
	PADDW     X14, X3
	PSRLW     $8, X3
	PACKUSWB  X3, X2
	MOVOU     X2, (DI)

bl_lerp_next:
	ADDQ      $16, DI
	ADDQ      $4, SI
	SUBQ      $4, CX
	JMP       bl_lerp

	// t = s*c + 255 >> 8, then t + (p*(255-t.a) + 255 >> 8).
bl_over:
	TESTQ     CX, CX
	JZ        bl_done
	MOVL      (SI), BX
	TESTL     BX, BX
	JZ        bl_over_next
	LMASK
	PMULLW    X8, X0
	PADDW     X14, X0
	PSRLW     $8, X0
	PMULLW    X8, X1
	PADDW     X14, X1
	PSRLW     $8, X1
	PSHUFLW   $0xff, X0, X4
	PSHUFHW   $0xff, X4, X4
	MOVO      X14, X5
	PSUBW     X4, X5
	PSHUFLW   $0xff, X1, X4
	PSHUFHW   $0xff, X4, X4
	MOVO      X14, X6
	PSUBW     X4, X6
	MOVOU     (DI), X2
	MOVO      X2, X3
	PUNPCKLBW X15, X2
	PUNPCKHBW X15, X3
	PMULLW    X5, X2
	PADDW     X14, X2
	PSRLW     $8, X2
	PADDW     X0, X2
	PMULLW    X6, X3
	PADDW     X14, X3
	PSRLW     $8, X3
	PADDW     X1, X3
	PACKUSWB  X3, X2
	MOVOU     X2, (DI)

bl_over_next:
	ADDQ      $16, DI
	ADDQ      $4, SI
	SUBQ      $4, CX
	JMP       bl_over

bl_done:
	RET

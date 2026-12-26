#include "textflag.h"

// SSE2, which every amd64 CPU has, with AVX2 paths where avx2 is set.

// func accumulate4(acc *float32, out *byte, n int, carry float32) float32
TEXT ·accumulate4(SB), NOSPLIT, $0-36
	MOVQ  acc+0(FP), SI
	MOVQ  out+8(FP), DI
	MOVQ  n+16(FP), CX
	MOVSS carry+24(FP), X7
	SHUFPS $0x00, X7, X7
	MOVL  $0x7fffffff, AX // |x| mask
	MOVQ  AX, X4
	PSHUFL $0, X4, X4
	MOVL  $0x3f800000, AX // 1.0
	MOVQ  AX, X5
	PSHUFL $0, X5, X5
	MOVL  $0x437f0000, AX // 255.0
	MOVQ  AX, X6
	PSHUFL $0, X6, X6
	MOVL  $0x3f000000, AX // 0.5
	MOVQ  AX, X8
	PSHUFL $0, X8, X8

acc_loop:
	TESTQ CX, CX
	JZ    acc_done
	MOVUPS (SI), X0
	MOVAPS X0, X1
	PSLLO $4, X1          // [0, a, b, c]
	ADDPS X1, X0          // [a, a+b, b+c, c+d]
	MOVAPS X0, X1
	PSLLO $8, X1          // [0, 0, a, a+b]
	ADDPS X1, X0
	ADDPS X7, X0          // + carry
	MOVAPS X0, X7
	SHUFPS $0xff, X7, X7  // carry = lane 3
	ANDPS X4, X0
	MINPS X5, X0
	MULPS X6, X0
	ADDPS X8, X0
	CVTTPS2PL X0, X0
	PACKSSLW X0, X0
	PACKUSWB X0, X0
	MOVQ  X0, AX
	MOVL  AX, (DI)
	ADDQ  $16, SI
	ADDQ  $4, DI
	SUBQ  $4, CX
	JMP   acc_loop

acc_done:
	MOVSS X7, ret+32(FP)
	RET

// div255 of the eight words in R, using T as scratch; C128 holds 128 per word.
#define DIV255(R, T, C128) \
	PADDW C128, R; \
	MOVO  R, T; \
	PSRLW $8, T; \
	PADDW T, R; \
	PSRLW $8, R

#define VDIV255(R, T, C128) \
	VPADDW C128, R, R; \
	VPSRLW $8, R, T; \
	VPADDW T, R, R; \
	VPSRLW $8, R, R


// VRHEAD, VRALPHA, VRDST and VRTAIL are the restore kernels' RHEAD, RALPHA, RDST and RTAIL on
// eight pixels, the dst pixels in Y14 from the start.
#define VRHEAD(skip) \
	VMOVDQU (SI), Y0; \
	VPSRLD $24, Y0, Y13; \
	VPCMPEQD Y7, Y13, Y13; \
	VPMOVMSKB Y13, AX; \
	CMPL  AX, $-1; \
	JEQ   skip; \
	VMOVDQU (DI), Y14; \
	VPUNPCKHBW Y7, Y0, Y1; \
	VPUNPCKLBW Y7, Y0, Y0; \
	VPMULLW Y5, Y0, Y0; \
	VPMULLW Y5, Y1, Y1
#define VRALPHA \
	VPSHUFLW $0xff, Y0, Y2; \
	VPSHUFHW $0xff, Y2, Y2; \
	VPSHUFLW $0xff, Y1, Y3; \
	VPSHUFHW $0xff, Y3, Y3
#define VRDST \
	VPUNPCKLBW Y7, Y14, Y10; \
	VPUNPCKHBW Y7, Y14, Y11; \
	VPMULLW Y2, Y10, Y10; \
	VPMULLW Y3, Y11, Y11
#define VRTAIL \
	VPACKUSWB Y1, Y0, Y0; \
	VPBLENDVB Y13, Y14, Y0, Y0; \
	VMOVDQU Y0, (DI)

// func blend4(dst *byte, mask *byte, n int, c, ca uint32)
TEXT ·blend4(SB), NOSPLIT, $0-32
	MOVQ  dst+0(FP), DI
	MOVQ  mask+8(FP), SI
	MOVQ  n+16(FP), CX
	PXOR  X7, X7
	MOVL  c+24(FP), AX
	MOVQ  AX, X6
	PSHUFL $0, X6, X6
	PUNPCKLBW X7, X6      // color as words, two pixels
	MOVL  ca+28(FP), AX
	MOVQ  AX, X5
	PSHUFLW $0, X5, X5
	PSHUFL $0, X5, X5     // ca in every word
	MOVL  $0x00800080, AX
	MOVQ  AX, X8
	PSHUFL $0, X8, X8     // 128 per word
	MOVL  $0x00ff00ff, AX
	MOVQ  AX, X9
	PSHUFL $0, X9, X9     // 255 per word

blend_loop:
	TESTQ CX, CX
	JZ    blend_done
	MOVL  (SI), AX
	MOVQ  AX, X0
	PUNPCKLBW X0, X0
	PUNPCKLWL X0, X0      // each mask byte four times
	MOVO  X0, X1
	PUNPCKLBW X7, X0      // pixels 0-1
	PUNPCKHBW X7, X1      // pixels 2-3
	PMULLW X5, X0
	PMULLW X5, X1
	DIV255(X0, X2, X8)    // a
	DIV255(X1, X3, X8)
	MOVO  X9, X2
	PSUBW X0, X2          // 255 - a
	MOVO  X9, X3
	PSUBW X1, X3
	MOVOU (DI), X10
	MOVO  X10, X11
	PUNPCKLBW X7, X10
	PUNPCKHBW X7, X11
	PMULLW X2, X10        // d * (255 - a)
	PMULLW X3, X11
	PMULLW X6, X0         // c * a
	PMULLW X6, X1
	PADDW X10, X0
	PADDW X11, X1
	DIV255(X0, X2, X8)
	DIV255(X1, X3, X8)
	PACKUSWB X1, X0
	MOVOU X0, (DI)
	ADDQ  $16, DI
	ADDQ  $4, SI
	SUBQ  $4, CX
	JMP   blend_loop

blend_done:
	RET

// func fill4(dst *byte, n int, color uint32)
TEXT ·fill4(SB), NOSPLIT, $0-20
	MOVQ  dst+0(FP), DI
	MOVQ  n+8(FP), CX
	MOVL  color+16(FP), AX
	MOVQ  AX, X0
	PSHUFL $0, X0, X0
	CMPB  ·avx2(SB), $0
	JEQ   fill_wide

	VPBROADCASTD X0, Y0

fill_y:
	CMPQ  CX, $32
	JLT   fill_ytail
	VMOVDQU Y0, (DI)
	VMOVDQU Y0, 32(DI)
	VMOVDQU Y0, 64(DI)
	VMOVDQU Y0, 96(DI)
	ADDQ  $128, DI
	SUBQ  $32, CX
	JMP   fill_y

fill_ytail:
	VZEROUPPER

fill_wide:
	CMPQ  CX, $16
	JLT   fill_loop
	MOVOU X0, (DI)
	MOVOU X0, 16(DI)
	MOVOU X0, 32(DI)
	MOVOU X0, 48(DI)
	ADDQ  $64, DI
	SUBQ  $16, CX
	JMP   fill_wide

fill_loop:
	TESTQ CX, CX
	JZ    fill_done
	MOVOU X0, (DI)
	ADDQ  $16, DI
	SUBQ  $4, CX
	JMP   fill_loop

fill_done:
	RET

// func affine1(dst, src *byte, n, stride, u, v, du, dv int)
TEXT ·affine1(SB), NOSPLIT, $0-64
	MOVQ  dst+0(FP), DI
	MOVQ  src+8(FP), SI
	MOVQ  n+16(FP), CX
	MOVQ  stride+24(FP), DX
	MOVQ  u+32(FP), R8
	MOVQ  v+40(FP), R9
	MOVQ  du+48(FP), R10
	MOVQ  dv+56(FP), R11
	PXOR  X7, X7
	MOVL  $0x00400040, AX
	MOVQ  AX, X8
	PSHUFL $0, X8, X8     // 64 per word

aff_loop:
	TESTQ CX, CX
	JZ    aff_done
	MOVQ  R9, AX
	SARQ  $16, AX
	IMULQ DX, AX
	MOVQ  R8, BX
	SARQ  $16, BX
	LEAQ  (AX)(BX*4), AX
	ADDQ  SI, AX          // the top left source pixel
	MOVQ  R8, BX
	SHRQ  $9, BX
	ANDQ  $127, BX        // fx
	MOVQ  BX, X4
	PSHUFLW $0, X4, X4
	MOVQ  $128, R12
	SUBQ  BX, R12
	MOVQ  R12, X3
	PSHUFLW $0, X3, X3
	PUNPCKLQDQ X4, X3     // horizontal weights: 128-fx x4, fx x4
	MOVQ  R9, BX
	SHRQ  $9, BX
	ANDQ  $127, BX        // fy
	MOVQ  BX, X6
	PSHUFLW $0, X6, X6
	MOVQ  $128, R12
	SUBQ  BX, R12
	MOVQ  R12, X5
	PSHUFLW $0, X5, X5
	PUNPCKLQDQ X6, X5     // vertical weights: 128-fy x4, fy x4
	MOVQ  (AX), X0        // the top pixels
	MOVQ  (AX)(DX*1), X1  // the bottom pixels
	PUNPCKLBW X7, X0
	PUNPCKLBW X7, X1
	PMULLW X3, X0
	PMULLW X3, X1
	PSHUFL $0x4e, X0, X2
	PADDW X2, X0
	PSHUFL $0x4e, X1, X2
	PADDW X2, X1
	PADDW X8, X0
	PADDW X8, X1
	PSRLW $7, X0          // h0 in words 0-3
	PSRLW $7, X1          // h1 in words 0-3
	PUNPCKLQDQ X1, X0
	PMULLW X5, X0
	PSHUFL $0x4e, X0, X2
	PADDW X2, X0
	PADDW X8, X0
	PSRLW $7, X0
	PACKUSWB X0, X0
	MOVQ  X0, AX
	MOVL  AX, (DI)
	ADDQ  $4, DI
	ADDQ  R10, R8
	ADDQ  R11, R9
	DECQ  CX
	JMP   aff_loop

aff_done:
	RET

// func indexAny2(p *byte, n int, c1, c2 byte) int
TEXT ·indexAny2(SB), NOSPLIT, $0-32
	MOVQ  p+0(FP), SI
	MOVQ  n+8(FP), CX
	MOVBLZX c1+16(FP), AX
	MOVQ  AX, X1
	PUNPCKLBW X1, X1
	PSHUFLW $0, X1, X1
	PSHUFL $0, X1, X1
	MOVBLZX c2+17(FP), AX
	MOVQ  AX, X2
	PUNPCKLBW X2, X2
	PSHUFLW $0, X2, X2
	PSHUFL $0, X2, X2
	XORQ  DX, DX

scan_loop:
	CMPQ  DX, CX
	JAE   scan_none
	MOVOU (SI)(DX*1), X0
	MOVO  X0, X3
	PCMPEQB X1, X0
	PCMPEQB X2, X3
	POR   X3, X0
	PMOVMSKB X0, AX
	TESTL AX, AX
	JNZ   scan_found
	ADDQ  $16, DX
	JMP   scan_loop

scan_found:
	BSFL  AX, AX
	ADDQ  DX, AX
	MOVQ  AX, ret+24(FP)
	RET

scan_none:
	MOVQ  $-1, ret+24(FP)
	RET

// func scale1(dst, row0, row1 *byte, n, x, dx, fy int)
TEXT ·scale1(SB), NOSPLIT, $0-56
	MOVQ  dst+0(FP), DI
	MOVQ  row0+8(FP), SI
	MOVQ  row1+16(FP), DX
	MOVQ  n+24(FP), CX
	MOVQ  x+32(FP), R8
	MOVQ  dx+40(FP), R9
	PXOR  X7, X7
	MOVQ  fy+48(FP), AX
	MOVQ  AX, X6
	PSHUFLW $0, X6, X6    // fy, words 0-3
	MOVQ  $128, BX
	SUBQ  AX, BX
	MOVQ  BX, X5
	PSHUFLW $0, X5, X5
	PUNPCKLQDQ X6, X5     // vertical weights: 128-fy x4, fy x4
	MOVL  $0x00400040, AX
	MOVQ  AX, X8
	PSHUFL $0, X8, X8     // 64 per word
	MOVL  $0x00800080, AX
	MOVQ  AX, X9
	PSHUFL $0, X9, X9     // 128 per word
	MOVL  $0x00ff00ff, AX
	MOVQ  AX, X10
	PSHUFL $0, X10, X10   // 255 per word

scale_loop:
	TESTQ CX, CX
	JZ    scale_done
	MOVQ  R8, AX
	SHRQ  $16, AX         // sx
	MOVQ  R8, BX
	SHRQ  $9, BX
	ANDQ  $127, BX        // fx
	MOVQ  BX, X4
	PSHUFLW $0, X4, X4
	MOVQ  $128, R10
	SUBQ  BX, R10
	MOVQ  R10, X3
	PSHUFLW $0, X3, X3
	PUNPCKLQDQ X4, X3     // horizontal weights: 128-fx x4, fx x4
	MOVQ  (SI)(AX*4), X0  // row0 pixels sx, sx+1
	MOVQ  (DX)(AX*4), X1  // row1 pixels sx, sx+1
	PUNPCKLBW X7, X0
	PUNPCKLBW X7, X1
	PMULLW X3, X0
	PMULLW X3, X1
	PSHUFL $0x4e, X0, X2
	PADDW X2, X0
	PSHUFL $0x4e, X1, X2
	PADDW X2, X1
	PADDW X8, X0
	PADDW X8, X1
	PSRLW $7, X0          // h0 in words 0-3
	PSRLW $7, X1          // h1 in words 0-3
	PUNPCKLQDQ X1, X0
	PMULLW X5, X0
	PSHUFL $0x4e, X0, X2
	PADDW X2, X0
	PADDW X8, X0
	PSRLW $7, X0          // source pixel s in words 0-3
	PSHUFLW $0xff, X0, X2 // its alpha x4
	MOVO  X10, X3
	PSUBW X2, X3          // 255 - a
	MOVL  (DI), AX
	MOVQ  AX, X1
	PUNPCKLBW X7, X1
	PMULLW X3, X1
	PADDW X9, X1
	MOVO  X1, X2
	PSRLW $8, X2
	PADDW X2, X1
	PSRLW $8, X1          // round(d * (255 - a) / 255)
	PADDW X1, X0
	PACKUSWB X0, X0
	MOVQ  X0, AX
	MOVL  AX, (DI)
	ADDQ  $4, DI
	ADDQ  R9, R8
	DECQ  CX
	JMP   scale_loop

scale_done:
	RET

// func composite4(dst, src *byte, n int, alpha uint32)
TEXT ·composite4(SB), NOSPLIT, $0-28
	MOVQ  dst+0(FP), DI
	MOVQ  src+8(FP), SI
	MOVQ  n+16(FP), CX
	PXOR  X7, X7
	MOVL  alpha+24(FP), AX
	MOVQ  AX, X5
	PSHUFLW $0, X5, X5
	PSHUFL $0, X5, X5     // alpha in every word
	MOVL  $0x00800080, AX
	MOVQ  AX, X8
	PSHUFL $0, X8, X8     // 128 per word
	MOVL  $0x00ff00ff, AX
	MOVQ  AX, X9
	PSHUFL $0, X9, X9     // 255 per word
	CMPB  ·avx2(SB), $0
	JEQ   comp_loop
	VPBROADCASTW X5, Y5
	VPBROADCASTW X8, Y8
	VPBROADCASTW X9, Y9
	VPXOR Y7, Y7, Y7

comp_y:
	CMPQ  CX, $8
	JLT   comp_ytail
	VMOVDQU (SI), Y0
	VPUNPCKHBW Y7, Y0, Y1
	VPUNPCKLBW Y7, Y0, Y0
	VPMULLW Y5, Y0, Y0
	VPMULLW Y5, Y1, Y1
	VDIV255(Y0, Y2, Y8)
	VDIV255(Y1, Y3, Y8)
	VPSHUFLW $0xff, Y0, Y2
	VPSHUFHW $0xff, Y2, Y2
	VPSHUFLW $0xff, Y1, Y3
	VPSHUFHW $0xff, Y3, Y3
	VPSUBW Y2, Y9, Y4
	VPSUBW Y3, Y9, Y6
	VMOVDQU (DI), Y10
	VPUNPCKHBW Y7, Y10, Y11
	VPUNPCKLBW Y7, Y10, Y10
	VPMULLW Y4, Y10, Y10
	VPMULLW Y6, Y11, Y11
	VDIV255(Y10, Y2, Y8)
	VDIV255(Y11, Y3, Y8)
	VPADDW Y10, Y0, Y0
	VPADDW Y11, Y1, Y1
	VPACKUSWB Y1, Y0, Y0
	VMOVDQU Y0, (DI)
	ADDQ  $32, DI
	ADDQ  $32, SI
	SUBQ  $8, CX
	JMP   comp_y

comp_ytail:
	VZEROUPPER

comp_loop:
	TESTQ CX, CX
	JZ    comp_done
	MOVOU (SI), X0
	MOVO  X0, X1
	PUNPCKLBW X7, X0      // pixels 0-1
	PUNPCKHBW X7, X1      // pixels 2-3
	PMULLW X5, X0
	PMULLW X5, X1
	DIV255(X0, X2, X8)    // src * alpha
	DIV255(X1, X3, X8)
	PSHUFLW $0xff, X0, X2
	PSHUFHW $0xff, X2, X2 // each pixel's alpha in its four words
	PSHUFLW $0xff, X1, X3
	PSHUFHW $0xff, X3, X3
	MOVO  X9, X4
	PSUBW X2, X4          // 255 - alpha'
	MOVO  X9, X6
	PSUBW X3, X6
	MOVOU (DI), X10
	MOVO  X10, X11
	PUNPCKLBW X7, X10
	PUNPCKHBW X7, X11
	PMULLW X4, X10
	PMULLW X6, X11
	DIV255(X10, X2, X8)   // dst * (255 - alpha')
	DIV255(X11, X3, X8)
	PADDW X10, X0
	PADDW X11, X1
	PACKUSWB X1, X0       // saturates at 255
	MOVOU X0, (DI)
	ADDQ  $16, DI
	ADDQ  $16, SI
	SUBQ  $4, CX
	JMP   comp_loop

comp_done:
	RET

// func restore4(dst, src *byte, n int, alpha uint32)
TEXT ·restore4(SB), NOSPLIT, $0-28
	MOVQ  dst+0(FP), DI
	MOVQ  src+8(FP), SI
	MOVQ  n+16(FP), CX
	PXOR  X7, X7
	MOVL  alpha+24(FP), AX
	MOVQ  AX, X5
	PSHUFLW $0, X5, X5
	PSHUFL $0, X5, X5     // alpha in every word
	MOVL  $0x00800080, AX
	MOVQ  AX, X8
	PSHUFL $0, X8, X8     // 128 per word
	MOVL  $0x01000100, AX
	MOVQ  AX, X9
	PSHUFL $0, X9, X9     // 256 per word
	MOVL  $0x00ff00ff, AX
	MOVQ  AX, X12
	PSHUFL $0, X12, X12   // a byte's bits per word
	CMPB  ·avx2(SB), $0
	JEQ   rest_loop
	VPBROADCASTW X5, Y5
	VPBROADCASTW X8, Y8
	VPBROADCASTW X9, Y9
	VPBROADCASTW X12, Y12
	VPXOR Y7, Y7, Y7

rest_y:
	CMPQ  CX, $8
	JLT   rest_ytail
	VRHEAD(rest_ynext)
	VDIV255(Y0, Y2, Y8)
	VDIV255(Y1, Y3, Y8)
	VRALPHA
	VPSUBW Y2, Y9, Y2
	VPSUBW Y3, Y9, Y3
	VRDST
	VPSRLW $8, Y10, Y10
	VPSRLW $8, Y11, Y11
	VPADDW Y10, Y0, Y0
	VPADDW Y11, Y1, Y1
	VPAND  Y12, Y0, Y0
	VPAND  Y12, Y1, Y1
	VRTAIL

rest_ynext:
	ADDQ  $32, DI
	ADDQ  $32, SI
	SUBQ  $8, CX
	JMP   rest_y

rest_ytail:
	VZEROUPPER

rest_loop:
	TESTQ CX, CX
	JZ    rest_done
	MOVOU (SI), X0
	MOVO  X0, X13
	PSRLL $24, X13
	PCMPEQL X7, X13       // pixels of src with no alpha, left alone
	PMOVMSKB X13, AX
	CMPL  AX, $0xffff
	JEQ   rest_next
	MOVO  X0, X1
	PUNPCKLBW X7, X0      // pixels 0-1
	PUNPCKHBW X7, X1      // pixels 2-3
	PMULLW X5, X0
	PMULLW X5, X1
	DIV255(X0, X2, X8)    // src * alpha
	DIV255(X1, X3, X8)
	PSHUFLW $0xff, X0, X2
	PSHUFHW $0xff, X2, X2 // each pixel's alpha in its four words
	PSHUFLW $0xff, X1, X3
	PSHUFHW $0xff, X3, X3
	MOVO  X9, X4
	PSUBW X2, X4          // 256 - alpha'
	MOVO  X9, X6
	PSUBW X3, X6
	MOVOU (DI), X10
	MOVO  X10, X14
	MOVO  X10, X11
	PUNPCKLBW X7, X10
	PUNPCKHBW X7, X11
	PMULLW X4, X10
	PMULLW X6, X11
	PSRLW $8, X10         // dst * (256 - alpha') >> 8
	PSRLW $8, X11
	PADDW X10, X0
	PADDW X11, X1
	PAND  X12, X0         // cut to a byte
	PAND  X12, X1
	PACKUSWB X1, X0
	PAND  X13, X14
	PANDN X0, X13
	POR   X14, X13
	MOVOU X13, (DI)

rest_next:
	ADDQ  $16, DI
	ADDQ  $16, SI
	SUBQ  $4, CX
	JMP   rest_loop

rest_done:
	RET

// func stream64(dst, src *byte, n int)
TEXT ·stream64(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	CMPB ·avx2(SB), $0
	JEQ  stream_loop

stream_y:
	TESTQ    CX, CX
	JZ       stream_ydone
	VMOVDQU  0(SI), Y0
	VMOVDQU  32(SI), Y1
	VMOVNTDQ Y0, 0(DI)
	VMOVNTDQ Y1, 32(DI)
	ADDQ     $64, SI
	ADDQ     $64, DI
	SUBQ     $64, CX
	JMP      stream_y

stream_ydone:
	VZEROUPPER
	RET

stream_loop:
	TESTQ CX, CX
	JZ    stream_done
	MOVOU 0(SI), X0
	MOVOU 16(SI), X1
	MOVOU 32(SI), X2
	MOVOU 48(SI), X3
	MOVNTO X0, 0(DI)
	MOVNTO X1, 16(DI)
	MOVNTO X2, 32(DI)
	MOVNTO X3, 48(DI)
	ADDQ  $64, SI
	ADDQ  $64, DI
	SUBQ  $64, CX
	JMP   stream_loop

stream_done:
	RET

// func streamFill64(dst *byte, n int, color uint32)
TEXT ·streamFill64(SB), NOSPLIT, $0-20
	MOVQ   dst+0(FP), DI
	MOVQ   n+8(FP), CX
	MOVL   color+16(FP), AX
	MOVQ   AX, X0
	PSHUFL $0, X0, X0
	CMPB   ·avx2(SB), $0
	JEQ    sfill_loop

	VPBROADCASTD X0, Y0

sfill_y:
	TESTQ    CX, CX
	JZ       sfill_ydone
	VMOVNTDQ Y0, 0(DI)
	VMOVNTDQ Y0, 32(DI)
	ADDQ     $64, DI
	SUBQ     $64, CX
	JMP      sfill_y

sfill_ydone:
	VZEROUPPER
	RET

sfill_loop:
	TESTQ  CX, CX
	JZ     sfill_done
	MOVNTO X0, 0(DI)
	MOVNTO X0, 16(DI)
	MOVNTO X0, 32(DI)
	MOVNTO X0, 48(DI)
	ADDQ   $64, DI
	SUBQ   $64, CX
	JMP    sfill_loop

sfill_done:
	RET

// func streamFence()
TEXT ·streamFence(SB), NOSPLIT, $0-0
	SFENCE
	RET

// func blendRect(dst *byte, dstride int, mask *byte, mstride, w, h int, c, ca uint32)
TEXT ·blendRect(SB), NOSPLIT, $0-56
	MOVQ  dst+0(FP), DI
	MOVQ  dstride+8(FP), R8
	MOVQ  mask+16(FP), SI
	MOVQ  mstride+24(FP), R9
	MOVQ  w+32(FP), R10
	MOVQ  h+40(FP), R11
	PXOR  X7, X7
	MOVL  c+48(FP), AX
	MOVQ  AX, X6
	PSHUFL $0, X6, X6
	MOVO  X6, X12         // the color in every pixel
	PUNPCKLBW X7, X6      // color as words, two pixels
	MOVL  ca+52(FP), BX
	MOVL  BX, AX
	MOVQ  AX, X5
	PSHUFLW $0, X5, X5
	PSHUFL $0, X5, X5     // ca in every word
	MOVL  $0x00800080, AX
	MOVQ  AX, X8
	PSHUFL $0, X8, X8     // 128 per word
	MOVL  $0x00ff00ff, AX
	MOVQ  AX, X9
	PSHUFL $0, X9, X9     // 255 per word

rect_row:
	TESTQ R11, R11
	JZ    rect_done
	MOVQ  DI, R12
	MOVQ  SI, R13
	MOVQ  R10, CX

rect_quad:
	CMPQ  CX, $4
	JLT   rect_tail
	MOVL  (R13), AX
	// Glyph masks are mostly empty or full: four empty pixels are left
	// alone, and four full ones of an opaque color take the color.
	TESTL AX, AX
	JZ    rect_adv
	CMPL  AX, $-1
	JNE   rect_mix
	CMPL  BX, $255
	JNE   rect_mix
	MOVOU X12, (R12)
	JMP   rect_adv

rect_mix:
	MOVQ  AX, X0
	PUNPCKLBW X0, X0
	PUNPCKLWL X0, X0      // each mask byte four times
	MOVO  X0, X1
	PUNPCKLBW X7, X0      // pixels 0-1
	PUNPCKHBW X7, X1      // pixels 2-3
	PMULLW X5, X0
	PMULLW X5, X1
	DIV255(X0, X2, X8)    // a
	DIV255(X1, X3, X8)
	MOVO  X9, X2
	PSUBW X0, X2          // 255 - a
	MOVO  X9, X3
	PSUBW X1, X3
	MOVOU (R12), X10
	MOVO  X10, X11
	PUNPCKLBW X7, X10
	PUNPCKHBW X7, X11
	PMULLW X2, X10        // d * (255 - a)
	PMULLW X3, X11
	PMULLW X6, X0         // c * a
	PMULLW X6, X1
	PADDW X10, X0
	PADDW X11, X1
	DIV255(X0, X2, X8)
	DIV255(X1, X3, X8)
	PACKUSWB X1, X0
	MOVOU X0, (R12)

rect_adv:
	ADDQ  $16, R12
	ADDQ  $4, R13
	SUBQ  $4, CX
	JMP   rect_quad

rect_tail:
	TESTQ CX, CX
	JZ    rect_next
	MOVBLZX (R13), AX
	TESTL AX, AX
	JZ    rect_tadv
	MOVQ  AX, X0
	PUNPCKLBW X0, X0
	PUNPCKLWL X0, X0
	PUNPCKLBW X7, X0      // the mask byte in the pixel's four words
	PMULLW X5, X0
	DIV255(X0, X2, X8)    // a
	MOVO  X9, X2
	PSUBW X0, X2          // 255 - a
	MOVL  (R12), AX
	MOVQ  AX, X10
	PUNPCKLBW X7, X10
	PMULLW X2, X10        // d * (255 - a)
	PMULLW X6, X0         // c * a
	PADDW X10, X0
	DIV255(X0, X2, X8)
	PACKUSWB X0, X0
	MOVQ  X0, AX
	MOVL  AX, (R12)

rect_tadv:
	ADDQ  $4, R12
	INCQ  R13
	DECQ  CX
	JMP   rect_tail

rect_next:
	ADDQ  R8, DI
	ADDQ  R9, SI
	DECQ  R11
	JMP   rect_row

rect_done:
	RET

// R = (A*k + 2^23) >> 24 for the four dwords of A, with k in the even
// dwords of X6 and 2^23 in both qwords of X5; T is scratch.
#define BOXSCALE(A, R, T) \
	MOVO  A, R; \
	PMULULQ X6, R; \
	MOVO  A, T; \
	PSRLQ $32, T; \
	PMULULQ X6, T; \
	PADDQ X5, R; \
	PADDQ X5, T; \
	PSRLQ $24, R; \
	PSRLQ $24, T; \
	PSLLQ $32, T; \
	POR   T, R

// func boxRow1(dst, pad *byte, n, l, r int, k uint32, sum *[4]uint32)
TEXT ·boxRow1(SB), NOSPLIT, $0-56
	MOVQ  dst+0(FP), DI
	MOVQ  pad+8(FP), SI
	MOVQ  n+16(FP), CX
	MOVQ  l+24(FP), AX
	MOVQ  r+32(FP), BX
	MOVL  k+40(FP), DX
	MOVQ  sum+48(FP), R8
	LEAQ  1(AX)(BX*1), R9
	LEAQ  (SI)(R9*4), R9  // the pixel each step adds
	LEAQ  4(SI), R10      // the one it drops
	PXOR  X7, X7
	MOVOU (R8), X0        // the sums
	MOVQ  DX, X6
	PSHUFL $0, X6, X6
	MOVQ  $0x800000, AX
	MOVQ  AX, X5
	PUNPCKLQDQ X5, X5

brow_loop:
	TESTQ CX, CX
	JZ    brow_done
	MOVL  (R9), AX
	MOVQ  AX, X1
	PUNPCKLBW X7, X1
	PUNPCKLWL X7, X1
	PADDL X1, X0
	BOXSCALE(X0, X2, X3)
	PACKSSLW X2, X2
	PACKUSWB X2, X2
	MOVQ  X2, AX
	MOVL  AX, (DI)
	MOVL  (R10), AX
	MOVQ  AX, X1
	PUNPCKLBW X7, X1
	PUNPCKLWL X7, X1
	PSUBL X1, X0
	ADDQ  $4, DI
	ADDQ  $4, R9
	ADDQ  $4, R10
	DECQ  CX
	JMP   brow_loop

brow_done:
	MOVOU X0, (R8)
	RET

// WIDEN splits the sixteen bytes of A into dwords: A gets 0-3, B 4-7,
// C 8-11 and D 12-15; X7 is zero.
#define WIDEN(A, B, C, D) \
	MOVO  A, C; \
	PUNPCKLBW X7, A; \
	PUNPCKHBW X7, C; \
	MOVO  A, B; \
	PUNPCKLWL X7, A; \
	PUNPCKHWL X7, B; \
	MOVO  C, D; \
	PUNPCKLWL X7, C; \
	PUNPCKHWL X7, D

// func boxCol1(acc *uint32, in, old, out *byte, n int, k uint32)
TEXT ·boxCol1(SB), NOSPLIT, $0-44
	MOVQ  acc+0(FP), R8
	MOVQ  in+8(FP), SI
	MOVQ  old+16(FP), R9
	MOVQ  out+24(FP), DI
	MOVQ  n+32(FP), CX
	MOVL  k+40(FP), DX
	PXOR  X7, X7
	MOVQ  DX, X6
	PSHUFL $0, X6, X6
	MOVQ  $0x800000, AX
	MOVQ  AX, X5
	PUNPCKLQDQ X5, X5

bcol_loop:
	TESTQ CX, CX
	JZ    bcol_done
	MOVOU (SI), X0
	WIDEN(X0, X1, X2, X3)
	MOVOU (R8), X8
	MOVOU 16(R8), X9
	MOVOU 32(R8), X10
	MOVOU 48(R8), X11
	PADDL X0, X8
	PADDL X1, X9
	PADDL X2, X10
	PADDL X3, X11
	BOXSCALE(X8, X0, X4)
	BOXSCALE(X9, X1, X4)
	BOXSCALE(X10, X2, X4)
	BOXSCALE(X11, X3, X4)
	PACKSSLW X1, X0
	PACKSSLW X3, X2
	PACKUSWB X2, X0
	MOVOU X0, (DI)
	MOVOU (R9), X0
	WIDEN(X0, X1, X2, X3)
	PSUBL X0, X8
	PSUBL X1, X9
	PSUBL X2, X10
	PSUBL X3, X11
	MOVOU X8, (R8)
	MOVOU X9, 16(R8)
	MOVOU X10, 32(R8)
	MOVOU X11, 48(R8)
	ADDQ  $64, R8
	ADDQ  $16, SI
	ADDQ  $16, R9
	ADDQ  $16, DI
	SUBQ  $16, CX
	JMP   bcol_loop

bcol_done:
	RET

// func colorMatrix1(px *byte, n int, cols *int32)
// SSE4.1: called only where colorAsm is set.
TEXT ·colorMatrix1(SB), NOSPLIT, $0-24
	MOVQ  px+0(FP), DI
	MOVQ  n+8(FP), CX
	MOVQ  cols+16(FP), SI
	MOVOU (SI), X8        // the matrix's columns
	MOVOU 16(SI), X9
	MOVOU 32(SI), X10
	MOVOU 48(SI), X11
	MOVOU 64(SI), X12     // the offsets, with the rounding
	LEAQ  ·invAlpha(SB), R8
	PXOR  X7, X7
	MOVL  $0x8000, AX
	MOVQ  AX, X6
	PSHUFL $0, X6, X6     // 2^15 per dword
	MOVL  $255, AX
	MOVQ  AX, X5
	PSHUFL $0, X5, X5     // 255 per dword
	MOVQ  $0x00ff000000000000, AX
	MOVQ  AX, X13         // 255 in word 3
	MOVQ  $0x0000ffffffffffff, AX
	MOVQ  AX, X14         // words 0-2
	MOVL  $0x00800080, AX
	MOVQ  AX, X15
	PSHUFL $0, X15, X15   // 128 per word

cm_loop:
	TESTQ CX, CX
	JZ    cm_done
	MOVL  (DI), AX
	MOVL  AX, BX
	SHRL  $24, BX         // a
	MOVL  (R8)(BX*4), DX  // 255/a
	MOVQ  AX, X0
	PMOVZXBD X0, X0
	MOVQ  DX, X1
	PSHUFL $0, X1, X1
	PMULLD X1, X0
	PADDL X6, X0
	PSRLL $16, X0
	PMINSD X5, X0
	PINSRD $3, BX, X0     // straight r, g, b and a
	PSHUFL $0x00, X0, X1
	PMULLD X8, X1
	PSHUFL $0x55, X0, X2
	PMULLD X9, X2
	PADDL X2, X1
	PSHUFL $0xaa, X0, X2
	PMULLD X10, X2
	PADDL X2, X1
	PSHUFL $0xff, X0, X2
	PMULLD X11, X2
	PADDL X2, X1
	PADDL X12, X1
	PSRAL $12, X1
	PACKSSLW X1, X1
	PACKUSWB X1, X1       // clamped to levels
	PUNPCKLBW X7, X1
	PSHUFLW $0xff, X1, X2
	PAND  X14, X2
	POR   X13, X2         // a', a', a', 255
	PMULLW X2, X1
	DIV255(X1, X3, X15)   // premultiplied
	PACKUSWB X1, X1
	MOVQ  X1, AX
	MOVL  AX, (DI)
	ADDQ  $4, DI
	DECQ  CX
	JMP   cm_loop

cm_done:
	RET

// blitSpread repeats each of a lane's mask bytes for its pixel's four
// bytes: bytes 0-3 in the low lane and 4-7 in the high.
DATA blitSpread<>+0(SB)/8, $0x0101010100000000
DATA blitSpread<>+8(SB)/8, $0x0303030302020202
DATA blitSpread<>+16(SB)/8, $0x0505050504040404
DATA blitSpread<>+24(SB)/8, $0x0707070706060606
GLOBL blitSpread<>(SB), RODATA|NOPTR, $32

// func blit4(dst, mask, two *byte, n int, pm, mode uint32)
// Each pixel's channels as words: s = m+1, the blitAntiH blend
// pm*s>>8 + d*(256 - ca*s>>8)>>8, and where two marks it, for mode 1
// (pm*s2 + d*(256-s2))>>8 with s2 = m + m>>7, for mode 2
// (pm*s + d*ds)>>8 with ds = (p + p>>8)>>8, p = 0xffff - ca*s.
TEXT ·blit4(SB), NOSPLIT, $0-40
	MOVQ  dst+0(FP), DI
	MOVQ  mask+8(FP), SI
	MOVQ  two+16(FP), DX
	MOVQ  n+24(FP), CX
	MOVL  mode+36(FP), BX
	PXOR  X15, X15
	MOVL  pm+32(FP), AX
	MOVQ  AX, X14
	PSHUFL $0, X14, X14
	PUNPCKLBW X15, X14    // pm as words, two pixels
	SHRL  $24, AX
	MOVQ  AX, X13
	PSHUFLW $0, X13, X13
	PSHUFL $0, X13, X13   // ca in every word
	MOVL  $0x00010001, AX
	MOVQ  AX, X12
	PSHUFL $0, X12, X12   // 1 per word
	MOVO  X12, X11
	PSLLW $8, X11         // 256 per word
	CMPB  ·avx2(SB), $0
	JEQ   blit_loop
	VPBROADCASTQ X14, Y14
	VPBROADCASTW X13, Y13
	VPBROADCASTW X12, Y12
	VPBROADCASTW X11, Y11
	VPXOR Y15, Y15, Y15

blit_y:
	// As blit_loop, eight pixels at a time: pixels 0-1 and 4-5 in the
	// low words' lanes, 2-3 and 6-7 in the high.
	CMPQ  CX, $8
	JLT   blit_ytail
	VPBROADCASTQ (SI), Y0
	VPSHUFB blitSpread<>(SB), Y0, Y0
	VPUNPCKHBW Y15, Y0, Y1
	VPUNPCKLBW Y15, Y0, Y0
	VMOVDQU (DI), Y2
	VPUNPCKHBW Y15, Y2, Y3
	VPUNPCKLBW Y15, Y2, Y2
	VPADDW  Y12, Y0, Y4
	VPADDW  Y12, Y1, Y5
	VPMULLW Y13, Y4, Y6
	VPMULLW Y13, Y5, Y7
	VPSRLW  $8, Y6, Y8
	VPSUBW  Y8, Y11, Y9
	VPMULLW Y2, Y9, Y9
	VPSRLW  $8, Y9, Y9
	VPSRLW  $8, Y7, Y8
	VPSUBW  Y8, Y11, Y10
	VPMULLW Y3, Y10, Y10
	VPSRLW  $8, Y10, Y10
	VPMULLW Y14, Y4, Y8
	VPSRLW  $8, Y8, Y8
	VPADDW  Y8, Y9, Y9
	VPMULLW Y14, Y5, Y8
	VPSRLW  $8, Y8, Y8
	VPADDW  Y8, Y10, Y10
	TESTL BX, BX
	JZ    blit_ystore
	CMPL  BX, $1
	JNE   blit_ytwo
	VPSRLW  $7, Y0, Y4
	VPADDW  Y0, Y4, Y4
	VPSRLW  $7, Y1, Y5
	VPADDW  Y1, Y5, Y5
	VPSUBW  Y4, Y11, Y6
	VPMULLW Y2, Y6, Y6
	VPMULLW Y14, Y4, Y4
	VPADDW  Y6, Y4, Y4
	VPSRLW  $8, Y4, Y4
	VPSUBW  Y5, Y11, Y7
	VPMULLW Y3, Y7, Y7
	VPMULLW Y14, Y5, Y5
	VPADDW  Y7, Y5, Y5
	VPSRLW  $8, Y5, Y5
	JMP   blit_ypick

blit_ytwo:
	VPCMPEQW Y8, Y8, Y8
	VPXOR   Y8, Y6, Y6
	VPXOR   Y8, Y7, Y7
	VPSRLW  $8, Y8, Y8
	VPSRLW  $8, Y6, Y0
	VPAND   Y8, Y6, Y6
	VPADDW  Y0, Y6, Y6
	VPSRLW  $8, Y6, Y6
	VPADDW  Y0, Y6, Y6
	VPSRLW  $8, Y7, Y1
	VPAND   Y8, Y7, Y7
	VPADDW  Y1, Y7, Y7
	VPSRLW  $8, Y7, Y7
	VPADDW  Y1, Y7, Y7
	VPMULLW Y2, Y6, Y6
	VPMULLW Y14, Y4, Y4
	VPADDW  Y6, Y4, Y4
	VPSRLW  $8, Y4, Y4
	VPMULLW Y3, Y7, Y7
	VPMULLW Y14, Y5, Y5
	VPADDW  Y7, Y5, Y5
	VPSRLW  $8, Y5, Y5

blit_ypick:
	VPBROADCASTQ (DX), Y0
	VPSHUFB blitSpread<>(SB), Y0, Y0
	VPUNPCKHBW Y15, Y0, Y1
	VPUNPCKLBW Y15, Y0, Y0
	VPCMPEQW Y15, Y0, Y0
	VPCMPEQW Y15, Y1, Y1
	VPAND   Y0, Y9, Y9
	VPANDN  Y4, Y0, Y0
	VPOR    Y0, Y9, Y9
	VPAND   Y1, Y10, Y10
	VPANDN  Y5, Y1, Y1
	VPOR    Y1, Y10, Y10
	ADDQ  $8, DX

blit_ystore:
	VPACKUSWB Y10, Y9, Y9
	VMOVDQU Y9, (DI)
	ADDQ  $32, DI
	ADDQ  $8, SI
	SUBQ  $8, CX
	JMP   blit_y

blit_ytail:
	VZEROUPPER

blit_loop:
	TESTQ CX, CX
	JZ    blit_done
	MOVL  (SI), AX
	MOVQ  AX, X0
	PUNPCKLBW X0, X0
	PUNPCKLWL X0, X0      // each mask byte four times
	MOVO  X0, X1
	PUNPCKLBW X15, X0     // m, pixels 0-1
	PUNPCKHBW X15, X1     // m, pixels 2-3
	MOVOU (DI), X2
	MOVO  X2, X3
	PUNPCKLBW X15, X2     // d
	PUNPCKHBW X15, X3
	MOVO  X0, X4
	PADDW X12, X4         // s
	MOVO  X1, X5
	PADDW X12, X5
	MOVO  X4, X6
	PMULLW X13, X6        // ca*s
	MOVO  X5, X7
	PMULLW X13, X7
	MOVO  X6, X8
	PSRLW $8, X8
	MOVO  X11, X9
	PSUBW X8, X9          // 256 - ca*s>>8
	PMULLW X2, X9
	PSRLW $8, X9          // d*inv >> 8
	MOVO  X7, X8
	PSRLW $8, X8
	MOVO  X11, X10
	PSUBW X8, X10
	PMULLW X3, X10
	PSRLW $8, X10
	MOVO  X4, X8
	PMULLW X14, X8
	PSRLW $8, X8
	PADDW X8, X9          // blitAntiH, pixels 0-1
	MOVO  X5, X8
	PMULLW X14, X8
	PSRLW $8, X8
	PADDW X8, X10         // pixels 2-3
	TESTL BX, BX
	JZ    blit_store
	CMPL  BX, $1
	JNE   blit_two
	// mode 1: s2 = m + m>>7.
	MOVO  X0, X4
	PSRLW $7, X4
	PADDW X0, X4
	MOVO  X1, X5
	PSRLW $7, X5
	PADDW X1, X5
	MOVO  X11, X6
	PSUBW X4, X6
	PMULLW X2, X6
	PMULLW X14, X4
	PADDW X6, X4
	PSRLW $8, X4
	MOVO  X11, X7
	PSUBW X5, X7
	PMULLW X3, X7
	PMULLW X14, X5
	PADDW X7, X5
	PSRLW $8, X5
	JMP   blit_pick

blit_two:
	// mode 2: p = ^(ca*s), ds = p>>8 + ((p&255) + p>>8)>>8.
	PCMPEQW X8, X8
	PXOR  X8, X6
	PXOR  X8, X7
	MOVO  X6, X0
	PSRLW $8, X0
	MOVL  $0x00ff00ff, AX
	MOVQ  AX, X8
	PSHUFL $0, X8, X8
	PAND  X8, X6
	PADDW X0, X6
	PSRLW $8, X6
	PADDW X0, X6          // ds, pixels 0-1
	MOVO  X7, X1
	PSRLW $8, X1
	PAND  X8, X7
	PADDW X1, X7
	PSRLW $8, X7
	PADDW X1, X7
	PMULLW X2, X6
	PMULLW X14, X4
	PADDW X6, X4
	PSRLW $8, X4
	PMULLW X3, X7
	PMULLW X14, X5
	PADDW X7, X5
	PSRLW $8, X5

blit_pick:
	// The marked pixels take the second blend.
	MOVL  (DX), AX
	MOVQ  AX, X0
	PUNPCKLBW X0, X0
	PUNPCKLWL X0, X0
	MOVO  X0, X1
	PUNPCKLBW X15, X0
	PUNPCKHBW X15, X1
	PCMPEQW X15, X0       // unmarked
	PCMPEQW X15, X1
	PAND  X0, X9
	PANDN X4, X0
	POR   X0, X9
	PAND  X1, X10
	PANDN X5, X1
	POR   X1, X10
	ADDQ  $4, DX

blit_store:
	PACKUSWB X10, X9
	MOVOU X9, (DI)
	ADDQ  $16, DI
	ADDQ  $4, SI
	SUBQ  $4, CX
	JMP   blit_loop

blit_done:
	RET

// func span4(dst *byte, n int, pm uint32)
TEXT ·span4(SB), NOSPLIT, $0-20
	MOVQ  dst+0(FP), DI
	MOVQ  n+8(FP), CX
	PXOR  X15, X15
	MOVL  pm+16(FP), AX
	MOVQ  AX, X14
	PSHUFL $0, X14, X14
	PUNPCKLBW X15, X14    // pm as words
	SHRL  $24, AX
	NEGL  AX
	ADDL  $256, AX
	MOVQ  AX, X13
	PSHUFLW $0, X13, X13
	PSHUFL $0, X13, X13   // 256 - ca in every word

span_loop:
	TESTQ CX, CX
	JZ    span_done
	MOVOU (DI), X0
	MOVO  X0, X1
	PUNPCKLBW X15, X0
	PUNPCKHBW X15, X1
	PMULLW X13, X0
	PMULLW X13, X1
	PSRLW $8, X0
	PSRLW $8, X1
	PADDW X14, X0
	PADDW X14, X1
	PACKUSWB X1, X0
	MOVOU X0, (DI)
	ADDQ  $16, DI
	SUBQ  $4, CX
	JMP   span_loop

span_done:
	RET

// RHEAD loads 4 pixels of src into X0 and, unless none has alpha, sets
// X13 to the pixels without, X14 and X10 to dst, and X0 and X1 to src
// times scale, X5, as words, pixels 0-1 and 2-3.
#define RHEAD(skip) \
	MOVOU (SI), X0; \
	MOVO  X0, X13; \
	PSRLL $24, X13; \
	PCMPEQL X7, X13; \
	PMOVMSKB X13, AX; \
	CMPL  AX, $0xffff; \
	JEQ   skip; \
	MOVOU (DI), X10; \
	MOVO  X10, X14; \
	MOVO  X0, X1; \
	PUNPCKLBW X7, X0; \
	PUNPCKHBW X7, X1; \
	PMULLW X5, X0; \
	PMULLW X5, X1

// RALPHA sets X2 and X3 to each pixel's word 3 of X0 and X1 in its four.
#define RALPHA \
	PSHUFLW $0xff, X0, X2; \
	PSHUFHW $0xff, X2, X2; \
	PSHUFLW $0xff, X1, X3; \
	PSHUFHW $0xff, X3, X3

// RDST sets X10 and X11 to dst, X10, times X2 and X3, words.
#define RDST \
	MOVO  X10, X11; \
	PUNPCKLBW X7, X10; \
	PUNPCKHBW X7, X11; \
	PMULLW X2, X10; \
	PMULLW X3, X11

// RTAIL packs X0 and X1 and stores them, but dst's own pixels, X14, where
// src has no alpha, X13.
#define RTAIL \
	PACKUSWB X1, X0; \
	PAND  X13, X14; \
	PANDN X0, X13; \
	POR   X14, X13; \
	MOVOU X13, (DI)

// RSCALE puts scale, AX, in every word of X5, and zeroes X7.
#define RSCALE \
	MOVQ  AX, X5; \
	PSHUFLW $0, X5, X5; \
	PSHUFL $0, X5, X5; \
	PXOR  X7, X7

// func restoreSaved4(dst, src *byte, n int, scale uint32)
TEXT ·restoreSaved4(SB), NOSPLIT, $0-28
	MOVQ  dst+0(FP), DI
	MOVQ  src+8(FP), SI
	MOVQ  n+16(FP), CX
	MOVL  scale+24(FP), AX
	RSCALE
	PCMPEQW X15, X15
	MOVO  X15, X12
	PSRLW $8, X12 // 0xff
	CMPB  ·avx2(SB), $0
	JEQ   saved_loop
	VPBROADCASTW X5, Y5
	VPXOR Y7, Y7, Y7
	VPCMPEQW Y15, Y15, Y15
	VPSRLW $8, Y15, Y12

saved_y:
	CMPQ CX, $8
	JLT  saved_ytail
	VRHEAD(saved_ynext)
	VRALPHA
	VPXOR  Y15, Y2, Y2
	VPXOR  Y15, Y3, Y3
	VPSRLW $8, Y2, Y4
	VPAND  Y12, Y2, Y2
	VPADDW Y4, Y2, Y2
	VPSRLW $8, Y2, Y2
	VPADDW Y4, Y2, Y2
	VPSRLW $8, Y3, Y4
	VPAND  Y12, Y3, Y3
	VPADDW Y4, Y3, Y3
	VPSRLW $8, Y3, Y3
	VPADDW Y4, Y3, Y3
	VRDST
	VPADDW Y10, Y0, Y0
	VPADDW Y11, Y1, Y1
	VPSRLW $8, Y0, Y0
	VPSRLW $8, Y1, Y1
	VRTAIL

saved_ynext:
	ADDQ $32, SI
	ADDQ $32, DI
	SUBQ $8, CX
	JMP  saved_y

saved_ytail:
	VZEROUPPER

saved_loop:
	TESTQ CX, CX
	JZ    saved_done
	RHEAD(saved_next)
	RALPHA
	PXOR  X15, X2 // 0xffff less the scaled alpha
	PXOR  X15, X3
	MOVO  X2, X4 // (p + p>>8) >> 8 is q + (r + q) >> 8, p = q<<8 | r
	PSRLW $8, X4
	PAND  X12, X2
	PADDW X4, X2
	PSRLW $8, X2
	PADDW X4, X2
	MOVO  X3, X4
	PSRLW $8, X4
	PAND  X12, X3
	PADDW X4, X3
	PSRLW $8, X3
	PADDW X4, X3
	RDST
	PADDW X10, X0
	PADDW X11, X1
	PSRLW $8, X0
	PSRLW $8, X1
	RTAIL

saved_next:
	ADDQ $16, SI
	ADDQ $16, DI
	SUBQ $4, CX
	JMP  saved_loop

saved_done:
	RET

// func restoreScaled4(dst, src *byte, n int, scale uint32)
TEXT ·restoreScaled4(SB), NOSPLIT, $0-28
	MOVQ  dst+0(FP), DI
	MOVQ  src+8(FP), SI
	MOVQ  n+16(FP), CX
	MOVL  scale+24(FP), AX
	RSCALE
	PCMPEQW X12, X12
	PSRLW $8, X12 // 0xff
	MOVO  X12, X9
	PSRLW $7, X9
	PSLLW $8, X9 // 256
	CMPB  ·avx2(SB), $0
	JEQ   scaled_loop
	VPBROADCASTW X5, Y5
	VPXOR Y7, Y7, Y7
	VPCMPEQW Y12, Y12, Y12
	VPSRLW $8, Y12, Y12
	VPSRLW $7, Y12, Y9
	VPSLLW $8, Y9, Y9

scaled_y:
	CMPQ CX, $8
	JLT  scaled_ytail
	VRHEAD(scaled_ynext)
	VPSRLW $8, Y0, Y0
	VPSRLW $8, Y1, Y1
	VRALPHA
	VPSUBW Y2, Y9, Y2
	VPSUBW Y3, Y9, Y3
	VRDST
	VPSRLW $8, Y10, Y10
	VPSRLW $8, Y11, Y11
	VPADDW Y10, Y0, Y0
	VPADDW Y11, Y1, Y1
	VPAND  Y12, Y0, Y0
	VPAND  Y12, Y1, Y1
	VRTAIL

scaled_ynext:
	ADDQ $32, SI
	ADDQ $32, DI
	SUBQ $8, CX
	JMP  scaled_y

scaled_ytail:
	VZEROUPPER

scaled_loop:
	TESTQ CX, CX
	JZ    scaled_done
	RHEAD(scaled_next)
	PSRLW $8, X0
	PSRLW $8, X1
	RALPHA
	MOVO  X9, X4
	PSUBW X2, X4
	MOVO  X4, X2
	MOVO  X9, X4
	PSUBW X3, X4
	MOVO  X4, X3
	RDST
	PSRLW $8, X10
	PSRLW $8, X11
	PADDW X10, X0
	PADDW X11, X1
	PAND  X12, X0
	PAND  X12, X1
	RTAIL

scaled_next:
	ADDQ $16, SI
	ADDQ $16, DI
	SUBQ $4, CX
	JMP  scaled_loop

scaled_done:
	RET

// func restoreSurface4(dst, src *byte, n int, scale uint32)
TEXT ·restoreSurface4(SB), NOSPLIT, $0-28
	MOVQ  dst+0(FP), DI
	MOVQ  src+8(FP), SI
	MOVQ  n+16(FP), CX
	MOVL  scale+24(FP), AX
	RSCALE
	PCMPEQW X12, X12
	PSRLW $8, X12 // 0xff
	MOVO  X12, X8
	PSRLW $7, X8
	PSLLW $7, X8 // 128
	CMPB  ·avx2(SB), $0
	JEQ   surface_loop
	VPBROADCASTW X5, Y5
	VPXOR Y7, Y7, Y7
	VPCMPEQW Y12, Y12, Y12
	VPSRLW $8, Y12, Y12
	VPSRLW $7, Y12, Y8
	VPSLLW $7, Y8, Y8

surface_y:
	CMPQ CX, $8
	JLT  surface_ytail
	VRHEAD(surface_ynext)
	VPSRLW $8, Y0, Y0
	VPSRLW $8, Y1, Y1
	VRALPHA
	VPSUBW Y2, Y12, Y2
	VPSUBW Y3, Y12, Y3
	VRDST
	VDIV255(Y10, Y4, Y8)
	VDIV255(Y11, Y4, Y8)
	VPADDW Y10, Y0, Y0
	VPADDW Y11, Y1, Y1
	VPAND  Y12, Y0, Y0
	VPAND  Y12, Y1, Y1
	VRTAIL

surface_ynext:
	ADDQ $32, SI
	ADDQ $32, DI
	SUBQ $8, CX
	JMP  surface_y

surface_ytail:
	VZEROUPPER

surface_loop:
	TESTQ CX, CX
	JZ    surface_done
	RHEAD(surface_next)
	PSRLW $8, X0
	PSRLW $8, X1
	RALPHA
	MOVO  X12, X4
	PSUBW X2, X4
	MOVO  X4, X2
	MOVO  X12, X4
	PSUBW X3, X4
	MOVO  X4, X3
	RDST
	DIV255(X10, X4, X8)
	DIV255(X11, X4, X8)
	PADDW X10, X0
	PADDW X11, X1
	PAND  X12, X0
	PAND  X12, X1
	RTAIL

surface_next:
	ADDQ $16, SI
	ADDQ $16, DI
	SUBQ $4, CX
	JMP  surface_loop

surface_done:
	RET

// CMUNPREM unpremultiplies channel reg by 255/a in Y2: reg*inv+2^15 >> 16,
// at most 255.
#define CMUNPREM(reg) \
	VPMULLD Y2, reg, reg; \
	VPADDD  Y14, reg, reg; \
	VPSRLD  $16, reg, reg; \
	VPMINUD Y15, reg, reg

// CMOUT sets out to output channel k's level: the straight r, g, b and a
// in Y1, Y3, Y5 and Y4 by the matrix's row k, plus its offset, >>12,
// clamped to 0..255.
#define CMOUT(k, out) \
	VPBROADCASTD (4*k)(SI), Y6; \
	VPMULLD Y1, Y6, Y6; \
	VPBROADCASTD (16+4*k)(SI), Y7; \
	VPMULLD Y3, Y7, Y7; \
	VPADDD  Y7, Y6, Y6; \
	VPBROADCASTD (32+4*k)(SI), Y7; \
	VPMULLD Y5, Y7, Y7; \
	VPADDD  Y7, Y6, Y6; \
	VPBROADCASTD (48+4*k)(SI), Y7; \
	VPMULLD Y4, Y7, Y7; \
	VPADDD  Y7, Y6, Y6; \
	VPBROADCASTD (64+4*k)(SI), Y7; \
	VPADDD  Y7, Y6, Y6; \
	VPSRAD  $12, Y6, Y6; \
	VPMAXSD Y12, Y6, Y6; \
	VPMINSD Y15, Y6, out

// CMPREM premultiplies level reg by the alpha in Y11: div255(reg*a).
#define CMPREM(reg) \
	VPMULLW Y11, reg, reg; \
	VPADDD  Y13, reg, reg; \
	VPSRLD  $8, reg, Y6; \
	VPADDD  Y6, reg, reg; \
	VPSRLD  $8, reg, reg

// CMOUT16 is CMOUT with the coefficients in 16 bits, paired by input
// channel at R9, for the straight r and g in Y1's words and b and a in
// Y5's.
#define CMOUT16(k, out) \
	VPBROADCASTD (4*k)(R9), Y6; \
	VPMADDWD     Y1, Y6, Y6; \
	VPBROADCASTD (16+4*k)(R9), Y7; \
	VPMADDWD     Y5, Y7, Y7; \
	VPADDD       Y7, Y6, Y6; \
	VPBROADCASTD (64+4*k)(SI), Y7; \
	VPADDD       Y7, Y6, Y6; \
	VPSRAD       $12, Y6, Y6; \
	VPMAXSD      Y12, Y6, Y6; \
	VPMINSD      Y15, Y6, out

// func colorMatrixBlock(px *byte, n int, cols *int32, pairs *uint32)
// 8 pixels at a time, each channel in a vector's dwords. 255/a is
// gathered unless the 8 alphas are one.
TEXT ·colorMatrixBlock(SB), NOSPLIT, $0-32
	MOVQ         px+0(FP), DI
	MOVQ         n+8(FP), CX
	MOVQ         cols+16(FP), SI
	MOVQ         pairs+24(FP), R9
	LEAQ         ·invAlpha(SB), R8
	VPCMPEQD     Y15, Y15, Y15
	VPSRLD       $24, Y15, Y15     // 255
	VPCMPEQD     Y14, Y14, Y14
	VPSRLD       $31, Y14, Y14
	VPSLLD       $15, Y14, Y14     // 2^15
	VPSRLD       $8, Y14, Y13      // 128
	VPXOR        Y12, Y12, Y12

cmb_loop:
	TESTQ        CX, CX
	JZ           cmb_done
	VMOVDQU      (DI), Y0
	VPSRLD       $24, Y0, Y4       // a
	VPAND        Y15, Y0, Y1
	VPSRLD       $8, Y0, Y3
	VPAND        Y15, Y3, Y3
	VPSRLD       $16, Y0, Y5
	VPAND        Y15, Y5, Y5
	VPBROADCASTD X4, Y2
	VPCMPEQD     Y4, Y2, Y6
	VPMOVMSKB    Y6, AX
	CMPL         AX, $-1
	JNE          cmb_gather
	VMOVD        X4, AX
	CMPL         AX, $255
	JEQ          cmb_straight      // as 255/255 leaves levels
	MOVL         (R8)(AX*4), AX
	VMOVD        AX, X2
	VPBROADCASTD X2, Y2
	JMP          cmb_unprem

cmb_gather:
	VPCMPEQD     Y6, Y6, Y6
	VPGATHERDD   Y6, (R8)(Y4*4), Y2

cmb_unprem:
	CMUNPREM(Y1)
	CMUNPREM(Y3)
	CMUNPREM(Y5)

cmb_straight:
	TESTQ        R9, R9
	JNZ          cmb_pairs
	CMOUT(3, Y11)
	CMOUT(0, Y8)
	CMOUT(1, Y9)
	CMOUT(2, Y10)
	JMP          cmb_prem

cmb_pairs:
	VPSLLD       $16, Y3, Y6
	VPOR         Y6, Y1, Y1        // r, g
	VPSLLD       $16, Y4, Y6
	VPOR         Y6, Y5, Y5        // b, a
	CMOUT16(3, Y11)
	CMOUT16(0, Y8)
	CMOUT16(1, Y9)
	CMOUT16(2, Y10)

cmb_prem:
	CMPREM(Y8)
	CMPREM(Y9)
	CMPREM(Y10)
	VPSLLD       $8, Y9, Y9
	VPOR         Y9, Y8, Y8
	VPSLLD       $16, Y10, Y10
	VPOR         Y10, Y8, Y8
	VPSLLD       $24, Y11, Y11
	VPOR         Y11, Y8, Y8
	VMOVDQU      Y8, (DI)
	ADDQ         $32, DI
	SUBQ         $8, CX
	JMP          cmb_loop

cmb_done:
	VZEROUPPER
	RET

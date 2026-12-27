#include "textflag.h"

// Bytes 0x80, 3, 4 and 64, words 0x0900 and 63, then bytes 0xfe.
DATA vp8Consts<>+0(SB)/8, $0x8080808080808080
DATA vp8Consts<>+8(SB)/8, $0x8080808080808080
DATA vp8Consts<>+16(SB)/8, $0x0303030303030303
DATA vp8Consts<>+24(SB)/8, $0x0303030303030303
DATA vp8Consts<>+32(SB)/8, $0x0404040404040404
DATA vp8Consts<>+40(SB)/8, $0x0404040404040404
DATA vp8Consts<>+48(SB)/8, $0x4040404040404040
DATA vp8Consts<>+56(SB)/8, $0x4040404040404040
DATA vp8Consts<>+64(SB)/8, $0x0900090009000900
DATA vp8Consts<>+72(SB)/8, $0x0900090009000900
DATA vp8Consts<>+80(SB)/8, $0x003f003f003f003f
DATA vp8Consts<>+88(SB)/8, $0x003f003f003f003f
DATA vp8Consts<>+96(SB)/8, $0xfefefefefefefefe
DATA vp8Consts<>+104(SB)/8, $0xfefefefefefefefe
GLOBL vp8Consts<>(SB), RODATA|NOPTR, $112

// The filters work on 16 lanes across an edge, p3..q3 in X0..X7. R8
// holds the inner and macroblock edge limits and R9 the interior limit
// and hev threshold, each a byte repeated through a dword.

// VP8MASK leaves in X8 0xff where a lane is filtered, 2|p0-q0| + |p1-q1|>>1
// at most the limit PSHUFD's lim picks from R8 and every step at most the
// interior limit, and in X9 0xff where its edge variance is not high.
#define VP8MASK(lim) \
	MOVO      X2, X9; \
	PSUBUSB   X3, X9; \
	MOVO      X3, X8; \
	PSUBUSB   X2, X8; \
	PMAXUB    X8, X9; \
	MOVO      X5, X8; \
	PSUBUSB   X4, X8; \
	PMAXUB    X8, X9; \
	MOVO      X4, X8; \
	PSUBUSB   X5, X8; \
	PMAXUB    X8, X9; \
	MOVO      X0, X10; \
	PSUBUSB   X1, X10; \
	MOVO      X1, X8; \
	PSUBUSB   X0, X8; \
	PMAXUB    X8, X10; \
	MOVO      X1, X8; \
	PSUBUSB   X2, X8; \
	PMAXUB    X8, X10; \
	MOVO      X2, X8; \
	PSUBUSB   X1, X8; \
	PMAXUB    X8, X10; \
	MOVO      X6, X8; \
	PSUBUSB   X5, X8; \
	PMAXUB    X8, X10; \
	MOVO      X5, X8; \
	PSUBUSB   X6, X8; \
	PMAXUB    X8, X10; \
	MOVO      X7, X8; \
	PSUBUSB   X6, X8; \
	PMAXUB    X8, X10; \
	MOVO      X6, X8; \
	PSUBUSB   X7, X8; \
	PMAXUB    X8, X10; \
	PMAXUB    X9, X10; \
	MOVQ      R9, X12; \
	PSHUFD    $0x00, X12, X11; \
	PSHUFD    $0x55, X12, X12; \
	PSUBUSB   X11, X10; \
	PSUBUSB   X12, X9; \
	MOVO      X3, X8; \
	PSUBUSB   X4, X8; \
	MOVO      X4, X11; \
	PSUBUSB   X3, X11; \
	POR       X11, X8; \
	PADDUSB   X8, X8; \
	MOVO      X2, X11; \
	PSUBUSB   X5, X11; \
	MOVO      X5, X12; \
	PSUBUSB   X2, X12; \
	POR       X12, X11; \
	MOVOU     vp8Consts<>+96(SB), X13; \
	PAND      X13, X11; \
	PSRLW     $1, X11; \
	PADDUSB   X11, X8; \
	MOVQ      R8, X12; \
	PSHUFD    lim, X12, X12; \
	PSUBUSB   X12, X8; \
	POR       X10, X8; \
	PXOR      X12, X12; \
	PCMPEQB   X12, X8; \
	PCMPEQB   X12, X9

// VP8SHR3 sets t to x>>3, signed bytes, with u.
#define VP8SHR3(x, t, u) \
	PXOR      t, t; \
	PUNPCKLBW x, t; \
	PSRAW     $11, t; \
	PXOR      u, u; \
	PUNPCKHBW x, u; \
	PSRAW     $11, u; \
	PACKSSWB  u, t

// VP8UPDATE adds the words lo and hi >>7 to p and subtracts them from q,
// signed bytes saturating, with t and u.
#define VP8UPDATE(p, q, lo, hi, t, u) \
	MOVO      lo, t; \
	PSRAW     $7, t; \
	MOVO      hi, u; \
	PSRAW     $7, u; \
	PACKSSWB  u, t; \
	PADDSB    t, p; \
	PSUBSB    t, q

// VP8FILTER6 is the macroblock edge filter: where the variance is high it
// moves p0 and q0 by a = 3(q0-p0) + (p1-q1), else p2..q2 by 9a, 18a and
// 27a, +63 >>7, with every sum saturating in signed bytes.
#define VP8FILTER6 \
	MOVOU     vp8Consts<>+0(SB), X15; \
	PXOR      X15, X1; \
	PXOR      X15, X2; \
	PXOR      X15, X3; \
	PXOR      X15, X4; \
	PXOR      X15, X5; \
	PXOR      X15, X6; \
	MOVO      X2, X10; \
	PSUBSB    X5, X10; \
	MOVO      X4, X11; \
	PSUBSB    X3, X11; \
	PADDSB    X11, X10; \
	PADDSB    X11, X10; \
	PADDSB    X11, X10; \
	PAND      X8, X10; \
	MOVO      X9, X11; \
	PANDN     X10, X11; \
	MOVOU     vp8Consts<>+16(SB), X12; \
	PADDSB    X11, X12; \
	MOVOU     vp8Consts<>+32(SB), X13; \
	PADDSB    X11, X13; \
	VP8SHR3(X12, X14, X15); \
	PADDSB    X14, X3; \
	VP8SHR3(X13, X14, X15); \
	PSUBSB    X14, X4; \
	PAND      X9, X10; \
	PXOR      X11, X11; \
	PUNPCKLBW X10, X11; \
	PXOR      X12, X12; \
	PUNPCKHBW X10, X12; \
	MOVOU     vp8Consts<>+64(SB), X13; \
	PMULHW    X13, X11; \
	PMULHW    X13, X12; \
	MOVOU     vp8Consts<>+80(SB), X13; \
	MOVO      X11, X14; \
	PADDW     X13, X14; \
	MOVO      X12, X15; \
	PADDW     X13, X15; \
	VP8UPDATE(X1, X6, X14, X15, X8, X9); \
	PADDW     X11, X14; \
	PADDW     X12, X15; \
	VP8UPDATE(X2, X5, X14, X15, X8, X9); \
	PADDW     X11, X14; \
	PADDW     X12, X15; \
	VP8UPDATE(X3, X4, X14, X15, X8, X9); \
	MOVOU     vp8Consts<>+0(SB), X15; \
	PXOR      X15, X1; \
	PXOR      X15, X2; \
	PXOR      X15, X3; \
	PXOR      X15, X4; \
	PXOR      X15, X5; \
	PXOR      X15, X6

// VP8FILTER4 is the inner edge filter: p0 and q0 move by
// a = 3(q0-p0) + (p1-q1 where the variance is high), and where it is not,
// p1 and q1 by half of q0's change, rounded.
#define VP8FILTER4 \
	MOVOU     vp8Consts<>+0(SB), X15; \
	PXOR      X15, X2; \
	PXOR      X15, X3; \
	PXOR      X15, X4; \
	PXOR      X15, X5; \
	MOVO      X2, X10; \
	PSUBSB    X5, X10; \
	MOVO      X9, X11; \
	PANDN     X10, X11; \
	MOVO      X4, X10; \
	PSUBSB    X3, X10; \
	PADDSB    X10, X11; \
	PADDSB    X10, X11; \
	PADDSB    X10, X11; \
	PAND      X8, X11; \
	MOVOU     vp8Consts<>+16(SB), X12; \
	PADDSB    X11, X12; \
	MOVOU     vp8Consts<>+32(SB), X13; \
	PADDSB    X11, X13; \
	VP8SHR3(X12, X10, X11); \
	PADDSB    X10, X3; \
	VP8SHR3(X13, X10, X11); \
	PSUBSB    X10, X4; \
	PXOR      X15, X10; \
	PXOR      X11, X11; \
	PAVGB     X11, X10; \
	MOVOU     vp8Consts<>+48(SB), X12; \
	PSUBB     X12, X10; \
	PAND      X9, X10; \
	PADDSB    X10, X2; \
	PSUBSB    X10, X5; \
	PXOR      X15, X2; \
	PXOR      X15, X3; \
	PXOR      X15, X4; \
	PXOR      X15, X5

// VP8LOAD8 transposes the 8 bytes at a, a+SI, a+2SI and a+BX, then at a4
// and on, into columns 0-1, 2-3, 4-5 and 6-7 of those 8 rows in d0..d3.
#define VP8LOAD8(a, a4, d0, d1, d2, d3) \
	MOVQ      (a), X0; \
	MOVQ      (a)(SI*1), X1; \
	PUNPCKLBW X1, X0; \
	MOVQ      (a)(SI*2), X1; \
	MOVQ      (a)(BX*1), X2; \
	PUNPCKLBW X2, X1; \
	MOVQ      (a4), X2; \
	MOVQ      (a4)(SI*1), X3; \
	PUNPCKLBW X3, X2; \
	MOVQ      (a4)(SI*2), X3; \
	MOVQ      (a4)(BX*1), X4; \
	PUNPCKLBW X4, X3; \
	MOVO      X0, X4; \
	PUNPCKLWL X1, X0; \
	PUNPCKHWL X1, X4; \
	MOVO      X2, X5; \
	PUNPCKLWL X3, X2; \
	PUNPCKHWL X3, X5; \
	MOVO      X0, d0; \
	PUNPCKLLQ X2, d0; \
	MOVO      X0, d1; \
	PUNPCKHLQ X2, d1; \
	MOVO      X4, d2; \
	PUNPCKLLQ X5, d2; \
	MOVO      X4, d3; \
	PUNPCKHLQ X5, d3

// VP8LOADCOLS loads the 8 columns of 16 rows, 8 from a and a4 and 8 from
// b and b4, into X0..X7.
#define VP8LOADCOLS(a, a4, b, b4) \
	VP8LOAD8(a, a4, X8, X9, X10, X11); \
	VP8LOAD8(b, b4, X12, X13, X14, X15); \
	MOVO       X8, X0; \
	PUNPCKLQDQ X12, X0; \
	MOVO       X8, X1; \
	PUNPCKHQDQ X12, X1; \
	MOVO       X9, X2; \
	PUNPCKLQDQ X13, X2; \
	MOVO       X9, X3; \
	PUNPCKHQDQ X13, X3; \
	MOVO       X10, X4; \
	PUNPCKLQDQ X14, X4; \
	MOVO       X10, X5; \
	PUNPCKHQDQ X14, X5; \
	MOVO       X11, X6; \
	PUNPCKLQDQ X15, X6; \
	MOVO       X11, X7; \
	PUNPCKHQDQ X15, X7

// VP8STORE8 stores 8 rows, at a and a4 as VP8LOAD8 reads them, from s0..s3:
// the rows' column pairs 0-1, 2-3, 4-5 and 6-7 as words.
#define VP8STORE8(a, a4, s0, s1, s2, s3) \
	MOVO      s0, X0; \
	PUNPCKLWL s1, X0; \
	MOVO      s0, X1; \
	PUNPCKHWL s1, X1; \
	MOVO      s2, X2; \
	PUNPCKLWL s3, X2; \
	MOVO      s2, X3; \
	PUNPCKHWL s3, X3; \
	MOVO      X0, X4; \
	PUNPCKLLQ X2, X4; \
	PUNPCKHLQ X2, X0; \
	MOVO      X1, X5; \
	PUNPCKLLQ X3, X5; \
	PUNPCKHLQ X3, X1; \
	MOVQ      X4, (a); \
	MOVHPS    X4, (a)(SI*1); \
	MOVQ      X0, (a)(SI*2); \
	MOVHPS    X0, (a)(BX*1); \
	MOVQ      X5, (a4); \
	MOVHPS    X5, (a4)(SI*1); \
	MOVQ      X1, (a4)(SI*2); \
	MOVHPS    X1, (a4)(BX*1)

// VP8STORECOLS stores X0..X7 back where VP8LOADCOLS loaded them.
#define VP8STORECOLS(a, a4, b, b4) \
	MOVO      X0, X8; \
	PUNPCKLBW X1, X8; \
	MOVO      X0, X9; \
	PUNPCKHBW X1, X9; \
	MOVO      X2, X10; \
	PUNPCKLBW X3, X10; \
	MOVO      X2, X11; \
	PUNPCKHBW X3, X11; \
	MOVO      X4, X12; \
	PUNPCKLBW X5, X12; \
	MOVO      X4, X13; \
	PUNPCKHBW X5, X13; \
	MOVO      X6, X14; \
	PUNPCKLBW X7, X14; \
	MOVO      X6, X15; \
	PUNPCKHBW X7, X15; \
	VP8STORE8(a, a4, X8, X10, X12, X14); \
	VP8STORE8(b, b4, X9, X11, X13, X15)

// VP8LOADROWS loads the 16 bytes of rows a, a+SI, a+2SI, a+BX, then a4 and
// on, into X0..X7.
#define VP8LOADROWS(a, a4) \
	MOVOU (a), X0; \
	MOVOU (a)(SI*1), X1; \
	MOVOU (a)(SI*2), X2; \
	MOVOU (a)(BX*1), X3; \
	MOVOU (a4), X4; \
	MOVOU (a4)(SI*1), X5; \
	MOVOU (a4)(SI*2), X6; \
	MOVOU (a4)(BX*1), X7

// VP8LOADUV loads 8 rows as VP8LOADROWS does, 8 bytes of u then 8 of v.
#define VP8LOADUV(u, u4, v, v4) \
	MOVQ   (u), X0; \
	MOVHPS (v), X0; \
	MOVQ   (u)(SI*1), X1; \
	MOVHPS (v)(SI*1), X1; \
	MOVQ   (u)(SI*2), X2; \
	MOVHPS (v)(SI*2), X2; \
	MOVQ   (u)(BX*1), X3; \
	MOVHPS (v)(BX*1), X3; \
	MOVQ   (u4), X4; \
	MOVHPS (v4), X4; \
	MOVQ   (u4)(SI*1), X5; \
	MOVHPS (v4)(SI*1), X5; \
	MOVQ   (u4)(SI*2), X6; \
	MOVHPS (v4)(SI*2), X6; \
	MOVQ   (u4)(BX*1), X7; \
	MOVHPS (v4)(BX*1), X7

// VP8THRESHOLDS spreads the limit in R8, ilevel in R9 and hev in AX
// through R8's and R9's bytes.
#define VP8THRESHOLDS \
	SHLQ  $32, AX; \
	ORQ   AX, R9; \
	LEAQ  4(R8), AX; \
	SHLQ  $32, AX; \
	ORQ   AX, R8; \
	MOVQ  $0x01010101, AX; \
	IMULQ AX, R8; \
	IMULQ AX, R9

// func vp8FilterY(p *byte, stride, edges, limit, ilevel, hev int)
TEXT ·vp8FilterY(SB), NOSPLIT, $0-48
	MOVQ p+0(FP), DI
	MOVQ stride+8(FP), SI
	MOVQ edges+16(FP), DX
	MOVQ limit+24(FP), R8
	MOVQ ilevel+32(FP), R9
	MOVQ hev+40(FP), AX
	VP8THRESHOLDS
	LEAQ (SI)(SI*2), BX

	TESTQ $1, DX
	JZ    luma_icols
	LEAQ  -4(DI), AX
	LEAQ  (AX)(SI*4), R10
	LEAQ  (R10)(SI*4), R11
	LEAQ  (R11)(SI*4), R12
	VP8LOADCOLS(AX, R10, R11, R12)
	VP8MASK($0x55)
	VP8FILTER6
	VP8STORECOLS(AX, R10, R11, R12)

luma_icols:
	TESTQ $4, DX
	JZ    luma_top
	MOVQ  DI, AX
	MOVQ  $3, CX

luma_icol:
	LEAQ (AX)(SI*4), R10
	LEAQ (R10)(SI*4), R11
	LEAQ (R11)(SI*4), R12
	VP8LOADCOLS(AX, R10, R11, R12)
	VP8MASK($0x00)
	VP8FILTER4
	VP8STORECOLS(AX, R10, R11, R12)
	ADDQ $4, AX
	DECQ CX
	JNZ  luma_icol

luma_top:
	TESTQ $2, DX
	JZ    luma_irows
	MOVQ  SI, AX
	SHLQ  $2, AX
	NEGQ  AX
	ADDQ  DI, AX
	VP8LOADROWS(AX, DI)
	VP8MASK($0x55)
	VP8FILTER6
	MOVOU X1, (AX)(SI*1)
	MOVOU X2, (AX)(SI*2)
	MOVOU X3, (AX)(BX*1)
	MOVOU X4, (DI)
	MOVOU X5, (DI)(SI*1)
	MOVOU X6, (DI)(SI*2)

luma_irows:
	TESTQ $4, DX
	JZ    luma_done
	MOVQ  DI, AX
	MOVQ  $3, CX

luma_irow:
	LEAQ  (AX)(SI*4), R10
	VP8LOADROWS(AX, R10)
	VP8MASK($0x00)
	VP8FILTER4
	MOVOU X2, (AX)(SI*2)
	MOVOU X3, (AX)(BX*1)
	MOVOU X4, (R10)
	MOVOU X5, (R10)(SI*1)
	MOVQ  R10, AX
	DECQ  CX
	JNZ   luma_irow

luma_done:
	RET

// func vp8FilterUV(u, v *byte, stride, edges, limit, ilevel, hev int)
TEXT ·vp8FilterUV(SB), NOSPLIT, $0-56
	MOVQ u+0(FP), DI
	MOVQ v+8(FP), R13
	MOVQ stride+16(FP), SI
	MOVQ edges+24(FP), DX
	MOVQ limit+32(FP), R8
	MOVQ ilevel+40(FP), R9
	MOVQ hev+48(FP), AX
	VP8THRESHOLDS
	LEAQ (SI)(SI*2), BX

	TESTQ $1, DX
	JZ    chroma_icols
	LEAQ  -4(DI), AX
	LEAQ  (AX)(SI*4), CX
	LEAQ  -4(R13), R10
	LEAQ  (R10)(SI*4), R11
	VP8LOADCOLS(AX, CX, R10, R11)
	VP8MASK($0x55)
	VP8FILTER6
	VP8STORECOLS(AX, CX, R10, R11)

chroma_icols:
	TESTQ $4, DX
	JZ    chroma_top
	LEAQ  (DI)(SI*4), CX
	LEAQ  (R13)(SI*4), R11
	VP8LOADCOLS(DI, CX, R13, R11)
	VP8MASK($0x00)
	VP8FILTER4
	VP8STORECOLS(DI, CX, R13, R11)

chroma_top:
	TESTQ $2, DX
	JZ    chroma_irows
	MOVQ  SI, CX
	SHLQ  $2, CX
	MOVQ  DI, AX
	SUBQ  CX, AX
	MOVQ  R13, R10
	SUBQ  CX, R10
	VP8LOADUV(AX, DI, R10, R13)
	VP8MASK($0x55)
	VP8FILTER6
	MOVQ   X1, (AX)(SI*1)
	MOVHPS X1, (R10)(SI*1)
	MOVQ   X2, (AX)(SI*2)
	MOVHPS X2, (R10)(SI*2)
	MOVQ   X3, (AX)(BX*1)
	MOVHPS X3, (R10)(BX*1)
	MOVQ   X4, (DI)
	MOVHPS X4, (R13)
	MOVQ   X5, (DI)(SI*1)
	MOVHPS X5, (R13)(SI*1)
	MOVQ   X6, (DI)(SI*2)
	MOVHPS X6, (R13)(SI*2)

chroma_irows:
	TESTQ $4, DX
	JZ    chroma_done
	LEAQ  (DI)(SI*4), CX
	LEAQ  (R13)(SI*4), R11
	VP8LOADUV(DI, CX, R13, R11)
	VP8MASK($0x00)
	VP8FILTER4
	MOVQ   X2, (DI)(SI*2)
	MOVHPS X2, (R13)(SI*2)
	MOVQ   X3, (DI)(BX*1)
	MOVHPS X3, (R13)(BX*1)
	MOVQ   X4, (CX)
	MOVHPS X4, (R11)
	MOVQ   X5, (CX)(SI*1)
	MOVHPS X5, (R11)(SI*1)

chroma_done:
	RET

// VP8SIMPLE is the simple filter: X8 is 0xff where 2|p0-q0| + |p1-q1|>>1
// is at most the limit PSHUFD's lim picks from R8, and there p0 and q0
// move by a = 3(q0-p0) + (p1-q1).
#define VP8SIMPLE(lim) \
	MOVO    X3, X8; \
	PSUBUSB X4, X8; \
	MOVO    X4, X11; \
	PSUBUSB X3, X11; \
	POR     X11, X8; \
	PADDUSB X8, X8; \
	MOVO    X2, X11; \
	PSUBUSB X5, X11; \
	MOVO    X5, X12; \
	PSUBUSB X2, X12; \
	POR     X12, X11; \
	MOVOU   vp8Consts<>+96(SB), X13; \
	PAND    X13, X11; \
	PSRLW   $1, X11; \
	PADDUSB X11, X8; \
	MOVQ    R8, X12; \
	PSHUFD  lim, X12, X12; \
	PSUBUSB X12, X8; \
	PXOR    X12, X12; \
	PCMPEQB X12, X8; \
	MOVOU   vp8Consts<>+0(SB), X15; \
	PXOR    X15, X2; \
	PXOR    X15, X3; \
	PXOR    X15, X4; \
	PXOR    X15, X5; \
	MOVO    X2, X10; \
	PSUBSB  X5, X10; \
	MOVO    X4, X11; \
	PSUBSB  X3, X11; \
	PADDSB  X11, X10; \
	PADDSB  X11, X10; \
	PADDSB  X11, X10; \
	PAND    X8, X10; \
	MOVOU   vp8Consts<>+16(SB), X12; \
	PADDSB  X10, X12; \
	MOVOU   vp8Consts<>+32(SB), X13; \
	PADDSB  X10, X13; \
	VP8SHR3(X12, X10, X11); \
	PADDSB  X10, X3; \
	VP8SHR3(X13, X10, X11); \
	PSUBSB  X10, X4; \
	PXOR    X15, X2; \
	PXOR    X15, X3; \
	PXOR    X15, X4; \
	PXOR    X15, X5

// func vp8SimpleY(p *byte, stride, edges, limit int)
TEXT ·vp8SimpleY(SB), NOSPLIT, $0-32
	MOVQ p+0(FP), DI
	MOVQ stride+8(FP), SI
	MOVQ edges+16(FP), DX
	MOVQ limit+24(FP), R8
	XORQ R9, R9
	XORQ AX, AX
	VP8THRESHOLDS
	LEAQ (SI)(SI*2), BX

	TESTQ $1, DX
	JZ    simple_icols
	LEAQ  -4(DI), AX
	LEAQ  (AX)(SI*4), R10
	LEAQ  (R10)(SI*4), R11
	LEAQ  (R11)(SI*4), R12
	VP8LOADCOLS(AX, R10, R11, R12)
	VP8SIMPLE($0x55)
	VP8STORECOLS(AX, R10, R11, R12)

simple_icols:
	TESTQ $4, DX
	JZ    simple_top
	MOVQ  DI, AX
	MOVQ  $3, CX

simple_icol:
	LEAQ (AX)(SI*4), R10
	LEAQ (R10)(SI*4), R11
	LEAQ (R11)(SI*4), R12
	VP8LOADCOLS(AX, R10, R11, R12)
	VP8SIMPLE($0x00)
	VP8STORECOLS(AX, R10, R11, R12)
	ADDQ $4, AX
	DECQ CX
	JNZ  simple_icol

simple_top:
	TESTQ $2, DX
	JZ    simple_irows
	MOVQ  DI, AX
	SUBQ  SI, AX
	SUBQ  SI, AX
	MOVOU (AX), X2
	MOVOU (AX)(SI*1), X3
	MOVOU (DI), X4
	MOVOU (DI)(SI*1), X5
	VP8SIMPLE($0x55)
	MOVOU X3, (AX)(SI*1)
	MOVOU X4, (DI)

simple_irows:
	TESTQ $4, DX
	JZ    simple_done
	LEAQ  (DI)(SI*2), AX
	MOVQ  $3, CX

simple_irow:
	MOVOU (AX), X2
	MOVOU (AX)(SI*1), X3
	MOVOU (AX)(SI*2), X4
	MOVOU (AX)(BX*1), X5
	VP8SIMPLE($0x00)
	MOVOU X3, (AX)(SI*1)
	MOVOU X4, (AX)(SI*2)
	LEAQ  (AX)(SI*4), AX
	DECQ  CX
	JNZ   simple_irow

simple_done:
	RET

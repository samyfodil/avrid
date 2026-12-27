#include "textflag.h"

// The VP9 motion compensation kernels, in AVX2. pmaddubsw multiplies
// pairs of samples by pairs of taps, (0,1) to (6,7); the pair sums are
// added as libvpx's convolve8_8_ssse3 adds them, (0,1)+(4,5)+64 and
// (2,3)+(6,7) wrapping, which no VP9 filter overflows, and those two
// saturating, which only saturates where the result clips anyway.

DATA vp9shuf<>+0x00(SB)/8, $0x0403030202010100
DATA vp9shuf<>+0x08(SB)/8, $0x0807070606050504
DATA vp9shuf<>+0x10(SB)/8, $0x0403030202010100
DATA vp9shuf<>+0x18(SB)/8, $0x0807070606050504
DATA vp9shuf<>+0x20(SB)/8, $0x0605050404030302
DATA vp9shuf<>+0x28(SB)/8, $0x0a09090808070706
DATA vp9shuf<>+0x30(SB)/8, $0x0605050404030302
DATA vp9shuf<>+0x38(SB)/8, $0x0a09090808070706
DATA vp9shuf<>+0x40(SB)/8, $0x0807070606050504
DATA vp9shuf<>+0x48(SB)/8, $0x0c0b0b0a0a090908
DATA vp9shuf<>+0x50(SB)/8, $0x0807070606050504
DATA vp9shuf<>+0x58(SB)/8, $0x0c0b0b0a0a090908
DATA vp9shuf<>+0x60(SB)/8, $0x0a09090808070706
DATA vp9shuf<>+0x68(SB)/8, $0x0e0d0d0c0c0b0b0a
DATA vp9shuf<>+0x70(SB)/8, $0x0a09090808070706
DATA vp9shuf<>+0x78(SB)/8, $0x0e0d0d0c0c0b0b0a
GLOBL vp9shuf<>(SB), RODATA|NOPTR, $128

// VP9TAPS broadcasts the tap pairs in AX to Y12..Y15 and 64 to the words
// of Y11.
#define VP9TAPS \
	VMOVQ        AX, X0; \
	VPBROADCASTW X0, Y12; \
	VPSRLQ       $16, X0, X1; \
	VPBROADCASTW X1, Y13; \
	VPSRLQ       $32, X0, X1; \
	VPBROADCASTW X1, Y14; \
	VPSRLQ       $48, X0, X1; \
	VPBROADCASTW X1, Y15; \
	MOVL         $64, BX; \
	VMOVD        BX, X1; \
	VPBROADCASTW X1, Y11

// VP9H filters the bytes of r into its words, eight samples from the
// fifteen in each 128-bit lane, with the shuffles m0..m3 and tap pairs
// f0..f3; k holds 64 in each word.
#define VP9H(r, t1, t2, t3, m0, m1, m2, m3, f0, f1, f2, f3, k) \
	VPSHUFB    m0, r, t1; \
	VPMADDUBSW f0, t1, t1; \
	VPSHUFB    m1, r, t2; \
	VPMADDUBSW f1, t2, t2; \
	VPSHUFB    m2, r, t3; \
	VPMADDUBSW f2, t3, t3; \
	VPSHUFB    m3, r, r; \
	VPMADDUBSW f3, r, r; \
	VPADDW     t3, t1, t1; \
	VPADDW     k, t1, t1; \
	VPADDW     r, t2, t2; \
	VPADDSW    t2, t1, r; \
	VPSRAW     $7, r, r

// func vp9ConvH(dst *byte, ds int, src *byte, ss, w, h int, taps uint64, avg int)
TEXT ·vp9ConvH(SB), NOSPLIT, $0-64
	MOVQ    dst+0(FP), DI
	MOVQ    ds+8(FP), DX
	MOVQ    src+16(FP), SI
	MOVQ    ss+24(FP), CX
	MOVQ    w+32(FP), R8
	MOVQ    h+40(FP), R9
	MOVQ    taps+48(FP), AX
	MOVQ    avg+56(FP), R10
	SUBQ    $3, SI
	VP9TAPS
	VMOVDQU vp9shuf<>+0x00(SB), Y4
	VMOVDQU vp9shuf<>+0x20(SB), Y5
	VMOVDQU vp9shuf<>+0x40(SB), Y6
	VMOVDQU vp9shuf<>+0x60(SB), Y7
	CMPQ    R8, $8
	JLT     h4
	JEQ     h8

h16row:
	XORQ BX, BX

h16col:
	VMOVDQU     (SI)(BX*1), X0
	VINSERTI128 $1, 8(SI)(BX*1), Y0, Y0
	VP9H(Y0, Y1, Y2, Y3, Y4, Y5, Y6, Y7, Y12, Y13, Y14, Y15, Y11)
	VPACKUSWB   Y0, Y0, Y0
	VPERMQ      $0x08, Y0, Y0
	TESTQ       R10, R10
	JZ          h16put
	VPAVGB      (DI)(BX*1), X0, X0

h16put:
	VMOVDQU X0, (DI)(BX*1)
	ADDQ    $16, BX
	CMPQ    BX, R8
	JLT     h16col
	ADDQ    CX, SI
	ADDQ    DX, DI
	DECQ    R9
	JNZ     h16row
	VZEROUPPER
	RET

h8:
	VMOVDQU   (SI), X0
	VP9H(X0, X1, X2, X3, X4, X5, X6, X7, X12, X13, X14, X15, X11)
	VPACKUSWB X0, X0, X0
	TESTQ     R10, R10
	JZ        h8put
	VMOVQ     (DI), X1
	VPAVGB    X1, X0, X0

h8put:
	VMOVQ X0, (DI)
	ADDQ  CX, SI
	ADDQ  DX, DI
	DECQ  R9
	JNZ   h8
	VZEROUPPER
	RET

h4:
	VMOVDQU   (SI), X0
	VP9H(X0, X1, X2, X3, X4, X5, X6, X7, X12, X13, X14, X15, X11)
	VPACKUSWB X0, X0, X0
	TESTQ     R10, R10
	JZ        h4put
	VMOVD     (DI), X1
	VPAVGB    X1, X0, X0

h4put:
	VMOVD X0, (DI)
	ADDQ  CX, SI
	ADDQ  DX, DI
	DECQ  R9
	JNZ   h4
	VZEROUPPER
	RET

// VP9ROWS loads the eight rows at R13 and R14, four rows below it, with
// mov into r0..r7; R11 is three rows.
#define VP9ROWS(mov, r0, r1, r2, r3, r4, r5, r6, r7) \
	mov (R13), r0; \
	mov (R13)(CX*1), r1; \
	mov (R13)(CX*2), r2; \
	mov (R13)(R11*1), r3; \
	mov (R14), r4; \
	mov (R14)(CX*1), r5; \
	mov (R14)(CX*2), r6; \
	mov (R14)(R11*1), r7

// VP9V filters the rows r0..r7 down, unpacking their bytes with unpack,
// into the words of s with the tap pairs f0..f3 and k as in VP9H; it
// clobbers t and u.
#define VP9V(unpack, r0, r1, r2, r3, r4, r5, r6, r7, s, t, u, f0, f1, f2, f3, k) \
	unpack     r1, r0, s; \
	VPMADDUBSW f0, s, s; \
	unpack     r5, r4, t; \
	VPMADDUBSW f2, t, t; \
	VPADDW     t, s, s; \
	VPADDW     k, s, s; \
	unpack     r3, r2, t; \
	VPMADDUBSW f1, t, t; \
	unpack     r7, r6, u; \
	VPMADDUBSW f3, u, u; \
	VPADDW     u, t, t; \
	VPADDSW    t, s, s; \
	VPSRAW     $7, s, s

// func vp9ConvV(dst *byte, ds int, src *byte, ss, w, h int, taps uint64, avg int)
TEXT ·vp9ConvV(SB), NOSPLIT, $0-64
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), DX
	MOVQ src+16(FP), SI
	MOVQ ss+24(FP), CX
	MOVQ w+32(FP), R8
	MOVQ h+40(FP), R9
	MOVQ taps+48(FP), AX
	MOVQ avg+56(FP), R10
	LEAQ (CX)(CX*2), R11
	SUBQ R11, SI
	VP9TAPS
	CMPQ R8, $16
	JLT  v8
	JEQ  v16

v32row:
	XORQ BX, BX

v32col:
	LEAQ      (SI)(BX*1), R13
	LEAQ      (R13)(CX*4), R14
	VP9ROWS(VMOVDQU, Y0, Y1, Y2, Y3, Y4, Y5, Y6, Y7)
	VP9V(VPUNPCKLBW, Y0, Y1, Y2, Y3, Y4, Y5, Y6, Y7, Y8, Y9, Y10, Y12, Y13, Y14, Y15, Y11)
	VP9V(VPUNPCKHBW, Y0, Y1, Y2, Y3, Y4, Y5, Y6, Y7, Y9, Y10, Y0, Y12, Y13, Y14, Y15, Y11)
	VPACKUSWB Y9, Y8, Y8
	TESTQ     R10, R10
	JZ        v32put
	VPAVGB    (DI)(BX*1), Y8, Y8

v32put:
	VMOVDQU Y8, (DI)(BX*1)
	ADDQ    $32, BX
	CMPQ    BX, R8
	JLT     v32col
	ADDQ    CX, SI
	ADDQ    DX, DI
	DECQ    R9
	JNZ     v32row
	VZEROUPPER
	RET

v16:
	MOVQ      SI, R13
	LEAQ      (R13)(CX*4), R14
	VP9ROWS(VMOVDQU, X0, X1, X2, X3, X4, X5, X6, X7)
	VP9V(VPUNPCKLBW, X0, X1, X2, X3, X4, X5, X6, X7, X8, X9, X10, X12, X13, X14, X15, X11)
	VP9V(VPUNPCKHBW, X0, X1, X2, X3, X4, X5, X6, X7, X9, X10, X0, X12, X13, X14, X15, X11)
	VPACKUSWB X9, X8, X8
	TESTQ     R10, R10
	JZ        v16put
	VPAVGB    (DI), X8, X8

v16put:
	VMOVDQU X8, (DI)
	ADDQ    CX, SI
	ADDQ    DX, DI
	DECQ    R9
	JNZ     v16
	VZEROUPPER
	RET

v8:
	MOVQ      SI, R13
	LEAQ      (R13)(CX*4), R14
	VP9ROWS(VMOVQ, X0, X1, X2, X3, X4, X5, X6, X7)
	VP9V(VPUNPCKLBW, X0, X1, X2, X3, X4, X5, X6, X7, X8, X9, X10, X12, X13, X14, X15, X11)
	VPACKUSWB X8, X8, X8
	CMPQ      R8, $4
	JEQ       v4
	TESTQ     R10, R10
	JZ        v8put
	VMOVQ     (DI), X9
	VPAVGB    X9, X8, X8

v8put:
	VMOVQ X8, (DI)
	JMP   vnext

v4:
	TESTQ  R10, R10
	JZ     v4put
	VMOVD  (DI), X9
	VPAVGB X9, X8, X8

v4put:
	VMOVD X8, (DI)

vnext:
	ADDQ CX, SI
	ADDQ DX, DI
	DECQ R9
	JNZ  v8
	VZEROUPPER
	RET

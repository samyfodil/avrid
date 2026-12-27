#include "textflag.h"

// The AV1 Wiener filter passes in AVX2, sixteen columns at a time in a
// YMM register and eight in an XMM one. The taps are symmetric, so each
// pass adds the samples that share a tap first, as dav1d's
// wiener_filter7_8bpc_avx2 does, and multiplies the sums in pairs with
// VPMADDWD into doublewords.

// WIENERSUM takes the sums of the samples sharing a tap, a (taps 0 and
// 6), b (1 and 5), c (2 and 4) and d (3), into the doublewords of e and
// f with the pairs of taps in Y14 and Y15, rounds them by k, shifts them
// right by sh and packs them into the halfwords of e.
#define WIENERSUM(a, b, c, d, e, f, k, t01, t23, sh) \
	VPUNPCKLWD b, a, e; \
	VPUNPCKHWD b, a, f; \
	VPMADDWD   t01, e, e; \
	VPMADDWD   t01, f, f; \
	VPUNPCKLWD d, c, a; \
	VPUNPCKHWD d, c, b; \
	VPMADDWD   t23, a, a; \
	VPMADDWD   t23, b, b; \
	VPADDD     a, e, e; \
	VPADDD     b, f, f; \
	VPADDD     k, e, e; \
	VPADDD     k, f, f; \
	VPSRAD     $sh, e, e; \
	VPSRAD     $sh, f, f; \
	VPACKSSDW  f, e, e

// WIENERH filters the windows from R10 across into the halfwords of a
// (with b..f scratch), clamped by Y12 and Y13.
#define WIENERH(a, b, c, d, e, f, k, lo, hi, t01, t23) \
	VMOVDQU (R10), a; \
	VMOVDQU 2(R10), b; \
	VMOVDQU 4(R10), c; \
	VMOVDQU 6(R10), d; \
	VPADDW  8(R10), c, c; \
	VPADDW  10(R10), b, b; \
	VPADDW  12(R10), a, a; \
	WIENERSUM(a, b, c, d, e, f, k, t01, t23, 3); \
	VPMAXSW lo, e, e; \
	VPMINSW hi, e, e

// func av1WienerH(mid *int16, src *int16, ss, w, n, rows int, hf *[7]int16)
TEXT ·av1WienerH(SB), NOSPLIT, $0-56
	MOVQ mid+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ ss+16(FP), DX
	MOVQ w+24(FP), R8
	MOVQ n+32(FP), AX
	MOVQ rows+40(FP), CX
	MOVQ hf+48(FP), R9
	SHLQ $1, DX
	SHLQ $1, R8

	VPBROADCASTD (R9), Y14
	VPBROADCASTD 4(R9), Y15
	MOVL         $4, R11
	VMOVD        R11, X11
	VPBROADCASTD X11, Y11
	MOVL         $-2048, R11
	VMOVD        R11, X12
	VPBROADCASTW X12, Y12
	MOVL         $6143, R11
	VMOVD        R11, X13
	VPBROADCASTW X13, Y13

hrow:
	MOVQ SI, R10
	MOVQ DI, R12
	MOVQ AX, R13

hcol:
	CMPQ    R13, $16
	JLT     h8
	WIENERH(Y0, Y1, Y2, Y3, Y4, Y5, Y11, Y12, Y13, Y14, Y15)
	VMOVDQU Y4, (R12)
	ADDQ    $32, R10
	ADDQ    $32, R12
	SUBQ    $16, R13
	JNZ     hcol
	JMP     hnext

h8:
	WIENERH(X0, X1, X2, X3, X4, X5, X11, X12, X13, X14, X15)
	VMOVDQU X4, (R12)

hnext:
	ADDQ DX, SI
	ADDQ R8, DI
	DECQ CX
	JNZ  hrow
	VZEROUPPER
	RET

// WIENERV filters the windows of seven rows from R10, R11 bytes apart,
// down into the bytes of e (with a..f scratch).
#define WIENERV(a, b, c, d, e, f, k, t01, t23) \
	LEAQ      (R10)(R11*2), R12; \
	LEAQ      (R12)(R11*2), R13; \
	VMOVDQU   (R10), a; \
	VMOVDQU   (R10)(R11*1), b; \
	VMOVDQU   (R12), c; \
	VMOVDQU   (R12)(R11*1), d; \
	VPADDW    (R13), c, c; \
	VPADDW    (R13)(R11*1), b, b; \
	VPADDW    (R13)(R11*2), a, a; \
	WIENERSUM(a, b, c, d, e, f, k, t01, t23, 11); \
	VPACKUSWB e, e, e

// func av1WienerV(dst *byte, ds int, mid *int16, w, n, h int, vf *[7]int16)
TEXT ·av1WienerV(SB), NOSPLIT, $0-56
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), DX
	MOVQ mid+16(FP), SI
	MOVQ w+24(FP), R11
	MOVQ n+32(FP), AX
	MOVQ h+40(FP), CX
	MOVQ vf+48(FP), R9
	SHLQ $1, R11

	VPBROADCASTD (R9), Y14
	VPBROADCASTD 4(R9), Y15
	MOVL         $1024, R8
	VMOVD        R8, X11
	VPBROADCASTD X11, Y11

vrow:
	MOVQ SI, R10
	MOVQ DI, R8
	MOVQ AX, R9

vcol:
	CMPQ    R9, $16
	JLT     v8
	WIENERV(Y0, Y1, Y2, Y3, Y4, Y5, Y11, Y14, Y15)
	VPERMQ  $0x08, Y4, Y4
	VMOVDQU X4, (R8)
	ADDQ    $32, R10
	ADDQ    $16, R8
	SUBQ    $16, R9
	JNZ     vcol
	JMP     vnext

v8:
	WIENERV(X0, X1, X2, X3, X4, X5, X11, X14, X15)
	VMOVQ X4, (R8)

vnext:
	ADDQ R11, SI
	ADDQ DX, DI
	DECQ CX
	JNZ  vrow
	VZEROUPPER
	RET

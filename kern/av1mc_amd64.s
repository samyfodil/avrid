#include "textflag.h"

// The AV1 motion compensation passes in AVX2. Across, as dav1d's
// put_8tap_h_8bpc_avx2 does, a shuffle pairs each sample with the next
// and VPMADDUBSW multiplies the pairs by pairs of taps, the four sums
// fitting halfwords; down, VPMADDWD multiplies halfwords of two rows
// interleaved by pairs of taps into doublewords. Rows of 4 or 8 take
// XMM registers, wider ones sixteen samples of a YMM at a time.

DATA av1Pairs<>+0(SB)/8, $0x0403030202010100
DATA av1Pairs<>+8(SB)/8, $0x0807070606050504
DATA av1Pairs<>+16(SB)/8, $0x0403030202010100
DATA av1Pairs<>+24(SB)/8, $0x0807070606050504
GLOBL av1Pairs<>(SB), RODATA|NOPTR, $32

// AV1HSUM filters the bytes of s, each lane from three samples before
// its first output, into the halfwords of o: p holds the pair shuffle,
// i bytes of 2 to step it on, t0..t3 the pairs of taps, k halfwords of 2;
// a, b, c and m are scratch.
#define AV1HSUM(s, o, a, b, c, m, p, i, t0, t1, t2, t3, k) \
	VPSHUFB    p, s, o; \
	VPMADDUBSW t0, o, o; \
	VPADDB     i, p, m; \
	VPSHUFB    m, s, a; \
	VPMADDUBSW t1, a, a; \
	VPADDB     i, m, m; \
	VPSHUFB    m, s, b; \
	VPMADDUBSW t2, b, b; \
	VPADDB     i, m, m; \
	VPSHUFB    m, s, c; \
	VPMADDUBSW t3, c, c; \
	VPADDW     a, o, o; \
	VPADDW     c, b, b; \
	VPADDW     b, o, o; \
	VPADDW     k, o, o; \
	VPSRAW     $2, o, o

// func av1MCH(dst *int16, src *byte, ss, w, rows int, f *[8]int8)
TEXT ·av1MCH(SB), NOSPLIT, $0-48
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ ss+16(FP), DX
	MOVQ w+24(FP), AX
	MOVQ rows+32(FP), CX
	MOVQ f+40(FP), R9
	SUBQ $3, SI

	VPBROADCASTW (R9), Y12
	VPBROADCASTW 2(R9), Y13
	VPBROADCASTW 4(R9), Y14
	VPBROADCASTW 6(R9), Y15
	VMOVDQU      av1Pairs<>(SB), Y8
	MOVL         $0x02020202, R10
	VMOVD        R10, X9
	VPBROADCASTD X9, Y9
	MOVL         $2, R10
	VMOVD        R10, X7
	VPBROADCASTW X7, Y7

	CMPQ AX, $8
	JEQ  h8
	JLT  h4

hwide:
	MOVQ SI, R10
	MOVQ AX, R11

hcol:
	VMOVDQU     (R10), X0
	VINSERTI128 $1, 8(R10), Y0, Y0
	AV1HSUM(Y0, Y1, Y2, Y3, Y4, Y10, Y8, Y9, Y12, Y13, Y14, Y15, Y7)
	VMOVDQU     Y1, (DI)
	ADDQ        $16, R10
	ADDQ        $32, DI
	SUBQ        $16, R11
	JNZ         hcol
	ADDQ        DX, SI
	DECQ        CX
	JNZ         hwide
	VZEROUPPER
	RET

h8:
	VMOVDQU (SI), X0
	AV1HSUM(X0, X1, X2, X3, X4, X10, X8, X9, X12, X13, X14, X15, X7)
	VMOVDQU X1, (DI)
	ADDQ    $16, DI
	ADDQ    DX, SI
	DECQ    CX
	JNZ     h8
	VZEROUPPER
	RET

h4:
	VMOVDQU (SI), X0
	AV1HSUM(X0, X1, X2, X3, X4, X10, X8, X9, X12, X13, X14, X15, X7)
	VMOVQ   X1, (DI)
	ADDQ    $8, DI
	ADDQ    DX, SI
	DECQ    CX
	JNZ     h4
	VZEROUPPER
	RET

// func av1MCUp(dst *int16, src *byte, ss, w, rows int)
TEXT ·av1MCUp(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ ss+16(FP), DX
	MOVQ w+24(FP), AX
	MOVQ rows+32(FP), CX
	CMPQ AX, $8
	JEQ  up8
	JLT  up4

upwide:
	XORQ R10, R10

upcol:
	VPMOVZXBW (SI)(R10*1), Y0
	VPSLLW    $4, Y0, Y0
	VMOVDQU   Y0, (DI)
	ADDQ      $32, DI
	ADDQ      $16, R10
	CMPQ      R10, AX
	JNE       upcol
	ADDQ      DX, SI
	DECQ      CX
	JNZ       upwide
	VZEROUPPER
	RET

up8:
	VPMOVZXBW (SI), X0
	VPSLLW    $4, X0, X0
	VMOVDQU   X0, (DI)
	ADDQ      $16, DI
	ADDQ      DX, SI
	DECQ      CX
	JNZ       up8
	VZEROUPPER
	RET

up4:
	VPMOVZXBW (SI), X0
	VPSLLW    $4, X0, X0
	VMOVQ     X0, (DI)
	ADDQ      $8, DI
	ADDQ      DX, SI
	DECQ      CX
	JNZ       up4
	VZEROUPPER
	RET

// AV1VTAPS spreads the taps at R9 over the doublewords of Y12..Y15 as
// pairs of halfwords.
#define AV1VTAPS \
	VPMOVSXBW    (R9), X10; \
	VPBROADCASTD X10, Y12; \
	VPSRLDQ      $4, X10, X11; \
	VPBROADCASTD X11, Y13; \
	VPSRLDQ      $8, X10, X11; \
	VPBROADCASTD X11, Y14; \
	VPSRLDQ      $12, X10, X11; \
	VPBROADCASTD X11, Y15

// AV1VPAIR loads the row at R10 into a and the next, R11 bytes on, into
// b with MOV, adds their halfwords interleaved times the pairs of taps t
// to the doublewords of e (columns 0..3 of each lane) and f (4..7), and
// steps R10 two rows on.
#define AV1VPAIR(MOV, a, b, c, d, e, f, t) \
	MOV        (R10), a; \
	MOV        (R10)(R11*1), b; \
	VPUNPCKLWD b, a, c; \
	VPUNPCKHWD b, a, d; \
	VPMADDWD   t, c, c; \
	VPMADDWD   t, d, d; \
	VPADDD     c, e, e; \
	VPADDD     d, f, f; \
	LEAQ       (R10)(R11*2), R10

// AV1VSUM filters eight rows from R10, R11 bytes apart, down with the
// taps t0..t3 into the doublewords of e and f, rounds them by g and
// shifts them right by sh, then packs them into the halfwords of e.
#define AV1VSUM(MOV, a, b, c, d, e, f, g, t0, t1, t2, t3, sh) \
	VPXOR     e, e, e; \
	VPXOR     f, f, f; \
	AV1VPAIR(MOV, a, b, c, d, e, f, t0); \
	AV1VPAIR(MOV, a, b, c, d, e, f, t1); \
	AV1VPAIR(MOV, a, b, c, d, e, f, t2); \
	AV1VPAIR(MOV, a, b, c, d, e, f, t3); \
	VPADDD    g, e, e; \
	VPADDD    g, f, f; \
	VPSRAD    $sh, e, e; \
	VPSRAD    $sh, f, f; \
	VPACKSSDW f, e, e

// AV1V runs the pass down: for each of CX rows, for each group of
// columns, it filters the eight rows from SI (w halfwords apart, R11
// bytes) and stores the group with STOREW, STORE8 or STORE4.
#define AV1V(sh, STOREW, STORE8, STORE4) \
	MOVQ AX, R11; \
	SHLQ $1, R11; \
	CMPQ AX, $8; \
	JEQ  v8; \
	JLT  v4; \
vwide: \
	XORQ R12, R12; \
vcol: \
	LEAQ (SI)(R12*2), R10; \
	AV1VSUM(VMOVDQU, Y0, Y1, Y2, Y3, Y4, Y5, Y6, Y12, Y13, Y14, Y15, sh); \
	STOREW; \
	ADDQ $16, R12; \
	CMPQ R12, AX; \
	JNE  vcol; \
	ADDQ R11, SI; \
	ADDQ DX, DI; \
	DECQ CX; \
	JNZ  vwide; \
	VZEROUPPER; \
	RET; \
v8: \
	MOVQ SI, R10; \
	AV1VSUM(VMOVDQU, X0, X1, X2, X3, X4, X5, X6, X12, X13, X14, X15, sh); \
	STORE8; \
	ADDQ R11, SI; \
	ADDQ DX, DI; \
	DECQ CX; \
	JNZ  v8; \
	VZEROUPPER; \
	RET; \
v4: \
	MOVQ SI, R10; \
	AV1VSUM(VMOVQ, X0, X1, X2, X3, X4, X5, X6, X12, X13, X14, X15, sh); \
	STORE4; \
	ADDQ R11, SI; \
	ADDQ DX, DI; \
	DECQ CX; \
	JNZ  v4; \
	VZEROUPPER; \
	RET

#define PUTW \
	VPACKUSWB Y4, Y4, Y4; \
	VPERMQ    $0x08, Y4, Y4; \
	VMOVDQU   X4, (DI)(R12*1)
#define PUT8 \
	VPACKUSWB X4, X4, X4; \
	VMOVQ     X4, (DI)
#define PUT4 \
	VPACKUSWB X4, X4, X4; \
	VMOVD     X4, (DI)

#define PREPW VMOVDQU Y4, (DI)(R12*2)
#define PREP8 VMOVDQU X4, (DI)
#define PREP4 VMOVQ X4, (DI)

// func av1MCVPut(dst *byte, ds int, mid *int16, w, h int, f *[8]int8)
TEXT ·av1MCVPut(SB), NOSPLIT, $0-48
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), DX
	MOVQ mid+16(FP), SI
	MOVQ w+24(FP), AX
	MOVQ h+32(FP), CX
	MOVQ f+40(FP), R9
	AV1VTAPS
	MOVL         $512, R10
	VMOVD        R10, X6
	VPBROADCASTD X6, Y6
	AV1V(10, PUTW, PUT8, PUT4)

// func av1MCVPrep(dst *int16, mid *int16, w, h int, f *[8]int8)
TEXT ·av1MCVPrep(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ mid+8(FP), SI
	MOVQ w+16(FP), AX
	MOVQ h+24(FP), CX
	MOVQ f+32(FP), R9
	MOVQ AX, DX
	SHLQ $1, DX
	AV1VTAPS
	MOVL         $32, R10
	VMOVD        R10, X6
	VPBROADCASTD X6, Y6
	AV1V(6, PREPW, PREP8, PREP4)

// AV1ROWS runs BODY over a w×h block of halfwords at SI (and BX), w at
// a time to dst rows DX apart, w in AX and h in CX: BODYW sixteen
// samples at a time, BODY8 eight, BODY4 four.
#define AV1ROWS(BODYW, BODY8, BODY4) \
	CMPQ AX, $8; \
	JEQ  r8; \
	JLT  r4; \
rwide: \
	XORQ R12, R12; \
rcol: \
	BODYW; \
	ADDQ $16, R12; \
	CMPQ R12, AX; \
	JNE  rcol; \
	LEAQ (SI)(AX*2), SI; \
	LEAQ (BX)(AX*2), BX; \
	ADDQ DX, DI; \
	DECQ CX; \
	JNZ  rwide; \
	VZEROUPPER; \
	RET; \
r8: \
	XORQ R12, R12; \
	BODY8; \
	ADDQ $16, SI; \
	ADDQ $16, BX; \
	ADDQ DX, DI; \
	DECQ CX; \
	JNZ  r8; \
	VZEROUPPER; \
	RET; \
r4: \
	XORQ R12, R12; \
	BODY4; \
	ADDQ $8, SI; \
	ADDQ $8, BX; \
	ADDQ DX, DI; \
	DECQ CX; \
	JNZ  r4; \
	VZEROUPPER; \
	RET

// AV1PACK rounds the halfwords of a by k and shifts them right by sh
// into bytes.
#define AV1PACK(a, k, sh) \
	VPADDW    k, a, a; \
	VPSRAW    $sh, a, a; \
	VPACKUSWB a, a, a

#define PACKW \
	VMOVDQU (SI)(R12*2), Y0; \
	AV1PACK(Y0, Y6, 4); \
	VPERMQ  $0x08, Y0, Y0; \
	VMOVDQU X0, (DI)(R12*1)
#define PACK8 \
	VMOVDQU (SI), X0; \
	AV1PACK(X0, X6, 4); \
	VMOVQ   X0, (DI)
#define PACK4 \
	VMOVQ (SI), X0; \
	AV1PACK(X0, X6, 4); \
	VMOVD X0, (DI)

// func av1MCPack(dst *byte, ds int, mid *int16, w, h int)
TEXT ·av1MCPack(SB), NOSPLIT, $0-40
	MOVQ         dst+0(FP), DI
	MOVQ         ds+8(FP), DX
	MOVQ         mid+16(FP), SI
	MOVQ         SI, BX
	MOVQ         w+24(FP), AX
	MOVQ         h+32(FP), CX
	MOVL         $8, R10
	VMOVD        R10, X6
	VPBROADCASTW X6, Y6
	AV1ROWS(PACKW, PACK8, PACK4)

#define AVGW \
	VMOVDQU (SI)(R12*2), Y0; \
	VPADDW  (BX)(R12*2), Y0, Y0; \
	AV1PACK(Y0, Y6, 5); \
	VPERMQ  $0x08, Y0, Y0; \
	VMOVDQU X0, (DI)(R12*1)
#define AVG8 \
	VMOVDQU (SI), X0; \
	VPADDW  (BX), X0, X0; \
	AV1PACK(X0, X6, 5); \
	VMOVQ   X0, (DI)
#define AVG4 \
	VMOVQ  (SI), X0; \
	VMOVQ  (BX), X1; \
	VPADDW X1, X0, X0; \
	AV1PACK(X0, X6, 5); \
	VMOVD  X0, (DI)

// func av1MCAvg(dst *byte, ds int, t0, t1 *int16, w, h int)
TEXT ·av1MCAvg(SB), NOSPLIT, $0-48
	MOVQ         dst+0(FP), DI
	MOVQ         ds+8(FP), DX
	MOVQ         t0+16(FP), SI
	MOVQ         t1+24(FP), BX
	MOVQ         w+32(FP), AX
	MOVQ         h+40(FP), CX
	MOVL         $16, R10
	VMOVD        R10, X6
	VPBROADCASTW X6, Y6
	AV1ROWS(AVGW, AVG8, AVG4)

// AV1WSUM weights the halfwords of a and b by the pairs of w into
// doublewords, rounds them by k, shifts them right by 8 and packs them
// into the bytes of a.
#define AV1WSUM(a, b, c, d, w, k) \
	VPUNPCKLWD b, a, c; \
	VPUNPCKHWD b, a, d; \
	VPMADDWD   w, c, c; \
	VPMADDWD   w, d, d; \
	VPADDD     k, c, c; \
	VPADDD     k, d, d; \
	VPSRAD     $8, c, c; \
	VPSRAD     $8, d, d; \
	VPACKSSDW  d, c, a; \
	VPACKUSWB  a, a, a

#define WAVGW \
	VMOVDQU (SI)(R12*2), Y0; \
	VMOVDQU (BX)(R12*2), Y1; \
	AV1WSUM(Y0, Y1, Y2, Y3, Y7, Y6); \
	VPERMQ  $0x08, Y0, Y0; \
	VMOVDQU X0, (DI)(R12*1)
#define WAVG8 \
	VMOVDQU (SI), X0; \
	VMOVDQU (BX), X1; \
	AV1WSUM(X0, X1, X2, X3, X7, X6); \
	VMOVQ   X0, (DI)
#define WAVG4 \
	VMOVQ (SI), X0; \
	VMOVQ (BX), X1; \
	AV1WSUM(X0, X1, X2, X3, X7, X6); \
	VMOVD X0, (DI)

// func av1MCWAvg(dst *byte, ds int, t0, t1 *int16, w, h, fwd int)
TEXT ·av1MCWAvg(SB), NOSPLIT, $0-56
	MOVQ         dst+0(FP), DI
	MOVQ         ds+8(FP), DX
	MOVQ         t0+16(FP), SI
	MOVQ         t1+24(FP), BX
	MOVQ         w+32(FP), AX
	MOVQ         h+40(FP), CX
	MOVQ         fwd+48(FP), R10
	MOVQ         $16, R11
	SUBQ         R10, R11
	SHLQ         $16, R11
	ORQ          R11, R10
	VMOVD        R10, X7
	VPBROADCASTD X7, Y7
	MOVL         $128, R10
	VMOVD        R10, X6
	VPBROADCASTD X6, Y6
	AV1ROWS(WAVGW, WAVG8, WAVG4)

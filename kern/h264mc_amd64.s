#include "textflag.h"

// The H.264 motion compensation kernels, in AVX2. The luma filters work
// on words, the second pass of the centre one on dwords.

// Words 16 and 512, then dword pairs of words (1, -5) and (20, 1).
DATA h264MC<>+0(SB)/8, $0x0010001000100010
DATA h264MC<>+8(SB)/8, $0x0010001000100010
DATA h264MC<>+16(SB)/8, $0x0010001000100010
DATA h264MC<>+24(SB)/8, $0x0010001000100010
DATA h264MC<>+32(SB)/8, $0x0200020002000200
DATA h264MC<>+40(SB)/8, $0x0200020002000200
DATA h264MC<>+48(SB)/8, $0x0200020002000200
DATA h264MC<>+56(SB)/8, $0x0200020002000200
DATA h264MC<>+64(SB)/8, $0xfffb0001fffb0001
DATA h264MC<>+72(SB)/8, $0xfffb0001fffb0001
DATA h264MC<>+80(SB)/8, $0xfffb0001fffb0001
DATA h264MC<>+88(SB)/8, $0xfffb0001fffb0001
DATA h264MC<>+96(SB)/8, $0x0001001400010014
DATA h264MC<>+104(SB)/8, $0x0001001400010014
DATA h264MC<>+112(SB)/8, $0x0001001400010014
DATA h264MC<>+120(SB)/8, $0x0001001400010014
GLOBL h264MC<>(SB), RODATA|NOPTR, $128

// TAP6 leaves af - 5be + 20cd in cd, from the sums of the outer, middle
// and inner taps' samples; it clobbers be.
#define TAP6(af, be, cd) \
	VPSLLW $2, cd, cd; \
	VPSUBW be, cd, cd; \
	VPSLLW $2, cd, be; \
	VPADDW be, cd, cd; \
	VPADDW af, cd, cd

// HFP16, HFP8 and HFP4 leave in t the unrounded 6-tap sums across the
// row at R8, 16, 8 or 4 of them, and step R8 down a row.
#define HFP16(t) \
	VPMOVZXBW -2(R8), Y6; \
	VPMOVZXBW 3(R8), Y7; \
	VPADDW    Y7, Y6, Y6; \
	VPMOVZXBW -1(R8), Y7; \
	VPMOVZXBW 2(R8), Y8; \
	VPADDW    Y8, Y7, Y7; \
	VPMOVZXBW (R8), t; \
	VPMOVZXBW 1(R8), Y8; \
	VPADDW    Y8, t, t; \
	TAP6(Y6, Y7, t); \
	ADDQ      BX, R8

#define HFP8(t) \
	VPMOVZXBW -2(R8), X6; \
	VPMOVZXBW 3(R8), X7; \
	VPADDW    X7, X6, X6; \
	VPMOVZXBW -1(R8), X7; \
	VPMOVZXBW 2(R8), X8; \
	VPADDW    X8, X7, X7; \
	VPMOVZXBW (R8), t; \
	VPMOVZXBW 1(R8), X8; \
	VPADDW    X8, t, t; \
	TAP6(X6, X7, t); \
	ADDQ      BX, R8

// HFP4 reads the 9 samples from two left of the row's first as the words
// of X6 and X7, one apart, and shifts them to the taps.
#define HFP4(t) \
	VPMOVZXBW -2(R8), X6; \
	VPMOVZXBW -1(R8), X7; \
	VPSRLDQ   $8, X7, X8; \
	VPADDW    X8, X6, X8; \
	VPSRLDQ   $8, X6, X9; \
	VPADDW    X9, X7, X9; \
	VPSRLDQ   $4, X6, t; \
	VPSRLDQ   $4, X7, X6; \
	VPADDW    X6, t, t; \
	TAP6(X8, X9, t); \
	ADDQ      BX, R8

// func h264LumaH(dst *byte, ds int, src *byte, ss, w, h int)
TEXT ·h264LumaH(SB), NOSPLIT, $0-48
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), DX
	MOVQ src+16(FP), R8
	MOVQ ss+24(FP), BX
	MOVQ w+32(FP), AX
	MOVQ h+40(FP), CX
	VMOVDQU h264MC<>+0(SB), Y15
	CMPQ AX, $8
	JEQ  lh8
	JGT  lh16

lh4:
	HFP4(X0)
	VPADDW    X15, X0, X0
	VPSRAW    $5, X0, X0
	VPACKUSWB X0, X0, X0
	VMOVD     X0, (DI)
	ADDQ      DX, DI
	DECQ      CX
	JNZ       lh4
	VZEROUPPER
	RET

lh8:
	HFP8(X0)
	VPADDW    X15, X0, X0
	VPSRAW    $5, X0, X0
	VPACKUSWB X0, X0, X0
	VMOVQ     X0, (DI)
	ADDQ      DX, DI
	DECQ      CX
	JNZ       lh8
	VZEROUPPER
	RET

lh16:
	HFP16(Y0)
	VPADDW       Y15, Y0, Y0
	VPSRAW       $5, Y0, Y0
	VEXTRACTI128 $1, Y0, X1
	VPACKUSWB    X1, X0, X0
	VMOVDQU      X0, (DI)
	ADDQ         DX, DI
	DECQ         CX
	JNZ          lh16
	VZEROUPPER
	RET

// VSTEP16, VSTEP8 and VSTEP4 load the row at R8 into r5 and write the
// row of dst at DI filtered down r0..r5.
#define VSTEP16(r0, r1, r2, r3, r4, r5) \
	VPMOVZXBW    (R8), r5; \
	ADDQ         BX, R8; \
	VPADDW       r5, r0, Y6; \
	VPADDW       r4, r1, Y7; \
	VPADDW       r3, r2, Y8; \
	TAP6(Y6, Y7, Y8); \
	VPADDW       Y15, Y8, Y8; \
	VPSRAW       $5, Y8, Y8; \
	VEXTRACTI128 $1, Y8, X7; \
	VPACKUSWB    X7, X8, X8; \
	VMOVDQU      X8, (DI); \
	ADDQ         DX, DI

#define VSTEP8(r0, r1, r2, r3, r4, r5) \
	VPMOVZXBW (R8), r5; \
	ADDQ      BX, R8; \
	VPADDW    r5, r0, X6; \
	VPADDW    r4, r1, X7; \
	VPADDW    r3, r2, X8; \
	TAP6(X6, X7, X8); \
	VPADDW    X15, X8, X8; \
	VPSRAW    $5, X8, X8; \
	VPACKUSWB X8, X8, X8; \
	VMOVQ     X8, (DI); \
	ADDQ      DX, DI

#define VLOAD4(r) \
	VMOVD     (R8), r; \
	VPMOVZXBW r, r; \
	ADDQ      BX, R8

#define VSTEP4(r0, r1, r2, r3, r4, r5) \
	VLOAD4(r5); \
	VPADDW    r5, r0, X6; \
	VPADDW    r4, r1, X7; \
	VPADDW    r3, r2, X8; \
	TAP6(X6, X7, X8); \
	VPADDW    X15, X8, X8; \
	VPSRAW    $5, X8, X8; \
	VPACKUSWB X8, X8, X8; \
	VMOVD     X8, (DI); \
	ADDQ      DX, DI

// func h264LumaV(dst *byte, ds int, src *byte, ss, w, h int)
// The last five rows read stay in registers, taking turns through six.
TEXT ·h264LumaV(SB), NOSPLIT, $0-48
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), DX
	MOVQ src+16(FP), R8
	MOVQ ss+24(FP), BX
	MOVQ w+32(FP), AX
	MOVQ h+40(FP), CX
	VMOVDQU h264MC<>+0(SB), Y15
	SUBQ BX, R8
	SUBQ BX, R8
	CMPQ AX, $8
	JEQ  lv8
	JGT  lv16

	VLOAD4(X0)
	VLOAD4(X1)
	VLOAD4(X2)
	VLOAD4(X3)
	VLOAD4(X4)

lv4:
	VSTEP4(X0, X1, X2, X3, X4, X5)
	DECQ CX
	JZ   lvdone
	VSTEP4(X1, X2, X3, X4, X5, X0)
	DECQ CX
	JZ   lvdone
	VSTEP4(X2, X3, X4, X5, X0, X1)
	DECQ CX
	JZ   lvdone
	VSTEP4(X3, X4, X5, X0, X1, X2)
	DECQ CX
	JZ   lvdone
	VSTEP4(X4, X5, X0, X1, X2, X3)
	DECQ CX
	JZ   lvdone
	VSTEP4(X5, X0, X1, X2, X3, X4)
	DECQ CX
	JNZ  lv4

lvdone:
	VZEROUPPER
	RET

lv8:
	VPMOVZXBW (R8), X0
	ADDQ      BX, R8
	VPMOVZXBW (R8), X1
	ADDQ      BX, R8
	VPMOVZXBW (R8), X2
	ADDQ      BX, R8
	VPMOVZXBW (R8), X3
	ADDQ      BX, R8
	VPMOVZXBW (R8), X4
	ADDQ      BX, R8

lv8loop:
	VSTEP8(X0, X1, X2, X3, X4, X5)
	DECQ CX
	JZ   lvdone
	VSTEP8(X1, X2, X3, X4, X5, X0)
	DECQ CX
	JZ   lvdone
	VSTEP8(X2, X3, X4, X5, X0, X1)
	DECQ CX
	JZ   lvdone
	VSTEP8(X3, X4, X5, X0, X1, X2)
	DECQ CX
	JZ   lvdone
	VSTEP8(X4, X5, X0, X1, X2, X3)
	DECQ CX
	JZ   lvdone
	VSTEP8(X5, X0, X1, X2, X3, X4)
	DECQ CX
	JNZ  lv8loop
	VZEROUPPER
	RET

lv16:
	VPMOVZXBW (R8), Y0
	ADDQ      BX, R8
	VPMOVZXBW (R8), Y1
	ADDQ      BX, R8
	VPMOVZXBW (R8), Y2
	ADDQ      BX, R8
	VPMOVZXBW (R8), Y3
	ADDQ      BX, R8
	VPMOVZXBW (R8), Y4
	ADDQ      BX, R8

lv16loop:
	VSTEP16(Y0, Y1, Y2, Y3, Y4, Y5)
	DECQ CX
	JZ   lvdone
	VSTEP16(Y1, Y2, Y3, Y4, Y5, Y0)
	DECQ CX
	JZ   lvdone
	VSTEP16(Y2, Y3, Y4, Y5, Y0, Y1)
	DECQ CX
	JZ   lvdone
	VSTEP16(Y3, Y4, Y5, Y0, Y1, Y2)
	DECQ CX
	JZ   lvdone
	VSTEP16(Y4, Y5, Y0, Y1, Y2, Y3)
	DECQ CX
	JZ   lvdone
	VSTEP16(Y5, Y0, Y1, Y2, Y3, Y4)
	DECQ CX
	JNZ  lv16loop
	VZEROUPPER
	RET

// HVOUT16, HVOUT8 and HVOUT4 write the row of dst at DI from the six rows
// of sums t0..t5, (t0+t5) - 5(t1+t4) + 20(t2+t3) + 512 >> 10 in dwords:
// each pair sum fits in a word, and VPMADDWD multiplies the pairs
// (t0+t5, t1+t4) by (1, -5) and (t2+t3, 512) by (20, 1).
#define HVOUT16(t0, t1, t2, t3, t4, t5) \
	VPADDW       t5, t0, Y6; \
	VPADDW       t4, t1, Y7; \
	VPADDW       t3, t2, Y8; \
	VPUNPCKLWD   Y7, Y6, Y9; \
	VPUNPCKHWD   Y7, Y6, Y6; \
	VPUNPCKLWD   Y15, Y8, Y7; \
	VPUNPCKHWD   Y15, Y8, Y8; \
	VPMADDWD     h264MC<>+64(SB), Y9, Y9; \
	VPMADDWD     h264MC<>+64(SB), Y6, Y6; \
	VPMADDWD     h264MC<>+96(SB), Y7, Y7; \
	VPMADDWD     h264MC<>+96(SB), Y8, Y8; \
	VPADDD       Y7, Y9, Y9; \
	VPADDD       Y8, Y6, Y6; \
	VPSRAD       $10, Y9, Y9; \
	VPSRAD       $10, Y6, Y6; \
	VPACKSSDW    Y6, Y9, Y9; \
	VEXTRACTI128 $1, Y9, X6; \
	VPACKUSWB    X6, X9, X9; \
	VMOVDQU      X9, (DI); \
	ADDQ         DX, DI

#define HVOUT8(t0, t1, t2, t3, t4, t5) \
	VPADDW     t5, t0, X6; \
	VPADDW     t4, t1, X7; \
	VPADDW     t3, t2, X8; \
	VPUNPCKLWD X7, X6, X9; \
	VPUNPCKHWD X7, X6, X6; \
	VPUNPCKLWD X15, X8, X7; \
	VPUNPCKHWD X15, X8, X8; \
	VPMADDWD   h264MC<>+64(SB), X9, X9; \
	VPMADDWD   h264MC<>+64(SB), X6, X6; \
	VPMADDWD   h264MC<>+96(SB), X7, X7; \
	VPMADDWD   h264MC<>+96(SB), X8, X8; \
	VPADDD     X7, X9, X9; \
	VPADDD     X8, X6, X6; \
	VPSRAD     $10, X9, X9; \
	VPSRAD     $10, X6, X6; \
	VPACKSSDW  X6, X9, X9; \
	VPACKUSWB  X9, X9, X9; \
	VMOVQ      X9, (DI); \
	ADDQ       DX, DI

#define HVOUT4(t0, t1, t2, t3, t4, t5) \
	VPADDW     t5, t0, X6; \
	VPADDW     t4, t1, X7; \
	VPADDW     t3, t2, X8; \
	VPUNPCKLWD X7, X6, X6; \
	VPUNPCKLWD X15, X8, X8; \
	VPMADDWD   h264MC<>+64(SB), X6, X6; \
	VPMADDWD   h264MC<>+96(SB), X8, X8; \
	VPADDD     X8, X6, X6; \
	VPSRAD     $10, X6, X6; \
	VPACKSSDW  X6, X6, X6; \
	VPACKUSWB  X6, X6, X6; \
	VMOVD      X6, (DI); \
	ADDQ       DX, DI

#define HVSTEP16(t0, t1, t2, t3, t4, t5) HFP16(t5); HVOUT16(t0, t1, t2, t3, t4, t5)
#define HVSTEP8(t0, t1, t2, t3, t4, t5) HFP8(t5); HVOUT8(t0, t1, t2, t3, t4, t5)
#define HVSTEP4(t0, t1, t2, t3, t4, t5) HFP4(t5); HVOUT4(t0, t1, t2, t3, t4, t5)

// func h264LumaHV(dst *byte, ds int, src *byte, ss, w, h int)
TEXT ·h264LumaHV(SB), NOSPLIT, $0-48
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), DX
	MOVQ src+16(FP), R8
	MOVQ ss+24(FP), BX
	MOVQ w+32(FP), AX
	MOVQ h+40(FP), CX
	VMOVDQU h264MC<>+32(SB), Y15
	SUBQ BX, R8
	SUBQ BX, R8
	CMPQ AX, $8
	JEQ  hv8
	JGT  hv16

	HFP4(X0)
	HFP4(X1)
	HFP4(X2)
	HFP4(X3)
	HFP4(X4)

hv4:
	HVSTEP4(X0, X1, X2, X3, X4, X5)
	DECQ CX
	JZ   hvdone
	HVSTEP4(X1, X2, X3, X4, X5, X0)
	DECQ CX
	JZ   hvdone
	HVSTEP4(X2, X3, X4, X5, X0, X1)
	DECQ CX
	JZ   hvdone
	HVSTEP4(X3, X4, X5, X0, X1, X2)
	DECQ CX
	JZ   hvdone
	HVSTEP4(X4, X5, X0, X1, X2, X3)
	DECQ CX
	JZ   hvdone
	HVSTEP4(X5, X0, X1, X2, X3, X4)
	DECQ CX
	JNZ  hv4

hvdone:
	VZEROUPPER
	RET

hv8:
	HFP8(X0)
	HFP8(X1)
	HFP8(X2)
	HFP8(X3)
	HFP8(X4)

hv8loop:
	HVSTEP8(X0, X1, X2, X3, X4, X5)
	DECQ CX
	JZ   hvdone
	HVSTEP8(X1, X2, X3, X4, X5, X0)
	DECQ CX
	JZ   hvdone
	HVSTEP8(X2, X3, X4, X5, X0, X1)
	DECQ CX
	JZ   hvdone
	HVSTEP8(X3, X4, X5, X0, X1, X2)
	DECQ CX
	JZ   hvdone
	HVSTEP8(X4, X5, X0, X1, X2, X3)
	DECQ CX
	JZ   hvdone
	HVSTEP8(X5, X0, X1, X2, X3, X4)
	DECQ CX
	JNZ  hv8loop
	VZEROUPPER
	RET

hv16:
	HFP16(Y0)
	HFP16(Y1)
	HFP16(Y2)
	HFP16(Y3)
	HFP16(Y4)

hv16loop:
	HVSTEP16(Y0, Y1, Y2, Y3, Y4, Y5)
	DECQ CX
	JZ   hvdone
	HVSTEP16(Y1, Y2, Y3, Y4, Y5, Y0)
	DECQ CX
	JZ   hvdone
	HVSTEP16(Y2, Y3, Y4, Y5, Y0, Y1)
	DECQ CX
	JZ   hvdone
	HVSTEP16(Y3, Y4, Y5, Y0, Y1, Y2)
	DECQ CX
	JZ   hvdone
	HVSTEP16(Y4, Y5, Y0, Y1, Y2, Y3)
	DECQ CX
	JZ   hvdone
	HVSTEP16(Y5, Y0, Y1, Y2, Y3, Y4)
	DECQ CX
	JNZ  hv16loop
	VZEROUPPER
	RET

// func h264Avg(dst *byte, ds int, a *byte, as int, b *byte, bs, w, h int)
// Row by row, so dst may be a or b.
TEXT ·h264Avg(SB), NOSPLIT, $0-64
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), DX
	MOVQ a+16(FP), SI
	MOVQ as+24(FP), BX
	MOVQ b+32(FP), R8
	MOVQ bs+40(FP), R9
	MOVQ w+48(FP), AX
	MOVQ h+56(FP), CX
	CMPQ AX, $8
	JEQ  avg8
	JGT  avg16

avg4:
	VMOVD  (SI), X0
	VMOVD  (R8), X1
	VPAVGB X1, X0, X0
	VMOVD  X0, (DI)
	ADDQ   BX, SI
	ADDQ   R9, R8
	ADDQ   DX, DI
	DECQ   CX
	JNZ    avg4
	RET

avg8:
	VMOVQ  (SI), X0
	VMOVQ  (R8), X1
	VPAVGB X1, X0, X0
	VMOVQ  X0, (DI)
	ADDQ   BX, SI
	ADDQ   R9, R8
	ADDQ   DX, DI
	DECQ   CX
	JNZ    avg8
	RET

avg16:
	VMOVDQU (SI), X0
	VPAVGB  (R8), X0, X0
	VMOVDQU X0, (DI)
	ADDQ    BX, SI
	ADDQ    R9, R8
	ADDQ    DX, DI
	DECQ    CX
	JNZ     avg16
	RET

// The chroma filter multiplies pairs of bytes (s[x], s[x+1]) of a row by
// the weights (A, B) and the next row's by (C, D), in Y14 and Y13, with
// VPMADDUBSW: the four weights sum to 64, so no sum saturates.
// CPAIRn loads the pairs of the row at SI into q, and CSTEPn writes the row
// of dst from p, the pairs of the row before.
#define CPAIR16(q) \
	VPMOVZXBW (SI), q; \
	VPMOVZXBW 1(SI), Y3; \
	VPSLLW    $8, Y3, Y3; \
	VPOR      Y3, q, q; \
	ADDQ      BX, SI

#define CSTEP16(p, q) \
	CPAIR16(q); \
	VPMADDUBSW   Y14, p, Y4; \
	VPMADDUBSW   Y13, q, Y2; \
	VPADDW       Y2, Y4, Y4; \
	VPADDW       Y12, Y4, Y4; \
	VPSRLW       $6, Y4, Y4; \
	VEXTRACTI128 $1, Y4, X2; \
	VPACKUSWB    X2, X4, X4; \
	VMOVDQU      X4, (DI); \
	ADDQ         DX, DI

#define CPAIR8(q) \
	VMOVQ      (SI), q; \
	VMOVQ      1(SI), X3; \
	VPUNPCKLBW X3, q, q; \
	ADDQ       BX, SI

#define CPAIR4(q) \
	VMOVD      (SI), q; \
	VMOVD      1(SI), X3; \
	VPUNPCKLBW X3, q, q; \
	ADDQ       BX, SI

#define CPAIR2(q) \
	MOVWLZX (SI), AX; \
	MOVWLZX 1(SI), R10; \
	SHLL    $16, R10; \
	ORL     R10, AX; \
	VMOVD   AX, q; \
	ADDQ    BX, SI

#define CFILT(p, q) \
	VPMADDUBSW X14, p, X4; \
	VPMADDUBSW X13, q, X2; \
	VPADDW     X2, X4, X4; \
	VPADDW     X12, X4, X4; \
	VPSRLW     $6, X4, X4; \
	VPACKUSWB  X4, X4, X4

#define CSTEP8(p, q) CPAIR8(q); CFILT(p, q); VMOVQ X4, (DI); ADDQ DX, DI
#define CSTEP4(p, q) CPAIR4(q); CFILT(p, q); VMOVD X4, (DI); ADDQ DX, DI
#define CSTEP2(p, q) CPAIR2(q); CFILT(p, q); VMOVD X4, AX; MOVW AX, (DI); ADDQ DX, DI

// func h264ChromaMC(dst *byte, ds int, src *byte, ss, w, h, abcd int)
TEXT ·h264ChromaMC(SB), NOSPLIT, $0-56
	MOVQ         dst+0(FP), DI
	MOVQ         ds+8(FP), DX
	MOVQ         src+16(FP), SI
	MOVQ         ss+24(FP), BX
	MOVQ         abcd+48(FP), AX
	VMOVD        AX, X14
	VPBROADCASTW X14, Y14
	SHRL         $16, AX
	VMOVD        AX, X13
	VPBROADCASTW X13, Y13
	MOVL         $32, AX
	VMOVD        AX, X12
	VPBROADCASTW X12, Y12
	MOVQ         w+32(FP), AX
	MOVQ         h+40(FP), CX
	CMPQ         AX, $8
	JEQ          cmc8
	JGT          cmc16
	CMPQ         AX, $4
	JEQ          cmc4

	CPAIR2(X0)

cmc2:
	CSTEP2(X0, X1)
	CSTEP2(X1, X0)
	SUBQ $2, CX
	JNZ  cmc2
	VZEROUPPER
	RET

cmc4:
	CPAIR4(X0)

cmc4loop:
	CSTEP4(X0, X1)
	CSTEP4(X1, X0)
	SUBQ $2, CX
	JNZ  cmc4loop
	VZEROUPPER
	RET

cmc8:
	CPAIR8(X0)

cmc8loop:
	CSTEP8(X0, X1)
	CSTEP8(X1, X0)
	SUBQ $2, CX
	JNZ  cmc8loop
	VZEROUPPER
	RET

cmc16:
	CPAIR16(Y0)

cmc16loop:
	CSTEP16(Y0, Y1)
	CSTEP16(Y1, Y0)
	SUBQ $2, CX
	JNZ  cmc16loop
	VZEROUPPER
	RET

// func h264Weight(dst *byte, ds int, p *byte, ps, w, h, wt, round, denom, o int)
// In words: p*wt + round fits, as does the sum with o after the shift.
TEXT ·h264Weight(SB), NOSPLIT, $0-80
	MOVQ         dst+0(FP), DI
	MOVQ         ds+8(FP), DX
	MOVQ         p+16(FP), SI
	MOVQ         ps+24(FP), BX
	MOVQ         wt+48(FP), AX
	VMOVD        AX, X14
	VPBROADCASTW X14, Y14
	MOVQ         round+56(FP), AX
	VMOVD        AX, X13
	VPBROADCASTW X13, Y13
	MOVQ         denom+64(FP), AX
	VMOVQ        AX, X12
	MOVQ         o+72(FP), AX
	VMOVD        AX, X11
	VPBROADCASTW X11, Y11
	MOVQ         w+32(FP), AX
	MOVQ         h+40(FP), CX
	CMPQ         AX, $8
	JEQ          wt8
	JGT          wt16

wt4:
	VMOVD     (SI), X0
	VPMOVZXBW X0, X0
	VPMULLW   X14, X0, X0
	VPADDW    X13, X0, X0
	VPSRAW    X12, X0, X0
	VPADDW    X11, X0, X0
	VPACKUSWB X0, X0, X0
	VMOVD     X0, (DI)
	ADDQ      BX, SI
	ADDQ      DX, DI
	DECQ      CX
	JNZ       wt4
	VZEROUPPER
	RET

wt8:
	VPMOVZXBW (SI), X0
	VPMULLW   X14, X0, X0
	VPADDW    X13, X0, X0
	VPSRAW    X12, X0, X0
	VPADDW    X11, X0, X0
	VPACKUSWB X0, X0, X0
	VMOVQ     X0, (DI)
	ADDQ      BX, SI
	ADDQ      DX, DI
	DECQ      CX
	JNZ       wt8
	VZEROUPPER
	RET

wt16:
	VPMOVZXBW    (SI), Y0
	VPMULLW      Y14, Y0, Y0
	VPADDW       Y13, Y0, Y0
	VPSRAW       X12, Y0, Y0
	VPADDW       Y11, Y0, Y0
	VEXTRACTI128 $1, Y0, X1
	VPACKUSWB    X1, X0, X0
	VMOVDQU      X0, (DI)
	ADDQ         BX, SI
	ADDQ         DX, DI
	DECQ         CX
	JNZ          wt16
	VZEROUPPER
	RET

// BIW multiplies the word pairs (a, b) in x by (w0, w1) in dwords, adds
// 1<<denom and shifts right by denom+1; the results fit in words, and the
// offset is added saturating, which clips the same.
#define BIW(x) \
	VPMADDWD Y14, x, x; \
	VPADDD   Y13, x, x; \
	VPSRAD   X12, x, x

#define BIWX(x) \
	VPMADDWD X14, x, x; \
	VPADDD   X13, x, x; \
	VPSRAD   X12, x, x

// func h264Biweight(dst *byte, ds int, a *byte, as int, b *byte, bs, w, h, w0, w1, denom, o int)
// Row by row, so dst may be a or b.
TEXT ·h264Biweight(SB), NOSPLIT, $0-96
	MOVQ         dst+0(FP), DI
	MOVQ         ds+8(FP), DX
	MOVQ         a+16(FP), SI
	MOVQ         as+24(FP), BX
	MOVQ         b+32(FP), R8
	MOVQ         bs+40(FP), R9
	MOVWLZX      w0+64(FP), AX
	MOVQ         w1+72(FP), R10
	SHLL         $16, R10
	ORL          R10, AX
	VMOVD        AX, X14
	VPBROADCASTD X14, Y14
	MOVQ         denom+80(FP), AX
	VMOVQ        AX, X12
	MOVL         $1, R10
	VMOVD        R10, X13
	VPBROADCASTD X13, Y13
	VPSLLD       X12, Y13, Y13
	INCQ         AX
	VMOVQ        AX, X12
	MOVQ         o+88(FP), AX
	VMOVD        AX, X11
	VPBROADCASTW X11, Y11
	MOVQ         w+48(FP), AX
	MOVQ         h+56(FP), CX
	CMPQ         AX, $8
	JEQ          biw8
	JGT          biw16

biw4:
	VMOVD      (SI), X0
	VPMOVZXBW  X0, X0
	VMOVD      (R8), X1
	VPMOVZXBW  X1, X1
	VPUNPCKLWD X1, X0, X0
	BIWX(X0)
	VPACKSSDW  X0, X0, X0
	VPADDSW    X11, X0, X0
	VPACKUSWB  X0, X0, X0
	VMOVD      X0, (DI)
	ADDQ       BX, SI
	ADDQ       R9, R8
	ADDQ       DX, DI
	DECQ       CX
	JNZ        biw4
	VZEROUPPER
	RET

biw8:
	VPMOVZXBW  (SI), X0
	VPMOVZXBW  (R8), X1
	VPUNPCKLWD X1, X0, X2
	VPUNPCKHWD X1, X0, X0
	BIWX(X2)
	BIWX(X0)
	VPACKSSDW  X0, X2, X2
	VPADDSW    X11, X2, X2
	VPACKUSWB  X2, X2, X2
	VMOVQ      X2, (DI)
	ADDQ       BX, SI
	ADDQ       R9, R8
	ADDQ       DX, DI
	DECQ       CX
	JNZ        biw8
	VZEROUPPER
	RET

biw16:
	VPMOVZXBW    (SI), Y0
	VPMOVZXBW    (R8), Y1
	VPUNPCKLWD   Y1, Y0, Y2
	VPUNPCKHWD   Y1, Y0, Y0
	BIW(Y2)
	BIW(Y0)
	VPACKSSDW    Y0, Y2, Y2
	VPADDSW      Y11, Y2, Y2
	VEXTRACTI128 $1, Y2, X0
	VPACKUSWB    X0, X2, X2
	VMOVDQU      X2, (DI)
	ADDQ         BX, SI
	ADDQ         R9, R8
	ADDQ         DX, DI
	DECQ         CX
	JNZ          biw16
	VZEROUPPER
	RET

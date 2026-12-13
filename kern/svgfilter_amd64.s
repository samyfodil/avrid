#include "textflag.h"

#define MORPH_RUN(OP, loop, pick, store) \
loop:; \
	MOVL    (SI), X1; \
	TESTQ   AX, AX; \
	JNZ     pick; \
	MOVO    X1, X0; \
	MOVQ    R10, AX; \
	JMP     store; \
pick:; \
	OP      X1, X0; \
	DECQ    AX; \
store:; \
	MOVL    X0, (DI); \
	ADDQ    R8, DI; \
	ADDQ    R9, SI; \
	DECQ    CX; \
	JNZ     loop; \
	RET

// func morphRun(dst *byte, dstep int, src *byte, sstep int, n, c, k int, dilate uint32)
TEXT ·morphRun(SB), NOSPLIT, $0-60
	MOVQ    dst+0(FP), DI
	MOVQ    dstep+8(FP), R8
	MOVQ    src+16(FP), SI
	MOVQ    sstep+24(FP), R9
	MOVQ    n+32(FP), CX
	MOVQ    c+40(FP), AX
	MOVQ    k+48(FP), R10
	MOVL    dilate+56(FP), DX
	TESTQ   CX, CX
	JLE     done
	DECQ    R10
	MOVQ    DI, BX
	SUBQ    R8, BX
	MOVL    (BX), X0
	TESTL   DX, DX
	JZ      erode
	MORPH_RUN(PMAXUB, dloop, dpick, dstore)
erode:
	MORPH_RUN(PMINUB, eloop, epick, estore)
done:
	RET

#define MORPH_PICK(OP, block, strided, one, next) \
	CMPQ    CX, $4; \
	JLT     one; \
block:; \
	MOVOU   (SI), X0; \
	MOVOU   (DX), X1; \
	OP      X1, X0; \
	ADDQ    $16, SI; \
	ADDQ    $16, DX; \
	CMPQ    R8, $4; \
	JNE     strided; \
	MOVOU   X0, (DI); \
	ADDQ    $16, DI; \
	JMP     next; \
strided:; \
	MOVL    X0, (DI); \
	ADDQ    R8, DI; \
	PSRLO   $4, X0; \
	MOVL    X0, (DI); \
	ADDQ    R8, DI; \
	PSRLO   $4, X0; \
	MOVL    X0, (DI); \
	ADDQ    R8, DI; \
	PSRLO   $4, X0; \
	MOVL    X0, (DI); \
	ADDQ    R8, DI; \
next:; \
	SUBQ    $4, CX; \
	CMPQ    CX, $4; \
	JGE     block; \
one:; \
	TESTQ   CX, CX; \
	JLE     pdone; \
	MOVL    (SI), X0; \
	MOVL    (DX), X1; \
	OP      X1, X0; \
	MOVL    X0, (DI); \
	ADDQ    $4, SI; \
	ADDQ    $4, DX; \
	ADDQ    R8, DI; \
	DECQ    CX; \
	JMP     one

// func morphPick(dst *byte, dstep int, a, b *byte, n int, dilate uint32)
TEXT ·morphPick(SB), NOSPLIT, $0-44
	MOVQ    dst+0(FP), DI
	MOVQ    dstep+8(FP), R8
	MOVQ    a+16(FP), SI
	MOVQ    b+24(FP), DX
	MOVQ    n+32(FP), CX
	MOVL    dilate+40(FP), AX
	TESTL   AX, AX
	JZ      erode
	MORPH_PICK(PMAXUB, dblock, dstrided, done1, dnext)
erode:
	MORPH_PICK(PMINUB, eblock, estrided, eone, enext)
pdone:
	RET

// Channels lo and hi of the pixel at R as doubles in X, from table BX.
#define UNIT2(R, lo, hi, X) \
	MOVBLZX lo(R), R11; \
	MOVBLZX hi(R), R12; \
	MOVSD   (BX)(R11*8), X; \
	MOVHPD  (BX)(R12*8), X

// k1·x·y + k2·x + k3·y + k4 into X, cut to 0..1, with x in XA, y in XB.
#define ARITH(XA, XB, X) \
	MOVAPD  X8, X; \
	MULPD   XA, X; \
	MULPD   XB, X; \
	MOVAPD  X9, X6; \
	MULPD   XA, X6; \
	ADDPD   X6, X; \
	MOVAPD  X10, X6; \
	MULPD   XB, X6; \
	ADDPD   X6, X; \
	ADDPD   X11, X; \
	MAXPD   X12, X; \
	MINPD   X13, X

// X, 0..255, rounded half away from zero to two dwords in XT: its
// truncation, plus 1 where twice what that drops reaches 1. XS is
// scratch.
#define ROUND2(X, XT, XS) \
	CVTTPD2PL X, XT; \
	CVTPL2PD XT, XS; \
	SUBPD   XS, X; \
	ADDPD   X, X; \
	CVTTPD2PL X, X; \
	PADDL   X, XT

// func arithmetic4(out, a, b *byte, n int, k *[4]float64, t *[256]float64)
TEXT ·arithmetic4(SB), NOSPLIT, $0-48
	MOVQ    out+0(FP), DI
	MOVQ    a+8(FP), SI
	MOVQ    b+16(FP), DX
	MOVQ    n+24(FP), CX
	MOVQ    k+32(FP), AX
	MOVQ    t+40(FP), BX
	MOVSD   0(AX), X8
	UNPCKLPD X8, X8
	MOVSD   8(AX), X9
	UNPCKLPD X9, X9
	MOVSD   16(AX), X10
	UNPCKLPD X10, X10
	MOVSD   24(AX), X11
	UNPCKLPD X11, X11
	XORPD   X12, X12
	MOVQ    $0x3ff0000000000000, R11
	MOVQ    R11, X13
	UNPCKLPD X13, X13
	MOVQ    $0x406fe00000000000, R11
	MOVQ    R11, X14
	UNPCKLPD X14, X14
	TESTQ   CX, CX
	JLE     adone
aloop:
	UNIT2(SI, 0, 1, X0)
	UNIT2(SI, 2, 3, X1)
	UNIT2(DX, 0, 1, X2)
	UNIT2(DX, 2, 3, X3)
	ARITH(X0, X2, X4)
	ARITH(X1, X3, X5)
	MOVAPD  X5, X6
	UNPCKHPD X6, X6
	MINPD   X6, X4
	MINPD   X6, X5
	MULPD   X14, X4
	MULPD   X14, X5
	ROUND2(X4, X0, X7)
	ROUND2(X5, X1, X7)
	PUNPCKLQDQ X1, X0
	PACKSSLW X0, X0
	PACKUSWB X0, X0
	MOVL    X0, (DI)
	ADDQ    $4, SI
	ADDQ    $4, DX
	ADDQ    $4, DI
	DECQ    CX
	JNZ     aloop
adone:
	RET

// func convolve4(out, src, pre *byte, n, stride, ow, oh int, k *float32, div, bias float64, straight uint32)
TEXT ·convolve4(SB), NOSPLIT, $0-84
	MOVQ    out+0(FP), DI
	MOVQ    src+8(FP), SI
	MOVQ    pre+16(FP), DX
	MOVQ    n+24(FP), CX
	MOVQ    stride+32(FP), R8
	MOVQ    ow+40(FP), R9
	MOVQ    oh+48(FP), R10
	MOVSD   div+64(FP), X6
	UNPCKLPD X6, X6
	MOVSD   bias+72(FP), X7
	UNPCKLPD X7, X7
	XORPD   X8, X8
	MOVQ    $0x406fe00000000000, AX
	MOVQ    AX, X9
	UNPCKLPD X9, X9
	MOVQ    $0x007f007f007f007f, AX
	MOVQ    AX, X10
	MOVQ    $0x8081808180818081, AX
	MOVQ    AX, X11
	TESTQ   CX, CX
	JLE     cdone
pixel:
	XORPD   X0, X0
	XORPD   X1, X1
	MOVQ    k+56(FP), BX
	MOVQ    SI, R12
	MOVQ    R10, AX
row:
	MOVQ    R12, R13
	MOVQ    R9, R11
tap:
	MOVL    (R13), X2
	PUNPCKLBW X8, X2
	PUNPCKLWL X8, X2
	CVTPL2PD X2, X3
	PSHUFD  $0x0e, X2, X2
	CVTPL2PD X2, X4
	MOVSS   (BX), X5
	CVTSS2SD X5, X5
	UNPCKLPD X5, X5
	MULPD   X5, X3
	MULPD   X5, X4
	ADDPD   X3, X0
	ADDPD   X4, X1
	ADDQ    $4, R13
	ADDQ    $4, BX
	DECQ    R11
	JNZ     tap
	ADDQ    R8, R12
	DECQ    AX
	JNZ     row
	DIVPD   X6, X0
	DIVPD   X6, X1
	ADDPD   X7, X0
	ADDPD   X7, X1
	MAXPD   X8, X0
	MAXPD   X8, X1
	MINPD   X9, X0
	MINPD   X9, X1
	ROUND2(X0, X2, X12)
	ROUND2(X1, X3, X12)
	PUNPCKLQDQ X3, X2
	PACKSSLW X2, X2
	CMPL    straight+80(FP), $0
	JNE     strt
	PSHUFLW $0xff, X2, X3
	PMINSW  X3, X2
	PACKUSWB X2, X2
	MOVL    X2, (DI)
	JMP     next
strt:
	MOVBLZX 3(DX), AX
	MOVQ    AX, X3
	PSHUFLW $0, X3, X3
	PMULLW  X3, X2
	PADDW   X10, X2
	PMULHUW X11, X2
	PSRLW   $7, X2
	PACKUSWB X2, X2
	MOVL    X2, R11
	ANDL    $0x00ffffff, R11
	SHLL    $24, AX
	ORL     AX, R11
	MOVL    R11, (DI)
next:
	ADDQ    $4, DI
	ADDQ    $4, SI
	ADDQ    $4, DX
	DECQ    CX
	JNZ     pixel
cdone:
	RET

DATA turbLo<>+0(SB)/8, $0xc30c6bf526340000
GLOBL turbLo<>(SB), RODATA|NOPTR, $8
DATA turbHi<>+0(SB)/8, $0x430c6bf526340000
GLOBL turbHi<>(SB), RODATA|NOPTR, $8
DATA turbN<>+0(SB)/8, $0x40b0000000000000
GLOBL turbN<>(SB), RODATA|NOPTR, $8
DATA turbThree<>+0(SB)/8, $0x4008000000000000
GLOBL turbThree<>(SB), RODATA|NOPTR, $8
DATA turbOnes<>+0(SB)/8, $0x3ff0000000000000
DATA turbOnes<>+8(SB)/8, $0x3ff0000000000000
GLOBL turbOnes<>(SB), RODATA|NOPTR, $16
DATA turbTwos<>+0(SB)/8, $0x4000000000000000
DATA turbTwos<>+8(SB)/8, $0x4000000000000000
GLOBL turbTwos<>(SB), RODATA|NOPTR, $16
// Float32 lanes: the colors' factor keeps a, alpha's is 1; then 255, 0.5.
DATA turbKeep<>+0(SB)/8, $0xffffffffffffffff
DATA turbKeep<>+8(SB)/8, $0x00000000ffffffff
GLOBL turbKeep<>(SB), RODATA|NOPTR, $16
DATA turbOneA<>+0(SB)/8, $0
DATA turbOneA<>+8(SB)/8, $0x3f80000000000000
GLOBL turbOneA<>(SB), RODATA|NOPTR, $16
DATA turb255<>+0(SB)/8, $0x437f0000437f0000
DATA turb255<>+8(SB)/8, $0x437f0000437f0000
GLOBL turb255<>(SB), RODATA|NOPTR, $16
DATA turbHalf<>+0(SB)/8, $0x3f0000003f000000
DATA turbHalf<>+8(SB)/8, $0x3f0000003f000000
GLOBL turbHalf<>(SB), RODATA|NOPTR, $16

// The lattice cell of coordinate X: its corner into R, the offset from
// it into XR, by flooring t = X cut to ±1e15, plus 4096.
#define CELL(X, R, XR) \
	MOVSD   X, X6; \
	MAXSD   turbLo<>(SB), X6; \
	MINSD   turbHi<>(SB), X6; \
	ADDSD   turbN<>(SB), X6; \
	CVTTSD2SQ X6, R; \
	CVTSQ2SD R, X7; \
	MOVSD   X6, XR; \
	SUBSD   X7, XR; \
	MOVQ    XR, AX; \
	SARQ    $63, AX; \
	ADDQ    AX, R; \
	CVTSQ2SD R, X7; \
	MOVSD   X6, XR; \
	SUBSD   X7, XR

// The s-curve of XR into XS.
#define SCURVE(XR, XS) \
	MOVSD   XR, XS; \
	MULSD   XS, XS; \
	MOVSD   XR, X6; \
	ADDSD   X6, X6; \
	MOVSD   turbThree<>(SB), X7; \
	SUBSD   X6, X7; \
	MULSD   X7, XS

// R, R1 (R+1) less width W where at or past wrap WR.
#define WRAP(R, R1, W, WR, l0, l1) \
	CMPQ    R, WR; \
	JLT     l0; \
	SUBQ    W, R; \
l0:; \
	CMPQ    R1, WR; \
	JLT     l1; \
	SUBQ    W, R1; \
l1:

// One octave's noise for two channels, from gradient offset off, by
// lerping the corners' dot products, its absolute value unless fractal
// (X15), over the ratio (X14), into SUM.
#define HALF(off, SUM) \
	MOVUPD  off(AX), X6; \
	MULPD   X0, X6; \
	MOVUPD  off+32(AX), X7; \
	MULPD   X2, X7; \
	ADDPD   X7, X6; \
	MOVUPD  off(DX), X7; \
	MULPD   X1, X7; \
	MOVUPD  off+32(DX), X8; \
	MULPD   X2, X8; \
	ADDPD   X8, X7; \
	SUBPD   X6, X7; \
	MULPD   X4, X7; \
	ADDPD   X7, X6; \
	MOVUPD  off(R14), X7; \
	MULPD   X0, X7; \
	MOVUPD  off+32(R14), X8; \
	MULPD   X3, X8; \
	ADDPD   X8, X7; \
	MOVUPD  off(R9), X8; \
	MULPD   X1, X8; \
	MOVUPD  off+32(R9), X9; \
	MULPD   X3, X9; \
	ADDPD   X9, X8; \
	SUBPD   X7, X8; \
	MULPD   X4, X8; \
	ADDPD   X8, X7; \
	SUBPD   X6, X7; \
	MULPD   X5, X7; \
	ADDPD   X7, X6; \
	ANDPD   X15, X6; \
	DIVPD   X14, X6; \
	ADDPD   X6, SUM

// func turbRow(out *byte, n, x int, ox, py float64, lat *int32, grad *float64, fx, fy float64, octaves int, flags uint32, st *[4]int)
TEXT ·turbRow(SB), NOSPLIT, $0-96
	MOVQ    out+0(FP), DI
	MOVQ    n+8(FP), R13
	MOVQ    x+16(FP), R8
	MOVQ    lat+40(FP), BX
	MOVQ    grad+48(FP), SI
	MOVQ    $0x7fffffffffffffff, AX
	MOVL    flags+80(FP), DX
	TESTL   $1, DX
	JZ      tmask
	MOVQ    $-1, AX
tmask:
	MOVQ    AX, X15
	UNPCKLPD X15, X15
	TESTQ   R13, R13
	JLE     tdone
tpixel:
	CVTSQ2SD R8, X12
	SUBSD   ox+24(FP), X12
	MULSD   fx+56(FP), X12
	MOVSD   py+32(FP), X13
	MULSD   fy+64(FP), X13
	XORPD   X10, X10
	XORPD   X11, X11
	MOVUPD  turbOnes<>(SB), X14
	XORQ    CX, CX
	CMPQ    CX, octaves+72(FP)
	JGE     tsum
toct:
	CELL(X12, R9, X0)
	CELL(X13, R10, X2)
	MOVSD   X0, X1
	SUBSD   turbOnes<>(SB), X1
	MOVSD   X2, X3
	SUBSD   turbOnes<>(SB), X3
	SCURVE(X0, X4)
	SCURVE(X2, X5)
	UNPCKLPD X0, X0
	UNPCKLPD X1, X1
	UNPCKLPD X2, X2
	UNPCKLPD X3, X3
	UNPCKLPD X4, X4
	UNPCKLPD X5, X5
	LEAQ    1(R9), R11
	LEAQ    1(R10), R12
	MOVL    flags+80(FP), AX
	TESTL   $2, AX
	JZ      tcorners
	MOVQ    st+88(FP), AX
	MOVQ    0(AX), DX
	SHLQ    CL, DX
	MOVQ    16(AX), R14
	SUBQ    $4096, R14
	SHLQ    CL, R14
	ADDQ    $4096, R14
	WRAP(R9, R11, DX, R14, twx0, twx1)
	MOVQ    st+88(FP), AX
	MOVQ    8(AX), DX
	SHLQ    CL, DX
	MOVQ    24(AX), R14
	SUBQ    $4096, R14
	SHLQ    CL, R14
	ADDQ    $4096, R14
	WRAP(R10, R12, DX, R14, twy0, twy1)
tcorners:
	ANDQ    $255, R9
	ANDQ    $255, R10
	ANDQ    $255, R11
	ANDQ    $255, R12
	MOVL    (BX)(R9*4), R9
	MOVL    (BX)(R11*4), R11
	LEAQ    (R9)(R10*1), AX
	MOVL    (BX)(AX*4), AX
	LEAQ    (R11)(R10*1), DX
	MOVL    (BX)(DX*4), DX
	LEAQ    (R9)(R12*1), R14
	MOVL    (BX)(R14*4), R14
	LEAQ    (R11)(R12*1), R9
	MOVL    (BX)(R9*4), R9
	SHLQ    $6, AX
	ADDQ    SI, AX
	SHLQ    $6, DX
	ADDQ    SI, DX
	SHLQ    $6, R14
	ADDQ    SI, R14
	SHLQ    $6, R9
	ADDQ    SI, R9
	HALF(0, X10)
	HALF(16, X11)
	ADDSD   X12, X12
	ADDSD   X13, X13
	ADDPD   X14, X14
	INCQ    CX
	CMPQ    CX, octaves+72(FP)
	JLT     toct
tsum:
	MOVL    flags+80(FP), AX
	TESTL   $1, AX
	JZ      tclamp
	MOVUPD  turbOnes<>(SB), X6
	ADDPD   X6, X10
	ADDPD   X6, X11
	MOVUPD  turbTwos<>(SB), X6
	DIVPD   X6, X10
	DIVPD   X6, X11
tclamp:
	XORPD   X6, X6
	MAXPD   X6, X10
	MAXPD   X6, X11
	MOVUPD  turbOnes<>(SB), X6
	MINPD   X6, X10
	MINPD   X6, X11
	CVTPD2PS X10, X6
	CVTPD2PS X11, X7
	MOVLHPS X7, X6
	PSHUFD  $0xff, X6, X7
	MOVUPS  turbKeep<>(SB), X8
	ANDPS   X8, X7
	MOVUPS  turbOneA<>(SB), X8
	ORPS    X8, X7
	MULPS   X7, X6
	MOVUPS  turb255<>(SB), X8
	MULPS   X8, X6
	MOVUPS  turbHalf<>(SB), X8
	ADDPS   X8, X6
	CVTTPS2PL X6, X6
	PACKSSLW X6, X6
	PACKUSWB X6, X6
	MOVL    X6, (DI)
	ADDQ    $4, DI
	INCQ    R8
	DECQ    R13
	JNZ     tpixel
tdone:
	RET

// Two pixels of a (A) and b (B) as words: A·wa + B·wb, wa from B's alpha
// by masks X8, X9 and wb from A's by X10, X11, saturating, plus 127, over
// 255 into A; a sum that saturates makes 257, which packing cuts to 255.
#define PD2(A, B) \
	PSHUFLW $0xff, B, X4; \
	PSHUFHW $0xff, X4, X4; \
	PAND    X8, X4; \
	PXOR    X9, X4; \
	PSHUFLW $0xff, A, X5; \
	PSHUFHW $0xff, X5, X5; \
	PAND    X10, X5; \
	PXOR    X11, X5; \
	PMULLW  X4, A; \
	PMULLW  X5, B; \
	PADDUSW B, A; \
	PADDUSW X12, A; \
	PMULHUW X13, A; \
	PSRLW   $7, A

#define WORDS(arg, X) \
	MOVL    arg, AX; \
	MOVQ    AX, X; \
	PSHUFLW $0, X, X; \
	PUNPCKLQDQ X, X

// func porterDuff4(out, a, b *byte, n int, ma, ca, mb, cb uint32)
TEXT ·porterDuff4(SB), NOSPLIT, $0-48
	MOVQ    out+0(FP), DI
	MOVQ    a+8(FP), SI
	MOVQ    b+16(FP), DX
	MOVQ    n+24(FP), CX
	WORDS(ma+32(FP), X8)
	WORDS(ca+36(FP), X9)
	WORDS(mb+40(FP), X10)
	WORDS(cb+44(FP), X11)
	MOVL    $127, AX
	WORDS(AX, X12)
	MOVL    $0x8081, AX
	WORDS(AX, X13)
	PXOR    X15, X15
	SUBQ    $4, CX
	JLT     pddone
pdloop:
	MOVOU   (SI), X0
	MOVOU   (DX), X1
	MOVO    X0, X2
	PUNPCKLBW X15, X0
	PUNPCKHBW X15, X2
	MOVO    X1, X3
	PUNPCKLBW X15, X1
	PUNPCKHBW X15, X3
	PD2(X0, X1)
	PD2(X2, X3)
	PACKUSWB X2, X0
	MOVOU   X0, (DI)
	ADDQ    $16, SI
	ADDQ    $16, DX
	ADDQ    $16, DI
	SUBQ    $4, CX
	JGE     pdloop
pddone:
	RET

// Color channel off of the pixel at DI made straight by recip R8 with
// half the alpha in R9, cut to 255 (R12), looked up in table off of SI,
// and premultiplied by the alpha looked up, R10, rounding.
#define TCHAN(off) \
	MOVBLZX off(DI), DX; \
	MOVQ    DX, R11; \
	SHLQ    $8, DX; \
	SUBQ    R11, DX; \
	ADDQ    R9, DX; \
	IMULQ   R8, DX; \
	SHRQ    $32, DX; \
	CMPQ    DX, R12; \
	CMOVQGT R12, DX; \
	MOVBLZX (off*256)(SI)(DX*1), DX; \
	IMULL   R10, DX; \
	ADDL    $127, DX; \
	IMUL3L  $0x8081, DX, DX; \
	SHRL    $23, DX; \
	MOVB    DX, off(DI)

// func transfer1(b *byte, n int, lut *[1024]byte, r *[256]uint64)
TEXT ·transfer1(SB), NOSPLIT, $0-32
	MOVQ    b+0(FP), DI
	MOVQ    n+8(FP), CX
	MOVQ    lut+16(FP), SI
	MOVQ    r+24(FP), BX
	MOVQ    $255, R12
	TESTQ   CX, CX
	JLE     tfdone
tfloop:
	MOVBLZX 3(DI), AX
	MOVQ    (BX)(AX*8), R8
	MOVQ    AX, R9
	SHRQ    $1, R9
	MOVBLZX 768(SI)(AX*1), R10
	TCHAN(0)
	TCHAN(1)
	TCHAN(2)
	MOVB    R10, 3(DI)
	ADDQ    $4, DI
	DECQ    CX
	JNZ     tfloop
tfdone:
	RET

DATA dispIdx<>+0(SB)/8, $0x0000000100000000
DATA dispIdx<>+8(SB)/8, $0x0000000300000002
GLOBL dispIdx<>(SB), RODATA|NOPTR, $16
DATA dispLo<>+0(SB)/8, $0xcb800000cb800000
DATA dispLo<>+8(SB)/8, $0xcb800000cb800000
GLOBL dispLo<>(SB), RODATA|NOPTR, $16
DATA dispHi<>+0(SB)/8, $0x4b8000004b800000
DATA dispHi<>+8(SB)/8, $0x4b8000004b800000
GLOBL dispHi<>(SB), RODATA|NOPTR, $16

// Floats X, cut to ±2²⁴, floored to ints: truncated, less 1 where that
// is above them.
#define FLOOR4(X) \
	MOVUPS  dispLo<>(SB), X6; \
	MAXPS   X6, X; \
	MOVUPS  dispHi<>(SB), X6; \
	MINPS   X6, X; \
	CVTTPS2PL X, X6; \
	CVTPL2PS X6, X7; \
	SUBPS   X7, X; \
	PSRAL   $31, X; \
	PADDL   X6, X

// Lane off/4's source pixel, from ints X4 (x) and X5 (y), into out, or 0
// off src; the lanes then shift down.
#define GATHER(off, skip, next) \
	MOVL    X4, AX; \
	MOVL    X5, BX; \
	PSRLO   $4, X4; \
	PSRLO   $4, X5; \
	CMPQ    AX, R10; \
	JCC     skip; \
	CMPQ    BX, R11; \
	JCC     skip; \
	IMULQ   R12, BX; \
	LEAQ    (BX)(AX*4), BX; \
	MOVL    (DX)(BX*1), R13; \
	MOVL    R13, off(DI); \
	JMP     next; \
skip:; \
	MOVL    $0, off(DI); \
next:

// func displace4(out, m, src *byte, n, x, y, w, h int, scale float32, xc, yc int)
TEXT ·displace4(SB), NOSPLIT, $0-88
	MOVQ    out+0(FP), DI
	MOVQ    m+8(FP), SI
	MOVQ    src+16(FP), DX
	MOVQ    n+24(FP), CX
	MOVQ    x+32(FP), R8
	MOVQ    y+40(FP), R9
	MOVQ    w+48(FP), R10
	MOVQ    h+56(FP), R11
	LEAQ    0(R10*4), R12
	MOVL    $0x3b808081, AX
	MOVQ    AX, X8
	PSHUFD  $0, X8, X8
	MOVQ    xc+72(FP), AX
	LEAQ    0(AX*8), BX
	MOVQ    BX, X9
	CMPQ    AX, $3
	SETEQ   BX
	MOVBLZX BX, BX
	NEGL    BX
	MOVQ    BX, X14
	PSHUFD  $0, X14, X14
	MOVQ    yc+80(FP), AX
	LEAQ    0(AX*8), BX
	MOVQ    BX, X10
	CMPQ    AX, $3
	SETEQ   BX
	MOVBLZX BX, BX
	NEGL    BX
	MOVQ    BX, X15
	PSHUFD  $0, X15, X15
	MOVL    $0xff, AX
	MOVQ    AX, X11
	PSHUFD  $0, X11, X11
	MOVSS   scale+64(FP), X12
	PSHUFD  $0, X12, X12
	MOVL    $0x3f000000, AX
	MOVQ    AX, X13
	PSHUFD  $0, X13, X13
	SUBQ    $4, CX
	JLT     ddone
dloop:
	MOVOU   (SI), X0
	MOVO    X0, X1
	PSRLL   $24, X1
	MOVO    X1, X4
	CVTPL2PS X1, X1
	MULPS   X8, X1
	MOVO    X0, X2
	PSRLL   X9, X2
	PAND    X11, X2
	CVTPL2PS X2, X2
	MULPS   X8, X2
	DIVPS   X1, X2
	MOVO    X0, X3
	PSRLL   X10, X3
	PAND    X11, X3
	CVTPL2PS X3, X3
	MULPS   X8, X3
	DIVPS   X1, X3
	PXOR    X5, X5
	PCMPEQL X5, X4
	MOVO    X4, X5
	ANDNPS  X2, X5
	ANDNPS  X3, X4
	MOVO    X14, X2
	ANDNPS  X5, X2
	MOVO    X14, X6
	ANDPS   X1, X6
	ORPS    X6, X2
	MOVO    X15, X3
	ANDNPS  X4, X3
	MOVO    X15, X6
	ANDPS   X1, X6
	ORPS    X6, X3
	SUBPS   X13, X2
	MULPS   X12, X2
	SUBPS   X13, X3
	MULPS   X12, X3
	MOVQ    R8, X4
	PSHUFD  $0, X4, X4
	MOVOU   dispIdx<>(SB), X5
	PADDL   X5, X4
	CVTPL2PS X4, X4
	ADDPS   X13, X4
	ADDPS   X2, X4
	MOVQ    R9, X5
	PSHUFD  $0, X5, X5
	CVTPL2PS X5, X5
	ADDPS   X13, X5
	ADDPS   X3, X5
	FLOOR4(X4)
	FLOOR4(X5)
	GATHER(0, dskip0, dnext0)
	GATHER(4, dskip1, dnext1)
	GATHER(8, dskip2, dnext2)
	GATHER(12, dskip3, dnext3)
	ADDQ    $16, SI
	ADDQ    $16, DI
	ADDQ    $4, R8
	SUBQ    $4, CX
	JGE     dloop
ddone:
	RET

// Channel off of d (X0) times the light's color at R13, cut to 0..255,
// rounded half away from zero, into the pixel at DI.
#define DCHAN(off) \
	MOVSD   X0, X1; \
	MULSD   (off*8)(R13), X1; \
	MAXSD   X10, X1; \
	MINSD   X11, X1; \
	CVTTSD2SQ X1, AX; \
	CVTSQ2SD AX, X2; \
	SUBSD   X2, X1; \
	ADDSD   X1, X1; \
	CVTTSD2SQ X1, BX; \
	ADDQ    BX, AX; \
	MOVB    AX, off(DI)

// (X4, X5, X6) made a unit long, or 0 if it is 0; X7 and X2 are scratch.
#define UNIT3(div, done) \
	MOVSD   X4, X7; \
	MULSD   X7, X7; \
	MOVSD   X5, X2; \
	MULSD   X2, X2; \
	ADDSD   X2, X7; \
	MOVSD   X6, X2; \
	MULSD   X2, X2; \
	ADDSD   X2, X7; \
	SQRTSD  X7, X7; \
	MOVQ    X7, AX; \
	TESTQ   AX, AX; \
	JNZ     div; \
	XORPD   X4, X4; \
	XORPD   X5, X5; \
	XORPD   X6, X6; \
	JMP     done; \
div:; \
	DIVSD   X7, X4; \
	DIVSD   X7, X5; \
	DIVSD   X7, X6; \
done:

// func light1(out, src *byte, n, stride, x, y int, ss, kc, ox, oy float64, l, lc *[3]float64, flags uint32, e int)
TEXT ·light1(SB), NOSPLIT, $0-112
	MOVQ    out+0(FP), DI
	MOVQ    src+8(FP), SI
	MOVQ    n+16(FP), CX
	MOVQ    stride+24(FP), R8
	MOVQ    x+32(FP), R9
	MOVQ    l+80(FP), R12
	MOVQ    lc+88(FP), R13
	MOVSD   ss+48(FP), X8
	MOVSD   kc+56(FP), X9
	XORPD   X10, X10
	MOVQ    $0x406fe00000000000, AX
	MOVQ    AX, X11
	MOVQ    $0x3fe0000000000000, AX
	MOVQ    AX, X12
	MOVQ    $0x3fc0000000000000, AX
	MOVQ    AX, X13
	MOVQ    $0x8000000000000000, AX
	MOVQ    AX, X14
	MOVQ    $0x3ff0000000000000, AX
	MOVQ    AX, X15
	TESTQ   CX, CX
	JLE     lfdone
lfpixel:
	MOVBLZX 3(SI), AX
	MOVBLZX 11(SI), BX
	MOVQ    BX, DX
	SUBQ    AX, DX
	NEGQ    AX
	SUBQ    BX, AX
	MOVBLZX 7(SI), BX
	SHLQ    $1, BX
	SUBQ    BX, AX
	LEAQ    (SI)(R8*1), R10
	MOVBLZX 11(R10), BX
	MOVBLZX 3(R10), R11
	SUBQ    R11, BX
	SHLQ    $1, BX
	ADDQ    BX, DX
	MOVBLZX 7(R10), R14
	ADDQ    R8, R10
	MOVBLZX 11(R10), BX
	MOVBLZX 3(R10), R11
	ADDQ    BX, DX
	SUBQ    R11, DX
	ADDQ    BX, AX
	ADDQ    R11, AX
	MOVBLZX 7(R10), BX
	SHLQ    $1, BX
	ADDQ    BX, AX
	SHLQ    $1, DX
	CVTSQ2SD DX, X0
	MULSD   X13, X0
	SHLQ    $1, AX
	CVTSQ2SD AX, X1
	MULSD   X13, X1
	MULSD   X8, X0
	XORPD   X14, X0
	MULSD   X8, X1
	XORPD   X14, X1
	MOVSD   X0, X2
	MULSD   X2, X2
	MOVSD   X1, X3
	MULSD   X3, X3
	ADDSD   X3, X2
	ADDSD   X15, X2
	SQRTSD  X2, X2
	DIVSD   X2, X0
	DIVSD   X2, X1
	MOVSD   X15, X3
	DIVSD   X2, X3
	MOVSD   0(R12), X4
	MOVSD   8(R12), X5
	MOVSD   16(R12), X6
	TESTL   $1, flags+96(FP)
	JZ      lfhalf
	CVTSQ2SD R9, X7
	ADDSD   X12, X7
	SUBSD   ox+64(FP), X7
	SUBSD   X7, X4
	MOVQ    y+40(FP), AX
	CVTSQ2SD AX, X7
	ADDSD   X12, X7
	SUBSD   oy+72(FP), X7
	SUBSD   X7, X5
	CVTSQ2SD R14, X7
	MULSD   X8, X7
	SUBSD   X7, X6
	UNIT3(lfdiv, lfhalf)
	TESTL   $2, flags+96(FP)
	JZ      lfdot
	ADDSD   X15, X6
	UNIT3(lfdiv2, lfhdone)
lfdot:
	MULSD   X4, X0
	MULSD   X5, X1
	MULSD   X6, X3
	ADDSD   X1, X0
	ADDSD   X3, X0
	TESTL   $2, flags+96(FP)
	JZ      lfkc
	// max(X0, 0) to the power e as math.Pow takes it: x1·2^xe its
	// mantissa and exponent, squared down the bits of e into a1·2^ae.
	// A result under 2^-1022 makes every channel 0 and is taken as 0.
	MAXSD   X10, X0
	MOVQ    X0, AX
	MOVQ    $0x0010000000000000, BX
	CMPQ    AX, BX
	JLT     lfzero
	MOVQ    AX, R10
	SHRQ    $52, R10
	SUBQ    $1022, R10
	MOVQ    $0x000fffffffffffff, BX
	ANDQ    BX, AX
	MOVQ    $0x3fe0000000000000, BX
	ORQ     BX, AX
	MOVQ    AX, X1
	MOVSD   X15, X2
	XORQ    R11, R11
	MOVQ    e+104(FP), DX
lfpow:
	TESTQ   DX, DX
	JZ      lfldexp
	CMPQ    R10, $-4096
	JLT     lfzero
	TESTQ   $1, DX
	JZ      lfsq
	MULSD   X1, X2
	ADDQ    R10, R11
lfsq:
	MULSD   X1, X1
	SHLQ    $1, R10
	UCOMISD X12, X1
	JCC     lfnext
	ADDSD   X1, X1
	DECQ    R10
lfnext:
	SHRQ    $1, DX
	JMP     lfpow
lfldexp:
	MOVQ    X2, AX
	MOVQ    AX, BX
	SHRQ    $52, BX
	ADDQ    R11, BX
	CMPQ    BX, $1
	JLT     lfzero
	SHLQ    $52, R11
	ADDQ    R11, AX
	MOVQ    AX, X0
	JMP     lfkc
lfzero:
	XORPD   X0, X0
lfkc:
	MULSD   X9, X0
	DCHAN(0)
	DCHAN(1)
	DCHAN(2)
	MOVB    $255, 3(DI)
	TESTL   $2, flags+96(FP)
	JZ      lfnextpx
	MOVBLZX 0(DI), AX
	MOVBLZX 1(DI), BX
	CMPL    BX, AX
	CMOVLHI BX, AX
	MOVBLZX 2(DI), BX
	CMPL    BX, AX
	CMOVLHI BX, AX
	MOVB    AX, 3(DI)
lfnextpx:
	ADDQ    $4, DI
	ADDQ    $4, SI
	INCQ    R9
	DECQ    CX
	JNZ     lfpixel
lfdone:
	RET

DATA blendBias<>+0(SB)/8, $0xffff807fffff807f
DATA blendBias<>+8(SB)/8, $0xffff807fffff807f
GLOBL blendBias<>(SB), RODATA|NOPTR, $16
DATA blendFlip<>+0(SB)/8, $0x8000800080008000
DATA blendFlip<>+8(SB)/8, $0x8000800080008000
GLOBL blendFlip<>(SB), RODATA|NOPTR, $16
DATA blend8081<>+0(SB)/8, $0x8081808180818081
DATA blend8081<>+8(SB)/8, $0x8081808180818081
GLOBL blend8081<>(SB), RODATA|NOPTR, $16
DATA blend127<>+0(SB)/8, $0x0000007f0000007f
DATA blend127<>+8(SB)/8, $0x0000007f0000007f
GLOBL blend127<>(SB), RODATA|NOPTR, $16
DATA blendRGB<>+0(SB)/8, $0x00ffffff00ffffff
DATA blendRGB<>+8(SB)/8, $0x00ffffff00ffffff
GLOBL blendRGB<>(SB), RODATA|NOPTR, $16

// One pixel's four sums into S from C, its channels as (cs, cb) word
// pairs: C times the weights (255 + F·ab + G·cb, 255 + H·as), plus M
// times max(C times (V·ab, −V·as), 0). X1 and X2 are scratch.
#define BLEND1(C, S) \
	PSHUFD  $0xff, C, X1; \
	PSHUFLW $0xb1, X1, X1; \
	PSHUFHW $0xb1, X1, X1; \
	MOVO    C, X2; \
	PSRLL   $16, X2; \
	PMULLW  X11, X2; \
	MOVO    X1, S; \
	PMULLW  X10, S; \
	PADDW   X2, S; \
	PADDW   X13, S; \
	PMADDWL C, S; \
	PMULLW  X12, X1; \
	PMADDWL C, X1; \
	MOVO    X1, X2; \
	PSRAL   $31, X2; \
	PANDN   X1, X2; \
	PSLLL   X14, X2; \
	PXOR    X15, X2; \
	PSUBL   X15, X2; \
	PADDL   X2, S

// func feBlend4(out, a, b *byte, n int, k *[10]int32)
TEXT ·feBlend4(SB), NOSPLIT, $0-40
	MOVQ    out+0(FP), DI
	MOVQ    a+8(FP), SI
	MOVQ    b+16(FP), DX
	MOVQ    n+24(FP), CX
	MOVQ    k+32(FP), AX
	MOVL    20(AX), BX
	MOVQ    BX, X10
	PSHUFD  $0, X10, X10
	MOVL    24(AX), BX
	MOVQ    BX, X11
	PSHUFD  $0, X11, X11
	MOVL    28(AX), BX
	MOVQ    BX, X12
	PSHUFD  $0, X12, X12
	MOVL    32(AX), BX
	MOVQ    BX, X14
	MOVL    36(AX), BX
	MOVQ    BX, X15
	PSHUFD  $0, X15, X15
	MOVL    $0x00ff00ff, BX
	MOVQ    BX, X13
	PSHUFD  $0, X13, X13
	PXOR    X7, X7
	SUBQ    $4, CX
	JLT     bdone
bloop:
	MOVOU   (SI), X8
	MOVOU   (DX), X9
	MOVO    X8, X6
	PUNPCKLBW X9, X6
	MOVO    X6, X0
	PUNPCKLBW X7, X0
	BLEND1(X0, X4)
	PUNPCKHBW X7, X6
	BLEND1(X6, X5)
	MOVOU   blendBias<>(SB), X0
	PADDL   X0, X4
	PADDL   X0, X5
	PACKSSLW X5, X4
	MOVO    X8, X6
	PUNPCKHBW X9, X6
	MOVO    X6, X0
	PUNPCKLBW X7, X0
	BLEND1(X0, X3)
	PUNPCKHBW X7, X6
	BLEND1(X6, X5)
	MOVOU   blendBias<>(SB), X0
	PADDL   X0, X3
	PADDL   X0, X5
	PACKSSLW X5, X3
	MOVOU   blendFlip<>(SB), X0
	PXOR    X0, X4
	PXOR    X0, X3
	MOVOU   blend8081<>(SB), X0
	PMULHUW X0, X4
	PMULHUW X0, X3
	PSRLW   $7, X4
	PSRLW   $7, X3
	PACKUSWB X3, X4
	PSRLL   $24, X8
	PSRLL   $24, X9
	MOVO    X8, X1
	PMULLW  X9, X1
	MOVOU   blend127<>(SB), X2
	PADDL   X2, X1
	PMULHUW X0, X1
	PSRLW   $7, X1
	PADDL   X9, X8
	PSUBL   X1, X8
	PSLLL   $24, X8
	MOVOU   blendRGB<>(SB), X2
	PAND    X2, X4
	POR     X8, X4
	MOVOU   X4, (DI)
	ADDQ    $16, SI
	ADDQ    $16, DX
	ADDQ    $16, DI
	SUBQ    $4, CX
	JGE     bloop
bdone:
	RET

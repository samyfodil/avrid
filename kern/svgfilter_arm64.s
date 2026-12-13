#include "textflag.h"

#define MORPH_RUN(OP, loop, pick, store) \
loop:; \
	FMOVS   (R2), F1; \
	CBNZ    R5, pick; \
	FMOVS   F1, F0; \
	MOVD    R6, R5; \
	B       store; \
pick:; \
	OP      V1.B8, V0.B8, V0.B8; \
	SUB     $1, R5; \
store:; \
	FMOVS   F0, (R0); \
	ADD     R1, R0; \
	ADD     R3, R2; \
	SUBS    $1, R4; \
	BNE     loop; \
	RET

// func morphRun(dst *byte, dstep int, src *byte, sstep int, n, c, k int, dilate uint32)
TEXT ·morphRun(SB), NOSPLIT, $0-60
	MOVD    dst+0(FP), R0
	MOVD    dstep+8(FP), R1
	MOVD    src+16(FP), R2
	MOVD    sstep+24(FP), R3
	MOVD    n+32(FP), R4
	MOVD    c+40(FP), R5
	MOVD    k+48(FP), R6
	MOVWU   dilate+56(FP), R7
	CMP     $0, R4
	BLE     done
	SUB     $1, R6
	SUB     R1, R0, R8
	FMOVS   (R8), F0
	CBZ     R7, erode
	MORPH_RUN(VUMAX, dloop, dpick, dstore)
erode:
	MORPH_RUN(VUMIN, eloop, epick, estore)
done:
	RET

#define MORPH_PICK(OP, block, strided, one, next) \
	CMP     $4, R4; \
	BLT     one; \
block:; \
	VLD1.P  16(R2), [V0.B16]; \
	VLD1.P  16(R3), [V1.B16]; \
	OP      V1.B16, V0.B16, V0.B16; \
	CMP     $4, R1; \
	BNE     strided; \
	VST1.P  [V0.B16], 16(R0); \
	B       next; \
strided:; \
	VMOV    V0.S[0], R6; \
	MOVW    R6, (R0); \
	ADD     R1, R0; \
	VMOV    V0.S[1], R6; \
	MOVW    R6, (R0); \
	ADD     R1, R0; \
	VMOV    V0.S[2], R6; \
	MOVW    R6, (R0); \
	ADD     R1, R0; \
	VMOV    V0.S[3], R6; \
	MOVW    R6, (R0); \
	ADD     R1, R0; \
next:; \
	SUB     $4, R4; \
	CMP     $4, R4; \
	BGE     block; \
one:; \
	CBZ     R4, pdone; \
	FMOVS.P 4(R2), F0; \
	FMOVS.P 4(R3), F1; \
	OP      V1.B8, V0.B8, V0.B8; \
	FMOVS   F0, (R0); \
	ADD     R1, R0; \
	SUB     $1, R4; \
	B       one

// func morphPick(dst *byte, dstep int, a, b *byte, n int, dilate uint32)
TEXT ·morphPick(SB), NOSPLIT, $0-44
	MOVD    dst+0(FP), R0
	MOVD    dstep+8(FP), R1
	MOVD    a+16(FP), R2
	MOVD    b+24(FP), R3
	MOVD    n+32(FP), R4
	MOVWU   dilate+40(FP), R5
	CMP     $0, R4
	BLE     pdone
	CBZ     R5, erode
	MORPH_PICK(VUMAX, dblock, dstrided, done1, dnext)
erode:
	MORPH_PICK(VUMIN, eblock, estrided, eone, enext)
pdone:
	RET

// Channels lo and hi of the pixel at R as doubles in V (F its scalar
// name), from table R5.
#define UNIT2(R, lo, hi, V, F) \
	MOVBU   lo(R), R8; \
	MOVBU   hi(R), R9; \
	FMOVD   (R5)(R8<<3), F; \
	FMOVD   (R5)(R9<<3), F7; \
	VMOV    V7.D[0], V.D[1]

// k1·x·y + k2·x + k3·y + k4 into V, cut to 0..1, with x in VA, y in VB.
#define ARITH(VA, VB, V) \
	VFMUL   VA.D2, V16.D2, V.D2; \
	VFMUL   VB.D2, V.D2, V.D2; \
	VFMUL   VA.D2, V17.D2, V6.D2; \
	VFADD   V6.D2, V.D2, V.D2; \
	VFMUL   VB.D2, V18.D2, V6.D2; \
	VFADD   V6.D2, V.D2, V.D2; \
	VFADD   V19.D2, V.D2, V.D2; \
	VFMAX   V20.D2, V.D2, V.D2; \
	VFMIN   V21.D2, V.D2, V.D2

// V, 0..255, rounded half away from zero to two quadwords: its
// truncation, plus 1 where twice what that drops reaches 1. VS is
// scratch.
#define ROUND2(V, VS) \
	VFRINTZ V.D2, VS.D2; \
	VFSUB   VS.D2, V.D2, V.D2; \
	VFADD   V.D2, V.D2, V.D2; \
	VFCVTZU V.D2, V.D2; \
	VFCVTZU VS.D2, VS.D2; \
	VADD    VS.D2, V.D2, V.D2

// func arithmetic4(out, a, b *byte, n int, k *[4]float64, t *[256]float64)
TEXT ·arithmetic4(SB), NOSPLIT, $0-48
	MOVD    out+0(FP), R0
	MOVD    a+8(FP), R1
	MOVD    b+16(FP), R2
	MOVD    n+24(FP), R3
	MOVD    k+32(FP), R4
	MOVD    t+40(FP), R5
	MOVD    0(R4), R8
	VDUP    R8, V16.D2
	MOVD    8(R4), R8
	VDUP    R8, V17.D2
	MOVD    16(R4), R8
	VDUP    R8, V18.D2
	MOVD    24(R4), R8
	VDUP    R8, V19.D2
	VEOR    V20.B16, V20.B16, V20.B16
	MOVD    $0x3ff0000000000000, R8
	VDUP    R8, V21.D2
	MOVD    $0x406fe00000000000, R8
	VDUP    R8, V22.D2
	CMP     $0, R3
	BLE     adone
aloop:
	UNIT2(R1, 0, 1, V0, F0)
	UNIT2(R1, 2, 3, V1, F1)
	UNIT2(R2, 0, 1, V2, F2)
	UNIT2(R2, 2, 3, V3, F3)
	ARITH(V0, V2, V4)
	ARITH(V1, V3, V5)
	VDUP    V5.D[1], V6.D2
	VFMIN   V6.D2, V4.D2, V4.D2
	VFMIN   V6.D2, V5.D2, V5.D2
	VFMUL   V22.D2, V4.D2, V4.D2
	VFMUL   V22.D2, V5.D2, V5.D2
	ROUND2(V4, V7)
	ROUND2(V5, V7)
	VUZP1   V5.S4, V4.S4, V4.S4
	VXTN    V4.S4, V4.H4
	VXTN    V4.H8, V4.B8
	FMOVS   F4, (R0)
	ADD     $4, R1
	ADD     $4, R2
	ADD     $4, R0
	SUBS    $1, R3
	BNE     aloop
adone:
	RET

// func convolve4(out, src, pre *byte, n, stride, ow, oh int, k *float32, div, bias float64, straight uint32)
TEXT ·convolve4(SB), NOSPLIT, $0-84
	MOVD    out+0(FP), R0
	MOVD    src+8(FP), R1
	MOVD    pre+16(FP), R2
	MOVD    n+24(FP), R3
	MOVD    stride+32(FP), R4
	MOVD    ow+40(FP), R5
	MOVD    oh+48(FP), R6
	MOVD    k+56(FP), R7
	MOVD    div+64(FP), R14
	VDUP    R14, V6.D2
	MOVD    bias+72(FP), R14
	VDUP    R14, V7.D2
	MOVWU   straight+80(FP), R13
	VEOR    V8.B16, V8.B16, V8.B16
	MOVD    $0x406fe00000000000, R14
	VDUP    R14, V9.D2
	MOVD    $127, R14
	VDUP    R14, V11.S4
	MOVD    $0x8081, R14
	VDUP    R14, V12.S4
	CMP     $0, R3
	BLE     cdone
pixel:
	VEOR    V0.B16, V0.B16, V0.B16
	VEOR    V1.B16, V1.B16, V1.B16
	MOVD    R7, R8
	MOVD    R1, R11
	MOVD    R6, R9
row:
	MOVD    R11, R12
	MOVD    R5, R10
tap:
	FMOVS.P 4(R12), F2
	VUXTL   V2.B8, V2.H8
	VUXTL   V2.H4, V2.S4
	VUXTL   V2.S2, V3.D2
	VUXTL2  V2.S4, V4.D2
	VUCVTF  V3.D2, V3.D2
	VUCVTF  V4.D2, V4.D2
	FMOVS.P 4(R8), F5
	FCVTSD  F5, F5
	VDUP    V5.D[0], V5.D2
	VFMUL   V5.D2, V3.D2, V3.D2
	VFMUL   V5.D2, V4.D2, V4.D2
	VFADD   V3.D2, V0.D2, V0.D2
	VFADD   V4.D2, V1.D2, V1.D2
	SUBS    $1, R10
	BNE     tap
	ADD     R4, R11
	SUBS    $1, R9
	BNE     row
	VFDIV   V6.D2, V0.D2, V0.D2
	VFDIV   V6.D2, V1.D2, V1.D2
	VFADD   V7.D2, V0.D2, V0.D2
	VFADD   V7.D2, V1.D2, V1.D2
	VFMAX   V8.D2, V0.D2, V0.D2
	VFMAX   V8.D2, V1.D2, V1.D2
	VFMIN   V9.D2, V0.D2, V0.D2
	VFMIN   V9.D2, V1.D2, V1.D2
	ROUND2(V0, V10)
	ROUND2(V1, V10)
	VUZP1   V1.S4, V0.S4, V0.S4
	CBNZ    R13, strt
	VDUP    V0.S[3], V2.S4
	VUMIN   V2.S4, V0.S4, V0.S4
	B       pack
strt:
	MOVBU   3(R2), R14
	VDUP    R14, V2.S4
	VMUL    V2.S4, V0.S4, V0.S4
	VADD    V11.S4, V0.S4, V0.S4
	VMUL    V12.S4, V0.S4, V0.S4
	VUSHR   $23, V0.S4, V0.S4
	VMOV    R14, V0.S[3]
pack:
	VXTN    V0.S4, V0.H4
	VXTN    V0.H8, V0.B8
	FMOVS   F0, (R0)
	ADD     $4, R0
	ADD     $4, R1
	ADD     $4, R2
	SUBS    $1, R3
	BNE     pixel
cdone:
	RET

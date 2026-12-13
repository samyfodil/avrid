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

// The lattice cell of coordinate F: its corner into R, the offset from
// it into FR, by flooring t = F cut to ±1e15 (F16, F17), plus 4096 (F18).
#define CELL(F, R, FR) \
	FMAXD   F16, F, F6; \
	FMIND   F17, F6, F6; \
	FADDD   F18, F6, F6; \
	FRINTMD F6, F7; \
	FCVTZSD F7, R; \
	FSUBD   F7, F6, FR

// The s-curve of FR into FS, with 3 in F20.
#define SCURVE(FR, FS) \
	FMULD   FR, FR, FS; \
	FADDD   FR, FR, F6; \
	FSUBD   F6, F20, F6; \
	FMULD   F6, FS, FS

// One octave's noise for two channels, from gradient offset off, by
// lerping the corners' dot products, its absolute value unless fractal
// (V15), over the ratio (V14), into SUM.
#define HALF(off, SUM) \
	FMOVQ   off(R13), F6; \
	VFMUL   V0.D2, V6.D2, V6.D2; \
	FMOVQ   off+32(R13), F7; \
	VFMUL   V2.D2, V7.D2, V7.D2; \
	VFADD   V7.D2, V6.D2, V6.D2; \
	FMOVQ   off(R14), F7; \
	VFMUL   V1.D2, V7.D2, V7.D2; \
	FMOVQ   off+32(R14), F8; \
	VFMUL   V2.D2, V8.D2, V8.D2; \
	VFADD   V8.D2, V7.D2, V7.D2; \
	VFSUB   V6.D2, V7.D2, V7.D2; \
	VFMUL   V4.D2, V7.D2, V7.D2; \
	VFADD   V7.D2, V6.D2, V6.D2; \
	FMOVQ   off(R15), F7; \
	VFMUL   V0.D2, V7.D2, V7.D2; \
	FMOVQ   off+32(R15), F8; \
	VFMUL   V3.D2, V8.D2, V8.D2; \
	VFADD   V8.D2, V7.D2, V7.D2; \
	FMOVQ   off(R16), F8; \
	VFMUL   V1.D2, V8.D2, V8.D2; \
	FMOVQ   off+32(R16), F9; \
	VFMUL   V3.D2, V9.D2, V9.D2; \
	VFADD   V9.D2, V8.D2, V8.D2; \
	VFSUB   V7.D2, V8.D2, V8.D2; \
	VFMUL   V4.D2, V8.D2, V8.D2; \
	VFADD   V8.D2, V7.D2, V7.D2; \
	VFSUB   V6.D2, V7.D2, V7.D2; \
	VFMUL   V5.D2, V7.D2, V7.D2; \
	VFADD   V7.D2, V6.D2, V6.D2; \
	VAND    V15.B16, V6.B16, V6.B16; \
	VFDIV   V14.D2, V6.D2, V6.D2; \
	VFADD   V6.D2, SUM.D2, SUM.D2

// func turbRow(out *byte, n, x int, ox, py float64, lat *int32, grad *float64, fx, fy float64, octaves int, flags uint32, st *[4]int)
TEXT ·turbRow(SB), NOSPLIT, $0-96
	MOVD    out+0(FP), R0
	MOVD    n+8(FP), R1
	MOVD    x+16(FP), R2
	MOVD    lat+40(FP), R3
	MOVD    grad+48(FP), R4
	MOVD    octaves+72(FP), R5
	MOVWU   flags+80(FP), R6
	MOVD    st+88(FP), R7
	MOVD    $0x7fffffffffffffff, R8
	TBZ     $0, R6, tmask
	MOVD    $-1, R8
tmask:
	VDUP    R8, V15.D2
	MOVD    $0xc30c6bf526340000, R8
	FMOVD   R8, F16
	MOVD    $0x430c6bf526340000, R8
	FMOVD   R8, F17
	MOVD    $0x40b0000000000000, R8
	FMOVD   R8, F18
	MOVD    $0x3ff0000000000000, R8
	VDUP    R8, V19.D2
	MOVD    $0x4008000000000000, R8
	FMOVD   R8, F20
	MOVD    $0x4000000000000000, R8
	VDUP    R8, V21.D2
	VEOR    V22.B16, V22.B16, V22.B16
	MOVD    $-1, R8
	VDUP    R8, V23.S4
	VMOV    ZR, V23.S[3]
	VEOR    V24.B16, V24.B16, V24.B16
	MOVD    $0x3f800000, R8
	VMOV    R8, V24.S[3]
	MOVD    $0x437f0000, R8
	VDUP    R8, V25.S4
	MOVD    $0x3f000000, R8
	VDUP    R8, V26.S4
	CMP     $0, R1
	BLE     tdone
tpixel:
	SCVTFD  R2, F12
	FMOVD   ox+24(FP), F6
	FSUBD   F6, F12, F12
	FMOVD   fx+56(FP), F6
	FMULD   F6, F12, F12
	FMOVD   py+32(FP), F13
	FMOVD   fy+64(FP), F6
	FMULD   F6, F13, F13
	VEOR    V10.B16, V10.B16, V10.B16
	VEOR    V11.B16, V11.B16, V11.B16
	VMOV    V19.B16, V14.B16
	MOVD    0(R7), R19
	MOVD    8(R7), R20
	MOVD    16(R7), R21
	MOVD    24(R7), R22
	MOVD    $0, R8
	CMP     R5, R8
	BGE     tsum
toct:
	CELL(F12, R9, F0)
	CELL(F13, R10, F2)
	FSUBD   F19, F0, F1
	FSUBD   F19, F2, F3
	SCURVE(F0, F4)
	SCURVE(F2, F5)
	VDUP    V0.D[0], V0.D2
	VDUP    V1.D[0], V1.D2
	VDUP    V2.D[0], V2.D2
	VDUP    V3.D[0], V3.D2
	VDUP    V4.D[0], V4.D2
	VDUP    V5.D[0], V5.D2
	ADD     $1, R9, R11
	ADD     $1, R10, R12
	TBZ     $1, R6, tcorners
	SUB     R19, R9, R13
	CMP     R21, R9
	CSEL    GE, R13, R9, R9
	SUB     R19, R11, R13
	CMP     R21, R11
	CSEL    GE, R13, R11, R11
	SUB     R20, R10, R13
	CMP     R22, R10
	CSEL    GE, R13, R10, R10
	SUB     R20, R12, R13
	CMP     R22, R12
	CSEL    GE, R13, R12, R12
tcorners:
	AND     $255, R9
	AND     $255, R10
	AND     $255, R11
	AND     $255, R12
	MOVWU   (R3)(R9<<2), R9
	MOVWU   (R3)(R11<<2), R11
	ADD     R9, R10, R13
	MOVWU   (R3)(R13<<2), R13
	ADD     R11, R10, R14
	MOVWU   (R3)(R14<<2), R14
	ADD     R9, R12, R15
	MOVWU   (R3)(R15<<2), R15
	ADD     R11, R12, R16
	MOVWU   (R3)(R16<<2), R16
	ADD     R13<<6, R4, R13
	ADD     R14<<6, R4, R14
	ADD     R15<<6, R4, R15
	ADD     R16<<6, R4, R16
	HALF(0, V10)
	HALF(16, V11)
	FADDD   F12, F12, F12
	FADDD   F13, F13, F13
	VFADD   V14.D2, V14.D2, V14.D2
	ADD     R19, R19, R19
	ADD     R20, R20, R20
	ADD     R21, R21, R21
	SUB     $4096, R21, R21
	ADD     R22, R22, R22
	SUB     $4096, R22, R22
	ADD     $1, R8
	CMP     R5, R8
	BLT     toct
tsum:
	TBZ     $0, R6, tclamp
	VFADD   V19.D2, V10.D2, V10.D2
	VFADD   V19.D2, V11.D2, V11.D2
	VFDIV   V21.D2, V10.D2, V10.D2
	VFDIV   V21.D2, V11.D2, V11.D2
tclamp:
	VFMAX   V22.D2, V10.D2, V10.D2
	VFMAX   V22.D2, V11.D2, V11.D2
	VFMIN   V19.D2, V10.D2, V10.D2
	VFMIN   V19.D2, V11.D2, V11.D2
	VFCVTN  V10.D2, V6.S2
	VFCVTN2 V11.D2, V6.S4
	VDUP    V6.S[3], V7.S4
	VAND    V23.B16, V7.B16, V7.B16
	VORR    V24.B16, V7.B16, V7.B16
	VFMUL   V7.S4, V6.S4, V6.S4
	VFMUL   V25.S4, V6.S4, V6.S4
	VFADD   V26.S4, V6.S4, V6.S4
	VFCVTZU V6.S4, V6.S4
	VXTN    V6.S4, V6.H4
	VXTN    V6.H8, V6.B8
	FMOVS   F6, (R0)
	ADD     $4, R0
	ADD     $1, R2
	SUBS    $1, R1
	BNE     tpixel
tdone:
	RET

// Halfwords V over 255, rounded down, saturating: (V + V>>8 + 1) >> 8,
// with 1s in V26.
#define DIV255(V) \
	VUSHR   $8, V.H8, V6.H8; \
	VUQADD  V6.H8, V.H8, V.H8; \
	VUQADD  V26.H8, V.H8, V.H8; \
	VUSHR   $8, V.H8, V.H8

// func porterDuff4(out, a, b *byte, n int, ma, ca, mb, cb uint32)
TEXT ·porterDuff4(SB), NOSPLIT, $0-48
	MOVD    out+0(FP), R0
	MOVD    a+8(FP), R1
	MOVD    b+16(FP), R2
	MOVD    n+24(FP), R3
	MOVWU   ma+32(FP), R4
	VDUP    R4, V20.B16
	MOVWU   ca+36(FP), R4
	VDUP    R4, V21.B16
	MOVWU   mb+40(FP), R4
	VDUP    R4, V22.B16
	MOVWU   cb+44(FP), R4
	VDUP    R4, V23.B16
	MOVD    $0x01010101, R4
	VDUP    R4, V24.S4
	MOVD    $127, R4
	VDUP    R4, V25.H8
	MOVD    $1, R4
	VDUP    R4, V26.H8
	SUBS    $4, R3
	BLT     pddone
pdloop:
	VLD1.P  16(R1), [V0.B16]
	VLD1.P  16(R2), [V1.B16]
	VUSHR   $24, V1.S4, V2.S4
	VMUL    V24.S4, V2.S4, V2.S4
	VAND    V20.B16, V2.B16, V2.B16
	VEOR    V21.B16, V2.B16, V2.B16
	VUSHR   $24, V0.S4, V3.S4
	VMUL    V24.S4, V3.S4, V3.S4
	VAND    V22.B16, V3.B16, V3.B16
	VEOR    V23.B16, V3.B16, V3.B16
	VUMULL  V2.B8, V0.B8, V4.H8
	VUMULL2 V2.B16, V0.B16, V5.H8
	VUMULL  V3.B8, V1.B8, V6.H8
	VUMULL2 V3.B16, V1.B16, V7.H8
	VUQADD  V6.H8, V4.H8, V4.H8
	VUQADD  V7.H8, V5.H8, V5.H8
	VUQADD  V25.H8, V4.H8, V4.H8
	VUQADD  V25.H8, V5.H8, V5.H8
	DIV255(V4)
	DIV255(V5)
	VUZP1   V5.B16, V4.B16, V4.B16
	VST1.P  [V4.B16], 16(R0)
	SUBS    $4, R3
	BGE     pdloop
pddone:
	RET

// Color channel off of the pixel at R0 made straight by recip R8 with
// half the alpha in R9, cut to 255 (R12), looked up in table T, and
// premultiplied by the alpha looked up, R10, rounding (0x8081 in R13).
#define TCHAN(off, T) \
	MOVBU   off(R0), R4; \
	LSL     $8, R4, R5; \
	SUB     R4, R5, R4; \
	ADD     R9, R4, R4; \
	MUL     R8, R4, R4; \
	LSR     $32, R4, R4; \
	CMP     $255, R4; \
	CSEL    GT, R12, R4, R4; \
	MOVBU   (T)(R4), R4; \
	MUL     R10, R4, R4; \
	ADD     $127, R4, R4; \
	MUL     R13, R4, R4; \
	LSR     $23, R4, R4; \
	MOVB    R4, off(R0)

// func transfer1(b *byte, n int, lut *[1024]byte, r *[256]uint64)
TEXT ·transfer1(SB), NOSPLIT, $0-32
	MOVD    b+0(FP), R0
	MOVD    n+8(FP), R2
	MOVD    lut+16(FP), R1
	MOVD    r+24(FP), R3
	ADD     $256, R1, R14
	ADD     $512, R1, R15
	ADD     $768, R1, R16
	MOVD    $255, R12
	MOVD    $0x8081, R13
	CMP     $0, R2
	BLE     tfdone
tfloop:
	MOVBU   3(R0), R6
	MOVD    (R3)(R6<<3), R8
	LSR     $1, R6, R9
	MOVBU   (R16)(R6), R10
	TCHAN(0, R1)
	TCHAN(1, R14)
	TCHAN(2, R15)
	MOVB    R10, 3(R0)
	ADD     $4, R0
	SUBS    $1, R2
	BNE     tfloop
tfdone:
	RET

// Lane i's source pixel, from ints V4 (x) and V5 (y), into out at off,
// or 0 off src.
#define GATHER(i, off, skip, next) \
	VMOV    V4.S[i], R6; \
	VMOV    V5.S[i], R7; \
	CMP     R10, R6; \
	BHS     skip; \
	CMP     R11, R7; \
	BHS     skip; \
	MUL     R12, R7, R7; \
	ADD     R6<<2, R7, R7; \
	MOVWU   (R2)(R7), R8; \
	MOVW    R8, off(R0); \
	B       next; \
skip:; \
	MOVW    ZR, off(R0); \
next:

// func displace4(out, m, src *byte, n, x, y, w, h int, scale float32, xc, yc int)
TEXT ·displace4(SB), NOSPLIT, $0-88
	MOVD    out+0(FP), R0
	MOVD    m+8(FP), R1
	MOVD    src+16(FP), R2
	MOVD    n+24(FP), R3
	MOVD    x+32(FP), R4
	MOVD    y+40(FP), R5
	MOVD    w+48(FP), R10
	MOVD    h+56(FP), R11
	LSL     $2, R10, R12
	MOVD    $0x3b808081, R8
	VDUP    R8, V16.S4
	MOVD    $0x3f000000, R8
	VDUP    R8, V17.S4
	FMOVS   scale+64(FP), F18
	VDUP    V18.S[0], V18.S4
	MOVD    $0xcb800000, R8
	VDUP    R8, V19.S4
	MOVD    $0x4b800000, R8
	VDUP    R8, V20.S4
	// Table indexes picking each pixel's channel xc (V21) and yc (V22)
	// into the low byte of its lane.
	MOVD    $0x0000000400000000, R8
	VMOV    R8, V23.D[0]
	MOVD    $0x0000000c00000008, R8
	VMOV    R8, V23.D[1]
	MOVD    xc+72(FP), R8
	ORR     $0xffffff00, R8, R9
	VDUP    R9, V21.S4
	VADD    V23.S4, V21.S4, V21.S4
	CMP     $3, R8
	CSETM   EQ, R9
	VDUP    R9, V24.S4
	MOVD    yc+80(FP), R8
	ORR     $0xffffff00, R8, R9
	VDUP    R9, V22.S4
	VADD    V23.S4, V22.S4, V22.S4
	CMP     $3, R8
	CSETM   EQ, R9
	VDUP    R9, V25.S4
	// Lane offsets of x, 0..3.
	MOVD    $0x0000000100000000, R8
	VMOV    R8, V26.D[0]
	MOVD    $0x0000000300000002, R8
	VMOV    R8, V26.D[1]
	SCVTFWS R5, F27
	VDUP    V27.S[0], V27.S4
	VFADD   V17.S4, V27.S4, V27.S4
	SUBS    $4, R3
	BLT     ddone
dloop:
	VLD1.P  16(R1), [V0.B16]
	VUSHR   $24, V0.S4, V1.S4
	VCMTST  V1.S4, V1.S4, V7.S4
	VUCVTF  V1.S4, V1.S4
	VFMUL   V16.S4, V1.S4, V1.S4
	VTBL    V21.B16, [V0.B16], V2.B16
	VUCVTF  V2.S4, V2.S4
	VFMUL   V16.S4, V2.S4, V2.S4
	VFDIV   V1.S4, V2.S4, V2.S4
	VAND    V7.B16, V2.B16, V2.B16
	VTBL    V22.B16, [V0.B16], V3.B16
	VUCVTF  V3.S4, V3.S4
	VFMUL   V16.S4, V3.S4, V3.S4
	VFDIV   V1.S4, V3.S4, V3.S4
	VAND    V7.B16, V3.B16, V3.B16
	VMOV    V24.B16, V6.B16
	VBSL    V2.B16, V1.B16, V6.B16
	VMOV    V25.B16, V7.B16
	VBSL    V3.B16, V1.B16, V7.B16
	VFSUB   V17.S4, V6.S4, V6.S4
	VFMUL   V18.S4, V6.S4, V6.S4
	VFSUB   V17.S4, V7.S4, V7.S4
	VFMUL   V18.S4, V7.S4, V7.S4
	VDUP    R4, V4.S4
	VADD    V26.S4, V4.S4, V4.S4
	VSCVTF  V4.S4, V4.S4
	VFADD   V17.S4, V4.S4, V4.S4
	VFADD   V6.S4, V4.S4, V4.S4
	VFADD   V7.S4, V27.S4, V5.S4
	VFMAX   V19.S4, V4.S4, V4.S4
	VFMIN   V20.S4, V4.S4, V4.S4
	VFMAX   V19.S4, V5.S4, V5.S4
	VFMIN   V20.S4, V5.S4, V5.S4
	VFRINTM V4.S4, V4.S4
	VFRINTM V5.S4, V5.S4
	VFCVTZS V4.S4, V4.S4
	VFCVTZS V5.S4, V5.S4
	GATHER(0, 0, dskip0, dnext0)
	GATHER(1, 4, dskip1, dnext1)
	GATHER(2, 8, dskip2, dnext2)
	GATHER(3, 12, dskip3, dnext3)
	ADD     $16, R0
	ADD     $4, R4
	SUBS    $4, R3
	BGE     dloop
ddone:
	RET

// Channel off of d (F0) times the light's color FC, cut to 0..255,
// rounded half away from zero, into the pixel at R0.
#define DCHAN(FC, off) \
	FMULD   FC, F0, F1; \
	FMAXD   F16, F1, F1; \
	FMIND   F31, F1, F1; \
	FRINTAD F1, F1; \
	FCVTZUD F1, R8; \
	MOVB    R8, off(R0)

// (F4, F5, F6) made a unit long, or 0 if it is 0.
#define UNIT3(div, done) \
	FMULD   F4, F4, F7; \
	FMULD   F5, F5, F8; \
	FADDD   F8, F7, F7; \
	FMULD   F6, F6, F8; \
	FADDD   F8, F7, F7; \
	FSQRTD  F7, F7; \
	FMOVD   F7, R8; \
	CBNZ    R8, div; \
	FMOVD   R8, F4; \
	FMOVD   R8, F5; \
	FMOVD   R8, F6; \
	B       done; \
div:; \
	FDIVD   F7, F4, F4; \
	FDIVD   F7, F5, F5; \
	FDIVD   F7, F6, F6; \
done:

// func light1(out, src *byte, n, stride, x, y int, ss, kc, ox, oy float64, l, lc *[3]float64, flags uint32, e int)
TEXT ·light1(SB), NOSPLIT, $0-112
	MOVD    out+0(FP), R0
	MOVD    src+8(FP), R1
	MOVD    n+16(FP), R2
	MOVD    stride+24(FP), R3
	MOVD    x+32(FP), R4
	MOVD    y+40(FP), R5
	FMOVD   ss+48(FP), F20
	FMOVD   kc+56(FP), F21
	FMOVD   ox+64(FP), F22
	FMOVD   oy+72(FP), F23
	MOVD    l+80(FP), R6
	MOVD    lc+88(FP), R7
	MOVWU   flags+96(FP), R13
	MOVD    e+104(FP), R23
	FMOVD   0(R6), F24
	FMOVD   8(R6), F25
	FMOVD   16(R6), F26
	FMOVD   0(R7), F27
	FMOVD   8(R7), F28
	FMOVD   16(R7), F29
	MOVD    $0x406fe00000000000, R8
	FMOVD   R8, F31
	MOVD    $0, R8
	FMOVD   R8, F16
	FMOVD   $(0.125), F17
	FMOVD   $(1.0), F18
	FMOVD   $(0.5), F19
	// A point light's y offset, the same along the row.
	SCVTFD  R5, F15
	FADDD   F19, F15, F15
	FSUBD   F23, F15, F15
	FSUBD   F15, F25, F15
	CMP     $0, R2
	BLE     lfdone
lfpixel:
	MOVBU   3(R1), R8
	MOVBU   7(R1), R9
	MOVBU   11(R1), R10
	ADD     R3, R1, R11
	MOVBU   3(R11), R12
	MOVBU   7(R11), R14
	MOVBU   11(R11), R15
	ADD     R3, R11, R11
	MOVBU   3(R11), R16
	MOVBU   7(R11), R17
	MOVBU   11(R11), R19
	SUB     R8, R10, R20
	SUB     R12, R15, R21
	ADD     R21<<1, R20, R20
	ADD     R19, R20, R20
	SUB     R16, R20, R20
	SUB     R8, R16, R21
	SUB     R9, R17, R22
	ADD     R22<<1, R21, R21
	ADD     R19, R21, R21
	SUB     R10, R21, R21
	LSL     $1, R20, R20
	LSL     $1, R21, R21
	SCVTFD  R20, F0
	FMULD   F17, F0, F0
	SCVTFD  R21, F1
	FMULD   F17, F1, F1
	FMULD   F20, F0, F0
	FNEGD   F0, F0
	FMULD   F20, F1, F1
	FNEGD   F1, F1
	FMULD   F0, F0, F2
	FMULD   F1, F1, F3
	FADDD   F3, F2, F2
	FADDD   F18, F2, F2
	FSQRTD  F2, F2
	FDIVD   F2, F0, F0
	FDIVD   F2, F1, F1
	FDIVD   F2, F18, F3
	FMOVD   F24, F4
	FMOVD   F25, F5
	FMOVD   F26, F6
	TBZ     $0, R13, lfhalf
	SCVTFD  R4, F4
	FADDD   F19, F4, F4
	FSUBD   F22, F4, F4
	FSUBD   F4, F24, F4
	FMOVD   F15, F5
	SCVTFD  R14, F6
	FMULD   F20, F6, F6
	FSUBD   F6, F26, F6
	UNIT3(lfdiv, lfhalf)
	TBZ     $1, R13, lfdot
	FADDD   F18, F6, F6
	UNIT3(lfdiv2, lfhdone)
lfdot:
	FMULD   F4, F0, F0
	FMULD   F5, F1, F1
	FMULD   F6, F3, F3
	FADDD   F1, F0, F0
	FADDD   F3, F0, F0
	TBZ     $1, R13, lfkc
	// max(F0, 0) to the power e as math.Pow takes it: x1·2^xe its
	// mantissa and exponent, squared down the bits of e into a1·2^ae.
	// A result under 2^-1022 makes every channel 0 and is taken as 0.
	FMAXD   F16, F0, F0
	FMOVD   F0, R8
	MOVD    $0x0010000000000000, R9
	CMP     R9, R8
	BLT     lfzero
	LSR     $52, R8, R10
	SUB     $1022, R10, R10
	AND     $0x000fffffffffffff, R8, R8
	ORR     $0x3fe0000000000000, R8, R8
	FMOVD   R8, F1
	FMOVD   F18, F2
	MOVD    ZR, R11
	MOVD    R23, R9
lfpow:
	CBZ     R9, lfldexp
	CMN     $4096, R10
	BLT     lfzero
	TBZ     $0, R9, lfsq
	FMULD   F1, F2, F2
	ADD     R10, R11, R11
lfsq:
	FMULD   F1, F1, F1
	LSL     $1, R10, R10
	FCMPD   F19, F1
	BGE     lfnext
	FADDD   F1, F1, F1
	SUB     $1, R10, R10
lfnext:
	LSR     $1, R9, R9
	B       lfpow
lfldexp:
	FMOVD   F2, R8
	LSR     $52, R8, R12
	ADD     R11, R12, R12
	CMP     $1, R12
	BLT     lfzero
	ADD     R11<<52, R8, R8
	FMOVD   R8, F0
	B       lfkc
lfzero:
	FMOVD   F16, F0
lfkc:
	FMULD   F21, F0, F0
	DCHAN(F27, 0)
	DCHAN(F28, 1)
	DCHAN(F29, 2)
	MOVD    $255, R8
	TBZ     $1, R13, lfalpha
	MOVBU   0(R0), R8
	MOVBU   1(R0), R9
	CMP     R8, R9
	CSEL    HI, R9, R8, R8
	MOVBU   2(R0), R9
	CMP     R8, R9
	CSEL    HI, R9, R8, R8
lfalpha:
	MOVB    R8, 3(R0)
	ADD     $4, R0
	ADD     $4, R1
	ADD     $1, R4
	SUBS    $1, R2
	BNE     lfpixel
lfdone:
	RET

// One pixel's four sums into Q from its channels CS of a and CB of b:
// cs·(255 + F·ab + G·cb) + cb·(255 + H·as) + M·max(V·(cs·ab − cb·as), 0),
// plus 127, cut to 65535, over 255, cut to 255.
#define BLEND1(CS, CB, Q) \
	VDUP    CS.S[3], V14.S4; \
	VDUP    CB.S[3], V15.S4; \
	VMOV    V25.B16, V16.B16; \
	VMLA    V15.S4, V20.S4, V16.S4; \
	VMLA    CB.S4, V21.S4, V16.S4; \
	VMOV    V25.B16, V17.B16; \
	VMLA    V14.S4, V22.S4, V17.S4; \
	VMUL    V16.S4, CS.S4, Q.S4; \
	VMLA    V17.S4, CB.S4, Q.S4; \
	VMUL    V15.S4, CS.S4, V18.S4; \
	VMUL    V14.S4, CB.S4, V19.S4; \
	VSUB    V19.S4, V18.S4, V18.S4; \
	VAND    V23.B16, V18.B16, V18.B16; \
	VSMAX   V29.S4, V18.S4, V18.S4; \
	VMLA    V18.S4, V24.S4, Q.S4; \
	VADD    V26.S4, Q.S4, Q.S4; \
	VUQXTN  Q.S4, Q.H4; \
	VUMULL  V27.H4, Q.H4, Q.S4; \
	VUSHR   $23, Q.S4, Q.S4; \
	VUMIN   V25.S4, Q.S4, Q.S4

// func feBlend4(out, a, b *byte, n int, k *[10]int32)
TEXT ·feBlend4(SB), NOSPLIT, $0-40
	MOVD    out+0(FP), R0
	MOVD    a+8(FP), R1
	MOVD    b+16(FP), R2
	MOVD    n+24(FP), R3
	MOVD    k+32(FP), R4
	MOVW    0(R4), R5
	VDUP    R5, V20.S4
	MOVW    4(R4), R5
	VDUP    R5, V21.S4
	MOVW    8(R4), R5
	VDUP    R5, V22.S4
	MOVW    12(R4), R5
	VDUP    R5, V23.S4
	MOVW    16(R4), R5
	VDUP    R5, V24.S4
	MOVD    $255, R5
	VDUP    R5, V25.S4
	MOVD    $127, R5
	VDUP    R5, V26.S4
	MOVD    $0x8081, R5
	VDUP    R5, V27.H8
	VDUP    R5, V31.S4
	MOVD    $0x00ffffff, R5
	VDUP    R5, V28.S4
	VEOR    V29.B16, V29.B16, V29.B16
	SUBS    $4, R3
	BLT     bdone
bloop:
	VLD1.P  16(R1), [V0.B16]
	VLD1.P  16(R2), [V1.B16]
	VUSHR   $24, V0.S4, V14.S4
	VUSHR   $24, V1.S4, V15.S4
	VMUL    V15.S4, V14.S4, V30.S4
	VADD    V26.S4, V30.S4, V30.S4
	VMUL    V31.S4, V30.S4, V30.S4
	VUSHR   $23, V30.S4, V30.S4
	VADD    V15.S4, V14.S4, V14.S4
	VSUB    V30.S4, V14.S4, V30.S4
	VSHL    $24, V30.S4, V30.S4
	VUXTL   V0.B8, V2.H8
	VUXTL2  V0.B16, V3.H8
	VUXTL   V1.B8, V4.H8
	VUXTL2  V1.B16, V5.H8
	VUXTL   V2.H4, V6.S4
	VUXTL2  V2.H8, V7.S4
	VUXTL   V3.H4, V8.S4
	VUXTL2  V3.H8, V9.S4
	VUXTL   V4.H4, V10.S4
	VUXTL2  V4.H8, V11.S4
	VUXTL   V5.H4, V12.S4
	VUXTL2  V5.H8, V13.S4
	BLEND1(V6, V10, V0)
	BLEND1(V7, V11, V1)
	BLEND1(V8, V12, V2)
	BLEND1(V9, V13, V3)
	VXTN    V0.S4, V0.H4
	VXTN2   V1.S4, V0.H8
	VXTN    V2.S4, V2.H4
	VXTN2   V3.S4, V2.H8
	VXTN    V0.H8, V0.B8
	VXTN2   V2.H8, V0.B16
	VAND    V28.B16, V0.B16, V0.B16
	VORR    V30.B16, V0.B16, V0.B16
	VST1.P  [V0.B16], 16(R0)
	SUBS    $4, R3
	BGE     bloop
bdone:
	RET

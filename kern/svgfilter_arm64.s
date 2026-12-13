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

#include "textflag.h"

// VP8 and WebP kernels, NEON. Each computes exactly what its SSE2
// counterpart and pure-Go reference do.

// func fancy8(out, near, far *byte, n int)
TEXT ·fancy8(SB), NOSPLIT, $0-32
	MOVD out+0(FP), R0
	MOVD near+8(FP), R1
	MOVD far+16(FP), R2
	MOVD n+24(FP), R3
	MOVW $8, R4
	VDUP R4, V31.H8

fancy_loop:
	CBZ    R3, fancy_done
	ADD    $1, R1, R4
	VLD1   (R4), [V1.B8]          // n1
	ADD    $1, R2, R5
	VLD1   (R5), [V3.B8]          // f1
	VLD1.P 8(R1), [V0.B8]         // n0
	VLD1.P 8(R2), [V2.B8]         // f0
	VUXTL  V0.B8, V4.H8
	VUADDW V3.B8, V4.H8, V5.H8    // t = n0 + f1
	VUXTL  V1.B8, V6.H8
	VUADDW V2.B8, V6.H8, V7.H8    // s = n1 + f0
	VSHL   $1, V7.H8, V8.H8
	VADD   V7.H8, V8.H8, V8.H8
	VADD   V5.H8, V8.H8, V8.H8
	VADD   V31.H8, V8.H8, V8.H8
	VUSHR  $3, V8.H8, V8.H8       // d12 = (t + 3s + 8) >> 3
	VADD   V4.H8, V8.H8, V8.H8
	VSHRN  $1, V8.H8, V16.B8      // out[2k-1]
	VSHL   $1, V5.H8, V9.H8
	VADD   V5.H8, V9.H8, V9.H8
	VADD   V7.H8, V9.H8, V9.H8
	VADD   V31.H8, V9.H8, V9.H8
	VUSHR  $3, V9.H8, V9.H8       // d03 = (s + 3t + 8) >> 3
	VADD   V6.H8, V9.H8, V9.H8
	VSHRN  $1, V9.H8, V17.B8      // out[2k]
	VST2.P [V16.B8, V17.B8], 16(R0)
	SUB    $8, R3
	B      fancy_loop

fancy_done:
	RET

// MULHI sets D to X*K >> 8 for the words of X and K, products below 2^24.
#define MULHI(X, K, D) \
	VUMULL  K.H4, X.H4, V8.S4; \
	VUMULL2 K.H8, X.H8, V9.S4; \
	VSHRN   $8, V8.S4, D.H4; \
	VSHRN2  $8, V9.S4, D.H8

// func yuv8(dst, y, u, v *byte, n int)
TEXT ·yuv8(SB), NOSPLIT, $0-40
	MOVD dst+0(FP), R0
	MOVD y+8(FP), R1
	MOVD u+16(FP), R2
	MOVD v+24(FP), R3
	MOVD n+32(FP), R4
	MOVW $19077, R5
	VDUP R5, V20.H8
	MOVW $26149, R5
	VDUP R5, V21.H8
	MOVW $6419, R5
	VDUP R5, V22.H8
	MOVW $13320, R5
	VDUP R5, V23.H8
	MOVW $33050, R5
	VDUP R5, V24.H8
	MOVW $14234, R5
	VDUP R5, V25.H8
	MOVW $8708, R5
	VDUP R5, V26.H8
	MOVW $17685, R5
	VDUP R5, V27.H8
	VMOVI $255, V19.B8

yuv_loop:
	CBZ    R4, yuv_done
	VLD1.P 8(R1), [V0.B8]
	VLD1.P 8(R2), [V1.B8]
	VLD1.P 8(R3), [V2.B8]
	VUXTL  V0.B8, V0.H8
	VUXTL  V1.B8, V1.H8
	VUXTL  V2.B8, V2.H8
	MULHI(V0, V20, V3)            // yy
	MULHI(V2, V21, V4)
	VADD   V3.H8, V4.H8, V4.H8
	VSUB   V25.H8, V4.H8, V4.H8
	VSSHR  $6, V4.H8, V4.H8
	VSQXTUN V4.H8, V16.B8         // R
	MULHI(V1, V22, V5)
	MULHI(V2, V23, V6)
	VADD   V6.H8, V5.H8, V5.H8
	VADD   V26.H8, V3.H8, V6.H8
	VSUB   V5.H8, V6.H8, V6.H8
	VSSHR  $6, V6.H8, V6.H8
	VSQXTUN V6.H8, V17.B8         // G
	MULHI(V1, V24, V7)
	VADD   V3.H8, V7.H8, V7.H8
	VUQSUB V27.H8, V7.H8, V7.H8
	VUSHR  $6, V7.H8, V7.H8
	VSQXTUN V7.H8, V18.B8         // B
	VST4.P [V16.B8, V17.B8, V18.B8, V19.B8], 32(R0)
	SUB    $8, R4
	B      yuv_loop

yuv_done:
	RET

// IDCT4 is one pass of the transform on the word vectors V0-V3, each lane
// a column (or row) of its own: V0-V3 become a+d, b+c, b-c, a-d.
#define IDCT4 \
	VADD  V2.S4, V0.S4, V4.S4; \
	VSUB  V2.S4, V0.S4, V5.S4; \
	VMUL  V30.S4, V1.S4, V6.S4; \
	VSSHR $16, V6.S4, V6.S4; \
	VMUL  V31.S4, V3.S4, V8.S4; \
	VSSHR $16, V8.S4, V8.S4; \
	VSUB  V8.S4, V6.S4, V6.S4; \
	VMUL  V31.S4, V1.S4, V7.S4; \
	VSSHR $16, V7.S4, V7.S4; \
	VMUL  V30.S4, V3.S4, V8.S4; \
	VSSHR $16, V8.S4, V8.S4; \
	VADD  V8.S4, V7.S4, V7.S4; \
	VADD  V7.S4, V4.S4, V0.S4; \
	VSUB  V7.S4, V4.S4, V3.S4; \
	VADD  V6.S4, V5.S4, V1.S4; \
	VSUB  V6.S4, V5.S4, V2.S4

// TRANSPOSE4 transposes the 4x4 words in V0-V3 through V4-V7.
#define TRANSPOSE4 \
	VTRN1 V1.S4, V0.S4, V4.S4; \
	VTRN2 V1.S4, V0.S4, V5.S4; \
	VTRN1 V3.S4, V2.S4, V6.S4; \
	VTRN2 V3.S4, V2.S4, V7.S4; \
	VTRN1 V6.D2, V4.D2, V0.D2; \
	VTRN2 V6.D2, V4.D2, V2.D2; \
	VTRN1 V7.D2, V5.D2, V1.D2; \
	VTRN2 V7.D2, V5.D2, V3.D2

// func vp8idct(dst *byte, stride int, c *[16]int16)
TEXT ·vp8idct(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD c+16(FP), R2
	MOVW $35468, R3
	VDUP R3, V30.S4               // c2
	MOVW $85627, R3
	VDUP R3, V31.S4               // c1
	MOVW $4, R3
	VDUP R3, V29.S4
	VLD1   (R2), [V16.H8, V17.H8]
	VSXTL  V16.H4, V0.S4
	VSXTL2 V16.H8, V1.S4
	VSXTL  V17.H4, V2.S4
	VSXTL2 V17.H8, V3.S4
	IDCT4
	TRANSPOSE4
	VADD  V29.S4, V0.S4, V0.S4
	IDCT4
	VSSHR $3, V0.S4, V0.S4
	VSSHR $3, V1.S4, V1.S4
	VSSHR $3, V2.S4, V2.S4
	VSSHR $3, V3.S4, V3.S4
	TRANSPOSE4
	VSQXTN  V0.S4, V16.H4
	VSQXTN2 V1.S4, V16.H8         // rows 0 and 1, saturated to halfwords
	VSQXTN  V2.S4, V17.H4
	VSQXTN2 V3.S4, V17.H8         // rows 2 and 3
	ADD   R1, R0, R4
	ADD   R1, R4, R5
	ADD   R1, R5, R6
	FMOVS (R0), F18
	VLD1  (R4), V18.S[1]
	FMOVS (R5), F19
	VLD1  (R6), V19.S[1]
	VUXTL V18.B8, V18.H8
	VUXTL V19.B8, V19.H8
	VSQADD V18.H8, V16.H8, V16.H8
	VSQADD V19.H8, V17.H8, V17.H8
	VSQXTUN  V16.H8, V20.B8
	VSQXTUN2 V17.H8, V20.B16
	VST1  V20.S[0], (R0)
	VST1  V20.S[1], (R4)
	VST1  V20.S[2], (R5)
	VST1  V20.S[3], (R6)
	RET

// func vp8residuals(dst *byte, stride, n int, c *int16, ac, dc uint32)
TEXT ·vp8residuals(SB), NOSPLIT, $0-40
	MOVD  dst+0(FP), R0
	MOVD  stride+8(FP), R1
	MOVD  n+16(FP), R2
	MOVD  c+24(FP), R3
	MOVWU ac+32(FP), R4
	MOVWU dc+36(FP), R5
	MOVW  $35468, R10
	VDUP  R10, V30.S4             // c2
	MOVW  $85627, R10
	VDUP  R10, V31.S4             // c1
	MOVW  $4, R10
	VDUP  R10, V29.S4
	LSR   $2, R2, R6              // blocks a row
	MOVD  R6, R7                  // rows of blocks

res_row:
	MOVD R0, R8
	MOVD R6, R9

res_block:
	ADD  R1, R8, R11
	ADD  R1, R11, R12
	ADD  R1, R12, R13
	TBNZ $0, R4, res_idct
	TBZ  $0, R5, res_next
	MOVH (R3), R10
	ADD  $4, R10
	ASR  $3, R10
	VDUP R10, V16.H8
	VMOV V16.B16, V17.B16
	B    res_add

res_idct:
	VLD1   (R3), [V16.H8, V17.H8]
	VSXTL  V16.H4, V0.S4
	VSXTL2 V16.H8, V1.S4
	VSXTL  V17.H4, V2.S4
	VSXTL2 V17.H8, V3.S4
	IDCT4
	TRANSPOSE4
	VADD  V29.S4, V0.S4, V0.S4
	IDCT4
	VSSHR $3, V0.S4, V0.S4
	VSSHR $3, V1.S4, V1.S4
	VSSHR $3, V2.S4, V2.S4
	VSSHR $3, V3.S4, V3.S4
	TRANSPOSE4
	VSQXTN  V0.S4, V16.H4
	VSQXTN2 V1.S4, V16.H8
	VSQXTN  V2.S4, V17.H4
	VSQXTN2 V3.S4, V17.H8

res_add:
	FMOVS    (R8), F18
	VLD1     (R11), V18.S[1]
	FMOVS    (R12), F19
	VLD1     (R13), V19.S[1]
	VUXTL    V18.B8, V18.H8
	VUXTL    V19.B8, V19.H8
	VSQADD   V18.H8, V16.H8, V16.H8
	VSQADD   V19.H8, V17.H8, V17.H8
	VSQXTUN  V16.H8, V20.B8
	VSQXTUN2 V17.H8, V20.B16
	VST1     V20.S[0], (R8)
	VST1     V20.S[1], (R11)
	VST1     V20.S[2], (R12)
	VST1     V20.S[3], (R13)

res_next:
	ADD  $32, R3
	ADD  $4, R8
	LSR  $1, R4
	LSR  $1, R5
	SUBS $1, R9
	BNE  res_block
	ADD  R1<<2, R0
	SUBS $1, R7
	BNE  res_row
	RET

// func vp8pred(dst *byte, stride, n int, top *[16]byte, left *[16]int16)
TEXT ·vp8pred(SB), NOSPLIT, $0-40
	MOVD dst+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD n+16(FP), R2
	MOVD top+24(FP), R3
	MOVD left+32(FP), R4
	VLD1   (R3), [V0.B16]
	VUXTL  V0.B8, V1.H8           // top 0-7
	VUXTL2 V0.B16, V2.H8          // top 8-15
	CMP    $8, R2
	BEQ    pred8
	BLT    pred4

pred16:
	MOVH.P 2(R4), R5
	VDUP   R5, V3.H8
	VSQADD V1.H8, V3.H8, V4.H8
	VSQADD V2.H8, V3.H8, V5.H8
	VSQXTUN  V4.H8, V6.B8
	VSQXTUN2 V5.H8, V6.B16
	VST1   [V6.B16], (R0)
	ADD    R1, R0
	SUBS   $1, R2
	BNE    pred16
	RET

pred8:
	MOVH.P 2(R4), R5
	VDUP   R5, V3.H8
	VSQADD V1.H8, V3.H8, V4.H8
	VSQXTUN V4.H8, V6.B8
	VST1   [V6.B8], (R0)
	ADD    R1, R0
	SUBS   $1, R2
	BNE    pred8
	RET

pred4:
	MOVH.P 2(R4), R5
	VDUP   R5, V3.H8
	VSQADD V1.H8, V3.H8, V4.H8
	VSQXTUN V4.H8, V6.B8
	FMOVS  F6, (R0)
	ADD    R1, R0
	SUBS   $1, R2
	BNE    pred4
	RET

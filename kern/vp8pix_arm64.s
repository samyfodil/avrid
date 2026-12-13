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

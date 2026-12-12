#include "textflag.h"

// NEON, 4 lanes at a time: the three running sums of each lane, and the
// rings of what to take off them, in 32-bit words.

// func gaussLines4(dst, src *byte, n, step, l, border int, ring *uint32, plen, qlen int, sc *gaussScratch, factor uint32)
TEXT ·gaussLines4(SB), NOSPLIT, $0-84
	MOVD   dst+0(FP), R0
	MOVD   src+8(FP), R1
	MOVD   n+16(FP), R2
	MOVD   step+24(FP), R3
	MOVD   l+32(FP), R4
	MOVD   border+40(FP), R5
	MOVD   ring+48(FP), R6     // first ring's slot
	MOVD   plen+56(FP), R7
	MOVD   sc+72(FP), R9
	MOVWU  factor+80(FP), R10
	VDUP   R10, V31.S4
	ADD    R7, R6, R12         // first ring's end
	ADD    R7, R12, R14        // third ring's slot
	MOVD   qlen+64(FP), R15
	ADD    R14, R15            // its end
	ADD    R2, R5, R16         // samples
	MOVD   ZR, R17             // sample

gl_sample:
	CMP    R16, R17
	BHS    gl_done
	ADD    $384, R9, R21       // zeros past the end
	CMP    R2, R17
	BHS    gl_out
	MOVD   R1, R21
	ADD    R3, R1

gl_out:
	ADD    $416, R9, R22       // sink before the first output
	CMP    R5, R17
	BLO    gl_lanes
	MOVD   R0, R22
	ADD    R3, R0

gl_lanes:
	ADD    R7, R6, R23         // second ring's slot
	MOVD   R9, R8              // s0
	ADD    $128, R9, R10       // s1
	ADD    $256, R9, R11       // s2
	MOVD   R4, R13

gl_lane:
	MOVWU.P 4(R21), R19
	VMOV   R19, V0.S[0]
	VUXTL  V0.B8, V0.H8
	VUXTL  V0.H4, V0.S4        // lead
	VLD1   (R8), [V1.S4]
	VADD   V0.S4, V1.S4, V1.S4 // a0
	VLD1   (R10), [V2.S4]
	VADD   V1.S4, V2.S4, V2.S4 // a1
	VLD1   (R11), [V3.S4]
	VADD   V2.S4, V3.S4, V3.S4 // a2
	VUMULL V31.S2, V3.S2, V4.D2
	VUMULL2 V31.S4, V3.S4, V5.D2
	VSHRN  $32, V4.D2, V6.S2
	VSHRN2 $32, V5.D2, V6.S4   // a2*factor >> 32
	VXTN   V6.S4, V6.H4        // the low byte, as Go converts
	VXTN   V6.H8, V6.B8
	VMOV   V6.S[0], R19
	MOVW.P R19, 4(R22)
	VLD1   (R14), [V7.S4]
	VSUB   V7.S4, V3.S4, V3.S4
	VST1.P [V3.S4], 16(R11)    // s2 = a2 - r2
	VST1.P [V2.S4], 16(R14)    // r2 = a1
	VLD1   (R23), [V7.S4]
	VSUB   V7.S4, V2.S4, V2.S4
	VST1.P [V2.S4], 16(R10)    // s1 = a1 - r1
	VST1.P [V1.S4], 16(R23)    // r1 = a0
	VLD1   (R6), [V7.S4]
	VSUB   V7.S4, V1.S4, V1.S4
	VST1.P [V1.S4], 16(R8)     // s0 = a0 - r0
	VST1.P [V0.S4], 16(R6)     // r0 = lead
	SUB    $4, R13
	CBNZ   R13, gl_lane
	CMP    R12, R6
	BLO    gl_third
	MOVD   ring+48(FP), R6

gl_third:
	CMP    R15, R14
	BLO    gl_next
	MOVD   ring+48(FP), R14
	ADD    R7, R14
	ADD    R7, R14

gl_next:
	ADD    $1, R17
	B      gl_sample

gl_done:
	RET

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

// Byte 4 of each of 8 products, groups 0 and 1, then 2 and 3.
DATA gaussBlockIdx<>+0(SB)/8, $0x3c342c241c140c04
DATA gaussBlockIdx<>+8(SB)/8, $0xffffffffffffffff
DATA gaussBlockIdx<>+16(SB)/8, $0xffffffffffffffff
DATA gaussBlockIdx<>+24(SB)/8, $0x3c342c241c140c04
GLOBL gaussBlockIdx<>(SB), RODATA|NOPTR, $32

// GBRING takes the ring slot at addr off the sums s from V4-V7, a group
// each, after adding them to the sums: V4-V7 become the sums before.
#define GBRING(addr, s0, s1, s2, s3) \
	VLD1 (addr), [V8.S4, V9.S4, V10.S4, V11.S4]; \
	VST1 [V4.S4, V5.S4, V6.S4, V7.S4], (addr); \
	VADD V4.S4, s0.S4, V4.S4; \
	VADD V5.S4, s1.S4, V5.S4; \
	VADD V6.S4, s2.S4, V6.S4; \
	VADD V7.S4, s3.S4, V7.S4; \
	VSUB V8.S4, V4.S4, s0.S4; \
	VSUB V9.S4, V5.S4, s1.S4; \
	VSUB V10.S4, V6.S4, s2.S4; \
	VSUB V11.S4, V7.S4, s3.S4

// NEON, 4 groups of 4 lanes, a group a vector, the sums in V16-V27.
// func gaussBlock16(dst, src *byte, step, gstride, n, border int, ring *uint32, plen, qlen int, half, factor uint32)
TEXT ·gaussBlock16(SB), NOSPLIT, $0-80
	MOVD    dst+0(FP), R0
	MOVD    src+8(FP), R1
	MOVD    step+16(FP), R19
	MOVD    gstride+24(FP), R2
	MOVD    n+32(FP), R3
	MOVD    border+40(FP), R4
	MOVD    ring+48(FP), R5
	MOVD    plen+56(FP), R6
	MOVD    qlen+64(FP), R7
	MOVWU   half+72(FP), R8
	MOVWU   factor+76(FP), R9
	ADD     R3, R4, R10       // samples
	MOVD    ZR, R11           // sample
	MOVD    R5, R12           // first ring's slot
	ADD     R6, R5, R13       // its end
	ADD     R6, R13, R14      // third ring
	MOVD    R14, R15          // its slot
	ADD     R7, R14, R16      // its end
	VDUP    R9, V31.S4
	VEOR    V16.B16, V16.B16, V16.B16
	VEOR    V17.B16, V17.B16, V17.B16
	VEOR    V18.B16, V18.B16, V18.B16
	VEOR    V19.B16, V19.B16, V19.B16
	VEOR    V20.B16, V20.B16, V20.B16
	VEOR    V21.B16, V21.B16, V21.B16
	VEOR    V22.B16, V22.B16, V22.B16
	VEOR    V23.B16, V23.B16, V23.B16
	VDUP    R8, V24.S4
	VMOV    V24.B16, V25.B16
	VMOV    V24.B16, V26.B16
	VMOV    V24.B16, V27.B16
	MOVD    $gaussBlockIdx<>(SB), R17
	VLD1    (R17), [V29.B16, V30.B16]

gb_sample:
	CMP     R10, R11
	BHS     gb_done
	CMP     R3, R11
	BHS     gb_zero
	CMP     $4, R2
	BNE     gb_apart
	VLD1    (R1), [V0.B16]
	ADD     R19, R1
	B       gb_lead

gb_apart:
	MOVD    R1, R17
	VLD1.P  (R17)(R2), V0.S[0]
	VLD1.P  (R17)(R2), V0.S[1]
	VLD1.P  (R17)(R2), V0.S[2]
	VLD1.P  (R17)(R2), V0.S[3]
	ADD     R19, R1
	B       gb_lead

gb_zero:
	VEOR    V0.B16, V0.B16, V0.B16

gb_lead:
	VUXTL   V0.B8, V1.H8
	VUXTL2  V0.B16, V2.H8
	VUXTL   V1.H4, V4.S4
	VUXTL2  V1.H8, V5.S4
	VUXTL   V2.H4, V6.S4
	VUXTL2  V2.H8, V7.S4
	GBRING(R12, V16, V17, V18, V19)
	ADD     R6, R12, R17
	GBRING(R17, V20, V21, V22, V23)
	GBRING(R15, V24, V25, V26, V27)
	CMP     R4, R11
	BLO     gb_ring
	VUMULL  V31.S2, V4.S2, V8.D2
	VUMULL2 V31.S4, V4.S4, V9.D2
	VUMULL  V31.S2, V5.S2, V10.D2
	VUMULL2 V31.S4, V5.S4, V11.D2
	VUMULL  V31.S2, V6.S2, V12.D2
	VUMULL2 V31.S4, V6.S4, V13.D2
	VUMULL  V31.S2, V7.S2, V14.D2
	VUMULL2 V31.S4, V7.S4, V15.D2
	VTBL    V29.B16, [V8.B16, V9.B16, V10.B16, V11.B16], V0.B16
	VTBX    V30.B16, [V12.B16, V13.B16, V14.B16, V15.B16], V0.B16
	CMP     $4, R2
	BNE     gb_apartout
	VST1    [V0.B16], (R0)
	ADD     R19, R0
	B       gb_ring

gb_apartout:
	MOVD    R0, R17
	VST1.P  V0.S[0], (R17)(R2)
	VST1.P  V0.S[1], (R17)(R2)
	VST1.P  V0.S[2], (R17)(R2)
	VST1.P  V0.S[3], (R17)(R2)
	ADD     R19, R0

gb_ring:
	ADD     $64, R12
	CMP     R13, R12
	BLO     gb_third
	MOVD    R5, R12

gb_third:
	ADD     $64, R15
	CMP     R16, R15
	BLO     gb_next
	MOVD    R14, R15

gb_next:
	ADD     $1, R11
	B       gb_sample

gb_done:
	RET

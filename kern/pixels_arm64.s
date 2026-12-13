#include "textflag.h"

// RTAPS adds the 16 bytes at R9 and R9+1, widened, times the weights w and
// v, to V16 and V17.
#define RTAPS(w, v) \
	VLD1    (R9), [V0.B16]; \
	ADD     $1, R9; \
	VLD1    (R9), [V1.B16]; \
	VUXTL   V0.B8, V4.H8; \
	VUXTL2  V0.B16, V5.H8; \
	VMLA    w.H8, V4.H8, V16.H8; \
	VMLA    w.H8, V5.H8, V17.H8; \
	VUXTL   V1.B8, V4.H8; \
	VUXTL2  V1.B16, V5.H8; \
	VMLA    v.H8, V4.H8, V16.H8; \
	VMLA    v.H8, V5.H8, V17.H8

// RSTEP sets the 16 bytes at R0+R7 from the 17 at R1+R7 and R2+R7.
#define RSTEP \
	VMOV    V24.B16, V16.B16; \
	VMOV    V24.B16, V17.B16; \
	ADD     R7, R1, R9; \
	RTAPS(V20, V21); \
	ADD     R7, R2, R9; \
	RTAPS(V22, V23); \
	VSHRN   $8, V16.H8, V6.B8; \
	VSHRN2  $8, V17.H8, V6.B16; \
	ADD     R7, R0, R9; \
	VST1    [V6.B16], (R9)

// func resampleRow(d, a, b *byte, n int, w0, w1 uint32)
// The last 16 overlap those before.
TEXT ·resampleRow(SB), NOSPLIT, $0-40
	MOVD    d+0(FP), R0
	MOVD    a+8(FP), R1
	MOVD    b+16(FP), R2
	MOVD    n+24(FP), R3
	MOVWU   w0+32(FP), R4
	MOVWU   w1+36(FP), R5
	AND     $0xffff, R4, R6
	VDUP    R6, V20.H8
	LSR     $16, R4, R6
	VDUP    R6, V21.H8
	AND     $0xffff, R5, R6
	VDUP    R6, V22.H8
	LSR     $16, R5, R6
	VDUP    R6, V23.H8
	MOVW    $128, R6
	VDUP    R6, V24.H8
	SUB     $16, R3, R8
	MOVD    $0, R7

rr_loop:
	CMP     R8, R7
	BGT     rr_last
	RSTEP
	ADD     $16, R7
	B       rr_loop

rr_last:
	CMP     R3, R7
	BGE     rr_done
	MOVD    R8, R7
	RSTEP

rr_done:
	RET

// func evenAlpha(p *byte, n int, a byte) bool
// 64 bytes at a time; the last 64 overlap those before.
TEXT ·evenAlpha(SB), NOSPLIT, $0-25
	MOVD    p+0(FP), R0
	MOVD    n+8(FP), R1
	MOVBU   a+16(FP), R2
	LSL     $24, R2, R2
	VDUP    R2, V20.S4
	MOVD    $0xff000000, R3
	VDUP    R3, V21.S4
	SUB     $64, R1, R4
	MOVD    $0, R5

ea_loop:
	CMP     R4, R5
	BGT     ea_last
	ADD     R5, R0, R6
	VLD1    (R6), [V0.B16, V1.B16, V2.B16, V3.B16]
	VEOR    V20.B16, V0.B16, V0.B16
	VEOR    V20.B16, V1.B16, V1.B16
	VEOR    V20.B16, V2.B16, V2.B16
	VEOR    V20.B16, V3.B16, V3.B16
	VORR    V1.B16, V0.B16, V0.B16
	VORR    V3.B16, V2.B16, V2.B16
	VORR    V2.B16, V0.B16, V0.B16
	VAND    V21.B16, V0.B16, V0.B16
	VMOV    V0.D[0], R6
	VMOV    V0.D[1], R7
	ORR     R7, R6, R6
	CBNZ    R6, ea_no
	ADD     $64, R5
	B       ea_loop

ea_last:
	CMP     R1, R5
	BGE     ea_yes
	MOVD    R4, R5
	B       ea_loop

ea_yes:
	MOVD    $1, R6
	MOVB    R6, ret+24(FP)
	RET

ea_no:
	MOVB    ZR, ret+24(FP)
	RET

// LTERM sets t to (s*c + 255) >> 8, c in V4.
#define LTERM(s, t) \
	VMOV    V30.B16, V6.B16; \
	VMOV    V30.B16, V7.B16; \
	VUMLAL  s.B8, V4.B8, V6.H8; \
	VUMLAL2 s.B16, V4.B16, V7.H8; \
	VSHRN   $8, V6.H8, t.B8; \
	VSHRN2  $8, V7.H8, t.B16

// LMIX sets channel ch to (ch*k + s*c + 255) >> 8, c in V4.
#define LMIX(ch, k, s) \
	VMOV    V30.B16, V6.B16; \
	VMOV    V30.B16, V7.B16; \
	VUMLAL  k.B8, ch.B8, V6.H8; \
	VUMLAL2 k.B16, ch.B16, V7.H8; \
	VUMLAL  s.B8, V4.B8, V6.H8; \
	VUMLAL2 s.B16, V4.B16, V7.H8; \
	VSHRN   $8, V6.H8, ch.B8; \
	VSHRN2  $8, V7.H8, ch.B16

// LOVER sets channel ch to t + (ch*k + 255) >> 8.
#define LOVER(ch, k, t) \
	VMOV    V30.B16, V6.B16; \
	VMOV    V30.B16, V7.B16; \
	VUMLAL  k.B8, ch.B8, V6.H8; \
	VUMLAL2 k.B16, ch.B16, V7.H8; \
	VSHRN   $8, V6.H8, ch.B8; \
	VSHRN2  $8, V7.H8, ch.B16; \
	VADD    t.B16, ch.B16, ch.B16

// func blendLowp(dst, mask *byte, n int, s uint32)
// 16 pixels at a time, the channels split by VLD4, skipping those with no
// coverage.
TEXT ·blendLowp(SB), NOSPLIT, $0-28
	MOVD    dst+0(FP), R0
	MOVD    mask+8(FP), R1
	MOVD    n+16(FP), R2
	MOVWU   s+24(FP), R3
	AND     $0xff, R3, R4
	VDUP    R4, V16.B16
	LSR     $8, R3, R4
	AND     $0xff, R4, R4
	VDUP    R4, V17.B16
	LSR     $16, R3, R4
	AND     $0xff, R4, R4
	VDUP    R4, V18.B16
	LSR     $24, R3, R4
	VDUP    R4, V19.B16
	MOVW    $255, R5
	VDUP    R5, V30.H8
	VDUP    R5, V31.B16
	CMP     $255, R4
	BNE     bl_over

	// An opaque color: p*(255-c) + s*c + 255 >> 8.
bl_lerp:
	CBZ     R2, bl_done
	VLD1.P  16(R1), [V4.B16]
	VMOV    V4.D[0], R5
	VMOV    V4.D[1], R6
	ORR     R6, R5, R5
	CBZ     R5, bl_lerp_next
	VLD4    (R0), [V0.B16, V1.B16, V2.B16, V3.B16]
	VSUB    V4.B16, V31.B16, V5.B16
	LMIX(V0, V5, V16)
	LMIX(V1, V5, V17)
	LMIX(V2, V5, V18)
	LMIX(V3, V5, V19)
	VST4    [V0.B16, V1.B16, V2.B16, V3.B16], (R0)

bl_lerp_next:
	ADD     $64, R0
	SUB     $16, R2
	B       bl_lerp

	// t = s*c + 255 >> 8, then t + (p*(255-t.a) + 255 >> 8).
bl_over:
	CBZ     R2, bl_done
	VLD1.P  16(R1), [V4.B16]
	VMOV    V4.D[0], R5
	VMOV    V4.D[1], R6
	ORR     R6, R5, R5
	CBZ     R5, bl_over_next
	VLD4    (R0), [V0.B16, V1.B16, V2.B16, V3.B16]
	LTERM(V16, V8)
	LTERM(V17, V9)
	LTERM(V18, V10)
	LTERM(V19, V11)
	VSUB    V11.B16, V31.B16, V5.B16
	LOVER(V0, V5, V8)
	LOVER(V1, V5, V9)
	LOVER(V2, V5, V10)
	LOVER(V3, V5, V11)
	VST4    [V0.B16, V1.B16, V2.B16, V3.B16], (R0)

bl_over_next:
	ADD     $64, R0
	SUB     $16, R2
	B       bl_over

bl_done:
	RET

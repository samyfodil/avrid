#include "textflag.h"

// The H.264 motion compensation kernels, in NEON. The luma filters
// multiply the bytes into halfwords by 20 and 5 in V31 and V30, the second
// pass of the centre one into words.

// TAPLO and TAPHI leave in acc a - 5b + 20c + 20d - 5e + f of the low or
// high eight bytes of the six taps, in halfwords; the sum fits, so the
// wrapping of the unsigned steps does not matter.
#define TAPLO(a, b, c, d, e, f, acc) \
	VUMULL V31.B8, c.B8, acc.H8; \
	VUMLAL V31.B8, d.B8, acc.H8; \
	VUMLSL V30.B8, b.B8, acc.H8; \
	VUMLSL V30.B8, e.B8, acc.H8; \
	VUADDW a.B8, acc.H8, acc.H8; \
	VUADDW f.B8, acc.H8, acc.H8

#define TAPHI(a, b, c, d, e, f, acc) \
	VUMULL2 V31.B16, c.B16, acc.H8; \
	VUMLAL2 V31.B16, d.B16, acc.H8; \
	VUMLSL2 V30.B16, b.B16, acc.H8; \
	VUMLSL2 V30.B16, e.B16, acc.H8; \
	VUADDW2 a.B16, acc.H8, acc.H8; \
	VUADDW2 f.B16, acc.H8, acc.H8

// HLOAD loads into a..f the six taps of the row at R2, as kind, 8 or 16
// bytes or a lane of 4, from two left of its first sample, and steps R2
// down a row; R6 is 1.
#define HLOAD(kind, a, b, c, d, e, f) \
	MOVD   R2, R7; \
	VLD1.P (R7)(R6), kind(a); \
	VLD1.P (R7)(R6), kind(b); \
	VLD1.P (R7)(R6), kind(c); \
	VLD1.P (R7)(R6), kind(d); \
	VLD1.P (R7)(R6), kind(e); \
	VLD1   (R7), kind(f); \
	ADD    R3, R2

#define B16(v) [v.B16]
#define B8(v) [v.B8]
#define S0(v) v.S[0]
#define H0(v) v.H[0]

#define LUMACONSTS \
	VMOVI $20, V31.B16; \
	VMOVI $5, V30.B16

// func h264LumaH(dst *byte, ds int, src *byte, ss, w, h int)
TEXT ·h264LumaH(SB), NOSPLIT, $0-48
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD src+16(FP), R2
	MOVD ss+24(FP), R3
	MOVD w+32(FP), R4
	MOVD h+40(FP), R5
	LUMACONSTS
	SUB  $2, R2
	MOVD $1, R6
	CMP  $8, R4
	BEQ  lh8
	BGT  lh16

lh4:
	HLOAD(S0, V0, V1, V2, V3, V4, V5)
	TAPLO(V0, V1, V2, V3, V4, V5, V16)
	VSRSHR  $5, V16.H8, V16.H8
	VSQXTUN V16.H8, V18.B8
	VST1.P  V18.S[0], (R0)(R1)
	SUBS    $1, R5
	BNE     lh4
	RET

lh8:
	HLOAD(B8, V0, V1, V2, V3, V4, V5)
	TAPLO(V0, V1, V2, V3, V4, V5, V16)
	VSRSHR  $5, V16.H8, V16.H8
	VSQXTUN V16.H8, V18.B8
	VST1.P  [V18.B8], (R0)(R1)
	SUBS    $1, R5
	BNE     lh8
	RET

lh16:
	HLOAD(B16, V0, V1, V2, V3, V4, V5)
	TAPLO(V0, V1, V2, V3, V4, V5, V16)
	TAPHI(V0, V1, V2, V3, V4, V5, V17)
	VSRSHR   $5, V16.H8, V16.H8
	VSRSHR   $5, V17.H8, V17.H8
	VSQXTUN  V16.H8, V18.B8
	VSQXTUN2 V17.H8, V18.B16
	VST1.P   [V18.B16], (R0)(R1)
	SUBS     $1, R5
	BNE      lh16
	RET

// VSTEPn loads the row at R2 into r5 and writes the row of dst filtered
// down r0..r5. The last five rows read stay in registers, taking turns
// through six of them.
#define VSTEP16(r0, r1, r2, r3, r4, r5) \
	VLD1.P   (R2)(R3), [r5.B16]; \
	TAPLO(r0, r1, r2, r3, r4, r5, V16); \
	TAPHI(r0, r1, r2, r3, r4, r5, V17); \
	VSRSHR   $5, V16.H8, V16.H8; \
	VSRSHR   $5, V17.H8, V17.H8; \
	VSQXTUN  V16.H8, V18.B8; \
	VSQXTUN2 V17.H8, V18.B16; \
	VST1.P   [V18.B16], (R0)(R1)

#define VSTEP8(r0, r1, r2, r3, r4, r5) \
	VLD1.P  (R2)(R3), [r5.B8]; \
	TAPLO(r0, r1, r2, r3, r4, r5, V16); \
	VSRSHR  $5, V16.H8, V16.H8; \
	VSQXTUN V16.H8, V18.B8; \
	VST1.P  [V18.B8], (R0)(R1)

#define VSTEP4(r0, r1, r2, r3, r4, r5) \
	VLD1.P  (R2)(R3), r5.S[0]; \
	TAPLO(r0, r1, r2, r3, r4, r5, V16); \
	VSRSHR  $5, V16.H8, V16.H8; \
	VSQXTUN V16.H8, V18.B8; \
	VST1.P  V18.S[0], (R0)(R1)

#define VSIX(step, loop, done) \
	step(V0, V1, V2, V3, V4, V5); \
	SUBS $1, R5; \
	BEQ  done; \
	step(V1, V2, V3, V4, V5, V0); \
	SUBS $1, R5; \
	BEQ  done; \
	step(V2, V3, V4, V5, V0, V1); \
	SUBS $1, R5; \
	BEQ  done; \
	step(V3, V4, V5, V0, V1, V2); \
	SUBS $1, R5; \
	BEQ  done; \
	step(V4, V5, V0, V1, V2, V3); \
	SUBS $1, R5; \
	BEQ  done; \
	step(V5, V0, V1, V2, V3, V4); \
	SUBS $1, R5; \
	BNE  loop

#define VFIVE(kind) \
	VLD1.P (R2)(R3), kind(V0); \
	VLD1.P (R2)(R3), kind(V1); \
	VLD1.P (R2)(R3), kind(V2); \
	VLD1.P (R2)(R3), kind(V3); \
	VLD1.P (R2)(R3), kind(V4)

// func h264LumaV(dst *byte, ds int, src *byte, ss, w, h int)
TEXT ·h264LumaV(SB), NOSPLIT, $0-48
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD src+16(FP), R2
	MOVD ss+24(FP), R3
	MOVD w+32(FP), R4
	MOVD h+40(FP), R5
	LUMACONSTS
	SUB  R3<<1, R2
	CMP  $8, R4
	BEQ  lv8
	BGT  lv16
	VFIVE(S0)

lv4:
	VSIX(VSTEP4, lv4, lvdone)

lvdone:
	RET

lv8:
	VFIVE(B8)

lv8loop:
	VSIX(VSTEP8, lv8loop, lvdone)
	RET

lv16:
	VFIVE(B16)

lv16loop:
	VSIX(VSTEP16, lv16loop, lvdone)
	RET

// HFP leaves in t the unrounded 6-tap sums across the row at R2, eight of
// them, or four with kind S0; HFP16 leaves sixteen in lo and hi.
#define HFP(kind, t) \
	HLOAD(kind, V16, V17, V18, V19, V20, V21); \
	TAPLO(V16, V17, V18, V19, V20, V21, t)

#define HFP16(lo, hi) \
	HLOAD(B16, V16, V17, V18, V19, V20, V21); \
	TAPLO(V16, V17, V18, V19, V20, V21, lo); \
	TAPHI(V16, V17, V18, V19, V20, V21, hi)

// HVSUM leaves in the halfwords V14
// (t0+t5) - 5(t1+t4) + 20(t2+t3) + 512 >> 10 of the six rows of sums
// t0..t5, in words. Each pair sum fits in a halfword, with the 512 too.
#define HVSUM(t0, t1, t2, t3, t4, t5) \
	VADD    t5.H8, t0.H8, V22.H8; \
	VADD    V26.H8, V22.H8, V22.H8; \
	VADD    t4.H8, t1.H8, V23.H8; \
	VADD    t3.H8, t2.H8, V24.H8; \
	VSMULL  V29.H4, V24.H4, V12.S4; \
	VSMLSL  V28.H4, V23.H4, V12.S4; \
	VSMLAL  V27.H4, V22.H4, V12.S4; \
	VSMULL2 V29.H8, V24.H8, V13.S4; \
	VSMLSL2 V28.H8, V23.H8, V13.S4; \
	VSMLAL2 V27.H8, V22.H8, V13.S4; \
	VSHRN   $10, V12.S4, V14.H4; \
	VSHRN2  $10, V13.S4, V14.H8

#define HVSTEP8(t0, t1, t2, t3, t4, t5) \
	HFP(B8, t5); \
	HVSUM(t0, t1, t2, t3, t4, t5); \
	VSQXTUN V14.H8, V15.B8; \
	VST1.P  [V15.B8], (R0)(R1)

#define HVSTEP4(t0, t1, t2, t3, t4, t5) \
	HFP(S0, t5); \
	HVSUM(t0, t1, t2, t3, t4, t5); \
	VSQXTUN V14.H8, V15.B8; \
	VST1.P  V15.S[0], (R0)(R1)

// HVSTEP16 takes the rows of sums in pairs of registers, low and high
// eight.
#define HVSTEP16(a0, a1, b0, b1, c0, c1, d0, d1, e0, e1, f0, f1) \
	HFP16(f0, f1); \
	HVSUM(a0, b0, c0, d0, e0, f0); \
	VSQXTUN  V14.H8, V15.B8; \
	HVSUM(a1, b1, c1, d1, e1, f1); \
	VSQXTUN2 V14.H8, V15.B16; \
	VST1.P   [V15.B16], (R0)(R1)

// func h264LumaHV(dst *byte, ds int, src *byte, ss, w, h int)
TEXT ·h264LumaHV(SB), NOSPLIT, $0-48
	MOVD  dst+0(FP), R0
	MOVD  ds+8(FP), R1
	MOVD  src+16(FP), R2
	MOVD  ss+24(FP), R3
	MOVD  w+32(FP), R4
	MOVD  h+40(FP), R5
	VMOVI $20, V31.B16
	VMOVI $5, V30.B16
	MOVW  $20, R8
	VDUP  R8, V29.H8
	MOVW  $5, R8
	VDUP  R8, V28.H8
	MOVW  $1, R8
	VDUP  R8, V27.H8
	MOVW  $512, R8
	VDUP  R8, V26.H8
	SUB   R3<<1, R2
	SUB   $2, R2
	MOVD  $1, R6
	CMP   $8, R4
	BEQ   hv8
	BGT   hv16
	HFP(S0, V0)
	HFP(S0, V1)
	HFP(S0, V2)
	HFP(S0, V3)
	HFP(S0, V4)

hv4:
	VSIX(HVSTEP4, hv4, hvdone)

hvdone:
	RET

hv8:
	HFP(B8, V0)
	HFP(B8, V1)
	HFP(B8, V2)
	HFP(B8, V3)
	HFP(B8, V4)

hv8loop:
	VSIX(HVSTEP8, hv8loop, hvdone)
	RET

hv16:
	HFP16(V0, V1)
	HFP16(V2, V3)
	HFP16(V4, V5)
	HFP16(V6, V7)
	HFP16(V8, V9)

hv16loop:
	HVSTEP16(V0, V1, V2, V3, V4, V5, V6, V7, V8, V9, V10, V11)
	SUBS $1, R5
	BEQ  hvdone
	HVSTEP16(V2, V3, V4, V5, V6, V7, V8, V9, V10, V11, V0, V1)
	SUBS $1, R5
	BEQ  hvdone
	HVSTEP16(V4, V5, V6, V7, V8, V9, V10, V11, V0, V1, V2, V3)
	SUBS $1, R5
	BEQ  hvdone
	HVSTEP16(V6, V7, V8, V9, V10, V11, V0, V1, V2, V3, V4, V5)
	SUBS $1, R5
	BEQ  hvdone
	HVSTEP16(V8, V9, V10, V11, V0, V1, V2, V3, V4, V5, V6, V7)
	SUBS $1, R5
	BEQ  hvdone
	HVSTEP16(V10, V11, V0, V1, V2, V3, V4, V5, V6, V7, V8, V9)
	SUBS $1, R5
	BNE  hv16loop
	RET

// func h264Avg(dst *byte, ds int, a *byte, as int, b *byte, bs, w, h int)
// Row by row, so dst may be a or b.
TEXT ·h264Avg(SB), NOSPLIT, $0-64
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD a+16(FP), R2
	MOVD as+24(FP), R3
	MOVD b+32(FP), R4
	MOVD bs+40(FP), R5
	MOVD w+48(FP), R6
	MOVD h+56(FP), R7
	CMP  $8, R6
	BEQ  avg8
	BGT  avg16

avg4:
	VLD1.P  (R2)(R3), V0.S[0]
	VLD1.P  (R4)(R5), V1.S[0]
	VURHADD V1.B8, V0.B8, V0.B8
	VST1.P  V0.S[0], (R0)(R1)
	SUBS    $1, R7
	BNE     avg4
	RET

avg8:
	VLD1.P  (R2)(R3), [V0.B8]
	VLD1.P  (R4)(R5), [V1.B8]
	VURHADD V1.B8, V0.B8, V0.B8
	VST1.P  [V0.B8], (R0)(R1)
	SUBS    $1, R7
	BNE     avg8
	RET

avg16:
	VLD1.P  (R2)(R3), [V0.B16]
	VLD1.P  (R4)(R5), [V1.B16]
	VURHADD V1.B16, V0.B16, V0.B16
	VST1.P  [V0.B16], (R0)(R1)
	SUBS    $1, R7
	BNE     avg16
	RET

// CSTEP loads the row at R2 into q and, one sample right, q1, and writes
// the row of dst from them and the row before, p and p1, weighted by A, B,
// C and D in V28..V31: the weights sum to 64, so the halfwords hold the
// sums.
#define CSTEP(kind, p, p1, q, q1) \
	VLD1.P  (R2)(R3), kind(q); \
	VLD1.P  (R9)(R3), kind(q1); \
	VUMULL  V28.B8, p.B8, V16.H8; \
	VUMLAL  V29.B8, p1.B8, V16.H8; \
	VUMLAL  V30.B8, q.B8, V16.H8; \
	VUMLAL  V31.B8, q1.B8, V16.H8; \
	VSRSHR  $6, V16.H8, V16.H8; \
	VXTN    V16.H8, V18.B8

#define CSTEP16(p, p1, q, q1) \
	CSTEP(B16, p, p1, q, q1); \
	VUMULL2 V28.B16, p.B16, V17.H8; \
	VUMLAL2 V29.B16, p1.B16, V17.H8; \
	VUMLAL2 V30.B16, q.B16, V17.H8; \
	VUMLAL2 V31.B16, q1.B16, V17.H8; \
	VSRSHR  $6, V17.H8, V17.H8; \
	VXTN2   V17.H8, V18.B16; \
	VST1.P  [V18.B16], (R0)(R1)

#define CSTEP8(p, p1, q, q1) CSTEP(B8, p, p1, q, q1); VST1.P [V18.B8], (R0)(R1)
#define CSTEP4(p, p1, q, q1) CSTEP(S0, p, p1, q, q1); VST1.P V18.S[0], (R0)(R1)
#define CSTEP2(p, p1, q, q1) CSTEP(H0, p, p1, q, q1); VST1.P V18.H[0], (R0)(R1)

#define CLOOP(kind, step, loop) \
	VLD1.P (R2)(R3), kind(V0); \
	VLD1.P (R9)(R3), kind(V1); \
loop: \
	step(V0, V1, V2, V3); \
	step(V2, V3, V0, V1); \
	SUBS   $2, R5; \
	BNE    loop; \
	RET

// func h264ChromaMC(dst *byte, ds int, src *byte, ss, w, h, abcd int)
TEXT ·h264ChromaMC(SB), NOSPLIT, $0-56
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD src+16(FP), R2
	MOVD ss+24(FP), R3
	MOVD w+32(FP), R4
	MOVD h+40(FP), R5
	MOVD abcd+48(FP), R6
	VMOV R6, V27.S[0]
	VDUP V27.B[0], V28.B16
	VDUP V27.B[1], V29.B16
	VDUP V27.B[2], V30.B16
	VDUP V27.B[3], V31.B16
	ADD  $1, R2, R9
	CMP  $8, R4
	BEQ  cmc8
	BGT  cmc16
	CMP  $4, R4
	BEQ  cmc4
	CLOOP(H0, CSTEP2, cmc2)

cmc4:
	CLOOP(S0, CSTEP4, cmc4loop)

cmc8:
	CLOOP(B8, CSTEP8, cmc8loop)

cmc16:
	CLOOP(B16, CSTEP16, cmc16loop)

// WT weights the halfwords x: x*wt + round, shifted right by denom by
// the negative count in V29, + o, which all fit.
#define WT(x) \
	VMUL  V31.H8, x.H8, x.H8; \
	VADD  V30.H8, x.H8, x.H8; \
	VSSHL V29.H8, x.H8, x.H8; \
	VADD  V28.H8, x.H8, x.H8

#define WSTEP(kind, store) \
	VLD1.P  (R2)(R3), kind(V0); \
	VUXTL   V0.B8, V1.H8; \
	WT(V1); \
	VSQXTUN V1.H8, V2.B8; \
	VST1.P  store, (R0)(R1); \
	SUBS    $1, R5

// func h264Weight(dst *byte, ds int, p *byte, ps, w, h, wt, round, denom, o int)
TEXT ·h264Weight(SB), NOSPLIT, $0-80
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD p+16(FP), R2
	MOVD ps+24(FP), R3
	MOVD w+32(FP), R4
	MOVD h+40(FP), R5
	MOVD wt+48(FP), R6
	VDUP R6, V31.H8
	MOVD round+56(FP), R6
	VDUP R6, V30.H8
	MOVD denom+64(FP), R6
	NEG  R6, R6
	VDUP R6, V29.H8
	MOVD o+72(FP), R6
	VDUP R6, V28.H8
	CMP  $8, R4
	BEQ  wt8
	BGT  wt16

wt4:
	WSTEP(S0, V2.S[0])
	BNE wt4
	RET

wt8:
	WSTEP(B8, [V2.B8])
	BNE wt8
	RET

wt16:
	VLD1.P   (R2)(R3), [V0.B16]
	VUXTL    V0.B8, V1.H8
	VUXTL2   V0.B16, V3.H8
	WT(V1)
	WT(V3)
	VSQXTUN  V1.H8, V2.B8
	VSQXTUN2 V3.H8, V2.B16
	VST1.P   [V2.B16], (R0)(R1)
	SUBS     $1, R5
	BNE      wt16
	RET

// BIWLO and BIWHI weight the halfwords a and b, low or high four, into the
// words acc:
// a*w0 + b*w1 + 1<<denom, shifted right by denom+1 by the negative count
// in V28.
#define BIWLO(a, b, acc) \
	VSMULL V31.H4, a.H4, acc.S4; \
	VSMLAL V30.H4, b.H4, acc.S4; \
	VADD   V29.S4, acc.S4, acc.S4; \
	VSSHL  V28.S4, acc.S4, acc.S4

#define BIWHI(a, b, acc) \
	VSMULL2 V31.H8, a.H8, acc.S4; \
	VSMLAL2 V30.H8, b.H8, acc.S4; \
	VADD    V29.S4, acc.S4, acc.S4; \
	VSSHL   V28.S4, acc.S4, acc.S4

// BIW8 weights the halfwords a and b into the halfwords out, adding o
// saturating, which clips the same.
#define BIW8(a, b, out) \
	BIWLO(a, b, V4); \
	BIWHI(a, b, V5); \
	VSQXTN  V4.S4, out.H4; \
	VSQXTN2 V5.S4, out.H8; \
	VSQADD  V27.H8, out.H8, out.H8

#define BSTEP(kind, store) \
	VLD1.P  (R2)(R3), kind(V0); \
	VLD1.P  (R4)(R5), kind(V1); \
	VUXTL   V0.B8, V2.H8; \
	VUXTL   V1.B8, V3.H8; \
	BIW8(V2, V3, V6); \
	VSQXTUN V6.H8, V7.B8; \
	VST1.P  store, (R0)(R1); \
	SUBS    $1, R7

// func h264Biweight(dst *byte, ds int, a *byte, as int, b *byte, bs, w, h, w0, w1, denom, o int)
// Row by row, so dst may be a or b.
TEXT ·h264Biweight(SB), NOSPLIT, $0-96
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD a+16(FP), R2
	MOVD as+24(FP), R3
	MOVD b+32(FP), R4
	MOVD bs+40(FP), R5
	MOVD w+48(FP), R6
	MOVD h+56(FP), R7
	MOVD w0+64(FP), R8
	VDUP R8, V31.H8
	MOVD w1+72(FP), R8
	VDUP R8, V30.H8
	MOVD denom+80(FP), R8
	MOVD $1, R9
	LSL  R8, R9, R9
	VDUP R9, V29.S4
	ADD  $1, R8
	NEG  R8, R8
	VDUP R8, V28.S4
	MOVD o+88(FP), R8
	VDUP R8, V27.H8
	CMP  $8, R6
	BEQ  biw8
	BGT  biw16

biw4:
	BSTEP(S0, V7.S[0])
	BNE biw4
	RET

biw8:
	BSTEP(B8, [V7.B8])
	BNE biw8
	RET

biw16:
	VLD1.P   (R2)(R3), [V0.B16]
	VLD1.P   (R4)(R5), [V1.B16]
	VUXTL    V0.B8, V2.H8
	VUXTL    V1.B8, V3.H8
	BIW8(V2, V3, V6)
	VUXTL2   V0.B16, V2.H8
	VUXTL2   V1.B16, V3.H8
	BIW8(V2, V3, V8)
	VSQXTUN  V6.H8, V7.B8
	VSQXTUN2 V8.H8, V7.B16
	VST1.P   [V7.B16], (R0)(R1)
	SUBS     $1, R7
	BNE      biw16
	RET

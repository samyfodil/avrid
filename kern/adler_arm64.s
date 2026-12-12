#include "textflag.h"

// Each byte's weight, 32 less its place in a block, in halfwords.
DATA adlerTaps<>+0(SB)/8, $0x001d001e001f0020
DATA adlerTaps<>+8(SB)/8, $0x0019001a001b001c
DATA adlerTaps<>+16(SB)/8, $0x0015001600170018
DATA adlerTaps<>+24(SB)/8, $0x0011001200130014
DATA adlerTaps<>+32(SB)/8, $0x000d000e000f0010
DATA adlerTaps<>+40(SB)/8, $0x0009000a000b000c
DATA adlerTaps<>+48(SB)/8, $0x0005000600070008
DATA adlerTaps<>+56(SB)/8, $0x0001000200030004
GLOBL adlerTaps<>(SB), RODATA|NOPTR, $64

// func adler32Blocks(p *byte, n int, sums *[3]uint32)
// A block at a time: each place's bytes summed in V18-V21, weighed once
// at the end.
TEXT ·adler32Blocks(SB), NOSPLIT, $0-24
	MOVD    p+0(FP), R0
	MOVD    n+8(FP), R1
	MOVD    sums+16(FP), R2
	VEOR    V16.B16, V16.B16, V16.B16 // bytes
	VEOR    V17.B16, V17.B16, V17.B16 // bytes before each block
	VEOR    V18.B16, V18.B16, V18.B16
	VEOR    V19.B16, V19.B16, V19.B16
	VEOR    V20.B16, V20.B16, V20.B16
	VEOR    V21.B16, V21.B16, V21.B16

ad_loop:
	VLD1.P  32(R0), [V0.B16, V1.B16]
	VUXTL   V0.B8, V2.H8
	VUADDW2 V0.B16, V2.H8, V2.H8
	VUADDW  V1.B8, V2.H8, V2.H8
	VUADDW2 V1.B16, V2.H8, V2.H8
	VADD    V16.S4, V17.S4, V17.S4
	VUADDW  V2.H4, V16.S4, V16.S4
	VUADDW2 V2.H8, V16.S4, V16.S4
	VUADDW  V0.B8, V18.H8, V18.H8
	VUADDW2 V0.B16, V19.H8, V19.H8
	VUADDW  V1.B8, V20.H8, V20.H8
	VUADDW2 V1.B16, V21.H8, V21.H8
	SUB     $1, R1
	CBNZ    R1, ad_loop
	MOVD    $adlerTaps<>(SB), R3
	VLD1    (R3), [V22.H8, V23.H8, V24.H8, V25.H8]
	VUMULL  V22.H4, V18.H4, V3.S4
	VUMLAL2 V22.H8, V18.H8, V3.S4
	VUMLAL  V23.H4, V19.H4, V3.S4
	VUMLAL2 V23.H8, V19.H8, V3.S4
	VUMLAL  V24.H4, V20.H4, V3.S4
	VUMLAL2 V24.H8, V20.H8, V3.S4
	VUMLAL  V25.H4, V21.H4, V3.S4
	VUMLAL2 V25.H8, V21.H8, V3.S4
	VADDV   V16.S4, V4
	VADDV   V17.S4, V5
	VADDV   V3.S4, V6
	FMOVS   F4, (R2)
	FMOVS   F5, 4(R2)
	FMOVS   F6, 8(R2)
	RET

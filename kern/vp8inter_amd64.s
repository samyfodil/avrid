#include "textflag.h"

// vp8_sub_pel_filters' taps as signed byte pairs for PMADDUBSW, a word
// apiece: (t0, t5), (t1, t3), (t2, t4), then a zero word.
DATA vp8SixPairs<>+0(SB)/8, $0x0000008000000000
DATA vp8SixPairs<>+8(SB)/8, $0x0000ff7b0cfa0000
DATA vp8SixPairs<>+16(SB)/8, $0x0000f86c24f50102
DATA vp8SixPairs<>+24(SB)/8, $0x0000fa5d32f70000
DATA vp8SixPairs<>+32(SB)/8, $0x0000f04d4df00303
DATA vp8SixPairs<>+40(SB)/8, $0x0000f7325dfa0000
DATA vp8SixPairs<>+48(SB)/8, $0x0000f5246cf80201
DATA vp8SixPairs<>+56(SB)/8, $0x0000fa0c7bff0000
GLOBL vp8SixPairs<>(SB), RODATA|NOPTR, $64

// vp8_bilinear_filters' tap pairs; the first, 128, is never used.
DATA vp8BilPairs<>+0(SB)/8, $0x3050206010700080
DATA vp8BilPairs<>+8(SB)/8, $0x7010602050304040
GLOBL vp8BilPairs<>(SB), RODATA|NOPTR, $16

// Words 256: PMULHRSW by them is (x+64)>>7.
DATA vp8Round7<>+0(SB)/8, $0x0100010001000100
GLOBL vp8Round7<>(SB), RODATA|NOPTR, $8

// A pass filters CX rows starting at SI, R10 apart, into rows at DI, R8
// apart: each output sample takes the samples R9 apart from the one at its
// position in the row (horizontal passes start two samples left of the
// block for the six taps, vertical ones two rows up). The six-tap pairs
// are in X12..X14: PMADDUBSW's sums of (t0, t5) and (t2, t4) lie in
// [-4080, 32640] and are exact, as is their sum, to which (t1, t3) is
// added with signed saturation, which only clips sums over 255 after the
// rounding shift. The bilinear pair is in X12 and its sums stay below
// 32768. X15 holds the words 256.

// SIXLOAD loads the six samples of each output into X0..X5, by mov.
#define SIXLOAD(mov) \
	mov (SI), X0; \
	mov (SI)(R9*1), X1; \
	mov (SI)(R9*2), X2; \
	mov (SI)(BX*1), X3; \
	mov (SI)(R9*4), X4; \
	mov (SI)(R12*1), X5

// SIX8 filters the first 8 lanes into X6's first 8 bytes.
#define SIX8 \
	VPUNPCKLBW X5, X0, X6; \
	VPUNPCKLBW X3, X1, X7; \
	VPUNPCKLBW X4, X2, X8; \
	VPMADDUBSW X12, X6, X6; \
	VPMADDUBSW X13, X7, X7; \
	VPMADDUBSW X14, X8, X8; \
	VPADDW     X8, X6, X6; \
	VPADDSW    X7, X6, X6; \
	VPMULHRSW  X15, X6, X6; \
	VPACKUSWB  X6, X6, X6

// SIX16 filters all 16 lanes into X6.
#define SIX16 \
	VPUNPCKLBW X5, X0, X6; \
	VPUNPCKHBW X5, X0, X0; \
	VPUNPCKLBW X3, X1, X7; \
	VPUNPCKHBW X3, X1, X1; \
	VPUNPCKLBW X4, X2, X8; \
	VPUNPCKHBW X4, X2, X2; \
	VPMADDUBSW X12, X6, X6; \
	VPMADDUBSW X12, X0, X0; \
	VPMADDUBSW X13, X7, X7; \
	VPMADDUBSW X13, X1, X1; \
	VPMADDUBSW X14, X8, X8; \
	VPMADDUBSW X14, X2, X2; \
	VPADDW     X8, X6, X6; \
	VPADDW     X2, X0, X0; \
	VPADDSW    X7, X6, X6; \
	VPADDSW    X1, X0, X0; \
	VPMULHRSW  X15, X6, X6; \
	VPMULHRSW  X15, X0, X0; \
	VPACKUSWB  X0, X6, X6

// NEXTROW moves the pass on a row and loops to l while rows remain.
#define NEXTROW(l) \
	ADDQ R8, DI; \
	ADDQ R10, SI; \
	DECQ CX; \
	JNZ  l

// STEPS sets BX and R12 to 3 and 5 times the step R9.
#define STEPS \
	LEAQ (R9)(R9*2), BX; \
	LEAQ (R9)(R9*4), R12

// func vp8sixtap(dst *byte, ds int, src *byte, ss, fx, fy, w, h int, tmp *byte)
TEXT ·vp8sixtap(SB), NOSPLIT, $0-72
	MOVQ src+16(FP), SI
	MOVQ ss+24(FP), R10
	MOVQ fx+32(FP), DX
	MOVQ fy+40(FP), AX
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), R8
	MOVQ h+56(FP), CX
	MOVQ w+48(FP), R13
	XORQ R11, R11
	TESTQ AX, AX
	JZ   six_h
	MOVQ R10, R9
	SHLQ $1, R9
	SUBQ R9, SI
	TESTQ DX, DX
	JZ   six_v

	// Both: the horizontal pass over h+5 rows into tmp, w apart.
	SUBQ $2, SI
	MOVQ $1, R9
	MOVQ tmp+64(FP), DI
	MOVQ R13, R8
	ADDQ $5, CX
	MOVQ $1, R11
	JMP  six_pass

six_h:
	SUBQ $2, SI
	MOVQ $1, R9
	JMP  six_pass

six_v:
	MOVQ R10, R9
	MOVQ AX, DX

six_pass:
	STEPS
	LEAQ         vp8SixPairs<>(SB), AX
	VPBROADCASTW (AX)(DX*8), X12
	VPBROADCASTW 2(AX)(DX*8), X13
	VPBROADCASTW 4(AX)(DX*8), X14
	VPBROADCASTW vp8Round7<>(SB), X15
	CMPQ         R13, $8
	JEQ          six8
	JLT          six4

six16:
	SIXLOAD(VMOVDQU)
	SIX16
	VMOVDQU X6, (DI)
	NEXTROW(six16)
	JMP     six_next

six8:
	SIXLOAD(VMOVQ)
	SIX8
	VMOVQ X6, (DI)
	NEXTROW(six8)
	JMP   six_next

six4:
	SIXLOAD(VMOVD)
	SIX8
	VMOVD X6, (DI)
	NEXTROW(six4)

six_next:
	TESTQ R11, R11
	JZ    six_done
	XORQ  R11, R11
	MOVQ  dst+0(FP), DI
	MOVQ  ds+8(FP), R8
	MOVQ  tmp+64(FP), SI
	MOVQ  R13, R9
	MOVQ  R13, R10
	MOVQ  h+56(FP), CX
	MOVQ  fy+40(FP), DX
	JMP   six_pass

six_done:
	RET

#define BIL8 \
	VPUNPCKLBW X1, X0, X6; \
	VPMADDUBSW X12, X6, X6; \
	VPMULHRSW  X15, X6, X6; \
	VPACKUSWB  X6, X6, X6

#define BIL16 \
	VPUNPCKLBW X1, X0, X6; \
	VPUNPCKHBW X1, X0, X0; \
	VPMADDUBSW X12, X6, X6; \
	VPMADDUBSW X12, X0, X0; \
	VPMULHRSW  X15, X6, X6; \
	VPMULHRSW  X15, X0, X0; \
	VPACKUSWB  X0, X6, X6

// func vp8bilinear(dst *byte, ds int, src *byte, ss, fx, fy, w, h int, tmp *byte)
TEXT ·vp8bilinear(SB), NOSPLIT, $0-72
	MOVQ src+16(FP), SI
	MOVQ ss+24(FP), R10
	MOVQ fx+32(FP), DX
	MOVQ fy+40(FP), AX
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), R8
	MOVQ h+56(FP), CX
	MOVQ w+48(FP), R13
	XORQ R11, R11
	MOVQ $1, R9
	TESTQ AX, AX
	JZ   bil_pass
	MOVQ R10, R9
	TESTQ DX, DX
	CMOVQEQ AX, DX
	JZ   bil_pass

	// Both: the horizontal pass over h+1 rows into tmp, w apart.
	MOVQ $1, R9
	MOVQ tmp+64(FP), DI
	MOVQ R13, R8
	INCQ CX
	MOVQ $1, R11

bil_pass:
	LEAQ         vp8BilPairs<>(SB), AX
	VPBROADCASTW (AX)(DX*2), X12
	VPBROADCASTW vp8Round7<>(SB), X15
	CMPQ         R13, $8
	JEQ          bil8
	JLT          bil4

bil16:
	VMOVDQU (SI), X0
	VMOVDQU (SI)(R9*1), X1
	BIL16
	VMOVDQU X6, (DI)
	NEXTROW(bil16)
	JMP     bil_next

bil8:
	VMOVQ (SI), X0
	VMOVQ (SI)(R9*1), X1
	BIL8
	VMOVQ X6, (DI)
	NEXTROW(bil8)
	JMP   bil_next

bil4:
	VMOVD (SI), X0
	VMOVD (SI)(R9*1), X1
	BIL8
	VMOVD X6, (DI)
	NEXTROW(bil4)

bil_next:
	TESTQ R11, R11
	JZ    bil_done
	XORQ  R11, R11
	MOVQ  dst+0(FP), DI
	MOVQ  ds+8(FP), R8
	MOVQ  tmp+64(FP), SI
	MOVQ  R13, R9
	MOVQ  R13, R10
	MOVQ  h+56(FP), CX
	MOVQ  fy+40(FP), DX
	JMP   bil_pass

bil_done:
	RET

// func vp8copy(dst *byte, ds int, src *byte, ss, w, h int)
TEXT ·vp8copy(SB), NOSPLIT, $0-48
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), R8
	MOVQ src+16(FP), SI
	MOVQ ss+24(FP), R10
	MOVQ w+32(FP), R13
	MOVQ h+40(FP), CX
	CMPQ R13, $8
	JEQ  copy8
	JLT  copy4

copy16:
	MOVOU (SI), X0
	MOVOU X0, (DI)
	ADDQ  R10, SI
	ADDQ  R8, DI
	DECQ  CX
	JNZ   copy16
	RET

copy8:
	MOVQ (SI), AX
	MOVQ AX, (DI)
	ADDQ R10, SI
	ADDQ R8, DI
	DECQ CX
	JNZ  copy8
	RET

copy4:
	MOVL (SI), AX
	MOVL AX, (DI)
	ADDQ R10, SI
	ADDQ R8, DI
	DECQ CX
	JNZ  copy4
	RET

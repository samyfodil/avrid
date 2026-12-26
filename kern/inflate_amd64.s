#include "textflag.h"

// PSHUFB masks for matches closer than 16 bytes: from 0x000, the first 16
// bytes of the repeating pattern from the 16 at its source; from 0x100,
// the 16 after any 16 of it.
DATA inflatePattern<>+0x000(SB)/8, $0x0000000000000000
DATA inflatePattern<>+0x008(SB)/8, $0x0000000000000000
DATA inflatePattern<>+0x010(SB)/8, $0x0000000000000000 // first 16 bytes, distance 1
DATA inflatePattern<>+0x018(SB)/8, $0x0000000000000000
DATA inflatePattern<>+0x020(SB)/8, $0x0100010001000100 // first 16 bytes, distance 2
DATA inflatePattern<>+0x028(SB)/8, $0x0100010001000100
DATA inflatePattern<>+0x030(SB)/8, $0x0100020100020100 // first 16 bytes, distance 3
DATA inflatePattern<>+0x038(SB)/8, $0x0002010002010002
DATA inflatePattern<>+0x040(SB)/8, $0x0302010003020100 // first 16 bytes, distance 4
DATA inflatePattern<>+0x048(SB)/8, $0x0302010003020100
DATA inflatePattern<>+0x050(SB)/8, $0x0201000403020100 // first 16 bytes, distance 5
DATA inflatePattern<>+0x058(SB)/8, $0x0004030201000403
DATA inflatePattern<>+0x060(SB)/8, $0x0100050403020100 // first 16 bytes, distance 6
DATA inflatePattern<>+0x068(SB)/8, $0x0302010005040302
DATA inflatePattern<>+0x070(SB)/8, $0x0006050403020100 // first 16 bytes, distance 7
DATA inflatePattern<>+0x078(SB)/8, $0x0100060504030201
DATA inflatePattern<>+0x080(SB)/8, $0x0706050403020100 // first 16 bytes, distance 8
DATA inflatePattern<>+0x088(SB)/8, $0x0706050403020100
DATA inflatePattern<>+0x090(SB)/8, $0x0706050403020100 // first 16 bytes, distance 9
DATA inflatePattern<>+0x098(SB)/8, $0x0605040302010008
DATA inflatePattern<>+0x0a0(SB)/8, $0x0706050403020100 // first 16 bytes, distance 10
DATA inflatePattern<>+0x0a8(SB)/8, $0x0504030201000908
DATA inflatePattern<>+0x0b0(SB)/8, $0x0706050403020100 // first 16 bytes, distance 11
DATA inflatePattern<>+0x0b8(SB)/8, $0x04030201000a0908
DATA inflatePattern<>+0x0c0(SB)/8, $0x0706050403020100 // first 16 bytes, distance 12
DATA inflatePattern<>+0x0c8(SB)/8, $0x030201000b0a0908
DATA inflatePattern<>+0x0d0(SB)/8, $0x0706050403020100 // first 16 bytes, distance 13
DATA inflatePattern<>+0x0d8(SB)/8, $0x0201000c0b0a0908
DATA inflatePattern<>+0x0e0(SB)/8, $0x0706050403020100 // first 16 bytes, distance 14
DATA inflatePattern<>+0x0e8(SB)/8, $0x01000d0c0b0a0908
DATA inflatePattern<>+0x0f0(SB)/8, $0x0706050403020100 // first 16 bytes, distance 15
DATA inflatePattern<>+0x0f8(SB)/8, $0x000e0d0c0b0a0908
DATA inflatePattern<>+0x100(SB)/8, $0x0000000000000000
DATA inflatePattern<>+0x108(SB)/8, $0x0000000000000000
DATA inflatePattern<>+0x110(SB)/8, $0x0000000000000000 // next 16 bytes, distance 1
DATA inflatePattern<>+0x118(SB)/8, $0x0000000000000000
DATA inflatePattern<>+0x120(SB)/8, $0x0100010001000100 // next 16 bytes, distance 2
DATA inflatePattern<>+0x128(SB)/8, $0x0100010001000100
DATA inflatePattern<>+0x130(SB)/8, $0x0201000201000201 // next 16 bytes, distance 3
DATA inflatePattern<>+0x138(SB)/8, $0x0100020100020100
DATA inflatePattern<>+0x140(SB)/8, $0x0302010003020100 // next 16 bytes, distance 4
DATA inflatePattern<>+0x148(SB)/8, $0x0302010003020100
DATA inflatePattern<>+0x150(SB)/8, $0x0302010004030201 // next 16 bytes, distance 5
DATA inflatePattern<>+0x158(SB)/8, $0x0100040302010004
DATA inflatePattern<>+0x160(SB)/8, $0x0504030201000504 // next 16 bytes, distance 6
DATA inflatePattern<>+0x168(SB)/8, $0x0100050403020100
DATA inflatePattern<>+0x170(SB)/8, $0x0201000605040302 // next 16 bytes, distance 7
DATA inflatePattern<>+0x178(SB)/8, $0x0302010006050403
DATA inflatePattern<>+0x180(SB)/8, $0x0706050403020100 // next 16 bytes, distance 8
DATA inflatePattern<>+0x188(SB)/8, $0x0706050403020100
DATA inflatePattern<>+0x190(SB)/8, $0x0504030201000807 // next 16 bytes, distance 9
DATA inflatePattern<>+0x198(SB)/8, $0x0403020100080706
DATA inflatePattern<>+0x1a0(SB)/8, $0x0302010009080706 // next 16 bytes, distance 10
DATA inflatePattern<>+0x1a8(SB)/8, $0x0100090807060504
DATA inflatePattern<>+0x1b0(SB)/8, $0x01000a0908070605 // next 16 bytes, distance 11
DATA inflatePattern<>+0x1b8(SB)/8, $0x0908070605040302
DATA inflatePattern<>+0x1c0(SB)/8, $0x0b0a090807060504 // next 16 bytes, distance 12
DATA inflatePattern<>+0x1c8(SB)/8, $0x0706050403020100
DATA inflatePattern<>+0x1d0(SB)/8, $0x0a09080706050403 // next 16 bytes, distance 13
DATA inflatePattern<>+0x1d8(SB)/8, $0x0504030201000c0b
DATA inflatePattern<>+0x1e0(SB)/8, $0x0908070605040302 // next 16 bytes, distance 14
DATA inflatePattern<>+0x1e8(SB)/8, $0x030201000d0c0b0a
DATA inflatePattern<>+0x1f0(SB)/8, $0x0807060504030201 // next 16 bytes, distance 15
DATA inflatePattern<>+0x1f8(SB)/8, $0x01000e0d0c0b0a09
GLOBL inflatePattern<>(SB), RODATA|NOPTR, $512

// REFILL tops the bit buffer BX (R12 bits) up from R9.
#define REFILL \
	SHLXQ R12, (R9), DX; \
	ORQ   DX, BX; \
	MOVL  $63, DX; \
	SUBL  R12, DX; \
	SHRL  $3, DX; \
	ADDQ  DX, R9; \
	ORQ   $56, R12

// LIT stores the one or two literals of entry AX, takes its bits and looks
// the next literal/length code up.
#define LIT \
	SHRXQ AX, BX, BX; \
	MOVL  AX, CX; \
	ANDL  $63, CX; \
	SUBQ  CX, R12; \
	MOVL  AX, CX; \
	SHRL  $16, CX; \
	MOVW  CX, (DI)(R10*1); \
	SHRL  $14, AX; \
	ANDL  $1, AX; \
	LEAQ  1(R10)(AX*1), R10; \
	MOVL  BX, AX; \
	ANDL  $2047, AX; \
	MOVL  (R13)(AX*4), AX

// The bit buffer is in BX and its count in R12, the input pointer in R9
// (R8 the last one a refill may load from), the output in DI with the
// position R10 and its limit R11, the tables in R13 and R14. It returns
// InflateMore (0), InflateEnd (1) or InflateCorrupt (2).
//
// func inflateKernel(s *InflateState, in, out []byte, lit *[InflateLitSize]uint32, dist *[InflateDistSize]uint32, end int) int
TEXT ·inflateKernel(SB), NOSPLIT, $0-88
	MOVQ s+0(FP), AX
	MOVQ 0(AX), BX
	MOVQ 8(AX), R12
	MOVQ in_base+8(FP), R9
	MOVQ in_len+16(FP), R8
	LEAQ -8(R9)(R8*1), R8
	ADDQ 16(AX), R9
	MOVQ out_base+32(FP), DI
	MOVQ 24(AX), R10
	MOVQ lit+56(FP), R13
	MOVQ dist+64(FP), R14
	MOVQ end+72(FP), R11

loop:
	CMPQ  R10, R11
	JGT   more
	CMPQ  R9, R8
	JHI   more
	REFILL
	MOVL  BX, AX
	ANDL  $2047, AX
	MOVL  (R13)(AX*4), AX
	TESTL $0x8000, AX
	JZ    notlit
	LIT
	TESTL $0x8000, AX
	JZ    litmore
	LIT
	TESTL $0x8000, AX
	JZ    litmore
	LIT
	JMP   loop

// A length or another code after literals: refill again first.
litmore:
	CMPQ R9, R8
	JHI  more
	REFILL

notlit:
	TESTL $0x2000, AX
	JNZ   litexc

// The length from entry AX, then the distance from entry DX; SI holds the
// bits before each, for its extra bits.
length:
	MOVQ  BX, SI
	SHRXQ AX, BX, BX
	MOVL  AX, CX
	ANDL  $63, CX
	SUBQ  CX, R12
	BZHIQ CX, SI, SI
	MOVL  AX, CX
	SHRL  $8, CX
	ANDL  $15, CX
	SHRXQ CX, SI, SI
	SHRL  $16, AX
	ADDL  SI, AX
	MOVL  BX, DX
	ANDL  $255, DX
	MOVL  (R14)(DX*4), DX
	TESTL $0x2000, DX
	JNZ   distexc

distgot:
	MOVQ  BX, SI
	SHRXQ DX, BX, BX
	MOVL  DX, CX
	ANDL  $63, CX
	SUBQ  CX, R12
	BZHIQ CX, SI, SI
	MOVL  DX, CX
	SHRL  $8, CX
	ANDL  $15, CX
	SHRXQ CX, SI, SI
	SHRL  $16, DX
	ADDL  SI, DX
	CMPQ  DX, R10
	JGT   corrupt

// A match of AX bytes at distance DX, from CX, until R10 reaches AX. From
// distance 16 it copies 16 bytes at a time; closer, it repeats the
// pattern with shuffles. Stores may run 15 bytes past the match.
	MOVQ R10, CX
	SUBQ DX, CX
	ADDQ R10, AX
	CMPQ DX, $16
	JB   near

far:
	MOVOU (DI)(CX*1), X0
	MOVOU X0, (DI)(R10*1)
	ADDQ  $16, CX
	ADDQ  $16, R10
	CMPQ  R10, AX
	JB    far
	MOVQ  AX, R10
	JMP   loop

near:
	MOVOU  (DI)(CX*1), X0
	SHLQ   $4, DX
	LEAQ   inflatePattern<>(SB), SI
	MOVOU  (SI)(DX*1), X1
	PSHUFB X1, X0
	MOVOU  256(SI)(DX*1), X1

nearloop:
	MOVOU  X0, (DI)(R10*1)
	ADDQ   $16, R10
	PSHUFB X1, X0
	CMPQ   R10, AX
	JB     nearloop
	MOVQ   AX, R10
	JMP    loop

// A link, the end of block or a code that does not exist.
litexc:
	TESTL $0x1000, AX
	JZ    eob
	SHRQ  $11, BX
	SUBQ  $11, R12
	MOVL  AX, CX
	SHRL  $8, CX
	ANDL  $15, CX
	BZHIQ CX, BX, DX
	SHRL  $16, AX
	ADDL  DX, AX
	ANDL  $4095, AX
	MOVL  (R13)(AX*4), AX
	TESTL $0x8000, AX
	JNZ   sublit
	TESTL $0x2000, AX
	JZ    length

eob:
	MOVL  AX, CX
	ANDL  $0xfffff000, CX
	CMPL  CX, $0x12000
	JNE   corrupt
	SHRXQ AX, BX, BX
	ANDL  $63, AX
	SUBQ  AX, R12
	MOVQ  $1, AX
	JMP   done

sublit:
	SHRXQ AX, BX, BX
	MOVL  AX, CX
	ANDL  $63, CX
	SUBQ  CX, R12
	SHRL  $16, AX
	MOVB  AX, (DI)(R10*1)
	INCQ  R10
	JMP   loop

distexc:
	TESTL $0x1000, DX
	JZ    corrupt
	SHRQ  $8, BX
	SUBQ  $8, R12
	MOVL  DX, CX
	SHRL  $8, CX
	ANDL  $15, CX
	BZHIQ CX, BX, SI
	SHRL  $16, DX
	ADDL  SI, DX
	ANDL  $1023, DX
	MOVL  (R14)(DX*4), DX
	TESTL $0x2000, DX
	JNZ   corrupt
	JMP   distgot

more:
	XORL AX, AX

done:
	MOVQ s+0(FP), CX
	MOVQ BX, 0(CX)
	MOVQ R12, 8(CX)
	SUBQ in_base+8(FP), R9
	MOVQ R9, 16(CX)
	MOVQ R10, 24(CX)
	MOVQ AX, ret+80(FP)
	RET

corrupt:
	MOVQ $2, ret+80(FP)
	RET

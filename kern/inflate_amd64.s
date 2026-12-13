#include "textflag.h"

// Length codes 257-285 from byte 0 and distance codes 0-29 from byte 256:
// base (word 0), extra bits (byte 2) and their mask (dword 1).
DATA inflateExtra<>+0x000(SB)/8, $0x0000000000000003 // 257
DATA inflateExtra<>+0x008(SB)/8, $0x0000000000000004 // 258
DATA inflateExtra<>+0x010(SB)/8, $0x0000000000000005 // 259
DATA inflateExtra<>+0x018(SB)/8, $0x0000000000000006 // 260
DATA inflateExtra<>+0x020(SB)/8, $0x0000000000000007 // 261
DATA inflateExtra<>+0x028(SB)/8, $0x0000000000000008 // 262
DATA inflateExtra<>+0x030(SB)/8, $0x0000000000000009 // 263
DATA inflateExtra<>+0x038(SB)/8, $0x000000000000000a // 264
DATA inflateExtra<>+0x040(SB)/8, $0x000000010001000b // 265
DATA inflateExtra<>+0x048(SB)/8, $0x000000010001000d // 266
DATA inflateExtra<>+0x050(SB)/8, $0x000000010001000f // 267
DATA inflateExtra<>+0x058(SB)/8, $0x0000000100010011 // 268
DATA inflateExtra<>+0x060(SB)/8, $0x0000000300020013 // 269
DATA inflateExtra<>+0x068(SB)/8, $0x0000000300020017 // 270
DATA inflateExtra<>+0x070(SB)/8, $0x000000030002001b // 271
DATA inflateExtra<>+0x078(SB)/8, $0x000000030002001f // 272
DATA inflateExtra<>+0x080(SB)/8, $0x0000000700030023 // 273
DATA inflateExtra<>+0x088(SB)/8, $0x000000070003002b // 274
DATA inflateExtra<>+0x090(SB)/8, $0x0000000700030033 // 275
DATA inflateExtra<>+0x098(SB)/8, $0x000000070003003b // 276
DATA inflateExtra<>+0x0a0(SB)/8, $0x0000000f00040043 // 277
DATA inflateExtra<>+0x0a8(SB)/8, $0x0000000f00040053 // 278
DATA inflateExtra<>+0x0b0(SB)/8, $0x0000000f00040063 // 279
DATA inflateExtra<>+0x0b8(SB)/8, $0x0000000f00040073 // 280
DATA inflateExtra<>+0x0c0(SB)/8, $0x0000001f00050083 // 281
DATA inflateExtra<>+0x0c8(SB)/8, $0x0000001f000500a3 // 282
DATA inflateExtra<>+0x0d0(SB)/8, $0x0000001f000500c3 // 283
DATA inflateExtra<>+0x0d8(SB)/8, $0x0000001f000500e3 // 284
DATA inflateExtra<>+0x0e0(SB)/8, $0x0000000000000102 // 285
DATA inflateExtra<>+0x100(SB)/8, $0x0000000000000001 // 0
DATA inflateExtra<>+0x108(SB)/8, $0x0000000000000002 // 1
DATA inflateExtra<>+0x110(SB)/8, $0x0000000000000003 // 2
DATA inflateExtra<>+0x118(SB)/8, $0x0000000000000004 // 3
DATA inflateExtra<>+0x120(SB)/8, $0x0000000100010005 // 4
DATA inflateExtra<>+0x128(SB)/8, $0x0000000100010007 // 5
DATA inflateExtra<>+0x130(SB)/8, $0x0000000300020009 // 6
DATA inflateExtra<>+0x138(SB)/8, $0x000000030002000d // 7
DATA inflateExtra<>+0x140(SB)/8, $0x0000000700030011 // 8
DATA inflateExtra<>+0x148(SB)/8, $0x0000000700030019 // 9
DATA inflateExtra<>+0x150(SB)/8, $0x0000000f00040021 // 10
DATA inflateExtra<>+0x158(SB)/8, $0x0000000f00040031 // 11
DATA inflateExtra<>+0x160(SB)/8, $0x0000001f00050041 // 12
DATA inflateExtra<>+0x168(SB)/8, $0x0000001f00050061 // 13
DATA inflateExtra<>+0x170(SB)/8, $0x0000003f00060081 // 14
DATA inflateExtra<>+0x178(SB)/8, $0x0000003f000600c1 // 15
DATA inflateExtra<>+0x180(SB)/8, $0x0000007f00070101 // 16
DATA inflateExtra<>+0x188(SB)/8, $0x0000007f00070181 // 17
DATA inflateExtra<>+0x190(SB)/8, $0x000000ff00080201 // 18
DATA inflateExtra<>+0x198(SB)/8, $0x000000ff00080301 // 19
DATA inflateExtra<>+0x1a0(SB)/8, $0x000001ff00090401 // 20
DATA inflateExtra<>+0x1a8(SB)/8, $0x000001ff00090601 // 21
DATA inflateExtra<>+0x1b0(SB)/8, $0x000003ff000a0801 // 22
DATA inflateExtra<>+0x1b8(SB)/8, $0x000003ff000a0c01 // 23
DATA inflateExtra<>+0x1c0(SB)/8, $0x000007ff000b1001 // 24
DATA inflateExtra<>+0x1c8(SB)/8, $0x000007ff000b1801 // 25
DATA inflateExtra<>+0x1d0(SB)/8, $0x00000fff000c2001 // 26
DATA inflateExtra<>+0x1d8(SB)/8, $0x00000fff000c3001 // 27
DATA inflateExtra<>+0x1e0(SB)/8, $0x00001fff000d4001 // 28
DATA inflateExtra<>+0x1e8(SB)/8, $0x00001fff000d6001 // 29
GLOBL inflateExtra<>(SB), RODATA|NOPTR, $496

// The two kernels keep the bit buffer in BX and its count in R12, the input
// pointer in R9 (R8 the last one a refill may load from), the output in DI
// with the position R10, the tables in R13 and R14 and inflateExtra in SI.
// They look the next literal/length code up while refilling, which gives
// the same entry when at least 10 bits were left. They return InflateMore
// (0), InflateEnd (1) or InflateCorrupt (2).

// func inflateCodes(s *InflateState, in, out []byte, lit, dist []uint32, end int) int
TEXT ·inflateCodes(SB), NOSPLIT, $0-120
	MOVQ s+0(FP), AX
	MOVQ 0(AX), BX
	MOVQ 8(AX), R12
	MOVQ in_base+8(FP), R9
	MOVQ in_len+16(FP), R8
	LEAQ -8(R9)(R8*1), R8
	ADDQ 16(AX), R9
	MOVQ out_base+32(FP), DI
	MOVQ 24(AX), R10
	MOVQ lit_base+56(FP), R13
	MOVQ dist_base+80(FP), R14
	LEAQ inflateExtra<>(SB), SI

loop:
	CMPQ R10, end+104(FP)
	JGT  more
	CMPQ R9, R8
	JGT  more
	MOVL BX, AX
	ANDL $1023, AX
	MOVL (R13)(AX*4), AX
	MOVQ (R9), DX
	MOVQ R12, CX
	SHLQ CX, DX
	ORQ  DX, BX
	MOVL $63, DX
	SUBL R12, DX
	SHRL $3, DX
	ADDQ DX, R9
	CMPQ R12, $10
	JB   lowbits
	ORQ  $56, R12

litentry:
	TESTL $16, AX
	JNZ   litlink

litgot:
	TESTL $512, AX
	JNZ   corrupt
	MOVL  AX, CX
	ANDL  $15, CX
	SHRQ  CX, BX
	SUBQ  CX, R12
	SHRL  $16, AX
	CMPL  AX, $256
	JAE   length
	MOVB  AL, (DI)(R10*1)
	INCQ  R10
	JMP   loop

litlink:
	SHRQ $10, BX
	SUBQ $10, R12
	MOVL AX, CX
	SHRL $5, CX
	ANDL $15, CX
	MOVL $1, DX
	SHLL CX, DX
	DECL DX
	ANDL BX, DX
	SHRL $16, AX
	ADDL DX, AX
	CMPQ AX, lit_len+64(FP)
	JAE  corrupt
	MOVL (R13)(AX*4), AX
	JMP  litgot

length:
	JEQ     eob
	SUBL    $257, AX
	CMPL    AX, $29
	JAE     corrupt
	MOVBQZX 2(SI)(AX*8), CX
	MOVL    4(SI)(AX*8), DX
	MOVWQZX (SI)(AX*8), AX
	ANDQ    BX, DX
	ADDQ    DX, AX
	SHRQ    CX, BX
	SUBQ    CX, R12

	MOVL  BX, DX
	ANDL  $255, DX
	MOVL  (R14)(DX*4), DX
	TESTL $16, DX
	JNZ   distlink

distgot:
	TESTL   $512, DX
	JNZ     corrupt
	MOVL    DX, CX
	ANDL    $15, CX
	SHRQ    CX, BX
	SUBQ    CX, R12
	SHRL    $16, DX
	CMPL    DX, $30
	JAE     corrupt
	MOVBQZX 258(SI)(DX*8), CX
	MOVL    260(SI)(DX*8), R11
	MOVWQZX 256(SI)(DX*8), DX
	ANDQ    BX, R11
	ADDQ    R11, DX
	SHRQ    CX, BX
	SUBQ    CX, R12
	CMPQ    DX, R10
	JGT     corrupt
	JMP     match

distlink:
	SHRQ $8, BX
	SUBQ $8, R12
	MOVL DX, CX
	SHRL $5, CX
	ANDL $15, CX
	MOVL $1, R11
	SHLL CX, R11
	DECL R11
	ANDL BX, R11
	SHRL $16, DX
	ADDL R11, DX
	CMPQ DX, dist_len+88(FP)
	JAE  corrupt
	MOVL (R14)(DX*4), DX
	JMP  distgot

// A match of AX bytes at distance DX. From distance 16 it copies 16 bytes
// at a time; below, each 16-byte copy from the same source doubles the
// distance. Stores may run 15 bytes past the match.
match:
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
	MOVOU (DI)(CX*1), X0
	MOVOU X0, (DI)(R10*1)
	ADDQ  DX, R10
	CMPQ  R10, AX
	JAE   copied
	ADDQ  DX, DX
	CMPQ  DX, $16
	JB    near
	JMP   far

copied:
	MOVQ AX, R10
	JMP  loop

// The code was looked up before the refill, from fewer than 10 bits.
lowbits:
	ORQ  $56, R12
	MOVL BX, AX
	ANDL $1023, AX
	MOVL (R13)(AX*4), AX
	JMP  litentry

eob:
	MOVQ $1, AX
	JMP  done

more:
	XORL AX, AX

done:
	MOVQ s+0(FP), CX
	MOVQ BX, 0(CX)
	MOVQ R12, 8(CX)
	SUBQ in_base+8(FP), R9
	MOVQ R9, 16(CX)
	MOVQ R10, 24(CX)
	MOVQ AX, ret+112(FP)
	RET

corrupt:
	MOVQ $2, ret+112(FP)
	RET

// inflateCodesBMI2 is inflateCodes with SHLX, SHRX and BZHI.
//
// func inflateCodesBMI2(s *InflateState, in, out []byte, lit, dist []uint32, end int) int
TEXT ·inflateCodesBMI2(SB), NOSPLIT, $0-120
	MOVQ s+0(FP), AX
	MOVQ 0(AX), BX
	MOVQ 8(AX), R12
	MOVQ in_base+8(FP), R9
	MOVQ in_len+16(FP), R8
	LEAQ -8(R9)(R8*1), R8
	ADDQ 16(AX), R9
	MOVQ out_base+32(FP), DI
	MOVQ 24(AX), R10
	MOVQ lit_base+56(FP), R13
	MOVQ dist_base+80(FP), R14
	LEAQ inflateExtra<>(SB), SI

bloop:
	CMPQ  R10, end+104(FP)
	JGT   bmore
	CMPQ  R9, R8
	JGT   bmore
	MOVL  BX, AX
	ANDL  $1023, AX
	MOVL  (R13)(AX*4), AX
	SHLXQ R12, (R9), DX
	ORQ   DX, BX
	MOVL  $63, DX
	SUBL  R12, DX
	SHRL  $3, DX
	ADDQ  DX, R9
	CMPQ  R12, $10
	JB    blowbits
	ORQ   $56, R12

blitentry:
	TESTL $16, AX
	JNZ   blitlink

blitgot:
	TESTL $512, AX
	JNZ   bcorrupt
	MOVL  AX, CX
	ANDL  $15, CX
	SHRXQ CX, BX, BX
	SUBQ  CX, R12
	SHRL  $16, AX
	CMPL  AX, $256
	JAE   blength
	MOVB  AL, (DI)(R10*1)
	INCQ  R10
	JMP   bloop

blitlink:
	SHRQ  $10, BX
	SUBQ  $10, R12
	MOVL  AX, CX
	SHRL  $5, CX
	ANDL  $15, CX
	BZHIQ CX, BX, DX
	SHRL  $16, AX
	ADDL  DX, AX
	CMPQ  AX, lit_len+64(FP)
	JAE   bcorrupt
	MOVL  (R13)(AX*4), AX
	JMP   blitgot

blength:
	JEQ     beob
	SUBL    $257, AX
	CMPL    AX, $29
	JAE     bcorrupt
	MOVBQZX 2(SI)(AX*8), CX
	MOVWQZX (SI)(AX*8), AX
	BZHIQ   CX, BX, DX
	ADDQ    DX, AX
	SHRXQ   CX, BX, BX
	SUBQ    CX, R12

	MOVL  BX, DX
	ANDL  $255, DX
	MOVL  (R14)(DX*4), DX
	TESTL $16, DX
	JNZ   bdistlink

bdistgot:
	TESTL   $512, DX
	JNZ     bcorrupt
	MOVL    DX, CX
	ANDL    $15, CX
	SHRXQ   CX, BX, BX
	SUBQ    CX, R12
	SHRL    $16, DX
	CMPL    DX, $30
	JAE     bcorrupt
	MOVBQZX 258(SI)(DX*8), CX
	MOVWQZX 256(SI)(DX*8), DX
	BZHIQ   CX, BX, R11
	ADDQ    R11, DX
	SHRXQ   CX, BX, BX
	SUBQ    CX, R12
	CMPQ    DX, R10
	JGT     bcorrupt
	JMP     bmatch

bdistlink:
	SHRQ  $8, BX
	SUBQ  $8, R12
	MOVL  DX, CX
	SHRL  $5, CX
	ANDL  $15, CX
	BZHIQ CX, BX, R11
	SHRL  $16, DX
	ADDL  R11, DX
	CMPQ  DX, dist_len+88(FP)
	JAE   bcorrupt
	MOVL  (R14)(DX*4), DX
	JMP   bdistgot

bmatch:
	MOVQ R10, CX
	SUBQ DX, CX
	ADDQ R10, AX
	CMPQ DX, $16
	JB   bnear

bfar:
	MOVOU (DI)(CX*1), X0
	MOVOU X0, (DI)(R10*1)
	ADDQ  $16, CX
	ADDQ  $16, R10
	CMPQ  R10, AX
	JB    bfar
	MOVQ  AX, R10
	JMP   bloop

bnear:
	MOVOU (DI)(CX*1), X0
	MOVOU X0, (DI)(R10*1)
	ADDQ  DX, R10
	CMPQ  R10, AX
	JAE   bcopied
	ADDQ  DX, DX
	CMPQ  DX, $16
	JB    bnear
	JMP   bfar

bcopied:
	MOVQ AX, R10
	JMP  bloop

blowbits:
	ORQ  $56, R12
	MOVL BX, AX
	ANDL $1023, AX
	MOVL (R13)(AX*4), AX
	JMP  blitentry

beob:
	MOVQ $1, AX
	JMP  bdone

bmore:
	XORL AX, AX

bdone:
	MOVQ s+0(FP), CX
	MOVQ BX, 0(CX)
	MOVQ R12, 8(CX)
	SUBQ in_base+8(FP), R9
	MOVQ R9, 16(CX)
	MOVQ R10, 24(CX)
	MOVQ AX, ret+112(FP)
	RET

bcorrupt:
	MOVQ $2, ret+112(FP)
	RET

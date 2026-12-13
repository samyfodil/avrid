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

// The bit buffer is in R1 and its count in R2, the input pointer in R3 (R6
// the last one a refill may load from), the output in R7 with the position
// R4, the tables in R8 and R10 with their lengths in R9 and R11. It looks
// the next literal/length code up while refilling, which gives the same
// entry when at least 10 bits were left. It returns InflateMore (0),
// InflateEnd (1) or InflateCorrupt (2).
//
// func inflateCodes(s *InflateState, in, out []byte, lit, dist []uint32, end int) int
TEXT ·inflateCodes(SB), NOSPLIT, $0-120
	MOVD s+0(FP), R0
	MOVD 0(R0), R1
	MOVD 8(R0), R2
	MOVD 16(R0), R3
	MOVD 24(R0), R4
	MOVD in_base+8(FP), R5
	MOVD in_len+16(FP), R6
	ADD  R5, R6, R6
	SUB  $8, R6, R6
	ADD  R5, R3, R3
	MOVD out_base+32(FP), R7
	MOVD lit_base+56(FP), R8
	MOVD lit_len+64(FP), R9
	MOVD dist_base+80(FP), R10
	MOVD dist_len+88(FP), R11
	MOVD end+104(FP), R12
	MOVD $inflateExtra<>(SB), R13

loop:
	CMP  R12, R4
	BGT  more
	CMP  R6, R3
	BGT  more
	AND   $1023, R1, R15
	MOVWU (R8)(R15<<2), R15
	MOVD  (R3), R14
	LSL   R2, R14, R14
	ORR   R14, R1, R1
	MOVD  $63, R14
	SUB   R2, R14, R14
	ADD   R14>>3, R3, R3
	CMP   $10, R2
	ORR   $56, R2, R2
	BLO   lowbits

litentry:
	TBNZ $4, R15, litlink

litgot:
	TBNZ $9, R15, corrupt
	AND  $15, R15, R16
	LSR  R16, R1, R1
	SUB  R16, R2, R2
	LSR  $16, R15, R15
	CMP  $256, R15
	BHS  length
	MOVB R15, (R7)(R4)
	ADD  $1, R4, R4
	B    loop

litlink:
	LSR   $10, R1, R1
	SUB   $10, R2, R2
	LSR   $5, R15, R16
	AND   $15, R16, R16
	MOVD  $1, R17
	LSL   R16, R17, R17
	SUB   $1, R17, R17
	AND   R1, R17, R17
	ADD   R15>>16, R17, R15
	CMP   R9, R15
	BHS   corrupt
	MOVWU (R8)(R15<<2), R15
	B     litgot

length:
	BEQ   eob
	SUB   $257, R15, R15
	CMP   $29, R15
	BHS   corrupt
	ADD   R15<<3, R13, R16
	MOVHU (R16), R15
	MOVBU 2(R16), R17
	MOVWU 4(R16), R19
	AND   R1, R19, R19
	ADD   R19, R15, R15
	LSR   R17, R1, R1
	SUB   R17, R2, R2

	AND   $255, R1, R16
	MOVWU (R10)(R16<<2), R16
	TBNZ  $4, R16, distlink

distgot:
	TBNZ  $9, R16, corrupt
	AND   $15, R16, R17
	LSR   R17, R1, R1
	SUB   R17, R2, R2
	LSR   $16, R16, R16
	CMP   $30, R16
	BHS   corrupt
	ADD   R16<<3, R13, R17
	MOVHU 256(R17), R16
	MOVBU 258(R17), R19
	MOVWU 260(R17), R20
	AND   R1, R20, R20
	ADD   R20, R16, R16
	LSR   R19, R1, R1
	SUB   R19, R2, R2
	CMP   R4, R16
	BGT   corrupt
	B     match

distlink:
	LSR   $8, R1, R1
	SUB   $8, R2, R2
	LSR   $5, R16, R17
	AND   $15, R17, R17
	MOVD  $1, R19
	LSL   R17, R19, R19
	SUB   $1, R19, R19
	AND   R1, R19, R19
	ADD   R16>>16, R19, R16
	CMP   R11, R16
	BHS   corrupt
	MOVWU (R10)(R16<<2), R16
	B     distgot

// A match of R15 bytes at distance R16, from R20 to R19 until R21. From
// distance 16 it copies 16 bytes at a time; below, each 16-byte copy from
// the same source doubles the distance. Stores may run 15 bytes past the
// match.
match:
	ADD R7, R4, R19
	SUB R16, R19, R20
	ADD R15, R4, R4
	ADD R7, R4, R21
	CMP $16, R16
	BLO near

far:
	LDP.P 16(R20), (R22, R23)
	STP.P (R22, R23), 16(R19)
	CMP   R21, R19
	BLO   far
	B     loop

near:
	LDP (R20), (R22, R23)
	STP (R22, R23), (R19)
	ADD R16, R19, R19
	CMP R21, R19
	BHS loop
	ADD R16, R16, R16
	CMP $16, R16
	BLO near
	B   far

// The code was looked up before the refill, from fewer than 10 bits.
lowbits:
	AND   $1023, R1, R15
	MOVWU (R8)(R15<<2), R15
	B     litentry

eob:
	MOVD $1, R0
	B    done

more:
	MOVD ZR, R0

done:
	MOVD s+0(FP), R16
	MOVD R1, 0(R16)
	MOVD R2, 8(R16)
	SUB  R5, R3, R3
	MOVD R3, 16(R16)
	MOVD R4, 24(R16)
	MOVD R0, ret+112(FP)
	RET

corrupt:
	MOVD $2, R0
	MOVD R0, ret+112(FP)
	RET

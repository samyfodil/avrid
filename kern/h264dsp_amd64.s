#include "textflag.h"

// Words 4 and 2, dwords 32, the dword order VPERMD takes to turn packed
// IDCT rows back into rows, then the byte shuffles spreading tc0 over its
// four lines, splitting four 4-byte rows into columns and pairing p0 with
// q0.
DATA h264Consts<>+0(SB)/8, $0x0004000400040004
DATA h264Consts<>+8(SB)/8, $0x0004000400040004
DATA h264Consts<>+16(SB)/8, $0x0004000400040004
DATA h264Consts<>+24(SB)/8, $0x0004000400040004
DATA h264Consts<>+32(SB)/8, $0x0002000200020002
DATA h264Consts<>+40(SB)/8, $0x0002000200020002
DATA h264Consts<>+48(SB)/8, $0x0002000200020002
DATA h264Consts<>+56(SB)/8, $0x0002000200020002
DATA h264Consts<>+64(SB)/8, $0x0000002000000020
DATA h264Consts<>+72(SB)/8, $0x0000002000000020
DATA h264Consts<>+80(SB)/8, $0x0000002000000020
DATA h264Consts<>+88(SB)/8, $0x0000002000000020
DATA h264Consts<>+96(SB)/8, $0x0000000400000000
DATA h264Consts<>+104(SB)/8, $0x0000000500000001
DATA h264Consts<>+112(SB)/8, $0x0000000600000002
DATA h264Consts<>+120(SB)/8, $0x0000000700000003
DATA h264Consts<>+128(SB)/8, $0x0101010100000000
DATA h264Consts<>+136(SB)/8, $0x0303030302020202
DATA h264Consts<>+144(SB)/8, $0x0d0905010c080400
DATA h264Consts<>+152(SB)/8, $0x0f0b07030e0a0602
DATA h264Consts<>+160(SB)/8, $0x0b030a0209010800
DATA h264Consts<>+168(SB)/8, $0x0f070e060d050c04
GLOBL h264Consts<>(SB), RODATA|NOPTR, $176

// The deblocking filters work in words, a line per lane: 16 lines in Y
// registers, 8 in X. A vertical edge's rows are loaded from DX and CX,
// rows 0 and 8, with R8..R11 holding 3, 5, 6 and 7 times the stride BX.

// ROWSTEPS sets R8..R11 from BX.
#define ROWSTEPS \
	LEAQ (BX)(BX*2), R8; \
	LEAQ (BX)(BX*4), R9; \
	LEAQ (R8)(R8*1), R10; \
	LEAQ (R10)(BX*1), R11

// LOADROWS16 loads the 8 bytes of rows 0..7 into Y0..Y7's low lanes and
// those of rows 8..15 into their high lanes, as words.
#define LOADROWS16 \
	VPMOVZXBW   (DX), X0; \
	VPMOVZXBW   (CX), X8; \
	VINSERTI128 $1, X8, Y0, Y0; \
	VPMOVZXBW   (DX)(BX*1), X1; \
	VPMOVZXBW   (CX)(BX*1), X8; \
	VINSERTI128 $1, X8, Y1, Y1; \
	VPMOVZXBW   (DX)(BX*2), X2; \
	VPMOVZXBW   (CX)(BX*2), X8; \
	VINSERTI128 $1, X8, Y2, Y2; \
	VPMOVZXBW   (DX)(R8*1), X3; \
	VPMOVZXBW   (CX)(R8*1), X8; \
	VINSERTI128 $1, X8, Y3, Y3; \
	VPMOVZXBW   (DX)(BX*4), X4; \
	VPMOVZXBW   (CX)(BX*4), X8; \
	VINSERTI128 $1, X8, Y4, Y4; \
	VPMOVZXBW   (DX)(R9*1), X5; \
	VPMOVZXBW   (CX)(R9*1), X8; \
	VINSERTI128 $1, X8, Y5, Y5; \
	VPMOVZXBW   (DX)(R10*1), X6; \
	VPMOVZXBW   (CX)(R10*1), X8; \
	VINSERTI128 $1, X8, Y6, Y6; \
	VPMOVZXBW   (DX)(R11*1), X7; \
	VPMOVZXBW   (CX)(R11*1), X8; \
	VINSERTI128 $1, X8, Y7, Y7

// TRANSPOSE8W starts transposing the 8×8 words in each lane of Y0..Y7:
// column k is then the low (k even) or high qwords of Y(k/2), rows 0..3,
// and Y(k/2+4), rows 4..7, which the caller interleaves.
#define TRANSPOSE8W \
	VPUNPCKLWD Y1, Y0, Y8; \
	VPUNPCKHWD Y1, Y0, Y9; \
	VPUNPCKLWD Y3, Y2, Y10; \
	VPUNPCKHWD Y3, Y2, Y11; \
	VPUNPCKLWD Y5, Y4, Y12; \
	VPUNPCKHWD Y5, Y4, Y13; \
	VPUNPCKLWD Y7, Y6, Y14; \
	VPUNPCKHWD Y7, Y6, Y15; \
	VPUNPCKLDQ Y10, Y8, Y0; \
	VPUNPCKHDQ Y10, Y8, Y1; \
	VPUNPCKLDQ Y11, Y9, Y2; \
	VPUNPCKHDQ Y11, Y9, Y3; \
	VPUNPCKLDQ Y14, Y12, Y4; \
	VPUNPCKHDQ Y14, Y12, Y5; \
	VPUNPCKLDQ Y15, Y13, Y6; \
	VPUNPCKHDQ Y15, Y13, Y7

// LUMAPARAMS broadcasts alpha and beta, from R12 and R13, into Y14 and
// Y15 and spreads tc0, at SI, over its lines in Y6.
#define LUMAPARAMS \
	VMOVQ        R12, X14; \
	VPBROADCASTW X14, Y14; \
	VMOVQ        R13, X15; \
	VPBROADCASTW X15, Y15; \
	VMOVD        (SI), X6; \
	VPSHUFB      h264Consts<>+128(SB), X6, X6; \
	VPMOVSXBW    X6, Y6

// LUMAFILTER is h264LumaEdgeRef on p2..q2 in Y8..Y13, leaving p1', p0',
// q0' and q1' in Y8, Y10, Y11 and Y13. Lanes not filtered get tc0 0.
#define LUMAFILTER \
	VPSUBW   Y11, Y10, Y0; \
	VPABSW   Y0, Y0; \
	VPCMPGTW Y0, Y14, Y7; \
	VPSUBW   Y10, Y9, Y0; \
	VPABSW   Y0, Y0; \
	VPCMPGTW Y0, Y15, Y0; \
	VPAND    Y0, Y7, Y7; \
	VPSUBW   Y11, Y12, Y0; \
	VPABSW   Y0, Y0; \
	VPCMPGTW Y0, Y15, Y0; \
	VPAND    Y0, Y7, Y7; \
	VPSRAW   $15, Y6, Y0; \
	VPANDN   Y7, Y0, Y7; \
	VPAND    Y7, Y6, Y6; \
	VPSUBW   Y10, Y8, Y0; \
	VPABSW   Y0, Y0; \
	VPCMPGTW Y0, Y15, Y1; \
	VPAND    Y7, Y1, Y1; \
	VPSUBW   Y11, Y13, Y0; \
	VPABSW   Y0, Y0; \
	VPCMPGTW Y0, Y15, Y2; \
	VPAND    Y7, Y2, Y2; \
	VPAVGW   Y11, Y10, Y3; \
	VPXOR    Y4, Y4, Y4; \
	VPSUBW   Y6, Y4, Y4; \
	VPADDW   Y3, Y8, Y0; \
	VPSRLW   $1, Y0, Y0; \
	VPSUBW   Y9, Y0, Y0; \
	VPMINSW  Y6, Y0, Y0; \
	VPMAXSW  Y4, Y0, Y0; \
	VPAND    Y1, Y0, Y0; \
	VPADDW   Y9, Y0, Y8; \
	VPADDW   Y3, Y13, Y0; \
	VPSRLW   $1, Y0, Y0; \
	VPSUBW   Y12, Y0, Y0; \
	VPMINSW  Y6, Y0, Y0; \
	VPMAXSW  Y4, Y0, Y0; \
	VPAND    Y2, Y0, Y0; \
	VPADDW   Y12, Y0, Y13; \
	VPSUBW   Y1, Y6, Y6; \
	VPSUBW   Y2, Y6, Y6; \
	VPSUBW   Y10, Y11, Y0; \
	VPSLLW   $2, Y0, Y0; \
	VPADDW   Y9, Y0, Y0; \
	VPSUBW   Y12, Y0, Y0; \
	VPADDW   h264Consts<>+0(SB), Y0, Y0; \
	VPSRAW   $3, Y0, Y0; \
	VPXOR    Y4, Y4, Y4; \
	VPSUBW   Y6, Y4, Y4; \
	VPMINSW  Y6, Y0, Y0; \
	VPMAXSW  Y4, Y0, Y0; \
	VPADDW   Y0, Y10, Y10; \
	VPSUBW   Y0, Y11, Y11

// func h264DeblockLumaH(p *byte, xs, alpha, beta int, tc0 *[4]int8)
TEXT ·h264DeblockLumaH(SB), NOSPLIT, $0-40
	MOVQ      p+0(FP), AX
	MOVQ      xs+8(FP), BX
	MOVQ alpha+16(FP), R12
	MOVQ beta+24(FP), R13
	MOVQ tc0+32(FP), SI
	LEAQ      (BX)(BX*2), CX
	MOVQ      AX, DX
	SUBQ      CX, DX
	VPMOVZXBW (DX), Y8
	VPMOVZXBW (DX)(BX*1), Y9
	VPMOVZXBW (DX)(BX*2), Y10
	VPMOVZXBW (AX), Y11
	VPMOVZXBW (AX)(BX*1), Y12
	VPMOVZXBW (AX)(BX*2), Y13
	LUMAPARAMS
	LUMAFILTER
	VPACKUSWB    Y10, Y8, Y0
	VPERMQ       $0xd8, Y0, Y0
	VMOVDQU      X0, (DX)(BX*1)
	VEXTRACTI128 $1, Y0, (DX)(BX*2)
	VPACKUSWB    Y13, Y11, Y0
	VPERMQ       $0xd8, Y0, Y0
	VMOVDQU      X0, (AX)
	VEXTRACTI128 $1, Y0, (AX)(BX*1)
	VZEROUPPER
	RET

// STORE4 stores the 4-byte rows in the dwords of X4 and X5 at DX.
#define STORE4 \
	VMOVD   X4, (DX); \
	VPEXTRD $1, X4, (DX)(BX*1); \
	VPEXTRD $2, X4, (DX)(BX*2); \
	VPEXTRD $3, X4, (DX)(R8*1); \
	VMOVD   X5, (DX)(BX*4); \
	VPEXTRD $1, X5, (DX)(R9*1); \
	VPEXTRD $2, X5, (DX)(R10*1); \
	VPEXTRD $3, X5, (DX)(R11*1)

// func h264DeblockLumaV(p *byte, ys, alpha, beta int, tc0 *[4]int8)
TEXT ·h264DeblockLumaV(SB), NOSPLIT, $0-40
	MOVQ p+0(FP), AX
	MOVQ ys+8(FP), BX
	MOVQ alpha+16(FP), R12
	MOVQ beta+24(FP), R13
	MOVQ tc0+32(FP), SI
	ROWSTEPS
	LEAQ -4(AX), DX
	LEAQ (DX)(BX*8), CX
	LOADROWS16
	TRANSPOSE8W
	VPUNPCKHQDQ Y4, Y0, Y8
	VPUNPCKLQDQ Y5, Y1, Y9
	VPUNPCKHQDQ Y5, Y1, Y10
	VPUNPCKLQDQ Y6, Y2, Y11
	VPUNPCKHQDQ Y6, Y2, Y12
	VPUNPCKLQDQ Y7, Y3, Y13
	LUMAPARAMS
	LUMAFILTER
	VPACKUSWB    Y11, Y8, Y0
	VPACKUSWB    Y13, Y10, Y1
	VPUNPCKLBW   Y1, Y0, Y2
	VPUNPCKHBW   Y1, Y0, Y3
	VPUNPCKLWD   Y3, Y2, Y4
	VPUNPCKHWD   Y3, Y2, Y5
	LEAQ         -2(AX), DX
	STORE4
	VEXTRACTI128 $1, Y4, X4
	VEXTRACTI128 $1, Y5, X5
	LEAQ         (DX)(BX*8), DX
	STORE4
	VZEROUPPER
	RET

// INTRAPARAMS broadcasts alpha, beta and alpha2, from R12..R14, into
// Y0, Y1 and Y2.
#define INTRAPARAMS \
	VMOVQ        R12, X0; \
	VPBROADCASTW X0, Y0; \
	VMOVQ        R13, X1; \
	VPBROADCASTW X1, Y1; \
	VMOVQ        R14, X2; \
	VPBROADCASTW X2, Y2

// LUMAINTRA is h264LumaEdgeIntraRef on p3..q3 in Y8..Y15, leaving p2'
// in Y9, p1' in Y2, p0' in Y5, q0' in Y12, q1' in Y3 and q2' in Y14.
// Y4 is where a line is filtered at all, Y6 and Y7 where p and q take
// the strong filter.
#define LUMAINTRA \
	VPSUBW    Y12, Y11, Y3; \
	VPABSW    Y3, Y3; \
	VPCMPGTW  Y3, Y0, Y4; \
	VPCMPGTW  Y3, Y2, Y5; \
	VPSUBW    Y11, Y10, Y3; \
	VPABSW    Y3, Y3; \
	VPCMPGTW  Y3, Y1, Y3; \
	VPAND     Y3, Y4, Y4; \
	VPSUBW    Y12, Y13, Y3; \
	VPABSW    Y3, Y3; \
	VPCMPGTW  Y3, Y1, Y3; \
	VPAND     Y3, Y4, Y4; \
	VPAND     Y4, Y5, Y5; \
	VPSUBW    Y11, Y9, Y3; \
	VPABSW    Y3, Y3; \
	VPCMPGTW  Y3, Y1, Y3; \
	VPAND     Y5, Y3, Y6; \
	VPSUBW    Y12, Y14, Y3; \
	VPABSW    Y3, Y3; \
	VPCMPGTW  Y3, Y1, Y3; \
	VPAND     Y5, Y3, Y7; \
	VPADDW    Y12, Y11, Y0; \
	VPADDW    Y10, Y0, Y1; \
	VPADDW    Y9, Y1, Y2; \
	VPADDW    h264Consts<>+32(SB), Y2, Y2; \
	VPSRLW    $2, Y2, Y2; \
	VPADDW    Y1, Y1, Y3; \
	VPADDW    Y9, Y3, Y3; \
	VPADDW    Y13, Y3, Y3; \
	VPADDW    h264Consts<>+0(SB), Y3, Y3; \
	VPSRLW    $3, Y3, Y3; \
	VPADDW    Y9, Y8, Y5; \
	VPADDW    Y5, Y5, Y5; \
	VPADDW    Y9, Y5, Y5; \
	VPADDW    Y1, Y5, Y5; \
	VPADDW    h264Consts<>+0(SB), Y5, Y5; \
	VPSRLW    $3, Y5, Y5; \
	VPBLENDVB Y6, Y5, Y9, Y9; \
	VPBLENDVB Y6, Y2, Y10, Y2; \
	VPADDW    Y10, Y10, Y5; \
	VPADDW    Y11, Y5, Y5; \
	VPADDW    Y13, Y5, Y5; \
	VPADDW    h264Consts<>+32(SB), Y5, Y5; \
	VPSRLW    $2, Y5, Y5; \
	VPBLENDVB Y6, Y3, Y5, Y5; \
	VPBLENDVB Y4, Y5, Y11, Y5; \
	VPADDW    Y13, Y0, Y1; \
	VPADDW    Y14, Y1, Y3; \
	VPADDW    h264Consts<>+32(SB), Y3, Y3; \
	VPSRLW    $2, Y3, Y3; \
	VPADDW    Y1, Y1, Y0; \
	VPADDW    Y14, Y0, Y0; \
	VPADDW    Y10, Y0, Y0; \
	VPADDW    h264Consts<>+0(SB), Y0, Y0; \
	VPSRLW    $3, Y0, Y0; \
	VPADDW    Y14, Y15, Y6; \
	VPADDW    Y6, Y6, Y6; \
	VPADDW    Y14, Y6, Y6; \
	VPADDW    Y1, Y6, Y6; \
	VPADDW    h264Consts<>+0(SB), Y6, Y6; \
	VPSRLW    $3, Y6, Y6; \
	VPBLENDVB Y7, Y6, Y14, Y14; \
	VPBLENDVB Y7, Y3, Y13, Y3; \
	VPADDW    Y13, Y13, Y1; \
	VPADDW    Y12, Y1, Y1; \
	VPADDW    Y10, Y1, Y1; \
	VPADDW    h264Consts<>+32(SB), Y1, Y1; \
	VPSRLW    $2, Y1, Y1; \
	VPBLENDVB Y7, Y0, Y1, Y1; \
	VPBLENDVB Y4, Y1, Y12, Y12

// func h264DeblockLumaIntraH(p *byte, xs, alpha, beta, alpha2 int)
TEXT ·h264DeblockLumaIntraH(SB), NOSPLIT, $0-40
	MOVQ      p+0(FP), AX
	MOVQ      xs+8(FP), BX
	MOVQ alpha+16(FP), R12
	MOVQ beta+24(FP), R13
	MOVQ alpha2+32(FP), R14
	LEAQ      (BX)(BX*2), CX
	MOVQ      AX, DX
	SUBQ      CX, DX
	SUBQ      BX, DX
	VPMOVZXBW (DX), Y8
	VPMOVZXBW (DX)(BX*1), Y9
	VPMOVZXBW (DX)(BX*2), Y10
	VPMOVZXBW (DX)(CX*1), Y11
	VPMOVZXBW (AX), Y12
	VPMOVZXBW (AX)(BX*1), Y13
	VPMOVZXBW (AX)(BX*2), Y14
	VPMOVZXBW (AX)(CX*1), Y15
	INTRAPARAMS
	LUMAINTRA
	VPACKUSWB    Y2, Y9, Y0
	VPERMQ       $0xd8, Y0, Y0
	VMOVDQU      X0, (DX)(BX*1)
	VEXTRACTI128 $1, Y0, (DX)(BX*2)
	VPACKUSWB    Y12, Y5, Y0
	VPERMQ       $0xd8, Y0, Y0
	VMOVDQU      X0, (DX)(CX*1)
	VEXTRACTI128 $1, Y0, (AX)
	VPACKUSWB    Y14, Y3, Y0
	VPERMQ       $0xd8, Y0, Y0
	VMOVDQU      X0, (AX)(BX*1)
	VEXTRACTI128 $1, Y0, (AX)(BX*2)
	VZEROUPPER
	RET

// STORE8 stores the 8-byte rows in the qwords of X7, X10, X11 and X13
// at DX.
#define STORE8 \
	VMOVQ   X7, (DX); \
	VPEXTRQ $1, X7, (DX)(BX*1); \
	VMOVQ   X10, (DX)(BX*2); \
	VPEXTRQ $1, X10, (DX)(R8*1); \
	VMOVQ   X11, (DX)(BX*4); \
	VPEXTRQ $1, X11, (DX)(R9*1); \
	VMOVQ   X13, (DX)(R10*1); \
	VPEXTRQ $1, X13, (DX)(R11*1)

// func h264DeblockLumaIntraV(p *byte, ys, alpha, beta, alpha2 int)
TEXT ·h264DeblockLumaIntraV(SB), NOSPLIT, $0-40
	MOVQ p+0(FP), AX
	MOVQ ys+8(FP), BX
	MOVQ alpha+16(FP), R12
	MOVQ beta+24(FP), R13
	MOVQ alpha2+32(FP), R14
	ROWSTEPS
	LEAQ -4(AX), DX
	LEAQ (DX)(BX*8), CX
	LOADROWS16
	TRANSPOSE8W
	VPUNPCKLQDQ Y4, Y0, Y8
	VPUNPCKHQDQ Y4, Y0, Y9
	VPUNPCKLQDQ Y5, Y1, Y10
	VPUNPCKHQDQ Y5, Y1, Y11
	VPUNPCKLQDQ Y6, Y2, Y12
	VPUNPCKHQDQ Y6, Y2, Y13
	VPUNPCKLQDQ Y7, Y3, Y14
	VPUNPCKHQDQ Y7, Y3, Y15
	INTRAPARAMS
	LUMAINTRA
	VPACKUSWB    Y2, Y8, Y0
	VPACKUSWB    Y5, Y9, Y1
	VPACKUSWB    Y14, Y12, Y4
	VPACKUSWB    Y15, Y3, Y6
	VPUNPCKLBW   Y1, Y0, Y7
	VPUNPCKHBW   Y1, Y0, Y10
	VPUNPCKLBW   Y6, Y4, Y11
	VPUNPCKHBW   Y6, Y4, Y13
	VPUNPCKLWD   Y10, Y7, Y0
	VPUNPCKHWD   Y10, Y7, Y1
	VPUNPCKLWD   Y13, Y11, Y4
	VPUNPCKHWD   Y13, Y11, Y6
	VPUNPCKLDQ   Y4, Y0, Y7
	VPUNPCKHDQ   Y4, Y0, Y10
	VPUNPCKLDQ   Y6, Y1, Y11
	VPUNPCKHDQ   Y6, Y1, Y13
	STORE8
	VEXTRACTI128 $1, Y7, X7
	VEXTRACTI128 $1, Y10, X10
	VEXTRACTI128 $1, Y11, X11
	VEXTRACTI128 $1, Y13, X13
	MOVQ         CX, DX
	STORE8
	VZEROUPPER
	RET

// CHROMAMASK leaves in X7 where alpha in X14 and beta in X15 pass p1..q1
// in X8..X11.
#define CHROMAMASK \
	VPSUBW   X10, X9, X0; \
	VPABSW   X0, X0; \
	VPCMPGTW X0, X14, X7; \
	VPSUBW   X9, X8, X0; \
	VPABSW   X0, X0; \
	VPCMPGTW X0, X15, X0; \
	VPAND    X0, X7, X7; \
	VPSUBW   X10, X11, X0; \
	VPABSW   X0, X0; \
	VPCMPGTW X0, X15, X0; \
	VPAND    X0, X7, X7

// CHROMAFILTER is h264ChromaEdgeRef on p1..q1 in X8..X11 with tc0 per
// line in X6, leaving p0' and q0' in X9 and X10.
#define CHROMAFILTER \
	CHROMAMASK; \
	VPSRAW   $15, X6, X0; \
	VPANDN   X7, X0, X7; \
	VPCMPEQW X0, X0, X0; \
	VPSUBW   X0, X6, X6; \
	VPAND    X7, X6, X6; \
	VPSUBW   X9, X10, X0; \
	VPSLLW   $2, X0, X0; \
	VPADDW   X8, X0, X0; \
	VPSUBW   X11, X0, X0; \
	VPADDW   h264Consts<>+0(SB), X0, X0; \
	VPSRAW   $3, X0, X0; \
	VPXOR    X1, X1, X1; \
	VPSUBW   X6, X1, X1; \
	VPMINSW  X6, X0, X0; \
	VPMAXSW  X1, X0, X0; \
	VPADDW   X0, X9, X9; \
	VPSUBW   X0, X10, X10

// CHROMAINTRA is h264ChromaEdgeIntraRef on p1..q1 in X8..X11, leaving p0'
// and q0' in X9 and X10.
#define CHROMAINTRA \
	CHROMAMASK; \
	VPADDW    X8, X8, X0; \
	VPADDW    X9, X0, X0; \
	VPADDW    X11, X0, X0; \
	VPADDW    h264Consts<>+32(SB), X0, X0; \
	VPSRLW    $2, X0, X0; \
	VPBLENDVB X7, X0, X9, X9; \
	VPADDW    X11, X11, X0; \
	VPADDW    X10, X0, X0; \
	VPADDW    X8, X0, X0; \
	VPADDW    h264Consts<>+32(SB), X0, X0; \
	VPSRLW    $2, X0, X0; \
	VPBLENDVB X7, X0, X10, X10

// CHROMAPARAMS broadcasts alpha and beta, from R12 and R13, into X14
// and X15.
#define CHROMAPARAMS \
	VMOVQ        R12, X14; \
	VPBROADCASTW X14, X14; \
	VMOVQ        R13, X15; \
	VPBROADCASTW X15, X15

// CHROMATC0 spreads tc0, at SI, over its pairs of lines in X6.
#define CHROMATC0 \
	VMOVD      (SI), X6; \
	VPMOVSXBW  X6, X6; \
	VPUNPCKLWD X6, X6, X6

// CHROMALOADH loads the rows p1..q1 of a horizontal edge at AX, BX
// apart, into X8..X11, leaving DX at p1.
#define CHROMALOADH \
	MOVQ      AX, DX; \
	SUBQ      BX, DX; \
	SUBQ      BX, DX; \
	VPMOVZXBW (DX), X8; \
	VPMOVZXBW (DX)(BX*1), X9; \
	VPMOVZXBW (AX), X10; \
	VPMOVZXBW (AX)(BX*1), X11

// CHROMASTOREH stores p0' and q0'.
#define CHROMASTOREH \
	VPACKUSWB X10, X9, X0; \
	VMOVQ     X0, (DX)(BX*1); \
	VPEXTRQ   $1, X0, (AX)

// CHROMALOADV loads the 4 samples p1..q1 of the 8 lines of a vertical
// edge at AX, BX apart, into X8..X11, setting R8..R11.
#define CHROMALOADV \
	ROWSTEPS; \
	LEAQ        -2(AX), DX; \
	LEAQ        (DX)(BX*4), CX; \
	VMOVD       (DX), X0; \
	VPINSRD     $1, (DX)(BX*1), X0, X0; \
	VPINSRD     $2, (DX)(BX*2), X0, X0; \
	VPINSRD     $3, (DX)(R8*1), X0, X0; \
	VMOVD       (CX), X1; \
	VPINSRD     $1, (CX)(BX*1), X1, X1; \
	VPINSRD     $2, (CX)(BX*2), X1, X1; \
	VPINSRD     $3, (CX)(R8*1), X1, X1; \
	VMOVDQU     h264Consts<>+144(SB), X2; \
	VPSHUFB     X2, X0, X0; \
	VPSHUFB     X2, X1, X1; \
	VPUNPCKLDQ  X1, X0, X3; \
	VPUNPCKHDQ  X1, X0, X4; \
	VPXOR       X5, X5, X5; \
	VPUNPCKLBW  X5, X3, X8; \
	VPUNPCKHBW  X5, X3, X9; \
	VPUNPCKLBW  X5, X4, X10; \
	VPUNPCKHBW  X5, X4, X11

// CHROMASTOREV stores p0' and q0' of the 8 lines.
#define CHROMASTOREV \
	VPACKUSWB X10, X9, X0; \
	VPSHUFB   h264Consts<>+160(SB), X0, X0; \
	LEAQ      -1(AX), DX; \
	VPEXTRW   $0, X0, (DX); \
	VPEXTRW   $1, X0, (DX)(BX*1); \
	VPEXTRW   $2, X0, (DX)(BX*2); \
	VPEXTRW   $3, X0, (DX)(R8*1); \
	VPEXTRW   $4, X0, (DX)(BX*4); \
	VPEXTRW   $5, X0, (DX)(R9*1); \
	VPEXTRW   $6, X0, (DX)(R10*1); \
	VPEXTRW   $7, X0, (DX)(R11*1)

// func h264DeblockChromaH(p *byte, xs, alpha, beta int, tc0 *[4]int8)
TEXT ·h264DeblockChromaH(SB), NOSPLIT, $0-40
	MOVQ p+0(FP), AX
	MOVQ xs+8(FP), BX
	MOVQ alpha+16(FP), R12
	MOVQ beta+24(FP), R13
	MOVQ tc0+32(FP), SI
	CHROMALOADH
	CHROMAPARAMS
	CHROMATC0
	CHROMAFILTER
	CHROMASTOREH
	RET

// func h264DeblockChromaV(p *byte, ys, alpha, beta int, tc0 *[4]int8)
TEXT ·h264DeblockChromaV(SB), NOSPLIT, $0-40
	MOVQ p+0(FP), AX
	MOVQ ys+8(FP), BX
	MOVQ alpha+16(FP), R12
	MOVQ beta+24(FP), R13
	MOVQ tc0+32(FP), SI
	CHROMALOADV
	CHROMAPARAMS
	CHROMATC0
	CHROMAFILTER
	CHROMASTOREV
	RET

// func h264DeblockChromaIntraH(p *byte, xs, alpha, beta int)
TEXT ·h264DeblockChromaIntraH(SB), NOSPLIT, $0-32
	MOVQ p+0(FP), AX
	MOVQ xs+8(FP), BX
	MOVQ alpha+16(FP), R12
	MOVQ beta+24(FP), R13
	CHROMALOADH
	CHROMAPARAMS
	CHROMAINTRA
	CHROMASTOREH
	RET

// func h264DeblockChromaIntraV(p *byte, ys, alpha, beta int)
TEXT ·h264DeblockChromaIntraV(SB), NOSPLIT, $0-32
	MOVQ p+0(FP), AX
	MOVQ ys+8(FP), BX
	MOVQ alpha+16(FP), R12
	MOVQ beta+24(FP), R13
	CHROMALOADV
	CHROMAPARAMS
	CHROMAINTRA
	CHROMASTOREV
	RET

// TRANSPOSE4D transposes the 4×4 dwords in X0..X3.
#define TRANSPOSE4D \
	VPUNPCKLDQ  X1, X0, X4; \
	VPUNPCKHDQ  X1, X0, X5; \
	VPUNPCKLDQ  X3, X2, X6; \
	VPUNPCKHDQ  X3, X2, X7; \
	VPUNPCKLQDQ X6, X4, X0; \
	VPUNPCKHQDQ X6, X4, X1; \
	VPUNPCKLQDQ X7, X5, X2; \
	VPUNPCKHQDQ X7, X5, X3

// IDCT4PASS runs the 4-point transform on d0..d3 in X0..X3, a block row
// or column per lane.
#define IDCT4PASS \
	VPADDD X2, X0, X4; \
	VPSUBD X2, X0, X5; \
	VPSRAD $1, X1, X6; \
	VPSUBD X3, X6, X6; \
	VPSRAD $1, X3, X7; \
	VPADDD X7, X1, X7; \
	VPADDD X7, X4, X0; \
	VPADDD X6, X5, X1; \
	VPSUBD X6, X5, X2; \
	VPSUBD X7, X4, X3

// func h264IDCT4(dst *byte, stride int, c *[16]int32)
TEXT ·h264IDCT4(SB), NOSPLIT, $0-24
	MOVQ    dst+0(FP), AX
	MOVQ    stride+8(FP), BX
	MOVQ    c+16(FP), SI
	VMOVDQU (SI), X0
	VMOVDQU 16(SI), X1
	VMOVDQU 32(SI), X2
	VMOVDQU 48(SI), X3
	TRANSPOSE4D
	IDCT4PASS
	TRANSPOSE4D
	VPADDD     h264Consts<>+64(SB), X0, X0
	IDCT4PASS
	LEAQ       (BX)(BX*2), CX
	VPSRAD     $6, X0, X0
	VPSRAD     $6, X1, X1
	VPSRAD     $6, X2, X2
	VPSRAD     $6, X3, X3
	VPMOVZXBD  (AX), X4
	VPMOVZXBD  (AX)(BX*1), X5
	VPMOVZXBD  (AX)(BX*2), X6
	VPMOVZXBD  (AX)(CX*1), X7
	VPADDD     X4, X0, X0
	VPADDD     X5, X1, X1
	VPADDD     X6, X2, X2
	VPADDD     X7, X3, X3
	VPACKSSDW  X1, X0, X0
	VPACKSSDW  X3, X2, X2
	VPACKUSWB  X2, X0, X0
	VMOVD      X0, (AX)
	VPEXTRD    $1, X0, (AX)(BX*1)
	VPEXTRD    $2, X0, (AX)(BX*2)
	VPEXTRD    $3, X0, (AX)(CX*1)
	RET

// TRANSPOSE8D transposes the 8×8 dwords in Y0..Y7 into Y8..Y15.
#define TRANSPOSE8D \
	VPUNPCKLDQ  Y1, Y0, Y8; \
	VPUNPCKHDQ  Y1, Y0, Y9; \
	VPUNPCKLDQ  Y3, Y2, Y10; \
	VPUNPCKHDQ  Y3, Y2, Y11; \
	VPUNPCKLDQ  Y5, Y4, Y12; \
	VPUNPCKHDQ  Y5, Y4, Y13; \
	VPUNPCKLDQ  Y7, Y6, Y14; \
	VPUNPCKHDQ  Y7, Y6, Y15; \
	VPUNPCKLQDQ Y10, Y8, Y0; \
	VPUNPCKHQDQ Y10, Y8, Y1; \
	VPUNPCKLQDQ Y11, Y9, Y2; \
	VPUNPCKHQDQ Y11, Y9, Y3; \
	VPUNPCKLQDQ Y14, Y12, Y4; \
	VPUNPCKHQDQ Y14, Y12, Y5; \
	VPUNPCKLQDQ Y15, Y13, Y6; \
	VPUNPCKHQDQ Y15, Y13, Y7; \
	VPERM2I128  $0x20, Y4, Y0, Y8; \
	VPERM2I128  $0x31, Y4, Y0, Y12; \
	VPERM2I128  $0x20, Y5, Y1, Y9; \
	VPERM2I128  $0x31, Y5, Y1, Y13; \
	VPERM2I128  $0x20, Y6, Y2, Y10; \
	VPERM2I128  $0x31, Y6, Y2, Y14; \
	VPERM2I128  $0x20, Y7, Y3, Y11; \
	VPERM2I128  $0x31, Y7, Y3, Y15

// IDCT8PASS is idct8Row on d0..d7 in Y8..Y15, a block row or column per
// lane, leaving its outputs in Y0..Y7.
#define IDCT8PASS \
	VPADDD     Y12, Y8, Y0; \
	VPSUBD     Y12, Y8, Y1; \
	VPSRAD     $1, Y10, Y2; \
	VPSUBD     Y14, Y2, Y2; \
	VPSRAD     $1, Y14, Y3; \
	VPADDD     Y10, Y3, Y3; \
	VPADDD     Y3, Y0, Y4; \
	VPSUBD     Y3, Y0, Y5; \
	VPADDD     Y2, Y1, Y6; \
	VPSUBD     Y2, Y1, Y7; \
	VPSUBD     Y11, Y13, Y0; \
	VPSRAD     $1, Y15, Y8; \
	VPADDD     Y15, Y8, Y8; \
	VPSUBD     Y8, Y0, Y0; \
	VPADDD     Y15, Y9, Y1; \
	VPSRAD     $1, Y11, Y8; \
	VPADDD     Y11, Y8, Y8; \
	VPSUBD     Y8, Y1, Y1; \
	VPSUBD     Y9, Y15, Y2; \
	VPSRAD     $1, Y13, Y8; \
	VPADDD     Y13, Y8, Y8; \
	VPADDD     Y8, Y2, Y2; \
	VPADDD     Y13, Y11, Y3; \
	VPSRAD     $1, Y9, Y8; \
	VPADDD     Y9, Y8, Y8; \
	VPADDD     Y8, Y3, Y3; \
	VPSRAD     $2, Y3, Y8; \
	VPADDD     Y8, Y0, Y8; \
	VPSRAD     $2, Y0, Y9; \
	VPSUBD     Y9, Y3, Y9; \
	VPSRAD     $2, Y2, Y10; \
	VPADDD     Y10, Y1, Y10; \
	VPSRAD     $2, Y1, Y11; \
	VPSUBD     Y2, Y11, Y11; \
	VPADDD     Y9, Y4, Y0; \
	VPADDD     Y11, Y6, Y1; \
	VPADDD     Y10, Y7, Y2; \
	VPADDD     Y8, Y5, Y3; \
	VPSUBD     Y10, Y7, Y12; \
	VPSUBD     Y9, Y4, Y7; \
	VPSUBD     Y8, Y5, Y4; \
	VPSUBD     Y11, Y6, Y6; \
	VMOVDQA    Y12, Y5

// IDCT8ROWS adds the rows in Y0..Y3 to the pixels at a..d, clipping,
// with the dword order h264Consts+96 in Y14.
#define IDCT8ROWS(a, b, c, d) \
	VPMOVZXBD    a, Y8; \
	VPMOVZXBD    b, Y9; \
	VPMOVZXBD    c, Y10; \
	VPMOVZXBD    d, Y11; \
	VPADDD       Y8, Y0, Y0; \
	VPADDD       Y9, Y1, Y1; \
	VPADDD       Y10, Y2, Y2; \
	VPADDD       Y11, Y3, Y3; \
	VPACKSSDW    Y1, Y0, Y0; \
	VPACKSSDW    Y3, Y2, Y2; \
	VPACKUSWB    Y2, Y0, Y0; \
	VPERMD       Y0, Y14, Y0; \
	VMOVQ        X0, a; \
	VPEXTRQ      $1, X0, b; \
	VEXTRACTI128 $1, Y0, X0; \
	VMOVQ        X0, c; \
	VPEXTRQ      $1, X0, d

// func h264IDCT8(dst *byte, stride int, c *[64]int32)
TEXT ·h264IDCT8(SB), NOSPLIT, $0-24
	MOVQ    dst+0(FP), AX
	MOVQ    stride+8(FP), BX
	MOVQ    c+16(FP), SI
	VMOVDQU (SI), Y0
	VMOVDQU 32(SI), Y1
	VMOVDQU 64(SI), Y2
	VMOVDQU 96(SI), Y3
	VMOVDQU 128(SI), Y4
	VMOVDQU 160(SI), Y5
	VMOVDQU 192(SI), Y6
	VMOVDQU 224(SI), Y7
	TRANSPOSE8D
	IDCT8PASS
	TRANSPOSE8D
	VPADDD  h264Consts<>+64(SB), Y8, Y8
	IDCT8PASS
	VPSRAD  $6, Y0, Y0
	VPSRAD  $6, Y1, Y1
	VPSRAD  $6, Y2, Y2
	VPSRAD  $6, Y3, Y3
	VPSRAD  $6, Y4, Y12
	VPSRAD  $6, Y5, Y13
	VPSRAD  $6, Y6, Y6
	VPSRAD  $6, Y7, Y7
	VMOVDQU h264Consts<>+96(SB), Y14
	LEAQ    (BX)(BX*2), CX
	IDCT8ROWS((AX), (AX)(BX*1), (AX)(BX*2), (AX)(CX*1))
	VMOVDQA Y12, Y0
	VMOVDQA Y13, Y1
	VMOVDQA Y6, Y2
	VMOVDQA Y7, Y3
	LEAQ    (AX)(BX*4), AX
	IDCT8ROWS((AX), (AX)(BX*1), (AX)(BX*2), (AX)(CX*1))
	VZEROUPPER
	RET
